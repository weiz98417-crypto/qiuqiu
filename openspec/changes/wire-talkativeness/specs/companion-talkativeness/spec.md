# Spec Delta

## Purpose

让用户通过设置或自然语言控制球球主动说话的频率，并保证该偏好在同一用户的多场比赛、重连与多端之间保持一致，同时不破坏导播权限、用户边界和比赛事实可信链。

## ADDED Requirements

### Requirement: Three-level talkativeness preference
系统 SHALL 支持且仅支持 `quiet`、`normal`、`active` 三个话痨档位，默认值为 `normal`。该偏好 MUST 按用户维度跨比赛持久化，并在新的比赛会话、重连和服务重启后继续生效。收到非法档位值时，系统 MUST 保持当前生效值不变并返回当前生效值。

#### Scenario: New user defaults to normal
- **WHEN** 一个没有保存过话痨偏好的用户首次进入任意比赛会话
- **THEN** 生效档位为 `normal`，行为与改造前的默认行为一致

#### Scenario: Preference persists across matches and restart
- **WHEN** 用户把档位设置为 `quiet`，随后断开重连并进入另一场比赛，或服务端完成一次重启
- **THEN** 该用户生效档位仍为 `quiet`，无需客户端再次发送才生效

#### Scenario: Invalid value does not overwrite preference
- **WHEN** 当前档位为 `active`，客户端发送 `set_preferences` 且 `talkativeness` 为 `loud` 或空字符串
- **THEN** 系统拒绝该次修改，生效档位保持 `active`，并在 `preferences` 响应中返回 `active`

### Requirement: Talkativeness modulates automated speech without overriding authority
档位 MUST 在服务端统一调制自动比赛反应与主动回合的发言决策：

- `quiet`：非关键自动比赛事件与无依据的自主主动回合 MUST 选择沉默并记录原因；关键比赛事件、对用户直接提问/输入的回复以及导播手动指定的主动台词 MUST 继续投递。
- `normal`：保持现有主动策略、冷却和事件过滤行为。
- `active`：在导播允许的事件范围内，普通自动比赛事件的冷却时间 MUST 缩短为有效基础冷却的一半且不低于 8 秒；关键事件与现有紧急度规则不变。

任何档位都 MUST NOT 越过导播 `automation.paused`、事件类型白名单、用户边界、修复状态、用户安静请求或事实刷新限制；任何档位都 MUST NOT 创建、修改或覆盖比赛事实。

#### Scenario: Quiet suppresses non-critical automated reaction
- **WHEN** 档位为 `quiet`，导播发布一个非关键且未被标记为手动的比赛事件
- **THEN** 球球不产生主动语音回复，Trace 记录因话痨档位而沉默的原因，且事实账本仍正常记录该事件

#### Scenario: Quiet still delivers critical events and direct replies
- **WHEN** 档位为 `quiet`，导播发布进球或红牌等关键事件，或用户直接向球球提问
- **THEN** 关键事件主动播报与对用户的直接回复仍按现有优先级和投递规则执行

#### Scenario: Quiet preserves operator manual line
- **WHEN** 档位为 `quiet`，导播显式发布一条带 `proactive=manual` 的手动主动台词
- **THEN** 该手动台词仍被投递，不会被安静档位吞掉

#### Scenario: Active shortens normal-event cooldown
- **WHEN** 档位为 `active`，匹配自动化基础冷却为 90 秒，且两条同类普通比赛事件相隔 50 秒先后发生
- **THEN** 有效冷却为 45 秒，第二条事件仍可触发主动反应；同样场景在 `normal` 下第二条被 90 秒冷却抑制

#### Scenario: Operator pause and whitelist remain authoritative
- **WHEN** 导播将自动化设为 `paused`，或事件类型不在自动化白名单中，而用户档位为 `active`
- **THEN** 该事件仍不触发自动主动反应，档位不能重新开启导播关闭的自动化或扩展事件类型

### Requirement: Voice and text control commands update talkativeness
系统 SHALL 识别话痨相关控制命令并真正更新持久化偏好：

- 下调一档：如“少说点”“安静点”“别播报”；`active → normal`、`normal → quiet`、`quiet` 保持 `quiet`。
- 上调一档：如“多说说”“热闹点”“活泼点”；`quiet → normal`、`normal → active`、`active` 保持 `active`。
- 直接指定：“安静模式”设为 `quiet`，“正常模式”设为 `normal`，“活跃模式/热闹模式”设为 `active`。

执行后系统 MUST 返回确定性确认语，确认语 MUST 反映实际生效档位且不包含内部术语，MUST NOT 调用自由改写模型；该命令 MUST NOT 被当作比赛事实或写入公共事实。

#### Scenario: Lower one level from active
- **WHEN** 当前档位为 `active`，用户说“少说点”
- **THEN** 生效档位变为 `normal`，回复确认已调整到正常档位，后续主动频率按 `normal` 执行

#### Scenario: Lower from normal reaches quiet
- **WHEN** 当前档位为 `normal`，用户说“安静点”
- **THEN** 生效档位变为 `quiet`，确认语说明会少说、只在关键变化或用户询问时回应，后续非关键自动事件沉默

#### Scenario: Raise to active
- **WHEN** 当前档位为 `normal`，用户说“多说说”或“热闹点”
- **THEN** 生效档位变为 `active`，确认语反映更活跃档位，后续普通事件的冷却按 `active` 规则缩短

#### Scenario: Direct level selection
- **WHEN** 用户说“安静模式”或“正常模式”
- **THEN** 档位分别直接设置为 `quiet` 或 `normal`，回复确认对应档位

### Requirement: Client-server preference synchronization
客户端 MUST 在 WebSocket 连接建立后以及设置页保存后发送当前档位（`set_preferences`）。服务端 MUST 在偏好被请求或被控制命令改变后向该连接发送 `preferences` 消息，包含当前生效档位；对旧客户端在 `user_speech` 中携带的 `talkativeness`，服务端 MUST 在规划该回合前先校验并应用。客户端收到 `preferences` 后 MUST 更新内存状态、本地持久化偏好和设置界面显示，且不能因此产生回环重复发送。重连或重新打开客户端时 MUST 恢复最近一次服务端确认的档位。

#### Scenario: Settings change takes effect immediately
- **WHEN** 用户在设置页把档位从 `normal` 改为 `quiet` 并保存，且当前 WebSocket 已连接
- **THEN** 客户端立即发送 `set_preferences`，服务端持久化并在 `quiet` 下处理之后的比赛事件，无需等待用户下一次说话

#### Scenario: Voice command updates client state
- **WHEN** 用户通过语音说“少说点”使服务端档位从 `active` 变为 `normal`
- **THEN** 服务端发送 `preferences` 消息，客户端更新本地档位与设置页显示，重连后仍为 `normal`

#### Scenario: Legacy user_speech field is honored
- **WHEN** 旧客户端没有发送 `set_preferences`，但在 `user_speech` 中携带 `talkativeness: "quiet"`
- **THEN** 服务端在规划该用户回合前将偏好更新为 `quiet`，并返回确认后的 `preferences`

#### Scenario: Client does not loop updates
- **WHEN** 客户端收到服务端 `preferences` 消息并更新本地状态
- **THEN** 客户端不会把同一变化立即再次发送为 `set_preferences` 循环

### Requirement: Trace and privacy lifecycle cover talkativeness
每条受话痨档位影响的发言或沉默决策 MUST 在 Trace 中记录生效档位与原因码，运营导播台可据此解释“为什么说/为什么没说”。话痨偏好作为用户关系数据的一部分，MUST 纳入现有隐私导出与删除生命周期。

#### Scenario: Quiet silence is explainable in trace
- **WHEN** 档位为 `quiet` 且普通比赛事件被静音
- **THEN** 对应 Trace 包含生效档位 `quiet` 和静音原因，导播台查看该 Trace 时能看到该原因

#### Scenario: Preference follows privacy lifecycle
- **WHEN** 用户请求导出个人数据或删除个人数据
- **THEN** 导出结果包含当前话痨偏好，删除完成后该用户的关系偏好不再保留旧档位
