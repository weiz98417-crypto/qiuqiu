# memory-hybrid-recall — 关系记忆混合召回与 match_episode

## Why

球球已经有 `taste_evidence / open_thread / shared_moment / boundary / procedure` 五类关系记忆与用户级 JSONB 状态，但召回仍是确定性包含匹配或固定 cue 触发，最多只取 2 条；没有跨比赛的整场情景记忆，也没有关键词/向量混合检索与可解释的召回证据。随着关系积累，用户会觉得“球球记不住我们看过什么”，而不是越用越像老球友。

xiaozhi 验证了结构化规则 + FTS/向量混合召回的价值，但其 SQLite/VRM 与生活素材设定不能照搬。本 change 在球球现有的关系状态、上下文组装和模型网关上补齐可降级、可解释、可重建的混合记忆召回，作为 Wave 2 关系记忆升级的第一步。

## What Changes

- **新增 `match_episode` 记忆**：在半场/完场/比赛结束等阶段节点，由已确认的 Match Fact Ledger 事实和用户明确表达生成单场摘要（对阵、比分、关键事件、明确偏好片段），后续比赛可自然回忆；不引入 LLM 自由编造内容。
- **派生检索索引**：保留 `relationship_memories`（JSONB 状态内）作为唯一记忆事实源，新增可由主存重建的 `relationship_memory_index` 索引表（PostgreSQL + pgvector），支持内容哈希、中文友好分词文本与 embedding。
- **可配置 embedding 与降级**：通过 `modelgateway` 新增 `embedding` 角色，按 OpenAI 兼容 `/embeddings` 接口配置；未配置 key、超时、429/5xx 或非法响应时自动降级为结构化 + 词法召回，不阻塞回合也不影响既有离线测试与 CI。embedding 调用记录延迟/usage/错误，不记录原始敏感文本。
- **混合召回**：用户回合中按结构化硬过滤（用户隔离、active、未过期、类型与边界约束）后，融合词法分数与向量余弦分数（RRF）、类型配额、时间衰减/排序与阈值；支持显式回忆 cue 加权，避免“刻意卖弄记忆”。召回结果进入现有 `contextasm` 记忆块与 `Decision.Memories`，并保持事实意图/锚定回合不注入自由记忆。
- **Trace 与评测证据**：Trace 记录本次召回候选、最终选中、类型、分数/排名、词法/向量降级状态与裁剪原因；补充离线与 PostgreSQL 集成测试、跨比赛召回/删除/过期/降级等价性评测用例。

## Capabilities

### New Capabilities

- `memory-recall`: 关系记忆派生索引、embedding 同步与降级、`match_episode` 生成、混合 RRF 召回与上下文/Trace 证据。

### Modified Capabilities

- 无。现有 `relationship_memories` 写入语义、关系阶段/偏好与 Match Fact Ledger 不变；本 change 只新增派生索引与召回路径。

## Impact

- 后端：`internal/relationship`（记忆类型、`match_episode` 写入、检索接口与仓储）、`internal/modelgateway`（embedding 角色与 chat/embeddings 客户端适配）、`internal/companion`（contextasm 记忆块与 Trace）、新增 `internal/memoryindex` 或等价索引同步/重建模块、`cmd/server`（迁移启动/重建命令或后台同步入口）。
- 数据：新增递增迁移 `040_relationship_memory_recall.sql`（`relationship_memory_index` 表 + `agent_traces.memory_recall` JSONB）；不修改既有迁移编号与已存数据。
- 配置与文档：`EMBEDDING_*`、`MEMORY_RECALL_*` 等变量写入 `.env.example`/`docker-compose.yml`/`README`，只写变量名与默认值，不写 key。
- 评测：`evals/catalog.json` 增加记忆混合召回考点与跨比赛/降级/失效用例；`docs/evals/README.md` 补充口径。
