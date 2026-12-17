# Design

## Context

- `backend/internal/companion/agent.go` 3,061 行，`backend/cmd/server/main.go` 2,796 行；`handleMatchAPIWithRuntime` 与多个 `handle*With*` 链式装配函数层层包装；`main.go` 同时包含路由、WS 循环、语音/投递/运营逻辑。
- 真实 realizer 使用 `realize.go` 中内联 system/user prompt；`prompts/v1.0/system.txt` 只被 `generateProactiveText` 引用，而该函数没有调用方；`internal/pipeline` 仅被 `main.go` 的旧 prompt 加载引用，`internal/expression` 没有任何导入方；根目录 `backend/main.go` 是 29 行旧入口（Dockerfile 构建 `./cmd/server`）。
- `llm.Client` 只有 Chat Completions 调用、固定 10s 超时与 3 次/10s 熔断，无 usage/成本/角色记录；`completion` 结果有 `Usage` 字段但未向上传递。
- `Trace` 通过 `agent_traces`（`003`/`004`/`006`/`019`/`030` 等迁移逐步扩展 JSONB 列）持久化，`trace.go` 的 `PostgresTraceWriter` 是唯一 PostgreSQL 写入点；`StoreMemoryTools` 提供内存实现。现有数据迁移文件到 `038_interaction_trace_payload.sql`，编号存在历史重复（不可修改已应用迁移）。
- 无 OTel/结构化日志/就绪探针/优雅关闭；55 处 `log.Printf`；`/health` 固定返回 ok。
- 已确认决策（grilling）：Q6 A（行为不变的分层重构 + ContextAssembler + prompt 版本化 + 最小模型网关）、Q13 A（仅清理本轮替换产生的死代码；不改迁移编号；poller bug 另开）、Q7 A（允许新增 OTel Go SDK；默认本地可跑、不依赖 collector）。

## Goals / Non-Goals

**Goals:**
- 不改变对外 HTTP/WS/Go 接口、事实路径与 13 个线下评测结果的前提下完成结构收敛。
- 每次模型调用都可回答“用了哪个 prompt 版本、哪些上下文块、花了多少 token/时间、有没有被裁剪或降级”。
- 结构化日志、OTel span、`/ready`、优雅关闭到位，为后续语音/记忆/知识库改动提供观测手段。

**Non-Goals:**
- 不引入工具调用循环、Responses API、多 Agent、向量检索或知识库（留给后续 change）。
- 不重写关系导演/事实账本/投递账本的状态机或策略（除提取上下文组装所必需的接口）。
- 不修复 `poller.go` 事件 ID 碰撞、不改已应用迁移编号、不做仓库大扫除外围清理。
- 不把 OTel collector/Prometheus 变成本地与 CI 的硬依赖。
- 不改变 realizer 现有输出校验规则（由 streaming-voice-lipsync 变更增量校验时复用）。

## Decisions

### 1. 文件/包拆分保持 `companion.Agent` façade
- `internal/companion` 仍导出 `Agent`、`MessageRequest`、`Response`、`Trace`、`TurnInput` 等现有类型与方法签名；内部拆成文件：
  - `agent.go`：装配、`Plan` 分发、公共方法；
  - `grounding.go` / `claims.go`：意图、事实主张核验、deictic/追问/球员问题等确定性回答；
  - `schedule.go`：赛程意图与 lookup；
  - `match_turn.go`：比赛事件、主动回合、首场问候；
  - `observation.go`：观察记录/解决/跟进；
  - `delivery_observation.go`：投递结果与关系观测；
  - `realize.go`：realizer 接口、LLM realizer、校验（后续流式变更扩展）；
  - `memory.go`、`trace.go` 保持存储/查询职责。
- `cmd/server` 保持 `package main`，按领域拆为 `main.go`（装配/启动/关闭）、`routes.go`（mux 注册）、`ws.go`（WS 连接循环）、`match_handlers.go`（match API）、`voice_delivery.go`（语音会话/投递装配）、`operator_handlers.go`（运营/隐私/会话 API）、`helpers.go`。不引入新框架、不改 URL。
- 拆分以行为等价为前提：先只移动代码与调整引用，再跑全量测试；避免同时改逻辑。

### 2. Prompt bundle 版本化（`internal/promptbundle`）
- 目录：`backend/prompts/v1.0/manifest.json` + `*.txt`。Manifest 字段：`bundleId`、`version`、`status`（published/draft）、`locale`、`files: [{name, role, file, sha256, tokens}]`。把真实在用的 realizer prompt（当前 `realize.go` 内联的 system prompt）以及盘点确认仍被调用的 prompt（如 `directordraft` 抽取 prompt 若为内联字符串也一并迁入；`prompts/v1.0/{goal,card,shot,reply,status,system}.txt` 若确认无调用则随旧 pipeline 归档/删除，不保留误导文件）迁入并计算 SHA-256。
- 加载器在进程启动时解析 manifest、校验路径不越界、逐文件校验 SHA-256 与必需 role，缓存结果；缺失/损坏/哈希不符/状态非 published 时记录明确告警并使用内置基线 `PERSONA`/realizer prompt 常量（`source=fallback`）。
- 每次模型调用构造 `PromptProvenance{version, bundleId, hash, source, fallbackReason}` 写入 Trace runtime。
- 替代方案：直接改 `readFile()` 读取 txt。没有版本/哈希/回退，无法证明线上 prompt 与代码一致，放弃。

### 3. ContextAssembler（`internal/contextasm`）
- 独立、无业务依赖的包：
  - `Block{Name string, Role string, Content string, Protected bool, Version string}`
  - `Policy{TargetTokens, HardTokens int}`（默认从 config/env 可调；基于现有 realizer prompt 长度与球球短回复特点设置保守默认，例如目标 2500 / 硬上限 4000 估算 token，可配置；估算函数 CJK rune/1.5 + 其他字节/4 向上取整，快照明确标注为估算值）
  - `Assemble(blocks, policy) (Result, error)`：固定块序（`persona`, `expression_rules`, `relationship`, `affect`, `facts`, `memories`, `recent_turns`, `content_policy`, `user_input`），保护块=persona/expression_rules/facts/content_policy/user_input（事实锚点/禁止话题/边界属于受保护内容）；超目标时依次裁剪 `recent_turns`（保留最少最近 1 轮）→ `memories`（整条移除/截断？按行/条目整块裁剪）→ 可选 `affect`/`relationship` 摘要压缩；保护块永不完全丢弃；超硬上限返回 `ErrContextOverflow`。
  - `Result{RenderedSystem, RenderedUser string, Snapshot Snapshot}`；`Snapshot{Hash, Policy, PromptBundle, Blocks[]{Name, Role, Hash, Tokens, Protected, Truncated}, TotalTokens, TargetTokens, HardTokens}`；Hash 对规范化 JSON 快照（含块名/版本/内容哈希/预算/prompt hash，不含原始敏感文本）做 SHA-256，同输入确定性一致。
- 集成：`Agent.realizeReply` 不再手拼字符串，而是从 `Decision`/`RelationshipView`/`GroundedContent`/近期轮次/上下文构造 blocks，调用 assembler 生成 messages；渲染结果语义与现有 `realize.go` 等价（现有 realizer 测试与评测保持通过）。组装的 `RenderedSystem`/`RenderedUser` 只用于当次请求，不落完整敏感 prompt；Trace 只存 Snapshot 元数据与哈希。溢出/组装失败走现有 `realize_fallback_error/policy` 回退路径并设置 Trace 错误。
- 替代方案：在 `realize.go` 里加几个 if 截断字符串。不可测试且事实/边界保护无法保证，放弃。

### 4. 模型网关与调用账本（`internal/modelgateway`）
- 保持 `internal/llm.Client` 作为 Chat Completions 传输（包含现有 breaker/timeout 行为），新增 `modelgateway.Gateway` 包装：
  - 角色配置：`default`（`MIMO_MODEL`）与 `realizer`（可选 `COMPANION_REALIZER_MODEL`，缺省回落 default）；不保留 MiMo TTS（由 streaming-voice-lipsync 迁移）。
  - API：`Generate(ctx, role, messages, temp)`、`Stream(ctx, role, messages, temp)` 返回文本/流 + `CallMeta{Role, Model, PromptTokens, CompletionTokens, TotalTokens, UsageMissing, LatencyMS, Attempts, Error, Fallback}`。现有调用方迁移到网关；`llm.Client` 保持可直接用于测试/mock。
  - 记录：每次调用追加到本次回合的 `ModelCall` 列表，随 Trace runtime JSONB 持久化；成本字段可选（配置价目表则估算，否则不伪造）。
  - 超时/熔断沿用现有行为：网关透传 ctx deadline，捕获错误并记录；不新增 SDK 重试，避免与回合幂等冲突。
- 替代方案：直接改造 `llm.Client` 暴露角色/用量。会让传输层承担业务角色，且不便测试，采用薄包装层。

### 5. Trace 扩展与导播台
- 新增 JSONB 字段 `agent_traces.runtime JSONB`（迁移 `039_agent_runtime_trace.sql`，使用 `ADD COLUMN IF NOT EXISTS`），内存 Trace 模型新增 `Runtime *RuntimeTrace`：
  ```go
  type RuntimeTrace struct {
      PromptBundle *PromptProvenance `json:"promptBundle,omitempty"`
      Context      *ContextSnapshot  `json:"context,omitempty"`
      ModelCalls   []ModelCallTrace  `json:"modelCalls,omitempty"`
      OTelTraceID  string            `json:"otelTraceId,omitempty"`
  }
  ```
- `PostgresTraceWriter.WriteTrace/UpdateTrace/Get/List` 与 `StoreMemoryTools` 同步读写；旧记录该字段为 NULL → 返回 nil，不影响现有 API。
- 导播台 `operator.html` 的“球球日志/Trace”增加只读区域展示 prompt/context/model 概要（无原始密钥；若展示块文本需按现有隐私/脱敏口径）。

### 6. 死代码清理与迁移边界
- 迁移 prompt 并确认 `internal/pipeline`/`internal/expression`/根目录 `backend/main.go` 无引用（`grep -R` + `go list` + tests）后删除；删除 `internal/pipeline` 会一并删除其内部仅测试旧 prompt 构建的测试，确认无跨包测试依赖。
- 不触摸 `backend/migrations/001–038` 文件名/内容；`039` 只新增列；已有编号重复问题在文档记录，留待独立 change。
- 不修 `poller.go`。

### 7. 结构化日志、OTel、就绪检查、优雅关闭
- 日志：引入 `internal/observability`，配置 `LOG_FORMAT=json|text`（默认 production json / dev text 可选）、`LOG_LEVEL`；提供 `slog.Logger` 字段上下文 helper；替换 `main.go` 与高频路径的 `log.Printf`；统一脱敏（key/token/Authorization/邮箱等不输出；配置打印只输出变量名/是否存在）。
- OTel：添加 `go.opentelemetry.io/otel` + `sdk/trace` + `exporters/otlp/otlptrace/otlptracehttp` + 轻量本地 exporter（stdout/JSONL 由 `QIUQIU_OTEL_STDOUT=1`/`QIUQIU_OTEL_FILE` 控制；标准 `OTEL_EXPORTER_OTLP_ENDPOINT` 存在时启用 OTLP；否则 noop）。Trace provider 在启动装配，优雅关闭时 `Shutdown(ctx)` flush。Span 规划：`qiuqiu.turn`（属性 signal_id/trace_id/match_id/decision_id/outcome）、`qiuqiu.model`（role/model/tokens/duration/error）、`qiuqiu.tts`/`qiuqiu.delivery`、`qiuqiu.ws.connection`；通过 `otel.Tracer` 在 Agent/模型网关/投递服务打点；span context 向下传递，Trace.Runtime.OTelTraceID 记录当前 trace id（可由日志输出）。
- Health/Ready：`/health` 保持现有 200 响应（可加版本/uptime 字段但兼容字段保留）；新增 `/ready`：检查已配置存储（Postgres `PingContext` 短超时）、auth/关系 store 可用性、LLM/ASR/TTS 配置存在性与熔断器状态，返回 JSON `{status:"ready|degraded|unavailable", components:{...}}`；存储不可达返回 503；可选供应商未配置在 dev 为 degraded/不阻断，生产按配置判定。无付费外部调用。
- 优雅关闭：`signal.NotifyContext(SIGINT/SIGTERM)`；`http.Server.Shutdown` 超时（config `SHUTDOWN_TIMEOUT_SECONDS` 默认 10s）；cancel cleanup/outbox/source/observation/scheduler contexts；关闭 OTel tracer、DB pools、relation/observation stores；`main` 返回退出码。
- 配置项：`COMPANION_REALIZER_MODEL`（可选）、`CONTEXT_TARGET_TOKENS`/`CONTEXT_HARD_TOKENS`、`LOG_FORMAT`/`LOG_LEVEL`、`QIUQIU_OTEL_*`、`SHUTDOWN_TIMEOUT_SECONDS`；全部只记录变量名到 `.env.example`，不含密钥。

## Risks / Trade-offs

- [大范围拆分引入行为回归] → 严格分阶段“移动不改逻辑”，每步跑全量 Go 测试 + 离线评测；对外接口不变，发现失败可单步回退。
- [Prompt 哈希变更/部署漏文件导致 realizer 失效] → 启动校验 + 内置基线 fallback + Trace 来源；不静默换内容。
- [上下文预算过紧导致信息丢失或过松超限] → 保护块与裁剪顺序固定；估算偏保守并在真实调用记录供应商 usage 以便后续校准；溢出走确定性底稿兜底。
- [模型网关改变超时/熔断行为] → 只包装不改 `llm.Client` 内部策略；单测断言相同错误/回退路径与现有测试一致。
- [OTel 依赖增加构建体积/启动失败风险] → 默认 noop/本地 exporter，仅标准 env 启用 OTLP；初始化失败记录日志不阻塞服务（生产可配置为 fail-fast）。
- [Trace runtime JSONB 体积增长] → 快照只存块摘要/哈希/token，不存完整 prompt 原文；隐私保留/删除沿用现有 Trace 清理策略。
- [删除死代码时遗漏隐藏引用] → 删除前 `grep`/`go list -deps`/全量测试验证；不改已应用迁移。
- [就绪检查误报/探测过重] → 仅做存储 Ping（短超时）与配置/熔断状态读取，不调用付费模型供应商；区分 `/health` 与 `/ready`。

## Migration Plan

- 新增 `backend/migrations/039_agent_runtime_trace.sql`：`ALTER TABLE agent_traces ADD COLUMN IF NOT EXISTS runtime JSONB;`（保持 001–038 原样）。
- 部署顺序：先发后端（兼容旧 Trace 读取与新 JSONB 列），再更新导播台静态页；旧客户端不受影响。回滚可保留新列或忽略，原 Trace 字段仍可用。
- Prompt 目录随镜像/部署包发布；缺失时自动回退内置基线，允许滚动升级。

## Open Questions

- 无阻塞问题。上下文默认 token 预算在实现后结合真实模型 usage 校准（可先按目标 2500/硬上限 4000 估算），不改变 spec 行为。
