import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { backendDir, repoRoot, runCommand, startEvalBackend } from './backend.mjs';
import { redactObject } from './redact.mjs';

const argv = process.argv.slice(2);
const args = new Set(argv);
const tier = valueAfter('--tier') || 'pr';
const allowedTiers = new Set(['offline', 'pr', 'nightly', 'release']);
if (!allowedTiers.has(tier)) {
  console.error(`unsupported eval tier "${tier}"; expected offline, pr, nightly, or release`);
  process.exit(1);
}
const skipBrowser = args.has('--skip-browser');
const realRequested = process.env.QIUQIU_EVAL_REAL_PROVIDER === '1';
const realConfirmed = args.has('--confirm-real') || process.env.QIUQIU_EVAL_REAL_CONFIRM === '1';

const realCaps = {
  maxCases: positiveInt(process.env.QIUQIU_EVAL_REAL_MAX_CASES, 5),
  maxTrials: positiveInt(process.env.QIUQIU_EVAL_REAL_MAX_TRIALS, 1),
  budgetUsd: positiveNumber(process.env.QIUQIU_EVAL_REAL_BUDGET_USD, 2),
};
const realEnabled = realRequested && realConfirmed;
const realPlan = {
  tier,
  requested: realRequested,
  confirmed: realConfirmed,
  enabled: realEnabled,
  plannedCases: realEnabled ? 1 : 0,
  plannedTrials: realEnabled ? 1 : 0,
  ...realCaps,
};

const realProvider = (tier === 'release' || tier === 'nightly') && realEnabled;
if (realProvider) {
  await loadKeyFromProjectEnv('MIMO_API_KEY');
  await loadKeyFromProjectEnv('BREEZE_API_KEY');
  validateRealPlan();
}

const evalEnvironment = realProvider
  ? { ...process.env }
  : {
      ...process.env,
      DEEPSEEK_API_KEY: '',
      MIMO_API_KEY: '',
      ELEVENLABS_API_KEY: '',
      APISPORTS_API_KEY: '',
      BREEZE_API_KEY: '',
    };

await writePlanArtifact();
await runCommand(process.execPath, ['--test', join('scripts', 'evals', 'redact.test.mjs'), join('scripts', 'evals', 'breeze-smoke.test.mjs')], { cwd: repoRoot, env: evalEnvironment });

const gateMode = tier === 'release' ? 'full' : 'executable';
if (tier !== 'offline') {
  await runCommand('go', ['test', './...'], { cwd: backendDir, env: evalEnvironment });
}
await runCommand('go', ['run', './cmd/evals', '-suite', 'all', '-gate', gateMode, '-out', '../artifacts/evals/offline.json'], { cwd: backendDir, env: evalEnvironment });
await runCommand('node', [join('scripts', 'voice-ui-smoke.mjs')], { cwd: repoRoot, env: evalEnvironment });

if (tier !== 'offline' && process.env.DATABASE_URL) {
  await runCommand('go', ['test', './internal/matchstate', './internal/companion', './internal/relationship', './internal/privacy', './internal/operatorwrite', './internal/interaction', './internal/conversation', './internal/memoryindex', './internal/memorycontrol', '-run', 'Postgres', '-count=1'], { cwd: backendDir, env: evalEnvironment });
} else if (tier !== 'offline') {
  await writeJSONArtifact('postgres-status.json', {
    tier,
    status: 'blocked',
    reason: 'DATABASE_URL not set; PostgreSQL integration recovery/idempotency tests skipped',
    recordedAt: new Date().toISOString(),
  });
  console.log('evals: PostgreSQL integration subset blocked (DATABASE_URL not set; recorded in artifacts/evals/postgres-status.json)');
}

if (tier !== 'offline') {
  await runCommand('node', [join('scripts', 'evals', 'session-isolation-e2e.mjs')], { cwd: repoRoot, env: evalEnvironment });
  const backend = await startEvalBackend({ environment: { QIUQIU_RUNTIME_TTS: '1' } });
  try {
    const env = {
      ...evalEnvironment,
      QIUQIU_BASE_URL: backend.baseUrl,
      QIUQIU_RUNTIME_TTS: '0',
      APP_TOKEN: backend.token,
    };
    await runCommand('node', [join('scripts', 'evals', 'runtime-e2e.mjs')], { cwd: repoRoot, env });
    await runCommand('go', ['run', './cmd/eval-audit', '-base-url', backend.baseUrl, '-match-id', 'test', '-out', '../artifacts/evals/trace-audit.json'], { cwd: backendDir, env });
    await runCommand('node', [join('scripts', 'evals', 'interaction-audit.mjs'), '--base-url', backend.baseUrl, '--match-id', 'test', '--user-id', 'runtime-fan', '--out', 'artifacts/evals/interaction-audit.json'], { cwd: repoRoot, env });
  } finally {
    await backend.stop();
  }

  if (!skipBrowser) {
    const browserBackend = await startEvalBackend();
    try {
      const browserEnv = {
        ...evalEnvironment,
        QIUQIU_BASE_URL: browserBackend.baseUrl,
        QIUQIU_RUNTIME_TTS: '0',
        APP_TOKEN: browserBackend.token,
      };
      await runCommand(process.execPath, [join('node_modules', '@playwright', 'test', 'cli.js'), 'test', '--config=playwright.config.mjs'], { cwd: repoRoot, env: browserEnv });
    } finally {
      await browserBackend.stop();
    }
  }
}

if (realProvider) {
  await runCommand('node', [join('scripts', 'evals', 'breeze-voice-smoke.mjs'), '--confirm-real'], {
    cwd: repoRoot,
    env: { ...evalEnvironment, QIUQIU_EVAL_ARTIFACT_DIR: join(repoRoot, 'artifacts', 'evals') },
  });
} else if (tier === 'release' || tier === 'nightly') {
  console.log(`${tier} evals: real-provider smoke skipped (set QIUQIU_EVAL_REAL_PROVIDER=1 and pass --confirm-real to enable)`);
}

if (tier === 'nightly') {
  await runCommand('go', ['test', './internal/companion', '-run', '^$', '-bench', '^BenchmarkEvalCompanionRecentEventAnswer$', '-benchmem', '-count=3'], { cwd: backendDir, env: evalEnvironment });
}

function validateRealPlan() {
  if (!realRequested || !realConfirmed) throw new Error('real-provider evals require QIUQIU_EVAL_REAL_PROVIDER=1 and --confirm-real');
  if (realPlan.budgetUsd <= 0) throw new Error('real-provider eval budget must be greater than 0');
  if (realPlan.maxCases < realPlan.plannedCases || realPlan.maxTrials < realPlan.plannedTrials) {
    throw new Error(`real-provider eval plan exceeds configured caps: ${JSON.stringify(realPlan)}`);
  }
  if (!process.env.MIMO_API_KEY && !process.env.BREEZE_API_KEY) throw new Error('real-provider evals require MIMO_API_KEY or BREEZE_API_KEY');
}

async function writePlanArtifact() {
  await writeJSONArtifact('real-plan.json', realPlan);
}

async function writeJSONArtifact(name, payload) {
  const directory = join(repoRoot, 'artifacts', 'evals');
  await mkdir(directory, { recursive: true });
  await writeFile(join(directory, name), `${JSON.stringify(redactObject(payload), null, 2)}
`);
}

function positiveInt(value, fallback) {
  const parsed = Number.parseInt(value ?? '', 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

function positiveNumber(value, fallback) {
  const parsed = Number.parseFloat(value ?? '');
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

function valueAfter(name) {
  const index = process.argv.indexOf(name);
  return index >= 0 ? process.argv[index + 1] : '';
}

async function loadKeyFromProjectEnv(name) {
  if (process.env[name]) return;
  try {
    const envFile = await readFile(join(backendDir, '.env'), 'utf8');
    const safeName = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const match = envFile.match(new RegExp(`^${safeName}\\s*=\\s*(.+)$`, 'm'));
    const value = match?.[1]?.trim().replace(/^['"]|['"]$/g, '');
    if (value) process.env[name] = value;
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }
}
