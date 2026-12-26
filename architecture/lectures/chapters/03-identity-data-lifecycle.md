# 03 身份、权限与用户数据生命周期

> 教师使用：本章为独立讲稿，不嵌入图集 HTML。方括号是指图或停顿提示，可不读。按正常课堂语速，含互动约 25 分钟。讲解对象为新版 03，共 12 个节点、12 条关系；实现边界以 2026-10-15 当前工作树为准。

## 可直接照读的逐字稿

我们先想一个经常被低估的问题：用户按下“删除全部数据”，后台执行了几条 DELETE，能不能就显示“完成”？如果一项正在运行的模型任务一分钟后又把画像写回来呢？如果恢复了昨天的数据库备份，已经删掉的用户会不会重新出现？这张图讨论的，就是身份、权限和数据退出以后还能不能回来。

[展示整图，指上排、左中排、右下方。] 读图按三条线走。上排是普通用户怎样获得身份并访问自己的数据；左侧中排是独立的运营身份；右侧向下、再向左，是删除任务从受理到清理、核验与完成。这里既有正常访问，也有异步任务，不能把所有箭头都理解成一次同步 HTTP 请求。我们用“小林在手机上匿名看球，随后注册，最后申请删除”这个例子贯穿全图。

[指 Flutter 用户身份。] 小林第一次打开客户端，默认先使用设备匿名身份，不需要先注册账号。匿名不等于系统没有用户主体：系统仍要知道偏好和对话属于谁。注册是在当前主体上绑定凭证；登录已有账号则切换到那个账号对应的主体。两者都先要求一个有效用户会话。特别注意，登录不会自动把本机匿名数据合并到已有账号。登出也不是删除，它撤销会话，并让客户端回到设备匿名路径。当前账号凭证支持邮箱或符合规则的用户名，密码以 Argon2id 哈希保存；后续其他登录方式不能当作现役能力介绍。

[指用户会话与主体。] 客户端身份操作依赖这里签发和轮换会话。服务端要同时判断令牌是否可信、会话记录是否有效、令牌的主体和设备是否对应，以及主体是否处于可访问状态。普通用户的访问令牌使用项目自定义格式，并以 HMAC 签名核验；运营端使用 JWT。两套凭证有各自的签发和验证路径。刷新令牌会轮换，旧值被重复使用时会吊销整条会话，用来应对刷新凭证被复制后的重放。登录成功也不意味着成为管理员，普通账号仍然只有对应的用户作用域。

WebSocket 接入还会验证 Origin 和 user:chat，令牌可以从 Authorization 或规定的子协议携带。这里值得学生学习的是：身份和授权不是同一个问题。签名正确说明凭证可信，不等于这个请求就能访问任何人的数据；会话没有过期，也不代表已经被删除的主体还能继续工作。

[指用户数据接口，沿主体/scope 的箭头。] 这个节点接收经过认证的主体，访问归属于它的画像、手记、话题等私有数据，并提供导出和删除。归属取自服务端核验过的 claims.Subject，不能相信客户端随意提交的 userID。当前这些数据接口，包括修改、导出和删除，检查的作用域名称都是 user:read。这里要区分权限名称与实际允许的操作：虽然名字带 read，这一版路由仍用它来准入上述操作；数据归属则另由核验后的用户身份限定。因此，要判断谁能删除哪份数据，需要同时看路由检查和归属检查。

导出也有明确范围：它从本地主库提取当前主体的数据，并去掉密码哈希、访问令牌、刷新令牌和租约标识等秘密字段；它没有同时调用远端 Memobase 做一份完整远端导出。还有一个专门例外：旧会话失效以后，用户可不带 Bearer，凭随机 jobId 查询删除状态，响应会隐藏 userID。这个例外只开放进度查询，不能据此读取用户画像或其他私有内容。目前 Flutter 尚未接上隐私操作界面，所以“API 已实现”和“用户页面已完成”要分开说。

[转到独立运营身份。] 看球用户与运营人员是两套身份边界。运营人类登录使用 HS256 JWT，机器调用可使用个人令牌，令牌需要查表验证。director 对应赛事写入、事实确认、事实修订和证据读取四类权限；auditor 仅读证据。临时密码没有更换时，拿到的 JWT 也没有业务 scopes，不能直接开展运营操作。个人令牌撤销能影响下一次请求，而 JWT 按签名和到期规则核验，不能把这两者的撤销行为讲成完全相同。

[指运营数据权限及逐路由授权线。] 运营 API 会按路由检查所需权限，受控业务写入还经过幂等和审计。幂等避免重试造成重复效果，审计留下操作依据。这里也包含重新启动未完成删除的恢复入口，但“有恢复按钮”不等于能恢复被删除的数据，更不等于能强制把失败任务标成完成。有运营记录时，旧 APP_TOKEN 不再授予运营权限；没有运营记录才使用兼容路径，非生产空配置还有开发分支。/mcp 使用专门运营鉴权，不继承这条兼容旁路，不能把兼容行为泛化到所有入口。

[回到上排最右，指删除受理与访问屏障。] 现在小林请求删除。DELETE data 返回 HTTP 202，含义是请求已经受理，不是所有数据已经清空。服务端先把删除义务写进独立登记，再写主库墓碑，随后回写登记。受理成功之后，才断开当前进程中小林的 WebSocket，并忘记对应 WatchSession，唤醒后台 worker。这里没有 Redis 跨实例断连广播，不能因为前一张图出现 Redis 就自行补出这个能力。

为什么要立墓碑？因为删除不是只清已有数据，还要拒绝旧主体继续访问和写入。认证核验、读取守卫、外部写入锁、数据库提交守卫，以及连接取消，分别守住不同位置。WithUser 对涉及外部写入的操作做逐用户协调；数据库触发器在提交阶段拒绝非活动主体写入和随意更换 user_id。不能把它简化成“开始删时加一把锁”，也不能声称所有读请求从头到尾持有同一把锁。

[指独立删除登记与任务。] 删除义务不能只保存在即将被恢复的同一份主数据库里，否则恢复旧备份就可能把删除记录也恢复没了。所以这里实际合组两个存储位置：独立文件登记保留权威删除义务、远端配置历史和恢复水位；主 PostgreSQL 保存删除任务和工作租约。登记到本地清理的箭头表示 worker 按租约领取任务。租约是限时的处理资格，防止并发领取，也为处理进程失效后再次领取提供条件；它不是“拿到一次就永远拥有这个用户”的锁。

[指进程与主库清理。] worker 先尝试清理进程中的参与者，比如待写记忆队列，再执行主库清理。两边都要处理，因为仅删数据库挡不住进程里已经准备好的任务。某个参与者失败时，系统仍会尝试本地清理，但不能继续宣布远端阶段和整体完成。本地在事务中按 user_id 清理清单中的 27 张用户表，包括身份凭证、会话、私有对话、关系画像、反思、提醒、手记及任务，也包括属于这个用户的证据记录。公共比赛事实和防止主体复活的墓碑保留，所以“删除自己的数据”不等于抹掉所有用户共享的一场比赛。

[指本地到 Memobase 执行屏障的箭头。] 如果系统现在或者历史上配置过 Memobase，就有必需的远端清理义务。Go 通过带 Bearer 的 HTTP 调它，把本地主体确定性映射成远端 UUID，删除路径不经过创建用户的逻辑。否则为了删除先“确保用户存在”，反而可能重新创建待删除对象。

[指 Memobase 执行屏障。] 远端同样先立墓碑，拒绝新工作，再等待在途操作排空。API 和后台执行租约、持久 operation claim、模型调用前后检查点以及 PostgreSQL 写入触发器，共同防止晚写。设想模型已经发出请求，删除刚好开始：即使模型返回了结果，后面的检查点和提交守卫也要阻止它重新落库。崩溃遗留的 claim 不能只看“时间很老了”就自动释放，必须确认原 runtime 已经停止，才能受控回收；否则旧执行者可能仍在运行。

[指 Memobase 专用存储。] 执行屏障之后才清远端用户数据。清理范围包括七类用户业务表和三类用户 Redis 键，随后重新检查现场，并保留删除墓碑。这也是 Redis 在本项目里有真实消费者的例子：Memobase 的专用 Redis 有用户相关缓存、队列或锁，不能只删远端 PostgreSQL 就认为完成。这里清的是专用存储中这个用户的数据，不是把整个 Redis 清空，更不是清公共事实。

[指远端完成证明。] 接下来是整张图最关键的安全线：远端 DELETE 返回成功，甚至返回 404，都不能单独作为删除完成证明。Go 要验证约定的 erasure.v1 契约，确认报告属于同一个远端 UUID，状态是 completed，fenced 为真，而且在途任务数、业务行数、Redis 键数三个字段都存在并且为零；然后还要实际查询用户并得到 404。字段缺失不能当成零，查错了用户也不能算成功。全部通过以后，才清掉 Go 侧的用户映射缓存。证明的意义，是把“远端说处理了”变成可以核验的完成条件。

[指确证从未配置远端的虚线。] 本地清理到完成有一条较短路径，但条件是有依据地确证从未配置远端，并满足登记资格。把 Memobase 地址临时清空，不会抹去历史义务。历史未知，或者历史上配置过而现在远端清理能力不可用，都会阻断完成。这里宁愿明确留下未完成状态，也不能把无法检查冒充成没有数据。

[指任务完成与失败重试，再沿虚线返回登记节点。] 本地和必需远端全部通过后，独立登记写 online_complete，再按租约完成主库任务。失败会留下通用 cleanup_failed，十秒后可再次领取；后台逐个领取任务，租约两分钟，单任务处理时限九十秒。这里没有固定重试次数上限，也没有另一条独立死信队列。failed 是清理尚未完成，不是用户重新恢复 active；pending、failed、completed 都继续阻止旧主体访问和写入。运营恢复只能重启既有未完成删除，不能替代完成核验。

还要把在线完成与备份范围分开。在线完成后，备份可能仍在规定的保留窗口内，页面和记录要分别表达最迟淘汰日期，不能声称所有副本已经物理擦除。恢复旧备份时，必须在隔离环境执行 replay 和 verify，重放删除墓碑、重新清理本地、核验远端现场与稳定登记水位，之后才能人工切流。旧 completed 记录不能直接当作今天恢复后仍然安全的证明。过期进度元数据会清理，防旧主体复活的墓碑仍要保留。

[回看小林的完整路径。] 小林匿名使用时有主体，注册保留这个主体并绑定凭证；如果登录别的账号，切换主体但不自动合并。申请删除返回 jobId，旧会话被拒绝，后台清本地、履行历史远端义务、核验后才完成。删除完成以后，同一台设备可以重新获得新的匿名主体；设备相同，不代表旧用户被复活。这条完整路径，才能解释为什么登录、登出、删除不是同一个按钮换三个名字。

现在请大家回答：远端服务暂时连不上，能不能先把配置删掉，让任务显示完成？[停顿。] 不能，历史远端义务不会因此消失，失败还要保留访问屏障。再问：删除返回 202 后，立刻查询到 failed，是否应该把用户恢复登录？也不能。失败表示工作没完成，屏障仍在，应该修复原因并重试。最后一个问题：恢复昨天备份时，为什么不能只看备份里已经有 completed？因为那是过去的记录，恢复后的现场必须重新验收，并重放独立登记中的删除义务。

这一张希望大家学会把三个阶段分清：受理是承担持久义务，清理是执行工作，完成是满足可核验条件。认证负责找到主体，授权负责限制动作，生命周期屏障负责让退出承诺在并发、失败和恢复后仍然成立。下一张进入 04，我们回到一次用户语音，从声音进入系统开始，顺着真实时序看这些模块怎样协作。

## 教师备查：节点、连线与源码

以下不必照读。本章数字与作用域名称遵循当前源码，日后新增用户表或调整协议时应同步复核。Graphify 项目解释器指针缺失，采用图源、验收记录与直接源码核查。

图稿：[03 图源](E:/Documents/球球/qiuqiu-master/architecture/archify/03-identity-data-lifecycle.json)、[03 验收记录](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.receipt.md)。

| 节点 ID | 核查位置与教学边界 |
| --- | --- |
| `client` | [客户端会话](E:/Documents/球球/qiuqiu-master/client/lib/services/session_service.dart:1)、[账号入口](E:/Documents/球球/qiuqiu-master/backend/cmd/server/session_api.go:45)、[注册绑定当前主体](E:/Documents/球球/qiuqiu-master/backend/internal/auth/session.go:191)、[密码哈希与表单规则](E:/Documents/球球/qiuqiu-master/backend/internal/auth/credentials.go:38)。匿名优先，登录不合并数据。 |
| `session` | [认证及生命周期](E:/Documents/球球/qiuqiu-master/backend/internal/auth/session.go:237)、[刷新轮换](E:/Documents/球球/qiuqiu-master/backend/internal/auth/session.go:284)、[WebSocket 认证](E:/Documents/球球/qiuqiu-master/backend/internal/ws/handler.go:168)。用户 HMAC 令牌不能叫运营 JWT。 |
| `user-api` | [隐私 API 与 jobId 例外](E:/Documents/球球/qiuqiu-master/backend/cmd/server/privacy_api.go:13)、[画像 API](E:/Documents/球球/qiuqiu-master/backend/cmd/server/portrait_api.go:1)、[本地主库导出](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/postgres.go:101)。数据归属来自 claims.Subject；当前修改、导出、删除均检查 user:read。 |
| `operator-auth` | [运营凭证分支](E:/Documents/球球/qiuqiu-master/backend/cmd/server/operator_auth.go:62)、[角色作用域](E:/Documents/球球/qiuqiu-master/backend/internal/operatorauth/operatorauth.go:51)、[JWT 核验](E:/Documents/球球/qiuqiu-master/backend/internal/consoleauth/jwt.go:20)。个人令牌与 JWT 撤销语义不同。 |
| `operator-api` | [逐路由授权](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_api.go:178)、[幂等写入](E:/Documents/球球/qiuqiu-master/backend/cmd/server/operator_write_api.go:46)、[删除恢复入口](E:/Documents/球球/qiuqiu-master/backend/cmd/server/console_domain_recovery.go:134)。恢复任务不等于恢复数据或强制完成。 |
| `admission` | [登记先行及受理回调](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:196)、[当前进程断连](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:683)、[外写锁](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/jobs_pg.go:38)。202 仅受理，不虚构 Redis 断连广播。 |
| `registry` | [独立登记](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/registry.go:17)、[主库租约任务](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/jobs_pg.go:47)、[隔离恢复工具](E:/Documents/球球/qiuqiu-master/backend/cmd/privacyctl/main.go:123)。文件登记与 PG 工作租约不是同一存储。 |
| `local` | [27 张表清单](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/participants.go:10)、[本地清理事务](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/jobs_pg.go:72)、[提交屏障](E:/Documents/球球/qiuqiu-master/backend/migrations/060_user_data_write_barrier.sql:1)、[手记任务屏障](E:/Documents/球球/qiuqiu-master/backend/migrations/061_journal_generation_tasks.sql:16)。保留公共比赛事实和墓碑。 |
| `remote-fence` | [非创建式远端删除](E:/Documents/球球/qiuqiu-master/backend/internal/memory/memobase_delete.go:23)、[远端执行检查](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:188)、[写触发器](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy_schema.sql:15)、[崩溃 claim 回收](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:402)。先排空再清理，不能只按 claim 年龄回收。 |
| `remote-data` | [业务表和用户键清理](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:279)、[现场复核](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:327)、[专属存储](E:/Documents/球球/qiuqiu-master/docker-compose.yml:102)。七类用户表、三类 Redis 键按现有清单计。 |
| `proof` | [证明字段及 GET 404](E:/Documents/球球/qiuqiu-master/backend/internal/memory/memobase_delete.go:44)、[远端历史义务](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:111)、[恢复重新核验](E:/Documents/球球/qiuqiu-master/backend/cmd/privacyctl/main.go:197)。零字段必须存在；DELETE 404 不足以完成。 |
| `status` | [逐任务清理、完成与失败](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/service.go:256)、[租约完成和重试](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/jobs_pg.go:103)、[元数据过期](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/postgres.go:347)、[恢复备份隔离](E:/Documents/球球/qiuqiu-master/scripts/backup/run.mjs:87)。failed 保留屏障，online_complete 不等于备份物理擦除。 |

连线覆盖：`client-session`、`session-user`、`request-deletion`、`operator-scopes`、`durable-deletion`、`claim-cleanup`、`remote-obligation`、`remote-purge`、`remote-evidence`、`verified-finish`、`local-only`、`failure-retry`。五段导读全部在正文展开；灰色本地完成分支和失败回路均有条件说明。
