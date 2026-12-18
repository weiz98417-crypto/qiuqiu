import 'dart:async';
import 'dart:convert';
import 'package:flutter/foundation.dart';
import 'package:web/web.dart' as web;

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
  Timer? _eventPoll;
  bool _muted = false;
  bool _disposed = false;
  String? _currentTraceId;

  Stream<AudioState> get stateStream => _stateController.stream;
  bool get isMuted => _muted;

  Future<void> playEncoded(
    Uint8List audio, {
    required String mime,
    String? traceId,
    double speed = 1.0,
  }) async {
    if (_muted || _disposed || audio.isEmpty) return;
    await pause(notify: false);
    _ensureBridge();
    _currentTraceId = traceId;
    final safeSpeed =
        (speed.isFinite ? speed : 1.0).clamp(0.9, 1.1).toDouble();
    _eventPoll ??= Timer.periodic(
      const Duration(milliseconds: 50),
      (_) => _readPlaybackEvent(),
    );
    final source = 'data:$mime;base64,${base64Encode(audio)}';
    final encodedTraceId = jsonEncode(traceId);
    _runJavaScript('''
      (function() {
        var bridge = document.getElementById('__qAudioDiv');
        var traceId = $encodedTraceId;
        function emit(state, message) {
          window.__qAudioState = state;
          if (state === 'failed') window.__qAudioLastError = message || '';
          var previous = bridge.textContent;
          var event = JSON.stringify({state: state, message: message || '', traceId: traceId});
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
        var playbackRate = ${jsonEncode(safeSpeed)};
        player.preservesPitch = true;
        player.mozPreservesPitch = true;
        player.webkitPreservesPitch = true;
        if (playbackRate && Math.abs(playbackRate - 1) > 0.001) {
          player.playbackRate = playbackRate;
        }
        var terminal = false;
        var blockedReported = false;
        function finish(state, message) {
          if (terminal) return;
          terminal = true;
          if (window.__qAudioPending === player) window.__qAudioPending = null;
          emit(state, message);
        }
        function tryPlay() {
          if (terminal || player.__qCancelled) return;
          var playback = player.play();
          if (!playback) return;
          playback.catch(function(error) {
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
          if (window.__qAudioPending === player) window.__qAudioPending = null;
          emit('started');
        };
        player.onended = function() { finish('ended'); };
        player.onerror = function() { finish('failed', 'browser audio decode failed'); };
        tryPlay();
      })();
    ''');
  }

  Future<void> pause({bool notify = true}) async {
    _runJavaScript('''
      if (window.__qAudioStreams) {
        Object.keys(window.__qAudioStreams).forEach(function(key) {
          var stream = window.__qAudioStreams[key];
          try {
            stream.ended = true;
            stream.sources.forEach(function(source) {
              try { source.stop(); } catch (e) {}
            });
          } catch (e) {}
        });
        window.__qAudioStreams = {};
      }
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
    _currentTraceId = null;
    if (notify && traceId != null) {
      _emit(AudioPlaybackStatus.interrupted, traceId: traceId);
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
      final state = data['state']?.toString();
      final eventTraceId = data['traceId']?.toString();
      if (state == 'started') {
        _emit(AudioPlaybackStatus.started, traceId: eventTraceId);
      } else if (state == 'ended') {
        if (_currentTraceId == eventTraceId) _currentTraceId = null;
        _emit(AudioPlaybackStatus.ended, traceId: eventTraceId);
      } else if (state == 'failed') {
        if (_currentTraceId == eventTraceId) _currentTraceId = null;
        _emit(
          AudioPlaybackStatus.failed,
          traceId: eventTraceId,
          error: data['message']?.toString(),
        );
      } else if (state == 'blocked') {
        _emit(
          AudioPlaybackStatus.blocked,
          traceId: eventTraceId,
          error: data['message']?.toString(),
        );
      }
    } catch (error) {
      _emit(
        AudioPlaybackStatus.failed,
        traceId: _currentTraceId,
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

  void _emit(AudioPlaybackStatus status, {String? traceId, String? error}) {
    if (!_disposed && !_stateController.isClosed) {
      _stateController.add(
        AudioState(status: status, traceId: traceId, error: error),
      );
    }
  }

  Future<void> beginStream({
    required String traceId,
    String? deliveryKey,
    int sampleRate = 24000,
  }) async {
    if (_muted || _disposed || traceId.isEmpty) return;
    _ensureBridge();
    _currentTraceId = traceId;
    _eventPoll ??= Timer.periodic(
      const Duration(milliseconds: 50),
      (_) => _readPlaybackEvent(),
    );
    final encodedTraceId = jsonEncode(traceId);
    _runJavaScript('''
      (function() {
        function emit(traceId, state, message) {
          var bridge = document.getElementById('__qAudioDiv');
          if (!bridge) return;
          window.__qAudioState = state;
          if (state === 'failed') window.__qAudioLastError = message || '';
          var previous = bridge.textContent;
          var event = JSON.stringify({state: state, message: message || '', traceId: traceId});
          bridge.textContent = (previous && previous !== 'null' ? previous : '') + event + '\n';
        }
        window.__qAudioEmit = emit;
        if (!window.__qAudioCtx) {
          try { window.__qAudioCtx = new (window.AudioContext || window.webkitAudioContext)(); } catch (e) {}
        }
        if (!window.__qAudioStreams) window.__qAudioStreams = {};
        window.__qAudioStreams[$encodedTraceId] = {
          traceId: $encodedTraceId,
          deliveryKey: ${jsonEncode(deliveryKey ?? '')},
          sampleRate: $sampleRate,
          sources: [],
          nextTime: 0,
          started: false,
          ended: false,
          finished: false,
          blockedReported: false
        };
        if (!window.__qAudioUnlockInstalled) {
          window.__qAudioUnlockInstalled = true;
          document.addEventListener('pointerdown', function() {
            if (window.__qAudioCtx && window.__qAudioCtx.state === 'suspended') {
              window.__qAudioCtx.resume().catch(function() {});
            }
          }, true);
        }
      })();
    ''');
  }

  Future<void> appendStreamChunk({
    required String traceId,
    required int segmentIndex,
    required int chunkIndex,
    required Uint8List pcm,
    bool finalChunk = false,
  }) async {
    if (_muted || _disposed || traceId.isEmpty || pcm.isEmpty) return;
    _ensureBridge();
    _currentTraceId = traceId;
    _eventPoll ??= Timer.periodic(
      const Duration(milliseconds: 50),
      (_) => _readPlaybackEvent(),
    );
    final encodedTraceId = jsonEncode(traceId);
    final encodedPcm = jsonEncode(base64Encode(pcm));
    _runJavaScript('''
      (function() {
        function emit(traceId, state, message) {
          var bridge = document.getElementById('__qAudioDiv');
          if (!bridge) return;
          window.__qAudioState = state;
          var previous = bridge.textContent;
          var event = JSON.stringify({state: state, message: message || '', traceId: traceId});
          bridge.textContent = (previous && previous !== 'null' ? previous : '') + event + '\n';
        }
        var traceId = $encodedTraceId;
        if (!window.__qAudioCtx) return;
        if (!window.__qAudioStreams) window.__qAudioStreams = {};
        var stream = window.__qAudioStreams[traceId];
        if (!stream) {
          stream = { traceId: traceId, sampleRate: 24000, sources: [], nextTime: 0, started: false, ended: false, finished: false, blockedReported: false };
          window.__qAudioStreams[traceId] = stream;
        }
        var binary = atob($encodedPcm);
        var samples = Math.floor(binary.length / 2);
        if (!samples) return;
        var ctx = window.__qAudioCtx;
        function schedule() {
          var buffer = ctx.createBuffer(1, samples, stream.sampleRate || 24000);
          var channel = buffer.getChannelData(0);
          for (var i = 0; i < samples; i++) {
            var low = binary.charCodeAt(i * 2);
            var high = binary.charCodeAt(i * 2 + 1);
            var value = low | (high << 8);
            if (value >= 0x8000) value -= 0x10000;
            channel[i] = value / 32768;
          }
          var source = ctx.createBufferSource();
          source.buffer = buffer;
          source.connect(ctx.destination);
          var when = Math.max(ctx.currentTime + 0.02, stream.nextTime || 0);
          source.start(when);
          stream.nextTime = when + buffer.duration;
          stream.sources.push(source);
          if (!stream.started) {
            stream.started = true;
            emit(traceId, 'started', '');
          }
          source.onended = function() {
            stream.sources = stream.sources.filter(function(item) { return item !== source; });
            if (stream.ended && stream.sources.length === 0 && !stream.finished) {
              stream.finished = true;
              emit(traceId, 'ended', '');
            }
          };
        }
        if (ctx.state === 'suspended') {
          ctx.resume().then(schedule).catch(function(error) {
            if (!stream.blockedReported) {
              stream.blockedReported = true;
              emit(traceId, 'blocked', String(error));
            }
            schedule();
          });
        } else {
          schedule();
        }
      })();
    ''');
  }

  Future<void> endStream({
    required String traceId,
    String status = 'completed',
  }) async {
    if (_disposed || traceId.isEmpty) return;
    final encodedTraceId = jsonEncode(traceId);
    _runJavaScript('''
      (function() {
        var streams = window.__qAudioStreams || {};
        var stream = streams[$encodedTraceId];
        if (!stream) return;
        stream.ended = true;
        if (stream.sources.length === 0 && !stream.finished) {
          stream.finished = true;
          var bridge = document.getElementById('__qAudioDiv');
          if (bridge) {
            var event = JSON.stringify({state: 'ended', message: '', traceId: $encodedTraceId});
            bridge.textContent = (bridge.textContent && bridge.textContent !== 'null' ? bridge.textContent : '') + event + '\n';
          }
        }
      })();
    ''');
    if (status != 'completed' && status != 'interrupted') {
      await stopWithFade();
    }
  }

  Future<void> stopWithFade({int milliseconds = 120}) async {
    if (_disposed) return;
    _runJavaScript('''
      (function() {
        var streams = window.__qAudioStreams || {};
        var ctx = window.__qAudioCtx;
        var until = ctx ? ctx.currentTime + ${milliseconds}/1000 : 0;
        Object.keys(streams).forEach(function(key) {
          var stream = streams[key];
          try {
            stream.ended = true;
            stream.finished = true;
            stream.sources.forEach(function(source) {
              try { source.stop(until); } catch (e) {}
            });
          } catch (e) {}
        });
        window.__qAudioStreams = {};
      })();
    ''');
    final traceId = _currentTraceId;
    _currentTraceId = null;
    if (traceId != null) {
      _emit(AudioPlaybackStatus.interrupted, traceId: traceId);
    }
  }

  Future<void> dispose() async {
    if (_disposed) return;
    await pause(notify: false);
    _disposed = true;
    _eventPoll?.cancel();
    await _stateController.close();
  }
}
