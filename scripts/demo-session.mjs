import { createHash } from 'node:crypto';

export async function requestJSON(baseUrl, path, { token, method = 'GET', body, idempotencyKey } = {}) {
  const response = await fetch(`${baseUrl}${path}`, {
    method,
    signal: AbortSignal.timeout(45_000),
    headers: {
      ...(body === undefined ? {} : { 'Content-Type': 'application/json; charset=utf-8' }),
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : {}),
    },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const text = await response.text();
  if (!response.ok) throw new Error(`${method} ${path} -> ${response.status}: ${text.slice(0, 300)}`);
  return text ? JSON.parse(text) : {};
}

export function stableKey(scope, body) {
  return `demo-v2-${createHash('sha256').update(`${scope}:${JSON.stringify(body)}`).digest('hex').slice(0, 40)}`;
}

export function assertDemoTarget(baseUrl, matchId) {
  const hostname = new URL(baseUrl).hostname;
  if (!['localhost', '127.0.0.1', '[::1]'].includes(hostname) && process.env.QIUQIU_ALLOW_REMOTE_DEMO !== '1') {
    throw new Error('Demo writes require a local server; set QIUQIU_ALLOW_REMOTE_DEMO=1 for an intentional remote demo.');
  }
  if (matchId !== 'test' && !matchId.startsWith('demo-')) {
    throw new Error('Demo writes are limited to test or demo-* match IDs.');
  }
}

export async function assertHealth(baseUrl) {
  const health = await requestJSON(baseUrl, '/health');
  if (health.status !== 'alive') throw new Error(`Unexpected health response: ${JSON.stringify(health)}`);
}

export async function loginOperator(baseUrl) {
  const username = process.env.QIUQIU_OPERATOR_USERNAME;
  const password = process.env.QIUQIU_OPERATOR_PASSWORD;
  if (!username || !password) {
    if (process.env.APP_TOKEN) return process.env.APP_TOKEN;
    throw new Error('Set QIUQIU_OPERATOR_USERNAME and QIUQIU_OPERATOR_PASSWORD (or a valid personal APP_TOKEN).');
  }
  const result = await requestJSON(baseUrl, '/api/console/auth/login', {
    method: 'POST', body: { username, password, device: 'qiuqiu-demo-script' },
  });
  if (!result.accessToken) throw new Error('console login did not return an access token');
  return result.accessToken;
}

export async function loginUser(baseUrl, deviceId = 'qiuqiu-demo-script') {
  const identifier = process.env.QIUQIU_USER_IDENTIFIER;
  const password = process.env.QIUQIU_USER_PASSWORD;
  if (!identifier || !password) throw new Error('Set QIUQIU_USER_IDENTIFIER and QIUQIU_USER_PASSWORD to use the real client account.');
  const anonymous = await requestJSON(baseUrl, '/api/sessions/anonymous', { method: 'POST', body: { deviceId } });
  return requestJSON(baseUrl, '/api/sessions/login', {
    method: 'POST', token: anonymous.accessToken, body: { identifier, password },
  });
}

export async function openDemoSocket(baseUrl, matchId, session) {
  if (!session.userId || !session.accessToken) throw new Error('Authenticated client session is incomplete');
  const url = new URL(`/ws/match/${encodeURIComponent(matchId)}`, baseUrl);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  const socket = new WebSocket(url, [`qiuqiu-auth.${Buffer.from(session.accessToken).toString('base64url')}`]);
  const messages = [];
  const waiters = new Set();
  socket.addEventListener('message', (event) => {
    if (typeof event.data !== 'string') return;
    let message;
    try { message = JSON.parse(event.data); } catch { return; }
    messages.push(message);
    for (const waiter of waiters) {
      if (messages.length > waiter.after && waiter.predicate(message)) {
        clearTimeout(waiter.timer); waiters.delete(waiter); waiter.resolve(message);
      }
    }
  });
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('authenticated WebSocket timed out')), 10_000);
    socket.addEventListener('open', () => { clearTimeout(timer); resolve(); }, { once: true });
    socket.addEventListener('error', () => { clearTimeout(timer); reject(new Error('authenticated WebSocket failed')); }, { once: true });
  });
  const api = {
    messages,
    waitFor(predicate, after = 0, timeoutMs = 45_000) {
      const existing = messages.slice(after).find(predicate);
      if (existing) return Promise.resolve(existing);
      return new Promise((resolve, reject) => {
        const waiter = { predicate, after, resolve, timer: setTimeout(() => {
          waiters.delete(waiter);
          reject(new Error('Timed out waiting for a correlated demo reply'));
        }, timeoutMs), reject };
        waiters.add(waiter);
      });
    },
    send(body) { socket.send(JSON.stringify(body)); },
    acknowledge(message) {
      // This script has displayed text but has no audio device. Do not claim audio playback.
      if (!message.data?.traceId) return;
      api.send({ type: 'reply_displayed', traceId: message.data.traceId });
    },
    async ask(text, signalId) {
      const after = messages.length;
      api.send({ type: 'user_speech', userId: session.userId, text, signalId, talkativeness: 'normal' });
      const reply = await api.waitFor((message) => message.type === 'event' && message.event === 'qiuqiu_reply'
        && message.data?.source === 'conversation', after);
      api.acknowledge(reply);
      return reply;
    },
    async close() {
      for (const waiter of waiters) {
        clearTimeout(waiter.timer);
        waiter.reject(new Error('Demo WebSocket closed'));
      }
      waiters.clear();
      if (socket.readyState === WebSocket.CLOSED) return;
      await new Promise((resolve) => {
        const timer = setTimeout(resolve, 1500);
        socket.addEventListener('close', () => { clearTimeout(timer); resolve(); }, { once: true });
        socket.close();
      });
    },
  };
  api.send({ type: 'identify', userId: session.userId });
  api.send({ type: 'session_opened', userId: session.userId });
  return api;
}
