import { randomUUID } from 'node:crypto';
import { readFile, readdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { repoRoot } from './backend.mjs';

export async function runReleaseRecovery({ baseURL, backendContainer, postgresContainer, databaseURL, artifactDirectory, command }) {
  const fixture = `recovery${randomUUID().replaceAll('-', '').slice(0, 12)}`;
  const upgradeDatabase = `qiuqiu_upgrade_${fixture}`;
  const restoreDatabase = `qiuqiu_restore_${fixture}`;
  const oldUserID = `usr_${fixture}_old`;
  const result = { suite: 'docker-release-recovery', ok: false, fixture, capabilities: {} };
  try {
    await command('docker', ['exec', postgresContainer, 'createdb', '-U', 'qiuqiu', upgradeDatabase]);
    const releaseMigrations = (await readdir(join(repoRoot, 'backend', 'migrations')))
      .filter((name) => /^\d+_.+\.sql$/.test(name)).sort();
    const migrations = releaseMigrations.filter((name) => Number(name.slice(0, 3)) <= 57);
    let schemaSQL = 'CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now());\n';
    for (const name of migrations) {
      const sql = await readFile(join(repoRoot, 'backend', 'migrations', name), 'utf8');
      schemaSQL += `${sql}\nINSERT INTO schema_migrations(name) VALUES (${literal(name)});\n`;
    }
    schemaSQL += `INSERT INTO anonymous_device_identities(device_id,user_id,expires_at) VALUES (${literal(`${fixture}-old-device`)},${literal(oldUserID)},now()+interval '1 day');\n`;
    schemaSQL += `INSERT INTO user_credentials(user_id,identifier,password_hash) VALUES (${literal(oldUserID)},${literal(`${fixture}@example.test`)},'fixture-only-not-a-login');\n`;
    schemaSQL += `INSERT INTO knowledge_entries(id,topics,answer,source,confidence,effective_at) VALUES (${literal(`${fixture}-knowledge`)},'["fixture"]','legacy fixture answer','release-eval',1,now());\n`;
    const upgradeFixturePath = join(artifactDirectory, 'legacy-upgrade-fixture.sql');
    await writeFile(upgradeFixturePath, schemaSQL);
    await command('docker', ['cp', upgradeFixturePath, `${postgresContainer}:/tmp/release-upgrade.sql`]);
    await command('docker', ['exec', postgresContainer, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-U', 'qiuqiu', '-d', upgradeDatabase, '-f', '/tmp/release-upgrade.sql'], true);
    const upgradeURL = replaceDatabase(databaseURL, upgradeDatabase);
    await privacyCommand('replay', upgradeURL, 'never-configured');
    await privacyCommand('replay', upgradeURL, 'never-configured');
    const upgradedState = await query(upgradeDatabase, `SELECT json_build_object('migrations',(SELECT count(*) FROM schema_migrations),'checksums',(SELECT count(*) FROM schema_migrations WHERE checksum IS NOT NULL),'oldIdentity',(SELECT count(*) FROM anonymous_device_identities WHERE user_id=${literal(oldUserID)}),'oldCredential',(SELECT count(*) FROM user_credentials WHERE user_id=${literal(oldUserID)}),'oldKnowledge',(SELECT count(*) FROM knowledge_entries WHERE id=${literal(`${fixture}-knowledge`)}),'journalTasks',to_regclass('journal_generation_tasks') IS NOT NULL,'reflectionState',to_regclass('memory_reflection_state') IS NOT NULL,'writeFences',(SELECT count(*) FROM pg_trigger WHERE tgname='user_data_lifecycle' AND NOT tgisinternal))::text`);
    const upgraded = JSON.parse(upgradedState);
    assert(upgraded.migrations === releaseMigrations.length && upgraded.checksums === releaseMigrations.length, `old schema did not upgrade all migrations: ${upgradedState}`);
    assert(upgraded.oldIdentity === 1 && upgraded.oldCredential === 1 && upgraded.oldKnowledge === 1, `old schema lost representative data: ${upgradedState}`);
    assert(upgraded.journalTasks && upgraded.reflectionState && upgraded.writeFences >= 27, `upgrade is missing lifecycle foundations: ${upgradedState}`);
    result.capabilities.oldSchemaUpgradeAndRepeat = upgraded;

    const deleted = await request('/api/sessions/anonymous', { method: 'POST', body: { deviceId: `${fixture}-deleted` }, expected: 201 });
    const survivor = await request('/api/sessions/anonymous', { method: 'POST', body: { deviceId: `${fixture}-survivor` }, expected: 201 });
    const password = `fixture-password-${randomUUID().slice(0, 12)}`;
    await request('/api/sessions/register', { method: 'POST', token: deleted.accessToken, body: { identifier: `${fixture}-deleted@example.test`, password }, expected: 201 });
    await request('/api/sessions/register', { method: 'POST', token: survivor.accessToken, body: { identifier: `${fixture}-survivor@example.test`, password }, expected: 201 });
    await query('qiuqiu', `INSERT INTO matches(id,home_team,away_team) VALUES (${literal(`${fixture}-shared`)},'Recovery Home','Recovery Away')`);
    const dumpName = `release-${fixture}.dump`;
    await command('docker', ['exec', postgresContainer, 'pg_dump', '-U', 'qiuqiu', '-d', 'qiuqiu', '--format=custom', '--no-owner', '--no-acl', '-f', `/tmp/${dumpName}`]);
    await command('docker', ['cp', `${postgresContainer}:/tmp/${dumpName}`, join(artifactDirectory, dumpName)]);
    const job = await request('/api/me/data', { method: 'DELETE', token: deleted.accessToken, body: { reason: 'release_fixture' }, expected: 202 });
    assert(job.jobId, 'deletion did not return a progress job');
    let deletionStatus;
    const deadline = Date.now() + 30_000;
    while (Date.now() < deadline) {
      deletionStatus = await request(`/api/me/privacy?jobId=${encodeURIComponent(job.jobId)}`);
      if (deletionStatus.status === 'completed') break;
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    assert(deletionStatus?.status === 'completed', `fixture deletion did not complete: ${JSON.stringify(deletionStatus)}`);
    const oldRefresh = await request('/api/sessions/refresh', { method: 'POST', body: { refreshToken: deleted.refreshToken }, expected: 401 });
    assert(oldRefresh, 'deleted session refresh was not rejected');
    await command('docker', ['exec', postgresContainer, 'createdb', '-U', 'qiuqiu', restoreDatabase]);
    await command('docker', ['exec', postgresContainer, 'pg_restore', '-U', 'qiuqiu', '--exit-on-error', '--no-owner', '--no-acl', '-d', restoreDatabase, `/tmp/${dumpName}`]);
    const restoredBeforeReplay = Number(await query(restoreDatabase, `SELECT count(*) FROM user_credentials WHERE user_id=${literal(deleted.userId)}`));
    assert(restoredBeforeReplay === 1, 'pre-deletion backup did not contain the deleted fixture user');
    const restoreURL = replaceDatabase(databaseURL, restoreDatabase);
    let blockedError = '';
    try {
      await privacyCommand('replay', restoreURL, 'unverified');
    } catch (error) {
      blockedError = error.message;
    }
    assert(blockedError.includes('remote purge evidence is required'), `unverified restore was not blocked: ${blockedError}`);
    const blockedLifecycle = await query(restoreDatabase, `SELECT status FROM privacy_tombstones WHERE user_id=${literal(deleted.userId)}`);
    assert(blockedLifecycle === 'pending', `blocked restore did not remain isolated: ${blockedLifecycle}`);
    await privacyCommand('replay', restoreURL, 'never-configured');
    const verification = JSON.parse(await privacyCommand('verify', restoreURL, 'never-configured'));
    assert(verification.status === 'verified', 'local-only restore verification did not pass');
    const tables = (await query(restoreDatabase, "SELECT table_name FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='user_id' AND table_name<>'privacy_tombstones' ORDER BY table_name"))
      .split(/\r?\n/).filter(Boolean);
    const deletedCountSQL = tables.map((table) => `SELECT count(*) AS count FROM ${identifier(table)} WHERE user_id=${literal(deleted.userId)}`).join(' UNION ALL ');
    const deletedCount = Number(await query(restoreDatabase, `SELECT sum(count) FROM (${deletedCountSQL}) AS private_rows`));
    const survivorCount = Number(await query(restoreDatabase, `SELECT count(*) FROM user_credentials WHERE user_id=${literal(survivor.userId)}`));
    const survivorSessionCount = Number(await query(restoreDatabase, `SELECT count(*) FROM user_sessions WHERE user_id=${literal(survivor.userId)}`));
    const sharedCount = Number(await query(restoreDatabase, `SELECT count(*) FROM matches WHERE id=${literal(`${fixture}-shared`)}`));
    assert(deletedCount === 0, `restore retained deleted user data across ${tables.length} tables`);
    assert(survivorCount === 1 && survivorSessionCount > 0 && sharedCount === 1, 'restore removed surviving user or shared data');
    const fenceRejected = await command('docker', ['exec', postgresContainer, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-U', 'qiuqiu', '-d', restoreDatabase, '-c', `INSERT INTO user_credentials(user_id,identifier,password_hash) VALUES (${literal(deleted.userId)},'restore-must-reject@example.test','fixture-only')`], true)
      .then(() => false, (error) => error.message.includes('user data has been deleted'));
    assert(fenceRejected, 'restored tombstone did not block old user data writes');
    result.capabilities.preDeletionBackupRestore = {
      deletedUserId: deleted.userId,
      survivorUserId: survivor.userId,
      tablesChecked: tables.length,
      deletedRows: deletedCount,
      survivorCredentials: survivorCount,
      survivorSessions: survivorSessionCount,
      sharedMatchRows: sharedCount,
      unverifiedStatus: blockedLifecycle,
      unverifiedError: blockedError,
      localOnlyVerification: verification.status,
      staleWriteRejected: fenceRejected,
      dump: dumpName,
      restoreDatabase,
      serviceStartedForRestore: false,
    };
    result.ok = true;
    return result;
  } catch (error) {
    result.error = String(error.stack || error);
    throw error;
  } finally {
    await writeFile(join(artifactDirectory, 'release-recovery.json'), JSON.stringify(result, null, 2));
  }

  async function privacyCommand(operation, targetURL, remoteMode) {
    return command('docker', ['exec', backendContainer, '/privacyctl', operation,
      '--registry', '/app/deletion-registry', '--database-url', targetURL, '--remote-mode', remoteMode], true);
  }

  async function query(database, sql) {
    const output = await command('docker', ['exec', postgresContainer, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-U', 'qiuqiu', '-d', database, '-At', '-c', sql], true);
    return output.trim();
  }

  async function request(path, { method = 'GET', body, token, expected = 200 } = {}) {
    const response = await fetch(`${baseURL}${path}`, {
      method,
      headers: {
        Origin: baseURL,
        ...(body ? { 'content-type': 'application/json' } : {}),
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(10_000),
    });
    const text = await response.text();
    assert(response.status === expected, `${method} ${path} -> ${response.status} (expected ${expected}): ${redactResponse(text)}`);
    if (expected === 401) return text;
    return text ? JSON.parse(text) : {};
  }
}

function replaceDatabase(databaseURL, database) {
  const target = new URL(databaseURL);
  target.pathname = `/${database}`;
  return target.toString();
}

function literal(value) {
  return `'${String(value).replaceAll("'", "''")}'`;
}

function identifier(value) {
  return `"${String(value).replaceAll('"', '""')}"`;
}

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

function redactResponse(text) {
  return String(text).replace(/("(?:accessToken|refreshToken|token|temporaryPassword)"\s*:\s*)"[^"]*"/g, '$1"[REDACTED]"');
}
