import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { redactObject, redactText } from './evals/redact.mjs';

if (process.env.QIUQIU_EVAL_REAL_PROVIDER !== '1' || (process.env.QIUQIU_EVAL_REAL_CONFIRM !== '1' && !process.argv.includes('--confirm-real'))) {
  console.error(JSON.stringify({ ok: false, error: 'mimo voice smoke is opt-in only: set QIUQIU_EVAL_REAL_PROVIDER=1 and QIUQIU_EVAL_REAL_CONFIRM=1 or pass --confirm-real' }, null, 2));
  process.exit(1);
}
const budgetUsd = Number.parseFloat(process.env.QIUQIU_EVAL_REAL_BUDGET_USD ?? '2');
if (!Number.isFinite(budgetUsd) || budgetUsd <= 0) {
  console.error(JSON.stringify({ ok: false, error: 'QIUQIU_EVAL_REAL_BUDGET_USD must be greater than 0' }, null, 2));
  process.exit(1);
}
const key = process.env.MIMO_API_KEY;
if (!key) {
  console.error(JSON.stringify({ ok: false, error: 'MIMO_API_KEY is required' }, null, 2));
  process.exit(1);
}

const url = `${process.env.MIMO_BASE_URL || 'https://api.xiaomimimo.com/v1'}/chat/completions`;
const sampleText = Buffer.from('e5889ae6898de8bf99e79083e698afe6b395e6af94e5ae89e58aa9e694bbefbc8ce4ba9ae9a9ace5b094e58f82e4b88ee7ad96e58aa8e38082', 'hex').toString('utf8');

async function post(payload) {
  const started = Date.now();
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'api-key': key, 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  const text = await res.text();
  let json;
  try {
    json = JSON.parse(text);
  } catch {
    json = { raw: text.slice(0, 300) };
  }
  return { ok: res.ok, status: res.status, ms: Date.now() - started, json };
}

function messageText(json) {
  const message = json?.choices?.[0]?.message || {};
  return message.content || message.reasoning_content || '';
}

const tts = await post({
  model: 'mimo-v2.5-tts',
  messages: [{ role: 'assistant', content: sampleText }],
  audio: { format: 'wav', voice: process.env.MIMO_VOICE || 'Chloe' },
});

const audio = tts.json?.choices?.[0]?.message?.audio?.data || '';
const audioBytes = audio ? Buffer.from(audio.includes(',') ? audio.split(',').at(-1) : audio, 'base64').length : 0;
if (!tts.ok || !audioBytes) {
  console.error(JSON.stringify(redactObject({
    ok: false,
    step: 'tts',
    status: tts.status,
    ms: tts.ms,
    error: redactText(JSON.stringify(tts.json)).slice(0, 500),
  }), null, 2));
  process.exit(1);
}

const asr = await post({
  model: 'mimo-v2.5-asr',
  messages: [{
    role: 'user',
    content: [{ type: 'input_audio', input_audio: { data: `data:audio/wav;base64,${audio}` } }],
  }],
  asr_options: { language: 'zh' },
});

const recognized = messageText(asr.json);
const expectedAnchors = ['法比安', '亚马尔'];
const matchedAnchors = expectedAnchors.filter((anchor) => recognized.includes(anchor));
const acceptable = asr.ok && matchedAnchors.length >= 1;

const summary = redactObject({
  ok: acceptable,
  createdAt: new Date().toISOString(),
  tts: { status: tts.status, ms: tts.ms, audioBytes },
  asr: { status: asr.status, ms: asr.ms, text: recognized, matchedAnchors },
  budgetUsd,
});
console.log(JSON.stringify(summary, null, 2));
if (process.env.QIUQIU_EVAL_ARTIFACT_DIR) {
  await mkdir(process.env.QIUQIU_EVAL_ARTIFACT_DIR, { recursive: true });
  await writeFile(join(process.env.QIUQIU_EVAL_ARTIFACT_DIR, 'real-smoke.json'), `${JSON.stringify(summary, null, 2)}\n`);
}

if (!acceptable) process.exit(1);
