# Spec Delta

## Purpose

让球球的语音回复从“整段生成、整段播放”升级为基于 BreezeBlue 的分句流式合成与投递，在保持事实安全校验、投递账本幂等和旧客户端兼容的前提下显著降低首音延迟并支持可靠打断与兜底。

## ADDED Requirements

### Requirement: Breeze TTS is the sole speech provider
服务端 SHALL 仅通过 BreezeBlue 流式 TTS 接口合成语音，并使用环境变量 `BREEZE_API_KEY`、`BREEZE_BASE_URL`、`BREEZE_TTS_MODEL`、`BREEZE_TTS_LANGUAGE`、`BREEZE_TTS_VOICE` 配置（默认 base URL `https://api.breeze.blue`、模型 `breeze-tts-2`、语言 `zh`、音色 `voc_d7fhsuhdaptx`）。MiMo TTS 客户端、`MIMO_VOICE` 与相关请求 MUST 被移除。`BREEZE_API_KEY` 缺失/为空、Breeze 返回失败或重试耗尽时，系统 MUST 保留已投递的文字回复并记录 TTS 降级原因，MUST NOT 调用 MiMo 或其他第二供应商兜底。

#### Scenario: Configured Breeze streams PCM16 audio
- **WHEN** `BREEZE_API_KEY` 已配置且回复需要语音
- **THEN** 服务端向 Breeze 的 `/v1/text-to-speech/{voice}/stream/with-timestamps?output_format=pcm` 发送包含 `text`、`model_id`、`language_code` 的请求，并将返回的 24kHz 单声道 PCM16LE 分片按流式协议下发

#### Scenario: Missing key falls back to text only
- **WHEN** 服务端没有配置 `BREEZE_API_KEY`
- **THEN** 用户仍能收到完整文字回复，系统记录 `tts_fallback` 原因且不发起任何 TTS 网络请求、不产生音频帧

#### Scenario: Breeze failure never invokes a second TTS provider
- **WHEN** Breeze 连续返回 5xx/429 并在重试耗尽后失败，或返回空音频/非法 NDJSON
- **THEN** 服务端停止该回复的 TTS、保留文字与降级状态，且不会向 MiMo 或其他 TTS 供应商发起请求

### Requirement: Replies are synthesized and delivered incrementally by sentence
当回复文本已通过校验/确定后，服务端 SHALL 将文本切分为句子/短句并逐段送入 Breeze 流式 TTS，使第一段音频 SHALL 在整条回复尚未全部合成完成前开始下发。首句在达到最小长度（默认 10 个字符）并遇到逗号/顿号时 MAY 提前切分为首个短句以降低首音延迟。服务端 MUST 保证同一条回复的分段音频按原顺序下发；同一时间对 Breeze 的并发流请求 MUST 不超过 2 个（可配置上限但不得超过 2 的 Breeze 限制），并在 429 时执行退避重试。客户端断开、打断或投递被取消时，服务端 MUST 中止所有未完成的 Breeze 请求与队列。

#### Scenario: First audio arrives before later sentences are synthesized
- **WHEN** 一条通过校验的三句回复进入流式合成
- **THEN** 第一句的音频分片在第三句尚未完成合成时已开始下发，且分段顺序与文本顺序一致

#### Scenario: First clause early split
- **WHEN** 首句超过最小长度并包含逗号，例如“球进了！这脚传球太漂亮了，你看这个跑位。”
- **THEN** 首段 TTS 请求只包含第一个可独立表达的短句，后续短句继续按序合成

#### Scenario: Ordering is preserved under concurrent prefetch
- **WHEN** 第二句已提前完成合成而第一句仍在合成
- **THEN** 服务端按第一句、第二句的顺序下发 `segmentIndex`，客户端不会先收到第二句

#### Scenario: Breeze concurrency capped at two
- **WHEN** 一条回复触发三个以上待合成短句
- **THEN** 同时进行中的 Breeze 流式请求不超过 2 个；第 3 个短句等待前序完成或收到 429 后按退避重试，最终顺序不变

#### Scenario: Interrupt or disconnect aborts upstream
- **WHEN** 用户在音频播放中触发打断，或 WebSocket 连接关闭
- **THEN** 服务端取消该回复上下文中所有未完成的 Breeze HTTP 请求与待发分段，不再向该连接写出后续音频

### Requirement: Streaming WebSocket protocol is ordered, keyed, and backward compatible
服务端 SHALL 在现有 WebSocket 上新增以下消息且保持旧消息兼容：

- `voice_stream_start`：包含 `traceId`、`deliveryKey`、`mime`（`audio/pcm;rate=24000;format=s16le`）、`sampleRate`、`channels`、`encoding`、`source`、可选 `eventId` 与段落计数信息。
- `voice_audio_chunk`：先发送 JSON 元数据（`traceId`、`deliveryKey`、`segmentIndex`、`chunkIndex`、`startMs`、`durationMs`、`finalChunk`，可选 `lipsync` 时间线），随后紧跟该分片的二进制 PCM 帧。
- `voice_stream_end`：包含 `traceId`、`deliveryKey`、`segments`、`totalBytes` 与结束状态。

同一条回复的所有消息 MUST 共享相同 `traceId` 与 `deliveryKey`；`segmentIndex` 与 `chunkIndex` 必须单调递增且无重复。客户端 MUST 丢弃在打断/终态之后到达的迟到分片、重复分片或不可解析分片，并按 `segmentIndex/chunkIndex` 顺序播放。现有整段 `voice_audio` 消息 MUST 继续被客户端接受以兼容旧服务端/非流式路径；现有 `voice_playback` 回执（`started/ended/interrupted/skipped/blocked/failed`）MUST 继续作为播放结果契约。静音（`soundEnabled=false`）时客户端 MUST 回复 `skipped` 并忽略后续音频分片。

#### Scenario: Ordered streaming playback on client
- **WHEN** 客户端依次收到 `voice_stream_start`、若干 `voice_audio_chunk`（每块带递增索引）与 `voice_stream_end`
- **THEN** 客户端按顺序排队并播放 PCM 分片，在首片开始播放时发送 `voice_playback started`，全部播放完成后发送 `ended`

#### Scenario: Late or duplicate chunks are ignored
- **WHEN** 客户端已因用户打断清理该 `traceId` 的队列，随后又收到迟到的同一 `traceId` 分片
- **THEN** 客户端忽略该分片，不重新创建播放任务、不发声、不改变当前界面状态

#### Scenario: Muted client skips audio
- **WHEN** 用户关闭声音但收到一条需要语音的回复
- **THEN** 客户端不播放任何 PCM 分片，向服务端发送 `voice_playback skipped`，服务端停止该回复的后续音频合成或下发

#### Scenario: Legacy full-audio message remains playable
- **WHEN** 客户端收到旧的 `voice_audio` 元数据与整段二进制音频
- **THEN** 客户端仍按现有路径播放并回传播放状态，不被新协议破坏

#### Scenario: Delivery idempotency is preserved
- **WHEN** 重连恢复或重复触发同一 `deliveryKey` 的投递
- **THEN** 服务端不重复发送已完成或已终态的音频，投递账本保持单一终态，不因分片数量产生重复投递记录

### Requirement: Streaming realizer validation preserves expression safety
对由 LLM realizer 生成的非事实回合，服务端 SHALL 使用流式 token 生成并在句子边界执行增量校验；每个句子只有在通过该句可判定的规则后才能进入展示/ TTS 队列。句级校验 MUST 覆盖现有禁用语、禁止话题、调侃/称呼/脏话/侮辱、禁止新增赛事实体/球员、问句许可等规则；累计校验 MUST 覆盖最大句数/字数、问句数量、必需锚点、重复短语与 presence-only/不信反应上下文等规则。带非空 `RequiredAnchors` 或事实模式为 `deterministic/anchored` 的回合，以及所有确定性事实路径，MUST 不启用流式增量校验，继续走现有整段校验或确定性回复。

校验失败时：

- 若尚未下发任何文本/音频，服务端 MUST 使用现有确定性底稿替换整条回复并按正常路径投递（文字 + 流式语音）。
- 若已有文本或音频下发，服务端 MUST 立即停止后续生成与未播音频（淡出），发送以确定性底稿为内容的最终回复文本修订并记录 Trace 失败原因与失败句序号；已经播放的前缀不可撤回。若失败涉及高风险事实错误（正常应被句级规则提前拦截），MUST 触发安全纠正文本，不能继续后续生成。

#### Scenario: Valid streaming sentences are released progressively
- **WHEN** realizer 流式返回三个句子且每句都通过句级规则，累计字数与句数未超限
- **THEN** 每句完成后依次进入文本修订与 TTS 队列，无需等待最后一句生成完成

#### Scenario: Forbidden sentence is blocked before TTS
- **WHEN** realizer 第二句包含禁用称呼或禁止话题，而第一句已通过校验但尚未开始播放
- **THEN** 第二句不会进入 TTS 或展示；服务端丢弃已排队内容，改用确定性底稿替换整条回复并正常投递

#### Scenario: Late validation failure stops audio and corrects text
- **WHEN** 第一句已通过校验并开始播放后，第二句触发累计字数超限或禁止新增赛事实体
- **THEN** 服务端立即取消后续生成与音频分片，发送包含确定性底稿的最终回复修订，Trace 记录失败规则与句序号，客户端用最终修订替换字幕且已播放的首句不被重播

#### Scenario: Anchored and factual replies do not stream unvalidated
- **WHEN** 回合属于比分/事件/球员等事实路径，或 realizer 请求带有必需事实锚点/事实模式
- **THEN** 服务端不把未完成整段校验的模型 token 送入 TTS，按现有确定性路径或整段校验后的回复流程执行

### Requirement: Progressive reply text updates are versioned and replaceable
服务端 SHALL 通过现有 `event: qiuqiu_reply` 数据字段以增量修订方式发送校验通过的文本：包含 `streaming: true`、单调递增的 `revision` 与 `final` 标识；最终修订 MUST 包含完整权威文本。客户端 MUST 对同一 `traceId/deliveryKey` 只应用更高 `revision` 的文本并忽略重复/过期修订；收到 `final: true` 的底稿替换修订时 MUST 立即替换当前字幕，并保持 `deliveryKey` 去重语义。

#### Scenario: Progressive revisions update subtitle
- **WHEN** 服务端依次发送 `revision:1, final:false` 的第一句与 `revision:2, final:true` 的完整文本
- **THEN** 客户端先显示第一句，再以完整文本更新；重复到达的 `revision:1` 不会覆盖 `revision:2`

#### Scenario: Final fallback replaces displayed text
- **WHEN** 服务端在流式校验失败后发送 `final:true` 的确定性底稿修订
- **THEN** 客户端用该修订替换正在显示/已显示的部分文本，并保留同一 `traceId` 以关联播放回执与 Trace

### Requirement: Voice streaming trace and latency evidence
Trace 的 `voice` 元数据 MUST 记录 TTS provider（Breeze）、是否流式、首片延迟（毫秒）、音频字节数/分片数、口型时间线帧数、降级/失败原因；媒体投递账本 MUST 记录流式音频状态变化而不为每个分片重复写入独立交付记录。真实 Breeze 冒烟 MUST 为显式 opt-in（需要本地 key）并在 `artifacts/` 留下首片/总耗时记录，日志、报告与产物 MUST NOT 包含 API key。

#### Scenario: Voice trace captures streaming metrics
- **WHEN** 一条回复通过 Breeze 流式合成并开始播放
- **THEN** 对应 Trace 的 `voice` 字段包含 provider、streaming、firstChunkLatencyMs、byteCount 与降级原因（如有）

#### Scenario: Real Breeze smoke is opt-in and redacted
- **WHEN** 未显式启用真实供应商评测
- **THEN** CI 与常规测试只使用 mock/fake 流式响应，不发起外部 TTS 请求；启用后产物记录延迟与配置摘要而不写出 key
