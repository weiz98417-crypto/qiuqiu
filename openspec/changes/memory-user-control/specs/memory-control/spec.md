# Spec Delta

## Purpose

让用户能够查看、删除和清空球球为其保存的关系记忆，并确保删除立即影响召回、隐私导出与审计，同时不破坏关系偏好、事实链和现有鉴权/隐私边界。

## ADDED Requirements

### Requirement: Authenticated memory listing is user-friendly and isolated
系统 SHALL 提供会话鉴权的 `GET /api/me/memories`，返回当前用户的记忆列表（按类型分组，含用户友好 `kindLabel`、摘要文本、创建/最近使用时间、来源大类）与总数；MUST NOT 返回其他用户数据、原始 embedding 向量、内部 prompt 或敏感 Trace。WebSocket `memory_control` 的 `list` 动作 MUST 返回与 REST 等价的结果。所有查询按当前会话用户强隔离。

#### Scenario: List grouped memories
- **WHEN** 已登录用户请求自己的记忆列表
- **THEN** 返回按偏好/未完话题/共同瞬间/比赛回忆/相处规则归类的摘要与时间，不包含内部 ID 以外的敏感字段或他人记忆

#### Scenario: Unauthenticated or cross-user access rejected
- **WHEN** 请求缺少有效会话或尝试访问他人记忆 ID
- **THEN** 鉴权失败返回 401，跨用户删除返回 404 且不泄露该 ID 是否存在

### Requirement: Single memory deletion and clear-all are hard removals with redacted audit
系统 SHALL 提供 `DELETE /api/me/memories/{id}` 与 `DELETE /api/me/memories`（清空全部；缺少显式确认 MUST 返回 400），并在 WebSocket 提供等价的 `memory_control` `delete`/`clear`。删除单条 MUST 立即从 `relationship_states.state` JSONB 移除该记忆及关联的边界/修复规则与 `pendingDecisionIds` 引用；清空 MUST 移除当前用户全部关系记忆（含 `match_episode`）但保留关系阶段、话痨等偏好与比赛事实。两者 MUST 同步删除/失效 `relationship_memory_index` 中对应行，并写入脱敏 `memory_control` 审计事件（仅动作、脱敏 ID/类型、来源与时间，不含记忆正文或摘要）。后续召回 MUST NOT 再使用被删除内容。

#### Scenario: Delete single memory removes recall and index
- **WHEN** 用户删除某条 `taste_evidence` 或 `match_episode` 记忆
- **THEN** 响应确认删除，JSONB 与派生索引均无该记忆，下一次同主题召回不再返回它

#### Scenario: Clear all preserves preferences
- **WHEN** 用户确认清空全部记忆
- **THEN** 所有关系记忆（含边界/修复规则、`match_episode`）与索引被清空，话痨档位/关系阶段/比赛事实保持不变

#### Scenario: Audit is redacted
- **WHEN** 单条删除或清空完成
- **THEN** 交互审计记录动作、类型/脱敏 ID 与时间，但任何日志/审计/响应都不包含被删除记忆的原文、向量或密钥

### Requirement: Memory control is consistent across REST and WebSocket
REST 与 WebSocket 入口 SHALL 共用同一记忆控制应用服务与鉴权规则，返回一致的成功/拒绝语义；重复删除、不存在 ID、非法 action 或缺少待确认参数 MUST 被明确拒绝/幂等处理，并发回合使用现有 CAS/版本机制避免丢失其他记忆写入。删除/清空后同一用户在线的其他客户端与后续请求 MUST 看到最新状态（或在下一次刷新时得到一致结果）。

#### Scenario: WS delete matches REST behavior
- **WHEN** 在线客户端通过 WebSocket 删除一条记忆并随后请求列表
- **THEN** 返回与 REST 相同的删除成功结果且列表不再包含该记忆

#### Scenario: Concurrent turn does not resurrect memory
- **WHEN** 删除请求与用户新回合写入并发发生
- **THEN** CAS 重试保证被删除记忆不被旧状态复活，其他新写入记忆保留

### Requirement: Settings UI exposes memory management without internal concepts
客户端设置页 SHALL 提供「球球记住的事」入口/页面，按用户友好类别展示记忆，支持单条删除确认、清空全部显式确认、加载/空态/失败重试；MUST NOT 展示 Trace、模型、向量、内部 prompt 或原始 ID 等内部概念；不提供正文编辑。删除/清空成功后 MUST 刷新列表与相关状态。

#### Scenario: Delete from settings with confirmation
- **WHEN** 用户在设置页点击某条记忆删除并确认
- **THEN** 调用鉴权删除接口，成功后该条从列表消失；取消确认时不发送请求

#### Scenario: Empty and error states remain usable
- **WHEN** 记忆列表为空或请求失败
- **THEN** 显示友好空态或错误提示与重试按钮，页面其他设置与返回导航仍可用

### Requirement: Privacy export and deletion cover memory control data
隐私导出 SHALL 包含用户当前剩余的 relationship memories（含 `match_episode`）与召回摘要元数据但 MUST NOT 包含原始 embedding 向量或供应商密钥；隐私删除 MUST 清除 `relationship_memory_index` 中该用户的行及相关记忆/审计，删除进行中的记忆控制请求 MUST 遵守现有隐私锁/墓碑语义。

#### Scenario: Export after deletion excludes forgotten memory
- **WHEN** 用户删除一条记忆后执行隐私导出
- **THEN** 导出中不再出现该记忆内容，且不包含向量数据或任何 API key

#### Scenario: Privacy deletion clears derived index
- **WHEN** 用户请求并执行隐私删除
- **THEN** 该用户的关系记忆、`relationship_memory_index` 行与召回索引均被清理，后续请求返回删除语义且无法再召回任何记忆
