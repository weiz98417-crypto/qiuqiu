import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/turn_detector.dart';
import 'package:qiuqiu/services/vad_service.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('cancelled permission request cannot start a later capture', () async {
    final platform = _DelayedRecordPlatform(delayPermission: true);
    final vad = VADService();
    addTearDown(vad.dispose);
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    final first = vad.startListening(VADMode.freeTalk);
    await platform.pending.future;
    vad.stopListening();
    final second = vad.startListening(VADMode.pushToTalk);
    platform.release.complete();
    await Future.wait([first, second]);

    expect(platform.starts, 1);
    expect(states.where((state) => state == VADState.listening), hasLength(1));
    expect(vad.isListening, isTrue);
    expect(vad.mode, VADMode.pushToTalk);
  });

  test('cancelled pending stream is released before the new stream starts',
      () async {
    final platform = _DelayedRecordPlatform(delayStream: true);
    final vad = VADService();
    addTearDown(vad.dispose);
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    final first = vad.startListening(VADMode.freeTalk);
    await platform.pending.future;
    vad.stopListening();
    final second = vad.startListening(VADMode.pushToTalk);
    platform.release.complete();
    await Future.wait([first, second]);

    expect(platform.starts, 2);
    expect(platform.operations.last, 'start');
    expect(states.where((state) => state == VADState.listening), hasLength(1));
    expect(vad.isListening, isTrue);
  });

  test('disposing a pending capture cannot publish listening or leak a stream',
      () async {
    final platform = _DelayedRecordPlatform(delayStream: true);
    final vad = VADService();
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    final start = vad.startListening(VADMode.freeTalk);
    await platform.pending.future;
    vad.dispose();
    platform.release.complete();
    await start;
    await platform.disposed.future;

    expect(states, isNot(contains(VADState.listening)));
    expect(platform.operations.last, 'dispose');
    expect(platform.operations, contains('stop'));
  });

  test('an old sentence close cannot end a newly requested capture', () async {
    final platform = _DelayedRecordPlatform(delayStop: true);
    final vad = VADService();
    addTearDown(vad.dispose);
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    await vad.startListening(VADMode.freeTalk);
    vad.onManualStop();
    await platform.pending.future;
    vad.stopListening();
    final second = vad.startListening(VADMode.pushToTalk);
    platform.release.complete();
    await second;

    expect(platform.starts, 2);
    expect(platform.operations.last, 'start');
    expect(states, isNot(contains(VADState.sentenceEnd)));
    expect(vad.isListening, isTrue);
  });

  test('duplicate pending starts share their microphone acquisition', () async {
    final platform = _DelayedRecordPlatform(delayPermission: true);
    final vad = VADService();
    addTearDown(vad.dispose);
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    final first = vad.startListening(VADMode.freeTalk);
    await platform.pending.future;
    final second = vad.startListening(VADMode.freeTalk);
    platform.release.complete();
    await Future.wait([first, second]);

    expect(platform.starts, 1);
    expect(states.where((state) => state == VADState.listening), hasLength(1));
  });

  test('replacement capture does not inherit the old completed turn', () async {
    final platform = _DelayedRecordPlatform(delayStop: true);
    final vad = VADService();
    addTearDown(vad.dispose);
    vad.configureTurnDetection(const TurnDetectionParams(
      fallbackThreshold: Duration(milliseconds: 100),
    ));
    final states = <VADState>[];
    vad.events.listen((event) => states.add(event.state));

    await vad.startListening(VADMode.freeTalk);
    _feedCompletedTurn(vad);
    await platform.pending.future;
    final replacement = vad.startListening(VADMode.freeTalk);
    platform.release.complete();
    await replacement;

    expect(platform.starts, 2);
    expect(states, isNot(contains(VADState.sentenceEnd)));
    final ended = vad.events.firstWhere(
      (event) => event.state == VADState.sentenceEnd,
    );
    _feedCompletedTurn(vad);
    await ended.timeout(const Duration(milliseconds: 400));

    expect(states.where((state) => state == VADState.sentenceEnd), hasLength(1));
  });
}

void _feedCompletedTurn(VADService vad) {
  for (var i = 0; i < 3; i++) {
    vad.onAudioData(_pcmFrame(0.03));
  }
  for (var i = 0; i < 2; i++) {
    vad.onAudioData(_pcmFrame(0.001));
  }
}

Uint8List _pcmFrame(double rms) {
  final amplitude = (rms * 32767).round();
  final bytes = Uint8List(1600);
  final view = ByteData.view(bytes.buffer);
  for (var offset = 0; offset < bytes.length; offset += 2) {
    view.setInt16(offset, amplitude, Endian.little);
  }
  return bytes;
}

class _DelayedRecordPlatform {
  final bool delayPermission;
  final bool delayStream;
  final bool delayStop;
  final pending = Completer<void>();
  final release = Completer<void>();
  final disposed = Completer<void>();
  final operations = <String>[];
  int starts = 0;
  bool _delayed = false;

  _DelayedRecordPlatform(
      {this.delayPermission = false,
      this.delayStream = false,
      this.delayStop = false}) {
    _messenger.setMockMethodCallHandler(
      const MethodChannel('com.llfbandit.record/messages'),
      _onMethodCall,
    );
  }

  TestDefaultBinaryMessenger get _messenger =>
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

  Future<Object?> _onMethodCall(MethodCall call) async {
    if (call.method == 'create') {
      final recorderId = call.arguments['recorderId'] as String;
      for (final prefix in const ['events', 'eventsRecord']) {
        _messenger.setMockMethodCallHandler(
          MethodChannel('com.llfbandit.record/$prefix/$recorderId'),
          (_) async => null,
        );
      }
    }
    if (call.method == 'hasPermission') {
      if (delayPermission && !_delayed) await _delayOnce();
      return true;
    }
    if (call.method == 'startStream') {
      starts++;
      operations.add('start');
      if (delayStream && !_delayed) await _delayOnce();
    }
    if (call.method == 'stop') {
      operations.add('stop');
      if (delayStop && !_delayed) await _delayOnce();
    }
    if (call.method == 'dispose') {
      operations.add('dispose');
      if (!disposed.isCompleted) disposed.complete();
    }
    return null;
  }

  Future<void> _delayOnce() async {
    _delayed = true;
    pending.complete();
    await release.future;
  }
}
