import { createHmac } from 'node:crypto';
import { expect, test } from '@playwright/test';
import { openTextMode } from './support/open-text-mode.mjs';

const token = process.env.APP_TOKEN || 'qiuqiu-dev-token';
const signingKey = 'eval-session-signing-key-0123456789';

test.use({
  launchOptions: process.env.PLAYWRIGHT_EXECUTABLE_PATH
    ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH }
    : {},
});
test.setTimeout(55_000);

test.beforeEach(async ({ request }) => {
  for (const [path, body] of [
    ['/api/matches/test/reset', {}],
    ['/api/matches/test/config', { homeTeam: '西班牙', awayTeam: '德国', homePlayers: [], awayPlayers: [] }],
  ]) {
    const response = await request.post(path, {
      data: body,
      headers: { Authorization: `Bearer ${token}`, 'Idempotency-Key': `stage2-boundary-${Date.now()}-${Math.random()}` },
    });
    expect(response.ok()).toBe(true);
  }
});

test('mounted permission denial preserves text submission and backend delivery', async ({ page, request }) => {
  const sentFrames = observeSentFrames(page);
  await prepareSession(page);
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        enumerateDevices: async () => [],
        getUserMedia: async () => { throw new DOMException('Permission denied', 'NotAllowedError'); },
      },
    });
  });
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await expect(page.getByText('没有麦克风权限，先打字也能继续陪看。')).toBeVisible({ timeout: 15_000 });
  await openTextMode(page);
  await page.getByLabel('直接和球球说…').fill('现在比分多少？');
  await page.getByRole('button', { name: '发送这句话' }).click();
  await expect.poll(async () => {
    const speech = findSentFrame(sentFrames, (frame) => frame.type === 'user_speech');
    return speech?.userId && (await findTrace(request, '现在比分多少？', speech.userId))?.output || '';
  }, { timeout: 15_000 }).not.toBe('');
});

test('mounted autoplay rejection recovers with a user gesture and actual browser playback', async ({ page, request }) => {
  const sentFrames = observeSentFrames(page);
  await prepareSession(page, { firstMeeting: false });
  await installQuietMicrophone(page);
  await page.addInitScript(() => {
    const originalPlay = HTMLMediaElement.prototype.play;
    let unlocked = false;
    window.__qBoundaryPlaying = 0;
    document.addEventListener('pointerdown', () => { unlocked = true; }, true);
    HTMLMediaElement.prototype.play = function playAfterGesture() {
      if (!unlocked) return Promise.reject(new DOMException('User gesture required', 'NotAllowedError'));
      this.addEventListener('playing', () => { window.__qBoundaryPlaying++; }, { once: true });
      return originalPlay.call(this);
    };
  });
  await page.goto('/?matchId=test');
  await expect.poll(() => !!findSentFrame(sentFrames, (frame) => frame.type === 'voice_playback' && frame.state === 'blocked'), { timeout: 20_000 }).toBe(true);
  expect(await page.evaluate(() => window.__qBoundaryPlaying)).toBe(0);
  await page.mouse.click(20, 20);
  await expect.poll(() => page.evaluate(() => window.__qBoundaryPlaying), { timeout: 10_000 }).toBeGreaterThan(0);
  await expect.poll(() => !!findSentFrame(sentFrames, (frame) => frame.type === 'voice_playback' && frame.state === 'ended'), { timeout: 15_000 }).toBe(true);
  const userId = findSentFrame(sentFrames, (frame) => frame.type === 'first_meeting')?.userId;
  expect(userId).toBeTruthy();
  await expect.poll(async () => (await findTrace(request, 'first_meeting', userId))?.voice?.playbackStatus || '', { timeout: 15_000 }).toBe('ended');
});

test('mounted access expiry refreshes valid credentials and resumes delivery on a new socket', async ({ page, request }) => {
  await prepareSession(page);
  await installQuietMicrophone(page);
  const connections = [];
  page.on('websocket', (socket) => {
    const connection = { received: [], sent: [] };
    connections.push(connection);
    socket.on('framereceived', (event) => connection.received.push(event.payload));
    socket.on('framesent', (event) => connection.sent.push(event.payload));
  });
  let initialSession;
  await page.route('**/api/sessions/anonymous', async (route) => {
    const response = await route.fetch();
    const session = await response.json();
    const parts = session.accessToken.split('.');
    const claims = JSON.parse(Buffer.from(parts[1], 'base64url').toString());
    claims.exp = Math.floor(Date.now() / 1000) + 12;
    const payload = Buffer.from(JSON.stringify(claims)).toString('base64url');
    session.accessToken = `${parts[0]}.${payload}.${createHmac('sha256', signingKey).update(payload).digest('base64url')}`;
    // Keep the response metadata usable so the mounted transport receives the
    // short-lived signed token; the real backend validates and expires it.
    initialSession = session;
    await route.fulfill({ response, json: session });
  }, { times: 1 });
  const refreshed = page.waitForResponse((response) => response.url().endsWith('/api/sessions/refresh') && response.request().method() === 'POST', { timeout: 45_000 });
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await expect.poll(() => page.evaluate(() => window.__qBoundaryTracks?.filter((track) => !track.stopped).length || 0)).toBeGreaterThan(0);
  await expect.poll(() => findSentFrame(connections[0]?.received || [], (frame) => frame.type === 'auth_error')?.reasonCode, { timeout: 35_000 }).toBe('access_expired');
  const refreshResponse = await refreshed;
  expect(refreshResponse.ok()).toBe(true);
  const renewedSession = await refreshResponse.json();
  expect(renewedSession.userId).toBe(initialSession.userId);
  expect(renewedSession.accessToken).not.toBe(initialSession.accessToken);
  expect(renewedSession.refreshToken).not.toBe(initialSession.refreshToken);
  await expect.poll(() => connections.length, { timeout: 10_000 }).toBe(2);
  await expect.poll(() => page.evaluate(() => window.__qBoundarySockets[0].readyState)).toBe(3);
  await expect.poll(() => page.evaluate(() => window.__qBoundarySockets[1].readyState)).toBe(1);
  await expect.poll(() => page.evaluate(() => window.__qBoundaryTracks.filter((track) => !track.stopped).length)).toBeGreaterThan(0);
  await openTextMode(page);
  const input = '现在比分多少？';
  await page.getByLabel('直接和球球说…').fill(input);
  await page.getByRole('button', { name: '发送这句话' }).click();
  await expect.poll(() => findSentFrame(connections[1].sent, (frame) => frame.type === 'user_speech' && frame.text === input)?.userId).toBe(initialSession.userId);
  expect(findSentFrame(connections[0].sent, (frame) => frame.type === 'user_speech' && frame.text === input)).toBeNull();
  await expect.poll(async () => (await findTrace(request, input, initialSession.userId))?.output || '', { timeout: 10_000 }).not.toBe('');
  const trace = await findTrace(request, input, initialSession.userId);
  await expect.poll(() => !!findSentFrame(connections[1].received, (frame) => frame.event === 'qiuqiu_reply' && frame.data?.traceId === trace.id)).toBe(true);
  const socketCount = await page.evaluate(() => window.__qBoundarySockets.length);
  await page.waitForTimeout(1600);
  expect(await page.evaluate(() => window.__qBoundarySockets.length)).toBe(socketCount);
});

test('mounted logout revokes the live session and releases its capture and socket', async ({ page, request }) => {
  const identifier = `boundary_${Date.now()}`;
  await prepareSession(page, { identifier });
  await installQuietMicrophone(page);
  let credentials;
  await page.route('**/api/sessions/anonymous', async (route) => {
    const response = await route.fetch();
    const session = await response.json();
    const registered = await request.post('/api/sessions/register', {
      headers: { Authorization: `Bearer ${session.accessToken}` },
      data: { identifier, password: 'boundary-pass-2026' },
    });
    expect(registered.ok()).toBe(true);
    credentials = await registered.json();
    await route.fulfill({ response, json: credentials });
  }, { times: 1 });
  await page.goto('/?matchId=test');
  await enableAccessibility(page);
  await expect.poll(() => page.evaluate(() => window.__qBoundaryTracks?.filter((track) => !track.stopped).length || 0)).toBeGreaterThan(0);
  await page.getByRole('button', { name: '比赛选项' }).click();
  await page.getByRole('menuitem', { name: '陪看设置' }).click();
  await page.mouse.move(640, 580);
  await page.mouse.wheel(0, 1800);
  const logout = page.getByRole('button', { name: '退出登录', exact: true });
  await expect(logout).toBeVisible();
  await logout.click();
  const revoked = page.waitForResponse((response) => response.url().endsWith('/api/sessions/revoke') && response.request().method() === 'POST');
  await page.getByRole('button', { name: '退出', exact: true }).click();
  expect((await revoked).ok()).toBe(true);
  await expect(page.getByRole('button', { name: '登录 / 注册' })).toBeVisible();
  const oldRefresh = await request.post('/api/sessions/refresh', { data: { refreshToken: credentials.refreshToken } });
  expect(oldRefresh.status()).toBe(401);
  await expect.poll(() => page.evaluate(() => window.__qBoundaryTracks.filter((track) => !track.stopped).length), { timeout: 5_000 }).toBe(0);
  await expect.poll(() => page.evaluate(() => window.__qBoundarySockets.filter((socket) => socket.readyState === WebSocket.OPEN).length), { timeout: 5_000 }).toBe(0);
  const socketCount = await page.evaluate(() => window.__qBoundarySockets.length);
  await page.waitForTimeout(1600);
  expect(await page.evaluate(() => window.__qBoundarySockets.length)).toBe(socketCount);
});

async function prepareSession(page, { firstMeeting = true, identifier } = {}) {
  await page.addInitScript(({ token, firstMeeting, identifier }) => {
    if (window !== window.top) return;
    localStorage.setItem('qiuqiu.app.token', token);
    localStorage.setItem('flutter.first_meeting_completed', String(firstMeeting));
    if (identifier) localStorage.setItem('flutter.session_login_identifier', JSON.stringify(identifier));
    const NativeWebSocket = window.WebSocket;
    window.__qBoundarySockets = [];
    window.WebSocket = class extends NativeWebSocket {
      constructor(...args) {
        super(...args);
        window.__qBoundarySockets.push(this);
      }
    };
  }, { token, firstMeeting, identifier });
}

async function installQuietMicrophone(page) {
  await page.addInitScript(() => {
    if (window !== window.top) return;
    window.__qBoundaryTracks = [];
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        addEventListener() {},
        enumerateDevices: async () => [{ kind: 'audioinput', deviceId: 'boundary-microphone', label: 'boundary microphone' }],
        getUserMedia: async () => {
          const track = {
            label: 'boundary microphone', stopped: false,
            getSettings: () => ({ deviceId: 'boundary-microphone' }),
            stop() { this.stopped = true; },
          };
          window.__qBoundaryTracks.push(track);
          return { getAudioTracks: () => [track], getTracks: () => [track] };
        },
      },
    });
    class QuietAudioContext {
      sampleRate = 48000;
      state = 'running';
      destination = {};
      createMediaStreamSource() { return { connect() {} }; }
      createScriptProcessor() { return { onaudioprocess: null, connect() {}, disconnect() {} }; }
      close() { this.state = 'closed'; }
    }
    window.AudioContext = QuietAudioContext;
    window.webkitAudioContext = QuietAudioContext;
  });
}

async function enableAccessibility(page) {
  await page.getByRole('button', { name: 'Enable accessibility' }).evaluate((element) => element.click());
}

function observeSentFrames(page) {
  const frames = [];
  page.on('websocket', (socket) => socket.on('framesent', (event) => frames.push(event.payload)));
  return frames;
}

function findSentFrame(frames, predicate) {
  for (const frame of frames) {
    try {
      const parsed = JSON.parse(String(frame));
      if (predicate(parsed)) return parsed;
    } catch {}
  }
  return null;
}

async function findTrace(request, input, userId) {
  const response = await request.get('/api/matches/test/traces?limit=20', { headers: { Authorization: `Bearer ${token}` } });
  if (!response.ok()) return null;
  const body = await response.json();
  return body.traces.find((trace) => trace.input === input && trace.userId === userId);
}
