import { pinyin } from './pinyin-pro/index.mjs';

const VOWELS = ['A', 'I', 'U', 'E', 'O'];

// Inverse physical mesh calibration measured directly on `a_cute_girl.vrm` Face.baked morph targets:
// raw max displacements at weight=1.0 are a=12.5mm, i=10.9mm, e=16.2mm, u=16.7mm, o=23.4mm.
// Boosting A/I and gently taming O gives balanced, clearly readable mouth shapes across all 5 vowels.
export const VOWEL_CALIBRATION = {
  A: 1.22,
  I: 1.25,
  U: 0.94,
  E: 1.05,
  O: 0.84,
};

const DIGIT_ZH = ['零', '一', '二', '三', '四', '五', '六', '七', '八', '九'];
const LETTER_VOWELS = {
  A: 'ei',
  B: 'bi',
  C: 'si',
  D: 'di',
  E: 'yi',
  F: 'ai',
  G: 'ji',
  H: 'ai',
  I: 'ai',
  J: 'zhe',
  K: 'ke',
  L: 'ai',
  M: 'ai',
  N: 'en',
  O: 'ou',
  P: 'pi',
  Q: 'kiu',
  R: 'a',
  S: 'ai',
  T: 'ti',
  U: 'you',
  V: 'vi',
  W: 'da',
  X: 'ai',
  Y: 'wai',
  Z: 'zi',
};

function clamp(v, lo, hi) {
  return Math.max(lo, Math.min(hi, v));
}

function emptyShape() {
  return { A: 0, I: 0, U: 0, E: 0, O: 0 };
}

function shapeOf(map) {
  return {
    A: map.A || 0,
    I: map.I || 0,
    U: map.U || 0,
    E: map.E || 0,
    O: map.O || 0,
  };
}

function lerpShape(a, b, t, out) {
  const k = clamp(t, 0, 1);
  for (const v of VOWELS) {
    out[v] = a[v] + (b[v] - a[v]) * k;
  }
  return out;
}

function numberToZh(numStr) {
  if (!numStr) return '';
  if (numStr.length > 4 || /^0\d+/.test(numStr)) {
    return Array.from(numStr, (d) => DIGIT_ZH[Number(d)] || '').join('');
  }
  const n = Number(numStr);
  if (!Number.isFinite(n) || n === 0) return '零';
  const units = ['', '十', '百', '千'];
  const digits = Array.from(String(n), Number);
  let out = '';
  let zeroPending = false;
  for (let i = 0; i < digits.length; i += 1) {
    const d = digits[i];
    const pos = digits.length - 1 - i;
    if (d === 0) {
      zeroPending = true;
    } else {
      if (zeroPending) {
        out += '零';
        zeroPending = false;
      }
      if (!(n >= 10 && n < 20 && pos === 1 && d === 1)) {
        out += DIGIT_ZH[d];
      }
      out += units[pos];
    }
  }
  return out || '零';
}

// Strip tags/markdown and expand common numbers & percentages for Chinese speech alignment.
export function normalizeSpeechText(raw) {
  let s = String(raw || '');
  s = s.replace(/\[\[\s*[a-z]+\s*\]\]/gi, '');
  s = s.replace(/⟦E\d+⟧|\[E\d+\]/gi, '');
  s = s.replace(/<g:[a-z_-]+>/gi, '');
  s = s.replace(/```[\s\S]*?```/g, ' ');
  s = s.replace(/[#*`>_~]/g, '');
  // Percentages like 95% -> 百分之九十五
  s = s.replace(/(\d+(?:\.\d+)?)\s*%/g, (_, num) => `百分之${num}`);
  // Decimals like 3.14 -> 三点一四
  s = s.replace(/(\d+)\.(\d+)/g, (_, intPart, decPart) => {
    const intZh = numberToZh(intPart);
    const decZh = Array.from(decPart, (d) => DIGIT_ZH[Number(d)] || '').join('');
    return `${intZh}点${decZh}`;
  });
  // Integers
  s = s.replace(/\d+/g, (m) => numberToZh(m));
  return s.replace(/\s+/g, ' ').trim();
}

// Map Chinese initial + final (normalized lowercase, `v` -> `ü`) to a start/end VRM 5-vowel shape.
export function mapFinalToShapes(initial = '', finalRaw = '') {
  const init = String(initial || '').toLowerCase();
  let fin = String(finalRaw || '').toLowerCase().replace(/v/g, 'ü');

  // After j/q/x/y, orthographical `u` is actually palatal `ü`
  if (/^[jqxy]$/.test(init)) {
    if (fin === 'u') fin = 'ü';
    else if (fin === 'ue') fin = 'üe';
    else if (fin === 'un') fin = 'ün';
    else if (fin === 'uan') fin = 'üan';
  }

  let start = shapeOf({ E: 0.55 });
  let end = null;
  let weight = 1.0;

  if (fin === 'a' || fin === 'ia' || fin === 'ua' || fin === 'ang' || fin === 'iang' || fin === 'uang') {
    start = fin === 'ia'
      ? shapeOf({ I: 0.45, A: 0.55 })
      : fin === 'ua'
        ? shapeOf({ U: 0.45, A: 0.55 })
        : shapeOf({ A: 0.96 });
    if (fin === 'ia' || fin === 'ua' || fin === 'iang' || fin === 'uang') {
      end = shapeOf({ A: 0.92 });
    }
    weight = 1.15;
  } else if (fin === 'ai' || fin === 'uai') {
    start = fin === 'uai' ? shapeOf({ U: 0.35, A: 0.65 }) : shapeOf({ A: 0.92 });
    end = shapeOf({ I: 0.72 });
    weight = 1.18;
  } else if (fin === 'ao' || fin === 'iao') {
    start = fin === 'iao' ? shapeOf({ I: 0.3, A: 0.7 }) : shapeOf({ A: 0.92 });
    end = shapeOf({ O: 0.85 });
    weight = 1.18;
  } else if (fin === 'an' || fin === 'uan') {
    start = fin === 'uan' ? shapeOf({ U: 0.4, A: 0.6 }) : shapeOf({ A: 0.84 });
    end = shapeOf({ A: 0.58, E: 0.22 });
    weight = 1.1;
  } else if (fin === 'ian' || fin === 'üan') {
    start = fin === 'üan' ? shapeOf({ U: 0.4, E: 0.45 }) : shapeOf({ I: 0.3, E: 0.6 });
    end = shapeOf({ A: 0.55, E: 0.3 });
    weight = 1.12;
  } else if (fin === 'o' || fin === 'uo') {
    start = fin === 'uo' ? shapeOf({ U: 0.45, O: 0.5 }) : shapeOf({ O: 0.9 });
    if (fin === 'uo') end = shapeOf({ O: 0.88 });
    weight = 1.05;
  } else if (fin === 'ou' || fin === 'iu') {
    start = fin === 'iu' ? shapeOf({ I: 0.35, O: 0.6 }) : shapeOf({ O: 0.88 });
    end = shapeOf({ U: 0.82 });
    weight = 1.1;
  } else if (fin === 'e') {
    start = shapeOf({ E: 0.62 });
    weight = /^(d|l|t|n|z|m)$/.test(init) ? 0.78 : 0.95; // particles like 的/了/着 are shorter
  } else if (fin === 'ie' || fin === 'üe') {
    start = fin === 'üe' ? shapeOf({ U: 0.52, I: 0.22 }) : shapeOf({ I: 0.72 });
    end = shapeOf({ E: 0.78 });
    weight = 1.08;
  } else if (fin === 'ei' || fin === 'ui') {
    start = fin === 'ui' ? shapeOf({ U: 0.45, E: 0.42 }) : shapeOf({ E: 0.76 });
    end = shapeOf({ I: 0.72 });
    weight = 1.08;
  } else if (fin === 'en' || fin === 'eng') {
    start = shapeOf({ E: 0.52 });
    weight = 0.98;
  } else if (fin === 'i' || fin === 'in' || fin === 'ing') {
    const apical = /^(z|c|s|zh|ch|sh|r)$/.test(init) && fin === 'i';
    start = apical ? shapeOf({ I: 0.56, E: 0.2 }) : shapeOf({ I: 0.84 });
    weight = fin === 'ing' ? 1.02 : 0.88;
  } else if (fin === 'u' || fin === 'un' || fin === 'ong' || fin === 'iong') {
    start = fin === 'iong' ? shapeOf({ I: 0.25, U: 0.72 }) : shapeOf({ U: 0.86 });
    weight = fin === 'ong' || fin === 'iong' ? 1.08 : 0.92;
  } else if (fin === 'ü' || fin === 'ün') {
    start = shapeOf({ U: 0.68, I: 0.26 });
    weight = 0.95;
  } else if (fin === 'er') {
    start = shapeOf({ E: 0.65 });
    end = shapeOf({ A: 0.55 });
    weight = 1.0;
  }

  return {
    startShape: start,
    endShape: end || start,
    isDiphthong: Boolean(end),
    weight,
  };
}

// Classify Mandarin initial consonant into a natural articulatory onset posture.
// Note: BreezeBlue's neural codec `word_timestamps` mark `start` right at the voiced vowel burst
// (after consonant closure), so bilabial closure (b/p/m) happens in the [-50ms, +10ms] pre-burst window
// rather than eating 80ms out of the active vowel nucleus!
function resolveConsonantOnset(init) {
  if (!init) {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0, onsetShape: null };
  }
  if (init === 'b' || init === 'p' || init === 'm') {
    return { isBilabial: true, onsetCloseFrac: 0.18, onsetFrac: 0.08, onsetShape: emptyShape() };
  }
  if (init === 'f') {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0.1, onsetShape: shapeOf({ I: 0.28, U: 0.12 }) };
  }
  if (/^(j|q|x|z|c|s|zh|ch|sh|r|d|t|n|l)$/.test(init)) {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0.08, onsetShape: shapeOf({ I: 0.36, E: 0.22 }) };
  }
  if (/^(g|k|h)$/.test(init)) {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0.08, onsetShape: shapeOf({ E: 0.38, A: 0.18 }) };
  }
  if (init === 'w') {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0.1, onsetShape: shapeOf({ U: 0.56 }) };
  }
  if (init === 'y') {
    return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0.1, onsetShape: shapeOf({ I: 0.52 }) };
  }
  return { isBilabial: false, onsetCloseFrac: 0, onsetFrac: 0, onsetShape: null };
}

// Convert Chinese/mixed text into an ordered syllable & pause token list.
export function textToSyllables(rawText) {
  const clean = normalizeSpeechText(rawText);
  if (!clean) return [];

  const tokens = pinyin(clean, { type: 'all', toneType: 'none', v: true });
  const syllables = [];

  for (let i = 0; i < tokens.length; i += 1) {
    const tk = tokens[i];
    const ch = tk.origin || '';
    if (tk.isZh) {
      const init = (tk.initial || '').toLowerCase();
      const mapped = mapFinalToShapes(init, tk.final || '');
      const onset = resolveConsonantOnset(init);
      syllables.push({
        kind: 'syllable',
        char: ch,
        pinyin: tk.pinyin || '',
        initial: init,
        final: tk.final || '',
        ...onset,
        ...mapped,
      });
      continue;
    }

    if (/[，,、；;。！？!?：:\n]/.test(ch)) {
      const prev = syllables[syllables.length - 1];
      const strong = /[。！？!?\n]/.test(ch);
      if (prev && prev.kind === 'pause') {
        prev.pauseWeight += strong ? 1.8 : 1.0;
      } else if (syllables.length > 0) {
        syllables.push({
          kind: 'pause',
          char: ch,
          pauseWeight: strong ? 1.8 : 1.0,
        });
      }
      continue;
    }

    // Group consecutive ASCII letters into coarse vowel syllables
    if (/[A-Za-z]/.test(ch)) {
      let word = ch;
      while (i + 1 < tokens.length && !tokens[i + 1].isZh && /[A-Za-z]/.test(tokens[i + 1].origin || '')) {
        i += 1;
        word += tokens[i].origin;
      }
      const upper = word.toUpperCase();
      if (upper.length <= 4 && upper === word) {
        // Acronym like RAG / LLM -> read letter by letter
        for (const l of upper) {
          const pseudo = LETTER_VOWELS[l] || 'e';
          const mapped = mapFinalToShapes('', pseudo);
          syllables.push({
            kind: 'syllable',
            char: l,
            pinyin: pseudo,
            initial: '',
            final: pseudo,
            onsetCloseFrac: l === 'B' || l === 'M' || l === 'P' ? 0.08 : 0,
            isBilabial: l === 'B' || l === 'M' || l === 'P',
            onsetShape: l === 'B' || l === 'M' || l === 'P' ? emptyShape() : null,
            ...mapped,
          });
        }
      } else {
        const matches = word.toLowerCase().match(/[aeiou]+/g) || ['e'];
        for (const v of matches) {
          const base = v[0] === 'a' ? 'a' : v[0] === 'i' ? 'i' : v[0] === 'u' ? 'u' : v[0] === 'o' ? 'o' : 'e';
          const mapped = mapFinalToShapes('', base);
          syllables.push({
            kind: 'syllable',
            char: word,
            pinyin: v,
            initial: '',
            final: base,
            onsetCloseFrac: 0,
            onsetShape: null,
            ...mapped,
          });
        }
      }
    }
  }

  // Trim trailing pause tokens
  while (syllables.length > 0 && syllables[syllables.length - 1].kind === 'pause') {
    syllables.pop();
  }
  return syllables;
}

// Analyze mono/stereo Float32Array samples or AudioBuffer into 100Hz RMS envelope + peaks.
export function analyzeAudioEnvelope(audioInput, sampleRate = 24000) {
  let mono;
  let sr = sampleRate;

  if (audioInput && typeof audioInput.getChannelData === 'function') {
    sr = audioInput.sampleRate || sampleRate;
    const ch0 = audioInput.getChannelData(0);
    if (audioInput.numberOfChannels > 1) {
      const ch1 = audioInput.getChannelData(1);
      mono = new Float32Array(ch0.length);
      for (let i = 0; i < ch0.length; i += 1) mono[i] = 0.5 * (ch0[i] + ch1[i]);
    } else {
      mono = ch0;
    }
  } else {
    mono = audioInput;
  }

  if (!mono || mono.length === 0) {
    return {
      frameDt: 0.01,
      duration: 0,
      rms: new Float32Array(0),
      openness: new Float32Array(0),
      peaks: [],
      voicedSpans: [],
      silenceGaps: [],
    };
  }

  const frameDt = 0.01; // 100 Hz envelope
  const hop = Math.max(1, Math.round(sr * frameDt));
  const win = Math.max(hop * 2, Math.round(sr * 0.025));
  const count = Math.max(1, Math.floor(mono.length / hop));
  const rms = new Float32Array(count);

  for (let f = 0; f < count; f += 1) {
    const start = Math.max(0, f * hop - Math.floor((win - hop) / 2));
    const end = Math.min(mono.length, start + win);
    let sumSq = 0;
    for (let i = start; i < end; i += 1) {
      const x = mono[i];
      sumSq += x * x;
    }
    rms[f] = Math.sqrt(sumSq / Math.max(1, end - start));
  }

  // Smooth raw RMS slightly to avoid micro-glitches while preserving syllable dips
  const smooth = new Float32Array(count);
  for (let f = 0; f < count; f += 1) {
    const a = rms[Math.max(0, f - 1)];
    const b = rms[f];
    const c = rms[Math.min(count - 1, f + 1)];
    smooth[f] = 0.25 * a + 0.5 * b + 0.25 * c;
  }

  // Find active speech reference (~90th percentile of voiced frames)
  const nonZero = Array.from(smooth).filter((v) => v > 0.008).sort((a, b) => a - b);
  const p90 = nonZero.length ? nonZero[Math.floor(nonZero.length * 0.9)] : 0.1;
  const noiseFloor = Math.min(0.014, p90 * 0.14);
  const refHigh = Math.max(p90, noiseFloor + 0.03);

  const openness = new Float32Array(count);
  for (let f = 0; f < count; f += 1) {
    const norm = clamp((smooth[f] - noiseFloor) / (refHigh - noiseFloor), 0, 1.15);
    openness[f] = clamp(Math.pow(norm, 0.62), 0, 1);
  }

  // Voiced spans & internal silence gaps
  const voicedSpans = [];
  let inSpan = false;
  let spanStart = 0;
  for (let f = 0; f < count; f += 1) {
    const active = openness[f] > 0.12;
    if (active && !inSpan) {
      inSpan = true;
      spanStart = f * frameDt;
    } else if (!active && inSpan) {
      // Allow tiny <=40ms dips inside a span
      let lookAheadActive = false;
      for (let k = 1; k <= 4 && f + k < count; k += 1) {
        if (openness[f + k] > 0.12) {
          lookAheadActive = true;
          break;
        }
      }
      if (!lookAheadActive) {
        voicedSpans.push({ start: spanStart, end: f * frameDt });
        inSpan = false;
      }
    }
  }
  if (inSpan) voicedSpans.push({ start: spanStart, end: count * frameDt });

  const silenceGaps = [];
  for (let i = 1; i < voicedSpans.length; i += 1) {
    const gStart = voicedSpans[i - 1].end;
    const gEnd = voicedSpans[i].start;
    if (gEnd - gStart >= 0.07) {
      silenceGaps.push({ start: gStart, end: gEnd, dur: gEnd - gStart, prevSpan: i - 1 });
    }
  }

  // Local syllable peaks (min 90ms spacing)
  const rawPeaks = [];
  for (let f = 1; f < count - 1; f += 1) {
    if (openness[f] > 0.24 && openness[f] >= openness[f - 1] && openness[f] >= openness[f + 1]) {
      rawPeaks.push({ frame: f, time: f * frameDt, energy: openness[f] });
    }
  }
  const peaks = [];
  const minFrames = 9; // 90 ms
  for (const p of rawPeaks) {
    const last = peaks[peaks.length - 1];
    if (last && p.frame - last.frame < minFrames) {
      if (p.energy > last.energy) peaks[peaks.length - 1] = p;
    } else {
      peaks.push(p);
    }
  }

  const totalVoiced = voicedSpans.reduce((s, sp) => s + (sp.end - sp.start), 0);
  const avgOpen = nonZero.length
    ? openness.reduce((s, v) => s + v, 0) / Math.max(1, count * 0.65)
    : 0.4;

  return {
    frameDt,
    duration: mono.length / sr,
    rms: smooth,
    openness,
    peaks,
    voicedSpans,
    silenceGaps,
    totalVoiced,
    avgOpen: Math.max(avgOpen, 0.25),
  };
}

function alignGroupToInterval(syls, start, end, detectedPeaks) {
  const n = syls.length;
  const spanDur = Math.max(0.05, end - start);
  const weights = syls.map((s) => s.weight || 1.0);
  const weightSum = weights.reduce((a, b) => a + b, 0) || n;

  // Expected normalized centers for each syllable
  const expected = [];
  let acc = 0;
  for (let i = 0; i < n; i += 1) {
    expected.push(start + ((acc + weights[i] * 0.5) / weightSum) * spanDur);
    acc += weights[i];
  }

  const groupPeaks = (detectedPeaks || []).filter((p) => p.time >= start - 0.03 && p.time <= end + 0.03);
  const centers = expected.slice();

  // Monotonic DP alignment when we have enough distinct peaks (fast/slurred speech falls back cleanly)
  if (groupPeaks.length >= Math.max(2, Math.floor(n * 0.55)) && groupPeaks.length >= n) {
    const m = groupPeaks.length;
    const dp = Array.from({ length: n }, () => new Float64Array(m).fill(Infinity));
    const prev = Array.from({ length: n }, () => new Int32Array(m).fill(-1));
    const scale = spanDur / n;

    for (let j = 0; j < m; j += 1) {
      dp[0][j] = Math.abs(groupPeaks[j].time - expected[0]) / scale;
    }
    for (let i = 1; i < n; i += 1) {
      let bestPrev = Infinity;
      let bestIdx = -1;
      for (let j = i; j < m; j += 1) {
        if (dp[i - 1][j - 1] < bestPrev) {
          bestPrev = dp[i - 1][j - 1];
          bestIdx = j - 1;
        }
        if (bestIdx >= 0) {
          const distCost = Math.abs(groupPeaks[j].time - expected[i]) / scale;
          dp[i][j] = bestPrev + distCost;
          prev[i][j] = bestIdx;
        }
      }
    }
    let endIdx = n - 1;
    let bestEnd = Infinity;
    for (let j = n - 1; j < m; j += 1) {
      if (dp[n - 1][j] < bestEnd) {
        bestEnd = dp[n - 1][j];
        endIdx = j;
      }
    }
    // Blend 65% DP peak center + 35% proportional anchor so fast runs stay smooth
    let cur = endIdx;
    for (let i = n - 1; i >= 0; i -= 1) {
      if (cur >= 0 && cur < m) {
        centers[i] = 0.65 * groupPeaks[cur].time + 0.35 * expected[i];
        cur = prev[i][cur];
      }
    }
  }

  // Convert centers into contiguous non-overlapping slots within [start, end]
  const timeline = [];
  for (let i = 0; i < n; i += 1) {
    const s = i === 0 ? start : 0.5 * (centers[i - 1] + centers[i]);
    const e = i === n - 1 ? end : 0.5 * (centers[i] + centers[i + 1]);
    timeline.push({
      ...syls[i],
      start: clamp(s, start, end),
      end: clamp(Math.max(e, s + 0.035), start, end),
    });
  }
  return timeline;
}

// Align text syllables/pauses against the audio envelope (or explicit timestamps if ever available).
export function alignSyllablesToAudio(tokens, env) {
  const duration = env?.duration || 0;
  if (!tokens.length || duration <= 0) {
    return { timeline: [], duration, env };
  }

  // Split tokens into phrase groups separated by punctuation pauses
  const groups = [];
  let curGroup = [];
  const pauses = [];
  for (const tk of tokens) {
    if (tk.kind === 'pause') {
      if (curGroup.length) {
        groups.push(curGroup);
        pauses.push(tk);
        curGroup = [];
      }
    } else {
      curGroup.push(tk);
    }
  }
  if (curGroup.length) groups.push(curGroup);
  if (!groups.length) return { timeline: [], duration, env };

  const spans = env.voicedSpans?.length
    ? env.voicedSpans
    : [{ start: 0.03, end: Math.max(0.1, duration - 0.04) }];
  const speechStart = spans[0].start;
  const speechEnd = spans[spans.length - 1].end;

  // Pick N-1 longest internal silence gaps to match N-1 punctuation pauses
  const gapNeeded = groups.length - 1;
  const chosenGaps = (env.silenceGaps || [])
    .slice()
    .sort((a, b) => b.dur - a.dur)
    .slice(0, gapNeeded)
    .sort((a, b) => a.start - b.start);

  const timeline = [];
  if (chosenGaps.length === gapNeeded && gapNeeded > 0) {
    const intervals = [];
    let s = speechStart;
    for (const g of chosenGaps) {
      intervals.push([s, Math.max(s + 0.05, g.start)]);
      s = g.end;
    }
    intervals.push([s, Math.max(s + 0.05, speechEnd)]);
    for (let i = 0; i < groups.length; i += 1) {
      timeline.push(...alignGroupToInterval(groups[i], intervals[i][0], intervals[i][1], env.peaks));
    }
  } else {
    // Fallback: allocate voiced spans proportionally across all syllables
    const allSyls = groups.flat();
    // If multiple voiced spans exist with tiny gaps, interpolate across [speechStart, speechEnd]
    timeline.push(...alignGroupToInterval(allSyls, speechStart, speechEnd, env.peaks));
  }

  // Detect stressed syllables (energy > 1.3x phrase average) for procedural head prosody
  const stressTimes = [];
  for (const item of timeline) {
    const midTime = 0.5 * (item.start + item.end);
    const f = clamp(Math.floor(midTime / env.frameDt), 0, Math.max(0, env.openness.length - 1));
    const e = env.openness[f] || 0;
    item.energy = e;
    if (e > (env.avgOpen || 0.3) * 1.25 && (!stressTimes.length || midTime - stressTimes[stressTimes.length - 1] >= 1.6)) {
      stressTimes.push(midTime);
    }
  }

  return {
    timeline,
    stressTimes,
    duration,
    env,
  };
}

const _shapeA = emptyShape();
const _shapeB = emptyShape();

function _evaluateSyllableAt(prev, cur, next, elapsedSec, envOpen, mouthScale, out, isStreaming = false) {
  const dur = Math.max(0.04, cur.end - cur.start);
  const u = clamp((elapsedSec - cur.start) / dur, 0, 1);

  // Bilabial (b/p/m):
  // - In streaming mode, BreezeBlue `word.start` is already at the post-closure burst, so only <=10ms stays closed
  //   (actual lip compression happens in [-50ms, 0ms] before `cur.start`).
  // - In offline DP mode, `cur.start` begins at span start, so `onsetCloseFrac` (~18%) closes lips cleanly.
  if (cur.isBilabial) {
    if (isStreaming ? elapsedSec - cur.start < 0.01 : u < cur.onsetCloseFrac) {
      return { targets: out, active: cur, total: 0 };
    }
  }

  // Consonant onset posture -> vowel nucleus / diphthong trajectory
  const onsetEnd = cur.onsetFrac || 0.14;
  if (cur.onsetShape && cur.onsetCloseFrac === 0 && u < onsetEnd) {
    lerpShape(cur.onsetShape, cur.startShape, u / Math.max(0.05, onsetEnd), _shapeA);
  } else if (cur.isDiphthong) {
    const glide = clamp((u - 0.24) / 0.56, 0, 1);
    lerpShape(cur.startShape, cur.endShape, glide, _shapeA);
  } else {
    for (const v of VOWELS) _shapeA[v] = cur.startShape[v];
  }

  // Q3: 25ms / 30% Syllable Dip between adjacent open syllables for crisp Mandarin articulation
  let dipScale = 1.0;
  if (prev && prev.kind === 'syllable' && cur.start - prev.end < 0.045 && cur.onsetCloseFrac === 0) {
    const dipWin = Math.min(0.026, dur * 0.34);
    const sinceStart = elapsedSec - cur.start;
    if (sinceStart >= 0 && sinceStart < dipWin && dipWin > 0.004) {
      const k = sinceStart / dipWin;
      dipScale = 0.7 + 0.3 * (k * k * (3 - 2 * k));
    }
  }

  // Coarticulation lookahead into the next syllable:
  // - If next syllable is bilabial (b/p/m), compress lips closed over the [-50ms, 0ms] pre-burst window!
  // - Otherwise gently blend toward the next vowel over the final 24ms.
  const rem = cur.end - elapsedSec;
  if (next && next.kind === 'syllable' && next.start - cur.end < 0.06) {
    if (next.isBilabial && rem < 0.05) {
      if (rem < 0.028) {
        return { targets: out, active: next, total: 0 };
      }
      const closeBlend = clamp((0.05 - rem) / 0.022, 0, 0.85);
      lerpShape(_shapeA, emptyShape(), closeBlend, _shapeB);
      for (const v of VOWELS) _shapeA[v] = _shapeB[v];
    } else if (!next.isBilabial && rem < 0.024) {
      const blend = clamp((0.024 - rem) / 0.024, 0, 0.36);
      lerpShape(_shapeA, next.onsetShape || next.startShape, blend, _shapeB);
      for (const v of VOWELS) _shapeA[v] = _shapeB[v];
    }
  }

  // Gentle taper at the end of a phrase before a pause or sentence end
  let tailScale = 1.0;
  const followedByPause = !next || next.kind === 'pause' || next.start - cur.end >= 0.06;
  if (followedByPause && rem < 0.035) {
    tailScale = clamp(0.28 + (rem / 0.035) * 0.72, 0.28, 1.0);
  }

  // Q2: 68% baseline clarity floor + ±25% prosodic RMS modulation + per-vowel VRM mesh calibration
  const amp = clamp(0.68 + clamp(envOpen, 0, 1.1) * 0.28, 0.65, 0.98) * dipScale * tailScale * mouthScale;
  const singleCap = clamp(0.96 * mouthScale, 0.4, 1.0);
  const maxSum = clamp(1.06 * mouthScale, 0.45, 1.22);
  let sum = 0;
  for (const v of VOWELS) {
    out[v] = clamp(_shapeA[v] * amp * (VOWEL_CALIBRATION[v] || 1.0), 0, singleCap);
    sum += out[v];
  }
  if (sum > maxSum && sum > 1e-5) {
    const k = maxSum / sum;
    for (const v of VOWELS) out[v] *= k;
    sum = maxSum;
  }

  return { targets: out, active: cur, total: sum };
}

export function sampleAlignedVowels(aligned, elapsedSec, mouthScale = 1.0, outTargets = null) {
  const out = outTargets || emptyShape();
  for (const v of VOWELS) out[v] = 0;
  if (!aligned || !aligned.timeline?.length || !aligned.env) {
    return { targets: out, active: null, total: 0 };
  }
  const { timeline, env } = aligned;
  if (elapsedSec < 0 || elapsedSec > aligned.duration + 0.04) {
    return { targets: out, active: null, total: 0 };
  }

  const f = clamp(Math.round(elapsedSec / env.frameDt), 0, Math.max(0, env.openness.length - 1));
  const envOpen = env.openness[f] || 0;
  if (envOpen <= 0.05) {
    return { targets: out, active: null, total: 0 };
  }

  // Locate active or nearest syllable
  let idx = timeline.findIndex((s) => elapsedSec >= s.start && elapsedSec <= s.end);
  if (idx === -1) {
    idx = timeline.findIndex((s) => Math.abs(elapsedSec - 0.5 * (s.start + s.end)) < 0.08);
  }
  if (idx === -1) {
    return { targets: out, active: null, total: 0 };
  }

  return _evaluateSyllableAt(
    idx > 0 ? timeline[idx - 1] : null,
    timeline[idx],
    timeline[idx + 1] || null,
    elapsedSec,
    envOpen,
    mouthScale,
    out,
  );
}

// Incremental word-timestamp + live PCM envelope lip-sync for BreezeBlue NDJSON streaming.
// Handles alternating audio/timestamp rows, multi-chunk split words, duplicate final summaries,
// intra-word Chinese syllable subdivision, explicit punctuation pauses, and known-text lookahead fallback.
export class StreamingWordLipSync {
  constructor({ sampleRate = 24000, frameDt = 0.01, text = '' } = {}) {
    this.sampleRate = sampleRate;
    this.frameDt = frameDt;
    this.hopSamples = Math.max(1, Math.round(sampleRate * frameDt));

    this.wordsByIndex = new Map(); // index -> { index, word, start, end, syllables }
    this.expectedTokens = text ? textToSyllables(text) : [];
    this.streamDone = false;
    this.timeline = []; // flat sorted syllable & pause spans (real + provisional lookahead)
    this.opennessFrames = [];
    this.audioDurationSec = 0;
    this.hasTimestamps = false;

    this._carrySamples = [];
    this._refPeak = 0.14; // calibrated default for BreezeBlue 24kHz female voice
    if (this.expectedTokens.length > 0) {
      this._rebuildTimeline();
    }
  }

  get isReady() {
    return this.hasTimestamps || this.timeline.length > 0;
  }

  markStreamDone() {
    if (this.streamDone) return;
    this.streamDone = true;
    this._rebuildTimeline();
  }

  appendPcmChunk(float32Samples) {
    if (!float32Samples || !float32Samples.length) return;
    const hop = this.hopSamples;
    const carry = this._carrySamples;
    const total = carry.length + float32Samples.length;
    let pos = 0;

    while (pos + hop <= total) {
      let sumSq = 0;
      let diffSq = 0;
      let prevS = pos > 0 ? (pos - 1 < carry.length ? carry[pos - 1] : float32Samples[pos - 1 - carry.length]) : 0;
      for (let i = 0; i < hop; i += 1) {
        const idx = pos + i;
        const s = idx < carry.length ? carry[idx] : float32Samples[idx - carry.length];
        sumSq += s * s;
        const d = s - prevS;
        diffSq += d * d;
        prevS = s;
      }
      const rms = Math.sqrt(sumSq / hop);
      // Pre-emphasized high-frequency RMS catches voiceless sibilants/fricatives (s/sh/x/q/f/t/k)
      // while remaining 0 during true inter-word / post-word silence!
      const hfRms = Math.sqrt(diffSq / hop);
      const speechEnergy = Math.max(rms, hfRms * 1.8);
      if (speechEnergy > 0.018) {
        const rate = speechEnergy > this._refPeak ? 0.16 : 0.025;
        this._refPeak = clamp(this._refPeak + (speechEnergy - this._refPeak) * rate, 0.05, 0.36);
      }
      // BreezeBlue inter-word silence is <= 0.0035 (-49 dBFS), whereas quiet voiceless fricatives / soft words are >= 0.008.
      const noiseFloor = Math.min(0.0045, this._refPeak * 0.04);
      const norm = clamp((speechEnergy - noiseFloor) / Math.max(0.025, this._refPeak - noiseFloor), 0, 1.15);
      this.opennessFrames.push(clamp(Math.pow(norm, 0.56), 0, 1));
      pos += hop;
    }

    // Preserve leftover < hop samples so frame timestamps never drift
    const nextCarry = [];
    for (let idx = pos; idx < total; idx += 1) {
      nextCarry.push(idx < carry.length ? carry[idx] : float32Samples[idx - carry.length]);
    }
    this._carrySamples = nextCarry;
    this.audioDurationSec = (this.opennessFrames.length * hop + nextCarry.length) / this.sampleRate;
  }

  ingestWordTimestamps(entries) {
    if (!Array.isArray(entries) || entries.length === 0) return;
    let changed = false;

    for (const item of entries) {
      if (!item || typeof item.index !== 'number') continue;
      const start = Number(item.start);
      const end = Number(item.end);
      if (!Number.isFinite(start) || !Number.isFinite(end)) continue;

      const word = String(item.word ?? '');
      const existing = this.wordsByIndex.get(item.index);
      if (!existing) {
        const parsed = textToSyllables(word).filter((tk) => tk.kind === 'syllable');
        this.wordsByIndex.set(item.index, {
          index: item.index,
          word,
          start,
          end: Math.max(end, start),
          syllables: parsed,
        });
        changed = true;
      } else {
        const nextStart = Math.min(existing.start, start);
        const nextEnd = Math.max(existing.end, end);
        if (nextStart !== existing.start || nextEnd !== existing.end) {
          existing.start = nextStart;
          existing.end = nextEnd;
          changed = true;
        }
        if (word && word !== existing.word) {
          existing.word = word;
          existing.syllables = textToSyllables(word).filter((tk) => tk.kind === 'syllable');
          changed = true;
        }
      }
    }

    if (changed) {
      this.hasTimestamps = true;
      this._rebuildTimeline();
    }
  }

  _rebuildTimeline() {
    const ordered = Array.from(this.wordsByIndex.values()).sort((a, b) => a.index - b.index);
    const flat = [];
    let realSylCount = 0;
    let realSylDurSum = 0;

    for (const entry of ordered) {
      const dur = Math.max(0, entry.end - entry.start);
      if (dur <= 0.001) continue;
      if (!entry.syllables.length) {
        // Explicit punctuation / pause span -> force mouth closed
        flat.push({
          kind: 'pause',
          char: entry.word,
          start: entry.start,
          end: entry.end,
        });
        continue;
      }

      let spanStart = entry.start;
      let spanEnd = entry.end;
      // Tighten padded leading/trailing dead silence inside BreezeBlue word spans using real PCM frames
      // so multi-character words (e.g. "导师", "清楚") subdivide over actual voiced audio, not trailing silence!
      if (this.opennessFrames.length > 0) {
        const f0 = clamp(Math.floor(spanStart / this.frameDt), 0, this.opennessFrames.length - 1);
        const maxCoveredSec = this.opennessFrames.length * this.frameDt;
        if (maxCoveredSec >= spanStart + 0.06) {
          const f1 = clamp(Math.ceil(Math.min(spanEnd, maxCoveredSec) / this.frameDt), f0, this.opennessFrames.length - 1);
          let firstVoiced = -1;
          let lastVoiced = -1;
          for (let f = f0; f <= f1; f += 1) {
            if (this.opennessFrames[f] > 0.06) {
              if (firstVoiced === -1) firstVoiced = f;
              lastVoiced = f;
            }
          }
          if (firstVoiced !== -1) {
            const tightStart = Math.max(spanStart, firstVoiced * this.frameDt - 0.015);
            if (tightStart - spanStart > 0.04) spanStart = tightStart;
            if (maxCoveredSec >= spanEnd - 0.01) {
              const tightEnd = Math.min(spanEnd, (lastVoiced + 1) * this.frameDt + 0.02);
              if (spanEnd - tightEnd > 0.04 && tightEnd > spanStart + 0.04) {
                spanEnd = tightEnd;
              }
            }
          }
        }
      }

      const activeDur = Math.max(0.03, spanEnd - spanStart);
      const weights = entry.syllables.map((s) => s.weight || 1.0);
      const wSum = weights.reduce((a, b) => a + b, 0) || entry.syllables.length;
      let cursor = spanStart;
      for (let i = 0; i < entry.syllables.length; i += 1) {
        const sliceDur = (weights[i] / wSum) * activeDur;
        const end = i === entry.syllables.length - 1 ? spanEnd : cursor + sliceDur;
        flat.push({
          ...entry.syllables[i],
          start: cursor,
          end,
          provisional: false,
        });
        realSylCount += 1;
        realSylDurSum += Math.max(0.04, end - cursor);
        cursor = end;
      }
    }

    // Q4: When streaming NDJSON delivers audio chunks slightly ahead of the next word_timestamps line,
    // provisionally project the next 1-3 known syllables at the observed speaking pace; seamlessly
    // overwritten as soon as the real timestamp line arrives (or removed when stream finishes).
    if (!this.streamDone && this.expectedTokens.length > 0) {
      const avgSylDur = realSylCount >= 2 ? clamp(realSylDurSum / realSylCount, 0.13, 0.26) : 0.18;
      let seenSyls = 0;
      let tokIdx = 0;
      while (tokIdx < this.expectedTokens.length && seenSyls < realSylCount) {
        if (this.expectedTokens[tokIdx].kind === 'syllable') seenSyls += 1;
        tokIdx += 1;
      }
      if (flat.length > 0 && flat[flat.length - 1].kind === 'pause') {
        while (tokIdx < this.expectedTokens.length && this.expectedTokens[tokIdx].kind === 'pause') {
          tokIdx += 1;
        }
      }

      let cursor = flat.length > 0 ? flat[flat.length - 1].end : 0.03;
      let added = 0;
      while (tokIdx < this.expectedTokens.length && added < 3) {
        const tk = this.expectedTokens[tokIdx++];
        if (tk.kind === 'pause') {
          const pDur = 0.14 * (tk.pauseWeight || 1.0);
          flat.push({
            kind: 'pause',
            char: tk.char,
            start: cursor,
            end: cursor + pDur,
            provisional: true,
          });
          cursor += pDur;
        } else {
          const sDur = avgSylDur * clamp(tk.weight || 1.0, 0.75, 1.25);
          flat.push({
            ...tk,
            start: cursor,
            end: cursor + sDur,
            provisional: true,
          });
          cursor += sDur;
          added += 1;
        }
      }
    }

    this.timeline = flat;
  }

  sample(elapsedSec, mouthScale = 1.0, outTargets = null) {
    const out = outTargets || emptyShape();
    for (const v of VOWELS) out[v] = 0;
    if (!this.timeline.length || elapsedSec < 0) {
      return { targets: out, active: null, total: 0 };
    }

    let envOpen = 0.65;
    let localMaxOpen = 0.65;
    if (this.opennessFrames.length > 0) {
      const maxIdx = this.opennessFrames.length - 1;
      const f = clamp(Math.round(elapsedSec / this.frameDt), 0, maxIdx);
      const prev = this.opennessFrames[Math.max(0, f - 1)];
      const curE = this.opennessFrames[f];
      envOpen = 0.25 * prev + 0.75 * curE;

      localMaxOpen = 0;
      for (let k = Math.max(0, f - 2); k <= Math.min(maxIdx, f + 2); k += 1) {
        if (this.opennessFrames[k] > localMaxOpen) localMaxOpen = this.opennessFrames[k];
      }
      // True acoustic silence across [-20ms, +20ms] -> close mouth immediately (eliminates 150-250ms silent overhang!)
      if (localMaxOpen <= 0.045) {
        return { targets: out, active: null, total: 0 };
      }
    }

    let idx = this.timeline.findIndex((s) => elapsedSec >= s.start && elapsedSec <= s.end);

    // If audio burst started up to 95ms BEFORE BreezeBlue's late token `start` (e.g. after a pause or trimmed gap),
    // snap immediately to that upcoming syllable as soon as real acoustic voice energy appears!
    if (idx === -1 || this.timeline[idx].kind === 'pause') {
      if (localMaxOpen > 0.16) {
        const upcomingIdx = this.timeline.findIndex(
          (s) => s.kind === 'syllable' && s.start > elapsedSec && s.start - elapsedSec <= 0.095,
        );
        if (upcomingIdx !== -1) {
          const nextSyl = this.timeline[upcomingIdx];
          // Respect pre-burst lip compression right before bilabials (b/p/m)
          if (nextSyl.isBilabial && nextSyl.start - elapsedSec > 0.008) {
            return { targets: out, active: nextSyl, total: 0 };
          }
          return _evaluateSyllableAt(
            upcomingIdx > 0 ? this.timeline[upcomingIdx - 1] : null,
            nextSyl,
            this.timeline[upcomingIdx + 1] || null,
            Math.max(elapsedSec, nextSyl.start + 0.012),
            envOpen,
            mouthScale,
            out,
            true,
          );
        }
      }
      return { targets: out, active: null, total: 0 };
    }

    const cur = this.timeline[idx];
    if (cur.provisional && this.opennessFrames.length > 0 && envOpen <= 0.05) {
      return { targets: out, active: null, total: 0 };
    }

    return _evaluateSyllableAt(
      idx > 0 ? this.timeline[idx - 1] : null,
      cur,
      this.timeline[idx + 1] || null,
      elapsedSec,
      envOpen,
      mouthScale,
      out,
      true,
    );
  }
}
