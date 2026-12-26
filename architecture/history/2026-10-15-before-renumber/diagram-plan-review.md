# 球球架构图集分工复核与交付状态

复核日期：2026-10-14；05 及源码修复验收延续至 2026-10-15。源码目录：`E:/Documents/球球/qiuqiu-master`。
当前 `master` 提交：`435659041130602fab09a4a23ac6c9be110d5550`，`feat: complete stage2 execution and domain recovery`。

本稿记录图集分工及逐张交付状态，未完成图仍是修改方案。此次检查了全部 15 份 Archify JSON、架构 README、Structurizr 模型，并回查运行装配、事实发布、决策、记忆、交付、隐私、部署及评测配置。证据说明代码和配置的现状，不声称这些服务均已在某个线上环境启动。

## 分工调整

建议从 15 张收敛为 **11 张现状主图 + 1 张演进附录**。合并三组重复视图，重用 05 补上记忆专题。模块名称可以在多图出现，用于定位；同一段详细流程、状态规则或解释只在一张图展开，其他图保留入口、出口和下钻引用。

| 图 | 处理 | 唯一要回答的问题 | 详细内容的边界 |
| --- | --- | --- | --- |
| 00 总览 | 保留完整覆盖，并吸收 01 的外部边界 | 用户、运营、球球系统和外部能力如何关联？ | 主要业务能力、系统边界、关键联系和专题导航完整保留；仅将重复的决策分支、回执、恢复、模型迁移细节移到对应专题。 |
| A1 陪伴决策 | 修正并收缩 | 一次输入如何变成台词约束、表现计划或静默决定？ | 意图分支、只读事实、人味运行时的持续关系与情绪状态、画像信号、可选生成与校验；展开赛事触发衰减及适用反馈。调度交付作为接口，任务执行、TTS、投递终态移出。 |
| A2 技术模块与依赖 | 合并 A2-L 和 A2-M | 当前代码中，谁负责什么，模块之间怎样依赖？ | 按真实包和服务职责分组，标出读写及调用关系，明确 relationship 的人味内核归属并下钻 A1；不重复状态规则，不画硬件或部署副本。 |
| A3 身份、权限与用户数据生命周期 | 重定位 | 谁可以访问或修改哪些数据，删除后如何阻止数据回来？ | 匿名与账号凭证、用户及运营权限、导出、删除栅栏、断连、本地与远端清理及核验；事实和投递恢复各归专题。 |
| 03 用户语音时序 | 保留，重写 | 用户说一句话后，步骤何时发生，如何打断旧回合？ | 采集、VAD/结束判定、转写、用户抢占、决策黑盒、文字与表现先发、整段 TTS、客户端播放；不展开鉴权、决策内部或投递状态机。 |
| 04 主动触发与调度 | 已交付工作流，赛事为主线 | 非用户新话轮如何触发回应，哪些走规划，哪些绕行？ | 赛事事件主线及观察补答、提醒、话题恢复的分支；标清规划与调度先后、独立表现出口及微反应旁路。初见及赛程补答作为入口差异注记，不各铺一条完整链；提醒按类别准备赛前或复盘文案。 |
| 05 长期记忆、反思与球友手记 | 重用旧编号，新增独立主题 | 记忆从何而来，如何综合、存储、读取和恢复？ | 回合素材与交互账本补采、反思任务及检查点、Memobase/本地画像、独立瞬间索引及召回/成册出口、提醒与话题簿、手记事实及画像口味来源；当次决策与融合细节归 A1，主动投递归 04，删除过程归 A3。 |
| 06 当前服务与部署拓扑 | 吸收 02 | 哪些是进程或服务，数据和依赖实际放在哪里？ | Go 单进程、静态前端、主 PostgreSQL/Redis、独立 Memobase 及专用 PostgreSQL/Redis、独立删除登记卷、已配置的选配服务；不展开 Go 内部调用。 |
| 09 投递状态与回执契约 | 改为状态专题 | 发出、展示、播放和过期分别意味着什么？ | 投递七态、关联标识、三类回执、迟到实报、去重与有限文字恢复；不再重画 ASR→决策→TTS。 |
| 10 事实资格与发布恢复 | 收缩并纠错 | 什么可以成为公开事实，修订或发布失败如何处理？ | 候选/冲突/确认/调和/撤销、公开资格、事实事务与 Outbox、版本失效检查、失败重试和受控重入队；分别呈现事实状态与发布状态，不能混成一条状态链。 |
| 11 证据、观测与评测 | 收缩并纠错 | 如何解释一次决策、定位故障和检验变更？ | 三类账本及查询投影、OpsStream、只读 MCP、Grafana、CI 评测与受控操作入口；不重讲媒介执行或回执状态，不虚构自动告警→回滚。 |
| 07 演进附录 | 从现状阅读顺序移出 | 哪些能力还在验证或等待部署决策？ | 只保留有代码、设计文档、OpenSpec 或 ADR 依据的未完成项和切换条件，包括完整连续动态表演编排及语音模型迁移；删除无决策依据的固定 CDN/WAF、独立事件 Worker、托管拓扑承诺。 |

01、02、A2-L 不再作为独立交付图；确认后调整图集入口、README 和 Structurizr 的重复及错误事实。旧文件目前没有删除。

## 为什么需要改变原规划

- 00 已包含 A1 决策、03 语音顺序、09 回执恢复、A3 删除和 07 模型换代的长说明；01 又将统一接入、决策、表现重新串一遍。总览应帮助定位专题，不能成为所有专题的缩小复述。
- A2-L 把实时→认知→陪伴→表达→数据画成单向层级，A2-M 再把同一批职责串成蛇形流程。它们没有提供两种足够独立的解释，还误导读写权限和实际执行顺序。合并后的 A2 只画静态职责及真实依赖。
- 02 混用了 Go 内部逻辑模块与独立容器，06 再次展示 Go、Redis、PostgreSQL 和外部服务。合并后只保留实际服务/进程边界，内部模块交给 A2。
- 03、09、11 都展开生成、交付和客户端播放；A3、05、10 都展开事实、Outbox 和恢复。调整后分别拥有时序、投递状态、证据观测、权限删除、记忆综合、事实发布这些不同关系。
- 已完成的 A1 也须收缩。任务绕行只保留决策边界提示，任务怎么被触发、调度和交付归 04；七态、迟到回执与恢复资格归 09。

## 源码纠错及缺口

### 人味运行时保留，完整动态进行时仍有未实现部分

`relationship.Director` 已通过 `WithDirector` 装配到陪伴智能体，保留跨场关系阶段、边界、修复、共同瞬间及场内五维情绪，产出台词约束与独立表现。旧并行生成链的移除不等于人味运行时被删除。之前新图虽然覆盖了部分能力，但缺少名称和持续状态含义；本轮已在 A1、A2 明确补充。

情绪衰减由新赛事信号触发，按已过时间计算；用户回合、播放反馈以及客户端闲置档位重选不会重新计算这一衰减。当前有表现保持与闲置表现选择，不能据此宣称完整连续动态表演编排已上线。该未实现部分由 07 演进附录承接，07 本身仍未重新交付。

A1 展开实际状态对沟通动作、情绪、独立表现及反馈的作用；A2 只标明人味内核归属及装配，并下钻 A1。03 保持用户语音时序边界，不重复人味状态规则。本轮未改 00 或其他专题。

证据：[Director 装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:521)、[关系状态](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/types.go:136)、[状态与决策更新](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/director.go:123)、[赛事触发](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:91)、[情绪衰减](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/affect.go:53)、[运行时设计](E:/Documents/球球/qiuqiu-master/docs/humanity-runtime-technical-design.md:19)、[动态编排尚未上线](E:/Documents/球球/qiuqiu-master/docs/球球全套资料/4.产品设计/32-情绪动力学与Live2D表演编排设计.md:493)。

### A1 漏了画像对决策的影响

当前图只有长期记忆到台词生成的边。实际比赛输入还把画像信号送入关系决策：支持的球队进球时 Valence 增加 0.2，支持的球员进球时再增加 0.15，结果限制在 [-1,1] 并留下原因码。不能扩大解释为失球安慰或自动改变优先级。提取超时/失败返回空信号。

证据：[agent.go:1323](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:1323)、[memory_signals.go:18](E:/Documents/球球/qiuqiu-master/backend/internal/companion/memory_signals.go:18)、[policy.go:650](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:650)。

### 事实恢复已有实现，不能继续标成规划

`RecoverFactOutbox` 已能受控重入队当前有效修订，运营端有经过授权、幂等及审计的入口。失败记录保存在同一张 `outbox_messages` 中，重试上限后变为 `failed`，不是另一个独立 DLQ 服务。发布前核验修订，过时通知不能重新成为当前事实。

公开资格要求 `active + public + (confirmed 或 reconciled)`；撤销通知可以传播，但不构成公开赛况。事实状态和发布状态是两个不同对象，不能把“已确认”“已发布”“客户端已看到”混为一谈。

证据：[recovery.go:37](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/recovery.go:37)、[console_domain_recovery.go:222](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_domain_recovery.go:222)、[postgres.go:214](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/postgres.go:214)、[store.go:1363](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/store.go:1363)。

### 主动与用户话轮的顺序不同

用户在转写完成后先提交调度，再进行规划；赛事先判输出资格、规划，资格不通过仍可更新状态，表现可独立直发，有台词才提交主动调度。提醒直接准备内容进入调度与交付；话题恢复按类型使用事实答案或确定性邀请底稿，可选记忆措辞与校验，不经赛事 Director。初见入队后才规划，赛程异步补答须确认查询仍有效。

证据：[user_turn_execution.go:94](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_execution.go:94)、[watchconnection.go:742](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:742)、[watchconnection.go:481](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:481)、[thread_observers.go:242](E:/Documents/球球/qiuqiu-master/backend/internal/companion/thread_observers.go:242)。

04 还补上了微反应旁路：自动白名单事件直接发短文字与表现，可选短 TTS，不占 Scheduler 回合槽，manual/quiet 标签不触发；连接内限频与用户说话让路独立执行。用户新回合可抢占当前任务，赛点/关键/普通只排序待执行主动队列。提醒登记与话题关闭以 Deliver 返回无错误为边界，不等同于客户端播放完成。

终场复盘条目已建簿。本轮按用户“发现的问题及时修复”指令，将提醒首次准备及执行前重查统一接入 ReminderReply，按类别选择 PreMatchReminderReply 或 FulltimeReviewReply；实际到点扫描、调度及投递回归通过，04 已同步移除过时的接线缺口注记。

补充证据：[微反应](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:566)、[限频规则](E:/Documents/球球/qiuqiu-master/backend/internal/backchannel/backchannel.go:79)、[初见入队](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:995)、[调度排序](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:202)、[复盘建簿](E:/Documents/球球/qiuqiu-master/backend/cmd/server/fulltime_review.go:24)、[现役提醒文案](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:501)。

### 记忆需要独立专题

当前装配配置了反思存储，观察入队后先形成反思素材，不是每回合立即直写 Memobase；后续任务分步 Observe、Flush、维护画像、按配置衰减并记录检查点。画像读取合并 Memobase 与本地覆盖，编辑及墓碑优先。可选瞬间索引从 Observe 独立异步写入，供内容精确/向量召回及按场成册；账本补采只恢复反思素材，不重建该索引。手记的比分和进球取公共比赛投影，合并后的 Portrait 只供口味。

用户随后授权“发现的问题及时修复”。本轮据源码核查修复八项业务问题：复盘提醒误用赛前文案、现役反思漏接画像衰减、画像召回绕过本地覆盖及墓碑、瞬间丢失比赛归属且内存库缺列表/删除能力、成册先限用户最新100条再按场过滤、pgx 向量参数误编码、过期复盘提醒误记为赛前且丢失稳定 ID/比赛归属，以及 Portrait 在本地权威层读取失败时退回远端旧内容。提醒准备与执行前重查统一分类；过期素材只陈述未送达，不推断用户缺席；本地画像读取故障时返回空内容，恢复后继续应用编辑和墓碑。同步修复专用迁移测试夹具对 062 的排除遗漏。

迁移 062 增加 embedding_moments.match_id 及按用户/比赛索引；历史行保持空归属，不依据文本猜测比赛，也不能自动补回旧赛季册。真实 pgvector 验证覆盖迁移、写入、重开、按场读取、内容/向量检索；恢复投影测试夹具也已在隔离 pgvector 数据库验证。详细修复、测试和图中边界见 05 验收记录。

证据：[main.go:565](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:565)、[queue.go:878](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:878)、[reflection_beat.go:113](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_beat.go:113)、[queue.go:509](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:509)、[journal_service.go:96](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_service.go:96)。

### 回执已实现，Trace 不是回执写入位置

`reply_displayed` 确认文字展示；`voice_playback` 推进调度和交付并可反馈关系；`playback_result` 记录播放实报，迟到结果保留既有终态。回执写入交互/交付账本，运营查询将其投影到 Trace 展示。恢复只涉及符合身份、比赛、TTL、关键性及未文字确认条件的文字，不是所有上下文与音频重放。

七态是 `planned`、`text_delivered`、`audio_started`、`completed`、`interrupted`、`skipped`、`failed`。TTL 过期是资格条件，不能擅自增加第八个 `expired` 状态；“文字已投递”与独立的客户端文字确认也应区别。

证据：[watchconnection.go:1096](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:1096)、[delivery.go:353](E:/Documents/球球/qiuqiu-master/backend/cmd/server/delivery.go:353)、[交付七态](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/delivery.go:10)、[match_operator_api.go:210](E:/Documents/球球/qiuqiu-master/backend/cmd/server/match_operator_api.go:210)、[watch_session.go:63](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/watch_session.go:63)。

### Redis 必须按真实消费者区分

Compose 包含主 Redis 和 Memobase 专用 Redis。主 Go 代码有 Redis 地址配置，但未发现对应业务消费者，不能画“网关→主 Redis 会话协调”。Memobase 的缓存、队列和锁有真实 Redis 使用及清理代码；Go 经 HTTP 使用 Memobase，不能画成 Go 直接消费这套 Redis。

证据：[docker-compose.yml:94](E:/Documents/球球/qiuqiu-master/docker-compose.yml:94)、[config.go:128](E:/Documents/球球/qiuqiu-master/backend/internal/config/config.go:128)、[privacy.py:293](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:293)。

### 语音模型现状与迁移分开

现役选配模型是 LiveKit `livekit/turn-detector v0.4.1-intl` q8 文本 EOU，约 396MB；Native 接线，Web 未接远程 EOU。Smart Turn v3.2 的 8MB 音频模型仍处于待验证迁移。03 说明当前结束判定差异，07 附录说明切换条件，不在每张图重复模型沿革。当前交付为文字与表现先发、整段 TTS 后发。

证据：[download.mjs:25](E:/Documents/球球/qiuqiu-master/scripts/turn-model/download.mjs:25)、[web_recorder.dart:107](E:/Documents/球球/qiuqiu-master/client/lib/services/web_recorder.dart:107)、[迁移任务](E:/Documents/球球/qiuqiu-master/openspec/changes/smart-turn-v32/tasks.md)、[response_delivery.go:273](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/response_delivery.go:273)。

### 运维与评测不能全部标为未来能力

Grafana 已有面板及四条告警配置：语音延迟、首响、供应商错误、poller 停摆；CI 已有 PR 评测、promptfoo 门禁、发布镜像及重启持久化检查。OpsStream 是元数据观测旁路，其丢弃计数不等于已有 Grafana 告警。没有证据支持“告警或评测失败自动进入运行能力收缩及回滚”。

另外，当前一个面板查询了 `match_events`，而随仓库提供的只读账号初始化脚本仅授权四张账本表，未包含该表。需要在 11 的说明中记录这处配置缺口，不能宣称所有面板已通过部署验收。本轮不修改权限或运维代码。

证据：[rules.yml:47](E:/Documents/球球/qiuqiu-master/deploy/grafana/provisioning/alerting/rules.yml:47)、[evals.yml:16](E:/Documents/球球/qiuqiu-master/.github/workflows/evals.yml:16)、[ops_stream.go:102](E:/Documents/球球/qiuqiu-master/backend/cmd/server/ops_stream.go:102)、[面板查询](E:/Documents/球球/qiuqiu-master/deploy/grafana/provisioning/dashboards/qiuqiu-operations.json:113)、[只读授权](E:/Documents/球球/qiuqiu-master/deploy/grafana/init.sql:30)。

### 删除不是一个笼统的清理节点

删除请求关闭用户连接并设置读写屏障；后台清队列与本地存储，再清远端，远端配置义务变化或清理失败均不能提前完成。独立删除记录及 Memobase 的 PG、Redis、在途任务核验属于 A3 的独有内容。06 只标出存储和卷，不复述删除步骤。

证据：[main.go:689](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:689)、[service.go:136](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:136)、[service.go:284](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:284)、[memobase_delete.go:61](E:/Documents/球球/qiuqiu-master/backend/internal/memory/memobase_delete.go:61)。

## 确认后的执行与验收

用户已授权先修正 A1，再交付合并后的 A2，并继续推进 A3；这些制作轮次不修改 00。00 保留总览的完整覆盖，后续仅调整专题细节的重复说明，不删主要能力。随后按专题逐张处理，不批量画完。除技术名词、协议和源码标识外，使用中文。

每张先确定唯一问题，再列出有源码依据的关系；主节点控制在 12 个以内。详细内容超出时先移除重复，利用少量导读保留分支，不把所有主题塞进一张图。

验收同时检查语义与画面：读者应能从该图直接回答其唯一问题；与其他图的相同部分只能用于定位；不能把逻辑模块画成进程，把配置画成业务消费，把规划画成已实现。之后进行 Archify 校验、冻结交付、浏览器尺寸检查及实际截图审阅。

本稿最初作为待确认方案新增。当前 A1、合并后的 A2、重定位后的 A3、重写后的 03、04 和 05 已交付，均通过独立源码复核、Archify 9/9、四种桌面尺寸及浅深色截图审阅；交付证据以各自验收记录为准。A3 使用新文件 identity-data-lifecycle，保留旧 08-control-reliability；03 更新既有图源 03-runtime-voice，说明窗口 ASR、Native/Web 与按键收口差异、两层抢占及先文字后整段 TTS；04 重写既有图源 04-runtime-match-event 为 workflow v2，展开主动入口与调度边界，并已随提醒文案修复重新交付。05 将旧 05-event-flow 重写为记忆专题，按用户新增授权同时修复核查发现的应用缺陷及测试夹具。后续再统一更新图集入口；本次未修改 00、README 或 Structurizr，也未删除旧图。

| 已交付专题 | 交付文件与验收记录 |
| --- | --- |
| A1 陪伴决策 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/agent-core.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/agent-core.receipt.md) |
| A2 技术模块与依赖 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/technical-modules.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/technical-modules.receipt.md) |
| A3 身份、权限与用户数据生命周期 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/identity-data-lifecycle.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/identity-data-lifecycle.receipt.md) |
| 03 用户语音时序 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-runtime-voice.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-runtime-voice.receipt.md) |
| 04 主动触发与调度 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/04-runtime-match-event.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/04-runtime-match-event.receipt.md) |
| 05 长期记忆、反思与球友手记 | [图](E:/Documents/球球/qiuqiu-master/architecture/showcase/05-event-flow.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/05-event-flow.receipt.md) |
