import { expect, test } from '@playwright/test';
import { readFile } from 'node:fs/promises';

const token = process.env.APP_TOKEN || 'qiuqiu-dev-token';

const characterTrace = {
  id: 'trace-character-affect',
  matchId: 'test',
  userId: 'user-character',
  input: '在吗',
  intent: 'smalltalk',
  output: '在，看着呢。',
  reason: 'relationship_plan_realized',
  latencyMs: 24,
  createdAt: '2026-12-18T20:00:00Z',
  retrievedEventIds: [],
  toolCalls: [],
  relationshipDecision: {
    id: 'decision-character-1',
    relationship: { stage: 'watch_buddy', repairActive: false },
    actions: ['react'],
    presentation: {
      state: 'reaction',
      expression: 'excited',
      motion: 'cheer',
      voiceStyle: 'excited',
      voiceEnergy: 0.9,
      voiceSpeed: 1.05,
      holdMs: 2600,
      returnMode: 'decay_to_focus',
    },
    speech: {
      content: {
        tone: 'playful',
        stance: 'reserve',
        hedgeLevel: 'mild',
        maxCharacters: 56,
        maxSentences: 2,
      },
    },
    affectTransition: {
      before: { valence: 0, arousal: 0.2, tension: 0.1, confidence: 0.6, engagement: 0.4 },
      after: { valence: 0.8, arousal: 1, tension: 0.2, confidence: 0.9, engagement: 0.8 },
      deltas: { valence: 0.8, arousal: 0.8, tension: 0.1, confidence: 0.3, engagement: 0.4 },
      trigger: 'goal',
      source: 'match',
      decayed: true,
      elapsedMs: 1200,
    },
  },
};

async function serveOperatorPage(page, options = {}) {
  const html = await readFile('client/assets/live2d/operator.html', 'utf8');
  const liveState = await readFile('client/assets/live2d/operator-live-state.js', 'utf8');
  const traces = options.traces ?? [characterTrace];
  await page.route('http://operator.test/**', async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith('/operator-live-state.js')) {
      return route.fulfill({ status: 200, contentType: 'text/javascript', body: liveState });
    }
    if (url.pathname.startsWith('/api/')) {
      let body;
      if (url.pathname.endsWith('/traces')) body = { traces };
      else if (url.pathname.endsWith('/memory-audit')) body = { events: [] };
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

test('导播台只读展示脱敏的情绪变化与策略摘要', async ({ page }) => {
  await serveOperatorPage(page);
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.operator.token', value);
  }, token);
  await page.goto('http://operator.test/operator.html#traces');

  const detail = page.locator('#traceDetail');
  await expect(detail).toContainText('情绪与策略');
  await expect(detail).toContainText('goal');
  await expect(detail).toContainText('已衰减');
  await expect(detail).toContainText('playful');
  await expect(detail).toContainText('reserve');
  await expect(detail).toContainText('mild');
  await expect(detail).toContainText('0.8');
  const text = await detail.innerText();
  expect(text).not.toContain('0.800000001');
  expect(text).not.toContain('memorySecret');
});

test('旧 Trace 缺少 affectTransition 与策略字段时日志页正常展示', async ({ page }) => {
  const legacyTrace = {
    id: 'trace-legacy-character',
    matchId: 'test',
    userId: 'user-character',
    input: '在吗',
    intent: 'smalltalk',
    output: '在，听着呢。',
    reason: 'deterministic_companion_policy',
    latencyMs: 12,
    createdAt: '2026-12-18T19:00:00Z',
    retrievedEventIds: [],
    toolCalls: [],
    relationshipDecision: {
      relationship: { stage: 'first_meeting' },
      actions: ['ack'],
    },
  };
  await serveOperatorPage(page, { traces: [legacyTrace] });
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.operator.token', value);
  }, token);
  await page.goto('http://operator.test/operator.html#traces');

  const detail = page.locator('#traceDetail');
  await expect(detail).toContainText('在，听着呢。');
  await expect(detail).toContainText('关系决策');
  await expect(detail).not.toContainText('情绪与策略');
});
