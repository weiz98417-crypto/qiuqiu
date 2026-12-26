# 06 长期记忆、反思与球友手记 · 验收记录

```text
diagram_type: workflow
output: E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.html
specification: E:/Documents/球球/qiuqiu-master/architecture/archify/06-memory-journal.json
specification_sha256: 5f56d450fdc95c7055828cc459236dde373dd9357547e44c0c5488cddc6619e8
specification_bytes: 10513
artifact_sha256: a2cb0871781016b2e6ecc7844d97016d785b46d0c55975ddf6213924b227ebda
artifact_bytes: 726849
validation: 9/9 showcase, 0 errors, 0 warnings
browser_evidence: passed
visual_review: passed
correction_rounds: 0
```

本记录绑定 2026-10-15 新编号版的最终文件。correction_rounds 仅统计本轮编号整改，前序语义与布局修正保留在历史归档。本轮仅修改编号、标题和跨图引用，未改业务语义、拓扑、源码引用或布局数值，未重新运行业务测试；下文测试与修复内容为前序源码核查证据。

## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

workflow 模式不支持自动绑定源码证据的专用校验，源码依据保存在下文人工核查记录；自动图形校验不替代源码语义核查。

## 唯一问题与分工

本图回答“记忆从何而来，如何综合、存储、读取和恢复”。主线展示选择性素材、反思任务、远端合成画像与合并读取；分支展示本地画像权威层、独立瞬间索引、提醒及未完话题簿，最后连接赛后手记生成与按场成册。

节点表示职责或数据，并不代表独立进程。01 拥有当次决策、记忆融合与人味状态；05 拥有主动恢复及调度投递；03 拥有用户删除屏障；07 拥有服务及存储部署。本图仅保留各专题的入口、出口，不重画语音、投递七态、事实发布或删除流程。

## 真实源码依据与必要边界

| 图中内容 | 当前实现与证据 |
| --- | --- |
| 选择性素材 | [memory_observers.go:118](E:/Documents/球球/qiuqiu-master/backend/internal/companion/memory_observers.go:118)：用户偏好/边界、约定、情绪按条件产生素材，并绑定稳定 ID 及 MatchID；事实补答不重复提取。[memory_observers.go:180](E:/Documents/球球/qiuqiu-master/backend/internal/companion/memory_observers.go:180)：只观察指定赛事类型，LedgerSequence 引用赛事事实账本，用户素材通常为 0。观察以有效 turn_planned 落账为前提，不等于文字已展示或语音已播放。 |
| 素材暂存及现役装配 | [queue.go:392](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:392)：Observe 先发独立索引旁路，再入有界队列；现役 ReflectionStore 存在时先落反思素材，不立即逐条直写 Memobase。[main.go:565](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:565) 与 587：有库/无库两种装配都启用反思存储，分别持久与进程内状态。 |
| 账本补采 | [reflection_recovery.go:45](E:/Documents/球球/qiuqiu-master/backend/cmd/server/reflection_recovery.go:45)：回放有效 turn_planned，核对用户 Trace 及当前公开赛事修订；撤销或失效事实不进入有效素材。[reflection_beat.go:17](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_beat.go:17)：补采直接调用 AddReflectionMoment，恢复反思素材，不调用 Observe，也不重建瞬间索引。 |
| 资格、检查点与完成 | [main.go:1035](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:1035)：启动即扫，此后每2分钟。[reflection_state.go:96](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_state.go:96)：非空素材的15分钟 idle资格、重要性累计≥1.5或每5个 idle轮兜底，赛后只选该场素材；35秒租约及失败退避，不承诺硬75分钟完成。[reflection_beat.go:113](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_beat.go:113)：Observe→Flush→本地主张维护→按配置衰减→远端画像读→FinishReflection，步骤检查点支持重试。[reflection_pg.go:116](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_pg.go:116)：有库的完成、素材消费与反思审计同事务。自动反思依赖已配置的 Memobase。 |
| 主张维护与用户主权 | [portrait_ops.go:104](E:/Documents/球球/qiuqiu-master/backend/internal/memory/portrait_ops.go:104)：比分硬门、可选审查、ADD/UPDATE/DELETE/NOOP 与 TargetID 校验；strict 反思审查故障会重试，明确拒绝为 review_rejected。[queue.go:652](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:652) 与 [recall_portrait.go:12](E:/Documents/球球/qiuqiu-master/backend/internal/memory/recall_portrait.go:12)：Portrait 和画像召回合并远端与本地权威层，编辑及墓碑优先，召回在排名和 Limit 前合并。远端同步失败不恢复旧画像。本地权威读取失败时，Portrait/PortraitEntries 返回空内容，画像召回路弃权，独立瞬间路继续；读取恢复后重新应用编辑和墓碑。本地手工画像可独立使用。 |
| 独立瞬间索引及读取出口 | [queue.go:453](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:453)：素材满足重要性条件时，Observe 在独立旁路异步嵌入及写入，不是在反思完成后写入。[main.go:532](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:532)：EMBEDDING_BASE_URL 控制装配；有库使用 pgvector，无库使用内存索引。[queue.go:509](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:509)：内容/向量检索进入回合召回。查询 embedding 失败不影响已存内容的精确检索；索引写入失败则两条路都可能缺该素材。 |
| 画像与瞬间删除边界 | 画像墓碑约束画像读取，不抹去历史共同瞬间；瞬间由 [vector_pg.go:356](E:/Documents/球球/qiuqiu-master/backend/internal/memory/vector_pg.go:356) 的 ForgetMoment 单独管理，内存库也实现同样能力。读取、编辑及按场成册均通过 [queue_barriers.go:94](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue_barriers.go:94) 等用户屏障包装。完整用户删除流程归 03。 |
| 提醒与未完话题独立台账 | 话题来自未答问题、约定、情绪、未识别话轮及获准预测；提醒来自显式请求、订阅及终场复盘，独立落账，不依赖 Memobase 综合。话题 addressed 与 expired 分开。[main.go:670](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:670) 及 [expired_reminder_memory.go:14](E:/Documents/球球/qiuqiu-master/backend/cmd/server/expired_reminder_memory.go:14)：过期提醒按类别转素材，保留来源 ID、MatchID 和到期时间，只陈述未送达已过期，不推断用户缺席。恢复投递归 05。 |
| 手记触发与恢复 | [journal/recovery.go:20](E:/Documents/球球/qiuqiu-master/backend/internal/journal/recovery.go:20)：有库从 post_match 完成审计恢复持久任务，refreshed 与 review_rejected 均可入任务；5秒扫描、45秒租约、失败10秒后重试。无库以 [main.go:633](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:633) 的反思完成回调生成。任务恢复是单独消费边界，不是主动聊天投递。 |
| 事实与口味来源 | [journal_service.go:97](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_service.go:97)：公开投影供对阵、比分和进球，合并后的 Queue.Portrait 供最多3条口味素材，不能只连本地画像层。缺队名或0-0无事件则跳过。[journal.go:175](E:/Documents/球球/qiuqiu-master/backend/internal/journal/journal.go:175)：可选 LLM 失败、空文案或比分校验失败回确定性底稿；校验不是通用实体 Guard，不声称零幻觉。 |
| 阅读、操作与按场成册 | [journal.go:237](E:/Documents/球球/qiuqiu-master/backend/internal/journal/journal.go:237)：赛季册读取时组合手记与共同瞬间，手记支持阅读、点赞及删除，不自动投递到聊天。[journal_service.go:51](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_service.go:51) 与 [vector_pg.go:314](E:/Documents/球球/qiuqiu-master/backend/internal/memory/vector_pg.go:314)：先按用户/比赛筛选，再限100条瞬间；其他比赛的新素材不会挤掉该场材料。 |

新迁移 [062_embedding_moment_match_attribution.sql](E:/Documents/球球/qiuqiu-master/backend/migrations/062_embedding_moment_match_attribution.sql) 增加 MatchID 列及按用户/比赛索引。迁移前的历史瞬间保持空归属，不能可靠推断或自动补回旧赛季册。图描述源码与工作树修复后的现状，不声称已经部署到线上数据库。

## 前序源码修复与验证

前序源码核查根据用户“发现的问题及时修复”授权，共修复八项业务缺陷，并补一处迁移测试夹具遗漏：

1. 复盘提醒首次准备及执行前重查均误用赛前文案，现统一按 Reminder.Kind 分类。
2. 现役反思遗漏画像衰减，现接在主张续期后；衰减失败记录审计，不阻止任务完成。
3. 画像召回绕过本地编辑及墓碑，现先合并权威层再排名、截断。
4. PostgreSQL 瞬间丢失 MatchID，内存库缺列表及删除接口，现保持归属并补齐能力。
5. 赛季册先截取用户最新100条再筛比赛，现改为按用户/比赛筛选后限100条。
6. pgx 把向量参数编码为 PostgreSQL 数组，现使用向量文本并显式 ::vector。
7. 过期复盘提醒误记为赛前且遗漏稳定 ID、MatchID，现按类别陈述未送达并保留来源。
8. Portrait 在本地画像读取失败时退回远端旧内容，可能复活已编辑或删除的条目，现降级为空画像；保留既有错误语义，读取恢复后仍由本地权威层决定内容。[回归](E:/Documents/球球/qiuqiu-master/backend/internal/memory/portrait_test.go:161) 覆盖编辑/墓碑、远端同步失败、本地读取故障及恢复，修复前两种场景均复现泄露。

专用恢复投影测试排除建表迁移046时，现同步排除依赖该表的062；生产迁移保留。[回归测试](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/recovery_integration_test.go:87) 已在一次性隔离数据库验证。

前序统一 `go test ./internal/memory ./internal/proactive ./internal/journal ./internal/matchstate ./cmd/server -count=1` 五包通过；新增过期提醒修复后再次执行 server 全包测试及 vet，通过。最后画像降级修复后，memory 全包测试与 vet、server 画像用例均通过，再执行 `go test ./internal/companion ./cmd/server -count=1` 验证画像消费者及完整服务包，通过。相关 memory、proactive、journal、matchstate、server 的 go vet 均通过。最终 `git diff --check` 通过。普通无 DATABASE_URL 的本地测试会跳过数据库集成项，不将跳过计为数据库通过。

独立 pgvector 容器的真实集成测试覆盖迁移、写入、关闭重开、用户隔离、按场列表、单条删除及内容/向量检索；恢复投影专用迁移夹具也在隔离数据库通过，测试容器均已清理。`-race` 因环境未启用 CGO 未执行。修复覆盖实际到点扫描→Scheduler→投递、反思续期/衰减/重试、远端画像同步失败与本地权威读取故障/恢复、墓碑先于 Limit、超过100条新素材的成册，以及过期扫描→Observe 与稳定素材去重。

## 本次浏览器证据

独立机器证据：[delivery](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.delivery.json) · [validation](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.validation.json) · [visual-check](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.visual-check.json)。自动检查采用 READ / Still，最新 visual-check 对同一 HTML 的四尺寸检查及四截图采集均通过。

| 视口 | 主题 | 页面尺寸 | 容纳检查 |
| --- | --- | --- | --- |
| 1440×900 | light | 1440×900 | 通过 |
| 1600×1000 | light | 1600×1000 | 通过 |
| 1920×1080 | light | 1920×1080 | 通过 |
| 2048×1320 | light | 2048×1320 | 通过 |

## 本次实际截图审阅

审阅者：root（可读取图像的代理）；审阅对象：以下四张实际 PNG，绑定 HTML SHA-256 `a2cb0871781016b2e6ecc7844d97016d785b46d0c55975ddf6213924b227ebda`，726849 bytes。

- [1440×900 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.visual-check.1440x900.light.png)
- [1440×900 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.visual-check.1440x900.dark.png)
- [2048×1320 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.visual-check.2048x1320.light.png)
- [2048×1320 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.visual-check.2048x1320.dark.png)

本轮编号整理后的四张截图均已实际审阅通过，无须图形修正。 新编号、图内下钻引用、节点、连线标签、箭头终点、分组边界、图例和底部卡片无可见遮挡或裁切；浅深色和最大桌面尺寸均已检查。顶部专题导览在较窄桌面使用横向访问，不影响主画布与卡片。

自动 visual-check 的 `visualReview: pending` 保持原样；`visual_review: passed` 是上述实际截图审阅的独立结论。未在本次单独测试搜索、聚焦、演示或导出交互。图集入口 index.html 仅完成静态目录与链接核验，未列入这张图的浏览器或视觉通过声明。
