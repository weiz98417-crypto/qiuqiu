# Tasks

## 1. 记忆模型与 `match_episode`

- [x] 1.1 在 `relationship` 增加 `MemoryKindMatchEpisode` 与 payload/Schema（`matchId`、`phase`、`teams`、`score`、`keyEvents`、`userMoments`、`summary`、`factRevision`），补归一化/过期/撤销逻辑；验证：内存单测覆盖正常写入、同 `matchID+phase` 幂等、Fact 更正/撤销后更新或 `revoked`、过期过滤。
- [x] 1.2 在比赛阶段节点（`halftime/fulltime/match_end`）接入确定性 `match_episode` 生成：只使用已确认公开 Fact Ledger 事件与用户明确表达，摘要模板不编造未提供事实；验证：Go 集成测试断言半场/完场事件生成摘要、无需 LLM 调用、撤销进球从摘要移除、用户删除接口（由 user-control 变更提供）能命中该记忆。

## 2. 派生索引与同步

- [x] 2.1 新增迁移 `040_relationship_memory_recall.sql`：创建 `relationship_memory_index`（`memory_id` 主键、`user_id/match_id/kind/content_hash/search_text/search_tokens/embedding vector/embedding_model/embedding_dimensions/indexed_at/updated_at`）、必要索引，并给 `agent_traces` 增加 `memory_recall JSONB`；验证：PostgreSQL 集成测试在 001–039 后成功应用，旧记录可读，重复执行/关闭召回开关无影响。
- [x] 2.2 实现 `internal/memoryindex`（或等价模块）同步服务：从关系状态主存计算 `content_hash`、生成中文 bigram + 拉丁词 token 的 `search_tokens`，在内存/PostgreSQL 仓储提供 upsert、按哈希跳过、删除清理、按用户修复与全量重建；索引失败不回滚关系写入；验证：内存与 PG 测试覆盖新增/更新/删除/重复幂等/重建、主存与索引一致。
- [x] 2.3 接入关系写入路径的尽力同步（或启动/读取懒修复），保证新增 `shared_moment/match_episode/taste/open_thread` 等活跃记忆可被检索，`boundary/procedure` 不作为回忆候选；验证：`companion`/`relationship` 测试断言写后索引存在、删除后无候选、无索引时仍走旧规则。

## 3. Embedding 角色与降级

- [x] 3.1 扩展 `modelgateway` 增加 `embedding` 角色/OpenAI 兼容 `/embeddings` 客户端与配置（`EMBEDDING_BASE_URL/API_KEY/MODEL/TIMEOUT_MS`），记录延迟/usage/错误/降级且不输出原文与密钥；验证：`httptest` 单测覆盖正常向量、缺失 key 禁用、429/5xx、超时、非法响应、熔断、批处理限制。
- [x] 3.2 将 embedding 同步到索引：内容哈希缓存、同模型去重、并发上限、失败写入 `embedding=NULL` 并标记降级；更换模型时按 `embedding_model` 重建；验证：fake embedder 测试断言缓存命中不重复调用、失败后召回仍工作、模型切换重算。
- [x] 3.3 增加 `MEMORY_RECALL_*`/`MATCH_EPISODE_TTL_DAYS` 配置及 `.env.example`/docker-compose/README 变量文档（无 key）；验证：`go test ./internal/config` 覆盖默认值与覆盖值，默认关闭外部调用仍可运行。

## 4. 混合召回与 Trace

- [x] 4.1 实现词法打分（中文 bigram/拉丁词 token、覆盖/Jaccard、确定性）与向量余弦/RRF 融合、类型配额、时间衰减、显式 cue 加权和阈值裁剪；召回仅覆盖 `taste_evidence/open_thread/shared_moment/match_episode`，保持 `Decision.Memories` 数量与自然文本格式；验证：表驱动单测覆盖仅词法、仅向量、混合、空查询、过期/撤销/跨用户隔离、RRF 排名、配额/阈值、无 cue 不强行回忆、显式“还记得/那场”加权，同输入确定性。
- [x] 4.2 将召回接入用户回合的 `selectRelationshipMemories`/`Director` 路径与 `contextasm` 记忆块：事实模式非 none/锚定/事实意图不注入自由记忆，沉默回合不召回；保持 `normal` 与现有行为兼容；验证：`go test ./internal/companion ./internal/relationship` 与离线评测全部通过，新增测试断言“锚点/事实回合绝不注入语义记忆”。
- [x] 4.3 在 Trace 增加 `MemoryRecall`（候选/选中/类型/词法/向量/RRF/衰减/降级/裁剪）并持久化/查询/导播台只读展示（脱敏摘要，不展示向量与原文）；验证：内存单测 + 导播台/Playwright 或页面断言新字段展示，旧 Trace `memoryRecall` 缺失不报错。
- [x] 4.4 扩展评测：在 `evals/catalog.json` 增加 `memory.hybrid-recall`（含降级）考点与跨比赛偏好/未完话题/`match_episode`/撤销/无索引降级用例；验证：`go run ./cmd/evals -suite all -gate full` 全通过，报告包含新考点覆盖。

## 5. 文档与集成验证

- [x] 5.1 更新 `README.md`、`docs/evals/README.md` 与相关记忆/隐私文档，说明 JSONB 主存 + 可重建索引、`match_episode` 阶段摘要、embedding 配置/降级、Trace 字段与召回口径；验证：文档变量名/默认值与 config 一致且不含任何密钥。
- [x] 5.2 运行 `cd backend && go test ./...`（含 `DATABASE_URL` PostgreSQL 子集）、`go vet ./...`、`go run ./cmd/evals -suite all -gate full`、`node scripts/evals/run.mjs --tier offline`；验证：全部通过并确认新增迁移 040、索引重建、降级与旧评测无回归。
