# streaming-voice-lipsync — Breeze 流式语音与音频驱动口型

## Why

球球目前的语音体验与“数字球友”定位有明显差距：LLM 的 `StreamWithMessages` 没有任何调用方，回复整段生成；TTS 一次返回完整音频，客户端整段播放；Live2D 的口型由 `setInterval` 加 `Math.random()` 驱动，与声音无关。用户会感到“等很久才听到一句完整的话”和“嘴在乱动”。

xiaozhi 已验证 BreezeBlue 的 `/stream/with-timestamps` 可以返回 PCM 分片与词级时间戳，并形成了分句预取、抖动缓冲、无缝调度、短淡出打断和词时间戳+音频包络口型的成熟做法。球球需要把这条体验链路补齐，同时保持事实回复的整段校验与现有投递账本语义。

## What Changes

- **TTS 供应商切换**：BreezeBlue 成为唯一 TTS；删除 MiMo TTS 客户端、`MIMO_VOICE` 及相关文档/容器配置；新增 `BREEZE_API_KEY / BREEZE_BASE_URL / BREEZE_TTS_MODEL / BREEZE_TTS_LANGUAGE / BREEZE_TTS_VOICE`。缺少 key 或 Breeze 失败时直接走现有文字兜底，不接第二家 TTS。
- **流式回复链路**：
  - 非事实自由对话的 realizer 改为流式生成 token，按句增量校验（句级可判定规则先校验，累计规则在句子边界持续检查）；事实/带锚点回合继续现有整段校验路径。
  - 通过校验的文本按句/短句切分，逐句送入 Breeze 流式 TTS（首句遇逗号可提前切出），最多 2 路并发预取并严格保持顺序。
  - 校验在已播报后失败时立即停止后续生成与未播音频，使用现有确定性底稿替换/补齐字幕并记录 Trace；已播出的前文不可撤回。
- **WebSocket 分片协议**：新增 `voice_stream_start` / `voice_audio_chunk`（元数据 + 二进制 PCM）/ `voice_stream_end`，全部携带 `traceId` 与 `deliveryKey`、段号/块号；保留现有整段 `voice_audio` 的兼容处理与 `voice_playback` 回执语义。静音时客户端回 `skipped` 并忽略分片。
- **音频驱动口型**：Go 服务端根据 Breeze 返回的 24kHz PCM16 能量包络、合并后的词级时间戳及标点/双唇音规则生成确定性的口型时间线（20ms 帧）；客户端按音频播放时钟把时间线映射到 Cubism `ParamMouthOpenY / ParamMouthForm`，替换随机嘴型；暂停/打断/结束/静音时平滑闭嘴。
- **双端播放器**：Web 使用 Web Audio API 调度 PCM 分片，原生使用 SoLoud 流式/分段队列；统一抽象支持队列清理、淡出打断、抖动缓冲与降级回整段音频。
- **可观测与验收**：Trace 记录 TTS provider、首片延迟、分片/字节数、口型帧数与降级原因；提供 mock 流式测试、Playwright 端到端与 opt-in 的真实 Breeze 冒烟/延迟记录（不记录 key）。

## Capabilities

### New Capabilities

- `streaming-voice`: Breeze 流式 TTS、分句流水线、流式 WebSocket 协议、增量校验与失败兜底、现有投递账本兼容。
- `live2d-lipsync`: 服务端口型时间线生成、客户端播放时钟同步、Live2D Cubism 参数应用与跨 Web/原生桥接。

### Modified Capabilities

- 无。当前仓库没有已归档主 spec；与旧 `voice-interaction-closure` change 的关系是新增流式实现，不复用其旧目录。

## Impact

- 后端：`internal/tts`（重写为 Breeze）、`internal/config`、`internal/llm`（流式调用启用）、`internal/companion`（流式 realizer/增量校验与失败兜底）、`internal/conversation`（流式投递与账本）、`cmd/server`（WS 协议、事件循环、配置/健康、响应装配）。
- 客户端：`client/lib/services/audio_player*.dart`（流式播放）、`match_session_controller.dart`（分片/文本修订/打断/口型状态）、`match_screen.dart`（协议处理与桥接）、`widgets/live2d_view.dart`、`live2d_bridge_web.dart`、`client/assets/live2d/live2d.html`。
- 配置与文档：`backend/.env.example`、`docker-compose.yml`、`README.md`、`docs/evals/README.md`；新增 Breeze 环境变量，移除 MiMo TTS 相关变量。
- 外部依赖：真实 Breeze key 仅存于本地 `backend/.env`（已 gitignore），CI 使用 mock/fake 服务，不写入仓库。
- 数据：沿用现有 `agent_traces.voice` JSONB 与投递账本，无需强制数据库迁移。
