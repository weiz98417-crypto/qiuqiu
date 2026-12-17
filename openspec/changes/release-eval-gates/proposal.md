# release-eval-gates — 评测考点目录、故障注入与发布门禁

## Why

球球已有 13 个离线用例、Playwright 浏览器回归、Go/Flutter 单测与真实 MiMo 冒烟脚本，但还不足以充当发布门禁：用例没有与产品要求/考点的覆盖映射，只有 `baseline/boundary/regression` 三个 suite 的 13 个 JSON；没有 LLM/ASR/TTS 故障注入、存储/Outbox 重启恢复矩阵或多次 trial 稳定性统计；没有 `flaky/blocked/not_tested/releaseReady` 这类诚实门禁状态；CI 只有 `.github/workflows/evals.yml` 且没有 PostgreSQL service，导致 PG 集成测试在 CI 中全部 skip；真实供应商脚本只要存在 key 就可能被调用，缺少显式 opt-in、预算与产物脱敏。

Wave 1 将加入话痨档位、流式语音/口型与运行时重构，用一个能覆盖设计/需求、能注入故障、能诚实报告“未验证”的评测门禁来承接这些改动，才能防止“本地通过、能力漂移”。

## What Changes

- **机器可读考点目录**：新增 `evals/catalog.json`（Go/Node 均可用标准库解析，不引入新依赖），声明考点 ID、领域、标题、优先级 P0/P1/P2、是否发布阻断、关联 case；现有 13 个用例全部映射到目录；报告输出覆盖矩阵与 `pass/fail/flaky/blocked/not_tested`。
- **Case schema 向后兼容扩展**：保留 2026-07 用例原样可运行，新增 `domain`、`priority`、`owner`、`trials`、故障/fixture 配置等字段并更新 JSON schema 与 Go/Node 校验。
- **故障与恢复评测**：
  - 确定性故障注入：LLM 超时/429/401/非法输出、ASR 失败、TTS 失败/空音频/取消、投递中断/重复包；
  - 恢复与幂等：重复投递不重复可听播放、Outbox 失败重试只发布一次、断线重连只恢复一次、Postgres/Outbox/关系存储重开恢复、删除与在途写入竞态；
  - 用 fake/可控时钟在离线环境可复现；PostgreSQL 场景在 CI 提供的 pgvector service 中执行子集。
- **多 trial 与诚实门禁**：支持每 case `trials`、pass@k/pass^k、flaky 检测；区分 `--gate executable`（仅已执行子集）与 `--gate full`（全部 catalog P0 覆盖且通过）；`releaseReady` 仅在 full 门禁满足、无红灯/flaky/blocked/not_tested 时为 true；CLI 退出码与报告一致。
- **真实供应商 opt-in 与预算护栏**：真实 MiMo/Breeze 评测默认禁用，必须显式 opt-in 且满足 key/确认/预算上限；超限在发起调用前中止；报告与 artifacts 记录 git 版本、配置摘要、时间戳与脱敏后的延迟/用量，绝不写出 API key/token。
- **CI 分层**：PR 工作流增加 PostgreSQL(pgvector) service 并运行确定性回归 + PG 集成子集；新增 nightly 工作流跑全量离线/故障/恢复/基准；新增手动 release 工作流跑 full gate 与可选的真实供应商确认冒烟；所有层级上传 artifacts。
- **Wave 1 回归用例与文档**：为话痨、流式分段/打断/降级补充少量高价值用例并映射 catalog；更新 `docs/evals/README.md` 的目录、门禁、故障注入、真实供应商护栏与回归准入流程。

## Capabilities

### New Capabilities

- `release-eval-gates`: 评测考点目录与覆盖、确定性故障/恢复评测、多 trial 稳定性与诚实发布门禁、真实供应商 opt-in/预算/脱敏、CI 分层与回归准入。

### Modified Capabilities

- 无。当前仓库没有已归档主 spec；现有 `baseline/boundary/regression` 用例与脚本保持兼容。

## Impact

- 评测：`evals/catalog.json`、`evals/schema/eval-case.schema.json`、`evals/cases/**`；`backend/internal/evals`（case loader/runner/report/gates）、`backend/cmd/evals`。
- 脚本与 CI：`scripts/evals/run.mjs`、`scripts/evals/backend.mjs`（必要扩展）、`scripts/mimo-voice-smoke.mjs` 或新真实冒烟脚本、`.github/workflows/evals.yml`、新增 `.github/workflows/nightly.yml` 与 `release.yml`。
- 测试：Go 单元/PostgreSQL 集成测试、新增故障 fixture；Node 评测脚本自测；不影响 Flutter 业务代码（复用现有 86 个 Dart 测试与 11 个 Playwright spec）。
- 文档：`docs/evals/README.md`、`README.md` 测试/验收入口；不含任何真实密钥。
