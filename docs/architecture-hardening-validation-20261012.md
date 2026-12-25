# 阶段 0 实施与验收记录

日期：2026-10-12，追加修复与复验更新于 2026-10-13。实施提交：`master@c0a1b53`，补丁 `458c4f1`（原基线 `a7e5100`）。阶段 0 已按用户验收决定完成：外部供应商日志、全部副本及 30 天淘汰免除进一步验证，以验收豁免关闭；其余记录仍区分实际测试与历史未测边界。Memobase 原版失败与补丁修复分别记录，当前状态见文末及 [10 月 13 日报告](research/memobase-erasure-validation-20261013.md)。

## 本轮实现

- 用户生命周期统一 27 张用户表清单、导出脱敏、写入 trigger、持久删除任务和独立最小登记。删除接受等待旧主体外写屏障，关闭活动 WS/陪看状态；独立锁连接池避免持锁后再次借用业务池造成耗尽，单业务连接真实 PG 回归先失败后通过。失败保留可重试任务，远端失败不阻止本地清理。
- 登录与注册明确分开。删除后旧凭证不能重新创建关系，同设备再次进入分配新匿名身份，主动注册绑定新的有效主体。
- 反思固定素材、触发原因、场次和序列，持久保存领取租约、步骤 checkpoint 与完成审计。main 两种存储均装配有界账本恢复源，终场从持久事实/生命周期发现；post_match 手记以独立任务恢复。恢复路径使用可取消、可返回错误的一致事实投影，读取失败留待重试；素材与终场均持久化成功后才确认分页游标。
- 发布镜像增加管理台、知识 seed 和 privacyctl；生产配置校验、liveness/readiness/degraded、signal 后 HTTP 与后台退出等待、迁移 checksum 和独立删除 volume 已落地。
- 备份 CLI 写 custom dump/SHA-256/删除水位，限制 30 天并仅创建隔离恢复库。生产首次显式初始化登记，丢失 authority 时拒绝启动、写登记或恢复放流。淘汰发现缺失/损坏 manifest 时明确报告失败并保留未决文件，继续清理其他可验证的过期备份。

## 已执行验证

| 验证 | 命令或入口 | 实际证据 |
| --- | --- | --- |
| Go 行为回归 | `DATABASE_URL=postgres://qiuqiu_test@127.0.0.1:52334/qiuqiu_root?sslmode=disable QIUQIU_REQUIRE_POSTGRES=1 go test ./... -count=1`，backend module | 最终全量执行成功，包含真实 PG；尚未替代容器验收 |
| 用户表归属 | `TestPostgresUserDataInventoryCoversSchemaAndLifecycleBarriers` | 27 张含 user_id 的业务表全部登记并有正确 INSERT/UPDATE trigger；墓碑唯一例外 |
| 身份与删除 | privacy/auth/server 公共 seam | 重复请求同任务、无请求不能删除、故障不误报、最小登记、旧凭证失效与新身份；清理期间丢失 authority 保持失败，登记完成后 DB 提交失败可重启重试 |
| 反思恢复 | memory/interaction/companion/server/matchstate | 固定素材与幂等完成、慢 adapter 后续租约、账本分页失败重读、公开事实修订校验、删除竞态、PG 重装配、profile 5xx 后同 adapter 恢复；事实/配置/时钟读取故障与取消返回错误，终场持久化失败不推进游标，手记重试保留正确赛季 |
| 迁移 | `TestPostgresRelease*` | 空 schema、兼容扩展、旧数据保留、四实例升级、重复启动、内容漂移拒绝和 legacy checksum |
| 客户端 | `dart analyze` 登录改动；`flutter test --no-pub test/login_credential_test.dart test/session_service_test.dart` | 分析无问题，11 项通过；pubspec.lock 保持基线内容 |
| 备份 CLI | `node --test tests/unit/backup-policy.test.mjs` | 5 项通过，包括真实 subprocess、Windows junction 入口与损坏 manifest 失败报告 |
| 真实备份恢复 | `scripts/backup/run.mjs create/restore` + privacyctl，临时 PG 测试库 | 已删测试用户 0 条、其他用户保留；从未配置远端的声明下本地验证通过，默认 unverified 恢复失败并隔离 |
| 发布静态检查 | Docker Compose fixture config、Node syntax、git diff check | 配置与脚本检查通过；未启动既有服务 |

测试 PostgreSQL 17 位于临时集群的 127.0.0.1:52334，业务测试库彼此隔离，未操作既有 Docker PostgreSQL。测试结束后停止临时集群。生产 CI 另声明 pgvector/pg16，尚须实际 CI 运行证据。

知识库、最小 companion 迁移、删除 worker 和事实恢复故障测试使用独立 schema，避免公共 fixture 相互污染。事实投影 fixture 执行实际非向量迁移，排除不参与该行为的 046 向量表迁移；生产迁移路径与完整 schema inventory 验证保持原合同。

## Standards

双轴审查中的规范问题已修：登记写入每次校验 authority；备份淘汰对缺失/损坏 manifest 报告失败。连接池耗尽风险采用独立锁池解决，真实单连接回归通过。清理期间丢失登记不会将数据库任务标为 completed，最终提交中断仍可恢复。
本轮验收脚本补齐错误响应与随机密钥脱敏、嵌套 finally 清理、容器 create 后立即登记、清理失败结果记录，以及知识 fixture 恢复成功后才报告 restored。

## Spec

反思和手记不再把数据库读取故障当作无素材或推进分页，终场持久化失败重读同页。相应故障、取消与重试回归通过。完整容器、代表性旧 schema 升级与本地隔离恢复已追加通过；原版远端完整 purge 失败的历史证据见专项报告，补丁在线清理已于 10 月 13 日 50/50 通过。
本轮 Spec 审查修正 DELETE 在释放延迟 fixture 前返回的判定；旧 provider UUID 重建仅记录能力边界，手工恢复与本地身份合同分别据实际证据报告。

## 10 月 12 日闸门状态（历史）

- Docker 镜像构建及完整容器的启动、管理台登录、知识编辑/回答、WS 和重启链路现已通过，见下方追加验收。网络超时不再作为这些链路的未验收理由。
- 固定原版 Memobase `0.0.42` 的数据库级删除通过，Redis queue/在途 LLM 的清理实测失败。当时 production participant 执行 DELETE/确认不存在后仍返回未验证，保持删除 failed/retry；可达健康探针不代表删除完成。后续补丁要求严格在线证明，见文末。
- 真实远端日志、备份副本及 30 天淘汰、完整断电点与兼容回滚边界仍待验收。Docker PG16 的代表性旧 schema 升级和本地隔离恢复已追加通过；备份工具和部署操作说明不会自动安装定时任务。
- Windows 安全防护拒绝一次临时 server.exe 启动；保留系统设置，未将该启动当作验收成功。privacyctl 与 Go 测试可正常运行。
- 当前 checkout 没有 graphify-out，无法执行知识图更新；仓库也没有 issue-tracker 配置，本轮使用已确认路线与 ADR 作为规范来源。

原始阶段 0 闸门记录已由 10 月 13 日用户验收决定关闭，进入知识检索与运营查询改造。现有球球实例未切换到验收镜像，未推送远端。

## 代理与可达下载源下的追加验收

本轮构建使用仓库内 `backend/Dockerfile`，默认官方下载源保留，可通过 build args 显式覆盖。
使用 Go `https://goproxy.cn,direct`、Flutter `https://pub.flutter-io.cn` / `https://storage.flutter-io.cn`，基础镜像从可达镜像源获取后本地标记。
正式 Dockerfile 构建退出码为 0；镜像 `qiuqiu-stage0-20261012` 的 manifest list 为
`sha256:9ea0a68292734f1777992888c837da962ed8d37823daa3ce53a2730e62a4b926`。
镜像包含后端、privacyctl、Flutter Web、管理台、Live2D、121 个知识 seed 和 64 个迁移文件。
`.dockerignore` 排除本机编译产物，正式重构建复用的是已执行的 Docker 构建层；没有宣称所有官方站点在无缓存机器上均可达。

```powershell
docker build --progress plain -f backend/Dockerfile --build-arg GOPROXY=https://goproxy.cn,direct --build-arg PUB_HOSTED_URL=https://pub.flutter-io.cn --build-arg FLUTTER_STORAGE_BASE_URL=https://storage.flutter-io.cn -t qiuqiu-stage0-20261012 .
$env:QIUQIU_RELEASE_IMAGE = 'qiuqiu-stage0-20261012'
$env:PLAYWRIGHT_EXECUTABLE_PATH = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
node scripts/evals/docker-release.mjs
node scripts/evals/memobase-deletion-e2e.mjs
```

| 追加验证 | 实际结果 |
| --- | --- |
| 完整镜像与空库 | 独立 `qiuqiu-release-*` compose 项目，PGVector/PG 16.14 + Redis；显式初始化删除登记、空库迁移、`/ready`、Web 和管理台资产均通过 |
| 用户身份 | 真实 HTTP 匿名签发、注册、换设备正式登录、refresh 保持同一主体，通过 |
| 运营身份与浏览器 | APP_TOKEN 创建 director，临时密码登录、强制改密、正式 JWT 登录与 refresh，通过；本机 Chrome headless 真实管理台登录和知识页面挂载通过并留截图 |
| 知识与重启 | 121 条 seed、修改既有条目、新建条目、WS 返回保存的逐字答案，通过；重启后 HTTP/WS 保留策展结果与既有用户会话 |
| Docker 旧 schema 升级 | 在独立 PG16 库载入 001–057 的实际 migration 与旧身份/凭证/知识数据；最新镜像 privacyctl 升级并重复重放，63/63 migration checksum、27 个写入屏障及反思/手记任务表存在，旧数据保留 |
| Docker 本地隔离恢复 | 从删除前 custom dump 恢复到独立数据库：默认 `unverified` 重放拒绝且主体保持 pending；本测试从未配置远端，显式 `never-configured` 后重放/verify 通过，27 张用户表的已删主体行数总和为 0，另一用户凭证 1/会话 2、共享比赛 1 保留，旧主体再次写凭证被 trigger 拒绝 |
| Memobase 真实 purge | 固定 `0.0.42` 镜像，DELETE + GET 404、用户 DB 行/画像缓存清理、其他用户保留及重启后无用户行通过；DELETE 返回时仍有 1 个在途 LLM 与用户 Redis queue/lock，完整 purge 未通过 |
| Memobase 隔离恢复 | 删除前备份恢复到独立数据库后仍含旧用户与画像；手工重放 SQL 删除后清零。此证据不代表自动 registry 重放、远端副本或 LLM provider 数据删除已实现 |

Memobase 使用真实 HTTP、PostgreSQL、Redis 和官方镜像，LLM 使用可控延迟 HTTP fixture。
记录的私有文本是合成测试标记；延迟响应在删除返回后从 fixture 到达 Memobase，不能称为对终端用户泄漏。
详细版本、请求时序和恢复限制见 [Memobase 真实验收报告](research/memobase-live-acceptance-20261012.md)。
所有验收数据写入独立项目、数据库和卷，结束后清理测试栈。Docker runner 修正 `PORT=0` 在重启时重新分配宿主端口的问题；浏览器缺依赖不得跳过计通过，失败也保留 result/logs。

本地证据位于 `artifacts/evals/docker-release/`（build.log、result.json、release-flows.json、logs.txt、console-knowledge.png）
和 `artifacts/evals/memobase-deletion/`（result.json、logs.txt、合成数据备份）。这些运行产物按仓库规则不入 Git。
Docker 恢复证据另外包含 `release-recovery.json`、旧 schema SQL fixture 和合成数据 dump；恢复库没有启动业务服务。
Docker 场景调用的是实际 pg_dump/pg_restore 和镜像内 privacyctl；备份 Node CLI 的调用路径仍采用前轮真实 PG 证据与本轮单元回归，不把手工 dump 声称为部署了自动备份任务。
本轮 `node --test tests/unit/*.test.mjs` 为 27/27 通过、0 skip，所有新增验收脚本通过 Node syntax check。
最终隔离项目为 `qiuqiu-release-92e76a5b`（ok=true、cleanup.ok=true）和 `qiuqiu-memobase-acceptance-81f762f7`（16 项中 13 通过、3 失败，blocked、cleanup.ok=true）。
Memobase DELETE 于 `11:42:35.268Z` 返回，延迟 fixture 于 `11:42:38.180Z` 释放；`11:42:38.191Z` 仍收到新的合成私有模型输入。该时序直接证明当前完整硬删除合同未通过。

## 10 月 13 日删除屏障修复

固定上游补丁现采用持久墓碑、跨实例排空和持久 operation claim，连接失锁不等于任务结束。
七张用户表、Redis 画像/队列/锁及在途任务都通过实时核验后才完成；backend 必须核验严格 attestation，旧 provider 的 DELETE/404 无法通过。
独立登记记录 `unknown / never-configured / configured` 来源并绑定水位；旧登记缺标记保持 unknown，配置停用、多实例后续启用或清理能力缺失均不能绕过远端义务。初始化先持久化来源证明再发布 authority，避免并发降级；可信迁移只能加强为 configured。

`privacyctl` 的 fenced 恢复和备份 CLI 现在支持隔离远端重放，要求当前来源、水位、真实清理证明及明确 verified 状态和模式同时一致。恢复旧 PG/Redis 中的 operation claim 需要先保存对应 runtime 的外部停止证据；CLI 确认旗标不会自行验证进程停止。

最终后端镜像 `qiuqiu-stage0-memobase-privacy`：
`sha256:8aa381ae749d1299a6f0a4eed449b8b8e5f09be32cc5c267a7d9a5ba75d161c4`。
完整正式 Dockerfile 重建成功；独立项目 `qiuqiu-release-de53bf8d` 的全链路 release runner 为 ok=true、cleanup.ok=true，覆盖上述空库、身份/运营登录、真实 Chrome、知识 HTTP/WS、重启、代表性旧 schema 升级和本地隔离恢复。
Node 回归为 30/30、0 skip；provider asyncio/cleanup 为 7/7；含真实 PostgreSQL 的最终 Go 全量回归通过。
最终双实例 Memobase 项目 `qiuqiu-memobase-acceptance-e683ab18` 为 50/50 通过、cleanup.ok=true，覆盖原三项缺口、跨实例屏障、失锁后实际 HTTP 取消、崩溃/删除中断、Redis 故障、旧 PG/Redis 备份及独立登记重放。
完整结果与精确镜像 ID 记录于 [专项验收](research/memobase-erasure-validation-20261013.md)。

原版对照再次复现于 `qiuqiu-memobase-acceptance-27071ceb`，13/16 通过、3 个原始缺口失败，cleanup.ok=true。历史失败保持为失败证据，不覆盖为补丁成功。
全部测试使用独立容器、数据库和合成用户内容；现有球球实例未替换，未推送远端。2026-10-13 用户明确免除外部供应商日志、全部副本及 30 天淘汰的进一步验证，阶段 0 验收接受并完成，进入阶段 1。完整故障与兼容回滚保留历史验证边界；上述豁免没有生成新的测试或生产证据。

## 阶段 1 实施与自动化闸门

知识库改为不可变 generation：条目、trigger 索引和向量缓存一起原子发布；预热最多 4 路、可取消；嵌入失败或 100ms warmup 等待预算耗尽时整代确定性降级关键词检索。每次检索共享一个 200ms 总 deadline，warmup 与 query embedding 不再叠加超时。Store reload 串行化，后发的同 ID 编辑不会被旧快照覆盖。检索结果深拷贝，调用方不能改写 generation；服务退出时关闭预热 worker。

运营读取统一携带 `AbortSignal`。`useAsync` 对请求版本、卸载、StrictMode 重挂载、乱序错误和 loading 完成做保护；DirectorLive 的手动配置/时钟/时间线读取，以及 LiveMonitor 回合回放，也复用同一取消与 latest-wins 规则。写操作继续沿用原有认证刷新、幂等键和重试路径，不携带读取取消语义。

阶段 1 自动化验证：

| 验证 | 命令 | 结果 |
| --- | --- | --- |
| 知识代际、慢/失败 embedding、预热并发与 nil context | `E:/Documents/球球/qiuqiu-master/.tools/go/bin/go.exe test ./internal/knowledge -count=1` | 通过，包含旧代际重载隔离、最多 4 路预热、预算降级和结果不可变测试 |
| 后端全量回归 | `E:/Documents/球球/qiuqiu-master/.tools/go/bin/go.exe test ./... -count=1` | 全部通过 |
| 运营查询竞态/取消/错误归属 | `npm test -- --run`（`console/`） | 31/31 通过，4 个测试文件 |
| HTTP adapter signal 转发与取消 | 同上，`console/src/api/client.test.tsx` | 通过；GET 取消不重试，AbortError 保留 |
| 类型检查与构建 | `npm run build`（`console/`） | 通过；仅有既有 chunk 体积提示 |
| 工作树格式检查 | `git diff --check` | 通过 |

这些证据覆盖阶段 1 的可控慢/失败 adapter 和 HTTP 请求层；真实浏览器音频、Android、WS 重连及领域恢复仍留在阶段 2，不在本轮自动化闸门中宣称完成。

## 阶段 2 实施与自动化验证（2026-10-14）

阶段 2 的后端用户回合执行、客户端会话执行、共享 Live2D/观测连接和领域恢复已实施。后端将去重、设置、事实刷新、取消、调度、投递与 trace 收口到 `user_turn_execution`；客户端 `SessionExecution` 负责采集、ASR、播放、抢断、重连和释放；Live2D Web 与 Android WebView 共用同一 HTML 执行页；恢复命令按领域执行删除、反思、backlog、提醒、事实 outbox、数据源和自动播报，并保留权限、幂等、状态/删除屏障和审计。

| 验证 | 命令或入口 | 实际结果 |
| --- | --- | --- |
| 后端全量回归 | 隔离 PG16.14，`go test ./... -count=1 -p=1 -json`（`backend/`） | 36 个测试包通过、11 包无测试；63/63 迁移有 checksum；全部 PG 用例执行，仅按需知识素材消费用例跳过 |
| Flutter 全量回归 | `flutter test --no-pub`（`client/`） | 273/273 通过；日志 `artifacts/evals/stage2-flutter-final.log` |
| 客户端分析与构建 | `dart analyze` 本轮执行/认证/采集文件、`flutter build web --release --no-pub`、离线 `:app:assembleDebug` | 分析无问题，Web release 与 Android debug APK 构建通过 |
| Console | `npm test -- --run`、`npm run build`（`console/`） | 45/45 通过，6 个测试文件；类型检查与构建通过 |
| Node 全量回归 | `node --test tests/unit/*.test.mjs` | 32/32 通过，0 skip |
| Web 音频与 Live2D | `node --test tests/unit/web-audio-guards.test.mjs`、`node scripts/live2d-bundle/regression.mjs` | 音频 3/3；17 motion/presentation/idle/voice 回归通过 |
| Web mounted 会话 | `node scripts/evals/stage2-client.mjs` | 5/5：采集→ASR 终稿→TurnPlan→真实播放/ended、播放中抢断及迟到完成屏障、WS 重连幂等、退出释放、Live2D 资产失败恢复 |
| Web mounted 边界 | `node scripts/evals/stage2-client-boundaries.mjs` | 4/4：权限拒绝保留文字投递、自动播放拒绝后手势恢复、短期 access 到期后 refresh 轮换与新连接投递、注销吊销并在 5 秒内释放采集和 WS |
| 领域恢复 | `go test` memory/privacy/proactive/matchstate 定向 PG 回归 | backlog、反思、删除、提醒、事实 outbox 的成功、重复、审计和删除/撤销屏障通过 |

Web 挂载证据覆盖真实 Chrome 与隔离后端：麦克风注入采集帧，真实 ASR/TTS HTTP adapter 连接本地 MiMo-compatible fixture，验证 WAV 输入、ASR 终稿、TurnPlan、合法音频实际解码/播放和终态回执；iframe 收到的 `holdMs` 与后端回复一致。最终 ASR/TTS 调用计数为 7/6，清理成功，结果保存于 `artifacts/evals/stage2-client/result.json`，浏览器结果在 `artifacts/evals/browser.json`。

边界验收结果在 `artifacts/evals/stage2-client-boundaries/`。短期 token 使用验收环境的签名键，由真实后端 watchdog 判定到期，客户端续期并在新连接继续同用户投递；旧连接关闭且不重复投递。注销由设置页触发，旧 refresh 返回 401，采集与连接立即释放并停止自动重连。在途续期返回不能重新保存旧凭证，401 清理后的匿名回退也必须保留原 generation；待终稿、重连语音和待发送命令全部丢弃，认证拒绝后迟到的录音事件不能重新入队。旧播放的 started/ended/completed 不能发布成功回执，实际 interrupted 仍被记录。

数据库证据在 `artifacts/evals/stage2-pg-latest/result.json`：Fact Outbox 恢复、运营幂等记录与审计共用事务，结果审计失败会回滚队列和幂等写入；事务外保存受控失败尝试，成功提交及重放分别验证。发布与事实变更共用比赛锁，旧确认不会在撤销后发布；最新撤销通知仍可重试。临时容器及匿名卷已清理。

原生采集的 start/stop/dispose 串行释放并检查 generation，覆盖释放、迟到启动和收口竞态。新采集重置话轮判定链，延迟旧句收口不能让下一句继承已结束状态。Android 调试 APK 已通过最终离线 Gradle 构建（20 秒），日志在 `artifacts/evals/stage2-android-final.log`；构建不等于真机验收。Android 真机、真实麦克风/外部 ASR/TTS、真实比赛及阶段 3 灰度仍待执行，因此阶段 2 双平台现场闸门保持待验。

### Standards

阶段 2 全量与增量审查中发现的 HoldMS 漏传、VAD 判定链继承和注销期间 401 匿名回退问题均已修复，合同、延迟采集与凭证存储竞态回归通过。Standards 定向复查的未关闭代码问题为 0；该结论独立于现场验收状态。

### Spec

迟到音频不能发布旧成功回执；注销立即释放资源，同时清空待终稿和待发语音，普通断网仍按原领域语义恢复。Spec 增量复查的代码阻塞项为 0；Android 真机与真实比赛仍按路线要求保持待验。
