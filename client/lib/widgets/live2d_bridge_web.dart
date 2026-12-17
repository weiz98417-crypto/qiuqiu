import 'dart:convert';

import 'package:web/web.dart' as web;

void configureLive2dSurface() {
  final script = web.HTMLScriptElement()
    ..text = '''
      (function() {
        function disablePointerCapture(root) {
          var frames = (root || document).querySelectorAll('iframe');
          for (var index = 0; index < frames.length; index++) {
            var frame = frames[index];
            if (frame.src && frame.src.indexOf('/live2d.html') !== -1) {
              frame.style.pointerEvents = 'none';
            }
          }
        }
        disablePointerCapture(document);
        if (!window.__qiuqiuLive2dPointerObserver) {
          window.__qiuqiuLive2dPointerObserver = new MutationObserver(function() {
            disablePointerCapture(document);
          });
          window.__qiuqiuLive2dPointerObserver.observe(document.body, {
            childList: true,
            subtree: true
          });
        }
      })();
    ''';
  final head = web.document.head;
  if (head == null) return;
  head.appendChild(script);
  script.remove();
}

void sendLive2dState({
  required String expression,
  required bool speaking,
  String? motion,
}) {
  final payload = jsonEncode({
    'type': 'qiuqiu-live2d-state',
    'expression': expression,
    'motion': motion,
    'speaking': speaking,
  });
  final script = web.HTMLScriptElement()
    ..text = '''
      (function() {
        var frames = document.querySelectorAll('iframe');
        for (var index = 0; index < frames.length; index++) {
          var frame = frames[index];
          if (frame.src && frame.src.indexOf('/live2d.html') !== -1 && frame.contentWindow) {
            // Live2D is a visual background. Let Flutter's controls layered
            // above the stage receive pointer events instead of the iframe.
            frame.style.pointerEvents = 'none';
            frame.contentWindow.postMessage($payload, '*');
          }
        }
      })();
    ''';
  final head = web.document.head;
  if (head == null) return;
  head.appendChild(script);
  script.remove();
}


void _postLive2dMessage(Map<String, dynamic> message) {
  final payload = jsonEncode(message);
  final script = web.HTMLScriptElement()
    ..text = '''
      (function() {
        var frames = document.querySelectorAll('iframe');
        for (var index = 0; index < frames.length; index++) {
          var frame = frames[index];
          if (frame.src && frame.src.indexOf('/live2d.html') !== -1 && frame.contentWindow) {
            frame.style.pointerEvents = 'none';
            frame.contentWindow.postMessage($payload, '*');
          }
        }
      })();
    ''';
  final head = web.document.head;
  if (head == null) return;
  head.appendChild(script);
  script.remove();
}

void sendLipsyncTimeline({
  required String traceId,
  required String deliveryKey,
  required int segmentIndex,
  required Map<String, dynamic> timeline,
}) {
  _postLive2dMessage({
    'type': 'qiuqiu-lipsync-timeline',
    'traceId': traceId,
    'deliveryKey': deliveryKey,
    'segmentIndex': segmentIndex,
    'frameMs': timeline['frameMs'] ?? 20,
    'frames': timeline['frames'] ?? const <int>[],
    'durationMs': timeline['durationMs'] ?? 0,
  });
}

void sendLipsyncStart({
  required int segmentIndex,
  int clockOffsetMs = 0,
}) {
  _postLive2dMessage({
    'type': 'qiuqiu-lipsync-start',
    'segmentIndex': segmentIndex,
    'clockOffsetMs': clockOffsetMs,
  });
}

void sendLipsyncPause() {
  _postLive2dMessage({'type': 'qiuqiu-lipsync-pause'});
}

void sendLipsyncResume({int clockOffsetMs = 0}) {
  _postLive2dMessage({
    'type': 'qiuqiu-lipsync-resume',
    'clockOffsetMs': clockOffsetMs,
  });
}

void sendLipsyncStop() {
  _postLive2dMessage({'type': 'qiuqiu-lipsync-stop'});
}
