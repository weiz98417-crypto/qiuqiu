## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

序列图模式不支持仓库引用字段及 `--repo-root`，源码依据保存在下文人工核查记录；自动图形校验不替代源码语义核查。图中为 7 个参与者、22 条消息、3 个阶段与 3 张导读。

## 唯一问题与阅读方式

本图回答“用户说一句话后，步骤何时发生，如何打断旧回合”。纵向是步骤先后示意，非逐帧延迟刻度。asr_start 与 asr_chunk 在首条消息合示：监听先建会话，自由交谈确认起音后传分片；按住说话直接传 PCM。窗口转写与 EOU 咨询可反复发生，咨询并不阻塞同连接的 ASR 分片。

“用户回合”合组回合执行、调度与当次规划，并非独立进程。实际顺序是按 user+match+signal 去重、取消旧 replyCtx、回 interrupt/listening、SubmitUser、回调中规划、非空台词进入交付。起音的 user_activity:speaking / interrupt 则先取消当前调度与赛程查询。自由交谈播放期抢话受回声门约束，按键的显式意图不走该门。

交付至客户端的两条箭头注明“经 Go WS”，表示逻辑交付及 WS sink，不是交付服务另开直连。qiuqiu_reply 先带文字与表现，TTS 随后整段合成；voice_audio 元信息与二进制由 writer 同锁发送。音频下发不等于播放完成。底部合示显示与播放回报，仅表示返向接口；reply_displayed 在实际显示后即可上报，不等待 TTS，播放回报按播放器生命周期另行发送。

鉴权归 03，决策内部归 01，供给及部署归 02/07，8MB 模型切换资格归 11，回执七态及恢复归 08，赛程补答等主动分支归 05。本图保留这些接口和差异，不重复详细流程。

## 对照真实源码的关键依据

| 参与者 | 已核查的源码与职责 |
| --- | --- |
| Flutter 客户端 | [streaming_transcription.dart:65](E:/Documents/球球/qiuqiu-master/client/lib/services/streaming_transcription.dart:65)：start/chunk/finish 及递增序号；[turn_detector.dart:470](E:/Documents/球球/qiuqiu-master/client/lib/services/turn_detector.dart:470)：无 partial 文本直接下探、过期结果过滤；[match_screen.dart:925](E:/Documents/球球/qiuqiu-master/client/lib/screens/match_screen.dart:925)：播放生命周期与 Live2D 口型。 |
| Go 语音连接 | [watchconnection.go:606](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:606)：转写装配及完成回调；[transcription.go:184](E:/Documents/球球/qiuqiu-master/backend/cmd/server/transcription.go:184)：partial/final 发给客户端，再交付完成回调；[transcription.go:242](E:/Documents/球球/qiuqiu-master/backend/cmd/server/transcription.go:242)：完成回调按会话开始序处理。 |
| MiMo ASR | [session.go:12](E:/Documents/球球/qiuqiu-master/backend/internal/asr/session.go:12)：默认 1.5s 新窗口、0.25s 重叠、30s 上限；[session.go:133](E:/Documents/球球/qiuqiu-master/backend/internal/asr/session.go:133)：finish 取消在途 partial，完整录音重转写；[main.go:885](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:885)：现役装配 mimo-v2.5-asr。 |
| EOU 旁车 | [turn_relay.go:82](E:/Documents/球球/qiuqiu-master/backend/cmd/server/turn_relay.go:82)：POST /turn 只发 text；[app.py:36](E:/Documents/球球/qiuqiu-master/backend/cmd/turn-sidecar/app.py:36)：现役 LiveKit 文本 EOU ONNX；[download.mjs:26](E:/Documents/球球/qiuqiu-master/scripts/turn-model/download.mjs:26)：默认 v0.4.1-intl，model_q8.onnx。 |
| 用户回合 | [user_turn_execution.go:68](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_execution.go:68)：去重、取消、interrupt、SubmitUser、规划与交付；[user_turn_adapter.go:34](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_adapter.go:34)：已转写入口与 nil synthesizer；[scheduler.go:202](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:202)：用户优先及取消。 |
| 回应交付 | [response_delivery.go:274](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/response_delivery.go:274)：先 DeliverReply，303 整段合成，336 DeliverAudio；[response_delivery.go:29](E:/Documents/球球/qiuqiu-master/backend/cmd/server/response_delivery.go:29)：WS sink 的 qiuqiu_reply 与 voice_audio；[ws_context.go:25](E:/Documents/球球/qiuqiu-master/backend/cmd/server/ws_context.go:25)：元信息及二进制同锁配对、取消检查。 |
| TTS 供给 | [tts_style.go:15](E:/Documents/球球/qiuqiu-master/backend/cmd/server/tts_style.go:15)：台词、表现与沟通动作形成表演指令；[supply.go:118](E:/Documents/球球/qiuqiu-master/backend/internal/tts/supply.go:118)：cloud / local / local_first 三态；[main.go:888](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:888)：云 MiMo 与可选本地供给装配。 |

专项边界也已核查：

- [web_recorder.dart:110](E:/Documents/球球/qiuqiu-master/client/lib/services/web_recorder.dart:110) 的 attachTurnModel 为空；[client/web/index.html:136](E:/Documents/球球/qiuqiu-master/client/web/index.html:136) 的 Web 收口为 1400ms。
- [vad_service.dart:285](E:/Documents/球球/qiuqiu-master/client/lib/services/vad_service.dart:285) 的按键模式直接传 PCM；[vad_service.dart:408](E:/Documents/球球/qiuqiu-master/client/lib/services/vad_service.dart:408) 手动松开收口。EOU/静默链用于自由交谈。
- [streaming_transcription.dart:174](E:/Documents/球球/qiuqiu-master/client/lib/services/streaming_transcription.dart:174) 区分 recoverable partial 错误与回退；[match_screen.dart:834](E:/Documents/球球/qiuqiu-master/client/lib/screens/match_screen.dart:834) 缓存整段 user_speech 回退复用 signalId。无可用缓存或发送失败时不能声称已成功回退，断线不续传旧流。
- [match_session_controller.dart:920](E:/Documents/球球/qiuqiu-master/client/lib/services/match_session_controller.dart:920) 的抢话与本地播放暂停；[watchconnection.go:927](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:927) 的起音取消；[session_execution.dart:150](E:/Documents/球球/qiuqiu-master/client/lib/services/session_execution.dart:150) 的展示回报。
- [tasks.md](E:/Documents/球球/qiuqiu-master/openspec/changes/smart-turn-v32/tasks.md) 的离线评测、影子运行和切换尚未完成，8MB Smart Turn v3.2 不能标为现役。
- 合法音频分片及终稿 PCM 的气氛/用户语音情绪旁路见 [watchconnection.go:1079](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:1079) 与 [watchconnection.go:635](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:635)。

三路只读审计覆盖客户端、服务端、下行交付。独立候选复核发现并修正“partial 错误也回退整段”“无文本也咨询 EOU”“按住说话未区分”三处条件；主链方向和顺序无其他必须修正项。图为源码现状描述，不声称某个线上环境启用了所有选配能力。
