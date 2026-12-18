# Design

## Context

- 关系记忆保存在 `relationship_states.state` JSONB 的 `Memories` 中（含 `taste_evidence/open_thread/shared_moment/boundary/procedure`，`memory-hybrid-recall` 增加 `match_episode`），已有 `relationship.PostgresRepository` 的 CAS 写路径、`privacy` 导出/删除服务与 `interaction` 追加式账本。
- 现有隐私导出只按整体返回；用户设置页目前只有昵称/主队/声音/话痨等偏好，没有记忆管理入口；`/api/me/` 路由由 `privacy_api.go` 承载会话鉴权。
- 已确认产品决策（2026-12-17 grill）：用户端设置页提供记忆列表 + 单条删除 + 清空全部；采用硬移除 + 脱敏审计；编辑正文不做；本 change 与 `memory-hybrid-recall` 拆为两个独立 change，按先召回后控制落地。

## Goals / Non-Goals

**Goals:**
- 用户能随时看到“球球记住了什么”，并能立即单条删除或清空全部；删除后召回、隐私导出与后续对话都不能再使用旧内容。
- 记忆删除走现有 CAS/仓储与鉴权边界，跨用户不可见/不可删；操作可审计但审计不保存可恢复正文。
- 客户端体验自然、符合 Product 反参考（不出现 Trace/向量/内部 ID 等术语），失败可重试。

**Non-Goals:**
- 不提供编辑记忆正文、添加自定义记忆、导入/导出记忆文件或跨设备同步。
- 不提供记忆召回开关（全局关闭召回另由配置控制，不在本 UI 范围）。
- 不改变关系阶段、话痨偏好、事实账本或投递账本语义；清空记忆不清空这些状态。
- 不新增 Flutter 第三方依赖；不引入新数据库产品。

## Decisions

### 1. REST API 与 WS 协议
- REST（复用 `handlePrivacyAPI` 的会话鉴权/用户隔离模式）：
  - `GET /api/me/memories` → `{ memories: [{ id, kind, kindLabel, summary, createdAt, lastUsedAt, source }], total, updatedAt }`；`summary` 为用户可读文本（偏好/未完话题/共同瞬间/`match_episode` 摘要等），不返回 embedding/内部提示词/其他用户信息；`boundary/procedure` 以“相处规则”标签展示但只给规则摘要。
  - `DELETE /api/me/memories/{id}` → `200 {deleted:true, id}`；不存在或不属于当前用户返回 `404`（不泄露他人记忆是否存在）；重复删除幂等返回 `404` 或已删除语义需测试固定（建议重复返回 `200 {deleted:false}` 仅当审计/状态可判定，否则统一 `404`，实现时统一为 `404`）。
  - `DELETE /api/me/memories`（可带 `?confirm=true` 或 JSON body `{confirm:true}`；缺确认返回 `400`）→ `200 {deletedCount}`；只清理当前用户。
- WS 可选适配：现有连接支持 `{"type":"memory_control","action":"list|delete|clear","memoryId":"..."}`，回 `{"type":"memory_control_result","action":...,"ok":true,...}`；鉴权身份来自连接会话/identify 用户；action 不合法/跨用户返回同 REST 语义。REST 与 WS 共享同一应用服务实现，不允许两条逻辑漂移。

### 2. 硬移除与状态一致性
- 删除单个记忆：
  - 在同一 CAS/事务中从 `state.Relationship`/`state.Memories` 移除该 `RelationshipMemory`（按 `ID + UserID` 匹配）；同时移除引用该记忆的 `PendingDecisionIDs` 与选中的 pending 记录（如该 open thread 正在 pending），并清理与该记忆对应的 `UserBoundary`（`source signal` 或 scope/rule 匹配）或修复程序规则（procedure category）——保证“删掉规则就不会再用它”。
  - `state.Relationship.Version++`、`state.Match.Version++` 与普通 CAS 一致；并发删除/新回合通过现有重试/冲突处理，不丢新写入的其他记忆。
  - 派生索引 `relationship_memory_index` 按 `memory_id` 立即删除；若索引删除失败，下次召回/索引修复以主存为准过滤，且任务记录可重试/后台补偿。
- 清空全部（确认后）：
  - 清空当前用户主存的全部分类 `relationship_memories`（含 boundary/procedure 规则及关联 pending 引用）；保留 `RelationshipPreferences`（话痨/昵称等）、关系阶段/修复状态中的非记忆字段与比赛事实。
  - 删除该用户 `relationship_memory_index` 全部行；`match_episode` 一起清除。
- 记录脱敏审计事件：复用 `interaction.Event`（新增 `KindMemoryControl` 或扩展校验允许的 kind），写入 `UserID/MatchID(可空或最近比赛)/Source="memory_control"`、`DeliveryReason=action`、`FactIDs` 放被删除记忆 ID 的哈希或非敏感 ID，不放记忆正文/摘要；若隐私删除触发，按现有用户级删除规则一并清除。

### 3. 隐私导出与删除
- `privacy.Export` 继续通过既有 `RelationshipMemories` 导出记忆（含 `match_episode` payload），并补充返回索引元数据（不含原始向量文本/key）与 `memoryRecall` Trace 摘要；`RelationshipStates` 中删除后的记忆不再出现。
- `privacy.ProcessDeletion` 增加清理 `relationship_memory_index WHERE user_id=$1`（由 `040` 创建）；删除 `relationship_states` 时保留现有逻辑；增加集成测试从导出包含记忆 → 删除 → 导出不含该记忆/索引查询为空。
- API 与现有 `/api/me/` 路由共用会话鉴权、CORS、隐私删除锁/墓碑检查（删除进行中时返回既有隐私错误语义）。

### 4. 客户端设置页
- 在 `settings_screen.dart` 增加「球球记住的事」区块/子页面，进入时请求列表；分组映射：偏好→“你的偏好”、未完话题→“聊到一半的事”、共同瞬间→“一起记住的瞬间”、`match_episode`→“一起看过的比赛”、相处规则→“相处约定”。
- 每条显示摘要与时间；左滑/按钮删除触发确认对话框；顶部提供“清空全部”二次确认；空态文案“球球还没记住什么，一起看场球吧”，失败显示重试；删除/清空成功后刷新本地列表与偏好无关状态。
- 通过 `session_service`/新 `memory_service.dart` 调用 REST（带现有 Bearer token）；单元/Widget 测试覆盖加载/空态/错误重试/单条删除确认与取消/清空确认/跨用户隔离响应；Playwright 走查 Web 设置页。

### 5. 审计展示与评测
- 导播台 Trace/审计页只读展示 `memory_control` 事件摘要（action/数量/脱敏 ID），不展示记忆正文。
- 评测：新增 `regression.memory-user-control`（或对应 `memory-control` 考点）覆盖删除后不再召回、清空后不残留、隐私导出/删除、跨用户拒绝；Go/PG/Flutter/Playwright 测试。

## Risks / Trade-offs

- [删除后召回与索引短暂不一致] → 主存为权威并在召回时过滤 active/存在性；索引删除失败重试/重建兜底。
- [删除边界/程序性规则导致行为变化] → 视为用户明确遗忘，同步清理对应规则并写审计；测试确认删除后立即不再触发该边界/修复话术。
- [用户误删/清空] → UI 二次确认 + 清空需显式确认；服务端硬删除无法恢复（产品决定），文案明确“删除后无法恢复”。
- [API 泄露内部记忆结构] → 响应只返回用户友好摘要/分类/时间，不返回 payload 原文、embedding、Trace 或他人数据；统一 404 防枚举。
- [WS 与 REST 双入口不一致] → 共享同一应用服务方法并测试两条入口相同结果。

## Migration Plan

- 依赖 `memory-hybrid-recall` 的 `040_relationship_memory_recall.sql`（索引表与 `memory_recall` Trace 列）；本 change 若需新增审计事件约束/索引不修改既有迁移，只新增递增编号（如有）。
- 发布顺序：先发布 `memory-hybrid-recall` 与后端管理 API，再发布客户端设置页；旧客户端无需变更即可继续运行。
- 回滚：关闭/回退客户端设置页不影响后端；API 可保留兼容。数据删除不可逆，测试与确认文案先验证。

## Open Questions

- 无阻塞问题。`DELETE` 重复删除返回码与 WS `memory_control` 是否 expose list 可在实现时按现有 API 风格统一，但不得改变硬删除与脱敏审计要求。
