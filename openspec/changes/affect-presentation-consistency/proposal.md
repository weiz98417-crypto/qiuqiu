# affect-presentation-consistency — 情绪驱动的多模态表现一致性与客户端消费

## Why

`character-affect-runtime` 让情绪状态和人格策略更真实地驱动语言，但镜头前的球球仍缺少一致的表现：`relationship/affect.go` 的 `presentationFor` 主要按事件类型硬编码 `expression/motion/voiceStyle`，对情绪五维只用了 `VoiceEnergy/VoiceSpeed` 基线；`observationPresentation`、`scheduleLookupPresentation` 又各自静态写死一套表现；`client/lib/services/presentation_state.dart` 只允许 7 个动作，Live2D HTML 已有的 `tense/analysis/complain/agree/wave/celebrate/miss` 等动作组被丢弃；`voiceStyle/voiceEnergy/voiceSpeed` 在客户端只被解析，从未传给播放器。

结果是“同一情绪状态 → 文字/表情/动作/语音恢复”的闭环没有真正闭合，设计文档中的等待确认、收敛、对话、修复、收束等状态无法被用户看见，也没有跨层一致性评测。

## What Changes

- **统一表现状态机**：在 `relationship` 中把表现推导收敛为单一确定性入口，输入情绪、关系阶段、沟通动作、事实状态、用户安静/修复/事件类型，按固定优先级输出 `state`（`baseline/attention/reaction/waiting/dialogue/repair/quiet/closing/greeting`）以及 `expression/motion/voiceStyle/voiceEnergy/voiceSpeed/holdMs/returnMode`；`director`、observation、schedule lookup 都复用同一入口。
- **等待确认与阶段状态可见**：VAR/未确认/冲突事实进入 `waiting`（收敛、不庆祝/不结论），半场/终场进入 `closing`，用户分析请求进入 `dialogue+analysis`，修复与安静优先；保留现有 goal/greeting/dialogue/quiet/goal_cancelled 既有输出值以兼容既有测试与旧 Trace。
- **复用现有 Live2D 资产**：服务端输出与 `presentation_state.dart` 白名单对齐到 Live2D HTML 已有动作组（`tense/analysis/complain/agree/wave/celebrate/miss` 等），同步 Web/原生桥接、别名与 `live2d.html` 缺失的 `focus` 动作组映射；不新增美术素材。
- **客户端真实消费表现字段**：客户端执行 `holdMs/returnMode` 与扩展后的动作/表情映射；在平台支持且不变调的前提下将 `voiceSpeed` 接入整段音频播放速率（夹紧到安全区间）；PCM 流式/不支持不变调的平台明确降级为 1.0 并记录降级边界，`voiceStyle/voiceEnergy` 仍作为 Trace/语义约束不伪造 Breeze 不支持的参数。
- **评测与验收证据**：新增 `presentation.embodiment-consistency` 考评点与回归用例，扩展 eval runner 断言 `PresentationPlan`；补充 Go 表驱动测试、Dart 解析/控制测试与 Playwright 表现映射/去重测试，并更新 README 表现契约说明。

## Capabilities

### New Capabilities

- `affect-presentation`: 情绪/阶段/事实状态驱动的表现状态机、统一表现推导入口、客户端表现字段消费与多模态一致性评测。

### Modified Capabilities

- 复用 `character-affect` 的情绪状态与阶段策略、现有 `PresentationPlan`/WS/客户端协议与 Live2D 资产；不新增用户设置、不更换 TTS 供应商、不改变事实链与关系阶段。

## Impact

- 后端：`internal/relationship`（`affect.go`/新增 `presentation.go`/`types.go` 及测试）、`internal/companion`（`agent_observation.go`、`agent_schedule.go`、presentation 测试）、`internal/evals`（Presentation 断言扩展）、`evals/catalog.json` 与新增用例。
- 客户端：`client/lib/services/presentation_state.dart`、`match_session_controller.dart`、`audio_player_web.dart`/`audio_player_native.dart`、`match_screen.dart`、`client/assets/live2d/live2d.html`（动作映射同步）、相关 Dart 测试。
- 测试/文档：Go、Flutter、Playwright、离线评测与 `README.md` 更新；无数据库迁移、无新密钥。
