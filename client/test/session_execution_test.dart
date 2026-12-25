import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/match_session_controller.dart';
import 'package:qiuqiu/services/session_execution.dart';
import 'package:qiuqiu/services/streaming_transcription.dart';

void main() {
  test('interrupt cancels delayed audio before adapter starts playback',
      () async {
    final harness = _Harness(playDelay: const Duration(milliseconds: 20));
    addTearDown(harness.dispose);
    harness.controller.queueAudioMetadata(
        const PendingAudio(mime: 'audio/wav', traceId: 'old'));
    harness.controller.consumeAudio(Uint8List.fromList([1]),
        soundEnabled: true, continuousEnabled: false);
    harness.execution.run();
    harness.controller.serverInterrupted();
    harness.execution.run();
    await Future<void>.delayed(const Duration(milliseconds: 25));
    expect(harness.played, isEmpty);
    expect(harness.pauseCalls, 1);
  });

  test('reconnect does not resend already consumed side effect commands',
      () async {
    final harness = _Harness();
    addTearDown(harness.dispose);
    harness.controller.openSession('user-1');
    harness.execution.run();
    harness.controller.beginManualReconnect();
    harness.execution.run();
    harness.controller.socketConnected();
    harness.execution.run();
    expect(harness.sent.where((message) => message['type'] == 'session_opened'),
        hasLength(1));
    expect(harness.reconnectCalls, 1);
  });

  test('stopping capture during microphone handoff prevents a late start',
      () async {
    final harness = _Harness(captureDelay: const Duration(milliseconds: 20));
    addTearDown(harness.dispose);
    final start = harness.execution.startCapture();
    harness.execution.stopCapture();
    await start;
    expect(harness.captureStarts, 0);
  });

  test('revoked authentication releases capture until a new connection',
      () async {
    final harness = _Harness(captureDelay: const Duration(milliseconds: 20));
    addTearDown(harness.dispose);
    final pending = harness.execution.startCapture();
    harness.execution.rejectAuthentication();
    await pending;
    await harness.execution.startCapture();
    harness.controller.vadListening(hasPendingTranscript: false);
    harness.execution.run();
    expect(harness.captureStarts, 0);
    expect(harness.captureStops, 1);
    expect(harness.transcriptionStarts, 0);
    expect(harness.discardTranscriptionCalls, 1);
    expect(harness.execution.captureAllowed, isFalse);

    expect(harness.execution.restoreAuthentication(), isTrue);
    await harness.execution.startCapture();
    expect(harness.captureStarts, 1);
    expect(harness.execution.captureAllowed, isTrue);
  });

  test('logout discards pending speech and commands before a new identity',
      () async {
    final harness = _Harness();
    addTearDown(harness.dispose);
    harness.transcription.startCapture(
        utteranceId: 'old-utterance',
        signalId: 'old-signal',
        userId: 'old-user',
        send: (_) => true);
    harness.transcription.finish(Uint8List.fromList([1, 2]), (_) => true);
    expect(harness.transcription.hasPendingFinal, isTrue);
    for (final fallback in harness.transcription.cancelAll((_) => false)) {
      harness.controller.queueReconnectVoiceFallback(ReconnectVoiceFallback(
          audio: fallback.audio, signalId: fallback.signalId));
    }
    harness.controller.socketConnected();
    harness.controller.openSession('old-user');
    harness.execution.rejectAuthentication();
    harness.execution.restoreAuthentication();
    harness.controller.socketConnected();
    harness.execution.run();
    expect(harness.fallbacks, isEmpty);
    expect(harness.sent, isEmpty);
    expect(harness.transcription.hasPendingFinal, isFalse);

    harness.transcription.startCapture(
        utteranceId: 'another-old',
        signalId: 'another-signal',
        userId: 'old-user',
        send: (_) => true);
    harness.transcription.finish(Uint8List.fromList([3]), (_) => true);
    harness.execution.rejectAuthentication();
    expect(harness.transcription.hasPendingFinal, isFalse);
    harness.execution.restoreAuthentication();
    harness.controller.queueReconnectVoiceFallback(ReconnectVoiceFallback(
        audio: Uint8List.fromList([4]), signalId: 'new-signal'));
    harness.controller.socketConnected();
    harness.execution.run();
    expect(harness.fallbacks.single.signalId, 'new-signal');
  });

  test(
      'late cancelled playback events keep the newer turn and receipt identity',
      () async {
    final harness = _Harness();
    addTearDown(harness.dispose);
    harness.controller.queueAudioMetadata(const PendingAudio(
        mime: 'audio/wav', traceId: 'old', deliveryKey: 'delivery-old'));
    harness.controller.consumeAudio(Uint8List.fromList([1]),
        soundEnabled: true, continuousEnabled: false);
    harness.execution.run();
    final oldCancellation = harness.playbackCancellations.single;
    harness.controller.serverInterrupted();
    harness.execution.run();
    harness.controller.beginSpeaking('new');
    expect(
        harness.execution.handlePlayback('started',
            traceId: 'old',
            deliveryKey: 'delivery-old',
            continuousEnabled: false,
            cancellation: oldCancellation),
        isFalse);
    expect(
        harness.execution.handlePlayback('interrupted',
            traceId: 'old',
            deliveryKey: 'delivery-old',
            continuousEnabled: false,
            cancellation: oldCancellation),
        isFalse);
    expect(harness.controller.state.activeTraceId, 'new');
    expect(harness.controller.state.phase, MatchSessionPhase.speaking);
    expect(
        harness.sent
            .where((message) => message['type'] == 'playback_result')
            .single['deliveryKey'],
        'delivery-old');
  });

  test('playback does not invalidate a displayed reply acknowledgement',
      () async {
    final harness = _Harness();
    addTearDown(harness.dispose);
    harness.controller.receiveReply(
        text: '回复', detail: '', traceId: 'trace-1', deliveryKey: 'delivery-1');
    harness.controller.queueAudioMetadata(const PendingAudio(
        mime: 'audio/wav', traceId: 'trace-1', deliveryKey: 'delivery-1'));
    harness.controller.consumeAudio(Uint8List.fromList([1]),
        soundEnabled: true, continuousEnabled: false);
    harness.execution.run();
    harness.afterDisplay.single();
    expect(
        harness.sent.where((message) => message['type'] == 'reply_displayed'),
        hasLength(1));
  });

  for (final status in ['ended', 'completed']) {
    test('cancelled playback cannot publish a late $status receipt', () async {
      final harness = _Harness();
      addTearDown(harness.dispose);
      harness.controller.queueAudioMetadata(const PendingAudio(
          mime: 'audio/wav', traceId: 'old', deliveryKey: 'delivery-old'));
      harness.controller.consumeAudio(Uint8List.fromList([1]),
          soundEnabled: true, continuousEnabled: false);
      harness.execution.run();
      final cancelled = harness.playbackCancellations.single;
      harness.controller.serverInterrupted();
      harness.execution.run();
      harness.execution.handlePlayback('interrupted',
          traceId: 'old',
          deliveryKey: 'delivery-old',
          continuousEnabled: false,
          cancellation: cancelled);
      harness.controller.beginSpeaking('new');
      final sentBefore = harness.sent.length;

      expect(
          harness.execution.handlePlayback(status,
              traceId: 'old',
              deliveryKey: 'delivery-old',
              continuousEnabled: false,
              cancellation: cancelled),
          isFalse);
      expect(harness.sent, hasLength(sentBefore));
      expect(harness.controller.state.activeTraceId, 'new');
      expect(harness.controller.state.phase, MatchSessionPhase.speaking);
      expect(
          harness.sent
              .where((message) => message['type'] == 'playback_result')
              .single['state'],
          'interrupted');
    });
  }

  test('release still runs when pause or transcription cancellation throws',
      () async {
    final harness = _Harness(failPause: true, failTranscriptionCancel: true);
    await harness.execution.dispose();
    expect(harness.releaseCalls, 1);
    harness.controller.dispose();
  });

  test('disposing drops deferred display acknowledgements and releases once',
      () async {
    final harness = _Harness();
    harness.controller.receiveReply(
        text: '回复', detail: '', traceId: 'trace-1', deliveryKey: 'delivery-1');
    harness.execution.run();
    expect(harness.afterDisplay, hasLength(1));
    await harness.execution.dispose();
    await harness.execution.dispose();
    harness.afterDisplay.single();
    expect(
        harness.sent.where((message) => message['type'] == 'reply_displayed'),
        isEmpty);
    expect(harness.releaseCalls, 1);
    expect(harness.cancelTranscriptionCalls, 1);
    harness.controller.dispose();
  });
}

class _Harness {
  final Duration playDelay;
  final Duration captureDelay;
  final bool failPause;
  final bool failTranscriptionCancel;
  final controller = MatchSessionController();
  final transcription = StreamingTranscription();
  final fallbacks = <ReconnectVoiceFallback>[];
  final sent = <Map<String, dynamic>>[];
  final afterDisplay = <void Function()>[];
  final played = <Uint8List>[];
  final playbackCancellations = <SessionCancellation>[];
  int captureStarts = 0;
  int captureStops = 0;
  int transcriptionStarts = 0;
  int pauseCalls = 0;
  int reconnectCalls = 0;
  int releaseCalls = 0;
  int cancelTranscriptionCalls = 0;
  int discardTranscriptionCalls = 0;
  late final SessionExecution execution = SessionExecution(
    controller: controller,
    ports: SessionExecutionPorts(
      send: (message) {
        sent.add(message);
        return true;
      },
      afterDisplay: afterDisplay.add,
      play: (audio, metadata, cancellation) async {
        playbackCancellations.add(cancellation);
        await Future<void>.delayed(playDelay);
        if (!cancellation.isCancelled) played.add(audio);
      },
      pause: () async {
        pauseCalls++;
        if (failPause) throw StateError('pause failure');
      },
      startCapture: (_, cancellation) async {
        await Future<void>.delayed(captureDelay);
        if (!cancellation.isCancelled) captureStarts++;
      },
      stopCapture: () {
        captureStops++;
      },
      startTranscription: () {
        transcriptionStarts++;
      },
      cancelTranscription: () {
        cancelTranscriptionCalls++;
        if (failTranscriptionCancel) throw StateError('cancel failure');
      },
      discardTranscriptions: () {
        discardTranscriptionCalls++;
        transcription.cancelAll((_) => false);
      },
      persistFirstMeeting: () async {},
      openTextMode: () {},
      reconnect: () async {
        reconnectCalls++;
      },
      sendFallback: (fallback) {
        fallbacks.add(fallback);
        return true;
      },
      release: () async {
        releaseCalls++;
      },
    ),
  );

  _Harness(
      {this.playDelay = Duration.zero,
      this.captureDelay = Duration.zero,
      this.failPause = false,
      this.failTranscriptionCancel = false});

  Future<void> dispose() async {
    await execution.dispose();
    controller.dispose();
  }
}
