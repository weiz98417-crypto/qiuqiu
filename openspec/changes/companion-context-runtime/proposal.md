# companion-context-runtime — Agent 运行时收敛、上下文组装与可观测性

## Why

球球的事实链路很强，但运行时工程形态拖累了后续演进：`backend/internal/companion/agent.go` 3,061 行、`backend/cmd/server/main.go` 2,796 行；真实 realizer 的 system prompt 内联在 `realize.go` 中，`prompts/v1.0` 只被已无调用方的旧逻辑引用；不同 prompt 没有版本、哈希、预算、快照或裁剪规则，模型调用没有 token/成本记录；`internal/pipeline`、`internal/expression` 与根目录旧 `backend/main.go` 基本是死代码；没有结构化日志、OTel、依赖就绪检查或优雅关闭。

在不改变球球对外接口、事实可信链和现有评测行为的前提下，需要把 Agent 运行时收敛为可审计、可测试、可继续扩展的边界，为流式语音、分层记忆、知识库等后续能力提供上下文组装、模型网关与可观测性地基。

## What Changes

- **Prompt 版本化**：把当前有效的模型 prompt（至少 ReplyRealizer system prompt 等实际调用内容）迁入 `backend/prompts/<version>/` 及 manifest（版本、文件、SHA-256、token 估算、状态）；启动时校验并加载，损坏/缺失时回退内置基线并标记来源；每次模型调用的 Trace 记录 prompt bundle 版本、哈希与来源。
- **Context Assembler**：在关系导演/事实整理与 ReplyRealizer 之间新增命名块上下文组装：人格/表达规则、关系阶段/边界/修复、情绪、事实锚点/主张、召回记忆/未完话题、近期对话、内容策略、用户输入；事实/锚点、边界、输出策略、用户输入为受保护块不可裁；按固定顺序裁剪并记录 token 估算、块哈希、裁剪标记；超过硬上限失败关闭并回退现有确定性底稿。
- **模型网关与调用账本**：在现有 Chat Completions 客户端外增加角色配置与调用包装：保留超时/熔断，记录模型名、role、usage token、延迟、错误与降级；不引入工具调用循环、Responses API 或新 Agent 框架。
- **结构收敛**：保持 `companion.Agent` 对外接口、WS/HTTP 契约与评测不变；将 `agent.go` 按职责拆分为多文件/子包，将 `cmd/server/main.go` 按领域拆文件；迁移 prompt 并确认无引用后删除 `internal/pipeline`、`internal/expression` 与根目录旧 `backend/main.go`；**不改写已应用的迁移编号**，新增迁移保持递增。
- **可观测性与运维**：引入 `log/slog` 结构化日志（带请求/trace/连接关联与脱敏）；接入 OpenTelemetry Go SDK（turn/model/delivery/ws span），默认不依赖 collector，支持 stdout/JSONL 与标准 OTLP 环境变量；`/health` 保持存活语义，新增 `/ready` 依赖就绪检查；HTTP 服务支持优雅关闭。
- **Trace 与导播台**：在现有 Trace JSONB 中持久化上下文快照/模型调用元数据，现有 Trace API 向后兼容并在导播台展示 prompt 版本、上下文块摘要、模型用量与耗时。

## Capabilities

### New Capabilities

- `companion-context-runtime`: 版本化 prompt bundle 与溯源、受保护的上下文组装与预算、模型调用账本、运行时结构与兼容性、结构化日志/OTel/就绪检查/优雅关闭。

### Modified Capabilities

- 无。当前仓库没有已归档主 spec。

## Impact

- 后端：`internal/companion`（拆分、realizer、校验、trace）、新增 `internal/contextasm`、`internal/promptbundle`、`internal/modelgateway`、`internal/observability`；`cmd/server/main.go` 拆分；`cmd/eval*` 兼容；`internal/config`（模型角色、OTel/日志开关）；`migrations/039_*.sql`（新增 trace runtime 字段）。
- 依赖：新增 OpenTelemetry Go SDK/trace 导出器相关模块；保留现有 WebSocket/Postgres/pgx 依赖；不引入新 Web 框架或数据库驱动。
- 删除：`internal/pipeline`、`internal/expression`、根目录旧 `backend/main.go`（迁移完成并确认无引用后）；不触碰已应用迁移文件与 `poller.go` 历史 bug。
- 文档与测试：`README.md`、`architecture/`、导播台 Trace 展示、Go 单测/集成测试/离线评测保持全绿。
