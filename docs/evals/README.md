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
- **talkativeness**: quiet/normal/active preference assertions (`talkativeness`, `talkativenessChanged`, quiet silent / critical still speaking).
- **streaming**: deterministic streaming-voice contract fixtures (`voiceStreaming.scenario`: `ordered` / `tts_fallback` / `interrupted`) asserting segment order, 20ms lipsync timelines, text fallback without audio frames, and cancel/interrupt behavior.
- **memory**: relationship recall assertions on `trace.memoryRecall`/`decision.memories`: `recalledMemoryKinds`, `forbidMemoryKinds`, `memoryRecallDegraded` (no embedding configured => vector branch degraded while lexical recall still works), `memoryRecallSuppressed` (fact/anchored/silent turns), and `recalledMemoryMustMention` / `recalledMemoryMustNotMention` for `match_episode` summary content and revocations. Turns may override `matchId` to exercise cross-match recall. The optional `memoryControl` fixture runs list/delete/clear/confirm/cross-user/privacy-lock steps against the same relationship repository.
- **character**: `turn.expect.affect` / `proactive.affect` assertions on `decision.presentation.affect` bounds (`min*/max*` for valence/arousal/tension/confidence/engagement), `requireTransition` / `transitionTrigger` on `decision.affectTransition`, and content policy assertions (`tone`, `stance`, `hedgeLevel`, `maxCharacters`, `maxSentences`, `questionAllowed`). The optional `stage` fixture applies `session_opened` / `user_turn` signals with explicit cues to prepare relationship stages before events/turns.
- **presentation**: `turn.expect.presentation` / `proactive.presentation` assertions on `decision.presentation`: `state` (`baseline/attention/reaction/waiting/dialogue/repair/quiet/closing/greeting`), `expression`, `motion`, `voiceStyle`, `min/maxVoiceSpeed`, `holdMs`, `returnMode`. Event steps support `cancel` (create a `goal_cancelled` fact referencing a prior goal key) alongside `corrects` and `revoke`.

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
node scripts/evals/run.mjs --tier pr        # Go tests + PostgreSQL subset when DATABASE_URL is set + browser e2e
node scripts/evals/run.mjs --tier nightly   # Go tests + benchmark + PostgreSQL subset (blocked artifact when DATABASE_URL missing) + optional confirmed real smoke
node scripts/evals/run.mjs --tier release   # full gate + optional confirmed real Breeze/LLM smoke with budget guard
node --test scripts/evals/redact.test.mjs scripts/evals/breeze-smoke.test.mjs
```

`eval-audit` reads `APP_TOKEN` only from the environment. It never prints a token and should run after smoke or canary traffic to grade production-like traces.

## Fault, Recovery and PostgreSQL Evidence

- Deterministic offline fault fixtures cover realizer timeout/error/empty output and fallback to reliable copy without inventing facts. Provider client failures (LLM/ASR/TTS timeouts, 429/401, invalid output, duplicate delivery, Outbox retry, restart/reopen) are covered by Go unit/integration tests in `backend/internal/...`.
- PostgreSQL integration tests are skipped when `DATABASE_URL` is unset; non-offline tiers write `artifacts/evals/postgres-status.json` with `status: blocked` instead of pretending they passed. CI provides a `pgvector/pgvector:pg16` service for PR and nightly runs. Coverage includes Outbox retry-once publication, duplicate delivery-key rejection, reconnect recovery-once for critical text, reopened relationship/trace reads, and in-flight deletion races.
- Wave 1 regression cases include `regression.talkativeness-tiers`, `fault.realizer-invalid-output-fallback`, and `contract.streaming-voice-{ordered,tts-fallback,interrupt}`, all mapped in `evals/catalog.json` so the full gate reports honest coverage.
- Wave 2 memory checkpoints (mapped in `evals/catalog.json`):
  - `memory.hybrid-recall` → `regression.memory-hybrid-recall`（跨比赛偏好/未完话题词法召回、事实回合抑制与无 embedding 降级）、`regression.memory-match-episode`（完场阶段节点 `match_episode` 摘要与跨比赛召回）、`regression.memory-match-episode-revocation`（撤销进球后摘要移除被撤销事实）。
  - `memory.user-control` → `regression.memory-user-control`（列表、跨用户拒绝、单条删除后不召回、清空需确认、清空无残留、隐私删除锁）。
  - PostgreSQL 集成子集同时覆盖 `internal/memoryindex` 与 `internal/memorycontrol`（派生索引重建/降级与脱敏审计持久化），隐私集成测试覆盖导出/删除对 `relationship_memory_index`、`relationship_memories` 与 `memory_recall` 元数据的处理。
  - Browser e2e 覆盖导播台脱敏 `memoryRecall` / 记忆控制审计只读展示，以及 Flutter Web 设置页「球球记住的事」的列表、单条删除确认/取消与清空全部走查（使用 fake `/api/me/memories` 响应，不暴露内部 ID/Trace/向量）。
- Wave 3 character/presentation checkpoints (mapped in `evals/catalog.json`):
  - `character.affect-transition` → `regression.character-affect-transition`（进球→VAR 未决→取消进球的情绪惯性/衰减、`affectTransition` 触发类别与未决事实情绪更新）。
  - `character.stage-consistency` → `regression.character-stage-consistency`（跨比赛阶段发展、watch_buddy 放松语气、分歧/个人羞辱 `Stance=reserve`、修复期 `low_key` 收敛与完成后恢复 playful 调侃）。
  - `presentation.embodiment-consistency` → `regression.presentation-embodiment`（进球→VAR 等待→取消→终场以及静默/修复/分析/调侃回合的 `state/expression/motion/voiceStyle/voiceSpeed/holdMs/returnMode` 一致性）。
  - Go 测试同时覆盖情绪事件/用户 cue 增量表、阻尼/截断、EpisodeOnly 幂等、内容策略 `Tone/Stance/HedgeLevel` 与高紧张收敛、prompt v1.1 加载/回退、反谄媚 `forbidden_sycophancy` 校验、表现状态机优先级与扩展动作白名单；Dart 测试覆盖展示词表/别名、`voiceSpeed` 夹紧与 `PlayAudioCommand` 传播、陈旧恢复定时器；Browser e2e 覆盖导播台「情绪与策略」脱敏只读展示与 HTML demo 客户端新动作组/别名路由。
- Docker-level restart e2e (`scripts/evals/docker-restart-e2e.mjs`) remains a manual/nightly capability.

## Real-Provider Opt-In and Budget Guard

Real LLM/ASR/TTS evaluation is disabled by default and never runs in PR CI:

- `QIUQIU_EVAL_REAL_PROVIDER=1` and explicit confirmation (`--confirm-real` or `QIUQIU_EVAL_REAL_CONFIRM=1`) plus provider keys are required.
- Caps: `QIUQIU_EVAL_REAL_MAX_CASES` (default 5), `QIUQIU_EVAL_REAL_MAX_TRIALS` (default 1), `QIUQIU_EVAL_REAL_BUDGET_USD` (default 2). The plan is written to `artifacts/evals/real-plan.json` before any real call and the run aborts before calling providers if the plan exceeds caps or keys/confirmation are missing.
- Keys are read from the environment first, then the git-ignored `backend/.env`; values are never printed or written into reports/artifacts.
- Reports and artifacts pass through `scripts/evals/redact.mjs` / Go `RedactReport` before writing (API keys, Bearer tokens, env assignments, emails, phone numbers).
- Real streaming voice smoke uses `scripts/evals/breeze-voice-smoke.mjs` with the same opt-in/confirmation/budget rules and `QIUQIU_EVAL_SMOKE_MAX_CHARS`; it records first-chunk/total latency, audio bytes and NDJSON/word-timestamp counts to `artifacts/evals/breeze-smoke.json` without printing or writing keys.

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
