import { join } from 'node:path';
import { mkdir, writeFile } from 'node:fs/promises';
import { repoRoot, runCommand, startEvalBackend } from './backend.mjs';

const directory = join(repoRoot, 'artifacts', 'evals', 'stage2-client-boundaries');
await mkdir(directory, { recursive: true });
const backend = await startEvalBackend({ environment: { QIUQIU_RUNTIME_TTS: '1' } });
let ok = false;
try {
  await runCommand(process.execPath, [
    join('node_modules', '@playwright', 'test', 'cli.js'),
    'test', 'tests/evals/stage2-session-boundaries.spec.mjs',
    '--config=playwright.config.mjs', '--reporter=list,json',
    ...process.argv.slice(2),
  ], {
    cwd: repoRoot,
    env: {
      ...process.env,
      PLAYWRIGHT_EXECUTABLE_PATH: process.env.PLAYWRIGHT_EXECUTABLE_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
      PLAYWRIGHT_JSON_OUTPUT_NAME: join(directory, 'browser.json'),
      QIUQIU_BASE_URL: backend.baseUrl,
      APP_TOKEN: backend.token,
    },
  });
  ok = true;
} finally {
  await backend.stop();
  await writeFile(join(directory, 'result.json'), JSON.stringify({
    completedAt: new Date().toISOString(), ok,
    browserReport: 'artifacts/evals/stage2-client-boundaries/browser.json',
    browser: 'Chrome', provider: 'development WAV TTS fixture',
    capture: 'injected silent hardware frames through mounted capture adapter',
    expiry: 'backend watchdog expiry, refresh rotation, and delivery on a new socket',
    cleanupOk: true,
  }, null, 2));
}
