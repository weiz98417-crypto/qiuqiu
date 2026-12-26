import 'dart:async';
import 'dart:convert';
import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';

import '../services/live2d_asset_server.dart';
import '../services/presentation_state.dart';
import 'live2d_bridge_stub.dart' if (dart.library.html) 'live2d_bridge_web.dart'
    as live2d_bridge;

class Live2dView extends StatefulWidget {
  final String expression;
  final bool isSpeaking;
  final String? motion;
  final Duration presentationHold;

  /// live2d-engine-swap 6.3: true while the active presentation comes from an
  /// acts row carrying the holdLastFrame slot — the embedded page plays the
  /// motion through and freezes its last frame until the ReturnMode decay or
  /// the next motion apply preempts it.
  final bool holdLastFrame;

  /// 嘴型退化上报（快修 P1）：wLipSync vendor 不可用 / 解码失败 / 说话期
  /// 整秒落在随机抖动兜底时由内嵌页回调。调用方自行限频。
  final void Function(String reason)? onLipSyncDegraded;

  const Live2dView({
    super.key,
    required this.expression,
    required this.isSpeaking,
    this.motion,
    required this.presentationHold,
    this.holdLastFrame = false,
    this.onLipSyncDegraded,
  });

  @override
  State<Live2dView> createState() => Live2dViewState();
}

class Live2dViewState extends State<Live2dView> {
  InAppWebViewController? _controller;
  bool _modelReady = false;
  bool _loadFailed = false;

  /// 非 Web 构建的资产基址(应用内嵌 loopback 服务器)。
  /// release 真机没有 flutter run 资产服务与模拟器回环,资产必须出自本应用。
  String? _assetBase;

  void evaluateJS(String js) {
    _controller?.evaluateJavascript(source: js);
  }

  Future<String?> evaluateJSGet(String js) async {
    try {
      return await _controller?.evaluateJavascript(source: js);
    } catch (_) {
      return null;
    }
  }

  /// Hands the current TTS reply audio to the Live2D surface for lip-sync
  /// analysis (playback itself stays in the platform audio player). Safe to
  /// call before the model is ready.
  void queueLipSyncAudio(Uint8List audio, {required String mime}) {
    if (audio.isEmpty) return;
    final dataUrl = 'data:$mime;base64,${base64Encode(audio)}';
    if (kIsWeb) {
      live2d_bridge.sendLive2dAudio(dataUrl);
      return;
    }
    evaluateJS('window.qLipSync && qLipSync.queue(${jsonEncode(dataUrl)})');
  }

  /// Hands sentence text and BreezeBlue word timestamps to the Live2D surface
  /// to drive precision Chinese text-based lip sync (lipsync-text.js).
  void queueLipSyncWords(
    String text,
    List<Map<String, dynamic>> wordTimestamps, {
    String? pcmBase64,
  }) {
    if (text.trim().isEmpty && wordTimestamps.isEmpty) return;
    if (kIsWeb) {
      live2d_bridge.sendLive2dWords(
        text,
        wordTimestamps,
        pcmBase64: pcmBase64,
      );
      return;
    }
    evaluateJS(
      'window.qLipSync && qLipSync.queueWords && qLipSync.queueWords(${jsonEncode(text)}, ${jsonEncode(wordTimestamps)}, ${jsonEncode(pcmBase64 ?? '')})',
    );
  }

  /// Starts lip-sync analysis, aligned with platform audio playback start.
  void startLipSync() {
    if (kIsWeb) {
      live2d_bridge.sendLive2dLipSyncCommand('start');
      return;
    }
    evaluateJS('window.qLipSync && qLipSync.start()');
  }

  /// Stops lip-sync analysis (playback ended or was interrupted).
  void stopLipSync() {
    if (kIsWeb) {
      live2d_bridge.sendLive2dLipSyncCommand('stop');
      return;
    }
    evaluateJS('window.qLipSync && qLipSync.stop()');
  }

  Timer? _readyPoll;
  Timer? _webReadyTimeout;
  int _pollCount = 0;
  final PresentationExecutionGate _presentationGate =
      PresentationExecutionGate();

  WebUri get _webLive2dUrl {
    const configured = String.fromEnvironment('QIUQIU_LIVE2D_URL');
    if (configured.isNotEmpty) return WebUri(configured);
    return WebUri(
      Uri.base
          .replace(path: '/live2d.html', query: null, fragment: null)
          .toString(),
    );
  }

  @override
  void initState() {
    super.initState();
    if (kIsWeb) {
      live2d_bridge.configureLive2dSurface();
      _webReadyTimeout = Timer(const Duration(seconds: 8), () {
        if (mounted && !_modelReady && !_loadFailed) {
          _readyPoll?.cancel();
          setState(() => _loadFailed = true);
        }
      });
      _readyPoll = Timer.periodic(
        const Duration(milliseconds: 300),
        (_) => _checkReady(),
      );
    } else {
      Live2dAssetServer.instance.start().then((origin) {
        if (mounted) setState(() => _assetBase = origin);
      }).catchError((_) {
        if (mounted) setState(() => _loadFailed = true);
      });
    }
  }

  @override
  void didUpdateWidget(Live2dView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.expression != oldWidget.expression ||
        widget.isSpeaking != oldWidget.isSpeaking ||
        widget.motion != oldWidget.motion ||
        widget.presentationHold != oldWidget.presentationHold ||
        widget.holdLastFrame != oldWidget.holdLastFrame) {
      _syncState();
    }
  }

  void _checkReady() async {
    if (_modelReady || _loadFailed) return;
    if (kIsWeb) {
      final status = live2d_bridge.live2dSurfaceStatus();
      if (status == 'ready' || status == 'failed') {
        _readyPoll?.cancel();
        _webReadyTimeout?.cancel();
        if (!mounted) return;
        setState(() {
          _modelReady = status == 'ready';
          _loadFailed = status == 'failed';
        });
        if (_modelReady) _syncState();
      }
      return;
    }
    if (_controller == null) return;
    final controller = _controller!;
    _pollCount++;
    if (_pollCount > 30) {
      _readyPoll?.cancel();
      if (mounted) setState(() => _loadFailed = true);
      return;
    }
    try {
      final result = await controller.evaluateJavascript(
        source: 'window.modelReady',
      );
      if (!mounted || controller != _controller) return;
      if (result == true || result == 'true') {
        _readyPoll?.cancel();
        if (mounted) {
          setState(() => _modelReady = true);
          _syncState();
        }
      }
    } catch (_) {}
  }

  void _syncState() {
    final command = _presentationGate.apply(
      expression: widget.expression,
      speaking: widget.isSpeaking,
      motion: widget.motion,
      holdLastFrame: widget.holdLastFrame,
      hold: widget.presentationHold,
    );
    if (command == null) return;
    if (kIsWeb) {
      live2d_bridge.sendLive2dState(command);
      return;
    }
    final controller = _controller;
    if (!_modelReady || controller == null) return;
    unawaited(_dispatchNative(command, controller));
  }

  Future<void> _dispatchNative(
    PresentationCommand command,
    InAppWebViewController controller,
  ) async {
    final payload = jsonEncode(command.toJson());
    final statements = ['window.applyPresentationState($payload)'];
    for (final statement in statements) {
      if (!mounted || !_presentationGate.accepts(command)) return;
      try {
        await controller.evaluateJavascript(source: statement);
      } catch (_) {
        if (mounted && _presentationGate.accepts(command)) {
          setState(() => _loadFailed = true);
        }
        return;
      }
    }
  }

  void _retry() {
    _readyPoll?.cancel();
    _presentationGate.preempt();
    if (kIsWeb) live2d_bridge.configureLive2dSurface();
    setState(() {
      _modelReady = false;
      _loadFailed = false;
      _pollCount = 0;
    });
    _controller?.reload();
  }

  @override
  Widget build(BuildContext context) {
    if (!kIsWeb && _assetBase == null) {
      if (_loadFailed) {
        return Center(
          child: FilledButton.tonalIcon(
            onPressed: () {
              setState(() => _loadFailed = false);
              Live2dAssetServer.instance.start().then((origin) {
                if (mounted) setState(() => _assetBase = origin);
              }).catchError((_) {
                if (mounted) setState(() => _loadFailed = true);
              });
            },
            icon: const Icon(Icons.refresh_rounded),
            label: const Text('重新请球球入场'),
          ),
        );
      }
      return const Center(child: CircularProgressIndicator());
    }
    return Stack(
      children: [
        IgnorePointer(
          child: InAppWebView(
            initialUrlRequest: URLRequest(
              url: kIsWeb
                  ? _webLive2dUrl
                  : WebUri('$_assetBase/live2d-assets/live2d.html'),
            ),
            initialSettings: InAppWebViewSettings(
              transparentBackground: true,
              javaScriptEnabled: true,
              resourceCustomSchemes: const ['qiuqiu'],
              disableContextMenu: true,
              supportZoom: false,
            ),
            onLoadStop: (controller, url) {
              if (!_modelReady) {
                _readyPoll?.cancel();
                _readyPoll = Timer.periodic(
                  const Duration(milliseconds: 300),
                  (_) => _checkReady(),
                );
              }
            },
            onLoadResourceWithCustomScheme: kIsWeb
                ? null
                : (controller, url) async {
                    final urlStr = url.toString();
                    if (!urlStr.startsWith('qiuqiu://asset/') ||
                        urlStr.contains('..')) {
                      return null;
                    }
                    final assetPath = urlStr.split('qiuqiu://asset/').last;
                    final ext = assetPath.split('.').last.toLowerCase();
                    const mimeMap = {
                      'json': 'application/json',
                      'moc3': 'application/octet-stream',
                      'png': 'image/png',
                      'cdi3': 'application/json',
                      'exp3': 'application/json',
                      'js': 'application/javascript',
                      'mjs': 'application/javascript',
                      'bin': 'application/octet-stream',
                      'wasm': 'application/wasm',
                    };
                    try {
                      final data = await rootBundle.load(
                        'assets/live2d/$assetPath',
                      );
                      return CustomSchemeResponse(
                        data: data.buffer.asUint8List(),
                        contentType: mimeMap[ext] ?? 'application/octet-stream',
                      );
                    } catch (_) {
                      return null;
                    }
                  },
            onWebViewCreated: (controller) {
              _controller = controller;
              if (!kIsWeb) {
                controller.addJavaScriptHandler(
                  handlerName: 'onModelReady',
                  callback: (args) {
                    _readyPoll?.cancel();
                    if (mounted) {
                      setState(() {
                        _modelReady = true;
                        _loadFailed = false;
                      });
                      _syncState();
                    }
                  },
                );
                controller.addJavaScriptHandler(
                  handlerName: 'onModelError',
                  callback: (args) {
                    _readyPoll?.cancel();
                    if (mounted) setState(() => _loadFailed = true);
                  },
                );
                controller.addJavaScriptHandler(
                  handlerName: 'onLipSyncDegraded',
                  callback: (args) {
                    if (args.isNotEmpty && args.first != null) {
                      widget.onLipSyncDegraded?.call(args.first.toString());
                    }
                  },
                );
              } else {
                _webReadyTimeout?.cancel();
                _webReadyTimeout = Timer(const Duration(seconds: 8), () {
                  if (mounted && !_modelReady && !_loadFailed) {
                    _readyPoll?.cancel();
                    setState(() => _loadFailed = true);
                  }
                });
              }
            },
          ),
        ),
        if (!_modelReady && !_loadFailed)
          Center(
            child: Semantics(
              liveRegion: true,
              label: '球球正在入场',
              child: const Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  SizedBox(
                    width: 120,
                    child: LinearProgressIndicator(
                      color: Color(0xFFFF6B35),
                      backgroundColor: Color(0xFF253142),
                    ),
                  ),
                  SizedBox(height: 12),
                  Text(
                    '球球正在入场…',
                    style: TextStyle(color: Color(0xFFAAB4C0), fontSize: 14),
                  ),
                ],
              ),
            ),
          ),
        if (_loadFailed)
          Center(
            child: Semantics(
              liveRegion: true,
              child: FilledButton.tonalIcon(
                onPressed: _retry,
                icon: const Icon(Icons.refresh_rounded),
                label: const Text('重新请球球入场'),
              ),
            ),
          ),
      ],
    );
  }

  @override
  void dispose() {
    _readyPoll?.cancel();
    _webReadyTimeout?.cancel();
    _presentationGate.dispose();
    if (kIsWeb) {
      live2d_bridge.releaseLive2dSurface();
    } else {
      final controller = _controller;
      if (controller != null) {
        try {
          controller
              .evaluateJavascript(
                source:
                    'window.releasePresentationSurface && window.releasePresentationSurface()',
              )
              .catchError((_) => null);
        } catch (_) {}
      }
    }
    _controller = null;
    super.dispose();
  }
}
