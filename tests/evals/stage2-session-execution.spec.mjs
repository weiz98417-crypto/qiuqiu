import { expect, test } from '@playwright/test';
import { openTextMode } from './support/open-text-mode.mjs';

const token = process.env.APP_TOKEN || 'qiuqiu-dev-token';
const matchId = 'test';

test.use({
  permissions: ['microphone'],
  launchOptions: {
    ...(process.env.PLAYWRIGHT_EXECUTABLE_PATH
      ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH }
      : {}),
    args: ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream'],
  },
});

test.beforeEach(async ({ request }) => {
  await apiPost(request, `/api/matches/${matchId}/reset`, {});
  await apiPost(request, `/api/matches/${matchId}/config`, {
    homeTeam: '西班牙',
    awayTeam: '德国',
    homePlayers: [{ number: '10', name: '佩德里', position: 'CM' }],
    awayPlayers: [{ number: '10', name: '穆西亚拉', position: 'AM' }],
  });
});

test('mounted Flutter session transcribes captured speech, plays the reply, and releases microphone on exit', async ({ page, request }) => {
  const sentFrames = [];
  const receivedFrames = [];
  await installStage2Microphone(page);
  await page.addInitScript(() => {
    if (window === window.top) return;
    window.__qStage2Presentations = [];
    window.addEventListener('message', (event) => {
      if (event.source === window.parent && event.data?.type === 'qiuqiu-live2d-state') {
        window.__qStage2Presentations.push(event.data);
      }
    });
  });
  await observeRealPlayback(page);
  page.on('websocket', (socket) => socket.on('framesent', (event) => sentFrames.push(event.payload)));
  page.on('websocket', (socket) => socket.on('framereceived', (event) => receivedFrames.push(event.payload)));
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await page.waitForFunction(() => window.__qStage2Tracks?.some((track) => !track.stopped));
  await page.getByRole('button', { name: /^语音状态：/ }).click();
  await page.evaluate(() => { window.__qReleaseSpeech = true; });
  for (const type of ['asr_start', 'asr_chunk', 'asr_finish']) {
    await expect.poll(() => sentFrames.some((frame) => String(frame).includes(`"type":"${type}"`)), { timeout: 12_000 }).toBe(true);
  }
  await expect.poll(() => receivedFrames.some((frame) => String(frame).includes('"type":"transcript_final"')), { timeout: 12_000 }).toBe(true);
  await expect.poll(() => page.evaluate(() => window.__qStage2Playback?.some((item) => item.state === 'ended')), { timeout: 20_000 }).toBe(true);
  await expect.poll(async () => {
    const trace = await findTrace(request, '现在比分多少？');
    return trace?.voice && {
      asrStatus: trace.voice.asrStatus,
      asrProvider: trace.voice.asrProvider,
      playbackStatus: trace.voice.playbackStatus,
    };
  }, { timeout: 20_000 }).toEqual({ asrStatus: 'ok', asrProvider: 'mimo', playbackStatus: 'ended' });
  const voiceTrace = await findTrace(request, '现在比分多少？');
  const reply = receivedFrames.map((frame) => {
    try { return JSON.parse(String(frame)); } catch { return null; }
  }).find((frame) => frame?.event === 'qiuqiu_reply' && frame.data?.traceId === voiceTrace.id);
  expect(reply?.data?.presentation?.holdMs).toBeGreaterThan(0);
  const live2dFrame = page.frames().find((frame) => frame.url().includes('/live2d.html'));
  expect(live2dFrame).toBeTruthy();
  await expect.poll(() => live2dFrame.evaluate(
    (holdMs) => window.__qStage2Presentations?.some((state) => state.holdMs === holdMs && state.sequence > 0),
    reply.data.presentation.holdMs,
  )).toBe(true);
  await expect.poll(() => page.evaluate(() => window.__qStage2Tracks.filter((track) => !track.stopped).length)).toBeGreaterThan(0);
  await page.getByRole('button', { name: '比赛选项' }).click();
  await page.getByRole('menuitem', { name: '退出本场' }).click();
  await page.getByRole('button', { name: '退出本场' }).click();
  await expect.poll(() => page.evaluate(() => window.__qStage2Tracks.filter((track) => !track.stopped).length)).toBe(0);
});

test('mounted Flutter session survives a socket reconnect without duplicate trace delivery', async ({ page, request }) => {
  const sockets = [];
  const sentFrames = [];
  await installStage2Microphone(page);
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.app.token', value);
    localStorage.setItem('flutter.first_meeting_completed', 'true');
    const NativeWebSocket = window.WebSocket;
    window.__qStage2Sockets = [];
    window.WebSocket = class extends NativeWebSocket {
      constructor(...args) {
        super(...args);
        window.__qStage2Sockets.push(this);
      }
    };
  }, token);
  page.on('websocket', (socket) => {
    sockets.push(socket);
    socket.on('framesent', (event) => sentFrames.push(event.payload));
  });
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await openTextMode(page);
  const input = '现在比分多少？';
  await page.getByLabel('直接和球球说…').fill(input);
  await page.getByRole('button', { name: '发送这句话' }).click();
  const submittedSpeech = () => sentFrames.map((frame) => {
    try { return JSON.parse(String(frame)); } catch { return null; }
  }).find((frame) => frame?.type === 'user_speech' && frame.text === input);
  await expect.poll(() => submittedSpeech()?.userId).toBeTruthy();
  const currentUserId = submittedSpeech().userId;
  await expect.poll(async () => {
    const response = await request.get(`/api/matches/${matchId}/traces?limit=20`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok()) return 0;
    const body = await response.json();
    return body.traces.filter((trace) => trace.input === input && trace.userId === currentUserId).length;
  }, { timeout: 20_000 }).toBe(1);
  const previousCount = sockets.length;
  await page.evaluate(() => window.__qStage2Sockets.at(-1).close());
  await expect.poll(() => sockets.length, { timeout: 15_000 }).toBeGreaterThan(previousCount);
  await expect.poll(async () => {
    const response = await request.get(`/api/matches/${matchId}/traces?limit=20`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok()) return 0;
    const body = await response.json();
    return body.traces.filter((trace) => trace.input === input && trace.userId === currentUserId).length;
  }).toBe(1);
});

test('mounted Flutter session plays the development WAV fixture and reports completion', async ({ page, request }) => {
  await installStage2Microphone(page);
  await observeRealPlayback(page);
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await openTextMode(page);
  const input = '现在比分多少？';
  await page.getByLabel('直接和球球说…').fill(input);
  await page.getByRole('button', { name: '发送这句话' }).click();
  await expect.poll(() => page.evaluate(() => {
    const playback = window.__qStage2Playback?.find((item) => item.state === 'ended');
    return playback?.src || '';
  }), { timeout: 20_000 }).toMatch(/^data:audio\/wav;base64,UklGR/);
  await expect.poll(async () => {
    const response = await request.get(`/api/matches/${matchId}/traces?limit=20`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok()) return '';
    const body = await response.json();
    return body.traces.find((trace) => trace.input === input)?.voice?.playbackStatus || '';
  }, { timeout: 20_000 }).toBe('ended');
});

test('mounted Flutter session interrupts actual playback and rejects its late completion', async ({ page, request }) => {
  const sentFrames = [];
  await installStage2Microphone(page, [0, 0, 0, 0, 0, 0, 0, 0, ...Array(8).fill(0.035), 0, 0]);
  await observeRealPlayback(page);
  page.on('websocket', (socket) => socket.on('framesent', (event) => sentFrames.push(event.payload)));
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await openTextMode(page);
  const input = '现在比分多少？';
  await page.getByLabel('直接和球球说…').fill(input);
  await page.getByRole('button', { name: '发送这句话' }).click();
  await expect.poll(() => page.evaluate(() => window.__qStage2Playback?.some((item) => item.state === 'started')), { timeout: 20_000 }).toBe(true);
  const originalTraceId = (await findTrace(request, input))?.id;
  expect(originalTraceId).toBeTruthy();
  await page.evaluate(() => {
    window.__qStage2InterruptedPlayer = window.__qAudio;
    window.__qStage2LateEnded = window.__qAudio.onended;
    window.__qReleaseSpeech = true;
  });
  await expect.poll(() => sentFrames.some((frame) => String(frame).includes('"type":"interrupt"')), { timeout: 10_000 }).toBe(true);
  await expect.poll(() => page.evaluate(() => window.__qStage2InterruptedPlayer?.paused && window.__qStage2InterruptedPlayer?.__qCancelled)).toBe(true);
  await expect.poll(async () => (await findTrace(request, input, originalTraceId))?.voice?.playbackStatus, { timeout: 10_000 }).toBe('interrupted');
  // Deliver a stale native callback after real cancellation, then wait beyond
  // the original duration. Neither signal may turn the old receipt into success.
  await page.evaluate(() => {
    window.__qStage2LateEnded?.call(window.__qStage2InterruptedPlayer, new Event('ended'));
  });
  await page.waitForTimeout(2200);
  const originalTrace = await findTrace(request, input, originalTraceId);
  expect(originalTrace?.voice?.playbackStatus).toBe('interrupted');
  expect(await page.evaluate(() => window.__qStage2InterruptedPlayer?.ended)).toBe(false);
});

test('mounted Flutter session exposes a recoverable Live2D asset failure', async ({ page }) => {
  await page.route('**/live2d-assets/**', (route) => route.abort());
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await expect(page.getByRole('button', { name: '重新请球球入场' })).toBeVisible({ timeout: 12_000 });
});

async function apiPost(request, path, body) {
  const response = await request.post(path, {
    data: body,
    headers: { Authorization: `Bearer ${token}`, 'Idempotency-Key': `stage2-${Date.now()}-${Math.random()}` },
  });
  expect(response.ok()).toBe(true);
}

async function enableAccessibility(page) {
  const button = page.getByRole('button', { name: 'Enable accessibility' });
  await button.evaluate((element) => element.click());
}

async function findTrace(request, input, traceId) {
  const response = await request.get(`/api/matches/${matchId}/traces?limit=20`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!response.ok()) return null;
  const body = await response.json();
  return body.traces.find((trace) => trace.input === input && (!traceId || trace.id === traceId));
}

async function observeRealPlayback(page) {
  await page.addInitScript((value) => {
    if (window !== window.top) return;
    localStorage.setItem('qiuqiu.app.token', value);
    localStorage.setItem('flutter.first_meeting_completed', 'true');
    window.__qStage2Playback = [];
    const originalPlay = HTMLMediaElement.prototype.play;
    HTMLMediaElement.prototype.play = function playFixture() {
      const player = this;
      player.addEventListener('playing', () => {
        window.__qStage2Playback.push({ state: 'started', src: player.src });
      }, { once: true });
      player.addEventListener('ended', () => {
        window.__qStage2Playback.push({ state: 'ended', src: player.src });
      }, { once: true });
      return originalPlay.call(player);
    };
  }, token);
}

async function installStage2Microphone(page, frames = [0, 0, 0.024, 0.018, 0.026, 0.017, 0.022, 0.019, 0, 0]) {
  await page.addInitScript((frames) => {
    // Capture uses deterministic PCM at the hardware boundary. The recorder,
    // VAD, ASR protocol, Flutter session, and browser audio player stay real.
    if (window !== window.top) return;
    window.__qReleaseSpeech = false;
    window.__qStage2Tracks = [];
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        addEventListener() {},
        enumerateDevices: async () => [{ kind: 'audioinput', deviceId: 'stage2-microphone', label: 'stage2 microphone' }],
        getUserMedia: async () => {
          const track = {
            label: 'stage2 microphone',
            stopped: false,
            getSettings: () => ({ deviceId: 'stage2-microphone' }),
            stop() { this.stopped = true; },
          };
          window.__qStage2Tracks.push(track);
          return { getAudioTracks: () => [track], getTracks: () => [track] };
        },
      },
    });
    class Stage2AudioContext {
      sampleRate = 48000;
      state = 'running';
      destination = {};
      createMediaStreamSource() { return { connect() {} }; }
      createScriptProcessor() {
        let index = 0;
        const processor = {
          onaudioprocess: null,
          connect() {},
          disconnect() { clearInterval(timer); },
        };
        const timer = setInterval(() => {
          if (!window.__qReleaseSpeech || !processor.onaudioprocess) return;
          if (index >= frames.length) {
            window.__qReleaseSpeech = false;
            clearInterval(timer);
            return;
          }
          const input = new Float32Array(4096);
          input.fill(frames[index++]);
          processor.onaudioprocess({ inputBuffer: { getChannelData: () => input } });
        }, 85);
        return processor;
      }
      close() { this.state = 'closed'; }
    }
    window.AudioContext = Stage2AudioContext;
    window.webkitAudioContext = Stage2AudioContext;
  }, frames);
}
