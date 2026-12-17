# Tasks

## 1. 偏好模型与持久化

- [x] 1.1 在 `backend/internal/relationship/types.go` 的 `RelationshipPreferences` 增加 `Talkativeness` 字段，在 `policy.go` 归一化中把空值设为 `normal`，并加校验辅助函数只接受 `quiet|normal|active`；验证：新增单元测试覆盖默认值、合法三档、非法值保持当前值，`go test ./internal/relationship` 通过。
- [ ] 1.2 为 Director 增加偏好更新入口（幂等 Signal 或方法）并走现有 CAS/仓储保存；验证：内存仓储测试与 PostgreSQL 集成测试（设置 DATABASE_URL 时）证明同用户跨比赛、重连、重启后仍读取到该档位。
- [ ] 1.3 确认隐私导出/删除覆盖关系偏好；验证：补充 `privacy` 集成测试断言导出 JSON 含 `talkativeness`、删除后关系偏好不保留旧值。

## 2. 主动与自动发言调制

- [x] 2.1 在 `relationship/policy.go` 实现档位策略：`quiet` 非关键自动事件返回 `ActSilence` 并记录 `talkativeness_quiet`；`normal` 与现有行为等价；`active` 有效冷却为 `max(8s, base/2)`；保持用户边界、修复、安静请求、事实刷新限制不变；验证：表驱动单测覆盖三档、冷却边界（90s→45s、0/负数回落默认值、低于 8s 取 8s）及关键事件不受影响。
- [x] 2.2 在 `relationship.MatchSignal`、`companion.MatchEventRequest`、`main.go` 事件分发链路传入 `Manual` 标记（来自 `proactive=manual` 标签），确保 `quiet` 不吞手动台词，导播 `paused` 与事件白名单仍优先；验证：现有 `evals/cases/regression/manual-proactive-line.json` 通过，新增安静档位下手动台词保留测试与 `active` 无法越过 `paused`/白名单的测试。
- [ ] 2.3 让 `Trace`/`RelationshipDecision` 暴露生效档位及静音/调制原因码，并在导播 Trace 查看器展示；验证：Go 测试断言 Trace 字段，浏览器/手工走查可在球球日志看到原因。

## 3. 控制命令与 WebSocket 协议

- [x] 3.1 扩展控制命令分类与处理：下调一档、上调一档、直接设定档位的短语集合与边界反例（如“安静看球”不误触）；通过 Director 持久化后返回反映结果档位的确定性确认语，且不调用 realizer；验证：`go test ./internal/companion` 覆盖所有转移与反例，Trace 记录原因。
- [ ] 3.2 在 `cmd/server/main.go` 增加 WebSocket `set_preferences` 处理与 `preferences` 回包（无效值不覆盖并返回当前值）；在 `user_speech` 路径读取兼容字段 `talkativeness` 并在规划回合前应用；验证：新增 `cmd/server` WebSocket 测试覆盖连接后设置、设置立即生效、非法值、旧字段兼容与无效 scope 拒绝。
- [ ] 3.3 服务端在语音/文本控制命令改变档位后主动发送 `preferences`；验证：集成测试断言客户端在同连接收到更新帧且包含正确档位与来源。

## 4. 客户端同步与显示

- [ ] 4.1 在 `client/lib/screens/match_screen.dart` 连接成功与设置保存后发送 `set_preferences`，记录最近发送值防止回环；处理服务端 `preferences` 消息更新 `_profile`、调用 `PreferencesService.save` 并刷新设置界面；验证：Dart 单测/Widget 测试覆盖设置保存立即发送、收到 `preferences` 更新状态且不回发循环、断线重连后同步。
- [ ] 4.2 兼容旧 `user_speech` 的 `talkativeness` 字段保留发送（滚动升级期间不破坏旧后端）；验证：现有客户端测试与 `dart analyze lib test` 通过。
- [ ] 4.3 设置页文案与实际三档行为一致，语音命令后重新打开设置页能看到更新后的选中档位；验证：Flutter Widget 测试或手工走查记录，`flutter test` 通过。

## 5. 文档、评测与集成验收

- [x] 5.1 更新 `README.md` 的话痨调节章节为实际三档语义与语音控制说明，删除 0–10 级过期描述；在 `docs/evals/README.md` 补充档位相关评测口径；验证：文档描述与新增测试场景逐条对应。
- [ ] 5.2 新增少量离线/回归用例覆盖：`quiet` 普通事件沉默、`quiet` 关键事件仍播、`active` 冷却缩短、语音“少说点/多说说”、旧字段兼容；验证：`go run ./cmd/evals -suite all` 全通过且新用例在报告中。
- [ ] 5.3 运行集成验证：`cd backend && go test ./...`、`node scripts/evals/run.mjs --tier offline`（环境允许时加跑 PR 级浏览器回归），确认所有既有 13 个离线用例与新增用例通过、无回归。
