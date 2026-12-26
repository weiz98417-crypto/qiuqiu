import { randomUUID } from 'node:crypto';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { repoRoot } from './backend.mjs';
import { runReleaseFlows } from './docker-release-flows.mjs';
import { runReleaseRecovery } from './docker-release-recovery.mjs';

const project = `qiuqiu-release-${randomUUID().slice(0, 8)}`;
const artifactDirectory = join(repoRoot, 'artifacts', 'evals', 'docker-release');
const overridePath = join(artifactDirectory, 'compose.override.json');
const token = randomUUID();
const environment = {
  ...process.env,
  APP_TOKEN: token,
  SESSION_SIGNING_KEY: randomUUID(),
  QIUQIU_JWT_SECRET: randomUUID(),
  QIUQIU_BOOTSTRAP_OPERATOR: `release-bootstrap:${token}`,
  ALLOWED_ORIGINS: 'http://127.0.0.1',
  POSTGRES_PASSWORD: randomUUID(),
  MIMO_API_KEY: 'isolated-release-no-model-calls',
  MEMOBASE_POSTGRES_PASSWORD: randomUUID(),
  MEMOBASE_URL: '',
  PORT: String(await reservePort()),
};
const composeArgs = ['compose', '--project-name', project, '-f', 'docker-compose.yml', '-f', overridePath];
await mkdir(artifactDirectory, { recursive: true });
const releaseImage = process.env.QIUQIU_RELEASE_IMAGE?.trim();
const result = { ok: false, project, image: releaseImage || 'compose-built-backend' };
await writeFile(overridePath, JSON.stringify({ services: {
  backend: {
    ...(releaseImage ? { image: releaseImage } : {}),
    depends_on: { memobase: { condition: 'service_started', required: false } },
    environment: ['MEMOBASE_URL='],
  },
} }));
try {
  if (releaseImage) {
    await command('docker', [...composeArgs, 'config', '--quiet']);
  } else {
    await command('docker', [...composeArgs, 'build', 'backend']);
  }
  await command('docker', [...composeArgs, 'up', '-d', '--no-deps', 'postgres', 'redis']);
  await command('docker', [...composeArgs, 'run', '--rm', '--no-deps', 'backend', '/privacyctl', 'init', '--registry', '/app/deletion-registry']);
  await command('docker', [...composeArgs, 'up', '-d', '--no-build', '--no-deps', 'backend']);
  const address = (await command('docker', [...composeArgs, 'port', 'backend', '8080'], true)).trim();
  const baseURL = `http://127.0.0.1:${address.split(':').at(-1)}`;
  await waitForReady(baseURL);
  for (const path of ['/', '/console/']) {
    const response = await fetch(`${baseURL}${path}`);
    if (!response.ok || !(await response.text()).includes('<html')) throw new Error(`${path} release asset is unavailable`);
  }
  const container = (await command('docker', [...composeArgs, 'ps', '-q', 'backend'], true)).trim();
  const imageId = (await command('docker', ['inspect', '--format', '{{.Image}}', container], true)).trim();
  await command(process.execPath, [join('scripts', 'evals', 'docker-restart-e2e.mjs')], false, { QIUQIU_BASE_URL: baseURL, QIUQIU_BACKEND_CONTAINER: container });
  const flowResult = await runReleaseFlows({
    baseURL,
    token,
    artifactDirectory,
    restart: async () => {
      await command('docker', ['restart', container]);
      await waitForReady(baseURL);
    },
  });
  if (!flowResult.ok) throw new Error(`release flows incomplete: ${JSON.stringify(flowResult)}`);
  const postgresContainer = (await command('docker', [...composeArgs, 'ps', '-q', 'postgres'], true)).trim();
  const recoveryResult = await runReleaseRecovery({
    baseURL,
    backendContainer: container,
    postgresContainer,
    databaseURL: `postgres://qiuqiu:${environment.POSTGRES_PASSWORD}@postgres:5432/qiuqiu?sslmode=disable`,
    artifactDirectory,
    command,
  });
  if (!recoveryResult.ok) throw new Error(`release recovery incomplete: ${JSON.stringify(recoveryResult)}`);
  Object.assign(result, {
    ok: true,
    project,
    image: releaseImage || 'compose-built-backend',
    imageId,
    capabilities: ['complete-image', 'web', 'console', 'postgres', 'restart-fact-and-session', ...Object.keys(flowResult.capabilities), ...Object.keys(recoveryResult.capabilities)],
    releaseFlows: flowResult,
    releaseRecovery: recoveryResult,
  });
} catch (error) {
  result.error = redact(error.stack || error);
  throw error;
} finally {
  try {
    const logs = await command('docker', [...composeArgs, 'logs', '--no-color'], true).catch((error) => error.message);
    await writeFile(join(artifactDirectory, 'logs.txt'), redact(logs));
  } catch (error) {
    result.ok = false;
    result.artifactError = redact(error.stack || error);
    throw error;
  } finally {
    try {
      await command('docker', [...composeArgs, 'down', '--volumes', '--remove-orphans']);
      result.cleanup = { ok: true };
    } catch (error) {
      result.ok = false;
      result.cleanup = { ok: false, error: redact(error.stack || error) };
      throw error;
    } finally {
      await writeFile(join(artifactDirectory, 'result.json'), JSON.stringify(result, null, 2));
    }
  }
}

async function waitForReady(baseURL) {
  const deadline = Date.now() + 90000;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(`${baseURL}/ready`);
      if (response.ok) return;
    } catch {}
    await new Promise((resolveWait) => setTimeout(resolveWait, 500));
  }
  throw new Error('isolated complete release did not become ready');
}

async function reservePort() {
  const server = createServer();
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const port = server.address().port;
  await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
  return port;
}

function command(executable, args, capture = false, extraEnvironment = {}) {
  return new Promise((resolveCommand, rejectCommand) => {
    const child = spawn(executable, args, { cwd: repoRoot, env: { ...environment, ...extraEnvironment }, stdio: ['ignore', capture ? 'pipe' : 'inherit', 'pipe'] });
    let output = '';
    child.stdout?.on('data', (chunk) => { output += chunk; });
    child.stderr.on('data', (chunk) => { output += chunk; });
    child.once('error', rejectCommand);
    child.once('close', (code) => code === 0 ? resolveCommand(output) : rejectCommand(new Error(`${executable} exited ${code}: ${redact(output)}`)));
  });
}

function redact(value) {
  let result = String(value);
  for (const secret of [environment.APP_TOKEN, environment.SESSION_SIGNING_KEY, environment.QIUQIU_JWT_SECRET,
    environment.POSTGRES_PASSWORD, environment.MEMOBASE_POSTGRES_PASSWORD]) {
    if (secret) result = result.replaceAll(secret, '[REDACTED]');
  }
  return result;
}
