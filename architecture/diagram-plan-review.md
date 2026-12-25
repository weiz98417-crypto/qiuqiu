# 球球架构图集分工、源码复核与交付状态

更新日期：2026-10-15。源码目录：`E:/Documents/球球/qiuqiu-master`。核查基线为 `master / 435659041130602fab09a4a23ac6c9be110d5550`，加本轮已实施的记忆、提醒和成册修复；图描述代码及配置，不等于线上部署验收。

全套重新编号为 **00–11**，包含 11 张现状主图和 1 张演进附录。[atlas-manifest.json](E:/Documents/球球/qiuqiu-master/architecture/atlas-manifest.json) 是编号、标题、文件名及制作状态的唯一目录依据。00–06 属于本轮重新生成与验收范围，07–11 待制作；旧图不填充待制作位置。正式成品和验收链接见 [图集 README](E:/Documents/球球/qiuqiu-master/architecture/README.md)。

## 每张图的独立问题和边界

| 编号与主题 | 唯一问题 | 内容边界 | 状态 |
| --- | --- | --- | --- |
| 00 系统总览 | 用户、运营、球球系统和外部能力如何关联？ | 完整保留业务能力、外部边界、关键联系和专题定位；决策分支、回执规则、删除及模型切换条件由专题展开。 | 本轮按新编号重新交付 |
| 01 陪伴决策与人味运行时 | 一次输入如何变成台词约束、表现计划或静默决定？ | 意图分支、只读事实、持续关系、五维情绪、画像信号、可选生成和校验；调度、TTS 与投递终态只保留接口。 | 本轮按新编号重新交付 |
| 02 技术模块与依赖 | 当前代码中谁负责什么，模块之间怎样依赖？ | 按真实包和装配职责分组，说明调用及读写关系；人味内核下钻 01，不把模块画成独立服务。 | 本轮按新编号重新交付 |
| 03 身份、权限与用户数据生命周期 | 谁可以访问或修改哪些数据，删除后如何阻止数据回来？ | 匿名和账号凭证、用户及运营权限、导出、断连、删除屏障、本地与远端清理及核验；不复述事实发布或投递恢复。 | 本轮按新编号重新交付 |
| 04 用户语音时序 | 用户说一句话后，步骤何时发生，如何打断旧回合？ | 采集、VAD/结束判定、窗口转写、用户抢占、决策黑盒、文字与表现先发、整段 TTS、客户端播放；不展开鉴权、决策内部和投递状态机。 | 本轮按新编号重新交付 |
| 05 主动触发与调度 | 非用户新话轮如何触发回应，何时规划、调度或直接发出？ | 赛事主线、观察补答、分类提醒、话题恢复、独立表现和微反应旁路；初见和赛程补答只说明入口差异，回执契约下钻 08。 | 本轮按新编号重新交付 |
| 06 长期记忆、反思与球友手记 | 记忆从何而来，如何综合、存储、读取和恢复？ | 选择性素材、账本补采、反思任务及检查点、Memobase/本地覆盖、独立瞬间索引、召回/成册、提醒及话题簿、手记事实和口味来源；当次融合见 01、主动恢复见 05、删除见 03。 | 本轮按新编号重新交付 |
| 07 当前服务与部署拓扑 | 哪些是进程或服务，如何连接，数据和依赖放在哪里？ | Go 单进程、客户端及静态资源、主 PostgreSQL/Redis、独立 Memobase 及专用 PostgreSQL/Redis、独立删除登记卷和选配服务；不展开 Go 内部调用。 | 待制作 |
| 08 投递状态与回执契约 | 发出、展示、播放和过期分别意味着什么？ | 投递七态、关联标识、三类回执、迟到实报、去重、有限文字恢复；不重画 ASR→决策→TTS。 | 待制作 |
| 09 事实资格与发布恢复 | 什么可以成为公开事实，修订或发布失败如何处理？ | 候选、冲突、确认、调和、撤销、公开资格、事实事务与 Outbox、过时修订检查、失败重试和受控重入队；事实状态与发布状态分开表达。 | 待制作 |
| 10 证据、观测与评测 | 如何解释一次决策、定位故障和检验变更？ | 三类账本及查询投影、OpsStream、只读 MCP、Grafana、CI 评测及受控操作入口；不复述媒介执行，不虚构自动告警→回滚。 | 待制作 |
| 11 演进附录 | 哪些能力仍待验证或实现，满足什么条件才能切换？ | 只收有代码、设计、OpenSpec 或 ADR 依据的未完成项及切换条件，包括语音模型迁移、完整连续动态表演编排；不承诺缺少依据的 CDN/WAF、独立事件 Worker 或托管拓扑。 | 待制作 |

00 的完整覆盖与专题分工同时成立。模块可以在多图出现以帮助定位；详细流程、状态条件和恢复规则只由一张图负责。静态依赖由 02 解释，实际进程和存储连接由 07 解释；用户话轮由 04 解释，非用户触发由 05 解释；两者共用的投递状态由 08 解释。11 是附录，不混入现状部署结论。

## 已核实的关键源码事实

### 人味运行时与画像信号

`relationship.Director` 已通过 `WithDirector` 装配到陪伴智能体，保留跨场关系阶段、边界、修复、共同瞬间和场内五维情绪，产出台词约束及独立表现。赛事信号触发按已过时间计算的情绪衰减，用户回合、播放反馈或闲置档位重选不会重算该衰减。当前的表现保持和闲置表现选择，不足以证明完整连续动态编排已实现；01 展开现状，11 记录未完成部分。

画像信号还参与关系决策：支持球队进球时 Valence 加 0.2，支持球员进球再加 0.15，限制在 [-1,1] 并保留原因码；提取超时或失败返回空信号。不能推广为失球自动安慰或自动改变调度优先级。

证据：[Director 装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:521)、[状态更新](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/director.go:123)、[情绪衰减](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/affect.go:53)、[画像信号](E:/Documents/球球/qiuqiu-master/backend/internal/companion/memory_signals.go:18)、[信号作用](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:650)、[动态编排设计与实现边界](E:/Documents/球球/qiuqiu-master/docs/球球全套资料/4.产品设计/32-情绪动力学与Live2D表演编排设计.md:493)。

### 用户话轮和主动触发并非同一顺序

用户完成转写后先提交调度再规划。赛事先判输出资格和规划，资格不通过仍可能更新状态，表现可独立直发，有台词才提交主动调度。提醒按类别准备赛前或赛后复盘内容；话题恢复走专用事实答案或邀请底稿，可选记忆措辞和校验，不经过赛事 Director。初见入队后规划，异步赛程补答必须确认查询仍有效。

自动白名单事件的微反应直接发短文字与表现，可选短 TTS，不占 Scheduler 槽；manual/quiet 标签不触发，连接内限频和用户说话让路独立执行。用户新话轮可抢占当前任务，赛点/关键/普通只排序待执行主动队列。提醒登记与话题关闭以 Deliver 返回无错误为边界，不等同于展示或播放完成。

证据：[用户执行](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_execution.go:94)、[赛事入口](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:742)、[提醒执行](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:481)、[微反应](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:566)、[限频](E:/Documents/球球/qiuqiu-master/backend/internal/backchannel/backchannel.go:79)、[调度](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:202)。

### 记忆、画像主权和成册

现役自动路径先落反思素材，再分步 Observe、Flush、维护本地主张、按配置衰减、读取远端画像并完成反思，检查点支持重试。画像读取合并 Memobase 与本地权威层，编辑和墓碑优先；本地权威读取失败时 Portrait/PortraitEntries 返回空内容，画像召回路弃权，独立瞬间路可继续。可选瞬间索引从 Observe 独立异步写入，账本补采只恢复反思素材，不重建该索引。手记以公开比赛投影供事实，合并 Portrait 供口味，手记本身不自动投递聊天。

根据用户“发现的问题及时修复”的授权，已修复八项业务缺陷：复盘提醒误用赛前文案；现役反思漏接画像衰减；画像召回绕过覆盖和墓碑；瞬间缺比赛归属且内存库缺列表/删除能力；成册先限用户最新100条再筛比赛；pgx 向量参数误编码；过期复盘提醒分类及稳定 ID/比赛归属错误；Portrait 在本地读取故障时返回远端旧画像。专用恢复投影夹具也已补齐迁移 062 排除依赖。

迁移 062 增加 `embedding_moments.match_id` 及按用户/比赛索引；历史空归属不能凭文本可靠补回。相关测试与 vet、隔离 pgvector 的迁移/写入/重开/检索及恢复投影测试已通过；迁移没有声称已在线部署。详细验证、修复边界及环境限制见 [06 验收记录](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.receipt.md)。

证据：[反思装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:565)、[反思执行](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_beat.go:113)、[召回](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:509)、[按场成册](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_service.go:96)、[迁移 062](E:/Documents/球球/qiuqiu-master/backend/migrations/062_embedding_moment_match_attribution.sql)。

### 投递、事实与删除的恢复边界

`reply_displayed` 确认文字展示；`voice_playback` 推进调度和交付，并可反馈关系；`playback_result` 记录播放实报，迟到结果不覆盖既有终态。回执写交互/交付账本，Trace 是运营查询投影。投递状态只有 `planned`、`text_delivered`、`audio_started`、`completed`、`interrupted`、`skipped`、`failed`；TTL 是资格条件，不是额外 `expired` 状态。恢复仅涉及满足身份、比赛、TTL、关键性和未文字确认条件的文字。

公开事实要求 `active + public + (confirmed 或 reconciled)`。撤销通知可以传播，但不构成公开赛况。`RecoverFactOutbox` 已有授权、幂等和审计的受控恢复入口；失败保留在 `outbox_messages`，重试上限后为 `failed`，没有独立 DLQ 服务。发布前核验有效修订，事实状态、发布状态和客户端回执不能混为一条状态链。

用户删除包含断连和读写屏障、独立删除登记、本地清理、远端清理及确证；当前或历史远端义务、PG/Redis 数据和在途任务均参与完成判定，远端失败不能提前完成。03 展开删除步骤，07 只标出服务、存储和卷。

证据：[交付七态](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/delivery.go:10)、[有限恢复](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/watch_session.go:63)、[事实恢复](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/recovery.go:37)、[恢复入口](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_domain_recovery.go:222)、[公开资格](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/store.go:1363)、[删除服务](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:136)、[远端核验](E:/Documents/球球/qiuqiu-master/backend/internal/memory/memobase_delete.go:61)。

### Redis、语音模型和观测配置

Compose 同时包含主 Redis 和 Memobase 专用 Redis。主 Go 有地址配置，但本轮未找到对应业务消费者；不能画成已实现的会话协调。Memobase 专用 Redis 有缓存、缓冲工作队列和锁的消费及清理代码，Go 经 HTTP 使用 Memobase，不能画成 Go 直连其 Redis。

现役选配 EOU 为 `livekit/turn-detector v0.4.1-intl` q8 文本模型，约396MB，Native 已接线、Web 未接远程 EOU；Smart Turn v3.2 约8MB音频模型仍待验证迁移。04 解释现役收口差异，11 解释迁移条件。当前回应是文字和表现先发、整段 TTS 后发。

Grafana 已有语音延迟、首响、供应商错误和 poller 停摆四条告警配置，CI 已有 PR 评测、promptfoo 门禁、镜像发布和重启持久化检查。OpsStream 的丢弃计数不等于已接 Grafana 告警。一个面板查询 `match_events`，随仓库提供的只读初始化脚本只授权四张账本表，未包含该表；10 制作时应核实并处理该缺口，不能称所有面板已通过部署验收，也不能虚构告警或评测失败自动收缩和回滚。

证据：[Compose](E:/Documents/球球/qiuqiu-master/docker-compose.yml:94)、[Redis 配置](E:/Documents/球球/qiuqiu-master/backend/internal/config/config.go:128)、[Memobase Redis 清理](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:293)、[现役模型](E:/Documents/球球/qiuqiu-master/scripts/turn-model/download.mjs:25)、[模型迁移任务](E:/Documents/球球/qiuqiu-master/openspec/changes/smart-turn-v32/tasks.md)、[告警](E:/Documents/球球/qiuqiu-master/deploy/grafana/provisioning/alerting/rules.yml:47)、[CI](E:/Documents/球球/qiuqiu-master/.github/workflows/evals.yml:16)、[面板](E:/Documents/球球/qiuqiu-master/deploy/grafana/provisioning/dashboards/qiuqiu-operations.json:113)、[只读授权](E:/Documents/球球/qiuqiu-master/deploy/grafana/init.sql:30)。

## 制作与验收原则

后续从 07 开始逐张推进，不用历史图充当新图。每张先结合实际源码确定关系和独立问题，移除与已交付专题重复的详细内容；不能把配置等同于业务消费、逻辑模块等同于服务、设计目标等同于现状。

验收包含源码语义复核、Archify showcase 校验、冻结成品、四种桌面尺寸检查和浅深色截图实际审阅。源图、HTML、自动浏览器证据和 receipt 的哈希及字节数必须相符。编号变化也需要重新生成和检查可见文本，不能只重命名成品。

本轮前的详细复核与制作过程保存在 [历史计划记录](E:/Documents/球球/qiuqiu-master/architecture/history/2026-10-15-before-renumber/diagram-plan-review.md)，其编号只用于解释历史。历史材料不属于当前交付目录，也不替代当前源码或新版验收。
