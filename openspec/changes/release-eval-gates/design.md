# Design

## Context

- 现有离线评测：`evals/schema/eval-case.schema.json`（`version: "2026-07"`，`id` 限定 `baseline/boundary/regression`，13 个 JSON 用例）由 `backend/internal/evals` 的内存 store + `companion.Agent` + `scriptedRealizer` 驱动；`backend/cmd/evals` 仅支持 `-suite` 与 `-out`，失败时退出非 0。
- 现有编排：`scripts/evals/run.mjs` 提供 `offline/pr/nightly/release` 四层；`release` 会自动从 `backend/.env` 读取 `MIMO_API_KEY` 并跑 `scripts/mimo-voice-smoke.mjs`；`nightly` 只在 `DATABASE_URL` 存在时跑两个包的 Postgres 测试。`.github/workflows/evals.yml` 没有 PostgreSQL service，因此 CI 中 PG 测试会 skip；没有 nightly/release workflow。
- 现有浏览器/端到端：11 个 Playwright spec（约 65 项）、`scripts/evals/runtime-e2e.mjs`、`session-isolation-e2e.mjs`、`docker-restart-e2e.mjs`、`interaction-audit.mjs`、`cmd/eval-audit`；artifact 在 `artifacts/evals/`（不提交）。
- 已确认决策（grilling Q8 A，Q9 A）：先做门禁/故障/目录基础设施，保留 13 个现有用例；本轮只补少量话痨/分句口型/恢复用例；真实供应商保持 opt-in、不阻塞 PR，流式语音实测记录作为验收证据。

## Goals / Non-Goals

**Goals:**
- 一个可由设计/需求追溯的考点目录，报告明确哪些已验证、哪些未验证、哪些不稳定。
- 确定性故障注入与恢复矩阵进入 PR/夜间门禁，CI 真正运行 PostgreSQL 集成子集。
- `releaseReady` 诚实可信：部分通过不等于发布就绪。
- 真实供应商调用显式、可控、可审计、零密钥泄露。

**Non-Goals:**
- 本轮不把用例数量扩到 50–100 条，不引入复杂 LLM judge/人工标注平台。
- 不替换现有 Go 离线 runner 或 Playwright 测试框架；不引入新 Node 依赖（catalog 用 JSON，不用 YAML）。
- 不要求 PR 运行 Docker 重启 e2e（保留为 nightly/手动能力）；不要求 CI 配置真实供应商 secrets。
- 不改动业务功能行为（除配合 Wave 1 新增回归用例外）。

## Decisions

### 1. Catalog 使用 JSON，与 case 双向映射
- `evals/catalog.json`：
  ```json
  {
    "version": "2026-12",
    "checkpoints": [
      {"id":"truth.assist-follow-up","domain":"truth","title":"...","priority":"P0","requiredForRelease":true,"caseIds":["baseline.goal-assist-follow-up"]}
    ]
  }
  ```
- 现状 13 个 case 全部映射到初始目录（覆盖 truth/claim-safety/trajectory/trace/voice 等已有领域）；Wave 1 新增领域（talkativeness、streaming voice/lipsync、fault/recovery）可先登记考点并关联现有/新增 case，未实现前显示 `not_tested`，不伪造覆盖。
- Go 侧新增 `evals.LoadCatalog`/`EvaluateCoverage`；Node 侧 `scripts/evals/run.mjs` 读取同一文件汇总报告，保证唯一事实源。
- 取代 YAML 的原因：Go 标准库无 YAML 解析、根 `package.json` 也没有 yaml 依赖；JSON 零依赖且 schema 易校验。

### 2. Case schema 向后兼容演进
- 新版本 `2026-12`（旧 `2026-07` 继续被 loader 接受并按默认值补齐）新增可选字段：
  - 元数据：`domain`、`priority`（P0/P1/P2）、`owner`、`trials`（默认 1）、`description`。
  - 场景/fixture：`fixtures`（如 `realizer`、`llm`、`tts`、`asr`、`clock`、`store` 的脚本化正常/错误行为）、`expect` 扩展（如 `voice.state/fallback`、`delivery`、`relationship` 字段断言）。
- `evals/schema/eval-case.schema.json` 更新为支持旧版本常量或新版本结构（`oneOf`/`if-then`），Go `Validate()` 与 Node/文档同步；13 个旧用例保持原文件不动。

### 3. 故障注入用 Go 接口 fake + 可控时钟实现
- 离线 runner 在现有 `companion.Agent` 装配基础上注入可编程 fake：
  - `faultRealizer`：返回固定回复、超时、错误、空输出、非法输出；
  - `fakeLLM`/`httptest.Server`：模拟 SSE 正常/超时/429/401/断流；
  - `fakeTTS`：返回 PCM 分片、空音频、中断、429 重试耗尽；
  - `failingASR`：错误/空文本；
  - 可控时钟（已有 `baseTime` 模式）验证冷却/TTL/过期。
- 用例断言：用户可见结果（回复文字、投递状态、无重复播放、事实不变）、Trace/媒体记录中的原因；每个故障至少一条正向回退与一条边界（重试成功/耗尽）。
- 存储/恢复场景使用 PostgreSQL 集成测试（已有 `Postgres` 测试模式扩展）：Outbox 第一次失败重试只发布一次、投递账本/关键回复恢复、隐私删除竞态、Trace/关系重开读取；测试在 `DATABASE_URL` 未设置时 `t.Skip`，报告/脚本必须将其标记为 blocked 而非通过。
- Docker 级重启保留 `scripts/evals/docker-restart-e2e.mjs` 作为 nightly/手动项，不在 PR 强制。

### 4. Trials、门禁与报告
- `Run` 对每个 case 执行 `trials` 次（默认 1；行为/恢复类可设 3），单次结果 + 汇总：
  - `pass`：全部 trial 通过；`flaky`：部分通过部分失败；`fail`：全败；`blocked`：前置环境/fixture 不可用；`not_tested`：catalog 考点无 case 或本次未执行。
  - 统计 `passAtK`（至少一次通过）、`passK`/全通过率；报告 JSON 增加 `gate`/`coverage`/`trials` 字段，Markdown 输出覆盖矩阵与失败摘要。
- 门禁（`backend/internal/evals/gates.go` 或 `cmd/evals` 参数）：
  - `--gate executable`：仅检查本次运行 case 的失败/flaky；不要求 catalog 全量；`releaseReady=false` 除非全部阻断考点已覆盖且通过（通常 subset 永远 false）。
  - `--gate full`（默认）：额外要求所有 `requiredForRelease=true` 考点状态为 `pass`；任何 fail/flaky/blocked/not_tested 阻断。
  - 红灯类别（事实错误、重复可听播放、越界/隐私违规）出现即门禁失败。
- 报告写到 `artifacts/evals/<runId>/` 或指定 `-out`；含 git revision、config hash（对非密钥配置项/环境变量名做哈希）、时间戳、用例结果、coverage。保留现有 `offline.json` 兼容路径供脚本/测试使用。

### 5. 真实供应商 opt-in、预算与脱敏
- 新契约（Node 层）：
  - 必须设置 `QIUQIU_EVAL_REAL_PROVIDER=1`（并显式传 `--confirm-real` 或 CI 手动输入确认；二选一或同时，具体实现以显式标志+确认 env 为准）且存在对应 provider key；否则不发起任何真实调用并在报告中标记 `disabled/skipped`。
  - 上限配置：`QIUQIU_EVAL_REAL_MAX_CASES`（默认 5）、`QIUQIU_EVAL_REAL_MAX_TRIALS`（默认 1）、`QIUQIU_EVAL_REAL_BUDGET_USD`（默认 2）；调用前计算计划并打印，超限即退出非 0，零外部调用。
  - key 读取顺序：环境变量优先，其次本地 `backend/.env`（gitignored）；永不打印值，不写报告。
  - 真实结果与离线结果分开标注（`suite: behavior/real` 等），不改变 `releaseReady` 的确定性计算，只作为 opt-in 证据。
- 脱敏模块（Node `scripts/evals/redact.mjs` + Go report 写入前 helper）：统一替换 `sk-*`/`brz_*`/`Bearer ...`/`MIMO_API_KEY=`/`BREEZE_API_KEY=`/password/secret/邮箱/手机号；自测覆盖典型格式；所有报告/artifacts/log 写入前经过该函数。
- 现有 `scripts/mimo-voice-smoke.mjs` 调整为遵守同一 opt-in/预算/脱敏规则；新增的 Breeze/流式冒烟脚本（来自 streaming-voice-lipsync 变更）复用该护栏。

### 6. CI 分层
- 更新 `.github/workflows/evals.yml`（PR/push/dispatch）：
  - 增加 `services: postgres: image: pgvector/pgvector:pg16`, healthcheck `pg_isready`, env `DATABASE_URL=postgres://qiuqiu:qiuqiu@localhost:5432/qiuqiu?sslmode=disable`，并初始化用户/库/`CREATE EXTENSION vector`（容器环境变量 POSTGRES_USER/DB/PASSWORD 即可）。
  - 保留 Go/Flutter/Playwright 步骤；PR tier 显式清空真实供应商 key（已有逻辑），运行离线评测 + PostgreSQL 集成子集（`go test ./internal/matchstate ./internal/companion ./internal/relationship ./internal/privacy ./internal/operatorwrite -run Postgres` 等关键包）；上传 `artifacts/evals/`。
- 新增 `.github/workflows/nightly.yml`：`schedule` + `workflow_dispatch`；运行 PR 层之外的全量确定性/故障/恢复/基准与 Playwright；如配置 secrets 且显式开启才跑真实冒烟；上传 artifacts。
- 新增 `.github/workflows/release.yml`：`workflow_dispatch` 输入确认/预算（不含密钥值）；运行 `--tier release` 的 full gate 与可选真实供应商确认项；上传 artifacts。
- 注意 GH Actions 无 Docker 重启 e2e 的稳定环境时保持该脚本手动/本地，不加入 PR 硬门禁。

### 7. 回归准入
- 在 `docs/evals/README.md` 固化：线上/评审缺陷 → 先写最小化匿名回归 case（不可变）→ 关联 catalog 考点 → 修复后全 tier 必须包含该 case；现有旧用例不删除、不静默改期望。
- `evals/catalog.json` 与 case 的映射在 CI 中校验（每个 case ID 存在、每个 P0 考点有链接或显式 `not_tested` 状态说明）。

## Risks / Trade-offs

- [PR 增加 PostgreSQL service 导致 CI 时间/不稳定] → 只跑核心包 Postgres 集成子集，给 service 配 healthcheck；全量恢复/基准放 nightly。
- [新 schema 破坏旧 13 个用例] → loader 明确兼容 `2026-07`，旧文件不改，CI 校验旧用例仍通过。
- [评测脚本自身写错导致假绿/假红] → 为 catalog loader、门禁、trial 汇总、脱敏、真实护栏写自测（Go `evals` 单测 + Node `scripts/evals` 自测或 `node --test`）。
- [故障注入与真实代码路径分叉，测了 fake 没测真实] → 故障只替换 provider/存储 adapter，复用真实 `companion.Agent`/`conversation`/`matchstate` 主链；PostgreSQL 场景走真实存储实现。
- [真实 key 意外泄露到 logs/artifacts] → 统一 redaction 入口 + 自测 + CI 不注入真实 key；脚本不打印环境。
- [releaseReady 被误读为可上线] → 文档与报告明确只代表评测门禁，不等于产品/运营/隐私全集认证；catalog 覆盖不全时强制 false。

## Migration Plan

- 先落地 catalog/schema/门禁并保持旧 CLI 行为兼容（`-suite all -out` 仍工作，旧 13 用例不改）。
- 再补故障/恢复用例与 CI PG service；随后新增 nightly/release workflows 与真实 opt-in 护栏。
- 回滚：catalog/门禁为新增报告字段，旧 `offline.json` 仍可生成；CI 工作流可逐步启用，不影响应用发布。

## Open Questions

- 无阻塞问题。真实评测默认预算（5 case / 1 trial / $2）可后续通过环境变量调整，无需改动 spec/任务结构。
