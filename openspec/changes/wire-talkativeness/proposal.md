# wire-talkativeness — 让话痨三档真正生效

## Why

球球客户端已有 `quiet / normal / active` 三档“话痨程度”设置，并会在 `user_speech` 中携带 `talkativeness`，但后端 Go 代码完全没有读取该字段：`companion.MessageRequest` 没有对应字段，`relationship/policy.go` 的主动冷却与过滤也不消费它。README 还保留着未实现的 0–10 级描述，语音说“少说点”只返回一句固定回复，不会改变后续说话频率。用户可感知的设置与实际行为不一致，这是当前最明显的半成品功能。

## What Changes

- 将 `quiet / normal / active` 作为用户级关系偏好持久化（跨比赛生效，默认 `normal`），非法值不改变当前偏好。
- 由 `relationship.Director` 统一调制自动比赛反应与主动回合：
  - `quiet`：只保留关键比赛事件播报、对用户的直接回复和导播手动指定台词；普通自动比赛反应与无依据的主动回合改为 `Chosen Silence`，并记录原因。
  - `normal`：保持当前行为。
  - `active`：普通比赛事件继续受导播自动化策略约束，但有效冷却缩短（基础冷却的一半，最低 8 秒），在允许的事件白名单内更积极参与。
  - 任何档位都不得越过导播 `automation.paused`、事件类型白名单、用户边界/修复/安静请求、事实刷新限制或修改比赛事实。
- 支持语音/文本控制命令：下调一档、上调一档、直接指定档位；返回反映实际档位的确定性确认语，并持久化生效。
- 补齐双端同步：客户端连接与设置保存时通过 WebSocket 发送 `set_preferences`；服务端在偏好变化后广播 `preferences`，客户端同步本地偏好与设置界面；兼容旧客户端在 `user_speech` 中携带 `talkativeness`。
- Trace 记录生效档位与静音/调制原因；更新 README、相关说明和自动化测试。

## Capabilities

### New Capabilities

- `companion-talkativeness`: 球球话痨三档偏好的持久化、对自动/主动发言的调制、语音与文本控制命令、双端同步，以及 Trace 可解释性。

### Modified Capabilities

- 无。本仓库当前没有已归档的主 spec；旧 `openspec/changes/talkativeness-control/` 对应已删除的旧 Engine，保留为历史，不修改、不归档。

## Impact

- 后端：`internal/relationship`（偏好字段、归一化、Director 策略、决策原因）、`internal/companion`（控制命令、事件请求传参、Trace）、`cmd/server`（WebSocket 协议与事件分发）。
- 客户端：`client/lib/screens/match_screen.dart`、`client/lib/services/preferences_service.dart`（及必要测试）。
- 协议：新增 WebSocket 消息 `set_preferences` / `preferences`；`user_speech` 的 `talkativeness` 字段转为兼容输入。
- 数据：复用 `relationship_states.state` JSONB，无需数据库迁移；隐私导出/删除沿用关系数据生命周期。
- 文档与评测：README 话痨说明、离线场景/评测用例与浏览器回归。
