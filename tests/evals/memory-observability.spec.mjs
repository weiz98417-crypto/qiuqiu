import { expect, test } from '@playwright/test';
import { readFile } from 'node:fs/promises';

const token = process.env.APP_TOKEN || 'qiuqiu-dev-token';

const recallTrace = {
  id: 'trace-memory-recall',
  matchId: 'test',
  userId: 'user-memory',
  input: '这场的高位压迫怎么看？',
  intent: 'smalltalk',
  output: '这套压迫有东西。',
  reason: 'deterministic_companion_policy',
  latencyMs: 42,
  createdAt: '2026-07-15T20:00:00Z',
  retrievedEventIds: [],
  toolCalls: [],
  relationshipDecision: {
    relationship: { stage: 'familiar', actions: ['recall'] },
    actions: ['recall'],
    memories: [
      {
        id: 'memory_taste_1',
        kind: 'taste_evidence',
        payload: { subject: '高位压迫', direction: 'like' },
        status: 'active',
      },
    ],
  },
  memoryRecall: {
    enabled: true,
    strategy: 'hybrid_lexical_fallback',
    considered: 2,
    vectorDegraded: true,
    degradedReason: 'embedding_not_configured',
    candidates: [
      {
        memoryId: 'memory_taste_1',
        kind: 'taste_evidence',
        lexicalScore: 0.42,
        lexicalRank: 1,
        rrfScore: 0.5,
        decay: 0.97,
        finalScore: 0.48,
        selected: true,
        reason: 'taste_subject+lexical',
      },
      {
        memoryId: 'memory_old_1',
        kind: 'shared_moment',
        lexicalScore: 0.1,
        rrfScore: 0,
        decay: 0.1,
        finalScore: 0.02,
        selected: false,
        trimReason: 'below_threshold',
      },
    ],
    selected: [
      {
        memoryId: 'memory_taste_1',
        kind: 'taste_evidence',
        lexicalScore: 0.42,
        lexicalRank: 1,
        rrfScore: 0.5,
        decay: 0.97,
        finalScore: 0.48,
        selected: true,
        reason: 'taste_subject+lexical',
      },
    ],
  },
};

async function serveOperatorPage(page, options = {}) {
  const html = await readFile('client/assets/live2d/operator.html', 'utf8');
  const liveState = await readFile('client/assets/live2d/operator-live-state.js', 'utf8');
  const traces = options.traces ?? [recallTrace];
  const memoryAudit = options.memoryAudit ?? [
    {
      id: 'memory_control:user:delete:mh_abc:1',
      action: 'delete',
      kind: 'taste_evidence',
      count: 1,
      memoryIds: ['mh_abc123'],
      source: 'memory_control',
      createdAt: '2026-07-15T20:05:00Z',
    },
  ];
  await page.route('http://operator.test/**', async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith('/operator-live-state.js')) {
      return route.fulfill({ status: 200, contentType: 'text/javascript', body: liveState });
    }
    if (url.pathname.startsWith('/api/')) {
      let body;
      if (url.pathname.endsWith('/traces')) body = { traces };
      else if (url.pathname.endsWith('/memory-audit')) body = { events: memoryAudit };
      else if (url.pathname.endsWith('/state')) body = { snapshot: { score: { home: 1, away: 0 }, period: 'first_half', clock: '20:00' } };
      else if (url.pathname.endsWith('/events')) body = { events: [], conflicts: [] };
      else if (url.pathname.endsWith('/clock')) body = { clock: { period: 'first_half', elapsedSeconds: 1200, running: true, version: 1 }, snapshot: { score: { home: 1, away: 0 } } };
      else if (url.pathname.endsWith('/config')) body = { config: {}, snapshot: { score: { home: 1, away: 0 } } };
      else body = { revisions: [] };
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
    }
    return route.fulfill({ status: 200, contentType: 'text/html', body: html });
  });
}

test('导播台只读展示脱敏的记忆召回与记忆控制审计', async ({ page }) => {
  await serveOperatorPage(page);
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.operator.token', value);
  }, token);
  await page.goto('http://operator.test/operator.html#traces');

  await expect(page.locator('#traceDetail')).toContainText('记忆召回');
  await expect(page.locator('#traceDetail')).toContainText('hybrid_lexical_fallback');
  await expect(page.locator('#traceDetail')).toContainText('向量降级');
  await expect(page.locator('#traceDetail')).toContainText('memory_taste_1');
  await expect(page.locator('#traceDetail')).toContainText('below_threshold');
  const recallText = await page.locator('#traceDetail').innerText();
  expect(recallText).not.toContain('"vector": [');
  expect(recallText).not.toContain('embedding": [');

  await expect(page.locator('#memoryAuditList')).toContainText('删除单条');
  await expect(page.locator('#memoryAuditList')).toContainText('偏好');
  await expect(page.locator('#memoryAuditList')).toContainText('mh_abc123');
  await expect(page.locator('#memoryAuditCount')).toHaveText('1');
  const auditText = await page.locator('#memoryAuditList').innerText();
  expect(auditText).not.toContain('高位压迫');
  expect(auditText).not.toContain('memory_taste_1');
});

test('旧 Trace 缺少 memoryRecall 时日志页正常展示', async ({ page }) => {
  const legacyTrace = {
    id: 'trace-legacy',
    matchId: 'test',
    userId: 'user-memory',
    input: '在吗',
    intent: 'smalltalk',
    output: '在，听着呢。',
    reason: 'deterministic_companion_policy',
    latencyMs: 10,
    createdAt: '2026-07-15T19:00:00Z',
    retrievedEventIds: [],
    toolCalls: [],
  };
  await serveOperatorPage(page, { traces: [legacyTrace], memoryAudit: [] });
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.operator.token', value);
  }, token);
  await page.goto('http://operator.test/operator.html#traces');

  await expect(page.locator('#traceList')).toContainText('在吗');
  await expect(page.locator('#traceDetail')).toContainText('在，听着呢。');
  await expect(page.locator('#traceDetail')).not.toContainText('记忆召回');
  await expect(page.locator('#memoryAuditList')).toContainText('暂无记忆控制记录');
});
