import test from 'node:test';
import assert from 'node:assert/strict';
import { redactObject, redactText } from './redact.mjs';

test('redacts provider keys, bearer tokens, env assignments, emails and phones', () => {
  const input = 'key sk-abcdef123456 brz_secret1234567 Authorization: Bearer abc.def-123 api_key=plainSecret user@example.com 13800138000';
  const output = redactText(input);
  for (const leaked of ['sk-abcdef123456', 'brz_secret1234567', 'abc.def-123', 'plainSecret', 'user@example.com', '13800138000']) {
    assert.equal(output.includes(leaked), false, `leaked ${leaked}: ${output}`);
  }
  assert.ok(output.includes('[REDACTED]'));
});

test('redacts nested report artifacts without changing ordinary values', () => {
  const result = redactObject({
    gate: { mode: 'executable', ok: true },
    failure: 'provider returned token=supersecret with sk-abcdef123456',
    latencyMs: 1234,
  });
  assert.equal(result.gate.mode, 'executable');
  assert.equal(result.latencyMs, 1234);
  assert.equal(result.failure.includes('supersecret'), false);
  assert.equal(result.failure.includes('sk-abcdef123456'), false);
});
