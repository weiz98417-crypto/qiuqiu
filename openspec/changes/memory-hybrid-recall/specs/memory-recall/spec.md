# Spec Delta

## Purpose

让球球在保持 Match Fact Ledger 与关系主存不变的前提下，具备跨比赛的分层关系记忆、可配置 embedding 混合召回与可解释的召回证据；缺少外部 embedding 时仍能确定性工作。

## ADDED Requirements

### Requirement: Relationship memories remain authoritative in JSONB with a rebuildable derived index
系统 SHALL 继续以 `relationship_memories`（位于 `relationship_states.state` JSONB）作为关系记忆的唯一事实源，并维护可重建的派生索引 `relationship_memory_index`（PostgreSQL + pgvector）。索引 MUST 包含 `memory_id`、`user_id`、`kind`、`content_hash`、`search_text`、`search_tokens`、`embedding`、`embedding_model`、`embedding_dimensions` 与时间字段；索引缺失或过期时 MUST 可从主存重建，且索引故障 MUST NOT 回滚或阻塞关系记忆写入。删除/失效主存记忆后，其派生索引 MUST 被清理或不再参与召回。

#### Scenario: Index rebuild from relationship memory state
- **WHEN** 用户存在多条 active 关系记忆且派生索引已丢失，服务执行重建
- **THEN** 索引恢复与主存一致的 `search_text`/`search_tokens`/哈希（以及可用时的 embedding），重复重建幂等

#### Scenario: Index failure does not break relationship writes
- **WHEN** PostgreSQL 索引写入或 embedding 同步失败
- **THEN** 关系状态 CAS 与用户回复仍成功，召回自动退回主存结构化规则并记录降级原因

### Requirement: `match_episode` captures phase-boundary match memories from confirmed facts
系统 SHALL 支持 `match_episode` 记忆类型：在 `halftime`、`fulltime`、`match_end` 等比赛阶段节点，由已确认公开的 Match Fact Ledger 事件与用户明确表达生成结构化摘要（对阵、比分、关键事件、用户明确片段）。生成 MUST 为确定性/幂等（同一 `matchID+phase` 不重复写入），MUST NOT 调用自由 realizer 编造事实；已撤销/更正的事实 MUST 从摘要更新或移除，受影响记忆置为 `revoked` 或重新生成。

#### Scenario: Fulltime episode generated without LLM
- **WHEN** 一场比赛到达完场阶段且存在已确认进球/VAR 等公开事实
- **THEN** 写入一条包含对阵、最终比分和已确认关键事件的 `match_episode` 记忆，且不产生 LLM 调用记录

#### Scenario: Revoked goal removed from episode
- **WHEN** 已写入摘要的进球被 VAR 取消后比赛进入或重算阶段节点
- **THEN** 旧摘要中的该事件被移除，相关记忆更新为不含被撤销事实或标记 `revoked`

### Requirement: Embedding is configurable, accounted for, and degrades gracefully
系统 SHALL 通过 `modelgateway` 的 `embedding` 角色调用 OpenAI 兼容 `/embeddings` 接口，使用 `EMBEDDING_BASE_URL`、`EMBEDDING_API_KEY`、`EMBEDDING_MODEL`、`EMBEDDING_TIMEOUT_MS` 配置。未配置 key/模型时 MUST 禁用向量分支且不发起请求；429/5xx、超时、非法响应或熔断时 MUST 继续使用结构化 + 词法召回，记录错误/降级但不阻塞用户回合。索引同步 MUST 按内容哈希缓存避免重复调用，并记录模型/维度元数据；日志、Trace 与报告 MUST NOT 输出 API key 或 embedding 输入原文。

#### Scenario: Missing embedding configuration falls back
- **WHEN** 未配置 `EMBEDDING_API_KEY` 或 `EMBEDDING_MODEL`
- **THEN** 不发起任何 embedding 网络请求，召回仍返回结构化 + 词法结果并标记向量分支降级

#### Scenario: Provider failure does not block reply
- **WHEN** embedding 供应商返回 429/5xx 或超时
- **THEN** 该记忆仍以 `embedding=NULL` 写入索引，用户回合继续且 Trace 记录降级原因

### Requirement: User turns use hybrid RRF recall with deterministic fallback
对允许自由回忆的用户回合，系统 SHALL 在用户隔离、`active`、未过期和类型约束下召回 `taste_evidence / open_thread / shared_moment / match_episode`（`boundary/procedure` 保持策略块不进入回忆候选），对词法分数（中文 bigram + 拉丁词）与向量分数使用 RRF 融合，再结合类型配额、时间衰减、显式回忆 cue 加权和阈值裁剪注入 `contextasm` 记忆块与 `Decision.Memories`。事实模式非 `none`、锚定事实回合、确定性事实意图与沉默回合 MUST NOT 注入自由语义记忆。无 embedding/无索引时 MUST 与确定性结构化召回等价，且相同输入产生相同选择。

#### Scenario: Cross-match preference recalled semantically
- **WHEN** 用户在新比赛提到与历史偏好相关的球员或习惯，且词法/向量分数超过阈值
- **THEN** 召回对应 `taste_evidence`/`shared_moment` 进入上下文，并在 Trace 中记录分数、排名与选中原因

#### Scenario: Factual anchored turn skips semantic memories
- **WHEN** 回合属于比分/事件/球员事实路径或带有 `RequiredAnchors`
- **THEN** 不执行语义记忆注入，事实回复仍由确定性链路生成

#### Scenario: Deterministic fallback without embeddings
- **WHEN** 向量服务不可用或索引未建立
- **THEN** 词法 + 结构化规则产生稳定召回结果，不改变上下文安全边界

### Requirement: Memory recall is observable and privacy-safe
每次召回 SHALL 在 Trace 中记录 `memoryRecall`：候选/选中记忆 ID 与类型、词法/向量/RRF/衰减分数、降级标记、配额或阈值导致的裁剪原因。Trace 持久化 MUST 向后兼容旧记录（字段缺失不报错），导播台展示脱敏摘要；隐私导出/删除 MUST 覆盖新索引与召回元数据，删除用户时 MUST 清理其 `relationship_memory_index` 行，导出 MUST NOT 包含原始 embedding 向量或供应商密钥。

#### Scenario: Trace explains why memory was injected
- **WHEN** 一次用户回合召回了 `open_thread` 与 `match_episode`
- **THEN** Trace 的 `memoryRecall` 包含类型、排名、分数与选择原因，导播台可只读查看且不显示向量或密钥

#### Scenario: Privacy deletion removes derived index
- **WHEN** 用户请求并执行隐私删除
- **THEN** `relationship_memory_index` 中该用户的记录被清除，后续召回不再返回其任何记忆
