# Tasks

## 1. Breeze TTS 供应商与配置

- [x] 1.1 将 `backend/internal/tts` 重写为 Breeze 流式客户端：NDJSON 逐行解析、24kHz PCM16LE 分片、词时间戳透传、`429/5xx` 退避重试、请求超时与 context cancel 透传；验证：用 `httptest` 假 Breeze 服务覆盖半包/空 `audio_base64`/非法行/重复时间戳/429/取消，`go test ./internal/tts` 全部通过。
- [x] 1.2 为 Breeze 客户端加并发上限（默认 2，可配置但 clamp 1..2）与请求级重试计数；验证：单测模拟 3 个并发请求，断言同时在途 ≤2 且最终顺序由上层保持。
- [x] 1.3 在 `backend/internal/config/config.go` 增加 `BREEZE_*` 字段与默认值（base URL、`breeze-tts-2`、`zh`、`voc_d7fhsuhdaptx`），移除 `MiMoVoice` 与 MiMo TTS 客户端/引用；验证：`go test ./internal/config` 通过，`grep` 确认生产代码不再调用 MiMo TTS，`.env.example`/`docker-compose.yml`/README 仅保留 BREEZE TTS 变量名（不含 key 值）。
- [x] 1.4 实现 TTS 不可用/失败时的文字兜底与 `voice_status`/Trace 原因记录；验证：无 key、Breeze 5xx、空音频、重试耗尽场景单测断言文字已投递、无音频帧、不调用第二供应商。

## 2. 分句与流式投递

- [x] 2.1 实现服务端分句/短句切分器（句末标点 + 首句最小 10 字符遇逗号提前切，保留顺序与文本完整性）；验证：表驱动测试覆盖中英文标点、短句、长句、无标点、空白/空输入，并断言拼接可还原原文。
- [x] 2.2 扩展 `backend/internal/conversation/response_delivery.go`：支持流式语音段、按段顺序聚合并发预取结果、首片/结束/失败状态迁移、`deliveryKey` 幂等与媒体聚合记录（不为每块写独立交付）；验证：单测覆盖顺序保持、并发预取、重复投递去重、TTS 失败于首片前/后、取消打断、播放回执幂等，`go test ./internal/conversation` 通过。
- [x] 2.3 改造 `backend/cmd/server/response_delivery.go` 与 `main.go` 的回复投递，使所有 TTS 走新的流式管线，并保留旧 `voice_audio` 兼容发送/处理路径；验证：`go test ./cmd/server` 通过，现有运行时/浏览器回归不回归。
- [x] 2.4 在 WebSocket 协议层实现 `voice_stream_start`、`voice_audio_chunk`（JSON 元数据 + 二进制 PCM）、`voice_stream_end` 发送与字段（traceId/deliveryKey/segmentIndex/chunkIndex/startMs/durationMs/finalChunk/lipsync）及写锁成对保证；验证：Go WS 测试断言帧顺序、元数据与二进制配对、重复 trace 隔离、取消后不再写出。

## 3. Realizer 流式生成与增量校验

- [x] 3.1 扩展 `llm.Client` 流式调用并让 `LLMReplyRealizer` 实现流式接口（保留旧 `Realize` 兼容整段路径）；验证：单测用 SSE 假服务覆盖 token 流、空输出、超时、上游断流，现有 realizer 测试保持通过。
- [x] 3.2 将 `validateRealizedText`/`validateRealizedConversationTurn` 拆分为句级 + 累计校验器，逐条对齐现有规则；为 `Agent.realizeReply` 增加流式路径，带 `RequiredAnchors` 或 `FactMode` 非 none 的回合继续整段校验，所有事实意图仍绕过 realizer；验证：规则矩阵单测覆盖原有全部禁用规则、累计字数/句数/问句/重复/锚点/presence-only，并对“锚点/事实回合绝不进入未校验流式”做断言。
- [x] 3.3 实现流式校验失败处理：未下发内容→确定底稿完整替换；已下发→停止生成、取消/淡出未播音频、发送最终底稿文本修订、Trace 记录规则/句序号/失败结果；验证：单测分别断言首句前失败、首句后失败、上游中断与高风险事实错误的安全纠正行为。
- [ ] 3.4 实现 `qiuqiu_reply` 渐进修订协议（`streaming`、`revision`、`final`、fallback），并让客户端按 traceId/deliveryKey 应用更高 revision、忽略过期/重复、最终替换字幕；验证：Go 协议测试 + 客户端/Dart 测试覆盖 revision 顺序、乱序、final 替换与去重兼容。

## 4. 服务端口型时间线与元数据

- [x] 4.1 实现 PCM 包络 + 标点/停顿 + 词时间戳合并的口型时间线生成器（20ms 帧、0..100 值、平滑、双唇音/标点闭合、缺失时间戳降级、确定性）；验证：单测覆盖静音/连续语音/标点/重复/乱序/缺失/越界时间戳、同一输入两次输出一致。
- [x] 4.2 将口型时间线绑定到流式段元数据并限制单帧/单段载荷大小，缺时间戳时仍下发可用的包络时间线与音频；验证：协议单测断言元数据字段、大小上限与句/段关联正确。

## 5. 客户端流式播放、协议与打断

- [ ] 5.1 新增 `StreamingAudioPlayer` 抽象与 Web 实现（Web Audio API 调度 24kHz PCM16 分片、抖动缓冲、无缝衔接、播放时钟/漂移回调、淡出打断、用户手势解锁）；验证：Dart/Web 单测与 Playwright 走查，断言首片、顺序、暂停/恢复、打断清空与结束后状态。
- [ ] 5.2 实现原生（SoLoud）流式/段级排队播放与 `stopWithFade`，不支持流式时退化为段级 WAV 队列并保持段级口型时间；验证：`dart analyze lib test`、`flutter test` 与（环境允许时）`flutter build apk --debug` 通过，并记录手动验收项。
- [ ] 5.3 扩展 `match_session_controller.dart` 与 `match_screen.dart`：处理 `voice_stream_start/voice_audio_chunk/voice_stream_end`、按段/块排序去重、tombstone 丢弃迟到分片、静音回 `skipped`、打断/新输入/退出清理队列并回 `voice_playback interrupted`；保留旧 `voice_audio` 整段播放兼容；验证：纯 Dart 单测覆盖乱序/重复/迟到/静音/打断/重连，旧 `voice_audio` 路径测试保持通过。

## 6. Live2D 口型桥接与呈现

- [ ] 6.1 修改 `client/assets/live2d/live2d.html`：移除随机 `ParamJawOpen` 逻辑，新增口型时间线设置/启动/暂停/恢复/停止 API，按播放时钟应用 `ParamMouthOpenY/ParamMouthForm`、clamp 与平滑闭嘴，兼容现有 `qiuqiu-live2d-state`；验证：Playwright/JS 测试或调试页记录断言表情/动作不被覆盖、打断后闭嘴、无时间线时保持保守闭合。
- [ ] 6.2 扩展 Web 与原生 Live2D 桥（`live2d_bridge_web.dart`、`live2d_view.dart`）在音频段起播/暂停/恢复/打断/结束时传递时间线与时钟，忽略过期 `traceId/segmentIndex`，模型未 ready 时缓存并重放；验证：Dart 单测/Widget 测试与 Playwright 端到端验证桥接消息顺序与清理。

## 7. 文档、评测与验收

- [x] 7.1 更新 `README.md`、`backend/.env.example`、`docker-compose.yml` 与 `docs/evals/README.md`（Breeze 配置变量名、MiMo TTS 移除、流式语音/口型行为与降级说明，不写任何密钥）；验证：文档与实际配置/接口逐项对照。
- [x] 7.2 增加可复现的 mock Breeze 评测夹具与真实 Breeze opt-in 冒烟脚本（从本地 `backend/.env` 读取 key，记录首片/总耗时/时间戳统计到 `artifacts/evals/`，不输出 key）；验证：默认离线测试走 mock 通过，显式启用时本机真实冒烟记录可读且脱敏。
- [ ] 7.3 补齐 Go/Dart/Playwright 回归用例（流式顺序、打断、静音跳过、校验失败替换、旧 `voice_audio` 兼容、口型时间线），并运行 `go test ./...`、`flutter test`（若环境可用）、`node scripts/evals/run.mjs --tier offline`（与 PR 级浏览器回归）；验证：所有用例通过并在报告/artifacts 中留下记录。
