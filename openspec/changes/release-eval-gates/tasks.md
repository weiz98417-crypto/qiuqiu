# Tasks

## 1. 考点目录、Case Schema 与门禁模型

- [x] 1.1 新增 `evals/catalog.json` 初始目录：把现有 13 个 `baseline/boundary/regression` 用例逐一映射到考点（含 domain/priority/requiredForRelease/caseIds），并登记 Wave 1 待补考点（talkativeness、streaming voice/lipsync、fault/recovery）；验证：Go 侧 `LoadCatalog` 校验唯一 ID/必填字段/引用的 case 存在，单测覆盖重复 ID、悬空引用、未覆盖 P0 报告。
- [x] 1.2 扩展 `evals/schema/eval-case.schema.json` 与 `backend/internal/evals/types.go` loader/Validate：支持 `version: "2026-12"` 新可选字段（domain/priority/owner/trials/fixtures 等）并向后兼容 `2026-07` 旧用例；验证：现有 13 个用例加载与运行结果不变，新字段/非法值校验单测通过。
- [x] 1.3 实现 trial 汇总与门禁：`pass/fail/flaky/blocked/not_tested`、`passAtK`/`passK`、`--gate executable|full`、`releaseReady` 规则与 CLI 退出码；报告输出覆盖矩阵（JSON + Markdown）；验证：假 case 单测覆盖全通过/全失败/flaky/未覆盖 P0/subset 通过但 releaseReady=false/红灯失败。
- [x] 1.4 保留现有 `cmd/evals -suite all -out` 与 `scripts/evals/run.mjs --tier offline` 的兼容输出（旧字段/路径不破坏）；验证：现有离线评测 13/13 仍通过，新报告含 `gate`/`coverage` 字段。

## 2. 故障注入与恢复评测

- [ ] 2.1 在离线评测 runner 中增加可编程故障 fixture：realizer 超时/错误/空输出/非法输出、fake LLM（正常/超时/429/401/断流）、fake TTS（正常/空音频/流中断/重试耗尽）、ASR 失败/空输入、可控时钟；验证：Go 单测覆盖每个 fixture 的正常与故障分支，且全部离线无网络。
- [x] 2.2 增加确定性故障 case JSON：LLM 失败仍返回底稿文字、TTS 失败保留文字并记录原因、ASR 失败文字降级、非法输出不进入事实/关系记忆、重试成功与耗尽两种结果；验证：`go run ./cmd/evals -suite all` 包含并通过这些用例，Trace/媒体状态断言生效。
- [ ] 2.3 增加 PostgreSQL 恢复/幂等测试：Outbox 首次失败重试仅发布一次、重复投递/重复包不产生重复可听播放、断线重连关键回复仅恢复一次、存储重开读取关系/Trace、删除与在途写入竞态；验证：有 `DATABASE_URL` 时运行通过；无数据库时测试显式 skip 且评测报告标记 blocked/未覆盖。
- [ ] 2.4 为 Wave 1 新能力补充少量回归用例（话痨 quiet/active、流式分句/打断/降级、口型时间线存在）并在 catalog 关联；验证：相关 change 实现后这些用例通过，未实现前在 full gate 中如实显示 `not_tested` 而非伪造通过。

## 3. 脱敏与真实供应商护栏

- [x] 3.1 新增 `scripts/evals/redact.mjs`（与 Go 报告写入 helper）统一脱敏 API key（`sk-*`/`brz_*`）、`Authorization`/Bearer、环境变量赋值、password/secret、邮箱/手机号；验证：`node --test` 或现有自测断言典型敏感样例被替换、普通评测数据不被破坏。
- [x] 3.2 改造 `scripts/evals/run.mjs` 的真实供应商流程：默认禁用；必须显式 `QIUQIU_EVAL_REAL_PROVIDER=1` 且显式确认标志/预算配置与 key 可用；调用前输出计划并校验 `QIUQIU_EVAL_REAL_MAX_CASES/MAX_TRIALS/BUDGET_USD` 上限；超限或缺少确认时不发起任何外部请求并返回非 0；真实结果与离线结果分开标注；验证：mock/脚本单测覆盖 disabled、缺 key、超限中止、显式确认执行（假 provider）与报告脱敏。
- [ ] 3.3 调整现有 `scripts/mimo-voice-smoke.mjs`（及新增 Breeze/流式冒烟脚本入口）遵守同一 opt-in/预算/脱敏规则，记录延迟/用量摘要到 `artifacts/evals/` 且不输出 key；验证：默认离线运行不触发外部调用，源码扫描/测试确认无明文 key 写入日志或产物。

## 4. CI 分层与工作流

- [x] 4.1 更新 `.github/workflows/evals.yml`：增加 `pgvector/pgvector:pg16` service（healthcheck、POSTGRES_*、`DATABASE_URL`），PR/push 运行 Go 测试、Flutter analyze/test/build、Playwright、离线评测与 PostgreSQL 集成子集（清空真实供应商 key），上传 `artifacts/evals/`；验证：工作流 YAML 合法，本地按相同命令可复现（无 Docker 环境时记录限制）。
- [x] 4.2 新增 `.github/workflows/nightly.yml`（schedule + workflow_dispatch，跑全量确定性/故障/恢复/基准与可选显式真实冒烟）与 `.github/workflows/release.yml`（workflow_dispatch 输入确认/预算，跑 full gate 与可选真实供应商）；验证：YAML 语法校验，命令与 `docs/evals/README.md` 一致。
- [ ] 4.3 更新 `scripts/evals/run.mjs` 的 tier 编排：offline/pr/nightly/release 的边界与文档一致，nightly 处理无 `DATABASE_URL` 时的报告 blocked 语义，release 传递确认/预算参数；验证：离线 tier 本地跑通，脚本自测通过。

## 5. 文档、回归准入与集成验证

- [x] 5.1 更新 `docs/evals/README.md`：新增 catalog 字段说明、覆盖状态与 `releaseReady` 规则、故障/恢复套件、真实供应商 opt-in/预算/脱敏、CI 分层命令、回归 case 准入流程（缺陷先写不可变回归 case）；验证：文档中每条命令可在本地执行或明确标注 CI-only。
- [ ] 5.2 运行集成验证：`cd backend && go test ./...`、`node scripts/evals/run.mjs --tier offline`、`go run ./cmd/evals -suite all`；本机有 PostgreSQL 时设置 `DATABASE_URL` 跑核心包 Postgres 集成子集并确认迁移/恢复用例；验证：现有 13 用例全部映射且通过，新增故障/恢复用例执行结果与报告覆盖矩阵一致，`releaseReady` 按实际覆盖诚实输出。
