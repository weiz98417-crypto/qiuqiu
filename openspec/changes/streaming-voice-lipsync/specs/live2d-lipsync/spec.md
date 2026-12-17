# Spec Delta

## Purpose

让球球的 Live2D 口型由真实语音驱动并与播放进度同步，替换随机嘴型，在 Web 与原生客户端、暂停/打断/结束/静音等状态下保持一致、平滑、可解释的表现。

## ADDED Requirements

### Requirement: Server produces deterministic lipsync timelines from Breeze audio and timestamps
服务端 SHALL 为每一段流式 TTS 音频生成确定性的口型时间线，并与该分片音频一并下发。时间线 MUST 以固定帧间隔（默认 20ms）表示嘴部开合度 `0..100`（或等价的闭口/半开/张口等级），并满足：

- 嘴部开合 MUST 主要由该段 24kHz 单声道 PCM16 音频的能量包络推导（静音接近 0，有声按能量上升/下降并做平滑）。
- 标点/停顿区间（如 `，。！？；` 对应的静音或词边界）MUST 强制闭嘴或显著收拢。
- 若 Breeze 返回 `word_timestamps`，服务端 MUST 按词索引合并增量/重复/刷新的词时间戳，用词边界细化停顿与可选的双唇音（b/p/m 等）预闭合；词时间戳缺失、乱序或字段不完整时 MUST 降级为纯能量包络+标点规则，不得导致 TTS 失败或整个口型缺失。
- 同一段文本与同一 PCM 输入 MUST 产生相同的时间线；生产路径 MUST NOT 使用随机数生成嘴型。

#### Scenario: Speech energy drives mouth openness
- **WHEN** 一段 TTS 音频包含连续语音与短暂静音
- **THEN** 口型时间线在有声音帧开口、在静音帧接近闭合，且帧数与音频时长匹配

#### Scenario: Punctuation closes the mouth
- **WHEN** 合成文本包含逗号、句号或问号并在音频中形成停顿
- **THEN** 对应停顿区间的口型帧被压低/闭合，不会在标点处持续大张嘴

#### Scenario: Missing timestamps degrade gracefully
- **WHEN** Breeze 某个分片没有返回 `word_timestamps` 或返回的条目重复/不完整
- **THEN** 服务端仍基于 PCM 包络生成可用时间线，TTS 音频照常下发，不出现 5xx 或空口型

#### Scenario: Timeline generation is deterministic
- **WHEN** 对相同 PCM 与相同文本/词时间戳重复生成时间线
- **THEN** 两次输出帧数与每帧值完全一致

### Requirement: Client applies lipsync synchronized to actual audio playback
客户端 MUST 使用真实音频播放时钟驱动 Live2D 口型，而不是在无音频时假装说话。收到口型时间线后，客户端 MUST 在对应音频段开始播放时启动时间线、按播放进度推进，并处理暂停、恢复、打断、结束、静音和播放漂移。嘴型参数（如 Cubism `ParamMouthOpenY`，可选 `ParamMouthForm`）MUST 被限制在模型安全范围内；声音停止或音频被清空后 MUST 平滑回到闭合状态。口型 MUST NOT 覆盖或抢占服务端 `PresentationPlan` 下发的表情/动作状态。

#### Scenario: Lipsync starts with audio playback
- **WHEN** 第一段 PCM 音频开始播放且对应时间线已到达
- **THEN** Live2D 嘴型从播放起始时刻开始按时间线帧变化，首帧与当前播放偏移对齐

#### Scenario: Interrupt fades audio and closes mouth
- **WHEN** 用户在播放过程中打断或发送新输入触发停止
- **THEN** 客户端停止播放并淡出音频、清空该回复的剩余分片与时间线，嘴型快速平滑闭合，不继续播放旧时间线

#### Scenario: Pause and resume stay in sync
- **WHEN** 音频暂停一段时间后恢复播放
- **THEN** 口型时间线随播放位置暂停与恢复，不因暂停时长产生漂移

#### Scenario: Audio end closes the mouth
- **WHEN** 最后一段音频播放结束
- **THEN** Live2D 嘴型回到闭合状态，随后按现有表现逻辑恢复待机

#### Scenario: Muted or no-audio reply keeps mouth closed
- **WHEN** 用户关闭声音，或 TTS 失败只返回文字
- **THEN** 客户端不驱动说话口型，嘴型保持闭合或仅按非说话的待机微动运行

### Requirement: Lipsync works across Web iframe and native webview bridges
Live2D 在 Web 通过 iframe postMessage、在原生平台通过 `InAppWebView` 的 JS 桥接运行同一 `live2d.html`。客户端桥接 MUST 为口型时间线提供启动、停止、暂停/恢复和时钟同步操作，并保证时间线消息与音频段按 `traceId/deliveryKey/segmentIndex` 关联，重复或过期的桥接消息 MUST 被忽略。`live2d.html` MUST 在支持新口型状态消息的同时继续兼容现有 `qiuqiu-live2d-state`（expression/motion/speaking）消息。

#### Scenario: Web iframe receives timeline
- **WHEN** Web 端音频段开始播放，Flutter 侧通过 postMessage 发送对应的口型时间线与播放起始时钟
- **THEN** iframe 内的 Live2D 模型按时间线驱动嘴型，表达/动作仍由现有 presentation 消息控制

#### Scenario: Native webview receives timeline
- **WHEN** 原生端音频段开始播放，Flutter 通过 `evaluateJavascript` 调用 Live2D 桥接口传递时间线/状态
- **THEN** WebView 内的 Live2D 模型按时间线驱动嘴型，并在打断时收到清除命令

#### Scenario: Legacy presentation messages still work
- **WHEN** 客户端只发送旧格式 `qiuqiu-live2d-state` 的 `expression/motion/speaking`
- **THEN** 模型仍按旧逻辑切换表情/动作/说话状态，未收到口型时间线时嘴型保持安全闭合/轻量待机而非随机抖动

#### Scenario: Stale lipsync messages are ignored
- **WHEN** 一个已打断或已结束的 `traceId/segmentIndex` 的口型消息迟到到达 Live2D 桥
- **THEN** `live2d.html` 忽略该消息，不重新张嘴或改变当前层级状态
