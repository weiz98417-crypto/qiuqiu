import assert from 'node:assert/strict';
import test from 'node:test';
import { StreamingWordLipSync, textToSyllables } from '../../client/assets/live2d/vendor/lipsync-text.js';

test('textToSyllables parses Chinese football phrases with bilabials and vowels', () => {
  const syls = textToSyllables('巴萨破门！').filter((t) => t.kind === 'syllable');
  assert.equal(syls.length, 4, 'expected 4 syllables for 巴萨破门');
  assert.equal(syls[0].isBilabial, true, '巴 starts with bilabial b');
  assert.equal(syls[2].isBilabial, true, '破 starts with bilabial p');
  assert.equal(syls[3].isBilabial, true, '门 starts with bilabial m');
});

test('StreamingWordLipSync samples non-zero vowel weights during active word timestamps and closes on pause', () => {
  const ls = new StreamingWordLipSync('好球！');
  ls.ingestWordTimestamps([
    { index: 0, word: '好', start: 0.0, end: 0.25 },
    { index: 1, word: '球', start: 0.25, end: 0.55 },
  ]);
  const pcm = new Float32Array(24000 * 0.6);
  for (let i = 0; i < pcm.length; i++) pcm[i] = 0.25 * Math.sin((2 * Math.PI * 220 * i) / 24000);
  ls.appendPcmChunk(pcm);
  ls.markStreamDone();

  const mid = ls.sample(0.15);
  const v = mid.targets;
  const sumMid = v.A + v.I + v.U + v.E + v.O;
  assert.ok(sumMid > 0.05, `expected non-zero vowel weights at 0.15s, got ${JSON.stringify(mid)}`);

  const after = ls.sample(1.2);
  const vAfter = after.targets;
  const sumAfter = vAfter.A + vAfter.I + vAfter.U + vAfter.E + vAfter.O;
  assert.ok(sumAfter < 0.05, `expected closed mouth after speech end, got ${JSON.stringify(after)}`);
});
