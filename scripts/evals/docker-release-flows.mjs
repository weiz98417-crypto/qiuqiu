import { randomUUID } from 'node:crypto';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import WebSocket from 'ws';

const DEFAULT_TIMEOUT_MS = 15_000;

export async function runReleaseFlows({
  baseURL,
  token,
  artifactDirectory,
  restart,
  timeoutMs = DEFAULT_TIMEOUT_MS,
} = {}) {
  const rootURL = String(baseURL || '').replace(/\/+$/, '');
  if (!rootURL) throw new Error('baseURL is required');
  if (!token) throw new Error('token is required');
  if (artifactDirectory) await mkdir(artifactDirectory, { recursive: true });

  const suffix = randomUUID().replaceAll('-', '').slice(0, 12).replace(/[0-9]/g,
    (digit) => String.fromCharCode(103 + Number(digit)));
  const fixture = `release-${suffix}`;
  const credentials = {
    identifier: `${fixture}@example.test`,
    password: `release-pass-${randomUUID().replaceAll('-', '').slice(0, 16)}`,
  };
  const operator = {
    name: `${fixture}-director`,
    password: `release-final-${randomUUID().replaceAll('-', '').slice(0, 18)}`,
  };
  const matchId = `${fixture}-match`;
  const answer = `发布验收固定答案 ${fixture}`;
  const entryID = `release-${randomUUID().slice(0, 12)}`;
  const effectiveAt = new Date(Date.now() - 60_000).toISOString();
  let operatorAccess = '';
  let temporaryPassword = '';
  let originalEntry = null;
  let createdOperator = false;
  let restored = false;

  const result = {
    suite: 'docker-release-flows',
    ok: false,
    fixture,
    capabilities: {
      anonymousRegisterLoginRefresh: false,
      operatorBootstrapTempPassword: false,
      knowledgeCuration: false,
      knowledgeWebSocket: false,
      knowledgeRestartPersistence: false,
      consoleBrowser: 'skipped',
    },
  };

  try {
    const first = await request('/api/sessions/anonymous', {
      method: 'POST',
      body: { deviceId: `${fixture}-device-a` },
      expectedStatus: 201,
    });
    const registered = await request('/api/sessions/register', {
      method: 'POST',
      token: first.accessToken,
      body: credentials,
      expectedStatus: 201,
    });
    assert(registered.userId === first.userId, 'registration changed anonymous identity');
    const second = await request('/api/sessions/anonymous', {
      method: 'POST',
      body: { deviceId: `${fixture}-device-b` },
      expectedStatus: 201,
    });
    assert(second.userId !== first.userId, 'different devices shared anonymous identity');
    const loggedIn = await request('/api/sessions/login', {
      method: 'POST',
      token: second.accessToken,
      body: credentials,
    });
    assert(loggedIn.userId === registered.userId, 'cross-device login changed user identity');
    const refreshed = await request('/api/sessions/refresh', {
      method: 'POST',
      body: { refreshToken: loggedIn.refreshToken },
    });
    assert(refreshed.userId === registered.userId, 'refresh changed user identity');
    assert(refreshed.refreshToken !== loggedIn.refreshToken, 'user refresh did not rotate credentials');
    result.capabilities.anonymousRegisterLoginRefresh = true;

    const created = await request('/api/console/operators', {
      method: 'POST',
      token,
      body: { name: operator.name, role: 'director' },
    });
    createdOperator = true;
    temporaryPassword = String(created.temporaryPassword || '');
    assert(temporaryPassword, 'operator bootstrap did not return a temporary password');
    const firstOperatorLogin = await request('/api/console/auth/login', {
      method: 'POST',
      body: { username: operator.name, password: temporaryPassword, device: `${fixture}-operator-a` },
    });
    assert(firstOperatorLogin.passwordChangeRequired === true, 'temporary operator login did not require password change');
    operatorAccess = firstOperatorLogin.accessToken;
    await request('/api/console/me/password', {
      method: 'PATCH',
      token: operatorAccess,
      body: { oldPassword: temporaryPassword, newPassword: operator.password },
    });
    const finalOperatorLogin = await request('/api/console/auth/login', {
      method: 'POST',
      body: { username: operator.name, password: operator.password, device: `${fixture}-operator-b` },
    });
    assert(finalOperatorLogin.passwordChangeRequired === false, 'changed operator password remained temporary');
    operatorAccess = finalOperatorLogin.accessToken;
    const operatorRefresh = await request('/api/console/auth/refresh', {
      method: 'POST',
      body: { refreshToken: finalOperatorLogin.refreshToken, device: `${fixture}-operator-c` },
    });
    assert(operatorRefresh.accessToken && operatorRefresh.refreshToken
      && operatorRefresh.refreshToken !== finalOperatorLogin.refreshToken, 'operator refresh did not rotate credentials');
    operatorAccess = operatorRefresh.accessToken;
    result.capabilities.operatorBootstrapTempPassword = true;

    const knowledge = await request('/api/console/knowledge', { token: operatorAccess });
    const seed = knowledge.entries?.find((entry) => entry.id === 'rule-offside') || knowledge.entries?.[0];
    assert(seed?.id, 'release image has no seeded knowledge entry');
    originalEntry = seed;
    await request(`/api/console/knowledge/${encodeURIComponent(seed.id)}`, {
      method: 'PUT',
      token: operatorAccess,
      body: {
        topics: [fixture],
        answer,
        source: `release-eval-${fixture}`,
        confidence: 1,
        effectiveAt,
        priority: seed.priority ?? 0,
        inclusionGroup: seed.inclusionGroup ?? '',
        stickyTurns: seed.stickyTurns ?? 0,
        cooldownTurns: seed.cooldownTurns ?? 0,
        probability: seed.probability ?? 1,
      },
    });
    const createdEntry = await request('/api/console/knowledge', {
      method: 'POST',
      token: operatorAccess,
      body: {
        id: entryID,
        topics: [`${fixture}-new`],
        answer: `${answer} 新条目`,
        source: `release-eval-${fixture}`,
        confidence: 1,
        effectiveAt,
      },
      expectedStatus: 201,
    });
    assert(createdEntry.entry?.id === entryID, 'new knowledge entry was not returned');
    result.capabilities.knowledgeCuration = true;

    const userSocket = await openSocket(matchId, registered.accessToken, rootURL);
    try {
      const reply = await sendKnowledgeQuestion(userSocket, `什么是越位规则？${fixture}`);
      assert(reply.data?.text === answer, `knowledge WebSocket answer was not the saved text: ${JSON.stringify(reply)}`);
      result.capabilities.knowledgeWebSocket = true;
    } finally {
      await userSocket.close();
    }

    if (typeof restart === 'function') {
      await restart();
      const afterRestart = await request(`/api/console/knowledge/${encodeURIComponent(seed.id)}`, { token: operatorAccess });
      assert(afterRestart.entry?.answer === answer, 'curated knowledge answer did not survive restart');
      const afterSocket = await openSocket(`${matchId}-after-restart`, registered.accessToken, rootURL);
      try {
        const reply = await sendKnowledgeQuestion(afterSocket, `什么是越位规则？${fixture}`);
        assert(reply.data?.text === answer, 'knowledge WebSocket answer changed after restart');
      } finally {
        await afterSocket.close();
      }
      result.capabilities.knowledgeRestartPersistence = true;
    }

    result.capabilities.consoleBrowser = await runConsoleBrowser({
      baseURL: rootURL,
      username: operator.name,
      password: operator.password,
      artifactDirectory,
      timeoutMs,
    });
    result.ok = Object.values(result.capabilities).every((value) => value === true || value === 'passed');
    return result;
  } finally {
    if (originalEntry && operatorAccess) {
      await request(`/api/console/knowledge/${encodeURIComponent(originalEntry.id)}`, {
        method: 'PUT',
        token: operatorAccess,
        body: {
          topics: originalEntry.topics,
          answer: originalEntry.answer,
          source: originalEntry.source,
          confidence: originalEntry.confidence,
          effectiveAt: originalEntry.effectiveAt,
          priority: originalEntry.priority ?? 0,
          inclusionGroup: originalEntry.inclusionGroup ?? '',
          stickyTurns: originalEntry.stickyTurns ?? 0,
          cooldownTurns: originalEntry.cooldownTurns ?? 0,
          probability: originalEntry.probability ?? 1,
        },
      }).then(() => { restored = true; }, () => { result.cleanupError = 'seed_restore_failed'; });
    }
    if (createdOperator && operatorAccess) {
      await request(`/api/console/operators/${encodeURIComponent(operator.name)}`, {
        method: 'DELETE',
        token: operatorAccess,
      }).catch(() => { result.cleanupError = result.cleanupError || 'operator_cleanup_failed'; });
    }
    if (artifactDirectory) {
      await writeFile(join(artifactDirectory, 'release-flows.json'), JSON.stringify({ ...result, restored }, null, 2));
    }
  }

  async function request(path, options = {}) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), options.timeoutMs || timeoutMs);
    try {
      const headers = {
        Origin: rootURL,
        ...(options.body ? { 'content-type': 'application/json' } : {}),
        ...(options.token ? { Authorization: `Bearer ${options.token}` } : {}),
        ...(options.method && options.method !== 'GET' ? { 'Idempotency-Key': `release-${randomUUID()}` } : {}),
      };
      const response = await fetch(`${rootURL}${path}`, {
        method: options.method || 'GET',
        headers,
        body: options.body === undefined ? undefined : JSON.stringify(options.body),
        signal: controller.signal,
      });
      const text = await response.text();
      let body = text;
      try { body = text ? JSON.parse(text) : {}; } catch {}
      const expected = options.expectedStatus || (options.method === 'POST' && path.includes('/register') ? 201 : 200);
      if (response.status !== expected) {
        throw new Error(`${options.method || 'GET'} ${path} -> ${response.status} (expected ${expected}): ${redactResponse(text)}`);
      }
      return body;
    } finally {
      clearTimeout(timer);
    }
  }
}

async function openSocket(matchID, accessToken, baseURL) {
  const endpoint = new URL(baseURL);
  endpoint.protocol = endpoint.protocol === 'https:' ? 'wss:' : 'ws:';
  endpoint.pathname = `/ws/match/${matchID}`;
  const protocol = `qiuqiu-auth.${Buffer.from(accessToken).toString('base64url')}`;
  const socket = new WebSocket(endpoint, [protocol], { headers: { Origin: baseURL } });
  const messages = [];
  const waiters = [];
  socket.on('message', (data) => {
    let message;
    try { message = JSON.parse(data.toString()); } catch { return; }
    messages.push(message);
    for (const waiter of [...waiters]) {
      if (waiter.predicate(message)) {
        waiters.splice(waiters.indexOf(waiter), 1);
        clearTimeout(waiter.timer);
        waiter.resolve(message);
      }
    }
  });
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('WebSocket open timed out')), DEFAULT_TIMEOUT_MS);
    socket.once('open', () => { clearTimeout(timer); resolve(); });
    socket.once('error', (error) => { clearTimeout(timer); reject(error); });
  });
  return {
    send(message) { socket.send(JSON.stringify(message)); },
    waitFor(predicate, timeoutMs = DEFAULT_TIMEOUT_MS) {
      const existing = messages.find(predicate);
      if (existing) return Promise.resolve(existing);
      return new Promise((resolve, reject) => {
        const waiter = { predicate, resolve, reject, timer: setTimeout(() => {
          const index = waiters.indexOf(waiter);
          if (index >= 0) waiters.splice(index, 1);
          reject(new Error(`WebSocket message timed out: ${JSON.stringify(messages.slice(-6))}`));
        }, timeoutMs) };
        waiters.push(waiter);
      });
    },
    async close() {
      if (socket.readyState === WebSocket.CLOSED) return;
      await new Promise((resolve) => {
        const timer = setTimeout(resolve, 2_000);
        socket.once('close', () => { clearTimeout(timer); resolve(); });
        socket.close();
      });
    },
  };
}

async function sendKnowledgeQuestion(socket, text) {
  socket.send({ type: 'user_speech', signalId: `release-${randomUUID()}`, text, mode: 'text', audio: '' });
  return socket.waitFor((message) => message.type === 'event' && message.event === 'qiuqiu_reply'
    && message.data?.source === 'conversation' && message.data?.text);
}

async function runConsoleBrowser({ baseURL, username, password, artifactDirectory, timeoutMs }) {
  let chromium;
  try {
    ({ chromium } = await import('@playwright/test'));
  } catch {
    return 'skipped';
  }
  let browser;
  try {
    browser = await chromium.launch({
      headless: true,
      ...(process.env.PLAYWRIGHT_EXECUTABLE_PATH ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH } : {}),
    });
    const page = await browser.newPage();
    await page.goto(`${baseURL}/console/#/console/login`, { waitUntil: 'domcontentloaded', timeout: timeoutMs });
    await page.getByLabel('用户名').fill(username);
    await page.getByLabel('密码').fill(password);
    await page.getByRole('button', { name: '登录' }).click();
    await page.getByText('知识条目').first().click();
    await page.getByText('第二事实域').waitFor({ state: 'visible', timeout: timeoutMs });
    if (artifactDirectory) await page.screenshot({ path: join(artifactDirectory, 'console-knowledge.png'), fullPage: true });
    await browser.close();
    return 'passed';
  } catch (error) {
    await browser?.close().catch(() => {});
    if (artifactDirectory) await writeFile(join(artifactDirectory, 'console-browser-error.txt'), String(error.stack || error));
    return `failed: ${error.message}`;
  }
}

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

function redactResponse(text) {
  return String(text).replace(/("(?:accessToken|refreshToken|token|temporaryPassword)"\s*:\s*)"[^"]*"/g, '$1"[REDACTED]"');
}
