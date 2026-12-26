import { createHash, randomUUID } from 'node:crypto';
import { createReadStream, createWriteStream, realpathSync } from 'node:fs';
import { mkdir, readdir, readFile, rename, unlink, writeFile } from 'node:fs/promises';
import { basename, join, resolve } from 'node:path';
import { spawn } from 'node:child_process';
import { pipeline } from 'node:stream/promises';

const root = resolve(import.meta.dirname, '..', '..');
const defaultDirectory = join(root, 'backups');

if (isEntrypoint()) {
  try {
    await run(process.argv.slice(2));
  } catch (error) {
    console.error(error.stack || error.message);
    process.exitCode = 1;
  }
}

function isEntrypoint() {
  if (!process.argv[1]) return false;
  try { return realpathSync(process.argv[1]) === import.meta.filename; }
  catch { return false; }
}

export async function run(args) {
  const command = args[0] || 'create';
  const options = parseOptions(args.slice(1));
  if (command === 'create') return createBackup(options);
  if (command === 'prune') return pruneBackups(options);
  if (command === 'restore') return restoreBackup(options);
  throw new Error(`unknown backup command: ${command}`);
}

async function createBackup(options) {
  const remoteMode = remoteModeOf(options);
  const databaseURL = required(options, 'database-url', process.env.DATABASE_URL);
  const directory = resolve(options.directory || defaultDirectory);
  const registry = required(options, 'registry', process.env.QIUQIU_DELETION_REGISTRY_DIR);
  await mkdir(directory, { recursive: true });
  const name = `qiuqiu-${new Date().toISOString().replaceAll(':', '').replaceAll('.', '-')}-${randomUUID()}.dump`;
  const dumpPath = join(directory, name);
  const temporaryPath = `${dumpPath}.partial`;
  const registryManifest = await exportRegistry(options, registry);
  assertRemoteProvenance(remoteMode, registryManifest);
  try {
    await runProcess(options['pg-dump'] || 'pg_dump', ['--format=custom', '--no-owner', '--no-acl', databaseURL], { output: temporaryPath });
    const manifest = { version: 1, createdAt: new Date().toISOString(), dump: name, sha256: await sha256File(temporaryPath), registry: registryManifest, retentionDays: 30, remoteMode };
    await rename(temporaryPath, dumpPath);
    await writeFile(`${dumpPath}.manifest.json`, JSON.stringify(manifest, null, 2), { flag: 'wx', mode: 0o600 });
    console.log(JSON.stringify({ backup: name, registryWatermark: registryManifest.watermark, retentionDays: 30 }));
    return manifest;
  } catch (error) {
    await unlink(temporaryPath).catch(() => {});
    await unlink(dumpPath).catch(() => {});
    await unlink(`${dumpPath}.manifest.json`).catch(() => {});
    throw error;
  }
}

async function pruneBackups(options) {
  const directory = resolve(options.directory || defaultDirectory);
  const retention = Number(options['retention-days'] || 30);
  if (!Number.isInteger(retention) || retention < 1 || retention > 30) throw new Error('--retention-days must be between 1 and 30');
  const cutoff = Date.now() - retention * 86400000;
  const failures = [];
  for (const entry of await readdir(directory, { withFileTypes: true })) {
    if (!entry.isFile() || !entry.name.startsWith('qiuqiu-') || !entry.name.endsWith('.dump')) continue;
    const file = join(directory, entry.name);
    let manifest;
    try { manifest = JSON.parse(await readFile(`${file}.manifest.json`, 'utf8')); }
    catch {
      failures.push(`${entry.name}: manifest unavailable or invalid JSON`);
      continue;
    }
    if (!manifest || manifest.version !== 1 || manifest.dump !== entry.name || typeof manifest.createdAt !== 'string' || !Number.isFinite(Date.parse(manifest.createdAt))) {
      failures.push(`${entry.name}: invalid manifest metadata`);
      continue;
    }
    if (Date.parse(manifest.createdAt) >= cutoff) continue;
    await unlink(file);
    await unlink(`${file}.manifest.json`).catch(() => {});
  }
  if (failures.length) throw new Error(`backup pruning incomplete: ${failures.join('; ')}`);
}

async function restoreBackup(options) {
  const directory = resolve(options.directory || defaultDirectory);
  const dumpName = required(options, 'dump');
  if (basename(dumpName) !== dumpName || !dumpName.endsWith('.dump')) throw new Error('backup filename must be a local .dump file');
  const manifest = JSON.parse(await readFile(join(directory, `${dumpName}.manifest.json`), 'utf8'));
  const dumpPath = join(directory, dumpName);
  if (manifest.version !== 1 || manifest.dump !== dumpName || manifest.sha256 !== await sha256File(dumpPath)) throw new Error('backup checksum or manifest mismatch');
  if (!Number.isFinite(Date.parse(manifest.createdAt)) || Date.now() - Date.parse(manifest.createdAt) > 30 * 86400000) throw new Error('backup exceeded the thirty-day retention period');
  const registry = required(options, 'registry', process.env.QIUQIU_DELETION_REGISTRY_DIR);
  const databaseURL = required(options, 'database-url', process.env.DATABASE_URL);
  const currentRegistry = await exportRegistry(options, registry);
  const currentUsers = new Set(currentRegistry.records.map((record) => record.userId));
  if (!manifest.registry?.records || manifest.registry.records.some((record) => !currentUsers.has(record.userId))) throw new Error('current deletion registry does not cover the backup watermark');
  const remoteMode = remoteModeOf(options);
  if (remoteMode === 'memobase-fenced' && !options['memobase-url']) throw new Error('fenced restore requires --memobase-url for the isolated restored provider; inherited live endpoint is not accepted');
  assertRemoteProvenance(remoteMode, currentRegistry);
  if (remoteMode === 'never-configured') {
    if (manifest.remoteMode !== 'never-configured') throw new Error('backup does not permit never-configured remote memory');
    assertRemoteProvenance(remoteMode, manifest.registry);
  }
  const isolatedName = `qiuqiu_restore_${randomUUID().replaceAll('-', '')}`;
  const target = new URL(databaseURL);
  target.pathname = `/${isolatedName}`;
  await runProcess(options.createdb || 'createdb', ['--maintenance-db', databaseURL, isolatedName]);
  try {
    await runProcess(options['pg-restore'] || 'pg_restore', ['--exit-on-error', '--no-owner', '--no-acl', '--dbname', target.toString(), dumpPath]);
    const privacyArguments = ['--registry', registry, '--database-url', target.toString(), '--remote-mode', remoteMode];
    for (const name of ['memobase-url', 'memobase-token', 'remote-timeout']) {
      if (options[name]) privacyArguments.push(`--${name}`, options[name]);
    }
    await runProcess(options.privacyctl || 'privacyctl', ['replay', ...privacyArguments], { cwd: join(root, 'backend') });
    const verified = JSON.parse(await runProcess(options.privacyctl || 'privacyctl', ['verify', ...privacyArguments], { capture: true, cwd: join(root, 'backend') }));
    if (verified.status !== 'verified' || verified.remoteMode !== remoteMode) throw new Error('restore verification response does not confirm the requested remote contract');
    const finalRegistry = await exportRegistry(options, registry);
    if (verified.watermark !== currentRegistry.watermark || finalRegistry.watermark !== currentRegistry.watermark) throw new Error('deletion registry changed during restore; replay must run again before release');
    const result = { restored: dumpName, isolatedDatabase: isolatedName, status: 'isolated-verified', registryWatermark: finalRegistry.watermark, remoteMode, release: 'manual-switch-required' };
    console.log(JSON.stringify(result));
    return result;
  } catch (error) {
    throw new Error(`restore remains isolated in ${isolatedName}; no service was started: ${error.message}`);
  }
}

async function exportRegistry(options, registry) {
  const manifest = JSON.parse(await runProcess(options.privacyctl || 'privacyctl', ['export', '--registry', registry, '--out', '-'], { capture: true, cwd: join(root, 'backend') }));
  if (manifest.version !== 1 || !Array.isArray(manifest.records) || !/^[a-f0-9]{64}$/.test(manifest.watermark || '')) throw new Error('invalid deletion registry manifest');
  return manifest;
}

function remoteModeOf(options) {
  const mode = options['remote-mode'] || 'unverified';
  if (!['unverified', 'never-configured', 'memobase-fenced'].includes(mode)) throw new Error('--remote-mode must be unverified, never-configured or memobase-fenced');
  return mode;
}

export function assertRemoteProvenance(mode, registry) {
  if (mode === 'never-configured' && (registry?.remoteMemoryProvenance !== 'never-configured' || registry.remoteMemoryConfigured !== false)) {
    throw new Error('deletion registry does not prove never-configured remote memory');
  }
  if (mode === 'memobase-fenced' && (registry?.remoteMemoryProvenance !== 'configured' || registry.remoteMemoryConfigured !== true)) {
    throw new Error('fenced restore requires configured remote memory provenance; mark the authoritative registry before taking its watermark');
  }
}

function parseOptions(args) {
  const result = {};
  for (let index = 0; index < args.length; index++) {
    if (!args[index].startsWith('--') || !args[index + 1] || args[index + 1].startsWith('--')) throw new Error(`invalid backup option: ${args[index]}`);
    result[args[index].slice(2)] = args[++index];
  }
  return result;
}

function required(options, name, fallback) {
  const value = options[name] || fallback;
  if (!value) throw new Error(`--${name} is required`);
  return value;
}

function sha256File(path) {
  return new Promise((resolveHash, rejectHash) => {
    const hash = createHash('sha256');
    const stream = createReadStream(path);
    stream.on('data', (chunk) => hash.update(chunk));
    stream.on('error', rejectHash);
    stream.on('end', () => resolveHash(hash.digest('hex')));
  });
}

async function runProcess(command, args, options = {}) {
  const child = spawn(command, args, { cwd: options.cwd || root, stdio: ['ignore', options.output || options.capture ? 'pipe' : 'inherit', 'pipe'] });
  const chunks = [];
  let errors = '';
  child.stderr.on('data', (chunk) => { errors += chunk; });
  const completion = new Promise((resolveProcess, rejectProcess) => {
    child.once('error', rejectProcess);
    child.once('close', (code) => code === 0 ? resolveProcess() : rejectProcess(new Error(`${basename(command)} exited ${code}: ${errors}`)));
  });
  if (options.output) {
    await Promise.all([completion, pipeline(child.stdout, createWriteStream(options.output, { flags: 'wx', mode: 0o600 }))]);
  } else {
    if (options.capture) child.stdout.on('data', (chunk) => chunks.push(chunk));
    await completion;
  }
  return options.capture ? Buffer.concat(chunks).toString('utf8') : undefined;
}
