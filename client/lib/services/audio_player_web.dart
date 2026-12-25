import 'dart:async';
import 'dart:convert';
import 'package:flutter/foundation.dart';
import 'package:web/web.dart' as web;

import 'session_cancellation.dart';

enum AudioPlaybackStatus { started, ended, interrupted, blocked, failed }

@immutable
class AudioState {
  final AudioPlaybackStatus status;
  final String? traceId;

  /// 下发音频携带的投递键：随播放终态原样回传，供 playback_result 实报
  /// 定位投递记录；旧下发路径缺此键时不实报（与原生变体同语义）。
  final String? deliveryKey;
  final String? error;
  final SessionCancellation? cancellation;

  const AudioState({
    required this.status,
    this.traceId,
    this.deliveryKey,
    this.error,
    this.cancellation,
  });
}

class AudioPlayerService {
  final _stateController = StreamController<AudioState>.broadcast();
  Timer? _eventPoll;
  bool _muted = false;
  bool _disposed = false;
  int _playbackGeneration = 0;
  String? _currentTraceId;
  String? _currentDeliveryKey;
  SessionCancellation? _currentCancellation;

  Stream<AudioState> get stateStream => _stateController.stream;
  bool get isMuted => _muted;

  Future<void> playEncoded(
    Uint8List audio, {
    required String mime,
    String? traceId,
    String? deliveryKey,
    SessionCancellation? cancellation,
  }) async {
    if (_muted ||
        _disposed ||
        audio.isEmpty ||
        cancellation?.isCancelled == true) return;
    final generation = ++_playbackGeneration;
    await pause(notify: false, invalidatePlayback: false);
    if (_muted ||
        _disposed ||
        generation != _playbackGeneration ||
        cancellation?.isCancelled == true) return;
    _ensureBridge();
    _currentTraceId = traceId;
    _currentDeliveryKey = deliveryKey;
    _currentCancellation = cancellation;
    _eventPoll ??= Timer.periodic(
      const Duration(milliseconds: 50),
      (_) => _readPlaybackEvent(),
    );
    final source = 'data:$mime;base64,${base64Encode(audio)}';
    final encodedTraceId = jsonEncode(traceId);
    final encodedDeliveryKey = jsonEncode(deliveryKey);
    _runJavaScript('''
      (function() {
        var bridge = document.getElementById('__qAudioDiv');
        var traceId = $encodedTraceId;
        var deliveryKey = $encodedDeliveryKey;
        function emit(state, message) {
          window.__qAudioState = state;
          if (state === 'failed') window.__qAudioLastError = message || '';
          var previous = bridge.textContent;
          var event = JSON.stringify({state: state, message: message || '', traceId: traceId, deliveryKey: deliveryKey, generation: $generation});
          bridge.textContent = (previous && previous !== 'null' ? previous : '') + event + '\\n';
        }
        if (!window.__qAudioUnlockInstalled) {
          window.__qAudioUnlockInstalled = true;
          document.addEventListener('pointerdown', function() {
            var pending = window.__qAudioPending;
            if (!pending || !pending.__qTryPlay) return;
            window.__qAudioPending = null;
            pending.__qTryPlay();
          }, true);
        }
        if (window.__qAudio) {
          window.__qAudio.__qCancelled = true;
          if (window.__qAudioPending === window.__qAudio) window.__qAudioPending = null;
          window.__qAudio.onplay = null;
          window.__qAudio.onended = null;
          window.__qAudio.onerror = null;
          window.__qAudio.pause();
          window.__qAudio.src = '';
        }
        var player = new Audio(${jsonEncode(source)});
        var terminal = false;
        var blockedReported = false;
        function isCurrent() {
          return !terminal && !player.__qCancelled && window.__qAudio === player;
        }
        function finish(state, message) {
          if (!isCurrent()) return;
          terminal = true;
          if (window.__qAudioPending === player) window.__qAudioPending = null;
          emit(state, message);
        }
        function tryPlay() {
          if (!isCurrent()) return;
          var playback = player.play();
          if (!playback) return;
          playback.catch(function(error) {
            if (!isCurrent()) return;
            if (error && error.name === 'NotAllowedError') {
              window.__qAudioPending = player;
              if (!blockedReported) {
                blockedReported = true;
                emit('blocked', String(error));
              }
              return;
            }
            finish('failed', String(error));
          });
        }
        window.__qAudio = player;
        player.__qTryPlay = tryPlay;
        player.onplay = function() {
          if (!isCurrent()) return;
          if (window.__qAudioPending === player) window.__qAudioPending = null;
          emit('started');
        };
        player.onended = function() { finish('ended'); };
        player.onerror = function() { finish('failed', 'browser audio decode failed'); };
        tryPlay();
      })();
    ''');
  }

  Future<void> pause(
      {bool notify = true, bool invalidatePlayback = true}) async {
    if (invalidatePlayback) ++_playbackGeneration;
    _runJavaScript('''
      if (window.__qAudio) {
        window.__qAudio.__qCancelled = true;
        if (window.__qAudioPending === window.__qAudio) window.__qAudioPending = null;
        window.__qAudio.onplay = null;
        window.__qAudio.onended = null;
        window.__qAudio.onerror = null;
        window.__qAudio.pause();
        window.__qAudio.src = '';
        window.__qAudio = null;
      }
    ''');
    final traceId = _currentTraceId;
    final deliveryKey = _currentDeliveryKey;
    final cancellation = _currentCancellation;
    _currentTraceId = null;
    _currentDeliveryKey = null;
    _currentCancellation = null;
    if (notify && (traceId != null || deliveryKey != null)) {
      _emit(
        AudioPlaybackStatus.interrupted,
        traceId: traceId,
        deliveryKey: deliveryKey,
        cancellation: cancellation,
      );
    }
  }

  Future<void> setMuted(bool muted) async {
    _muted = muted;
    if (muted) await pause();
  }

  void _readPlaybackEvent() {
    final bridge = web.document.getElementById('__qAudioDiv');
    final raw = bridge?.textContent;
    if (raw == null || raw.isEmpty || raw == 'null') return;
    bridge!.textContent = 'null';
    for (final line in raw.split('\n')) {
      if (line.trim().isEmpty) continue;
      _handlePlaybackEvent(line);
    }
  }

  void _handlePlaybackEvent(String raw) {
    try {
      final data = jsonDecode(raw) as Map<String, dynamic>;
      if (data['generation'] != _playbackGeneration) return;
      final state = data['state']?.toString();
      final eventTraceId = data['traceId']?.toString();
      final eventDeliveryKey = data['deliveryKey']?.toString();
      if (state == 'started') {
        _emit(
          AudioPlaybackStatus.started,
          traceId: eventTraceId,
          deliveryKey: eventDeliveryKey,
        );
      } else if (state == 'ended') {
        if (_currentTraceId == eventTraceId) _currentTraceId = null;
        if (_currentDeliveryKey == eventDeliveryKey) {
          _currentDeliveryKey = null;
        }
        _emit(
          AudioPlaybackStatus.ended,
          traceId: eventTraceId,
          deliveryKey: eventDeliveryKey,
        );
      } else if (state == 'failed') {
        if (_currentTraceId == eventTraceId) _currentTraceId = null;
        if (_currentDeliveryKey == eventDeliveryKey) {
          _currentDeliveryKey = null;
        }
        _emit(
          AudioPlaybackStatus.failed,
          traceId: eventTraceId,
          deliveryKey: eventDeliveryKey,
          error: data['message']?.toString(),
        );
      } else if (state == 'blocked') {
        _emit(
          AudioPlaybackStatus.blocked,
          traceId: eventTraceId,
          deliveryKey: eventDeliveryKey,
          error: data['message']?.toString(),
        );
      }
    } catch (error) {
      _emit(
        AudioPlaybackStatus.failed,
        traceId: _currentTraceId,
        deliveryKey: _currentDeliveryKey,
        error: error.toString(),
      );
    }
  }

  void _ensureBridge() {
    if (web.document.getElementById('__qAudioDiv') != null) return;
    final bridge = web.HTMLDivElement()
      ..id = '__qAudioDiv'
      ..style.display = 'none'
      ..textContent = 'null';
    web.document.body?.appendChild(bridge);
  }

  void _runJavaScript(String code) {
    final script = web.HTMLScriptElement()..text = code;
    final head = web.document.head;
    if (head == null) return;
    head.appendChild(script);
    script.remove();
  }

  void _emit(
    AudioPlaybackStatus status, {
    String? traceId,
    String? deliveryKey,
    String? error,
    SessionCancellation? cancellation,
  }) {
    if (!_disposed && !_stateController.isClosed) {
      _stateController.add(
        AudioState(
          status: status,
          traceId: traceId,
          deliveryKey: deliveryKey,
          error: error,
          cancellation: cancellation ?? _currentCancellation,
        ),
      );
    }
  }

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    await pause(notify: false);
    _eventPoll?.cancel();
    await _stateController.close();
  }
}
