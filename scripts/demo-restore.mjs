#!/usr/bin/env node
import fs from 'node:fs/promises';
import { config as liveConfig, goal } from './demo-fixtures.mjs';
import { finishedMatches, scheduledMatches, loadEspnMatch, finishedConfig, scheduledConfig } from './demo-history.mjs';
import { loginOperator, loginUser, openDemoSocket, requestJSON, stableKey } from './demo-session.mjs';

const base = process.env.QIUQIU_BASE_URL || 'http://localhost:8080';
const matchId = process.env.QIUQIU_MATCH_ID || 'test';
if (matchId !== 'test' && !matchId.startsWith('demo-')) throw new Error('Only local demo match IDs may be seeded.');
const token = await loginOperator(base);
const read = path => requestJSON(base, path, { token });
const write = (path, body, method = 'POST') => requestJSON(base, path, {
  token, method, body, idempotencyKey: stableKey(path, body),
});
const route = (id, resource) => `/api/matches/${encodeURIComponent(id)}/${resource}`;

async function configure(id, desired) {
  const { config } = await read(route(id, 'config'));
  // Preserve the lifecycle and all existing events, interactions and memories.
  if (config.updatedAt && config.homeTeam !== desired.homeTeam) throw new Error(`Refusing to replace a different home team: ${id}`);
  if (config.updatedAt && config.awayTeam !== desired.awayTeam) throw new Error(`Refusing to replace a different away team: ${id}`);
  return write(route(id, 'config'), { ...desired, lifecycle: config.lifecycle || 'draft' });
}

async function advance(id, target) {
  const order = ['draft', 'scheduled', 'live', 'finished'];
  const { config } = await read(route(id, 'config'));
  const current = order.indexOf(config.lifecycle || 'draft');
  if (current < 0 || current > order.indexOf(target)) throw new Error(`Refusing lifecycle rollback: ${id}`);
  for (let index = current + 1; index <= order.indexOf(target); index++) {
    await write(route(id, 'lifecycle'), { lifecycle: order[index] });
  }
}

async function clock(id, period, seconds) {
  let { clock } = await read(route(id, 'clock'));
  if (clock.running) {
    ({ clock } = await write(route(id, 'clock'), { action: 'pause', expectedVersion: clock.version }, 'PATCH'));
  }
  if (clock.period !== period || clock.elapsedSeconds !== seconds) {
    await write(route(id, 'clock'), { action: 'set', period, elapsedSeconds: seconds, expectedVersion: clock.version }, 'PATCH');
  }
}

function validate(seed) {
  if (!seed.sourceCompleted) throw new Error(`Finished source is not complete: ${seed.matchId}`);
  if (seed.homePlayers.length < 11 || seed.awayPlayers.length < 11) throw new Error(`Incomplete source rosters: ${seed.matchId}`);
  const score = { home: 0, away: 0 };
  for (const event of seed.events) {
    if (event.eventType === 'goal') {
      if (!['home', 'away'].includes(event.teamId)) throw new Error(`Goal has no side: ${seed.matchId}`);
      score[event.teamId]++;
    }
    event.score = { ...score };
  }
  if (score.home !== seed.homeScore || score.away !== seed.awayScore) throw new Error(`Source goal total mismatch: ${seed.matchId}`);
}

const report = { startedAt: new Date().toISOString(), base, restored: [], conversation: [] };
const history = process.env.QIUQIU_SEED_FINISHED !== '0'
  ? await Promise.all(finishedMatches.map(loadEspnMatch)) : [];
const scheduled = process.env.QIUQIU_SEED_FINISHED !== '0'
  ? await Promise.all(scheduledMatches.map(loadEspnMatch)) : [];
// Validate every finished source before making the first mutation.
history.forEach(validate);
for (const seed of history) {
  await configure(seed.matchId, finishedConfig(seed));
  const { config } = await read(route(seed.matchId, 'config'));
  if (config.lifecycle !== 'finished') await advance(seed.matchId, 'live');
  const existing = (await read(route(seed.matchId, 'events'))).events;
  for (const event of seed.events) {
    if (!existing.some(old => old.providerName === event.providerName && old.providerEventId === event.providerEventId)) {
      await write(route(seed.matchId, 'events'), event);
    }
  }
  await clock(seed.matchId, 'fulltime', 5400);
  await advance(seed.matchId, 'finished');
  const { snapshot } = await read(route(seed.matchId, 'state'));
  if (snapshot.score.home !== seed.homeScore || snapshot.score.away !== seed.awayScore) throw new Error(`Restored score mismatch: ${seed.matchId}`);
  report.restored.push({ matchId: seed.matchId, lifecycle: 'finished', teams: [seed.homeTeam, seed.awayTeam], score: snapshot.score, events: seed.events.length, sourceUrl: seed.sourceUrl });
  console.log(`Restored ${seed.matchId}: ${seed.homeTeam} ${seed.homeScore}-${seed.awayScore} ${seed.awayTeam}`);
}
for (const seed of scheduled) {
  // This original fixture is a pre-match demonstration. Its real source has
  // since finished; label the replay explicitly instead of claiming it is upcoming.
  const desired = scheduledConfig(seed);
  if (seed.sourceCompleted) {
    desired.competition += '（赛前演示）';
    desired.round = '赛前演示 · 使用原比赛阵容，尚未启动回放';
  }
  await configure(seed.matchId, desired);
  await clock(seed.matchId, 'pre_match', 0);
  await advance(seed.matchId, 'scheduled');
  report.restored.push({ matchId: seed.matchId, lifecycle: 'scheduled', teams: [seed.homeTeam, seed.awayTeam], preMatchReplay: seed.sourceCompleted, sourceUrl: seed.sourceUrl });
}

await configure(matchId, liveConfig);
await advance(matchId, 'live');
await clock(matchId, 'first_half', 1450);
let socket;
if (process.env.QIUQIU_SEED_LIFE !== '0') {
  const session = await loginUser(base);
  socket = await openDemoSocket(base, matchId, session);
  report.userId = session.userId;
}
try {
  const existing = (await read(route(matchId, 'events'))).events;
  if (process.env.QIUQIU_SEED_GOAL !== '0' && !existing.some(e => e.providerName === 'demo-seed' && e.eventType === 'goal' && e.playerName === goal.playerName)) {
    const event = { ...goal, providerEventId: 'spain-germany-simulated-goal-2410', evidence: { provider: 'local-demo', originalDescription: '明确模拟的西班牙—德国演示赛事件' } };
    await write(route(matchId, 'events'), event);
    if (socket) {
      const reply = await socket.waitFor(m => m.type === 'event' && m.event === 'qiuqiu_reply' && m.data?.source !== 'conversation', 0, 15000).catch(() => null);
      if (reply) socket.acknowledge(reply);
      report.proactiveReceived = Boolean(reply);
    }
  }
  if (socket) {
    for (const [index, text] of [
      '现在比分多少，刚才是谁进的球？',
      '这场演示我支持西班牙，喜欢看战术分析。',
      '下半场再聊德国的调整。',
      '帮我分析一下草皮对节奏的影响？',
    ].entries()) {
      const reply = await socket.ask(text, `demo-restore-${Date.now()}-${index}`);
      report.conversation.push({ text, reply: reply.data.text, traceId: reply.data.traceId });
    }
  }
} finally { await socket?.close(); }
report.finishedAt = new Date().toISOString();
report.catalog = (await read('/api/matches/catalog')).matches;
await fs.mkdir(new URL('../artifacts/local-ui/', import.meta.url), { recursive: true });
await fs.writeFile(new URL('../artifacts/local-ui/demo-restoration.json', import.meta.url), JSON.stringify(report, null, 2));
console.log(JSON.stringify({ ok: true, counts: Object.fromEntries(['live', 'scheduled', 'finished'].map(status => [status, report.catalog.filter(m => m.status === status).length])), userId: report.userId, turns: report.conversation.length }, null, 2));
