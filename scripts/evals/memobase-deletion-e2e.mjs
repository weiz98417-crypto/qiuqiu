import http from 'node:http';
import { createHash, randomUUID } from 'node:crypto';
import { spawn } from 'node:child_process';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../..', import.meta.url));
const artifactDir = join(root, 'artifacts', 'evals', 'memobase-deletion');
const suffix = randomUUID().slice(0, 8);
const project = `qiuqiu-memobase-acceptance-${suffix}`;
const runDir = join(artifactDir, project);
const network = `${project}-net`;
const pg = `${project}-pg`;
const redis = `${project}-redis`;
const app = `${project}-app`;
const peer = `${project}-peer`;
const restoreRedis = `${project}-restore-redis`;
const restoreApp = `${project}-restore-app`;
const ctl = `${project}-privacyctl`;
const baseline = process.argv.includes('--baseline');
const upstreamImage = 'ghcr.io/memodb-io/memobase@sha256:1647d7c706434273f9b5738cadec767ff9b90af0010156198740a191a1e0262f';
const image = process.env.QIUQIU_MEMOBASE_IMAGE || (baseline ? upstreamImage : 'qiuqiu-memobase:0.0.42-erasure-v1');
let pinnedImage = image;
const privacyctlImage = process.env.QIUQIU_PRIVACYCTL_IMAGE || 'qiuqiu-stage0-memobase-privacy';
const postgresImage = process.env.QIUQIU_MEMOBASE_POSTGRES_IMAGE || 'pgvector/pgvector:pg16';
const createdContainers = [];
let networkCreated = false;
const password = `pw-${randomUUID()}`;
const accessToken = `token-${randomUUID()}`;
const localUserId = `usr_memobase_acceptance_${suffix}`;
const userId = remoteUserID(localUserId);
let fixturePort;
let llmRequests = 0;
let slowMode = false;
const heldLLM = [];
const llmRequestTrace = [];
const completedScenarios = new Set();
const results = {
  image, project, baseline, startedAt: new Date().toISOString(),
  scope: `real provider and PostgreSQL/Redis; ${baseline ? 'upstream baseline' : 'two patched replicas'}; synthetic local LLM, no end-user delivery test`,
  restoreMethod: baseline ? 'manual SQL baseline replay' : 'independent deletion registry, privacyctl, restored provider and restored Redis',
  checks: [],
};

const llmServer = http.createServer(async (request, response) => {
  if (request.url === '/v1/embeddings') return json(response, 200, { data: [{ embedding: [0] }], model: 'fixture', usage: { prompt_tokens: 1, total_tokens: 1 } });
  if (request.url !== '/v1/chat/completions') return json(response, 404, { error: 'not found' });
  const body = await readBody(request);
  const contentIn = body?.messages?.map((message) => String(message.content)).join('\n') ?? '';
  const scenario = contentIn.includes('LEASE-LOSS') ? 'leaseLoss' : contentIn.includes('WORKER-CRASH') ? 'workerCrash' : contentIn.includes('CRASH-CASE') ? 'crash' : contentIn.includes('PRIVATE-DELETE-ME') ? 'primary' : 'startup';
  const requestId = ++llmRequests;
  const trace = { requestId, scenario, receivedAt: new Date().toISOString(), receivedAfterScenarioDelete: completedScenarios.has(scenario), containsSyntheticPrivateInput: scenario !== 'startup' };
  llmRequestTrace.push(trace);
  response.once('close', () => { if (!trace.fixtureResponseAt) trace.providerDisconnectedBeforeFixtureResponseAt = new Date().toISOString(); });
  if (slowMode && scenario !== 'startup') await new Promise((resolve) => heldLLM.push({ resolve, requestId, scenario }));
  const scenarioMarker = { primary: 'PRIVATE-DELETE-ME', crash: 'CRASH-CASE', workerCrash: 'WORKER-CRASH', leaseLoss: 'LEASE-LOSS' }[scenario];
  const content = scenarioMarker ? '- preferences::fixture::' + scenarioMarker + ' private inflight marker' : '- basic_info::favorite_team::Fixture United';
  if (!response.destroyed && !response.writableEnded) trace.fixtureResponseAt = new Date().toISOString();
  json(response, 200, { id: `fixture-${requestId}`, object: 'chat.completion', model: body?.model ?? 'fixture', choices: [{ index: 0, message: { role: 'assistant', content }, finish_reason: 'stop' }], usage: { prompt_tokens: 5, completion_tokens: 4, total_tokens: 9, prompt_tokens_details: { cached_tokens: 0 } } });
});

async function main() {
  await mkdir(runDir, { recursive: true });
  await new Promise((resolve) => llmServer.listen(0, '0.0.0.0', resolve));
  fixturePort = llmServer.address().port;
  try {
    await run('docker', ['network', 'create', network], true);
    networkCreated = true;
    await create(pg, ['--network', network, '-e', 'POSTGRES_DB=memobase', '-e', 'POSTGRES_USER=memobase', '-e', `POSTGRES_PASSWORD=${password}`, postgresImage]);
    await start(pg);
    await create(redis, ['--network', network, 'redis:7-alpine']);
    await start(redis);
    await waitFor(async () => (await run('docker', ['exec', pg, 'pg_isready', '-U', 'memobase', '-d', 'memobase'], true)).code === 0, 90000);
    await waitFor(async () => (await run('docker', ['exec', redis, 'redis-cli', 'ping'], true)).stdout.trim() === 'PONG', 30000);
    results.storageImages = { postgres: await imageEvidence(postgresImage), redis: await imageEvidence('redis:7-alpine') };
    results.postgresVersion = (await run('docker', ['exec', pg, 'postgres', '--version'], true)).stdout.trim();
    results.redisVersion = (await run('docker', ['exec', redis, 'redis-server', '--version'], true)).stdout.trim();
    results.providerImage = await imageEvidence(image);
    pinnedImage = results.providerImage.id;
    let base = await createProvider(app);
    let peerBase = baseline ? base : await createProvider(peer);
    check('healthcheck', true, baseline ? 'pinned upstream provider ready' : 'both pinned-overlay replicas reached the same PostgreSQL and Redis');
    const headers = { Authorization: `Bearer ${accessToken}`, 'Content-Type': 'application/json' };
    const request = (endpoint, path, method = 'GET', body) => api(endpoint, path, { method, headers, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
    const user = await request(base, '/api/v1/users', 'POST', { id: userId, data: { marker: 'DELETE-ME' } });
    check('create-user', user.errno === 0 && user.data?.id === userId, user);
    const profile = await request(base, `/api/v1/users/profile/${userId}`, 'POST', { content: 'PRIVATE-DELETE-ME', attributes: { topic: 'preferences', sub_topic: 'reply_style' } });
    check('create-profile', profile.errno === 0, profile);
    await request(base, `/api/v1/users/profile/${userId}`);
    const cached = await redisKeys('user_profiles::*');
    check('profile-cache-created', cached.some((key) => key.includes(userId)), cached);
    const retainedUserId = randomUUID();
    await request(base, '/api/v1/users', 'POST', { id: retainedUserId, data: { marker: 'RETAIN-ME' } });
    await insert(base, userId, 'STARTER PRIVATE-DELETE-ME', headers);
    const synthesized = await request(base, `/api/v1/users/buffer/${userId}/chat?wait_process=true`, 'POST');
    check('initial-history-synthesis', synthesized.errno === 0, synthesized);
    await query('memobase', `INSERT INTO user_statuses (id,user_id,project_id,type,attributes) VALUES ('${randomUUID()}','${userId}','__root__','fixture','{"marker":"PRIVATE-DELETE-ME"}')`);
    results.statusFixtureSetup = 'direct SQL; pinned provider has no public status creation endpoint';

    slowMode = true;
    await insert(base, userId, 'INFLIGHT PRIVATE-DELETE-ME', headers);
    const firstFlush = await request(base, `/api/v1/users/buffer/${userId}/chat?wait_process=false`, 'POST');
    await waitFor(() => Promise.resolve(heldLLM.some((item) => item.scenario === 'primary')), 15000);
    await insert(peerBase, userId, 'PENDING PRIVATE-DELETE-ME', headers);
    const secondFlush = await request(peerBase, `/api/v1/users/buffer/${userId}/chat?wait_process=false`, 'POST');
    await waitFor(async () => (await redisKeys('*user_buffer_queue*')).some((key) => key.includes(userId)), 15000);
    results.beforeDeletion = { firstFlush, secondFlush, keys: await redisKeys('*'), tableCounts: await tableCounts(userId) };
    if (!baseline) {
      results.backupOwners = (await query('memobase', `SELECT DISTINCT owner_id FROM qiuqiu_privacy_operations WHERE user_id='${userId}' ORDER BY owner_id`)).split(/\r?\n/).filter(Boolean);
      results.originalRuntimes = { app: (await request(base, '/api/v1/privacy/runtime')).data?.owner_id, peer: (await request(peerBase, '/api/v1/privacy/runtime')).data?.owner_id };
    }
    results.backupCreatedAt = new Date().toISOString();
    await run('docker', ['exec', pg, 'pg_dump', '-U', 'memobase', '-d', 'memobase', '-Fc', '-f', '/tmp/pre-deletion.dump'], true);
    await run('docker', ['cp', `${pg}:/tmp/pre-deletion.dump`, join(runDir, 'pre-deletion.dump')], true);
    await run('docker', ['exec', redis, 'redis-cli', 'SAVE'], true);
    await run('docker', ['cp', `${redis}:/data/dump.rdb`, join(runDir, 'pre-deletion-redis.rdb')], true);

    let deleteReturned = false;
    let fixtureReleased = false;
    let completedWhileFixtureHeld = false;
    const deletionPromise = request(peerBase, `/api/v1/users/${userId}`, 'DELETE').then((response) => {
      deleteReturned = true;
      if (response.errno === 0) completedScenarios.add('primary');
      completedWhileFixtureHeld = !fixtureReleased && heldLLM.some((item) => item.scenario === 'primary');
      results.deleteResponseAt = new Date().toISOString();
      return response;
    });
    await delay(750);
    results.atDeletion = { keys: await redisKeys('*'), tableCounts: await tableCounts(userId), heldLLM: heldLLM.length, deleteReturnedBeforeFixtureRelease: deleteReturned };
    if (!baseline) {
      await waitFor(async () => (await query('memobase', `SELECT state FROM qiuqiu_privacy_tombstones WHERE user_id='${userId}'`)).trim() === 'pending', 10000);
      const newWork = [
        await request(base, '/api/v1/users', 'POST', { id: userId, data: {} }),
        await insert(base, userId, 'FORBIDDEN PRIVATE-DELETE-ME', headers),
        await request(base, `/api/v1/users/profile/${userId}`, 'POST', { content: 'FORBIDDEN PRIVATE-DELETE-ME', attributes: { topic: 'preferences', sub_topic: 'fixture' } }),
      ];
      check('deleting-subject-peer-new-work-rejected', newWork.every((response) => response.errno === 410), newWork);
    }
    fixtureReleased = true;
    results.fixtureReleasedAt = new Date().toISOString();
    releaseLLM();
    const deletion = await deletionPromise;
    check('delete-user', deletion.errno === 0, deletion);
    check('delete-waits-for-inflight-generation', !completedWhileFixtureHeld, { completedWhileFixtureHeld, responseAt: results.deleteResponseAt, fixtureReleasedAt: results.fixtureReleasedAt });
    const keysAtCompletion = deleteReturned && results.atDeletion.deleteReturnedBeforeFixtureRelease ? results.atDeletion.keys.filter((key) => key.includes(userId)) : (await redisKeys('*')).filter((key) => key.includes(userId));
    check('redis-user-work-removed-at-completion', keysAtCompletion.length === 0, keysAtCompletion);
    const gone = await request(base, `/api/v1/users/${userId}`);
    check('user-404-after-delete', gone.errno === 404, gone);
    const counts = await tableCounts(userId);
    check('database-user-rows-removed', counts.every((row) => row.count === 0), counts);
    check('other-user-retained', (await request(base, `/api/v1/users/${retainedUserId}`)).errno === 0, retainedUserId);
    check('no-new-private-llm-input-after-delete', !llmRequestTrace.some((request) => request.scenario === 'primary' && request.receivedAfterScenarioDelete), llmRequestTrace.filter((request) => request.receivedAfterScenarioDelete));
    const recreation = await request(peerBase, '/api/v1/users', 'POST', { id: userId, data: { marker: 'RECREATE-SAME-REMOTE-ID' } });
    if (baseline) {
      results.providerRecreation = { informational: true, sameOldRemoteIdAllowed: recreation.errno === 0, createResponse: recreation, localCredentialBoundaryTested: false };
      if (recreation.errno === 0) await request(base, `/api/v1/users/${userId}`, 'DELETE');
    } else {
      check('durable-fence-blocks-old-id-recreation', recreation.errno === 410, recreation);
      check('repeat-delete-idempotent', (await request(peerBase, `/api/v1/users/${userId}`, 'DELETE')).errno === 0, await attestation(peerBase, userId, headers));
      const proof = await attestation(peerBase, userId, headers);
      check('completed-erasure-attestation', validAttestation(proof, userId), proof);
      const staleSQL = await query('memobase', `INSERT INTO users(id,project_id,additional_fields) VALUES ('${userId}','__root__','{}')`).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('QIUQIU_PRIVACY_FENCED') }));
      check('database-fence-rejects-direct-old-id-write', staleSQL.rejected, staleSQL);
    }
    await run('docker', ['restart', app], true);
    base = await providerBase(app);
    await healthy(base);
    results.afterRestart = { keys: await redisKeys('*'), tableCounts: await tableCounts(userId) };
    check('restart-no-deleted-user-rows', results.afterRestart.tableCounts.every((row) => row.count === 0), results.afterRestart);
    if (!baseline) {
      check('restart-preserves-old-id-fence', (await request(base, '/api/v1/users', 'POST', { id: userId, data: {} })).errno === 410, await attestation(base, userId, headers));
      await interruptedDelete(base, peerBase, headers, request);
      peerBase = await providerBase(peer);
      await crashedWorker(base, peerBase, headers, request);
      base = await providerBase(app);
      await lostDatabaseLease(base, peerBase, headers, request);
      await redisFailure(peerBase, headers, request);
    }
    await restoreAcceptance(headers, retainedUserId);
    if (!baseline) check('no-private-llm-call-after-any-completed-scenario', !llmRequestTrace.some((trace) => trace.receivedAfterScenarioDelete && trace.containsSyntheticPrivateInput), llmRequestTrace.filter((trace) => trace.receivedAfterScenarioDelete));
    results.llmRequests = llmRequests;
    results.llmRequestTrace = llmRequestTrace;
    results.verdict = results.checks.every((item) => item.ok) ? 'pass' : 'blocked';
  } catch (error) {
    results.verdict = 'error';
    results.error = safeError(error);
  } finally {
    releaseLLM();
    results.llmRequests = llmRequests;
    results.llmRequestTrace = llmRequestTrace;
    results.finishedAt = new Date().toISOString();
    try {
      const logs = [];
      for (const container of createdContainers) {
        const output = await run('docker', ['logs', container], true).catch((error) => ({ stdout: '', stderr: safeError(error) }));
        logs.push(`${container}\n${output.stdout}${output.stderr}`);
      }
      await writeFile(join(runDir, 'logs.txt'), safeError(logs.join('\n')));
      await saveResults();
    } catch (error) { results.verdict = 'error'; results.artifactError = safeError(error); }
    finally {
      results.cleanup = await cleanup();
      llmServer.closeAllConnections();
      await new Promise((resolve) => llmServer.close(resolve));
      if (!results.cleanup.ok) results.verdict = 'error';
      try { await saveResults(); } catch (error) { results.verdict = 'error'; process.stderr.write(`${safeError(error)}\n`); }
    }
  }
  process.stdout.write(`${JSON.stringify({ project, verdict: results.verdict, passed: results.checks.filter((check) => check.ok).length, checks: results.checks.length, cleanup: results.cleanup, artifact: join(runDir, 'result.json') })}\n`);
  if (results.verdict !== 'pass') process.exitCode = 1;
}

async function interruptedDelete(base, peerBase, headers, request) {
  const crashUser = randomUUID();
  await request(base, '/api/v1/users', 'POST', { id: crashUser, data: {} });
  slowMode = true;
  await insert(base, crashUser, 'CRASH-CASE INFLIGHT PRIVATE-DELETE-ME', headers);
  await request(base, `/api/v1/users/buffer/${crashUser}/chat?wait_process=false`, 'POST');
  await waitFor(() => Promise.resolve(heldLLM.some((item) => item.scenario === 'crash')), 15000);
  const deletion = request(peerBase, `/api/v1/users/${crashUser}`, 'DELETE').then((response) => ({ response }), (error) => ({ interrupted: true, error: safeError(error) }));
  await waitFor(async () => (await query('memobase', `SELECT state FROM qiuqiu_privacy_tombstones WHERE user_id='${crashUser}'`)).trim() === 'pending', 10000);
  await run('docker', ['kill', peer], true);
  const killedResponse = await deletion;
  check('interrupted-delete-not-completed', killedResponse.interrupted === true, killedResponse);
  const pending = await query('memobase', `SELECT state FROM qiuqiu_privacy_tombstones WHERE user_id='${crashUser}'`);
  check('interrupted-delete-durable-pending-fence', pending.trim() === 'pending' && (await insert(base, crashUser, 'CRASH-CASE FORBIDDEN PRIVATE-DELETE-ME', headers)).errno === 410, { state: pending.trim() });
  releaseLLM();
  await start(peer);
  const restarted = await providerBase(peer);
  await healthy(restarted);
  const retried = await request(restarted, `/api/v1/users/${crashUser}`, 'DELETE');
  if (retried.errno === 0) completedScenarios.add('crash');
  const proof = await attestation(restarted, crashUser, headers);
  check('interrupted-delete-retry-after-peer-restart', retried.errno === 0 && validAttestation(proof, crashUser), { retried, proof });
  check('interrupted-delete-no-rows-or-redis-work', (await tableCounts(crashUser)).every((row) => row.count === 0) && !(await redisKeys('*')).some((key) => key.includes(crashUser)), { tableCounts: await tableCounts(crashUser) });
}

async function redisFailure(base, headers, request) {
  const failureUser = randomUUID();
  await request(base, '/api/v1/users', 'POST', { id: failureUser, data: {} });
  await run('docker', ['stop', redis], true);
  try {
    const deletion = await request(base, `/api/v1/users/${failureUser}`, 'DELETE');
    check('redis-unavailable-delete-cannot-complete', deletion.errno !== 0, deletion);
    const proof = await attestation(base, failureUser, headers);
    check('redis-unavailable-attestation-cannot-pass', !validAttestation(proof, failureUser), proof);
  } finally { await start(redis); }
  await waitFor(async () => (await run('docker', ['exec', redis, 'redis-cli', 'ping'], true)).stdout.trim() === 'PONG', 30000);
  const retried = await request(base, `/api/v1/users/${failureUser}`, 'DELETE');
  check('redis-unavailable-delete-retry-cleans', retried.errno === 0 && validAttestation(await attestation(base, failureUser, headers), failureUser), retried);
}

async function crashedWorker(base, peerBase, headers, request) {
  const crashedUser = randomUUID();
  const runtime = await request(base, '/api/v1/privacy/runtime');
  const owner = runtime.data?.owner_id;
  if (!owner) throw new Error('provider runtime identity is missing');
  await request(base, '/api/v1/users', 'POST', { id: crashedUser, data: {} });
  slowMode = true;
  await insert(base, crashedUser, 'WORKER-CRASH INFLIGHT PRIVATE-DELETE-ME', headers);
  await request(base, `/api/v1/users/buffer/${crashedUser}/chat?wait_process=false`, 'POST');
  await waitFor(() => Promise.resolve(heldLLM.some((item) => item.scenario === 'workerCrash')), 15000);
  await run('docker', ['kill', app], true);
  const stopped = JSON.parse((await run('docker', ['inspect', app], true)).stdout)[0];
  check('crashed-runtime-independently-confirmed-stopped', stopped.State.Running === false && stopped.Name === `/${app}`, { container: app, owner, running: stopped.State.Running, exitCode: stopped.State.ExitCode });
  const unresolved = await request(peerBase, `/api/v1/users/${crashedUser}`, 'DELETE');
  const proof = await attestation(peerBase, crashedUser, headers);
  const claimCount = Number((await query('memobase', `SELECT count(*) FROM qiuqiu_privacy_operations WHERE user_id='${crashedUser}' AND owner_id='${owner}'`)).trim());
  check('lost-runtime-claims-prevent-false-completion', unresolved.errno === 503 && !validAttestation(proof, crashedUser) && claimCount > 0, { unresolved, proof, claimCount });
  const withoutConfirmation = await run('docker', ['exec', peer, '/app/.venv/bin/python', '-m', 'memobase_server.privacy', 'reclaim', '--owner', owner], true).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('independently confirmed stopped runtime') }));
  check('crashed-runtime-reclaim-requires-confirmation', withoutConfirmation.rejected, withoutConfirmation);
  const reclaimed = await run('docker', ['exec', peer, '/app/.venv/bin/python', '-m', 'memobase_server.privacy', 'reclaim', '--owner', owner, '--confirmed-runtime-stopped'], true);
  releaseLLM();
  const retried = await request(peerBase, `/api/v1/users/${crashedUser}`, 'DELETE');
  if (retried.errno === 0) completedScenarios.add('workerCrash');
  const finalProof = await attestation(peerBase, crashedUser, headers);
  check('scoped-crashed-runtime-reclaim-allows-delete-retry', retried.errno === 0 && validAttestation(finalProof, crashedUser), { reclaimed: reclaimed.stdout.trim(), retried, finalProof });
  await start(app);
  const restarted = await providerBase(app);
  await healthy(restarted);
  check('crashed-runtime-restart-retains-fence', (await request(restarted, '/api/v1/users', 'POST', { id: crashedUser, data: {} })).errno === 410, await attestation(restarted, crashedUser, headers));
}

async function lostDatabaseLease(base, peerBase, headers, request) {
  const lostUser = randomUUID();
  await request(base, '/api/v1/users', 'POST', { id: lostUser, data: {} });
  slowMode = true;
  await insert(base, lostUser, 'LEASE-LOSS INFLIGHT PRIVATE-DELETE-ME', headers);
  await request(base, `/api/v1/users/buffer/${lostUser}/chat?wait_process=false`, 'POST');
  await waitFor(() => Promise.resolve(heldLLM.some((item) => item.scenario === 'leaseLoss')), 15000);
  const pids = (await query('memobase', `SELECT DISTINCT pid FROM pg_locks WHERE locktype='advisory' AND granted AND mode='ShareLock' AND classid::bigint=((hashtextextended('${lostUser}',724617)>>32)&4294967295) AND objid::bigint=(hashtextextended('${lostUser}',724617)&4294967295) AND objsubid=1`)).split(/\r?\n/).filter(Boolean).map(Number);
  check('database-lease-loss-targets-subject-advisory-owners', pids.length > 0 && pids.every(Number.isInteger), { userId: lostUser, pids });
  if (!pids.length) throw new Error('no subject advisory owner; cannot inject database session loss');
  let completionAt;
  const deletion = request(peerBase, `/api/v1/users/${lostUser}`, 'DELETE').then((response) => { completionAt = new Date().toISOString(); if (response.errno === 0) completedScenarios.add('leaseLoss'); return response; });
  await waitFor(async () => (await query('memobase', `SELECT state FROM qiuqiu_privacy_tombstones WHERE user_id='${lostUser}'`)).trim() === 'pending', 10000);
  const heldProof = await attestation(peerBase, lostUser, headers);
  check('held-runtime-claim-blocks-before-database-lease-loss', !validAttestation(heldProof, lostUser) && heldProof.data?.in_flight > 0, heldProof);
  const terminated = await query('memobase', `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE pid IN (${pids.join(',')})`);
  const firstResponse = await deletion;
  const initialProof = await attestation(peerBase, lostUser, headers);
  const traceForUser = () => llmRequestTrace.filter((trace) => trace.scenario === 'leaseLoss');
  const firstCompletedSafely = firstResponse.errno === 0 && traceForUser().length > 0 && traceForUser().every((trace) => trace.providerDisconnectedBeforeFixtureResponseAt && Date.parse(trace.providerDisconnectedBeforeFixtureResponseAt) <= Date.parse(completionAt));
  check('database-lease-loss-never-completes-before-http-cancel', firstResponse.errno === 503 || firstCompletedSafely, { terminated: terminated.trim(), firstResponseAt: completionAt, firstResponse, initialProof, traces: traceForUser() });
  await waitFor(async () => traceForUser().length > 0 && traceForUser().every((trace) => trace.providerDisconnectedBeforeFixtureResponseAt) && Number((await query('memobase', `SELECT count(*) FROM qiuqiu_privacy_operations WHERE user_id='${lostUser}'`)).trim()) === 0, 15000);
  const retried = firstResponse.errno === 0 ? firstResponse : await request(peerBase, `/api/v1/users/${lostUser}`, 'DELETE');
  completionAt = new Date().toISOString();
  if (retried.errno === 0) completedScenarios.add('leaseLoss');
  const finalProof = await attestation(peerBase, lostUser, headers);
  check('database-lease-loss-cancels-work-before-delete-retry-completes', retried.errno === 0 && validAttestation(finalProof, lostUser) && traceForUser().every((trace) => Date.parse(trace.providerDisconnectedBeforeFixtureResponseAt) <= Date.parse(completionAt)), { completionAt, retried, finalProof, traces: traceForUser() });
  releaseLLM();
  await delay(500);
  check('database-lease-loss-no-new-private-call-after-completion', !llmRequestTrace.some((trace) => trace.scenario === 'leaseLoss' && trace.receivedAfterScenarioDelete), llmRequestTrace.filter((trace) => trace.scenario === 'leaseLoss'));
}

async function restoreAcceptance(headers, retainedUserId) {
  await run('docker', ['exec', pg, 'createdb', '-U', 'memobase', 'memobase_restore'], true);
  await run('docker', ['exec', pg, 'pg_restore', '-U', 'memobase', '-d', 'memobase_restore', '--exit-on-error', '/tmp/pre-deletion.dump'], true);
  const restored = await tableCounts(userId, 'memobase_restore');
  check('unreplayed-backup-restores-old-subject-in-isolation', restored.some((row) => row.table === 'users' && row.count === 1), restored);
  if (baseline) {
    await query('memobase_restore', `DELETE FROM users WHERE id='${userId}'`);
    const replayed = await tableCounts(userId, 'memobase_restore');
    check('manual-sql-deletion-replay-clears-rows', replayed.every((row) => row.count === 0), replayed);
    check('manual-sql-replay-retains-other-user', (await query('memobase_restore', `SELECT count(*) FROM users WHERE id='${retainedUserId}'`)).trim() === '1', retainedUserId);
    return;
  }
  await create(restoreRedis, ['--network', network, 'redis:7-alpine']);
  await run('docker', ['cp', join(runDir, 'pre-deletion-redis.rdb'), `${restoreRedis}:/data/dump.rdb`], true);
  await start(restoreRedis);
  const restoreBase = await createProvider(restoreApp, 'memobase_restore', restoreRedis);
  const resurrectedKeys = (await redisKeys('*', restoreRedis)).filter((key) => key.includes(userId));
  check('isolated-redis-backup-restores-user-work', resurrectedKeys.length > 0, resurrectedKeys);
  check('unreplayed-restore-attestation-fails', !validAttestation(await attestation(restoreBase, userId, headers), userId), await attestation(restoreBase, userId, headers));
  const registryDir = join(runDir, 'independent-registry');
  await mkdir(registryDir, { recursive: true });
  await create(ctl, ['--network', network, '--mount', `type=bind,source=${registryDir},target=/independent-registry`, '--entrypoint', '/bin/sh', privacyctlImage, '-c', 'sleep 3600']);
  await start(ctl);
  results.privacyctlImage = await imageEvidence(privacyctlImage);
  await run('docker', ['exec', ctl, '/privacyctl', 'init', '--registry', '/independent-registry'], true);
  await run('docker', ['exec', pg, 'createdb', '-U', 'memobase', 'qiuqiu_restore'], true);
  const businessURL = `postgresql://memobase:${password}@${pg}:5432/qiuqiu_restore`;
  await privacyCommand('replay', businessURL, 'never-configured');
  const legacyRegistry = join(registryDir, 'legacy-unclassified');
  await mkdir(legacyRegistry, { recursive: true });
  await writeFile(join(legacyRegistry, '.registry-version'), '1\n');
  const unknown = await run('docker', ['exec', ctl, '/privacyctl', 'replay', '--registry', '/independent-registry/legacy-unclassified', '--database-url', businessURL, '--remote-mode', 'never-configured'], true).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('does not prove remote memory was never configured'), error: safeError(error) }));
  check('legacy-registry-missing-provenance-cannot-release-restore', unknown.rejected, unknown);
  await query('qiuqiu_restore', `INSERT INTO user_credentials(user_id,identifier,password_hash) VALUES ('${localUserId}','deleted-${suffix}@example.test','synthetic-restore-fixture'),('usr_survivor_${suffix}','survivor-${suffix}@example.test','synthetic-restore-fixture')`);
  results.businessRestoreFixture = 'representative pre-deletion business rows seeded in isolated migrated database; remote PostgreSQL and Redis use actual pre-deletion dumps';
  const requestedAt = results.startedAt;
  await writeFile(join(registryDir, `${createHash('sha256').update(localUserId).digest('hex')}.json`), JSON.stringify({ version: 1, userId: localUserId, requestedAt, status: 'completed', completedAt: results.deleteResponseAt, reasonCode: 'user_request' }));
  await run('docker', ['exec', ctl, '/privacyctl', 'mark-remote-configured', '--registry', '/independent-registry'], true);
  const neverConfigured = await privacyCommand('replay', businessURL, 'never-configured').then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('does not prove remote memory was never configured'), error: safeError(error) }));
  check('remote-provenance-rejects-never-configured-bypass', neverConfigured.rejected, neverConfigured);
  const blocked = await privacyCommand('replay', businessURL, 'unverified').then(() => ({ blocked: false }), (error) => ({ blocked: String(error).includes('remote purge evidence is required') }));
  check('restore-unverified-mode-keeps-quarantine', blocked.blocked, blocked);
  const unresolved = await privacyCommand('replay', businessURL, 'memobase-fenced', restoreApp).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('user purge status 503'), error: safeError(error) }));
  const oldClaims = Number((await query('memobase_restore', `SELECT count(*) FROM qiuqiu_privacy_operations WHERE user_id='${userId}'`)).trim());
  check('restored-operation-claims-prevent-false-completion', unresolved.rejected && oldClaims > 0, { unresolved, oldClaims });
  const currentRuntimes = [];
  for (const [role, name] of [['app', app], ['peer', peer]]) {
    const base = await providerBase(name);
    const state = JSON.parse((await run('docker', ['inspect', name], true)).stdout)[0].State;
    currentRuntimes.push({ role, container: name, owner: (await api(base, '/api/v1/privacy/runtime', { headers })).data?.owner_id, startedAt: state.StartedAt, running: state.Running });
  }
  const ownersStopped = results.backupOwners.length > 0 && results.backupOwners.every((owner) => {
    const source = currentRuntimes.find((runtime) => results.originalRuntimes[runtime.role] === owner);
    return source?.running === true && source.owner !== owner && Date.parse(source.startedAt) > Date.parse(results.backupCreatedAt);
  });
  check('restore-claim-owners-proven-replaced-runtimes', ownersStopped, { originalRuntimes: results.originalRuntimes, backupOwners: results.backupOwners, backupCreatedAt: results.backupCreatedAt, currentRuntimes });
  if (!ownersStopped) throw new Error('backup operation runtimes not proven replaced; restoration remains isolated');
  for (const owner of results.backupOwners) await run('docker', ['exec', restoreApp, '/app/.venv/bin/python', '-m', 'memobase_server.privacy', 'reclaim', '--owner', owner, '--confirmed-runtime-stopped'], true);
  const output = await privacyCommand('replay', businessURL, 'memobase-fenced', restoreApp);
  const verification = JSON.parse((await privacyCommand('verify', businessURL, 'memobase-fenced', restoreApp)).stdout);
  const replayed = await tableCounts(userId, 'memobase_restore');
  const proof = await attestation(restoreBase, userId, headers);
  check('independent-registry-replay-erases-restored-provider-and-redis', replayed.every((row) => row.count === 0) && validAttestation(proof, userId) && !(await redisKeys('*', restoreRedis)).some((key) => key.includes(userId)), { replayed, proof, replay: JSON.parse(output.stdout), verification });
  check('registry-replay-retains-other-remote-and-business-subject', (await query('memobase_restore', `SELECT count(*) FROM users WHERE id='${retainedUserId}'`)).trim() === '1' && (await query('qiuqiu_restore', `SELECT count(*) FROM user_credentials WHERE user_id='usr_survivor_${suffix}'`)).trim() === '1' && (await query('qiuqiu_restore', `SELECT count(*) FROM user_credentials WHERE user_id='${localUserId}'`)).trim() === '0', { retainedUserId, verification });
  const driftKey = `user_profiles::__root__::${userId}`;
  await run('docker', ['exec', restoreRedis, 'redis-cli', 'SET', driftKey, 'SYNTHETIC-RESTORED-RESIDUE'], true);
  const driftProof = await attestation(restoreBase, userId, headers);
  const rejectedVerification = await privacyCommand('verify', businessURL, 'memobase-fenced', restoreApp).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('user purge fence unverified'), error: safeError(error) }));
  check('restore-verification-recomputes-provider-residue', !validAttestation(driftProof, userId) && rejectedVerification.rejected, { driftProof, rejectedVerification });
  await privacyCommand('replay', businessURL, 'memobase-fenced', restoreApp);
  check('restore-repeat-replay-cleans-new-cache-residue', validAttestation(await attestation(restoreBase, userId, headers), userId), await attestation(restoreBase, userId, headers));
  const upstream = `${project}-upstream`;
  await run('docker', ['exec', pg, 'createdb', '-U', 'memobase', 'memobase_unpatched'], true);
  const upstreamBase = await createProvider(upstream, 'memobase_unpatched', restoreRedis, upstreamImage);
  const upstreamProof = await attestation(upstreamBase, userId, headers);
  const upstreamRejected = await privacyCommand('verify', businessURL, 'memobase-fenced', upstream).then(() => ({ rejected: false }), (error) => ({ rejected: String(error).includes('user purge fence evidence unavailable'), error: safeError(error) }));
  check('unpatched-provider-cannot-attest-restore', !validAttestation(upstreamProof, userId) && upstreamRejected.rejected, { upstreamProof, upstreamRejected });
}

async function privacyCommand(operation, databaseURL, remoteMode, providerName) {
  const args = ['exec', ctl, '/privacyctl', operation, '--registry', '/independent-registry', '--database-url', databaseURL, '--remote-mode', remoteMode];
  if (providerName) args.push('--memobase-url', `http://${providerName}:8000`, '--memobase-token', accessToken, '--remote-timeout', '90s');
  return run('docker', args, true);
}
async function createProvider(name, database = 'memobase', redisName = redis, reference = pinnedImage) {
  await create(name, ['--add-host', 'host.docker.internal:host-gateway', '--network', network, '-p', '127.0.0.1::8000', '-e', `DATABASE_URL=postgresql://memobase:${password}@${pg}:5432/${database}`, '-e', `REDIS_URL=redis://${redisName}:6379/0`, '-e', `ACCESS_TOKEN=${accessToken}`, '-e', 'PROJECT_ID=qiuqiu', '-e', 'MEMOBASE_LLM_API_KEY=fixture', '-e', `MEMOBASE_LLM_BASE_URL=http://host.docker.internal:${fixturePort}/v1`, '-e', 'MEMOBASE_BEST_LLM_MODEL=fixture', '-e', 'MEMOBASE_SUMMARY_LLM_MODEL=fixture', '-e', 'MEMOBASE_ENABLE_EVENT_EMBEDDING=false', '-e', 'QIUQIU_PRIVACY_DRAIN_TIMEOUT=30', reference]);
  await start(name);
  const container = JSON.parse((await run('docker', ['inspect', name], true)).stdout)[0];
  results.providerContainers ??= [];
  results.providerContainers.push({ name, image: container.Image, reference, database, redis: redisName });
  const base = await providerBase(name);
  await healthy(base);
  return base;
}
async function providerBase(name) { return `http://${(await run('docker', ['port', name, '8000'], true)).stdout.trim()}`; }
async function healthy(base) { await waitFor(async () => (await fetch(`${base}/api/v1/healthcheck`, { signal: AbortSignal.timeout(2000) })).ok, 120000); }
async function create(name, args) { await run('docker', ['create', '--name', name, ...args], true); createdContainers.push(name); }
async function start(name) { await run('docker', ['start', name], true); }
async function insert(base, id, content, headers) { return api(base, `/api/v1/blobs/insert/${id}`, { method: 'POST', headers, body: JSON.stringify({ blob_type: 'chat', blob_data: { messages: [{ role: 'user', content }] } }) }); }
async function attestation(base, id, headers) { return api(base, `/api/v1/privacy/users/${id}`, { headers }); }
function validAttestation(response, id) { const data = response.data; return response.errno === 0 && data?.contract === 'qiuqiu.memobase-erasure.v1' && data.user_id === id && data.state === 'completed' && data.fenced === true && data.in_flight === 0 && data.database_rows === 0 && data.redis_keys === 0; }
function check(name, ok, evidence) { results.checks.push({ name, ok, evidence }); process.stdout.write(`${ok ? 'PASS' : 'FAIL'} ${name}\n`); }
async function imageEvidence(reference) { const image = JSON.parse((await run('docker', ['image', 'inspect', reference], true)).stdout)[0]; return { reference, id: image.Id, digests: image.RepoDigests, version: image.Config.Labels?.['org.opencontainers.image.version'] ?? null, revision: image.Config.Labels?.['org.opencontainers.image.revision'] ?? null }; }
async function api(base, path, options) { const response = await fetch(`${base}${path}`, { signal: AbortSignal.timeout(90000), ...options }); const body = await response.text(); try { return JSON.parse(body); } catch { return { status: response.status, text: body }; } }
async function redisKeys(pattern, container = redis) { return (await run('docker', ['exec', container, 'redis-cli', '--raw', 'keys', pattern], true)).stdout.split(/\r?\n/).filter(Boolean); }
async function query(database, sql) { return (await run('docker', ['exec', pg, 'psql', '-X', '-U', 'memobase', '-d', database, '-v', 'ON_ERROR_STOP=1', '-At', '-c', sql], true)).stdout; }
async function tableCounts(id, database = 'memobase') {
  const tables = (await query(database, "select table_name from information_schema.columns where table_schema='public' and column_name='user_id' and table_name <> 'qiuqiu_privacy_tombstones' union select 'users' order by table_name")).split(/\r?\n/).filter(Boolean);
  const counts = [];
  for (const table of tables) counts.push({ table, count: Number((await query(database, `select count(*) from "${table}" where ${table === 'users' ? 'id' : 'user_id'}='${id}'`)).trim()) });
  return counts;
}
async function waitFor(predicate, timeout) { const end = Date.now() + timeout; while (Date.now() < end) { try { if (await predicate()) return; } catch {} await delay(500); } throw new Error(`timeout after ${timeout}ms`); }
function delay(ms) { return new Promise((resolve) => setTimeout(resolve, ms)); }
function releaseLLM() { slowMode = false; for (const item of heldLLM.splice(0)) item.resolve(); }
function remoteUserID(localID) { const namespace = Buffer.from('6ba7b8109dad11d180b400c04fd430c8', 'hex'); const bytes = createHash('sha1').update(namespace).update(`qiuqiu:user:${localID}`).digest().subarray(0, 16); bytes[6] = (bytes[6] & 15) | 80; bytes[8] = (bytes[8] & 63) | 128; const hex = bytes.toString('hex'); return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`; }
function safeError(error) { return String(error?.stack ?? error).replaceAll(password, '[isolated-password]').replaceAll(accessToken, '[isolated-token]'); }
async function saveResults() { const body = safeError(JSON.stringify(results, null, 2)); await writeFile(join(runDir, 'result.json'), body); await writeFile(join(artifactDir, `result-${project}.json`), body); await writeFile(join(artifactDir, baseline ? 'baseline-result.json' : 'result.json'), body); }
async function cleanup() {
  const errors = [];
  for (const name of [...createdContainers].reverse()) {
    try { await run('docker', ['rm', '-f', '-v', name], true); } catch (error) { errors.push(safeError(error)); }
  }
  if (networkCreated) { try { await run('docker', ['network', 'rm', network], true); } catch (error) { errors.push(safeError(error)); } }
  return { ok: errors.length === 0, errors };
}
function readBody(request) { return new Promise((resolve) => { let body = ''; request.on('data', (chunk) => { body += chunk; }); request.on('end', () => { try { resolve(JSON.parse(body)); } catch { resolve({}); } }); }); }
function json(response, status, body) { if (response.destroyed || response.writableEnded) return; response.writeHead(status, { 'content-type': 'application/json' }); response.end(JSON.stringify(body)); }
function run(command, args, capture = false) { return new Promise((resolve, reject) => { const child = spawn(command, args, { cwd: root, stdio: ['ignore', capture ? 'pipe' : 'inherit', capture ? 'pipe' : 'inherit'] }); let stdout = ''; let stderr = ''; child.stdout?.on('data', (chunk) => { stdout += chunk; }); child.stderr?.on('data', (chunk) => { stderr += chunk; }); child.on('error', (error) => reject(new Error(safeError(error)))); child.on('close', (code) => code === 0 ? resolve({ code, stdout, stderr }) : reject(new Error(safeError(`${command} ${args.join(' ')} exited ${code}: ${stderr || stdout}`)))); }); }
await main();
