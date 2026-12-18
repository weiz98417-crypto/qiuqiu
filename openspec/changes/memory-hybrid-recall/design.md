# Design

## Context

- 当前关系记忆定义在 `relationship.RelationshipMemory`：`taste_evidence / open_thread / shared_moment / boundary / procedure`，随 `relationship_states.state` JSONB 持久化；`selectRelationshipMemories` 只做确定性子串/ cue 匹配，`Director` 每回合最多选 2 条，写入来自确定性规则与用户明确表达。
- 现有 `shared_moment` 只在关键且强度足够的已确认比赛事件上写入；没有整场/半场摘要记忆；没有 embedding 客户端、没有 pgvector 查询代码（`001_companion_match_memory.sql` 已启用 `vector` 扩展，数据库镜像为 `pgvector/pgvector:pg16`）。
- `modelgateway` 已负责角色模型路由、usage/延迟/错误/降级账本与熔断；Trace 已有 JSONB 扩展字段（如 `context_snapshot`、`model_calls`、`voice`）与迁移 039。
- 已确认产品决策（2026-12-17 三轮 grill）：保留现有 5 类并新增 `match_episode`；JSONB 主存 + 派生索引；混合 RRF + 类型配额 + 衰减；OpenAI 兼容 `/embeddings` + 降级；本 change 只做记忆召回，用户管理入口另拆 `memory-user-control`。

## Goals / Non-Goals

**Goals:**
- 让跨比赛记忆召回具备语义/词法混合能力，并在无外部 embedding 时保持可工作、确定性。
- 新增由已确认事实驱动的 `match_episode` 情景记忆，覆盖“上次那场”“半场结束时”等回忆。
- 召回过程可解释：Trace 记录候选、分数、配额、衰减和降级原因；不改变事实链和关系阶段推进逻辑。
- 索引可重建、可回滚；旧关系状态与迁移 001–039 不受影响。

**Non-Goals:**
- 不实现用户端记忆列表/删除/清空界面与 API（由 `memory-user-control` 负责）。
- 不引入新的向量数据库/新语言运行时；只用现有 PostgreSQL + pgvector 或内存适配器。
- 不把实时比赛事实写进记忆或让向量召回影响 Match Fact Ledger；事实路径仍绕过 realizer 与自由记忆。
- 不做 LLM 自由抽取生活经历/偏好；`match_episode` 只由已确认事实与用户明确表达确定性生成。
- 不在本轮引入 ANN/HNSW 调参平台或微调模型。

## Decisions

### 1. JSONB 为主事实源，派生索引可重建
- `relationship_memories` 仍在 `relationship_states.state` JSONB 中作为唯一事实源；新增 `relationship_memory_index` 表作为派生索引，不参与关系决策的唯一写路径。
- 索引表字段（`040_relationship_memory_recall.sql`）：`memory_id`（主键）、`user_id`、`match_id`、`kind`、`content_hash`、`search_text`、`search_tokens`、`embedding vector`、`embedding_model`、`embedding_dimensions`、`indexed_at`、`created_at`、`updated_at`；按 `user_id` 建索引，`embedding` 使用无固定 typmod 的 `vector`（记忆量级小，按用户过滤后精确余弦；不强制固定维度/ANN 索引）。
- 写路径：关系状态 CAS 成功后，派生索引由同步器尽力更新（内存/PostgreSQL 都实现）；索引缺失或哈希过期时在读取/后台修复中懒重建，列表仅包含与主存 active/未过期一致的记忆。索引失败不回滚关系记忆，只记录降级证据。
- 重建命令/入口（如 `cmd/memory-index` 或 `cmd/server` 启动修复）可由主存全量重建用户索引；测试覆盖重复构建幂等、主存删除后索引清理、旧数据兼容。

### 2. `match_episode` 的阶段节点生成
- 触发点：导播/事实流出现 `halftime`、`fulltime`、`match_end` 等阶段节点，或服务端观察到当前比赛阶段结束时；同一 `matchID + phase` 幂等（同事件重试不重复写，更正/撤销会更新或置为 `revoked`）。
- 内容 payload：`matchId`、`phase`（`halftime|fulltime`）、`homeTeam`、`awayTeam`、`score`、`competition`（如有）、`keyEvents`（从已确认公开事实按事件类型/强度挑选并带 `factId/factRevision`）、`userMoments`（仅用户明确表达、已存在于现有明确偏好/未完话题或明确口头片段；不自行推断）。
- 摘要文本由确定性模板生成（如“和你看的西班牙 2-1 德国，佩德里进球，法比安助攻…”），不调用自由 realizer；`FactStatus=revoked/corrected` 的事件不进入摘要，撤销触发关联 episode 重新生成或 `revoked`。
- 写入为 `MemoryKindMatchEpisode`，默认有效期（如 90 天，配置可调）；后续回合可通过 `match_episode` 语义召回，或在用户明确提到上一场/某队比赛时通过关系 cue 加权。

### 3. Embedding provider 与降级
- `modelgateway` 增加 `embedding` 角色与配置：`EMBEDDING_BASE_URL`、`EMBEDDING_API_KEY`、`EMBEDDING_MODEL`、`EMBEDDING_TIMEOUT_MS`（默认值不依赖特定供应商；key 为空视为未配置）。OpenAI 兼容 `POST {base}/embeddings`，请求 `{model, input}`，解析 `data[0].embedding` 与 usage；沿用超时/熔断/错误分类与脱敏日志。
- 索引同步按 `content_hash` 缓存：内容未变不重复调用；对同一批记忆限制并发/批量；embedding 失败时仍写入 `search_text/search_tokens` 并保留 `embedding=NULL`，标记降级，不阻塞用户回合。
- `config` 增加召回开关与参数（建议默认）：`MEMORY_RECALL_ENABLED=true`、`MEMORY_RECALL_TOP_K=3`、`MEMORY_RECALL_MAX_PER_KIND=1`、`MEMORY_RECALL_MIN_SCORE`、`MEMORY_RECALL_RRF_K=60`、`MEMORY_RECALL_VECTOR_WEIGHT`、`MEMORY_RECALL_LEXICAL_WEIGHT`、`MEMORY_RECALL_HALF_LIFE_DAYS`、`MATCH_EPISODE_TTL_DAYS=90`。无配置时使用确定性默认；真实供应商调用只影响新 embedding，离线测试用 fake embedder。
- embedding 维度与模型名写入索引元数据，便于更换模型后按 `embedding_model` 批量重建；不同模型向量不混合参与余弦比较。

### 4. 混合召回算法与触发
- 候选硬过滤：同一 `user_id`、`Status=active`、未过期、内容非空；`boundary/procedure` 保留为关系策略块，不进入“回忆内容”候选（避免把规则当回忆展示/炫耀）；`taste_evidence/open_thread/shared_moment/match_episode` 参与召回。
- 词法：统一归一化后生成中文重叠 bigram 与拉丁词 token；按查询 token 覆盖/加权 Jaccard 得到 0..1 词法分数；与数据库 `search_tokens` 或内存字符串计算一致。
- 向量：若查询与候选均有同一模型 embedding，则 `1 - cosine_distance` 归一化到 0..1；缺失任一向量则跳过向量分支，记录 `vectorDegraded=true`。
- 融合：分别按分数排序，使用 RRF `sum(weight / (k + rank))` 合并；乘以时间衰减 `exp(-age/halfLife)`（`match_episode` 可用更慢衰减）和显式 cue 加权（如用户说“还记得/上次/那场”），再按类型配额截断到 `TOP_K`，低于阈值不注入。
- 触发：仅在用户回合的 `selectRelationshipMemories` 路径召回；`factMode != none`/锚定事实回合/确定性事实意图不注入自由记忆；`silence` 回合不召回。显式 cue 可保证 open_thread/shared_moment 兼容现有行为；结果按分数/类型/衰减排序，稳定确定性。
- 召回结果写入现有 `Decision.Memories`（realizer 记忆块格式保持自然简洁），并额外写入 `Trace.MemoryRecall`（候选、选中、类型、词法/向量分数、RRF、衰减、降级、裁剪原因），通过 `040` 新增的 `agent_traces.memory_recall JSONB` 持久化；Trace viewer 只读展示摘要，不展示原始向量/敏感文本。

### 5. 失败、兼容与隐私
- 旧 `selectRelationshipMemories` 规则仍作为无 embedding/无索引时的降级路径；确保现有关系/评测用例与 `shared_moment` 跨比赛测试不回归。
- 隐私删除/导出需要覆盖新索引表与 `memory_recall` Trace（`memory-user-control` 与 `privacy` 一起验证）：删除用户时删除其索引行；导出不包含原始 embedding 向量，仅保留记忆与召回元数据。
- 报告/日志不输出 embedding 输入原文与 key；embedding usage 记录到模型调用账本时遵循现有脱敏。

## Risks / Trade-offs

- [中文分词质量有限 / 向量供应商波动] → 用确定性 CJK bigram + 结构化 cue 保底，向量只做融合而非唯一依据；缺失自动降级并测试等价路径。
- [索引与 JSONB 不一致] → 内容哈希比对 + 懒修复 + 可重建命令；索引只读失败时直接按主存关系记忆回退，不影响写路径。
- [召回过多导致“刻意卖弄记忆”] → 阈值/类型配额/时间衰减/每回合触发限制；Trace 记录为何未注入；评测覆盖“无 cue 不强行回忆”。
- [match_episode 生成错误事实] → 只从已确认 Fact Ledger 事件与明确用户表达生成，撤销/更正触发更新或失效；不调用自由 LLM。
- [新增外部 embedding 成本/延迟] → 内容哈希缓存、超时/并发上限、缺少 key 降级、只在写/索引同步时调用，不在用户回复关键路径阻塞。
- [迁移编号与旧数据] → 只新增 `040` 递增迁移；旧数据库启动时自动建表/加列，旧记录 `memory_recall` 为空可正常读取。

## Migration Plan

- 新增 `040_relationship_memory_recall.sql`：创建 `relationship_memory_index`、索引；为 `agent_traces` 增加 `memory_recall JSONB`（兼容旧记录为空）。
- 发布顺序：先部署后端（索引表/embedding 可关闭，回退到旧召回逻辑）；再配置 `EMBEDDING_*` 并执行重建索引；客户端无需改动（`memory-user-control` 再提供管理界面）。
- 回滚：关闭 `MEMORY_RECALL_ENABLED` 即回到结构化召回；索引表可删除/重建，不影响关系主存与事实链。

## Open Questions

- 无阻塞问题。实际供应商默认模型与 `EMBEDDING_*` 默认值在实现时以可配置空值/文档示例给出，不在仓库内写任何 key；如后续要接入特定供应商，再单独评估预算。
