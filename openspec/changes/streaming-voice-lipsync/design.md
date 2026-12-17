# Design

## Context

- 现状：`tts.Client` 调用 MiMo `/chat/completions` 返回整段 WAV；`llm.Client.StreamWithMessages` 已存在但无调用方；`ReplyRealizer` 整段生成后由 `validateRealizedText` / `validateRealizedConversationTurn` 校验；`ResponseDeliveryService` 按 `planned → text_delivered → audio_started → completed/interrupted` 管理投递并整段 `DeliverAudio`；客户端 `audio_player_web.dart` 用 HTML `Audio` 播 data URL，`audio_player_native.dart` 用 SoLoud `loadMem` 整段播放；`live2d.html` 在 `setInterval(50ms)` 中用 `Math.random()` 设置 `ParamJawOpen`。
- Breeze 探测（2026-12-17，本地 `backend/.env` 的 key 仅用于本地验证、不写入仓库）：`POST /v1/text-to-speech/{voice}/stream/with-timestamps?output_format=pcm` 返回 `application/x-ndjson`，每行 `{audio_base64, word_timestamps}`；解码后为 24kHz 单声道 PCM16LE（约 48KB/秒）；`word_timestamps` 为 `{index, word, start, end}` 数组，分片期间会出现重复/刷新/部分数组与仅有时间戳无音频的行；短句约 15 个 NDJSON 行。本次长句探测首片约 5.1s、总耗时约 17.6s（环境网络相关，仅作参考），因此首句提前切分与并发预取很有必要。
- 约束：球球事实路径必须绕过自由生成；realizer 的整段安全校验不能为延迟牺牲；现有 WebSocket/投递账本/回放语义不能破坏；Web 与原生共用同一份 `live2d.html` 且音频环境不同。

## Goals / Non-Goals

**Goals:**
- Breeze 成为唯一 TTS，流式 PCM + 词时间戳进入现有投递链路。
- 分句流式合成、顺序保证、并发上限 2、取消传播、失败文字兜底。
- realizer 流式 token + 句级增量校验 + 失败替换策略；事实/锚点回合保持整段校验。
- 确定性口型时间线 + 客户端按播放时钟驱动 Live2D Cubism 嘴型，跨 Web/原生桥接。
- 现有 13 个评测、Playwright 回归和投递/重连/隐私语义不回归。

**Non-Goals:**
- 不引入 Breeze 之外的第二 TTS 供应商或自动回退 MiMo。
- 不替换 ASR（沿用现有约 1.5s 窗口滚动转写）；不实现全双工/AEC。
- 不改变事实账本、关系导演决策逻辑（除 realizer 流式校验路径外）。
- 不引入新 Flutter 音频依赖（优先使用现有 `flutter_soloud` / `package:web` Web Audio API）；不新增服务端框架。
- 不实现自定义 Live2D rig 或 VRM；只驱动现有 Cubism 模型参数/动作。
- 不做离线语音文件导出或跨设备语音同步。

## Decisions

### 1. Breeze 客户端与配置
- 新增/重写 `backend/internal/tts`：
  - `StreamSynthesize(ctx, text, reqMeta) (<-chan StreamEvent, error)`（或等价接口），`StreamEvent` 包含 `PCM []byte`（已完成 base64 解码）、`WordTimestamps []WordTimestamp`、`Done bool`。NDJSON 用 `bufio.Scanner` 按行解析（设置更大 buffer 防止长 base64 行截断），逐行 JSON 解析容错；上一行半包缓存到下一块。
  - 请求：`POST {base}/v1/text-to-speech/{voice}/stream/with-timestamps?output_format=pcm`，headers `xi-api-key`、`Content-Type: application/json`，body `{text, model_id, language_code}`；不发送 MiMo 风格的 `messages/audio/instruction` 字段。
  - 并发：包级信号量/限流器默认 2（`BREEZE_TTS_MAX_CONCURRENCY` 可选但 clamp 到 1..2，因线上实测同 key 第 3 路会 429）。429/5xx 瞬时错误以 200ms–1s 抖动退避重试（最多 2 次）；上下文取消/超时立即 abort HTTP 请求。
  - 文本清理：发送前去掉不适合朗读的标记（Markdown/内部标签/空白规范），保留正常中文标点；`Presentation.VoiceStyle/Energy/Speed` 不发送给 Breeze（Breeze 当前协议只有 text/model/language），继续用于 Live2D/客户端表现与后续 provider 扩展。
- 配置：`Config` 增加 `BreezeAPIKey/BaseURL/TTSModel/TTSLanguage/TTSVoice`；移除 `MiMoVoice` 与 MiMo TTS 客户端代码/引用；`.env.example`、`docker-compose.yml`、README 同步更新。`BREEZE_API_KEY` 为空视为 TTS 不可用，直接走文字兜底。
- 保留 `voice_audio` 兼容：`ResponseDeliveryService` 的旧整段回调/消息保留给旧客户端/非流式路径与现有测试；新回复默认走流式。旧 `tts.Synthesize` 若仍需兼容测试，用 mock 实现；不调用 MiMo。Breeze 非流式 MP3 端点本轮不作为自动降级（遵循 Q10 B：流式失败→文字兜底）。

### 2. 分句与流式投递管线
- 服务端分句器（可放 `internal/conversation` 或 `internal/tts`）：
  - 输入已校验/确定的回复文本，按 `。！？!?；;` 与换行切句，再按逗号/顿号做首句提前切分：首句达到最小 10 个 rune 且遇到 `，,、` 时切出第一段；其余标点切分保留自然停顿。返回 `[]Segment{Index, Text}`，空段丢弃，顺序稳定。
  - 确定性回复（事实/控制/主动事件/首场问候）：文本已知后立即切句并启动流式 TTS。
  - realizer 流式回复：见决策 3，校验通过的句子作为 segment 进入同一队列。
- 流式合成调度器（每回复一个 `SpeechStream`）：
  - 预取：在消费第 N 段时并行启动第 N+1 段 Breeze 请求，受全局并发信号量 2 约束；段级结果通过索引聚合器按 `segmentIndex` 顺序输出，避免乱序。
  - 每段：Breeze 分片到达即转发 `voice_audio_chunk`（附带该段的 `lipsync` 时间线）；段完成发送 `finalChunk=true`；全部完成发送 `voice_stream_end`。
  - 取消：`ctx` 派生自回复/连接上下文；`interrupt`、新用户输入、连接关闭、轨迹取消都会 cancel ctx → abort 所有上游请求、丢弃队列、停止写出。写 WS 仍由 `wsWriter.mu` 串行化，保证元数据帧与二进制帧成对/顺序（先元数据 JSON 后 binary PCM）。
- `ResponseDeliveryService` 改造：
  - 保留 `planned → text_delivered → audio_started → completed/interrupted/skipped/failed` 状态机与 `deliveryKey` 去重；新增流式路径内部接口（如 `DeliverStreaming` / `ResponseStreamSynthesizer`），首次下发音频分片时进入 `audio_started`，只记录一次；`recordMedia` 记录 `audio_stream_started` / `audio_stream_completed` / `audio_stream_failed`（或等价聚合事件）而不是每块一条，避免账本爆炸。
  - 兼容请求体：旧 `ResponseDeliveryRequest.Reply` 整段路径可复用新流式实现（默认切句流式），旧 `DeliverAudio` 方法保留给兼容/测试。
  - TTS 失败/无 key：若尚未发送音频，调用现有 `completeWithFallback`/等价路径记录 `tts_fallback`、保留文字与 `voice_status`；若已发送部分音频后失败，停止后续、记录失败原因并保留文字，投递状态进入终态或由后续回执收敛（不重播已完成部分）。
  - 回执：客户端仍只发 `voice_playback`（`started/ended/interrupted/skipped/blocked/failed`）；服务端映射到现有 delivery tracker/ledger，分片本身不单独确认。`voice_playback started` 与首片下发均可触发 `audio_started`（取先到者，幂等）。

### 3. Realizer 流式生成与增量校验（Q11 B + Q16 A）
- 扩展 `llm.Client`：复用/完善 `StreamWithMessages` 返回 token/增量块；`ReplyRealizer` 增加流式接口（保留 `Realize` 兼容旧测试/整段路径）：
  ```go
  type StreamingReplyRealizer interface {
      RealizeStream(ctx context.Context, req RealizationRequest, emit func(delta string) error) (RealizedTurn, error)
  }
  ```
  `LLMReplyRealizer` 用流式 Chat Completions 实现；`Agent` 优先用流式 realizer。无 realizer/流式不支持时退回现有整段 `Realize`。
- 校验拆分（`companion` 包内）：
  - 把 `validateRealizedText` 的规则抽为可复用的 `realizedValidator`：
    - 句级（每句立即检查）：禁用/关系禁用固定短语、禁止话题、禁称呼/调侃/脏话/侮辱、禁止新增赛事实体/球员（结合 `allowedSource`）、单句问句许可（问号）、presence-only/不信反应等句级上下文规则。
    - 累计（每句并入后检查）：最大字数、最大句数、问句总数、必需锚点（结束时必须有）、整段重复短语哈希、禁用词/称呼跨句累计。
  - 触发流式校验的条件：`len(RequiredAnchors)==0 && factMode==FactModeNone/None?`（`GroundedContent.FactMode` 为 `none`）且现有 `shouldRealizeUserTurn` 允许 realizer 的回合。带锚点/fact mode 的 realizer 回合继续整段 `Realize` + 现有校验；所有事实意图仍绕过 realizer。
  - 流式处理：累积 token 缓冲 → 遇到句终止符（或流结束）切出一句 → 先做句级校验，再做累计校验；通过则发送 `qiuqiu_reply` 修订（`streaming:true, revision++`）并推入 TTS 段队列；若失败按 Q16 A 处理：
    - 尚未发出任何文本/音频：取消生成，清空队列，使用 `reliable` 底稿走完整确定性投递（文字 + 流式 TTS）。
    - 已发出文本/音频：停止生成、取消未播 TTS 段、发送最终 `qiuqiu_reply` 底稿修订（替换字幕）、记录 Trace `realize_stream_fallback`、原因与失败规则/句序号；不再额外合成纠正语音（已播前缀不可撤回；若检测到高风险事实错误，发送底稿纠正文案）。
  - 若流式过程出错（上游断开/超时）按同策略：无已发内容→可用底稿兜底；已有内容→停止并最终修订。
  - 现有整段校验函数与测试保留，确保非流式/锚点路径行为不变；为增量校验新增规则矩阵测试与“失败发生在首句前/后”测试。
- 渐进文本协议：沿用 `event: qiuqiu_reply`，`data` 增加 `streaming`、`revision`、`final`、可选 `fallback`；首句通过校验前不发送任何回复；最终 `final:true` 发送完整权威文本。客户端按 `traceId+deliveryKey` 维护最高 revision，忽略旧包；`final` 到达时替换为最终文本、触发字幕刷新；现有 `receiveReply` 的 `deliveryKey` 去重逻辑改为“首次文本/更高 revision 更新”，避免被中间修订阻塞最终文本。

### 4. 客户端流式播放与打断
- 新抽象 `StreamingAudioPlayer`（Web/Native 条件导入实现）：
  - API：`startStream(metadata)`、`enqueueChunk(meta, pcm)`、`endStream(meta)`、`pause/resume`、`stopWithFade(ms)`、`dispose`，状态流输出 `started/ended/interrupted/blocked/failed` 及播放时钟回调（用于口型同步/漂移修正）。
  - Web：使用 `package:web` 的 Web Audio API（`AudioContext` + `AudioBufferSourceNode`）将 PCM16LE 24kHz 解码为 Float32 并按 `cursorTime` 调度无缝播放；保留用户手势解锁逻辑（首次 pointerdown resume AudioContext），数据源为二进制 chunk 而非整段 data URL；首段开播发送 `started`。
  - Native：基于现有 `flutter_soloud`，优先使用其流式/buffer 能力；若当前版本不支持流式队列，则以每段小 WAV 封装后排队无缝播放（段级流式，仍显著早于整段合成），并由段起始时间/句时长驱动口型；所有平台统一实现 `stopWithFade`（音量渐出后停止）。
  - 队列：按 `traceId/deliveryKey` 维护段与块，按 `segmentIndex/chunkIndex` 排序去重；收到终端/打断后设置 tombstone，丢弃迟到分片并拒绝播放；静音时立即发送 `skipped` 并清空。
- 打断接入：现有 `interrupt` 消息、用户新输入、退出/切换比赛、`AudioQueueClearedSessionEvent` 等路径调用 `stopWithFade` + tombstone；发 `voice_playback interrupted`（若已开始）并通知 Live2D 清除时间线。
- 渐进文本：`_handleLegacyEvent` 中 `qiuqiu_reply` 解析 `streaming/revision/final`，调用 controller 新事件 `ReceiveReplyRevision`（按 revision 与 deliveryKey 去重/替换）；`splitReplyForDisplay` 仍用于最终/当前展示。
- 兼容：保留 `voice_audio` 元数据 + 二进制定长队列现有逻辑（无分片时仍可播）。

### 5. 口型时间线与 Live2D 驱动
- 服务端时间线（`internal/tts/lipsync` 或 `internal/lipsync`）：
  - 帧长 20ms；输入：24kHz PCM16LE bytes、段文本、合并后的词时间戳。输出：`{FrameMs:20, Frames:[]uint8 (0..100), DurationMs:int}`，可选 `Visemes`。
  - PCM 包络：按帧计算 RMS/峰值，映射为 0..100（静音阈值以下为 0；语音动态范围归一化到该段/局部）；上升快、下降慢的非对称平滑；标点/停顿区间（根据词时间戳的间隙或句中标点）强制压低到 0–10；双唇音前可提前 1 帧闭合（基于文本/词时间）。
  - 词时间戳合并：Breeze 每行可能含重复 index、仅部分词或刷新后的 end 时间；按 `index` 保留最新完整记录，过滤 end<=start/超过音频时长的异常值；同一 index 允许多次刷新覆盖。若缺少时间戳，则只用 PCM 包络 + 文本标点切分（按字符占比估算停顿）。
  - 载荷：每段时间线随该段首个 `voice_audio_chunk` 元数据发送（或作为紧凑数组/编码字符串），限制大小（例如每段 ≤ 若干 KB）避免 WS 帧过大；段内后续块继承该时间线，无需重复（实现可在首块携带、后续仅 chunkIndex）。
  - 客户端应用：收到段元数据缓存时间线；段首音频实际开始播放时记录 `playStartClock`，Live2D 以 `(now - playStartClock)` 取帧并设置 `ParamMouthOpenY`（0..1）与可选 `ParamMouthForm`；处理重缓冲/漂移回调修正基线；未收到时间线时使用保守闭合/低幅待机，不随机。
- `live2d.html`：
  - 删除 `Math.random()` 嘴型循环；新增 JS API：`setLipsyncTimeline(payload)`、`startLipsync(segmentIndex, clockOffsetMs)`、`stopLipsync()`、`pauseLipsync()` / `resumeLipsync(clockOffsetMs)`；对 `ParamMouthOpenY/ParamMouthForm` 做 clamp；与现有 `setExpression/performAction/playMotion/setSpeaking` 共存，动作/表情不因口型被覆盖。
  - 内部保持当前模型能力（Cubism core 参数存在则设置；若某模型无该参数则安全忽略并回退到既有参数）。
- 桥接：
  - Web：`live2d_bridge_web.dart` 新增 `sendLipsyncTimeline/start/stop/pause/resume`，通过 iframe `postMessage` 携带 `type`、`traceId`、`deliveryKey`、`segmentIndex`、`timeline`、`clockOffsetMs`；iframe 校验消息类型与当前活动段，忽略旧段/旧 traceId。
  - Native：`Live2dView.evaluateJS` 调用 `window.__qiuqiuLipsync...` 或 `evaluateJavascript` 方法，带同样语义；确保在模型未 ready 时缓存最近命令并在 ready 后重放，断线/打断清理缓存。
  - 现有 `qiuqiu-live2d-state` 消息保持不变，新增消息不破坏旧客户端。

### 6. 可观测性与测试
- `VoiceTraceMetadata` 增加：`TTSProvider`、`Streaming`、`FirstChunkLatencyMS`、`TTSChunkCount`、`TTSByteCount`、`LipsyncFrames`、`TTSSegmentCount`、`FallbackReason`（已有字段保留）；`Cmd/server` 与 delivery 记录填充；Trace 查看器/导播台展示必要字段。
- mock/fake：Go 测试用 `httptest.Server` 模拟 Breeze NDJSON（含半包、重复时间戳、空 audio 行、429、超时、取消）；客户端测试用 mock 流式音频；Playwright 用 `QIUQIU_RUNTIME_TTS=0` 的 mock 流式/或新增测试后端开关，验证 progressive text/chunks/lipsync 桥接与打断清理。
- 真实 Breeze 冒烟：新增/扩展脚本从 `backend/.env` 读取 `BREEZE_API_KEY`（仅本地），调用流式接口测首片延迟/总耗时/时间戳合并，输出脱敏报告到 `artifacts/evals/`；CI 不运行真实调用。

## Risks / Trade-offs

- [Breeze 真实延迟/并发限制导致首音仍慢] → 首句提前切分、最多 2 路预取、并发上限与 429 退避；保留 opt-in 延迟记录，失败降级文字。
- [词时间戳增量语义不一致，口型抖动] → 按 index 合并去重 + 异常过滤；以 PCM 能量包络为主，时间戳仅辅助停顿/双唇；时间线确定性单测覆盖探测到的各种行形态。
- [流式 realizer 导致违规内容提前播出] → 句级先校验且锚点/事实回合不启用增量流式；失败立即停止+底稿替换+Trace，覆盖“已播 vs 未播”两类测试；保留整段校验路径可回滚。
- [客户端流式播放跨平台差异大（Web Audio vs SoLoud）] → 统一 `StreamingAudioPlayer` 接口；Web 自动化 Playwright 覆盖，原生 SoLoud 若流式能力受限则退化为段级 WAV 排队（仍满足流式体验）并做构建/手动验收；保留旧整段路径。
- [分片协议造成消息乱序/重复/积压] → `segmentIndex/chunkIndex` 单调、WS 写锁串行、客户端 tombstone 与去重；限制单连接队列上限与超时清理。
- [投递账本与回执状态回归] → 复用现有状态机与 `deliveryKey` 幂等，分片不单独落账；补充 Go 单测/集成与 Playwright 回归覆盖重复包、重连、打断、静音。
- [`voiceStyle/voiceEnergy` 不再传给 TTS] → 本轮明确接受（Breeze 协议无该参数）；client 仍用 Presentation 做表情/动作，未来若 Breeze 支持再扩展 provider 能力。
- [key 泄露] → key 只从环境/本地 `.env` 读取，日志/测试/报告脱敏，`.env` 已 gitignore。

## Migration Plan

- 配置迁移：在 `backend/.env.example`、`docker-compose.yml`、README 增加 `BREEZE_*` 并移除 `MIMO_VOICE`/MiMo TTS 说明；本地 `backend/.env` 由开发者自行填入 `BREEZE_API_KEY`（不入库）。
- 发布顺序：先部署兼容服务端（新流式消息 + 旧 `voice_audio` 仍被旧/新客户端处理），再发布客户端；旧服务端下新客户端仍可播 `voice_audio`。
- 无数据库 schema 变更：voice 元数据/上下文快照位于现有 JSONB；若需新增 trace 字段用现有 JSONB 扩展。
- 回滚：可关闭/回退客户端新流式路径到旧 `voice_audio` 处理；服务端回退到上一个构建即可，数据无迁移风险。`BREEZE_API_KEY` 删除即自动退化为文字模式。

## Open Questions

- 无阻塞问题。Breeze 真实延迟与音色表现已做过一次本地探测，最终验收记录放到 `artifacts/` 并作为 opt-in 证据；原生 SoLoud 流式细节在实现时验证，若不支持则按设计采用段级 WAV 排队。
