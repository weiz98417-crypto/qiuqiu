import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, symlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import test from 'node:test';
import { promisify } from 'node:util';
import { assertRemoteProvenance, run } from '../../scripts/backup/run.mjs';

const execFileAsync = promisify(execFile);

test('backup retention cannot exceed the agreed thirty days', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'qiuqiu-backup-policy-'));
  await assert.rejects(run(['prune', '--directory', directory, '--retention-days', '31']), /between 1 and 30/);
});

test('unknown remote contracts are rejected before creating backup artifacts', async () => {
  const directory = join(tmpdir(), `qiuqiu-invalid-contract-${Date.now()}`);
  await assert.rejects(run(['create', '--directory', directory, '--remote-mode', 'trust-404']), /remote-mode must be/);
  await assert.rejects(readFile(join(directory, '.registry-version')), { code: 'ENOENT' });
});

test('legacy and conflicting provenance cannot release a restore as local-only', () => {
  for (const registry of [undefined, { remoteMemoryConfigured: false }, { remoteMemoryProvenance: 'unknown', remoteMemoryConfigured: false }, { remoteMemoryProvenance: 'configured', remoteMemoryConfigured: true }, { remoteMemoryProvenance: 'never-configured', remoteMemoryConfigured: true }]) {
    assert.throws(() => assertRemoteProvenance('never-configured', registry), /does not prove never-configured/);
  }
  assert.doesNotThrow(() => assertRemoteProvenance('never-configured', { remoteMemoryProvenance: 'never-configured', remoteMemoryConfigured: false }));
});

test('fenced restore requires the authoritative registry to retain remote obligations', () => {
  for (const registry of [{ remoteMemoryConfigured: true }, { remoteMemoryProvenance: 'unknown', remoteMemoryConfigured: false }, { remoteMemoryProvenance: 'never-configured', remoteMemoryConfigured: false }]) {
    assert.throws(() => assertRemoteProvenance('memobase-fenced', registry), /configured remote memory provenance/);
  }
  assert.doesNotThrow(() => assertRemoteProvenance('memobase-fenced', { remoteMemoryProvenance: 'configured', remoteMemoryConfigured: true }));
  assert.doesNotThrow(() => assertRemoteProvenance('unverified', { remoteMemoryProvenance: 'unknown', remoteMemoryConfigured: false }));
});

test('pruning uses the backup creation time and leaves unrelated dumps intact', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'qiuqiu-backup-policy-'));
  const dump = 'qiuqiu-expired.dump';
  await writeFile(join(directory, dump), 'expired');
  await writeFile(join(directory, `${dump}.manifest.json`), JSON.stringify({ version: 1, dump, createdAt: '2000-01-01T00:00:00Z' }));
  await writeFile(join(directory, 'manual.dump'), 'unrelated');
  await run(['prune', '--directory', directory]);
  await assert.rejects(readFile(join(directory, dump)), { code: 'ENOENT' });
  assert.equal(await readFile(join(directory, 'manual.dump'), 'utf8'), 'unrelated');
});

test('pruning reports unresolved manifests, preserves their dumps and cleans valid expired backups', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'qiuqiu-backup-policy-'));
  const unresolved = [
    { dump: 'qiuqiu-missing.dump' },
    { dump: 'qiuqiu-corrupt.dump', manifest: '{' },
    { dump: 'qiuqiu-invalid.dump', manifest: JSON.stringify({ version: 1, dump: 'qiuqiu-invalid.dump', createdAt: 'invalid' }) },
    { dump: 'qiuqiu-null.dump', manifest: 'null' },
  ];
  for (const backup of unresolved) {
    await writeFile(join(directory, backup.dump), 'unresolved');
    if (backup.manifest !== undefined) await writeFile(join(directory, `${backup.dump}.manifest.json`), backup.manifest);
  }
  const expired = 'qiuqiu-valid-expired.dump';
  await writeFile(join(directory, expired), 'expired');
  await writeFile(join(directory, `${expired}.manifest.json`), JSON.stringify({ version: 1, dump: expired, createdAt: '2000-01-01T00:00:00Z' }));
  await assert.rejects(run(['prune', '--directory', directory]), (error) => {
    assert.match(error.message, /pruning incomplete/);
    for (const backup of unresolved) assert.ok(error.message.includes(backup.dump), `missing failure report for ${backup.dump}`);
    return true;
  });
  for (const backup of unresolved) {
    assert.equal(await readFile(join(directory, backup.dump), 'utf8'), 'unresolved');
    if (backup.manifest !== undefined) assert.equal(await readFile(join(directory, `${backup.dump}.manifest.json`), 'utf8'), backup.manifest);
  }
  await assert.rejects(readFile(join(directory, expired)), { code: 'ENOENT' });
  await assert.rejects(readFile(join(directory, `${expired}.manifest.json`)), { code: 'ENOENT' });
});

test('restore rejects path traversal before opening a database', async () => {
  await assert.rejects(run(['restore', '--dump', '../outside.dump']), /backup filename/);
});

test('backup CLI executes through checkout aliases and reports malformed argv', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'qiuqiu-backup-cli-'));
  const root = join(import.meta.dirname, '..', '..');
  const alias = join(directory, 'checkout');
  await symlink(root, alias, process.platform === 'win32' ? 'junction' : 'dir');
  for (const checkout of [root, alias]) {
    await assert.rejects(execFileAsync(process.execPath, [join(checkout, 'scripts', 'backup', 'run.mjs'), 'prune', '--directory']), (error) => {
      assert.equal(error.code, 1);
      assert.match(error.stderr, /invalid backup option: --directory/);
      return true;
    });
  }
});
