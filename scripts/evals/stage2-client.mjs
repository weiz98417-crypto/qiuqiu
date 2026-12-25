import { join } from 'node:path';
import { createServer } from 'node:http';
import { mkdir, writeFile } from 'node:fs/promises';
import { repoRoot, runCommand, startEvalBackend } from './backend.mjs';

const executable = process.env.PLAYWRIGHT_EXECUTABLE_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const voiceProvider = await startVoiceProvider();
let backend;
try {
  backend = await startEvalBackend({ environment: { MIMO_API_KEY: 'stage2-fixture-key', MIMO_BASE_URL: voiceProvider.baseUrl } });
  await runCommand(process.execPath, [
    join('node_modules', '@playwright', 'test', 'cli.js'),
    'test',
    'tests/evals/stage2-session-execution.spec.mjs',
    '--config=playwright.config.mjs',
  ], {
    cwd: repoRoot,
    env: {
      ...process.env,
      PATH: `${join(repoRoot, '.tools', 'go', 'bin')};${process.env.PATH || ''}`,
      PLAYWRIGHT_EXECUTABLE_PATH: executable,
      QIUQIU_BASE_URL: backend.baseUrl,
      APP_TOKEN: backend.token,
    },
  });
  if (voiceProvider.asrRequests === 0 || voiceProvider.ttsRequests === 0) {
    throw new Error('Mounted acceptance must call the real ASR and TTS HTTP adapters');
  }
} finally {
  try {
    await backend?.stop();
  } finally {
    await voiceProvider.stop();
  }
}
const evidenceDirectory = join(repoRoot, 'artifacts', 'evals', 'stage2-client');
await mkdir(evidenceDirectory, { recursive: true });
await writeFile(join(evidenceDirectory, 'result.json'), JSON.stringify({
  completedAt: new Date().toISOString(),
  ok: true,
  asrRequests: voiceProvider.asrRequests,
  ttsRequests: voiceProvider.ttsRequests,
  browserReport: 'artifacts/evals/browser.json',
  provider: 'local MiMo-compatible HTTP fixture',
  microphone: 'injected frames through mounted capture adapter',
  cleanupOk: true,
}, null, 2));

async function startVoiceProvider() {
  const pcm = Buffer.alloc(24000 * 2 * 2);
  const wav = Buffer.alloc(44 + pcm.length);
  wav.write('RIFF', 0);
  wav.writeUInt32LE(wav.length - 8, 4);
  wav.write('WAVEfmt ', 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(24000, 24);
  wav.writeUInt32LE(48000, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write('data', 36);
  wav.writeUInt32LE(pcm.length, 40);
  pcm.copy(wav, 44);
  const counts = { asr: 0, tts: 0 };
  const server = createServer(async (request, response) => {
    try {
      if (request.method !== 'POST' || request.url !== '/chat/completions' || request.headers['api-key'] !== 'stage2-fixture-key') {
        response.writeHead(400).end();
        return;
      }
      const chunks = [];
      for await (const chunk of request) chunks.push(chunk);
      const body = JSON.parse(Buffer.concat(chunks).toString());
      response.setHeader('Content-Type', 'application/json');
      if (body.model === 'mimo-v2.5-asr') {
        const audio = body.messages?.flatMap((item) => Array.isArray(item.content) ? item.content : []).find((item) => item.type === 'input_audio')?.input_audio;
        const prefix = 'data:audio/wav;base64,';
        const dataUrl = typeof audio?.data === 'string' ? audio.data : '';
        const captured = Buffer.from(dataUrl.slice(prefix.length), 'base64');
        if (!dataUrl.startsWith(prefix) || captured.length <= 44 || captured.toString('ascii', 0, 4) !== 'RIFF' || captured.toString('ascii', 8, 12) !== 'WAVE' || captured.readUInt32LE(24) !== 16000) {
          response.writeHead(422).end(JSON.stringify({ error: 'invalid_capture' }));
          return;
        }
        counts.asr++;
        response.end(JSON.stringify({ choices: [{ message: { content: '现在比分多少？' } }] }));
      } else if (body.model === 'mimo-v2.5-tts') {
        counts.tts++;
        if (body.stream) {
          response.setHeader('Content-Type', 'text/event-stream');
          response.end(`data: ${JSON.stringify({ choices: [{ delta: { audio: { data: pcm.toString('base64') } } }] })}\n\ndata: [DONE]\n\n`);
        } else {
          response.end(JSON.stringify({ choices: [{ message: { audio: { data: wav.toString('base64') } } }] }));
        }
      } else {
        response.writeHead(503).end(JSON.stringify({ error: 'model_not_supported_by_fixture' }));
      }
    } catch {
      if (!response.headersSent) response.writeHead(400);
      response.end();
    }
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  return {
    baseUrl: `http://127.0.0.1:${server.address().port}`,
    get asrRequests() { return counts.asr; },
    get ttsRequests() { return counts.tts; },
    async stop() {
      await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    },
  };
}
