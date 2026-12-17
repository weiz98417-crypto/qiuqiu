# Design

## Context

- 客户端 `settings_screen.dart` 已提供 `quiet / normal / active` 三档，`match_screen.dart` 在 `user_speech` 中发送 `talkativeness`，但没有在连接建立和设置保存时单独发送；后端 `companion.MessageRequest` 与 `relationship/policy.go` 均不读取该字段。
- 当前主动回合由导播 `AutomationPolicy`（`mode`、`eventTypes`、`cooldownSeconds`）与 `relationship.Director` 的 `applyPolicy` 共同约束；关键事件在 `main.go` 通过 `proactiveUrgency` 分类；导播手动台词通过 `proactive=manual` 标签旁路自动化开关。
- 用户关系状态存于 PostgreSQL `relationship_states.state` JSONB，已有用户级 `RelationshipPreferences`，因此新增偏好字段不需要数据库迁移。
- 旧 `openspec/changes/talkativeness-control/` 的参数表对应已删除的旧 `Engine`（优先级/节流器），不能直接复用。

## Goals / Non-Goals

**Goals:**
- 三档偏好成为服务端权威状态，跨比赛、重连、重启生效。
- 在不改变事实可信链、导播权限和用户边界的前提下调制自动/主动发言。
- 设置、语音命令、旧客户端字段都能驱动同一偏好，并通过 `preferences` 回传客户端。
- 每次因档位产生的说/不说都有 Trace 原因。

**Non-Goals:**
- 不实现 0–10 级细粒度档位或自定义阈值 UI。
- 不新增基于定时器的无事件闲聊内容生成（本轮只调制现有事件驱动/召回型主动回合）。
- 不改变导播 `AutomationPolicy` 的 schema、默认事件类型或冷却校验范围。
- 不修改比赛事实、关系阶段推进规则或投递账本状态机。
- 不修复或归档旧 `talkativeness-control` change。

## Decisions

### 1. 偏好存储在 `RelationshipPreferences.Talkativeness`
新增字段 `Talkativeness string`（`quiet|normal|active`），在 `normalizeStateBundle` 中为空时归一化为 `normal`。`relationship_states` 是用户级 JSONB 状态，天然跨比赛；PostgreSQL 与内存仓储都通过现有 CAS 保存。

替代方案：单独建用户偏好表或放客户端本地。前者增加迁移和隐私清理面；后者无法在服务端主动事件与语音命令后保持一致。均可接受但成本更高，放弃。

### 2. 由 `relationship.Director` 成为唯一策略裁决点
- 新增偏好更新信号（或等价 Director 方法），走同一 `Signal ID` 幂等与 CAS 路径，更新 `Relationship.Preferences.Talkativeness` 并记录 `RelationshipDecision`。
- `applyPolicy` 对 `SignalMatchEvent` 应用档位规则：
  - 基础冷却：`NormalCooldownSeconds > 0 ? NormalCooldownSeconds : 90s`（沿用现逻辑）。
  - `quiet`：非关键且非手动事件返回 `ActSilence`，原因 `talkativeness_quiet`；关键事件、手动事件继续。
  - `normal`：沿用现有判断（冷却、用户说话、输出开关、刷新限制）。
  - `active`：有效冷却 `max(8s, base/2)`；其余边界不变。
- `MatchSignal` 增加 `Manual bool`（由 `main.go` 的 `proactive=manual` 事件标签传入），Director 对 `Manual` 跳过安静档位的普通事件过滤；仍然尊重用户边界/事实完整性等已有规则。
- `ProactiveGate` 保持导播策略判断不变，不做档位逻辑；在 `quiet` 下可在调用 Agent 前对非关键非手动事件短路以减少模型/调度开销，但 Director 仍是最终权威（测试两者一致）。

替代方案：在 `cmd/server/main.go` 里直接判断档位。会把策略散落到协议层，难以覆盖内存/Postgres/重放测试，放弃。

### 3. 控制命令解析与确认
在现有 `IntentControlCommand` 路径中增加档位命令分类：
- 下调短语（“少说点”“安静点”“别播报”等）→ `lower`；上调（“多说说”“热闹点”“活泼点”等）→ `raise`；显式档位（“安静模式”“正常模式”“活跃模式/热闹模式”）→ `set`。
- 档位变化通过 Director 偏好更新提交；随后返回确定性确认语（按结果档位分支），不触发 `ReplyRealizer`。
- 若文本同时包含用户安静请求（例如“先安静看球”）等原有语义，沿用现有分类优先级，不把“需要安静观赛”误判为档位切换；只匹配明确指向球球说话频率的命令。

### 4. WebSocket 协议与兼容
- 客户端→服务端：`{"type":"set_preferences","talkativeness":"quiet|normal|active"}`。
- 服务端→客户端：`{"type":"preferences","talkativeness":"quiet|normal|active","source":"client|control_command|session"}`（`source` 仅诊断用）。
- 服务端收到 `set_preferences`：校验值，持久化（首次或变更时），无论是否变化都回复 `preferences` 当前值。
- 服务端收到 `user_speech` 时若包含合法 `talkativeness`：先应用偏好再规划回合，并发送 `preferences` 确认，兼容现有客户端。
- 客户端在 WebSocket 连上后与设置保存后发送 `set_preferences`；收到 `preferences` 时更新 `_profile`、写入本地 `SharedPreferences` 并刷新设置界面。记录最近一次 `lastSentTalkativeness` 防止回环。
- 连接后服务端可在初始状态消息里附带当前档位（或在客户端发送 `set_preferences` 后以 `preferences` 回复）；以 `preferences` 消息为唯一同步契约。

### 5. Trace 与隐私
- `Trace.Reason`/`RelationshipDecision.ReasonCodes` 增加 `talkativeness_quiet`、`talkativeness_active_cooldown` 等可读原因；`Trace` 可从 `RelationshipDecision` 或新增字段看到生效档位。导播台日志/Trace 查看器展示该原因。
- 偏好存于关系状态，现有隐私导出/删除服务已覆盖 relationship 存储；补充集成测试验证导出包含档位、删除后重置。

## Risks / Trade-offs

- [客户端本地与服务端偏好冲突] → 明确“连接/保存时客户端覆盖服务端、语音命令后服务端覆盖客户端”，单用户设备场景可接受；测试覆盖设置保存与语音命令两条路径。
- [`quiet` 吞掉导播手动台词，破坏既有 `manual-proactive-line` 评测] → 给 `MatchSignal` 增加 `Manual`，显式旁路安静过滤，并保留原有回归用例。
- [档位过滤与 `ProactiveGate` 重复导致行为不一致] → Gate 只做旁路优化，Director 作为唯一权威并在测试中同时覆盖 Gate 允许/禁止组合。
- [控制命令误伤日常用语] → 使用明确短语集合与现有控制命令优先级，补充“安静看球”等反例测试。
- [改变默认行为影响现有评测] → `normal` 必须与当前逻辑逐分支等价；先跑全量 Go 测试与离线评测再启用。

## Migration Plan

- 无 SQL 迁移：新字段位于现有 JSONB，旧数据读取时归一化默认 `normal`。
- 发布顺序：后端先兼容 `user_speech.talkativeness` 与 `set_preferences`；再发布客户端。回滚时后端恢复忽略该字段即可，客户端发送字段不会造成破坏。
- 旧 `openspec/changes/talkativeness-control/` 保持不动，待后续人工决定 archive。

## Open Questions

- 无阻塞问题。若未来要支持 0–10 级，另开 change 扩展 `RelationshipPreferences` 与设置 UI。
