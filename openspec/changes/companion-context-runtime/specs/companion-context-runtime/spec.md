# Spec Delta

## Purpose

为球球的陪看 Agent 建立可版本化、可预算、可审计的运行时地基：模型使用的 prompt 与上下文可追溯，模型调用可计量，服务具备结构化日志、分布式追踪、就绪检查与优雅关闭，同时不改变现有事实可信链和对外交互契约。

## ADDED Requirements

### Requirement: Versioned prompt bundles with provenance
系统 SHALL 从版本化 prompt bundle 加载有效模型 prompt。Bundle MUST 包含 manifest（bundle/version、文件列表、SHA-256 校验值、token 估算、状态）和对应 prompt 文件；服务启动时 MUST 校验文件完整性与哈希。当前 bundle 缺失或校验失败时，系统 MUST 回退到内置基线 bundle，并记录 `fallback` 来源，而不得静默使用被篡改/不完整的文件。每次模型调用的 Trace MUST 记录生效 prompt bundle 的版本、哈希与来源（bundle 或 fallback）。

#### Scenario: Valid bundle is loaded and traced
- **WHEN** 服务使用完整的版本化 prompt bundle 启动并执行一次 realizer 模型调用
- **THEN** 启动校验通过，该次调用的 Trace 记录 bundle 版本、SHA-256 哈希与来源 `bundle`

#### Scenario: Corrupt or missing bundle falls back with provenance
- **WHEN** manifest 或某个 prompt 文件的哈希不匹配、文件缺失或状态非法
- **THEN** 服务不会使用损坏内容，而是使用内置基线 prompt 继续运行，Trace 记录来源 `fallback` 与原因

#### Scenario: Prompt changes are observable
- **WHEN** 发布新的 prompt bundle 版本
- **THEN** 新产生的模型调用 Trace 使用并记录新版本/哈希，旧 Trace 保留原版本信息

### Requirement: Context assembly protects facts and user boundaries under budget
在调用模型生成回复前，系统 SHALL 通过命名的上下文块组装输入，至少区分：人格/表达规则、关系阶段与边界/修复/调侃许可、情绪状态、事实快照/事实锚点/主张状态、召回关系记忆与未完话题、近期对话、沟通动作与内容策略、用户输入。事实与事实锚点、人格与表达规则、用户边界/禁止话题、输出策略和用户输入 MUST 作为受保护块，不得因预算裁剪而被删除或截断。当估算 token 超过目标预算时，系统 MUST 按固定顺序裁剪非保护块（优先近期对话，其次记忆/未完话题，再其次可选上下文），并记录每块的估算 token、块哈希、是否受保护、是否被裁剪。若裁剪后仍超过硬上限，系统 MUST 失败关闭并回退到现有确定性底稿，而不是发送超限 prompt。

#### Scenario: Normal context includes all required blocks
- **WHEN** 一次普通 realizer 调用构建上下文
- **THEN** 上下文包含人格/规则、关系边界、事实锚点（如有）、记忆/未完话题（如有）、近期对话、内容策略与用户输入，且记录稳定哈希

#### Scenario: Over target budget trims non-protected blocks first
- **WHEN** 上下文估算超过目标预算但未超过硬上限
- **THEN** 系统先裁剪近期对话等非保护块，事实锚点、用户边界、输出策略与用户输入保持完整，快照标记被裁剪块

#### Scenario: Over hard cap fails closed
- **WHEN** 即使裁剪所有非保护块，估算仍超过硬上限
- **THEN** 系统不调用模型，回退到确定性底稿，并在 Trace 记录上下文溢出错误

#### Scenario: Same inputs produce deterministic snapshot hash
- **WHEN** 对同一输入、同一关系状态、同一 prompt bundle 重复组装上下文
- **THEN** 上下文快照哈希与块顺序完全一致

### Requirement: Model gateway accounts for usage while preserving behavior
所有 LLM 调用 SHALL 经过统一模型调用包装层，支持按角色（至少默认对话/realizer 角色）解析模型与超时配置，并保留现有熔断、超时与失败回退行为。包装层 MUST 在可用时记录每次调用的角色、模型名、prompt/completion/total token、耗时、错误与降级结果；若供应商未返回 usage，MUST 明确标记用量未知而不是伪造数值。模型包装层 MUST NOT 改变现有回复文本、错误语义或引入工具调用循环/新 Agent 框架。

#### Scenario: Usage and latency are recorded
- **WHEN** LLM 返回包含 usage 的响应
- **THEN** 对应 Trace 的模型调用记录包含角色、模型名、token 数、延迟与成功状态

#### Scenario: Provider failure preserves existing fallback
- **WHEN** LLM 超时、返回错误或熔断器打开
- **THEN** 现有确定性底稿/超时回退行为保持不变，模型调用记录包含错误与降级原因，不阻塞文字投递

#### Scenario: Missing usage is not fabricated
- **WHEN** 供应商响应没有 usage 字段
- **THEN** 模型调用记录将 token 标记为未知/0 并附带 `usageMissing` 或等价标识，不推测虚构 token 数

### Requirement: Trace and operator view expose runtime metadata compatibly
系统 SHALL 在现有 Trace 存储与查询 API 的向后兼容前提下，为模型调用持久化上下文快照、prompt 来源与模型调用元数据（block 名称/哈希/估算 token/裁剪标记、总预算、prompt bundle、模型用量/耗时/错误）。导播台查看 Trace 时 MUST 能展示这些摘要；旧 Trace 读取与现有字段 MUST 保持兼容。

#### Scenario: Operator can inspect context and model usage
- **WHEN** 运营在导播台打开一条新产生的模型调用 Trace
- **THEN** 可以看到 prompt bundle 版本/来源、上下文块摘要、token 估算、裁剪信息以及模型名/用量/耗时，且不展示 API key

#### Scenario: Existing trace fields remain readable
- **WHEN** 读取升级前产生的旧 Trace 或受隐私删除保护的 Trace
- **THEN** 现有字段与接口行为不变，新增元数据缺失时不报错

### Requirement: Runtime refactor preserves external contracts and removes dead paths
运行时拆分与清理 MUST 保持 `companion.Agent` 等对外 Go 接口、WebSocket/HTTP 协议和现有评测行为不变。仅在确认无引用后删除旧的 `internal/pipeline`、`internal/expression` 与根目录旧 `backend/main.go`；已应用的数据库迁移文件 MUST NOT 被改写或重命名，新增结构只通过递增编号的新迁移添加。后端仍可按 Dockerfile 构建路径编译并运行现有命令行工具。

#### Scenario: Existing tests and evals pass after refactor
- **WHEN** 完成文件/包拆分与死代码删除
- **THEN** 现有 Go 测试（含 467 个顶层测试）与 13 个离线评测用例全部通过，WS/HTTP 行为无变化

#### Scenario: Dead code removed safely
- **WHEN** 执行构建与全仓库引用检查
- **THEN** `internal/pipeline`、`internal/expression` 与根目录旧 `backend/main.go` 不再被引用或编译，`cmd/server`、`cmd/evals` 等入口正常构建

#### Scenario: Additive migration only
- **WHEN** 启动新版后端连接旧数据库
- **THEN** 原有 001–038 迁移文件保持原样，仅新的递增编号迁移被执行，已存在数据与 Trace 仍可读取

### Requirement: Structured logs, tracing, readiness, and graceful shutdown
服务 MUST 输出结构化 JSON 日志，包含级别、时间、组件及可用时的请求/trace/match/连接关联标识，并 MUST 对 API key、token、密钥与敏感配置脱敏。服务 MUST 支持 OpenTelemetry 追踪（至少覆盖回合处理、模型调用、TTS/投递与 WebSocket 生命周期），trace/span ID 与现有业务 trace/signal/delivery 标识关联；默认不要求外部 collector，支持通过环境变量启用 stdout/JSONL 或标准 OTLP 导出。`/health` 保持存活检查语义；服务 MUST 提供就绪检查，报告 PostgreSQL（如启用）与关键依赖配置/熔断状态，并在必需依赖不可用时返回非 2xx。服务 MUST 在收到中断/终止信号时优雅关闭：停止接受新请求、取消后台循环、在超时内完成/中止在途任务并刷新追踪数据。

#### Scenario: Structured logs are redacted and correlated
- **WHEN** 服务处理一次带模型调用的用户回合
- **THEN** 日志为结构化记录并包含 traceId/组件等关联字段，不出现 API key、Authorization 或完整密钥值

#### Scenario: OTel spans work without external collector
- **WHEN** 未配置 OTLP collector 时运行本地/CI 测试
- **THEN** 服务正常启动且不因导出失败崩溃；启用本地 stdout/JSONL 或内存 exporter 时能观察到带关联属性的 turn/model/delivery span

#### Scenario: Readiness distinguishes dependency failure
- **WHEN** 已配置 PostgreSQL 但数据库连接不可达
- **THEN** 就绪检查返回非 2xx 并标明 PostgreSQL 不可用，同时 `/health` 仍可反映进程存活；依赖恢复后就绪检查恢复成功

#### Scenario: Graceful shutdown stops background work
- **WHEN** 进程收到 SIGINT/SIGTERM
- **THEN** HTTP 服务停止接收新请求、后台清理/Outbox/调度 goroutine 被取消并在配置超时内退出，连接与资源被关闭
