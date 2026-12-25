# 02 技术模块与依赖

> 教师使用：本章是独立讲稿，不嵌入图集 HTML。方括号为指图或停顿提示，可不读。按正常课堂语速，含互动约 20—25 分钟。讲解对象为新版 02，共 12 个节点、18 条主要依赖；源码核查基线为 2026-10-15 的当前工作树。

## 可直接照读的逐字稿

刚才我们已经看过球球怎样决定要不要说话，以及人味状态怎样影响表达。现在换一个问题：如果明天要修改提醒功能，应该去改哪里？如果模型回答了错误比分，应该查智能体，还是查事实数据？如果说不清这些边界，项目越做越大以后，每个需求都会牵动整套系统。

[展示整图。] 这张图是一张职责和依赖地图。箭头从使用能力的一方指向提供能力的一方，不代表时间先后。一个框也不等于一个独立服务，更不等于必须拆成一个微服务。有些框包含几个 Go 包，有些还包含服务入口的装配代码。今天先把谁负责什么讲清楚，部署进程和容器以后看 07，具体语音执行时序到 04 再看。

[指 Flutter 用户端。] 先看学生最容易接触的客户端。Flutter 负责把用户的动作转换成系统输入，也把输出变成可感知的体验。这里包括采集声音、判断一句话是否结束、通过 WebSocket 发送会话消息，以及接收语音、驱动播放和 Live2D 表现。它并不负责裁定比赛事实。用户大喊“进球了”，客户端可以把这句话交给服务端，但不能据此直接修改比分。图上从它出发的两条线也要分开看：身份和用户数据走 HTTP 接口，会话则通过 WebSocket 直接连接会话执行部分。

[指接入与用户数据治理。] 这个节点解决的是“当前请求属于谁、有没有权限、这个主体还能不能继续使用数据”。它归组了用户认证、运营权限和隐私生命周期能力。输入是令牌、请求及它对应的主体，输出是允许执行，或者明确拒绝。这里的删除屏障很重要：用户提出删除以后，不能一边删数据，一边让后台任务继续把旧内容写回来。所以会话执行会依赖它核验身份和删除状态，运营写入也要依赖这里做权限与幂等审计。03 会把这些不同层次的守卫展开。

[沿客户端会话线指向会话执行与语音适配。] 这个节点是长连接与一次次交互的执行现场。它接收用户消息，也订阅比赛事件和时钟；一边调用智能体规划，一边管理排队、取消、语音生成和投递。conversation、ws、ASR、TTS 都参与这件事，但职责不同：ASR 把声音变成文字，TTS 把要说的话变成声音，conversation 处理输出什么时候适合交给用户。语音适配失败和智能体没有生成回复，是两类不同故障，排查时不能混在一起。它还会直接查询提醒、登记送达、接收恢复通知，不是所有后台行为都绕一遍智能体规划。

这里还有几个按配置启用的旁路。文本结束判定协助判断用户是否说完，环境观察提供旁证，语音情绪帮助理解表达状态。它们可以影响交互判断，但没有资格把“听起来像进球”的信号写成正式比赛事实。这里先记住能力边界，具体语音链路和模型现状放在 04 讲。

[指陪伴智能体与人味内核。] 智能体接收结构化的交互输入，结合事实、知识、记忆以及人味状态，给出这一次的回复和表达计划。companion 承担业务编排，relationship 管理人味决策和关系状态，router 处理相应的意图路由。模型生成与路由都有配置条件，不能把一个可选模型调用写成所有请求必经的固定步骤。这个节点可以读取比赛事实，也可以通过接口修改用户设置、建立提醒；读事实的权限和写个人偏好的权限是两回事。人味运行时确实存在，已经在入口代码里装配，不是只留在设计文档里的名字。

[指赛事事实域，再指智能体到它的虚线。] 赛事事实域负责“系统相信什么比赛信息”。数据源接入、比赛状态、时钟、观察协调、事实账本和 Outbox 都归在这里。Outbox 可以理解为跟业务变更一起持久化的待发布记录，避免数据库已经更新，而通知在进程崩溃时丢失。智能体对比赛事实只读，不能因为文案写得流畅就获得修改比分的权力。会话从这里订阅事件和时钟，智能体从这里查询事实，运营则走受控读写与恢复入口。这三条边分别对应消费、查询和管理，不能合并成一句“大家共用数据库”。

[指知识库。] 知识库回答规则、球队背景等可检索知识问题，区别于“这场比赛现在是多少比几”。它向智能体提供检索结果，也接受运营策展读写。有数据库时，知识以 PostgreSQL 存储为读取来源，YAML 用作种子；无数据库直接读 YAML 属于开发形态。向量检索也是可选能力，不能看到“知识库”三个字，就默认所有问题都会做一次向量搜索。这里值得学习的是把知识的维护来源、检索接口和比赛事实来源分开，降低模型把背景常识误当成现场事实的概率。

[移到左上角 React 运营台。] 运营台是管理人员的工作入口，涵盖赛事导演、知识维护、运行观测和恢复。它通过 HTTP 和 WebSocket 调用运营接口，不直接连接数据库，也不会因为是内部页面就天然拥有全部权限。把页面和权限判断分开放，意味着即使有人绕过按钮直接构造请求，服务端仍然需要验证操作资格。前端按钮是否显示，只是交互提示，不能代替授权。

[指运营 API 与证据查询。] 这个节点承接运营请求，并把它转成受控业务操作或证据查询。Trace 帮助查看一次规划依据，Interaction 记录交互过程，Delivery 记录投递进展。三个账本回答的问题不同，不能互相替代。OpsStream 则是有界的实时元数据旁路，拥塞时可以丢弃并计数，不能反过来阻塞核心账本落库。客户端健康记录是进程内环形缓冲，重启会清零；健康探针与可选 Grafana 反代也不等于这些账本。/mcp 使用运营鉴权提供只读事实和赛程能力，不是让智能体随意操作全部运营数据的入口。

运营写事实和恢复事实，要经过赛事域；维护知识，要经过知识库；执行受控写入，还要经过权限和幂等审计。这里的幂等可以用一次网络超时说明：浏览器不知道刚才的操作是否成功，重试时不能因此重复制造业务效果。另外，语音草稿提取可以利用 ASR 和模型生成待确认事件，但草稿仍然要经过确认，不能直接获得事实资格。

[指后续任务与主动供给。] 这个节点负责把“将来再做”变成有归属、有状态的任务。proactive 管提醒和订阅展开，智能体通过专用接口建立提醒，也会执行未完话题恢复。会话还会直接查询提醒、补递提醒。这就是图上既有智能体到任务，也有会话到任务两条依赖的原因。用户说“下场比赛前提醒我”，不是只让模型回一句“好的”，而是要留下可以在合适时机重新读取的提醒。话题和错过素材又依赖记忆，所以任务到记忆还有一条线；但任务节点并不拥有所有记忆职责。

[指长期记忆与画像。] memory 管观察、反思、用户画像、召回、引用和未完话题台账。输入不只是用户原话，还包括有归属、有来源的交互素材；输出则是以后能使用的偏好、记忆或相关引用。relationship 的人味状态与这里的长期画像有联系，但不是同一份数据。反思恢复由装配层从交互账本重建素材，并核验公开比赛事实，不是让 memory 包反过来修改事实。召回路径也不能简单说成“全靠 Memobase”：外部适配按配置启用，本地还有记录、画像覆盖和话题等能力。内容检索与向量检索一起受相关向量组件装配条件控制；启用以后，本次嵌入失败可以放弃向量腿，内容精确检索仍有机会工作。配置没启用与运行中故障降级，要分别讨论。

[指球友手记。] 手记把公开比赛素材和个人相关素材整理成用户可以阅读的内容，并支持对应存储和可恢复任务。要注意图的粒度：手记读取画像和比赛事实的组合，是服务入口装配出来的能力，不意味着 journal 包直接导入了 memory 和所有赛事实现。无公开比赛素材时会跳过生成；缺少生成器或生成失败时有确定性底稿路径。这里可以学到一种组织方式：领域包保留清楚的接口，把跨领域拼装放在装配层，避免各包互相嵌套成一团。具体哪些素材能成册，06 会展开。

[指左下角持久化与外部记忆适配。] 最后看存储。这个框归组的是各领域 Store 和外部适配职责，不是一张超级共享表。事实、手记、关系、提醒等仍有各自的存储接口。生产要求 PostgreSQL 和独立删除登记等配置；无库的内存实现用于相应开发路径，不能把它当作等价的生产持久化。

Redis 要准确说清楚：项目的 Compose 和 Go 配置确实有主 Redis，但当前 Go 业务代码没有发现使用这个配置的业务消费者。另一组是 Memobase 专用 Redis，确实参与缓存、队列、锁及删除清理。Go 通过 HTTP 使用 Memobase，不是绕过它直接读写这组 Redis。因此不能说“项目没有 Redis”，也不能画成“所有会话用 Redis 做跨实例协调”。配置存在、组件有真实消费者、某个业务路径实际经过它，是三个需要分别查证的层次。

[回到整图，沿依赖线走一遍。] 现在用一个贯穿例子把边界接起来。用户在之前的交流中已经表达了支持球队，这一轮单独说：“下场开赛前提醒我。”Flutter 发送输入，会话先建立有效用户上下文，然后请求智能体处理。智能体可以查询赛程，在参数满足时通过提醒接口留下后续任务；这里不需要修改比赛事实。以后提醒到期，由会话查询并交给调度投递，不能把“已经建立提醒”说成“用户已经听到提醒”。相关观察可能进入记忆，赛后具备公开素材时又可能形成手记。运营人员排查时，从运营 API 查询对应证据；不是修改模型提示词就能替代整条故障调查链。

我们停一下。假设运营台上看不到一条实时流事件，能不能立刻断言业务没有执行？[停顿，邀请回答。] 不能。OpsStream 是允许丢弃的旁路，要回查持久账本，并区分规划、交互和投递各自的证据。再问一个：智能体看到用户描述“刚才进了”，能不能替赛事域改比分？不能。用户观察可以进入待协调的观察路径，正式事实有自己的来源和资格边界。

读完这张图，修改代码前应该能先回答四个问题：需求归哪个职责，调用哪个接口，权威数据在哪里，失败后查哪一种证据。不要把静态依赖线读成执行顺序，不要把领域节点读成部署服务，也不要把可选能力读成默认必经路径。接下来进入 03，我们把刚才一直提到的“有效用户”和“删除屏障”拆开，看看一个主体从出现到退出，系统究竟承担哪些责任。

## 教师备查：节点、连线与源码

以下内容不必照读。图源及验收记录为本章事实范围，链接使用当前工作树绝对路径；行号为本轮直接核查位置。代码图谱入口 `graphify-out/.graphify_python` 缺失，本轮通过图源、验收记录和源码逐项核对。

图稿：[02 图源](E:/Documents/球球/qiuqiu-master/architecture/archify/02-technical-modules.json)、[02 验收记录](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.receipt.md)。

| 节点 ID | 核查位置与教学边界 |
| --- | --- |
| `flutter` | [WebSocket](E:/Documents/球球/qiuqiu-master/client/lib/services/websocket_service.dart:47)、[Web 采集](E:/Documents/球球/qiuqiu-master/client/lib/services/web_recorder.dart:107)。采集与呈现不能授予比赛事实写权。 |
| `governance` | [用户数据路由](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:720)、[WithUser](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:136)。认证、授权、隐私屏障分别承担责任。 |
| `realtime` | [会话依赖](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:45)、[提醒查询与送达](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:455)、[语音适配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:875)。不可把计划等同投递。 |
| `companion` | [Agent 接口](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:35)、[Plan 分支](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:326)、[Director 装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:521)。人味内核已接入；生成器、路由按配置装配。 |
| `facts` | [事实装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:353)、[事务与 Outbox](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/postgres.go:257)、[观察协调](E:/Documents/球球/qiuqiu-master/backend/internal/observation/coordinator.go:1)。智能体只读事实。 |
| `knowledge` | [知识装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:435)、[检索契约](E:/Documents/球球/qiuqiu-master/backend/internal/knowledge/knowledge.go:1)。PostgreSQL/YAML 角色及向量条件须分开。 |
| `console` | [页面与路由](E:/Documents/球球/qiuqiu-master/console/src/App.tsx:1)、[HTTP 客户端](E:/Documents/球球/qiuqiu-master/console/src/api/client.ts:1)。界面不能代替服务端授权。 |
| `operations` | [运营 API](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_api.go:178)、[OpsStream](E:/Documents/球球/qiuqiu-master/backend/cmd/server/ops_stream.go:102)、[受控写入](E:/Documents/球球/qiuqiu-master/backend/cmd/server/operator_write_api.go:46)、[领域恢复](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_domain_recovery.go:222)。实时旁路与三类账本不等价。 |
| `tasks` | [提醒/订阅装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:447)、[展开节拍](E:/Documents/球球/qiuqiu-master/backend/cmd/server/subscription_expansion.go:1)、[话题恢复](E:/Documents/球球/qiuqiu-master/backend/internal/companion/thread_observers.go:242)。proactive 与 companion 职责区分。 |
| `memory` | [队列与本地记录装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:565)、[召回配置分支](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:532)、[反思节拍](E:/Documents/球球/qiuqiu-master/backend/internal/memory/reflection_beat.go:113)。内容腿不因本次嵌入失败失效，但受组件装配条件控制。 |
| `journal` | [素材装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_service.go:96)、[服务装配与降级](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:600)、[恢复任务](E:/Documents/球球/qiuqiu-master/backend/cmd/server/journal_recovery.go:23)。跨域依赖按装配职责归组。 |
| `adapters` | [Memobase HTTP 装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:288)、[两组存储](E:/Documents/球球/qiuqiu-master/docker-compose.yml:94)、[专用 Redis 清理](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:293)、[主 Redis 配置](E:/Documents/球球/qiuqiu-master/backend/internal/config/config.go:128)。不可补画未发现的 Go 业务 Redis 消费链。 |

连线覆盖：`console-api`、`ops-facts`、`client-governance`、`session-governance`、`session-agent`、`session-facts`、`agent-facts`、`agent-knowledge`、`agent-memory`、`agent-tasks`、`tasks-memory`、`journal-memory`、`memory-adapters`、`journal-adapters`、`client-session`、`ops-governance`、`ops-knowledge`、`session-tasks`。五段导读均已在正文覆盖；部署、事实资格及投递状态仅界定职责，未提前复述对应专题。
