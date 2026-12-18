import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/foundation.dart';
import 'package:flutter_soloud/flutter_soloud.dart';

enum AudioPlaybackStatus { started, ended, interrupted, blocked, failed }

@immutable
class AudioState {
  final AudioPlaybackStatus status;
  final String? traceId;
  final String? error;

  const AudioState({required this.status, this.traceId, this.error});
}

class AudioPlayerService {
  final _stateController = StreamController<AudioState>.broadcast();
  final _activeHandles = <SoundHandle>[];
  SoLoud? _soloud;
  Timer? _completionTimer;
  bool _initialized = false;
  bool _muted = false;
  bool _disposed = false;
  String? _currentTraceId;

  Stream<AudioState> get stateStream => _stateController.stream;
  bool get isMuted => _muted;

  Future<void> _initialize() async {
    if (_initialized) return;
    _soloud = SoLoud.instance;
    await _soloud!.init();
    _initialized = true;
  }

  Future<void> playEncoded(
    Uint8List audio, {
    required String mime,
    String? traceId,
    double speed = 1.0,
  }) async {
    if (_muted || _disposed || audio.isEmpty) return;
    // Native/streaming playback explicitly degrades voiceSpeed to 1.0 to avoid
    // pitch shifts; only the web full-audio path applies pitch-preserving rate.
    await pause(notify: false);
    try {
      await _initialize();
      final extension = _extensionForMime(mime);
      final source = await _soloud!.loadMem(
        'qiuqiu-reply.$extension',
        audio,
        mode: LoadMode.memory,
      );
      final handle = _soloud!.play(source);
      _activeHandles.add(handle);
      _currentTraceId = traceId;
      _emit(AudioPlaybackStatus.started, traceId: traceId);
      _watchCompletion();
    } catch (error) {
      _emit(
        AudioPlaybackStatus.failed,
        traceId: traceId,
        error: error.toString(),
      );
    }
  }

  String _extensionForMime(String mime) {
    final normalized = mime.toLowerCase();
    if (normalized.contains('mpeg') || normalized.contains('mp3')) return 'mp3';
    if (normalized.contains('ogg')) return 'ogg';
    return 'wav';
  }

  void _watchCompletion() {
    _completionTimer?.cancel();
    _completionTimer = Timer.periodic(const Duration(milliseconds: 100), (_) {
      if (_disposed || !_initialized) return;
      _activeHandles.removeWhere(
        (handle) => !_soloud!.getIsValidVoiceHandle(handle),
      );
      if (_activeHandles.isEmpty) {
        _completionTimer?.cancel();
        final traceId = _currentTraceId;
        _currentTraceId = null;
        _emit(AudioPlaybackStatus.ended, traceId: traceId);
      }
    });
  }

  Future<void> pause({bool notify = true}) async {
    _completionTimer?.cancel();
    for (final stream in _streams.values) {
      stream.pollTimer?.cancel();
      final handle = stream.activeHandle;
      if (handle != null) {
        try {
          _soloud?.stop(handle);
        } catch (_) {}
      }
      stream.finished = true;
    }
    _streams.clear();
    for (final handle in _activeHandles) {
      try {
        _soloud?.stop(handle);
      } catch (_) {
        continue;
      }
    }
    _activeHandles.clear();
    final traceId = _currentTraceId;
    _currentTraceId = null;
    if (notify && traceId != null) {
      _emit(AudioPlaybackStatus.interrupted, traceId: traceId);
    }
  }

  Future<void> setMuted(bool muted) async {
    _muted = muted;
    if (muted) await pause();
  }

  void _emit(AudioPlaybackStatus status, {String? traceId, String? error}) {
    if (!_disposed && !_stateController.isClosed) {
      _stateController.add(
        AudioState(status: status, traceId: traceId, error: error),
      );
    }
  }

  final Map<String, _NativeAudioStream> _streams = {};

  Future<void> beginStream({
    required String traceId,
    String? deliveryKey,
    int sampleRate = 24000,
  }) async {
    if (_muted || _disposed || traceId.isEmpty) return;
    if (_streams.isNotEmpty) {
      await pause(notify: true);
    }
    _currentTraceId = traceId;
    _streams[traceId] = _NativeAudioStream(
      traceId: traceId,
      deliveryKey: deliveryKey,
      sampleRate: sampleRate,
    );
  }

  Future<void> appendStreamChunk({
    required String traceId,
    required int segmentIndex,
    required int chunkIndex,
    required Uint8List pcm,
    bool finalChunk = false,
  }) async {
    if (_muted || _disposed || traceId.isEmpty || pcm.isEmpty) return;
    final stream = _streams[traceId];
    if (stream == null) return;
    final buffer = stream.segmentBuffers.putIfAbsent(segmentIndex, BytesBuilder.new);
    buffer.add(pcm);
    if (finalChunk) {
      final segmentPcm = buffer.takeBytes();
      stream.segmentBuffers.remove(segmentIndex);
      if (segmentPcm.isNotEmpty) {
        stream.pendingWavs.add(_pcm16ToWav(segmentPcm, sampleRate: stream.sampleRate));
      }
    }
    await _pumpStream(stream);
  }

  Future<void> endStream({
    required String traceId,
    String status = 'completed',
  }) async {
    if (_disposed || traceId.isEmpty) return;
    final stream = _streams[traceId];
    if (stream == null) return;
    stream.ended = true;
    _flushStreamSegments(stream);
    await _pumpStream(stream);
    if (!stream.started && !stream.finished) {
      stream.finished = true;
      _streams.remove(traceId);
      if (_currentTraceId == traceId) _currentTraceId = null;
      _emit(AudioPlaybackStatus.ended, traceId: traceId);
    }
    if (status != 'completed' && status != 'interrupted') {
      await stopWithFade();
    }
  }

  Future<void> stopWithFade({int milliseconds = 120}) async {
    if (_disposed) return;
    await pause(notify: true);
  }

  void _flushStreamSegments(_NativeAudioStream stream) {
    final indexes = stream.segmentBuffers.keys.toList()..sort();
    for (final index in indexes) {
      final builder = stream.segmentBuffers.remove(index);
      if (builder == null) continue;
      final pcm = builder.takeBytes();
      if (pcm.isNotEmpty) {
        stream.pendingWavs.add(_pcm16ToWav(pcm, sampleRate: stream.sampleRate));
      }
    }
  }

  Future<void> _pumpStream(_NativeAudioStream stream) async {
    if (stream.playing || stream.finished) return;
    if (stream.pendingWavs.isEmpty) {
      if (stream.ended && stream.started) {
        stream.finished = true;
        _streams.remove(stream.traceId);
        if (_currentTraceId == stream.traceId) _currentTraceId = null;
        _emit(AudioPlaybackStatus.ended, traceId: stream.traceId);
      }
      return;
    }
    try {
      await _initialize();
      final wav = stream.pendingWavs.removeAt(0);
      final source = await _soloud!.loadMem(
        'qiuqiu-stream-${stream.traceId}.wav',
        wav,
        mode: LoadMode.memory,
      );
      final handle = _soloud!.play(source);
      stream.playing = true;
      stream.activeHandle = handle;
      if (!stream.started) {
        stream.started = true;
        _emit(AudioPlaybackStatus.started, traceId: stream.traceId);
      }
      stream.pollTimer?.cancel();
      stream.pollTimer = Timer.periodic(const Duration(milliseconds: 60), (_) async {
        if (_disposed || !_initialized) return;
        var valid = false;
        try {
          valid = _soloud!.getIsValidVoiceHandle(handle);
        } catch (_) {
          valid = false;
        }
        if (valid) return;
        stream.pollTimer?.cancel();
        stream.playing = false;
        stream.activeHandle = null;
        await _pumpStream(stream);
      });
    } catch (error) {
      stream.finished = true;
      _streams.remove(stream.traceId);
      if (_currentTraceId == stream.traceId) _currentTraceId = null;
      _emit(AudioPlaybackStatus.failed, traceId: stream.traceId, error: error.toString());
    }
  }

  Uint8List _pcm16ToWav(Uint8List pcm, {int sampleRate = 24000}) {
    final dataLength = pcm.length;
    final out = Uint8List(44 + dataLength);
    final view = ByteData.sublistView(out);
    void ascii(int offset, String text) {
      for (var index = 0; index < text.length; index++) {
        out[offset + index] = text.codeUnitAt(index);
      }
    }
    ascii(0, 'RIFF');
    view.setUint32(4, 36 + dataLength, Endian.little);
    ascii(8, 'WAVE');
    ascii(12, 'fmt ');
    view.setUint32(16, 16, Endian.little);
    view.setUint16(20, 1, Endian.little);
    view.setUint16(22, 1, Endian.little);
    view.setUint32(24, sampleRate, Endian.little);
    view.setUint32(28, sampleRate * 2, Endian.little);
    view.setUint16(32, 2, Endian.little);
    view.setUint16(34, 16, Endian.little);
    ascii(36, 'data');
    view.setUint32(40, dataLength, Endian.little);
    out.setRange(44, 44 + dataLength, pcm);
    return out;
  }

  Future<void> dispose() async {
    if (_disposed) return;
    await pause(notify: false);
    _disposed = true;
    if (_initialized) {
      _soloud?.deinit();
      _initialized = false;
    }
    await _stateController.close();
  }
}

class _NativeAudioStream {
  final String traceId;
  final String? deliveryKey;
  final int sampleRate;
  final Map<int, BytesBuilder> segmentBuffers = {};
  final List<Uint8List> pendingWavs = [];
  SoundHandle? activeHandle;
  Timer? pollTimer;
  bool playing = false;
  bool started = false;
  bool ended = false;
  bool finished = false;

  _NativeAudioStream({
    required this.traceId,
    this.deliveryKey,
    this.sampleRate = 24000,
  });
}
