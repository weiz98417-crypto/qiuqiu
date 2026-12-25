import 'dart:async';
import 'dart:typed_data';

import 'match_session_controller.dart';
import 'session_cancellation.dart';

export 'session_cancellation.dart';

class SessionExecutionPorts {
  final bool Function(Map<String, dynamic>) send;
  final void Function(void Function()) afterDisplay;
  final Future<void> Function(Uint8List, PendingAudio, SessionCancellation)
      play;
  final Future<void> Function() pause;
  final Future<void> Function(bool, SessionCancellation) startCapture;
  final void Function() stopCapture;
  final void Function() startTranscription;
  final void Function() cancelTranscription;
  final void Function() discardTranscriptions;
  final Future<void> Function() persistFirstMeeting;
  final void Function() openTextMode;
  final Future<void> Function() reconnect;
  final bool Function(ReconnectVoiceFallback) sendFallback;
  final Future<void> Function() release;

  const SessionExecutionPorts({
    required this.send,
    required this.afterDisplay,
    required this.play,
    required this.pause,
    required this.startCapture,
    required this.stopCapture,
    required this.startTranscription,
    required this.cancelTranscription,
    required this.discardTranscriptions,
    required this.persistFirstMeeting,
    required this.openTextMode,
    required this.reconnect,
    required this.sendFallback,
    required this.release,
  });
}

class SessionExecution {
  final MatchSessionController controller;
  final SessionExecutionPorts ports;
  Timer? _presentationReturnTimer;
  SessionCancellation? _playbackCancellation;
  SessionCancellation? _captureCancellation;
  PendingAudio? _activePlayback;
  (Uint8List, PendingAudio)? _lastPlayback;
  bool _running = false;
  bool _disposed = false;
  bool _authenticationRejected = false;
  int _generation = 0;
  Future<void>? _disposal;

  SessionExecution({required this.controller, required this.ports});

  bool get captureAllowed => !_disposed && !_authenticationRejected;

  void rejectAuthentication() {
    if (_disposed || _authenticationRejected) return;
    _authenticationRejected = true;
    stopCapture();
    try {
      ports.discardTranscriptions();
    } finally {
      controller.discardPendingSessionWork();
      connectionLost();
    }
  }

  bool restoreAuthentication() {
    final rejected = _authenticationRejected;
    _authenticationRejected = false;
    return rejected;
  }

  Future<void> startCapture({bool pushToTalk = false}) async {
    if (!captureAllowed) return;
    _captureCancellation?.cancel();
    final cancellation = SessionCancellation();
    _captureCancellation = cancellation;
    await _guard(() => ports.startCapture(pushToTalk, cancellation),
        cancellation: cancellation);
  }

  void stopCapture() {
    _captureCancellation?.cancel();
    _captureCancellation = null;
    ports.stopCapture();
  }

  bool handlePlayback(
    String status, {
    String? traceId,
    String? deliveryKey,
    required bool continuousEnabled,
    String? error,
    SessionCancellation? cancellation,
  }) {
    if (_disposed) return false;
    final metadata = _activePlayback;
    final current = metadata != null &&
        metadata.traceId == traceId &&
        metadata.deliveryKey == deliveryKey &&
        cancellation?.isCancelled != true &&
        (cancellation == null ||
            identical(cancellation, _playbackCancellation)) &&
        _playbackCancellation?.isCancelled == false;
    if (!current &&
        (status == 'started' || status == 'ended' || status == 'completed')) {
      return false;
    }
    controller.handlePlayback(
      status,
      traceId: traceId,
      deliveryKey: deliveryKey,
      continuousEnabled: continuousEnabled,
      error: error,
      affectsSession: current,
    );
    run();
    return current;
  }

  void connectionLost() {
    if (_disposed) return;
    _cancelPlayback();
    _lastPlayback = null;
    _presentationReturnTimer?.cancel();
    controller.dispatch(const AudioQueueClearedSessionEvent());
    controller.clearPlayback();
    controller.clearPresentation();
    unawaited(_guard(ports.pause));
  }

  void run() {
    if (_disposed || _running) return;
    _running = true;
    try {
      while (!_disposed) {
        final commands = controller.takeCommands();
        if (commands.isEmpty) return;
        for (final command in commands) {
          if (_disposed) return;
          switch (command) {
            case SendSocketCommand(:final message):
              if (message['type'] == 'reply_displayed') {
                final generation = _generation;
                ports.afterDisplay(() {
                  if (!_disposed && generation == _generation) {
                    ports.send(message);
                  }
                });
              } else {
                ports.send(message);
              }
            case PauseAudioCommand():
              _cancelPlayback();
              unawaited(_guard(ports.pause));
            case PlayAudioCommand(:final audio, :final metadata):
              _play(audio, metadata);
            case ResumeInterruptedPlaybackCommand():
              final playback = _lastPlayback;
              if (playback != null) _play(playback.$1, playback.$2);
            case StartVadCommand():
              unawaited(startCapture());
            case StartStreamingCaptureCommand():
              if (captureAllowed) ports.startTranscription();
            case CancelActiveTranscriptionCommand():
              ports.cancelTranscription();
            case SchedulePresentationReturnCommand():
              _schedulePresentationReturn();
            case CancelPresentationReturnCommand():
              _presentationReturnTimer?.cancel();
            case PersistFirstMeetingCommand():
              unawaited(_guard(ports.persistFirstMeeting));
            case OpenTextModeCommand():
              ports.openTextMode();
            case RequestSessionReconnectCommand():
              _cancelPlayback();
              unawaited(_guard(ports.pause));
              unawaited(_guard(ports.reconnect));
            case SendReconnectVoiceCommand(:final fallback):
              controller
                  .completeReconnectVoiceFallback(ports.sendFallback(fallback));
          }
        }
      }
    } finally {
      _running = false;
    }
  }

  void _play(Uint8List audio, PendingAudio metadata) {
    _cancelPlayback(invalidateDeferred: false);
    final cancellation = SessionCancellation();
    _playbackCancellation = cancellation;
    _activePlayback = metadata;
    _lastPlayback = (Uint8List.fromList(audio), metadata);
    unawaited(_guard(() => ports.play(audio, metadata, cancellation),
        cancellation: cancellation));
  }

  void _cancelPlayback({bool invalidateDeferred = true}) {
    if (invalidateDeferred) ++_generation;
    _playbackCancellation?.cancel();
    _playbackCancellation = null;
    _activePlayback = null;
  }

  void _schedulePresentationReturn() {
    final presentation = controller.state.activePresentation;
    if (presentation == null) return;
    _presentationReturnTimer?.cancel();
    _presentationReturnTimer = Timer(presentation.hold, () {
      if (_disposed) return;
      controller.returnPresentation(presentation);
    });
  }

  Future<void> _guard(Future<void> Function() action,
      {SessionCancellation? cancellation}) async {
    final generation = _generation;
    try {
      await action();
    } catch (_) {
      if (!_disposed &&
          generation == _generation &&
          cancellation?.isCancelled != true) {
        controller.setNotice('执行暂时中断，可以重试或继续看字幕。');
      }
    }
  }

  Future<void> dispose() {
    if (_disposal != null) return _disposal!;
    _disposed = true;
    stopCapture();
    _cancelPlayback();
    _presentationReturnTimer?.cancel();
    _lastPlayback = null;
    try {
      ports.cancelTranscription();
    } catch (_) {}
    _disposal = _release();
    return _disposal!;
  }

  Future<void> _release() async {
    try {
      await ports.pause();
    } catch (_) {}
    try {
      await ports.release();
    } catch (_) {}
  }
}
