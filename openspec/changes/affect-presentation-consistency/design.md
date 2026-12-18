# Design

## Context

- `relationship/affect.go` 的 `presentationFor` 目前按 `signal.Kind` / `signal.Match.EventType` 的 `switch` 输出表现：quiet 请求（`low/idle/quiet`）、session opened（`happy/hello/warm`）、用户回合（`chat/speak`）、goal（`excited/cheer`）、`var_check`（`tense/hold`）、`goal_cancelled`（`deflated/settle`），默认 `focus/focus/natural`；`VoiceEnergy/VoiceSpeed` 仅从 `Arousal` 线性计算。它看不到关系阶段与完整动作列表，也没有等待确认/收束/分析/调侃等状态。
- `companion/agent_observation.go` 的 `observationPresentation` 和 `agent_schedule.go` 的 `scheduleLookupPresentation` 各自静态构造 `PresentationPlan`（含 `slump`/`watching` 等别名），是并行的第二套表现逻辑。
- 客户端 `presentation_state.dart` 只允许 7 个动作（`hello/cheer/idle/listen/focus/speak/think`）并把 `hold/settle/slump` 映射为 `focus/idle/idle`，而 `client/assets/live2d/live2d.html` 的 `motionGroups`/`actionMap` 已有 `celebrate/miss/complain/analysis/tense/agree/wave` 等动作组（`focus` 只在 `actionMap` 中缺少 `motionGroups` 映射）。`match_screen.dart` 已按 `holdMs` 安排 `returnPresentation` 定时器；`audio_player_web.dart`/`audio_player_native.dart` 的 `playEncoded` 与流式 `appendStreamChunk` 没有速度参数，`voiceStyle/voiceEnergy/voiceSpeed` 只被解析后丢弃。
- 已确认决策（2026-12-18 三轮 grill）：情绪状态与角色策略由 `character-affect-runtime` 负责；本 change 负责表现层状态机推导、客户端消费与多模态评测；复用现有 Live2D 资产、不新增美术素材；不新增用户设置、不换 TTS 供应商；兼容优先，现有 24 个评测与核心单测保持语义全绿。

## Goals / Non-Goals

**Goals:**
- 以单一确定性函数把情绪/阶段/动作/事实状态转为 `PresentationPlan`，覆盖等待确认、注意力、反应、对话、修复、安静、收束、问候与基线，并保持已有回归输出值兼容。
- 让客户端真正消费扩展后的动作/表情词表、`holdMs/returnMode` 与可用的 `voiceSpeed`，不再丢弃服务端表现决策；所有输出仍受客户端安全白名单与旧协议别名保护。
- 通过 Go/Dart/Playwright/离线评测验证跨层一致性，且不引入新 Live2D 资产、新 TTS 或新数据库字段。

**Non-Goals:**
- 不修改情绪状态结构、情绪更新输入或内容策略（由 `character-affect-runtime` 负责）。
- 不新增用户可见的“低动态/标准动态”设置；不改变现有话痨/字幕/声音/连续对话偏好。
- 不更换或叠加 TTS 供应商；不伪造 Breeze 不支持的风格/语速参数；不改变音频流式分片协议与 `deliveryKey` 语义。
- 不新增 Live2D 表情/动作素材，不重做舞台布局或视觉设计；不改事实路径与关系阶段升级。
- 不做主观 LLM judge 门禁；不以 Playwright 替换现有 Go/Dart 测试。

## Decisions

### 1. 统一表现状态机与输入

- 在 `relationship` 新增/收敛确定性表现推导入口（如 `PresentationFor(input PresentationInput)`，内部替换 `presentationFor` 并导出给 companion 使用），`PresentationInput` 包含：`Affect`、`RelationshipStage`、`Actions`、`RepairActive`、`BanterApproved`、`Purpose`（如 `schedule_lookup`）、`SignalKind`、`MatchSignal`（事件类型、FactStatus、Confirmed、输出许可）、`Grounding.FactMode`。`Director`、`observationPresentation`、`scheduleLookupPresentation` 全部改用该入口，不再保留第二套静态表现规则。
- `PresentationPlan` 增加可选字段 `State string`（`json:"state,omitempty"`），取值为 `baseline|attention|reaction|waiting|dialogue|repair|quiet|closing|greeting`；旧客户端忽略未知字段，旧 Trace/交互记录缺少 `state` 时按当前字段正常运行。
- 固定优先级（从高到低）：
  1. 用户明确安静/需要沉默（`CueNeedsSilence` 或安静请求文本）→ `quiet`：保留现有 `low/idle/quiet/0.2/3200/decay_to_focus`；
  2. 修复中或动作含 `repair` → `repair`：`low/idle/soft/0.35/2800/decay_to_focus`（`repair` 生效期不放大动作）；
  3. 事实未决/等待确认（`FactStatus` 为 `provisional/conflict/revoked` 或 `var_check`/`var_result` 未定、`FactModeUnverified`）→ `waiting`：`tense/tense/tense/0.4/2400/decay_to_focus`（不庆祝、不结论）；
  4. `session opened` → `greeting`：保留现有 `happy/hello/warm/0.45/2400/decay_to_focus`；
  5. `SignalUserTurn` → `dialogue`：默认保留 `chat/speak/natural`；`ActAnalyze` → `thinking/analysis/calm`；`ActTease` 仅在 `BanterApproved` 且阶段为 `watch_buddy/old_ballmate` 时 → `tease/agree/warm`（否则回落默认对话）；`ActRecall` → `chat/agree/natural`；`ActAsk` → `chat/speak/natural`；`Purpose=schedule_lookup` → 保留现有 `focus/speak/calm/1400/watching`；
  6. 比赛事件：
     - `goal` → `reaction`：保留 `excited/cheer/excited/2600/decay_to_focus`；
     - `goal_cancelled` → `reaction`：保留 `deflated/settle/low_disappointed/2800/decay_to_focus`；
     - `shot_missed`/`miss` → `reaction`：`sad/miss/soft/2200/decay_to_focus`；
     - `var_check`/`var_result` 未决 → 归入上面的 `waiting`；`red_card`/`penalty_awarded`/`big_chance` → `attention`：`tense/tense/tense/2200/decay_to_focus`；
     - `halftime`/`fulltime`/`match_end` → `closing`：`focus/idle/calm/2400/decay_to_idle`；
     - 其他低强度已确认事件（`shot/save/yellow_card/foul/substitution/pressure/tactical_shift/kickoff` 等）→ `attention`：`focus/speak/calm/1400/decay_to_focus`；输出不允许或选择沉默的事件仍记录内部情绪/表现状态以兼容既有导演测试，但不投递高能动作（由投递/静默门禁控制）；未确认/冲突/撤销事实进入 `waiting`。
  7. 无匹配 → `baseline`：保留 `focus/focus/natural/1800/decay_to_focus`。
- 关系阶段调制：`first_meeting` 的问候/对话保持克制语速与能量（`VoiceStyle` 不使用 `excited`，`VoiceEnergy` 上限 0.5、`VoiceSpeed` 上限 0.98）；`watch_buddy/old_ballmate` 且 `BanterApproved` 的调侃才可进入 `tease` 表现；阶段不解除事实等待/安静/修复优先级。
- 情绪调制：在所有状态基础值上，`VoiceEnergy = clamp(0.35+Arousal*0.55, 0, 1)`（保证 quiet/repair 上限）、`VoiceSpeed = clamp(0.9+Arousal*0.15, 0.9, 1.1)` 并在 quiet/repair/closing 时收窄到更慢区间（下限 0.9）；`HoldMS` 由状态表决定；所有结果确定性、可表驱动测试。
- Observation/schedule 复用入口映射：observation confirmed → `reaction`（`excited/cheer`）、contradicted → `reaction`（`deflated/settle`）、pending → `waiting`；schedule lookup → `dialogue` 保留 `focus/speak/calm/1400/watching`。

### 2. 资产词表与客户端映射

- 服务端输出词表限定为客户端与 Live2D HTML 均存在的动作组/表情：表情继续使用现有 `_allowedExpressions`（含 `low→sad`、`tense→nervous`、`deflated→sad` 等兼容别名）；动作扩展到 `hello/cheer/celebrate/miss/complain/analysis/tense/agree/wave/idle/listen/speak/think`（以及兼容别名 `hold→tense`、`settle→idle`、`slump→miss`、`focus` 映射到 `tense`）；`voiceStyle` 继续使用现有 8 个值；`returnMode` 使用现有 4 个值。不得输出白名单外 token。
- `client/lib/services/presentation_state.dart` 更新允许集与别名表，保持未知值/注入值仍被拒绝（`fromReplyData` 返回 `null`；显式提供非法 `state` 也返回 `null`，缺省 `state` 兼容旧服务端）；`match_screen.dart` 旧 `_motionForExpression`/`_motionForEvent` 映射同步扩展；`client/assets/live2d/live2d.html` 为 `focus` 补充 `motionGroups` 映射（指向已有 `tense` 动作组），`client/lib/widgets/live2d_view.dart` 原生内联 `playMotion` 映射同步扩展，确保 Web/原生路径一致；原生/Web 桥接继续使用同一词表。
- 兼容既有测试：`deflated + settle` 仍解析为 `sad + idle`；`goal` 仍是 `excited + cheer`；`greeting`/`dialogue`/`quiet` 现有输出与 `holdMs/returnMode` 语义保持；新状态仅新增字段/合法 token。

### 3. 客户端消费 `holdMs/returnMode/voiceSpeed`

- 保持现有 `presentationReturnState`（`decay_to_listening→listening/listen`、`decay_to_idle→idle/idle`、其他默认 `focus/focus`）与 `match_screen` 的 `holdMs` 定时器；新增状态（`waiting/closing/attention`）沿用同一机制并按状态表执行；重播/新表现到来时取消旧定时器，防陈旧恢复。
- `voiceSpeed`：
  - 解析后夹紧到 `[0.9, 1.1]`，默认 1.0；`match_session_controller` 在收到 reply/presentation 时记住当前 `voiceSpeed`，在生成 `PlayAudioCommand` / 整段 `voice_audio` 播放时为 `AudioPlayerService.playEncoded` 传入 `speed`；Web 整段播放使用 HTMLAudio `playbackRate` 并显式设置 `preservesPitch=true`（现代浏览器保持音调）；原生若 `flutter_soloud` 无保持音调的变速能力则保持 1.0 并视为显式降级；PCM 流式 `appendStreamChunk` 路径不改变播放速度（避免 Web Audio 变速变调与分片 `nextTime` 调度错位），保持 1.0 并在实现/文档中标注降级边界。
  - `voiceStyle/voiceEnergy` 继续随 `PresentationPlan` 进入 Trace/调试与可读状态，不在客户端伪造语音参数；不新增客户端依赖、不更换 TTS。
- `match_session_controller` 对新 `state` 字段可忽略或保留用于调试；不改变现有 WS 消息、`deliveryKey` 去重、打断与播放回执语义。

### 4. 评测与验收

- 扩展 `internal/evals/types.go`/`runner.go`（可与 `character-affect` 的 `AffectExpectation` 并行）：为 `TurnExpectation` 与 `ProactiveExpectation` 增加 `PresentationExpectation`（`State/Expression/Motion/VoiceStyle/VoiceSpeedMin/Max/HoldMS/ReturnMode`），从 `Trace.RelationshipDecision.Presentation` 断言；缺省字段不校验，旧用例兼容。
- 新增 `evals/cases/regression/presentation-embodiment.json`：覆盖 goal→VAR→取消进球→半场/终场的 state/expression/motion/voice 变化，安静请求与修复收敛，以及分析/调侃动作的映射；`evals/catalog.json` 新增 `presentation.embodiment-consistency`（P1，requiredForRelease=true）。
- 客户端测试：
  - Dart 单测：`presentation_state_test.dart`（更新 `reply_display_test.dart`）覆盖扩展后动作/别名、未知值拒绝、speed 夹紧、returnMode/hold；`match_session_controller_test.dart` 覆盖 presentation 激活、陈旧恢复、speed 随播放命令传给播放器（可用 fake audio 或暴露参数断言）。
  - Playwright：新增 `tests/evals/character-presentation.spec.mjs`，Mock WS 下发新表现（如 `waiting/tense/tense`、`dialogue/analysis`、`dialogue/tease/agree`、旧别名 `focused/settle`），断言 HTML demo 客户端按扩展动作驱动 Live2D、按 `deliveryKey` 去重并兼容旧别名；陈旧恢复定时器、打断与速度传播由 Dart controller 测试覆盖；不依赖真实 TTS key。
- 既有 24 个评测、Go 测试、Flutter 测试与 Playwright 回归必须通过；如个别断言需随新状态更新，记录原因且不放松事实/边界/记忆/语音断言。

## Risks / Trade-offs

- [状态机改动回归现有表现断言] → 保持既有场景/测试的 expression/motion/voiceStyle/hold/returnMode 值，仅在新增状态与新增动作组上扩展；先写表驱动测试再替换旧 switch，现有 20 场景与 Playwright 回归为准。
- [客户端白名单与新服务端输出不一致] → 服务端与客户端共享固定词表测试（Go + Dart 双向枚举测试覆盖所有输出 token）；未知值仍拒绝。
- [播放速率导致变调或流式错位] → 仅整段播放路径在保持音调平台应用夹紧后的 `voiceSpeed`；流式/原生不支持平台显式降级 1.0，并在测试/文档中固定边界。
- [Live2D HTML actionMap/motionGroups 不同步] → 补充 `focus` 映射并扩展 Playwright 断言 `__presentationActions` 记录与页面状态；不新增模型资源。
- [Observation/schedule 路径行为变化] → 使用同一状态机但保留其现有语义（confirmed/contradicted/pending、schedule 的 calm 对话表现），用既有 integration 测试验证。

## Migration Plan

- 无数据库迁移：`PresentationPlan` 新增 `state` 仅随现有 JSONB/WS JSON 传输，旧客户端忽略未知字段；不需要新增配置或密钥。
- 发布顺序：先发布后端表现状态机（新增字段向后兼容），再发布客户端白名单/播放速率与 Live2D 映射，最后启用 `presentation.embodiment-consistency` 评测；回滚客户端不影响新字段解析，回滚后端恢复到旧 switch 即可。
- 验证：Go/Flutter/Playwright 与离线评测全绿；不修改 001–041 迁移与既有 TTS 配置变量。

## Open Questions

- 无阻塞问题。`voiceSpeed` 在原生/流式平台的降级边界与 `state` 枚举的具体命名可在实现阶段按现有平台能力固定，但必须满足“不伪造供应商能力、不改变音高、不破坏流式协议与旧别名兼容”的约束。
