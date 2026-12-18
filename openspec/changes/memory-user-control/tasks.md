# Tasks

## 1. 记忆应用服务与删除语义

- [x] 1.1 在 `relationship`/应用层增加按用户列出、按 ID 删除、清空全部记忆的 CAS 服务：单条删除移除 JSONB 记忆、对应边界/修复规则与 pending 引用；清空保留关系阶段/话痨等偏好并清理全部关系记忆；所有操作按 `userID` 强隔离且幂等，`Version` 正常递增；验证：内存单测覆盖单条删除、并发回合 CAS 重试、重复删除、跨用户不可删、清空后偏好/阶段保留、删除边界规则后不再触发。
- [x] 1.2 删除/清空时同步清理 `relationship_memory_index`（失败进入修复/补偿路径并记录降级），并写脱敏 `memory_control` 审计事件（仅 action/memoryId 哈希或非敏感 ID/kind/source/时间，不含正文）；验证：内存与 PostgreSQL 集成测试断言索引为空、召回不再命中、审计无正文。
- [x] 1.3 隐私导出/删除覆盖记忆控制：导出包含剩余记忆（含 `match_episode`）与 `memoryRecall` 摘要且不含原始向量/key；`privacy.ProcessDeletion` 清理 `relationship_memory_index` 并删除用户关联数据；验证：PG 隐私集成测试覆盖导出→删除→索引为空/导出无数据，删除中 API 返回既有隐私语义。

## 2. API 与 WebSocket 协议

- [x] 2.1 在 `/api/me/` 实现鉴权 REST：`GET /api/me/memories`（分组/用户友好摘要/时间，不泄露内部 payload/向量/他人数据）、`DELETE /api/me/memories/{id}`、`DELETE /api/me/memories`（需确认，缺少确认返回 400）；重复删除/不存在/跨用户统一 404；验证：`cmd/server` API 测试覆盖会话鉴权、列表分组、删除、清空确认、跨用户、非法/重复 ID 与隐私锁。
- [x] 2.2 扩展现有 WebSocket 处理 `memory_control`（list/delete/clear）与 `memory_control_result`，与 REST 共用应用服务，鉴权来自连接身份；无效 action/跨用户返回一致错误语义；验证：Go WS 集成测试覆盖同连接删除/清空后列表变化与下一回合不再召回。

## 3. 客户端设置页与记忆服务

- [x] 3.1 新增客户端记忆服务（复用现有 session/Bearer HTTP 栈）与 `settings_screen.dart`「球球记住的事」区块/子页面：按类别（偏好/未完话题/共同瞬间/比赛回忆/相处规则）展示摘要与时间，加载/空态/错误重试、单条删除二次确认、清空全部显式确认，成功后刷新列表；不提供编辑；验证：Dart 单元/Widget 测试覆盖加载/空/错/删除确认与取消/清空确认/刷新，`flutter test` 全通过。
- [x] 3.2 保持 `match_session_controller.dart`/WebSocket 已有协议兼容并支持 `memory_control_result` 更新（如在线删除后刷新设置）；Playwright 走查 Web 设置页列表与删除/清空流程（使用 fake/本地后端），验证无内部术语/Trace/ID 暴露给用户。

## 4. 导播台、文档与评测

- [x] 4.1 导播台 Trace/审计只读展示脱敏 `memory_control` 事件（action/kind/时间/数量）；验证：页面/Playwright 或调试页断言展示且不泄露记忆正文。
- [x] 4.2 新增评测用例与 catalog 考点 `memory.user-control`（或关联现有考点）：单条删除后不召回、清空后无残留、跨用户拒绝、隐私导出/删除；`docs/evals/README.md`/`README.md` 补充用户记忆控制口径；验证：`go run ./cmd/evals -suite all -gate full` 全通过并报告覆盖。
- [x] 4.3 文档更新：`README.md` 用户设置说明、隐私说明（记忆列表/删除/清空不可恢复、导出范围）、API/WS 消息示例（变量名不含 key）；验证：文档与实际路由/字段逐项对照。
- [x] 4.4 集成验证：`cd backend && go test ./...`（含 `DATABASE_URL` PG 子集）、`go vet ./...`、`flutter analyze lib test`、`flutter test`、`node scripts/evals/run.mjs --tier offline` 与 PR 级浏览器回归；验证：全部通过并记录隐私/删除/控制端到端证据。
