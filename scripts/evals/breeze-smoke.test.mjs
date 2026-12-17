import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { buildBreezeSmokePlan } from './breeze-voice-smoke.mjs';
import { redactObject } from './redact.mjs';

const repoRoot = join(dirname(fileURLToPath(import.meta.url)), '..', '..');

test('breeze smoke requires explicit opt-in confirmation budget and bounded text', () => {
  const disabled = buildBreezeSmokePlan({}, []);
  assert.equal(disabled.ok, false);
  assert.equal(disabled.enabled, false);
  assert.ok(disabled.errors.some((error) => error.includes('QIUQIU_EVAL_REAL_PROVIDER')));
  assert.ok(disabled.errors.some((error) => error.includes('confirm-real')));

  const unconfirmed = buildBreezeSmokePlan({ QIUQIU_EVAL_REAL_PROVIDER: '1' }, []);
  assert.equal(unconfirmed.ok, false);

  const tooLong = buildBreezeSmokePlan({ QIUQIU_EVAL_REAL_PROVIDER: '1', QIUQIU_EVAL_REAL_CONFIRM: '1', QIUQIU_EVAL_SMOKE_MAX_CHARS: '4' }, []);
  assert.equal(tooLong.ok, false);
  assert.ok(tooLong.errors.some((error) => error.includes('MAX_CHARS')));

  const zeroBudget = buildBreezeSmokePlan({ QIUQIU_EVAL_REAL_PROVIDER: '1', QIUQIU_EVAL_REAL_CONFIRM: '1', QIUQIU_EVAL_REAL_BUDGET_USD: '0' }, []);
  assert.equal(zeroBudget.ok, false);

  const ok = buildBreezeSmokePlan({ QIUQIU_EVAL_REAL_PROVIDER: '1', QIUQIU_EVAL_REAL_CONFIRM: '1' }, []);
  assert.equal(ok.ok, true);
  assert.equal(ok.enabled, true);
  assert.equal(ok.provider, 'breezeblue');
});

test('breeze smoke exits without external calls or artifacts when not opted in', () => {
  const artifactDir = join(repoRoot, 'artifacts', 'evals-test-unused');
  const result = spawnSync(process.execPath, [join('scripts', 'evals', 'breeze-voice-smoke.mjs')], {
    cwd: repoRoot,
    env: { ...process.env, QIUQIU_EVAL_REAL_PROVIDER: '', QIUQIU_EVAL_REAL_CONFIRM: '', BREEZE_API_KEY: '', QIUQIU_EVAL_ARTIFACT_DIR: artifactDir },
    encoding: 'utf8',
  });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /QIUQIU_EVAL_REAL_PROVIDER/);
  assert.equal(existsSync(join(artifactDir, 'breeze-smoke.json')), false);
});

test('smoke artifacts redact secret-shaped values', () => {
  const summary = redactObject({
    error: 'breeze status 401: invalid key brz_secret123456 Authorization: Bearer tok-123',
    config: { voice: 'voc_d7fhsuhdaptx' },
  });
  assert.equal(JSON.stringify(summary).includes('brz_secret123456'), false);
  assert.equal(JSON.stringify(summary).includes('tok-123'), false);
  assert.equal(summary.config.voice, 'voc_d7fhsuhdaptx');
});
