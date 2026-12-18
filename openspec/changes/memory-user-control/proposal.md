# memory-user-control — 用户记忆查看、删除与清空

## Why

球球当前的关系记忆只能通过隐私导出接口整体导出，用户端没有任何查看或删除单个记忆的入口；即使 `memory-hybrid-recall` 让召回更聪明，用户也无法确认“球球记住了什么”或忘掉不想被记住的内容，容易产生被窥探感，也不符合可控数字球友的边界。

本 change 在 `memory-hybrid-recall` 的 JSONB 主存 + 派生索引上补齐用户可控的记忆管理：设置页列表、单条删除、清空全部、鉴权 API/WS、硬移除内容 + 脱敏审计、隐私导出/删除覆盖。

## What Changes

- **鉴权记忆 API/WS**：会话鉴权的 `GET /api/me/memories` 返回当前用户记忆列表（按类型分组、脱敏/用户友好摘要、创建时间、最近使用时间、来源大类）；`DELETE /api/me/memories/{id}` 删除单条；`DELETE /api/me/memories` 清空全部；现有 WebSocket 支持 `memory_control`（list/delete/clear）请求与确认结果，供在线客户端使用。
- **硬删除语义**：删除/清空立即从 `relationship_states.state` JSONB 的 `relationship_memories` 移除内容并删除/失效对应派生索引行，清空时同时清理由记忆派生的边界/修复规则与 `pendingDecisionIds` 引用；仅在交互账本记录脱敏审计事件（动作、记忆 ID 哈希、类型、来源、时间，不含记忆正文），不保留可恢复的原文。
- **用户设置页**：新增「球球记住的事」入口/页面，按“偏好、未完话题、共同瞬间、比赛回忆、相处规则”分组展示，支持单条删除（二次确认）、清空全部（输入/二次确认）、加载/空态/失败重试；不提供编辑正文。
- **隐私与审计**：更新隐私导出（包含记忆列表且不包含原始向量/密钥）和删除（清理新索引表与审计中的用户关联）；导播台 Trace/审计可只读查看脱敏的记忆删除事件。
- **测试与文档**：补充 Go API/内存/PG/隐私测试、Flutter service/widget 测试与 Playwright 走查；更新 README、隐私/评测文档与 `evals` 回归用例。

## Capabilities

### New Capabilities

- `memory-control`: 用户记忆的鉴权查询、单条删除、清空全部、派生索引清理、脱敏审计和设置页管理体验。

### Modified Capabilities

- 复用并扩展 `memory-recall` 的索引清理接口与隐私导出/删除查询；不改变关系阶段、话痨偏好和 Match Fact Ledger。

## Impact

- 后端：`cmd/server`（`/api/me/memories*`、WS `memory_control`）、`internal/relationship`（按用户/ID 移除记忆、清理边界/修复规则与索引、CAS）、`internal/privacy`（导出/删除覆盖 `relationship_memory_index` 与记忆）、`internal/interaction`（新增 `memory_control` 审计事件类型或复用已有 kind）。
- 客户端：`client/lib/services/session_service.dart` 或新增记忆管理服务、`settings_screen.dart`/设置页入口、可能的 `match_session_controller.dart` WS 事件处理；仅使用现有 HTTP/WebSocket 栈，不新增依赖。
- 数据库：迁移 040（由 `memory-hybrid-recall` 提供）需覆盖索引与 `memory_recall`；本 change 如需记录审计事件不新增或仅新增递增迁移（不修改既有迁移编号）。
- 测试/文档：Go、Flutter、Playwright、隐私/导出脚本与 README/docs 更新；真实 key 不写入任何记录。
