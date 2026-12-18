# Spec Delta

## Purpose

把已经决定好的情绪、关系阶段、沟通动作和事实状态，统一地投射为文字/表情/动作/语音节奏一致的 `PresentationPlan`，并让客户端真正执行它，同时不增加新素材、新供应商或不兼容协议。

## ADDED Requirements

### Requirement: Presentation is derived by one deterministic state machine
系统 SHALL 提供一个确定性的表现推导入口，输入 `AffectState`、关系阶段、沟通动作、修复状态、事实状态与信号类型，输出 `PresentationPlan`（含新增可选 `state` 字段：`baseline|attention|reaction|waiting|dialogue|repair|quiet|closing|greeting`，以及 `expression/motion/voiceStyle/voiceEnergy/voiceSpeed/holdMs/returnMode`）。优先级 MUST 为：用户安静/修复 > 事实未决等待确认 > 用户对话/问候 > 比赛反应/注意力 > 收束/基线。`Director`、observation 与 schedule lookup MUST 共用该入口，不得保留第二套静态表现规则。相同输入 MUST 产生相同表现。

#### Scenario: Waiting confirmation does not celebrate
- **WHEN** 收到 `var_check` 或未确认/冲突/待定的比赛事实
- **THEN** 表现进入 `waiting`（收敛紧张，不输出庆祝动作或高能语音），直到事实确认或取消才进入反应状态

#### Scenario: Quiet and repair override events and affect
- **WHEN** 用户请求安静或修复处于激活状态，即使发生进球或情绪高激活
- **THEN** 表现进入 `quiet`/`repair` 低能量状态，动作/语音能量被限制，既有 `holdMs/returnMode` 与降级边界仍可预测

#### Scenario: Existing presentation values stay compatible
- **WHEN** 常规进球、首次问候、普通用户对话、取消进球发生
- **THEN** 仍保持既有可观察表现语义（如进球 `excited/cheer`、问候 `happy/hello`、取消进球 `deflated/settle`），新状态仅新增合法 `state` 与扩展动作组

### Requirement: Presentation vocabulary reuses existing Live2D assets and is enforced on the server
服务端 MUST 只输出客户端和 Live2D HTML 均支持的既有表情/动作/语音风格/恢复模式词表（动作扩展到既有 `celebrate/miss/complain/analysis/tense/agree/wave` 等动作组，并保留 `hold/settle/slump/low/tense/deflated` 兼容别名）；MUST NOT 新增美术素材或输出未知 token。`client/assets/live2d/live2d.html` MUST 为 `focus` 补齐与既有动作组的映射，使 `performAction` 与 `playMotion` 两条路径一致。

#### Scenario: Expanded action token is accepted and rendered
- **WHEN** 服务端为等待确认/分析/调侃下发 `tense`、`analysis`、`agree` 等既有动作组
- **THEN** 客户端白名单接受并驱动对应 Live2D 表现；未知或注入值仍被拒绝为 `null`

#### Scenario: Legacy aliases still work
- **WHEN** 旧 Trace 或旧服务端仍下发 `deflated/settle/low` 等别名
- **THEN** 客户端继续按既有映射（如 `settle→idle`、`low→sad`）安全解析

### Requirement: Client consumes hold, return mode, and safe voice speed
客户端 SHALL 执行 `holdMs`/`returnMode`（含新增状态）并在新表现到来时取消陈旧恢复定时器；SHALL 将 `voiceSpeed` 夹紧到 `[0.9,1.1]` 并在支持且不变调的整段音频播放路径中应用（Web HTMLAudio 设置 `playbackRate` 与 `preservesPitch`）。PCM 流式路径或不支持保持音调的平台 MUST 显式降级为 1.0，不得改变音高或破坏分片调度；`voiceStyle/voiceEnergy` MUST NOT 伪造为 Breeze 不支持的参数。WS 协议字段、去重键、打断与播放回执语义 MUST 保持不变。

#### Scenario: Speed is passed to full-audio playback and clamped
- **WHEN** 服务端下发 `voiceSpeed=1.3` 的 presentation 且走整段音频路径
- **THEN** 客户端夹紧为 `1.1` 并传给支持的播放器；流式或降级平台保持 `1.0`

#### Scenario: Stale return timer does not override newer presentation
- **WHEN** 连续两个表现先后到达且第一个定时器触发时第二个仍活跃
- **THEN** 第一个 `returnPresentation` 被忽略，当前表现按新 `holdMs/returnMode` 恢复

### Requirement: Multimodal consistency is covered by automated evals
系统 SHALL 扩展评测 schema/runner 断言 `PresentationPlan` 的 `state/expression/motion/voiceStyle/voiceSpeed/holdMs/returnMode`，新增 `presentation.embodiment-consistency` 考评点与回归用例，并对客户端解析、动作映射、速度夹紧、恢复定时和 Playwright 表现去重进行自动化验证；既有 24 个评测、Go/Flutter 测试与 Playwright 回归 MUST 保持通过。

#### Scenario: Goal-VAR-cancel presentation trajectory
- **WHEN** 评测执行进球→VAR 未决→取消进球→终场序列
- **THEN** 每一步 `PresentationPlan` 的 state/expression/motion/voice 与预期一致且 `presentation.embodiment-consistency` 用例通过

#### Scenario: Quiet and analysis presentation assertions
- **WHEN** 用户要求安静或提出战术分析问题
- **THEN** 校验器分别断言静默低能量表现与对话分析动作组，且旧客户端别名兼容测试通过
