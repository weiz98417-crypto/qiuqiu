import 'dart:async';
import 'dart:convert';
import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';

import 'live2d_bridge_stub.dart' if (dart.library.html) 'live2d_bridge_web.dart'
    as live2d_bridge;

class Live2dView extends StatefulWidget {
  final String expression;
  final bool isSpeaking;
  final String? motion;

  const Live2dView({
    super.key,
    required this.expression,
    required this.isSpeaking,
    this.motion,
  });

  @override
  State<Live2dView> createState() => Live2dViewState();
}

class Live2dViewState extends State<Live2dView> {
  InAppWebViewController? _controller;
  bool _modelReady = false;
  bool _loadFailed = false;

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

  String? _lastExpression;
  Timer? _readyPoll;
  Timer? _webReadyTimeout;
  int _pollCount = 0;
  Map<String, dynamic>? _pendingLipsyncTimeline;
  int? _pendingLipsyncSegment;
  bool _lipsyncActive = false;

  void setLipsyncTimeline({
    required String traceId,
    required String deliveryKey,
    required int segmentIndex,
    required Map<String, dynamic> timeline,
  }) {
    final payload = <String, dynamic>{
      'traceId': traceId,
      'deliveryKey': deliveryKey,
      'segmentIndex': segmentIndex,
      'frameMs': timeline['frameMs'] ?? 20,
      'frames': timeline['frames'] ?? const <int>[],
      'durationMs': timeline['durationMs'] ?? 0,
    };
    _pendingLipsyncTimeline = payload;
    _pendingLipsyncSegment = segmentIndex;
    _lipsyncActive = false;
    if (kIsWeb) {
      live2d_bridge.sendLipsyncTimeline(
        traceId: traceId,
        deliveryKey: deliveryKey,
        segmentIndex: segmentIndex,
        timeline: payload,
      );
      return;
    }
    if (_modelReady && _controller != null) {
      evaluateJS('setLipsyncTimeline(${jsonEncode(payload)})');
    }
  }

  void startLipsync({int? segmentIndex, int clockOffsetMs = 0}) {
    final target = segmentIndex ?? _pendingLipsyncSegment ?? 0;
    _lipsyncActive = true;
    if (kIsWeb) {
      live2d_bridge.sendLipsyncStart(
        segmentIndex: target,
        clockOffsetMs: clockOffsetMs,
      );
      return;
    }
    if (_modelReady && _controller != null) {
      evaluateJS('startLipsync($target, $clockOffsetMs)');
    }
  }

  void pauseLipsync() {
    if (kIsWeb) {
      live2d_bridge.sendLipsyncPause();
      return;
    }
    if (_modelReady && _controller != null) {
      evaluateJS('pauseLipsync()');
    }
  }

  void resumeLipsync({int clockOffsetMs = 0}) {
    _lipsyncActive = true;
    if (kIsWeb) {
      live2d_bridge.sendLipsyncResume(clockOffsetMs: clockOffsetMs);
      return;
    }
    if (_modelReady && _controller != null) {
      evaluateJS('resumeLipsync($clockOffsetMs)');
    }
  }

  void stopLipsync() {
    _pendingLipsyncTimeline = null;
    _pendingLipsyncSegment = null;
    _lipsyncActive = false;
    if (kIsWeb) {
      live2d_bridge.sendLipsyncStop();
      return;
    }
    if (_modelReady && _controller != null) {
      evaluateJS('stopLipsync()');
    }
  }

  void _replayLipsync() {
    final timeline = _pendingLipsyncTimeline;
    if (timeline == null) return;
    if (kIsWeb) {
      live2d_bridge.sendLipsyncTimeline(
        traceId: timeline['traceId']?.toString() ?? '',
        deliveryKey: timeline['deliveryKey']?.toString() ?? '',
        segmentIndex: _pendingLipsyncSegment ?? 0,
        timeline: timeline,
      );
      if (_lipsyncActive) {
        live2d_bridge.sendLipsyncStart(
          segmentIndex: _pendingLipsyncSegment ?? 0,
          clockOffsetMs: 0,
        );
      }
      return;
    }
    evaluateJS('setLipsyncTimeline(${jsonEncode(timeline)})');
    if (_lipsyncActive) {
      evaluateJS('startLipsync(${_pendingLipsyncSegment ?? 0}, 0)');
    }
  }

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
          setState(() => _modelReady = true);
        }
      });
    }
  }

  @override
  void didUpdateWidget(Live2dView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (kIsWeb &&
        (widget.expression != oldWidget.expression ||
            widget.isSpeaking != oldWidget.isSpeaking ||
            widget.motion != oldWidget.motion)) {
      _syncState();
      return;
    }
    if (_modelReady && _controller != null) {
      if (widget.expression != _lastExpression) {
        _lastExpression = widget.expression;
        _controller!.evaluateJavascript(
          source: "setExpression('${widget.expression}')",
        );
      }
      if (widget.isSpeaking != oldWidget.isSpeaking) {
        _controller!.evaluateJavascript(
          source: "setSpeaking(${widget.isSpeaking})",
        );
      }
      if (widget.motion != null && widget.motion != oldWidget.motion) {
        _controller!.evaluateJavascript(
          source: "playMotion('${widget.motion}')",
        );
      }
    }
  }

  void _checkReady() async {
    if (_modelReady || _loadFailed || _controller == null) return;
    _pollCount++;
    if (_pollCount > 30) {
      _readyPoll?.cancel();
      if (mounted) setState(() => _loadFailed = true);
      return;
    }
    try {
      final result = await _controller!.evaluateJavascript(
        source: 'window.modelReady',
      );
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
    if (kIsWeb) {
      live2d_bridge.sendLive2dState(
        expression: widget.expression,
        speaking: widget.isSpeaking,
        motion: widget.motion,
      );
      _replayLipsync();
      return;
    }
    final controller = _controller;
    if (!_modelReady || controller == null) return;
    controller.evaluateJavascript(
      source: "setExpression('${widget.expression}')",
    );
    controller.evaluateJavascript(source: 'setSpeaking(${widget.isSpeaking})');
    if (widget.motion != null) {
      controller.evaluateJavascript(source: "playMotion('${widget.motion}')");
    }
    _replayLipsync();
  }

  void _retry() {
    _readyPoll?.cancel();
    setState(() {
      _modelReady = false;
      _loadFailed = false;
      _pollCount = 0;
    });
    _controller?.reload();
  }

  @override
  Widget build(BuildContext context) {
    return Stack(
      children: [
        IgnorePointer(
          child: InAppWebView(
            initialUrlRequest: kIsWeb ? URLRequest(url: _webLive2dUrl) : null,
            initialData: kIsWeb
                ? null
                : InAppWebViewInitialData(
                    data: _htmlContent,
                    mimeType: 'text/html',
                    encoding: 'utf8',
                    baseUrl: WebUri('qiuqiu://asset/'),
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
              } else {
                _webReadyTimeout?.cancel();
                _webReadyTimeout = Timer(const Duration(seconds: 8), () {
                  if (mounted && !_modelReady && !_loadFailed) {
                    _readyPoll?.cancel();
                    setState(() => _modelReady = true);
                  }
                });
              }
            },
          ),
        ),
        if (!kIsWeb && !_modelReady && !_loadFailed)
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
        if (!kIsWeb && _loadFailed)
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
    super.dispose();
  }

  static const String _htmlContent = r'''
<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0, maximum-scale=1.0, user-scalable=no">
<style>
  * { margin:0; padding:0; box-sizing:border-box; }
  html, body { width:100%; height:100%; overflow:hidden; background:transparent; }
  canvas { display:block; width:100%; height:100%; }
</style>
<script src="qiuqiu://asset/cubismcore/live2dcubismcore.min.js"></script>
<script src="qiuqiu://asset/live2d.min.js"></script>
<script src="qiuqiu://asset/pixi.min.js"></script>
</head>
<body>
<canvas id="live2d"></canvas>
<script>
var app = new PIXI.Application({
    view: document.getElementById('live2d'),
    autoStart: true,
    resizeTo: window,
    backgroundAlpha: 0,
});

var model = null;
var speaking = false;
var mouthValue = 0;
window.modelReady = false;
var exprMap = { idle:0, listening:0, focus:2, thinking:2, confused:2, excited:1, chat:3, tease:3, happy:3, nervous:4, sad:4, surprised:5, angry:6 };

function resizeModel() {
    if (!model) return;
    model.anchor.set(0.5);
    model.x = app.screen.width / 2;
    model.y = app.screen.height * 0.38;
    var s = Math.min(app.screen.width / 650, app.screen.height / 820);
    model.scale.set(s * 0.92);
}

async function loadModel() {
    try {
        var L2D = window.Live2DModel || Live2DModel;
        model = await L2D.from(
            'qiuqiu://asset/models/qiuqiu/female_01Arkit_6.model3.json',
            { autoUpdate: true, autoInteract: false }
        );
        app.stage.addChild(model);
        resizeModel();
        window.addEventListener('resize', resizeModel);
        window.modelReady = true;

        if (window.flutter_inappwebview) {
            window.flutter_inappwebview.callHandler('onModelReady');
        }
    } catch(e) {
        console.error('Live2D load error:', e);
        if (window.flutter_inappwebview) {
            window.flutter_inappwebview.callHandler('onModelError', String(e));
        }
    }
}

function setExpression(name) {
    var idx = exprMap[name] || 0;
    try { if (model) model.expression(idx); } catch(e) {}
}

function playMotion(name) {
    if (!model) return;
    var map = {
        hello:['hello',0], cheer:['idle',1], celebrate:['celebrate',0], miss:['miss',0],
        complain:['complain',0], analysis:['analysis',0], tense:['tense',0],
        agree:['agree',0], wave:['wave',0], idle:['idle',0], listen:['listen',0],
        focus:['tense',0], speak:['speak',0], think:['think',0],
        hold:['tense',0], settle:['idle',0], slump:['miss',0]
    };
    var m = map[name];
    if (m) try { model.motion(m[0], m[1], 3); } catch(e) {}
}

var lipsyncState = null;

function setMouthValue(value) {
    mouthValue = Math.max(0, Math.min(1, Number(value) || 0));
    if (!model) return;
    try { model.internalModel.coreModel.setParameterValueById('ParamJawOpen', mouthValue); } catch(e) {}
    try { model.internalModel.coreModel.setParameterValueById('ParamMouthOpenY', mouthValue); } catch(e) {}
    try { model.internalModel.coreModel.setParameterValueById('ParamMouthForm', mouthValue > 0.05 ? 0.35 : 0); } catch(e) {}
}

function setLipsyncTimeline(payload) {
    if (!payload || !Array.isArray(payload.frames) || !payload.frames.length) {
        lipsyncState = null;
        setMouthValue(0);
        return;
    }
    lipsyncState = {
        traceId: payload.traceId || '',
        deliveryKey: payload.deliveryKey || '',
        segmentIndex: Number(payload.segmentIndex) || 0,
        frameMs: Math.max(10, Number(payload.frameMs) || 20),
        frames: payload.frames.slice(),
        startedAt: 0,
        pausedAt: 0,
        paused: false,
        active: false
    };
}

function startLipsync(segmentIndex, clockOffsetMs) {
    if (!lipsyncState) return;
    if (segmentIndex !== undefined && segmentIndex !== null && Number(segmentIndex) !== lipsyncState.segmentIndex) return;
    lipsyncState.active = true;
    lipsyncState.paused = false;
    lipsyncState.startedAt = performance.now() - Math.max(0, Number(clockOffsetMs) || 0);
}

function pauseLipsync() {
    if (!lipsyncState || !lipsyncState.active || lipsyncState.paused) return;
    lipsyncState.paused = true;
    lipsyncState.pausedAt = performance.now();
}

function resumeLipsync(clockOffsetMs) {
    if (!lipsyncState || !lipsyncState.paused) return;
    lipsyncState.startedAt = performance.now() - Math.max(0, Number(clockOffsetMs) || 0);
    lipsyncState.paused = false;
}

function stopLipsync() {
    lipsyncState = null;
    setMouthValue(0);
}

function setSpeaking(v) {
    speaking = v;
    if (v) {
        document.body.dataset.speaking = 'true';
    } else {
        lipsyncState = null;
        setMouthValue(0);
    }
}

setInterval(function() {
    if (!model) return;
    var target = 0;
    if (lipsyncState && lipsyncState.active && !lipsyncState.paused) {
        var elapsed = performance.now() - lipsyncState.startedAt;
        var frameIndex = Math.floor(elapsed / lipsyncState.frameMs);
        if (frameIndex >= 0 && frameIndex < lipsyncState.frames.length) {
            target = Math.max(0, Math.min(100, Number(lipsyncState.frames[frameIndex]) || 0)) / 100;
        }
    }
    mouthValue += (target - mouthValue) * 0.45;
    setMouthValue(mouthValue);
}, 20);

window.setLipsyncTimeline = setLipsyncTimeline;
window.startLipsync = startLipsync;
window.pauseLipsync = pauseLipsync;
window.resumeLipsync = resumeLipsync;
window.stopLipsync = stopLipsync;

loadModel();
</script>
</body>
</html>
''';
}
