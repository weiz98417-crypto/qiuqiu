# Tasks

## 1. Prompt Bundle 版本化

- [ ] 1.1 盘点当前实际被调用的所有 prompt（至少 `realize.go` 内联 realizer prompt、director draft extractor 等），建立 `backend/prompts/v1.0/manifest.json` 与对应文件并计算 SHA-256/token 估算；验证：清单与代码调用点一一对应，**确保实际生效的 realizer prompt 不再内联在 Go 字符串中**，无引用的旧 prompt 不保留为误导文件。
- [x] 1.2 新增 `internal/promptbundle`：解析 manifest、路径越界检查、逐文件 SHA-256 校验、published 状态检查、内置基线 fallback，并在启动时缓存一次；验证：单测覆盖完整加载、缺文件、哈希不匹配、draft 状态、路径穿越、fallback 来源记录。
- [x] 1.3 将 bundle 版本/哈希/来源接入 Trace runtime 模型并在 realizer 调用时写入；验证：单测断言 Trace 记录 bundle 与 fallback 来源，`go test ./internal/companion ./internal/promptbundle` 通过。

## 2. Context Assembler 与 Trace 快照

- [x] 2.1 新增 `internal/contextasm`：实现命名 Block、受保护块、目标/硬上限预估、固定裁剪顺序（recent_turns → memories → 可选摘要）、确定性快照哈希与 token 估算；验证：单测覆盖全量块、边界预算、保护块不可裁、超硬上限失败、相同输入哈希稳定、空/超长内容。
- [x] 2.2 将 `Agent.realizeReply` 的 prompt 构造迁移到 `contextasm`：构造人格/表达规则、关系状态/边界/修复/调侃许可、情绪、事实锚点/主张、记忆/未完话题、近期对话、内容策略与用户输入块，并保持与现有 prompt 语义等价；验证：现有 realizer/companion 测试与 13 个离线评测全绿，新增测试断言保护块内容始终出现在发送给模型的 messages 中。
- [x] 2.3 新增迁移 `039_agent_runtime_trace.sql` 为 `agent_traces` 添加 `runtime JSONB`，扩展 `Trace`/`RuntimeTrace`/内存与 Postgres Trace 读写及列表/查询；验证：内存单测 + PostgreSQL 集成测试（有 DATABASE_URL 时）读写旧记录与新字段兼容，迁移在 038 之后成功执行。
- [ ] 2.4 更新导播台 `operator.html` Trace 视图展示 prompt bundle、上下文块摘要/token/裁剪与模型调用信息（只读、脱敏，不展示 key 或原始敏感 prompt）；验证：浏览器走查或 Playwright 断言新 Trace 显示这些字段且旧 Trace 不报错。

## 3. 模型网关与调用账本

- [ ] 3.1 新增 `internal/modelgateway` 包装 `llm.Client`：角色配置（default/realizer，缺省回落 `MIMO_MODEL`）、usage/延迟/错误/降级采集、`usageMissing` 标记，保持现有超时与熔断行为；验证：`httptest` 假 LLM 单测覆盖成功 usage、无 usage、429/5xx、超时、熔断、流式/非流式调用。
- [ ] 3.2 将 `cmd/server` 的 LLM 调用方（realizer、director draft 等）迁移到网关并把 `ModelCall` 写入 Trace runtime；验证：现有调用方测试通过，新测试断言调用记录含角色/模型/token/延迟且失败不阻塞文字回退。
- [ ] 3.3 增加角色与预算配置项（`COMPANION_REALIZER_MODEL`、`CONTEXT_TARGET_TOKENS`、`CONTEXT_HARD_TOKENS` 等）到 `config.go` 与 `.env.example`（仅变量名/默认值）；验证：`go test ./internal/config` 通过，默认值不改变现有行为。

## 4. 运行时结构拆分与死代码清理

- [ ] 4.1 将 `backend/internal/companion/agent.go` 按职责拆分为 grounding/claims/schedule/match_turn/observation/delivery_observation/realize 等文件（保持 `package companion` 与全部导出 API 不变）；验证：每一步后 `go test ./internal/companion` 通过，无函数签名/行为变化。
- [ ] 4.2 将 `backend/cmd/server/main.go` 按领域拆为 main/routes/ws/match_handlers/voice_delivery/operator_handlers/helpers 等文件（`package main`，URL/WS 协议不变）；验证：`go test ./cmd/server` 通过，构建产物可启动并响应 `/health`。
- [ ] 4.3 在确认无引用后删除 `internal/pipeline`、`internal/expression` 与根目录旧 `backend/main.go`，清理所有引用与旧 prompt 加载代码（保留 001–038 迁移原样，不修 poller）；验证：`grep`/`go list -deps` 无依赖，`go build ./...`、`go vet ./...`、`go test ./...` 全部通过。

## 5. 结构化日志、OTel、就绪检查与优雅关闭

- [ ] 5.1 新增 `internal/observability` 日志封装（slog JSON/text、级别配置、关联字段、脱敏 helper）并替换 `cmd/server` 与关键服务中的 `log.Printf`；验证：单测断言 JSON 字段与 key/token/Authorization 脱敏，`grep` 确认高频路径不再直接使用裸 `log.Printf` 打印敏感上下文。
- [ ] 5.2 接入 OpenTelemetry Go SDK（默认 noop，本地 stdout/JSONL 与标准 OTLP env 可选），在回合、模型调用、TTS/投递、WS 连接打 span 并关联业务 trace/signal/delivery 标识；验证：使用内存/测试 exporter 的单测断言 span 名称、属性与父子关系；未配置 collector 时测试与本地启动不报错；优雅关闭时 flush。
- [x] 5.3 保持 `/health` 兼容并新增 `/ready`（Postgres Ping、存储/熔断/供应商配置摘要，存储故障返回 503，无付费外部调用）；实现信号驱动的优雅关闭（HTTP Shutdown 超时、取消后台循环、关闭 store/tracer）；验证：单测/集成测试覆盖健康、就绪降级/恢复、关闭期间在途请求处理与 goroutine 退出，无泄漏警告。

## 6. 文档与集成验证

- [ ] 6.1 更新 `README.md`、`architecture/` 与 `docs/evals/README.md`（prompt bundle 目录与版本规则、上下文块/预算说明、模型网关/Trace 字段、OTel/日志/ready 环境变量用变量名表示，不写 key）；验证：文档与实现/环境变量清单一致。
- [ ] 6.2 运行全量验证：`cd backend && go test ./...`、`go vet ./...`、`go run ./cmd/evals -suite all`（13/13 保持通过）；有 PostgreSQL 时跑核心包 Postgres 集成测试与迁移 039；环境允许时跑 `node scripts/evals/run.mjs --tier offline` 或 PR 级浏览器回归；验证：全部通过并记录结果。
