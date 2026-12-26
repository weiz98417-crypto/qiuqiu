// 17-motion full-trigger regression for the swapped Live2D engine
// (live2d-engine-swap 6.2). Serves client/assets/live2d statically under the
// same /live2d-assets URL contract the backend uses, opens live2d.html in
// Chrome (project pixel-verification precedent), then drives every motion
// name of presentation-map.json's motions table through the page's
// playMotion entry point — capturing console/page errors and a screenshot
// per motion. A motion run fails the script when: the model never becomes
// ready, any console/page error fires, or the screenshot collapses to the
// transparent-canvas floor (model not drawn).
//
// Usage: node scripts/live2d-bundle/regression.mjs [--out artifacts/live2d-regression]
import { createServer as createHTTPServer } from 'node:http';
import { readFile, mkdir } from 'node:fs/promises';
import { join, dirname, resolve, extname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright-core';

const scriptsDir = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(scriptsDir, '..', '..');
const assetsDir = join(repoRoot, 'client', 'assets', 'live2d');
const outDir = resolve(repoRoot, process.argv.includes('--out')
  ? process.argv[process.argv.indexOf('--out') + 1]
  : 'artifacts/live2d-regression');

const mime = {
  '.html': 'text/html', '.js': 'application/javascript', '.mjs': 'application/javascript',
  '.json': 'application/json', '.png': 'image/png', '.bin': 'application/octet-stream',
  '.wasm': 'application/wasm', '.moc3': 'application/octet-stream',
};

const server = createHTTPServer(async (req, resp) => {
  const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  if (path === '/favicon.ico') { resp.writeHead(204); resp.end(); return; }
  const file = path === '/live2d.html'
    ? join(assetsDir, 'live2d.html')
    : path.startsWith('/live2d-assets/')
      ? join(assetsDir, path.slice('/live2d-assets/'.length))
      : null;
  if (!file || !file.startsWith(assetsDir)) {
    console.warn(`[regression] unhandled path: ${path}`);
    resp.writeHead(404); resp.end(); return;
  }
  try {
    const body = await readFile(file);
    resp.writeHead(200, { 'content-type': mime[extname(file)] ?? 'application/octet-stream' });
    resp.end(body);
  } catch {
    console.warn(`[regression] missing asset: ${path}`);
    resp.writeHead(404); resp.end();
  }
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
const baseUrl = `http://127.0.0.1:${server.address().port}`;

// The canonical 17 motions of presentation-map.json's motions table.
const motions = [
  'hello', 'idle_01', 'idle_02', 'idle_03', 'listen_01', 'listen_02',
  'speak_01', 'speak_02', 'think', 'celebrate', 'celebrate_02', 'miss',
  'complain', 'analysis', 'tense', 'agree', 'wave',
];

await mkdir(outDir, { recursive: true });
const errors = [];
const browser = await chromium.launch({
  executablePath: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
  args: ['--use-gl=angle', '--enable-webgl', '--ignore-gpu-blocklist'],
});
try {
  const page = await browser.newPage({ viewport: { width: 480, height: 720 } });
  page.on('console', (msg) => { if (msg.type() === 'error') errors.push(`console: ${msg.text()}`); });
  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  await page.goto(`${baseUrl}/live2d.html`);
  await page.waitForFunction('window.modelReady === true', null, { timeout: 30000 });
  const api = await page.evaluate(() => ({
    hasPixi: typeof window.PIXI === 'object',
    hasModel: typeof window.Live2DModel === 'function',
    hasMotionLastFrame: !!window.model && typeof window.model.motionLastFrame === 'function',
    lipSyncPinnedOff: window.model && window.model.internalModel
      ? window.model.internalModel.lipSync === false
      : null,
  }));
  if (!api.hasPixi || !api.hasModel) throw new Error(`bundle globals missing: ${JSON.stringify(api)}`);
  if (!api.hasMotionLastFrame) throw new Error('advanced fork API missing: model.motionLastFrame');
  if (api.lipSyncPinnedOff !== true) throw new Error('advanced built-in lipsync not pinned off (internalModel.lipSync)');

  let index = 0;
  for (const motion of motions) {
    await page.evaluate((name) => window.playMotion(name), motion);
    await page.waitForTimeout(index === 0 ? 1600 : 900);
    const shot = join(outDir, `${String(index).padStart(2, '0')}-${motion}.png`);
    const buffer = await page.screenshot({ path: shot });
    if (buffer.length < 24_000) {
      throw new Error(`motion ${motion}: screenshot collapsed to ${buffer.length} bytes — model likely not drawn`);
    }
    index += 1;
  }

  // A backend presentation hold must block the idle callback, then release
  // immediately when a newer idle presentation preempts it.
  const holdContract = await page.evaluate(() => {
    const originalSetTimeout = window.setTimeout;
    const originalMotion = window.model.motion;
    let idleCallback;
    let motionCalls = 0;
    window.setTimeout = (callback, milliseconds, ...args) => {
      if (milliseconds >= 8000 && milliseconds < 14000) idleCallback = callback;
      return originalSetTimeout(callback, milliseconds, ...args);
    };
    window.model.motion = function(...args) {
      motionCalls += 1;
      return originalMotion.apply(this, args);
    };
    try {
      window.dispatchEvent(new MessageEvent('message', {
        source: window, data: { type: 'qiuqiu-live2d-state', expression: 'excited', motion: 'celebrate', speaking: false, holdLastFrame: true, holdMs: 7400 },
      }));
      const heldMotionCalls = motionCalls;
      if (typeof idleCallback !== 'function') throw new Error('presentation did not schedule its idle callback');
      idleCallback();
      return {
        holdRemaining: window.presentationHoldUntil - Date.now(),
        modeRemaining: window.modeUntil - Date.now(),
        idleInterrupted: motionCalls !== heldMotionCalls,
      };
    } finally {
      window.setTimeout = originalSetTimeout;
      window.model.motion = originalMotion;
    }
  });
  if (holdContract.holdRemaining < 7000 || holdContract.modeRemaining < 7000 || holdContract.idleInterrupted) {
    throw new Error(`idle interrupted the backend presentation hold: ${JSON.stringify(holdContract)}`);
  }
  await page.waitForTimeout(4200);
  await page.screenshot({ path: join(outDir, 'hold-last-frame-celebrate.png') });
  const idleReturn = await page.evaluate(() => {
    window.applyPresentationState({ sequence: 1, expression: 'idle', motion: 'idle_01', speaking: false });
    return { holdUntil: window.presentationHoldUntil, modeUntil: window.modeUntil };
  });
  if (idleReturn.holdUntil !== 0 || idleReturn.modeUntil !== 0) {
    throw new Error(`return to idle retained the preempted presentation hold: ${JSON.stringify(idleReturn)}`);
  }

  const delayed = await browser.newPage({ viewport: { width: 480, height: 720 } });
  let releaseMap;
  const mapReady = new Promise((resolve) => { releaseMap = resolve; });
  await delayed.route('**/presentation-map.json', async (route) => {
    await mapReady;
    await route.continue();
  });
  await delayed.goto(`${baseUrl}/live2d.html`, { waitUntil: 'domcontentloaded' });
  await delayed.waitForFunction('window.modelReady === true');
  await delayed.evaluate(() => {
    window.applyPresentationState({ sequence: 10, expression: 'happy', motion: 'hello', speaking: false });
    window.applyPresentationState({ sequence: 11, expression: 'confused', motion: 'think', speaking: false });
  });
  releaseMap();
  await delayed.waitForFunction('window.mapReady && window.pendingPresentationState === null');
  const sequence = await delayed.evaluate(() => {
    window.applyPresentationState({ sequence: 9, expression: 'excited', motion: 'celebrate', speaking: true });
    return { sequence: window.presentationSequence, speaking: window.speaking };
  });
  if (sequence.sequence !== 11 || sequence.speaking) throw new Error('stale presentation state escaped its sequence fence');

  await delayed.evaluate(() => {
    AudioContext.prototype.decodeAudioData = () => new Promise((resolve) => { window.resolveLateDecode = resolve; });
    window.qLipSync.queue('data:audio/wav;base64,AQ==');
    window.qLipSync.start();
  });
  await delayed.waitForFunction('typeof window.resolveLateDecode === "function"');
  await delayed.evaluate(() => {
    window.releasePresentationSurface();
    window.resolveLateDecode({ duration: 1, sampleRate: 1, getChannelData: () => new Float32Array([1]) });
  });
  await delayed.waitForTimeout(100);
  const released = await delayed.evaluate(() => ({
    disposed: window.__qiuqiuLive2dDisposed,
    model: window.model,
    intervals: window.surfaceIntervals.length,
    envelope: window.qLipSync.sampleEnvelope(),
  }));
  if (!released.disposed || released.model !== null || released.intervals !== 0 || released.envelope !== null) {
    throw new Error(`late decode or resources survived release: ${JSON.stringify(released)}`);
  }
  await delayed.close();
  if (!errors.length) {
    console.log(`17-motion regression OK: ${motions.length} motions, backend hold and idle preemption passed`);
    console.log(`screenshots: ${outDir}`);
  } else {
    throw new Error(`surface errors:\n  - ${errors.join('\n  - ')}`);
  }
} finally {
  await browser.close();
  server.close();
}
if (errors.length) process.exit(1);
