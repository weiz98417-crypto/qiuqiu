import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { runInNewContext } from 'node:vm';

async function playbackAdapter() {
  const source = await readFile(new URL('../../client/lib/services/audio_player_web.dart', import.meta.url), 'utf8');
  const script = source.match(/_runJavaScript\('''([\s\S]*?)'''\);/)[1]
    .replaceAll('$encodedTraceId', '"trace"')
    .replaceAll('$encodedDeliveryKey', '"delivery"')
    .replaceAll('$generation', '1')
    .replaceAll('${jsonEncode(source)}', '"data:audio/wav;base64,fixture"')
    .replaceAll('\\\\', '\\');
  const bridge = { textContent: 'null' };
  const players = [];
  const context = {
    window: {},
    document: { getElementById: () => bridge, addEventListener() {} },
    Audio: class {
      constructor() { players.push(this); }
      play() { return new Promise((resolve, reject) => { this.reject = reject; }); }
      pause() {}
    },
  };
  return { bridge, players, context, play: () => runInNewContext(script, context) };
}

test('cancelled web playback cannot restore autoplay pending or publish late events', async () => {
  const adapter = await playbackAdapter();
  adapter.play();
  const previous = adapter.players[0];
  const latePlay = previous.onplay;
  const lateEnded = previous.onended;
  adapter.play();
  const current = adapter.players[1];
  previous.reject({ name: 'NotAllowedError' });
  await Promise.resolve();
  latePlay();
  lateEnded();
  assert.equal(adapter.context.window.__qAudio, current);
  assert.equal(adapter.context.window.__qAudioPending, undefined);
  assert.equal(adapter.context.window.__qAudioState, undefined);
  assert.equal(adapter.bridge.textContent, 'null');
});

test('current web autoplay rejection remains recoverable and terminal events emit once', async () => {
  const adapter = await playbackAdapter();
  adapter.play();
  const current = adapter.players[0];
  current.reject({ name: 'NotAllowedError' });
  await Promise.resolve();
  assert.equal(adapter.context.window.__qAudioPending, current);
  current.onplay();
  current.onended();
  current.onended();
  const states = adapter.bridge.textContent.trim().split('\n').map(line => JSON.parse(line).state);
  assert.deepEqual(states, ['blocked', 'started', 'ended']);
  assert.equal(adapter.context.window.__qAudioPending, null);
});

test('web recorder has bounded pre-roll and recording duration', async () => {
  const html = await readFile(
    new URL('../../client/web/index.html', import.meta.url),
    'utf8',
  );

  assert.match(html, /maxPreRollBytes=16000\*2/);
  assert.match(html, /preRoll\.shift\(\)/);
  assert.match(html, /maxRecordingBytes=16000\*2\*30/);
  assert.match(html, /recordedBytes>=maxRecordingBytes\)\{finish\(true\)/);
});
