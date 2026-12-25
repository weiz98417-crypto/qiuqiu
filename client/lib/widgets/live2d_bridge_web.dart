import 'dart:convert';

import 'package:web/web.dart' as web;

import '../services/presentation_state.dart';

void configureLive2dSurface() {
  final script = web.HTMLScriptElement()
    ..text = '''
      (function() {
        var status = document.getElementById('__qiuqiuLive2dStatus');
        if (!status) {
          status = document.createElement('div');
          status.id = '__qiuqiuLive2dStatus';
          status.style.display = 'none';
          document.body.appendChild(status);
        }
        status.textContent = 'loading';
        if (!window.__qiuqiuLive2dStatusListener) {
          window.__qiuqiuLive2dStatusListener = function(event) {
            var frames = document.querySelectorAll('iframe');
            var matches = Array.from(frames).some(function(frame) {
              return frame.src && frame.src.indexOf('/live2d.html') !== -1 && event.source === frame.contentWindow;
            });
            if (!matches || !event.data) return;
            if (event.data.type === 'qiuqiu-live2d-ready') status.textContent = 'ready';
            if (event.data.type === 'qiuqiu-live2d-failed') status.textContent = 'failed';
          };
          window.addEventListener('message', window.__qiuqiuLive2dStatusListener);
        }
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

void sendLive2dState(PresentationCommand command) {
  final payload = jsonEncode({
    'type': 'qiuqiu-live2d-state',
    ...command.toJson(),
  });
  _postToLive2dFrame(payload);
}

/// Hands the current TTS reply audio (as a data URL) to the Live2D iframe for
/// lip-sync analysis; playback itself stays in the top-window player.
void sendLive2dAudio(String dataUrl) {
  final payload = jsonEncode({
    'type': 'qiuqiu-live2d-audio',
    'audio': dataUrl,
  });
  _postToLive2dFrame(payload);
}

/// Hands sentence text, BreezeBlue word timestamps, and optional 24kHz PCM16
/// chunks to the Live2D iframe for precision Chinese text-driven lip sync.
void sendLive2dWords(String text, List<Map<String, dynamic>> wordTimestamps, {String? pcmBase64}) {
  final payload = jsonEncode({
    'type': 'qiuqiu-live2d-words',
    'text': text,
    'wordTimestamps': wordTimestamps,
    if (pcmBase64 != null && pcmBase64.isNotEmpty) 'pcmBase64': pcmBase64,
  });
  _postToLive2dFrame(payload);
}

/// Starts/stops lip-sync analysis in the Live2D iframe.
void sendLive2dLipSyncCommand(String command) {
  final payload = jsonEncode({
    'type': 'qiuqiu-live2d-lipsync',
    'command': command,
  });
  _postToLive2dFrame(payload);
}

void releaseLive2dSurface() {
  _postToLive2dFrame(jsonEncode({'type': 'qiuqiu-live2d-release'}));
  final script = web.HTMLScriptElement()
    ..text = '''
      if (window.__qiuqiuLive2dPointerObserver) {
        window.__qiuqiuLive2dPointerObserver.disconnect();
        window.__qiuqiuLive2dPointerObserver = null;
      }
      if (window.__qiuqiuLive2dStatusListener) {
        window.removeEventListener('message', window.__qiuqiuLive2dStatusListener);
        window.__qiuqiuLive2dStatusListener = null;
      }
      var status = document.getElementById('__qiuqiuLive2dStatus');
      if (status) status.remove();
    ''';
  web.document.head?.appendChild(script);
  script.remove();
}

String? live2dSurfaceStatus() =>
    web.document.getElementById('__qiuqiuLive2dStatus')?.textContent;

void _postToLive2dFrame(String payload) {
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
