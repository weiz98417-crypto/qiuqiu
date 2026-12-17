#!/usr/bin/env node
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { redactObject, redactText } from './redact.mjs';

const scriptsDir = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(scriptsDir, '..', '..');
const backendDir = join(repoRoot, 'backend');

const DEFAULT_SAMPLE = '球进了！这脚传球真的很漂亮，完全把防线拉开了。';

export function buildBreezeSmokePlan(env = process.env, argv = process.argv.slice(2)) {
  const requested = env.QIUQIU_EVAL_REAL_PROVIDER === '1';
  const confirmed = argv.includes('--confirm-real') || env.QIUQIU_EVAL_REAL_CONFIRM === '1';
  const maxChars = positiveInt(env.QIUQIU_EVAL_SMOKE_MAX_CHARS, 200);
  const budgetUsd = positiveNumber(env.QIUQIU_EVAL_REAL_BUDGET_USD, 2);
  const sample = (env.QIUQIU_EVAL_SMOKE_TEXT || DEFAULT_SAMPLE).trim();
  const errors = [];
  if (!requested) errors.push('QIUQIU_EVAL_REAL_PROVIDER=1 is required');
  if (!confirmed) errors.push('--confirm-real or QIUQIU_EVAL_REAL_CONFIRM=1 is required');
  if (budgetUsd <= 0) errors.push('QIUQIU_EVAL_REAL_BUDGET_USD must be greater than 0');
  if (!sample) errors.push('smoke text is required');
  if ([...sample].length > maxChars) errors.push(`smoke text exceeds QIUQIU_EVAL_SMOKE_MAX_CHARS=${maxChars}`);
  return {
    requested,
    confirmed,
    enabled: requested && confirmed,
    ok: errors.length === 0,
    errors,
    budgetUsd,
    maxChars,
    sampleChars: [...sample].length,
    sample,
    provider: 'breezeblue',
  };
}

export async function loadBreezeKey(env = process.env, backendDirPath = backendDir) {
  if (env.BREEZE_API_KEY) return env.BREEZE_API_KEY.trim();
  try {
    const envFile = await readFile(join(backendDirPath, '.env'), 'utf8');
    const match = envFile.match(/^BREEZE_API_KEY\s*=\s*(.+)$/m);
    return (match?.[1] || '').trim().replace(/^['"]|['"]$/g, '');
  } catch (error) {
    if (error.code === 'ENOENT') return '';
    throw error;
  }
}

async function run() {
  const plan = buildBreezeSmokePlan();
  if (!plan.ok) {
    console.error(JSON.stringify(redactObject({ ok: false, stage: 'plan', errors: plan.errors }), null, 2));
    process.exit(1);
  }
  const key = await loadBreezeKey();
  if (!key) {
    console.error(JSON.stringify({ ok: false, stage: 'plan', errors: ['BREEZE_API_KEY is required'] }, null, 2));
    process.exit(1);
  }
  const baseUrl = (process.env.BREEZE_BASE_URL || 'https://api.breeze.blue').replace(/\/+$/, '');
  const voice = process.env.BREEZE_TTS_VOICE || 'voc_d7fhsuhdaptx';
  const model = process.env.BREEZE_TTS_MODEL || 'breeze-tts-2';
  const language = process.env.BREEZE_TTS_LANGUAGE || 'zh';
  const url = `${baseUrl}/v1/text-to-speech/${encodeURIComponent(voice)}/stream/with-timestamps?output_format=pcm`;
  const startedAt = Date.now();
  let firstChunkAt = 0;
  let audioBytes = 0;
  let lines = 0;
  let wordTimestamps = 0;
  let status = 0;
  let failure = '';
  try {
    const response = await fetch(url, {
      method: 'POST',
      headers: { 'xi-api-key': key, 'Content-Type': 'application/json', Accept: 'application/x-ndjson' },
      body: JSON.stringify({ text: plan.sample, model_id: model, language_code: language }),
    });
    status = response.status;
    if (!response.ok || !response.body) {
      const bodyText = await response.text().catch(() => '');
      failure = `breeze status ${response.status}: ${redactText(bodyText).slice(0, 200)}`;
    } else {
      const decoder = new TextDecoder();
      let buffer = '';
      const reader = response.body.getReader();
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const parts = buffer.split('\n');
        buffer = parts.pop() || '';
        for (const line of parts) consumeLine(line);
      }
      if (buffer.trim()) consumeLine(buffer);
    }
  } catch (error) {
    failure = redactText(error?.message || String(error));
  }

  function consumeLine(line) {
    const trimmed = line.trim();
    if (!trimmed) return;
    lines += 1;
    try {
      const row = JSON.parse(trimmed);
      if (row.audio_base64) {
        const bytes = Buffer.from(String(row.audio_base64), 'base64').length;
        if (bytes > 0) {
          audioBytes += bytes;
          if (!firstChunkAt) firstChunkAt = Date.now();
        }
      }
      if (Array.isArray(row.word_timestamps)) wordTimestamps += row.word_timestamps.length;
    } catch {
      // Ignore malformed lines; the smoke still reports audio evidence.
    }
  }

  const totalMs = Date.now() - startedAt;
  const ok = !failure && status === 200 && audioBytes > 0 && lines > 0;
  const summary = redactObject({
    ok,
    createdAt: new Date().toISOString(),
    provider: plan.provider,
    config: { model, language, voice, sampleChars: plan.sampleChars, budgetUsd: plan.budgetUsd },
    status,
    firstChunkLatencyMs: firstChunkAt ? firstChunkAt - startedAt : null,
    totalMs,
    audioBytes,
    ndjsonLines: lines,
    wordTimestamps,
    error: failure || undefined,
  });
  const artifactDir = process.env.QIUQIU_EVAL_ARTIFACT_DIR || join(repoRoot, 'artifacts', 'evals');
  await mkdir(artifactDir, { recursive: true });
  await writeFile(join(artifactDir, 'breeze-smoke.json'), `${JSON.stringify(summary, null, 2)}\n`);
  console.log(JSON.stringify(summary, null, 2));
  if (!ok) process.exit(1);
}

function positiveInt(value, fallback) {
  const parsed = Number.parseInt(value ?? '', 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

function positiveNumber(value, fallback) {
  const parsed = Number.parseFloat(value ?? '');
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await run();
}
