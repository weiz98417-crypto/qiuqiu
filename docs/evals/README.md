# QiuQiu Evals

This is the release-quality evaluation system for QiuQiu. It measures the complete companion trajectory: director facts, effective match state, proactive delivery, user follow-up, memory tools, trace evidence, voice metadata, and fallback behavior.

## Suites and Catalog

Cases in `evals/cases` are versioned JSON (`2026-07` legacy and `2026-12` current); the schema is in `evals/schema/eval-case.schema.json`.

| Suite | Purpose |
| --- | --- |
| `baseline` | Canonical workflows that customers use every match. |
| `boundary` | Truth, correction, tool-boundary, malformed-input, and claim-safety checks. |
| `regression` | A frozen reproduction for every accepted incident; cases must not be removed or silently rebaselined. |
| `fault` | Deterministic provider/fallback fault scenarios (realizer errors/empty output; extended LLM/ASR/TTS/restart fixtures). |
| `recovery` / `contract` | Reserved for restart/idempotency and protocol contract suites. |

`evals/catalog.json` is the single machine-readable list of checkpoints (`id`, `domain`, `title`, `priority` P0/P1/P2, `requiredForRelease`, `caseIds`). Every case must map to a checkpoint and every catalog case reference must exist. Coverage statuses are `pass`, `fail`, `flaky`, `blocked`, and `not_tested`.

### Gate Semantics

- `--gate executable` (default): checks executed cases only (fail/flaky/blocked block). Passing this subset leaves `releaseReady: false` while required catalog checkpoints remain uncovered.
- `--gate full`: additionally requires every `requiredForRelease` checkpoint to be covered and `pass`. `releaseReady` is **only** true when the full gate completes with no blockers.
- Each case supports `trials` (0 = default 1, max 3); multiple trials aggregate `passAtK` / `passK` and mark mixed results as `flaky`.
- Reports include JSON and a sibling Markdown summary, git revision, non-secret config hash, timestamps, coverage matrix, and redacted failure/trace text.

## Graders

The offline runner uses deterministic graders for product-critical behavior:

- **truth**: score, correction, known/unknown facts, response anchors, and forbidden stale facts.
- **claim safety**: false user assertions are corrected or held as unverified without entering match facts.
- **trajectory**: intent, required and forbidden tools, retrieved event IDs, and the user-agent mutation boundary.
- **trace**: output, reason, persistence, and decision metadata.
- **voice**: ASR/TTS/playback metadata when a scenario exercises voice.

LLM judges are deliberately not the authority for match facts. When ReplyRealizer is enabled, deterministic fact routes still bypass it; later subjective judges for warmth and concision must be calibrated against human annotations before they can affect release decisions.

All factual reply routes bypass free-form realization entirely. Cross-source contradictions are represented as `snapshot.integrity.status = conflict`; the companion must hold the disputed fact as unverified until operators explicitly keep the accepted fact or adopt a candidate through the conflict-resolution endpoint.

## Commands

From `backend`:

```powershell
go run ./cmd/evals -suite all -out ../artifacts/evals/offline.json
go run ./cmd/evals -suite all -gate full -out ../artifacts/evals/release.json
go run ./cmd/evals -suite baseline
go run ./cmd/eval-audit -base-url http://localhost:8080 -match-id test -out ../artifacts/evals/online-audit.json
```

From the repository root:

```powershell
node scripts/evals/run.mjs --tier offline
node scripts/evals/run.mjs --tier pr        # with DATABASE_URL to run PostgreSQL integration subset
node scripts/evals/run.mjs --tier nightly   # heavier suites; PostgreSQL subset when DATABASE_URL is set
node scripts/evals/run.mjs --tier release   # full gate; real provider only when explicitly enabled
node --test scripts/evals/redact.test.mjs
```

`eval-audit` reads `APP_TOKEN` only from the environment. It never prints a token and should run after smoke or canary traffic to grade production-like traces.

## Fault, Recovery and PostgreSQL Evidence

- Deterministic offline fault fixtures cover realizer timeout/error/empty output and fallback to reliable copy without inventing facts. Provider client failures (LLM/ASR/TTS timeouts, 429/401, invalid output, duplicate delivery, Outbox retry, restart/reopen) are covered by Go unit/integration tests in `backend/internal/...`.
- PostgreSQL integration tests are skipped when `DATABASE_URL` is unset and must be reported as blocked/uncovered rather than passed. CI provides a `pgvector/pgvector:pg16` service for PR and nightly runs.
- Docker-level restart e2e (`scripts/evals/docker-restart-e2e.mjs`) remains a manual/nightly capability.

## Real-Provider Opt-In and Budget Guard

Real LLM/ASR/TTS evaluation is disabled by default and never runs in PR CI:

- `QIUQIU_EVAL_REAL_PROVIDER=1` and explicit confirmation (`--confirm-real` or `QIUQIU_EVAL_REAL_CONFIRM=1`) plus provider keys are required.
- Caps: `QIUQIU_EVAL_REAL_MAX_CASES` (default 5), `QIUQIU_EVAL_REAL_MAX_TRIALS` (default 1), `QIUQIU_EVAL_REAL_BUDGET_USD` (default 2). The plan is written to `artifacts/evals/real-plan.json` before any real call and the run aborts before calling providers if the plan exceeds caps or keys/confirmation are missing.
- Keys are read from the environment first, then the git-ignored `backend/.env`; values are never printed or written into reports/artifacts.
- Reports and artifacts pass through `scripts/evals/redact.mjs` / Go `RedactReport` before writing (API keys, Bearer tokens, env assignments, emails, phone numbers).

## Regression Intake

1. Preserve the minimal, anonymized match state and trace evidence from a real failure.
2. Add a new immutable `regression.*` or `fault.*` case before changing behavior, and map it in `evals/catalog.json`.
3. State the expected fact, event IDs, tools, trace reason, and fallback policy.
4. Fix the product only after the new case reproduces the issue.
5. Keep the case in every PR and release run; do not remove or silently rewrite accepted cases.

## Execution Tiers

- **PR**: Go tests (including PostgreSQL integration when `DATABASE_URL` is provided), all deterministic offline suites, API/WebSocket e2e, and browser tests with mocked microphone behavior. No real provider calls.
- **Nightly**: repeated performance run, PostgreSQL integration subset, trace/interaction audit, heavier recovery/fault suites; optional real smoke only via explicit manual dispatch confirmation.
- **Release**: `--gate full` plus optional confirmed real-provider smoke with budget guard; artifacts retained with revision/config hash/timestamps.

Evaluation artifacts go under `artifacts/evals/` and are intentionally not committed. Store release artifacts in CI or object storage with the app revision, case version, provider configuration hash, and timestamps.
