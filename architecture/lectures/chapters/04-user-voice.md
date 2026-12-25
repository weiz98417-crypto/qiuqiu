# 04 用户语音时序｜教师逐字稿

> 配套图：04 用户语音时序。方括号是指图、停顿等教师提示，不必读出。图从上往下表示先后，不表示按比例测量的时延；同一阶段可以重复发生窗口转写和结束咨询。

## 先认识七个参与者：一段声音要跨过哪些责任

同学们，前面我们已经知道谁有权限访问数据，现在来看一次很具体的互动。假设用户正在看球，开口说：“刚才那个球，为什么不算？”我们想做到的当然是听清问题、给出有依据的回答，再让球球用合适的声音和动作回应。但用户可能说到一半停顿，也可能在球球回答时突然补一句：“我说的是前一个球。”这一张图要解释的，就是怎样避免听错结束、答错轮次，以及旧回答继续抢着说。

[沿顶部从左向右指七条生命线。]

第一列是 Flutter 客户端，负责录音、检测说话活动、展示转写文字、播放回应和驱动 Live2D。第二列是 Go 语音连接，它管理 WebSocket 上的音频与控制消息，把录音送去转写，再把结果交给用户回合。连接负责衔接，不负责凭空理解比赛。

第三列 MiMo ASR，把音频变成文字。第四列 EOU 旁车（选配），提供可选的轮次结束判断。ASR 回答“用户说了什么”，EOU 回答“按当前内容看，用户是不是已经说完”。两个问题相关，但绝不能混成一个模型的职责。

第五列“用户回合”，合在一起表达回合执行、调度以及这一次规划，并不是又部署了一个独立服务。第六列“回应交付”，拿到已经形成的回应计划，负责先发文字和表现、再组织音频交付。第七列 TTS 供给，把台词和表演要求变成声音。用户回合与回应交付都是当前 Go 后端中的逻辑职责，下发时仍然通过同一个 Go WebSocket 连接。把它们分列，是为了看清责任和先后顺序。

读时序图时还要记住，纵向留白是排版，不能拿尺子量一次 ASR 花了多少毫秒。图把重复步骤压缩了，运行中可以多次发窗口、更新预览、咨询结束；真正判断延迟，需要测量，不能凭箭头的位置推算。

## 第一阶段：先收声音，再问“是不是说完了”

[指第一条 asr_start / asr_chunk。]

第一步，客户端开始监听时，先用 asr_start 建立这一句的转写会话。自由交谈模式确认用户起音之后，再把 PCM 分片送来；按住说话模式则在用户明确按下后直接传声音，松开就收口。两种交互的结束依据不同，所以不能说所有录音都必须经过 EOU 才能结束。

这里的音频格式是 PCM_s16le，16kHz、单声道。我们把术语拆开：每秒一万六千次采样，每个样本十六位，也就是两个字节，单声道只有一路。粗略算，原始声音每秒约三万两千字节，三十秒大约九十六万字节，还没算消息封装。这个计算让大家知道，音频缓冲和长度限制都有资源依据。服务端当前默认的单句容量按三十秒音频设置，也会检查分片序号，乱序不能当作正常声音直接接进去。

[指 speaking / interrupt 和“取消当前调度与查询”。]

第二、三步是控制信息。客户端检测到用户说话，会报告 speaking；需要抢话时，还会发 interrupt。在自由交谈且球球正在播放时，要先过回声门，避免把扬声器里球球自己的声音当作用户开口。用户主动按键表达的意图，不走同样的回声判断门。

一旦确认为用户抢话，客户端先停本地播放，服务端也会取消当前调度与赛程查询。为什么不等整句转写完再停？因为人一开口，就已经表达了要拿回话语权。如果继续播完旧台词，哪怕最后回答得很准，交互也会像两个人各说各的。这里先处理执行秩序，后面拿到完整文字，再正式建立新回合。

[指 HTTP 窗口、窗口文字和 transcript_partial 三条箭头。]

第四到第六步，服务端累计约一点五秒的新音频，就形成一个 HTTP 转写窗口，向前回看约零点二五秒的重叠。重叠的作用，是减少词句刚好切在窗口边缘时的信息丢失。后面的窗口包含新声音和一点旧声音，返回文字后还要合并，不能直接把每次结果生硬拼起来。

这套实现是用多个 HTTP 窗口组织持续转写体验，不能据此声称底层 ASR 正在通过原生流式协议逐个吐字。收到窗口文字后，Go 把 transcript_partial 发回客户端。partial 的职责是让用户看见识别进展，并给结束判断提供文字；它此时还不是正式提交给 Agent 的新问题。

假设屏幕先出现“刚才那个”，随后变成“刚才那个球为什么不算”。如果每次 partial 都让 Agent 回答，就会产生多个半句回复，还会把后续修正当成全新的问题。因此，预览可以更新，业务轮次不能跟着每一份预览重复启动。

[指 Native turn_query、POST /turn、判定结果、turn_result 四条箭头。]

第七到第十步，是当前 Native 自由交谈的可选结束咨询。有了 partial 文本，而且出现约六百毫秒静默时，客户端可以把当前文字通过 turn_query 交给 Go，Go 再异步转发到 EOU 旁车的 POST /turn。无可用文字时，不会发这一次文本模型查询，而是继续走静默判定链。

当前这里具体用到的是 LiveKit turn-detector，默认版本 v0.4.1-intl，量化 ONNX 文件 model_q8.onnx，约三百九十六 MB。它输入的是文字。Go 现行转发请求只带 text；旁车虽然支持可选上下文，也不能讲成现在已经把完整多轮聊天送进去了。模型的语言阈值有校准及配置逻辑，也不能把旧注释中的某个固定数值当作所有运行环境的事实。

旁车给出结束结论，Go 再以 turn_result 回给客户端。true 允许收口；false 表示当前内容看起来还没说完；null 表示这次判断不可用，继续下探静默规则。false 也有次数等降级约束，不会因为一次否决就无限卡住。查询是异步的，等待模型时，同一个 WebSocket 的音频分片仍然可以继续读。

这里还有一条比模型准确率更基础的规则：结果必须仍属于当前这一句、当前这一次查询，而且文字快照仍然一致。utteranceId 标识这一句，queryId 标识这一句中的某次咨询；超时重询要使用新 queryId，不能只凭“还是同一句”就接收旧结果。用户已经补了后半句，旧文本对应的判断即使刚刚返回，也要作废；迟到的 null 也不能把新查询污染成不可用。上一句的结果更不能拿来结束下一句。这叫处理迟到结果的资格，工程中经常比“成功收到结果”更重要。

[指底部“采集与结束判定”卡片。]

Web 要单独说明。当前 Web recorder 没有接上这条远程 EOU，采用约一千四百毫秒静默收口。按住说话则由松开动作收口。大家不能因为图里出现一个 EOU 服务，就认为所有平台、所有操作都在调用它。

项目另有换成 Smart Turn v3.2 的计划：它约八百万参数，int8 文件约八 MB，输入是音频。当前实际链路使用的仍是前面那套约三百九十六 MB 的文本模型。新模型还要完成离线评测、影子运行和正式切换；接入时也要把输入改成音频，并验证截断效果与耗时。后续 11 会继续讨论这些切换条件。

## 第二阶段：拿到终稿，替换旧回合，再开始规划

[指 asr_finish、完整 PCM 重转写、最终文字和 transcript_final。]

第十一步，客户端确认这一句结束，发送 asr_finish。接下来的第十二步很关键：服务端取消还在执行的 partial 转写，取完整录音重新做一次最终转写。最终文字不是把屏幕上最后一次 partial 原样盖章。完整声音可以提供更连贯的语境，也给合并窗口时的误差一次修正机会。

第十三、十四步，MiMo 返回最终文字，Go 以 transcript_final 更新客户端。终稿仍有可能与预览不同，所以界面需要允许修正，老师演示时也不要把短暂出现的字幕当成系统已经做出的最终决定。

[指“完成回调：提交用户回合”。]

第十五步，转写完成后才提交用户回合。还有一个并发问题值得大家想一想：先说的长句转写慢，后说的短句转写快，能不能谁先返回就先提交？[停顿。] 当前完成回调按会话开始顺序处理，避免两个最终结果仅仅因为外部 ASR 耗时不同，就颠倒用户原本的表达顺序。至于新输入对旧执行的抢占，由接下来的回合管理处理；“转写结果排序”和“允许哪一轮继续执行”是两个问题。

[指“取消旧 replyCtx；interrupt/listening”。]

第十六步，用户回合用用户、比赛和 signalId 组合做去重。这里的标识用来认出同一个业务输入，尤其是失败回退重发时，不能让同一句话被处理两次。随后建立新的执行代次，取消旧 replyCtx，并给客户端发 interrupt/listening，让界面进入听取用户的状态。

刚才起音时已经取消过一次，为什么这里还要取消？起音阶段处理的是尽早停播放、停调度和停查询；终稿阶段才有资格建立完整的新用户回合，并替换旧回答的执行上下文。两个动作发生在不同时间，解决不同范围的问题。

取消上下文是协作式机制。旧 LLM 请求或旧查询即使晚返回，后续路径也要检查它是不是还有效，不能接着下发旧回答。已经发到网络或已经被用户听见的内容，不能靠一个 cancel 逆向撤回；所以本地停播、服务端取消和交付前检查需要共同作用。

[指 SubmitUser 后规划。]

第十七步，先调用 SubmitUser，让用户任务占据合适的调度位置，再在调度回调里读取当前设置与事实、进行规划；只有非空台词才进入回应交付。请记住这里的顺序：用户轮次先提交调度，再规划。下一张图中的主要赛事路径，则通常先规划出需要说的话，再进入主动队列。两条路使用调度器，不等于规划发生在同一个时间点。

01 已经解释了 Director、Guard 和关系状态，这里不再把它们全部展开。我们只保留它们与时序有关的结果：规划可能生成回答，也可能得到空台词而跳过交付；旧回合如果已经取消，不能因为规划终于返回就重新夺回话语权。

## 第三阶段：文字先发，声音随后，各自确认

[指 qiuqiu_reply。]

第十八步，回应交付通过 Go WebSocket 发送 qiuqiu_reply，其中带文字和表现相关内容。这一步先发生，可以让用户先看到系统的回应。前面图里的 TurnPlan 到这里开始变成可观察的客户端动作，但“服务器写出成功”还不能替代“界面已经展示”。

[指“台词与表演指令 → 整段合成”和“整段音频／失败保留文字”。]

第十九、二十步，台词、表现计划和沟通动作形成 TTS 表演要求，再进行整段语音合成。当前主交付路径把一整段台词交给 TTS，以保留前后连贯的韵律。用户先看到文字，声音要等整段音频就绪后才能收到。因此，等待语音合成时，界面已经可以先给出文字反馈。

TTS 供给有 cloud、local、local_first 三种策略，分别表达走云端、走本地或本地失败后回云端等供给选择；实际可用性还取决于配置和装配。当前云端是 MiMo，可选接入本地供给。代码里能接本地，不证明这台机器或线上已经部署了本地模型。

如果 TTS 失败，已经成功发出的文字可以保留。这是按输出通道做降级：语音不可用，不必把已经可读的回答也抹掉。如果回合已经取消，则要阻止后续交付，不能再以“文字都发过了”为由强行补上过时音频。

[指 voice_audio + 二进制。]

第二十一步，Go 先发 voice_audio 元信息，再发对应音频二进制，两者在同一个 writer 锁里配对发送。想象两个任务同时下发 A、B 音频，如果元信息和二进制被交错，客户端可能拿 A 的说明去解释 B 的声音。因此加锁不只是避免程序报错，也是在维护消息组合的业务含义。

客户端的 Live2D 口型跟随实际播放起止；表情和动作可以随先前收到的表现计划更新，不能说所有表现都在等音频。这也不是服务器已经把一整段嘴型动画算完后传回来。模型生成、媒体传输、播放器和角色表现各有自己的执行时间，配合起来才是用户看到的完整体验。

[指最后“显示与播放回报 · 08”。]

第二十二步画在最后，是把返向接口集中展示，不表示所有回报都要等音频播完。reply_displayed 在文字实际显示后就可以发出，不等待 TTS；voice_playback、playback_result 等播放相关回报，则按播放器各自的生命周期发送。不能把一条合示箭头读成“播放完成后一次性上报全部状态”。

这里我们只得出一个判断方法：发送成功、展示成功、开始播放和播放完成，都需要各自的证据。更细的状态推进、去重和恢复规则属于后续 08；今天不把整套投递状态机塞进这张图。

## 三个边界：出错之后，哪些话还能说

[指底部“抢占与失败回退”卡片。]

第一，partial 某个窗口失败，有时属于可恢复错误，不应立刻把整句再发一遍。终稿失败或持续转写不可用时，如果客户端仍保有完整录音，可以用同一个 signalId 走整段 user_speech 回退。标识复用配合服务端去重，避免原路径迟到时又多答一次。没有可用录音、或者发送失败，就不能说“已经成功兜底”。

第二，断线不代表旧分片流可以随意续上。客户端会处理仍可用的整段缓存，等待重连后的适用回退；它不是恢复旧流里的所有执行状态。讲恢复能力时，必须说清恢复的是什么、输入是否还在、是否仍属于同一个业务信号。

第三，合法音频分片和最终 PCM 还可以进入气氛分析、用户语音情绪等旁路。这些旁路不应阻塞主 ASR；它们有代码路径，也不能推断所有部署都已开启情绪偏置。我们在 01 讲过，情绪信息可以影响表达，但不能替代事实或发言资格。

## 课堂推演与下一张图

现在做一个两轮场景。球球正在解释刚才的判罚，用户开口说：“等等。”[停顿。] 此时应该先停本地播放，并通知服务端取消当前调度和查询，而不是等到完整问题转写完。用户接着说：“我问的是前一个进球。”终稿提交后，旧 replyCtx 被替换，新的用户任务先进入调度，再规划；即使旧解释的 TTS 此时才返回，也不该接着播放。

再问一个问题：EOU 不可用，用户就永远说不完了吗？[停顿。] 不会。当前有 null 下探静默链等降级；Web 本来就使用自己的静默收口，按住说话还可以明确松开。可选模型应增强体验，不能让基本交互完全依赖某一次模型调用。

最后请大家沿图说出三句话：partial 是预览和结束咨询的输入，final 才提交用户问题；用户任务先占据调度位置，再做当次规划；文字、声音和播放确认分别发生，不能互相代替。

这张图讲的是“用户现在开口了”。下一张 05 换一个起点：用户没有新开口，比赛事件、提醒或已完成的查询为什么会让球球再说话？我们重点看触发资格与调度差异，不再重复麦克风、ASR 和 TTS 的整条流程。

## 教师备查：覆盖与源码

本章覆盖 7 个参与者、22 条消息、3 个阶段和全部 3 张导读。讲授时不必念出源码路径。示例是教学假设，不是对某场比赛或线上环境的实测陈述。

| 图中对象／消息 | 真实源码依据及核查内容 |
| --- | --- |
| Flutter 客户端；1、2、7、11、21、22 | [streaming_transcription.dart:65](E:/Documents/球球/qiuqiu-master/client/lib/services/streaming_transcription.dart:65) 建会话及分片；[turn_detector.dart:447](E:/Documents/球球/qiuqiu-master/client/lib/services/turn_detector.dart:447) 无文本不查及独立查询；[turn_detector.dart:499](E:/Documents/球球/qiuqiu-master/client/lib/services/turn_detector.dart:499) 迟到结果资格核验；[match_screen.dart:927](E:/Documents/球球/qiuqiu-master/client/lib/screens/match_screen.dart:927) 播放及 Live2D；[session_execution.dart:150](E:/Documents/球球/qiuqiu-master/client/lib/services/session_execution.dart:150) 展示回报。 |
| Go 语音连接；3、6、14、15 | [watchconnection.go:606](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:606) 转写装配；[watchconnection.go:927](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:927) 起音取消；[transcription.go:184](E:/Documents/球球/qiuqiu-master/backend/cmd/server/transcription.go:184) 发出转写结果；[transcription.go:242](E:/Documents/球球/qiuqiu-master/backend/cmd/server/transcription.go:242) 按会话开始序回调。 |
| MiMo ASR；4、5、12、13 | [session.go:12](E:/Documents/球球/qiuqiu-master/backend/internal/asr/session.go:12) 窗口及容量；[session.go:133](E:/Documents/球球/qiuqiu-master/backend/internal/asr/session.go:133) 取消 partial、完整录音终稿；[main.go:885](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:885) ASR 供给装配。 |
| EOU 旁车；8、9、10 | [turn_relay.go:82](E:/Documents/球球/qiuqiu-master/backend/cmd/server/turn_relay.go:82) HTTP 只转发 text；[turn_relay.go:169](E:/Documents/球球/qiuqiu-master/backend/cmd/server/turn_relay.go:169) WS 成功与 null 回包携带对应 queryId；[app.py:36](E:/Documents/球球/qiuqiu-master/backend/cmd/turn-sidecar/app.py:36) LiveKit ONNX；[download.mjs:26](E:/Documents/球球/qiuqiu-master/scripts/turn-model/download.mjs:26) 版本及模型文件。 |
| 用户回合；16、17 | [user_turn_execution.go:68](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_execution.go:68) 去重、代次、取消、SubmitUser、回调规划；[scheduler.go:202](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:202) 用户调度。 |
| 回应交付及 TTS；18、19、20、21 | [response_delivery.go:274](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/response_delivery.go:274) 文字先发和整段合成；[tts_style.go:15](E:/Documents/球球/qiuqiu-master/backend/cmd/server/tts_style.go:15) 表演指令；[supply.go:118](E:/Documents/球球/qiuqiu-master/backend/internal/tts/supply.go:118) 三态供给；[ws_context.go:25](E:/Documents/球球/qiuqiu-master/backend/cmd/server/ws_context.go:25) writer 同锁配对。 |
| 平台差异、按键及回退 | [web_recorder.dart:110](E:/Documents/球球/qiuqiu-master/client/lib/services/web_recorder.dart:110) 远程 EOU 未接；[client/web/index.html:136](E:/Documents/球球/qiuqiu-master/client/web/index.html:136) 1400ms 静默；[vad_service.dart:285](E:/Documents/球球/qiuqiu-master/client/lib/services/vad_service.dart:285) 按键传 PCM；[streaming_transcription.dart:174](E:/Documents/球球/qiuqiu-master/client/lib/services/streaming_transcription.dart:174) 可恢复错误；[match_screen.dart:834](E:/Documents/球球/qiuqiu-master/client/lib/screens/match_screen.dart:834) 同 signalId 整段回退。 |
| 气氛／用户语音情绪旁路及换代 | [watchconnection.go:1079](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:1079) 音频分片旁路；[watchconnection.go:635](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:635) 终稿 PCM 旁路；[tasks.md](E:/Documents/球球/qiuqiu-master/openspec/changes/smart-turn-v32/tasks.md) Smart Turn 评测、影子与切换待完成。 |
