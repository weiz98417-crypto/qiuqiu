# 04 主动触发与调度验收记录

日期：2026-10-14。源码：`E:/Documents/球球/qiuqiu-master`。
核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，加本轮工作树中的提醒文案接线修复。

## 交付及字节绑定

- diagram_type: workflow
- output: E:/Documents/球球/qiuqiu-master/architecture/showcase/04-runtime-match-event.html
- specification: E:/Documents/球球/qiuqiu-master/architecture/archify/04-runtime-match-event.json
- specification_sha256: fe99ffe7ad0889ecda15f90ddf362716fea62ee160f1a70b8c79063f44e2efb9
- specification_bytes: 9256
- artifact_sha256: 13ea921ffa689006ddfb5fa7c33a9f49fe27b165591130e427c3fcf0a00119a3
- artifact_bytes: 724735
- validation: 9/9 showcase, 0 errors, 0 warnings
- browser_evidence: passed
- visual_review: passed
- correction_rounds: 0

图源使用 workflow v2，经 Archify validate 与 deliver 原子交付，最终 HTML 未手改。工作流模式不支持 architecture 的仓库引用字段及 --repo-root；源码映射保存在本记录，未声称由 Archify 自动核验。图为 12 个节点、12 条边、4 个泳道、5 个导读及 3 张结论卡片，使用自动布线。

## 唯一问题与分工

本图回答“非用户新话轮如何触发回应，哪些走规划，哪些绕行”。赛事为主线，观察补答、提醒、未完话题各有专用准备入口并汇入主动调度。独立表现及微反应共享直发出口，仍保留各自来源。初见和赛程异步补答只在导读说明入口差异。

节点代表处理职责与触发条件，不是独立进程。A1 拥有决策内部与人味状态，03 拥有用户语音及媒介步骤，09 拥有投递状态与回执，10 拥有事实资格及发布，05 承接记忆、提醒和话题台账。本图保留它们的接口，不重复其完整流程。

## 真实源码依据及必要边界

| 图中内容 | 当前实现与证据 |
| --- | --- |
| 公开赛事到连接 | [watchconnection.go:651](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:651)：按事件修订 deliverykey 去重，连接内最多保留 512 个键；先扫描观察补答，公开事件先下发客户端。非公开事实只更新快照并按需通知撤销，不进入常规赛事回应。[store.go:1363](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/store.go:1363)：公开资格为 public + active + confirmed/reconciled，详细状态归 10。 |
| 赛事入口与输出资格 | [proactive_gate.go:53](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/proactive_gate.go:53)：检查模式、事件白名单、引用及安静档；quiet 用户只放关键或赛点。事件 manual/quiet 标签在 [watchconnection.go:732](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:732) 覆盖输出资格。冷却属于规划，不是 Gate。 |
| 赛事先规划，再调度台词 | [watchconnection.go:742](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:742)：即使 OutputAllowed=false，仍调用 HandleMatchEvent，可更新状态；[watchconnection.go:759](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:759)：有独立表现先直发；空台词不入队，有台词才 SubmitProactive。赛点只在规划未降为普通档时升级。TTL 优先使用 Speech.Delivery，[main.go:1284](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:1284) 的 12/45 秒只是回退，图未将其标为统一期限。 |
| 观察补答优先 | [main.go:650](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:650) 装配事实 Observer；[postgres.go:59](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/postgres.go:59) 和 [store.go:1274](E:/Documents/球球/qiuqiu-master/backend/internal/matchstate/store.go:1274) 在订阅通知前执行观察处理。[agent.go:399](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:399)：可靠原文与固定表现，跳过 Director 和重新生成。[watchconnection.go:382](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:382)：接入、session_opened 与事实事件扫描可恢复补答，按关键档及剩余截止时间入队；本次已安排补答时跳过该事件的常规回应。 |
| 微反应旁路 | [watchconnection.go:738](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:738) 的自动事件调用 maybeBackchannel，manual/quiet 标签不调用；这条旁路不受常规赛事 Gate 的 allowed 结果统一控制。[backchannel.go:79](E:/Documents/球球/qiuqiu-master/backend/internal/backchannel/backchannel.go:79)：big_chance/miss/save/var_check 白名单，quiet 或用户说话/用户回合进行时禁用；至少相隔 10 秒，半场 3 次、全场 6 次，计数随连接生命周期走。[watchconnection.go:566](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:566)：直接发短文本与表现，不占 Scheduler 回合槽；可选短 TTS 异步合成，失败即弃。 |
| 到点提醒 | [watchconnection.go:455](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:455)：确定性文案按普通档及剩余 ExpireAt 入队；执行回调重新查询 pending、检查恢复资格及有效期，并经 privacy.WithUser 投递。Deliver 返回无错误后才 MarkDelivered。[watchconnection.go:533](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:533)：在线每 30 秒检查，也监听运营恢复通知，接入时可补递；没有离线推送。[beat.go:17](E:/Documents/球球/qiuqiu-master/backend/internal/proactive/beat.go:17) 的 SweepLoop 只清理过期条目并转记忆素材，不负责投递。 |
| 提醒簿来源及分类文案 | 显式请求、球队订阅及终场复盘均可产生提醒条目。[subscription_expansion.go:16](E:/Documents/球球/qiuqiu-master/backend/cmd/server/subscription_expansion.go:16)：启动立即展开，此后每 12 小时扫描未来 14 天。[fulltime_review.go:24](E:/Documents/球球/qiuqiu-master/backend/cmd/server/fulltime_review.go:24)：复盘条目终场后 15 分钟到点、2 小时过期。本轮修复消费端 [watchconnection.go:477](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:477) 及 501，均调用 [ReminderReply](E:/Documents/球球/qiuqiu-master/backend/internal/proactive/review.go:20)，按类别选择赛前提醒或复盘邀约；实际到点扫描、Scheduler 与投递回归覆盖两类文案及登记状态。 |
| 未完话题恢复 | [thread_observers.go:242](E:/Documents/球球/qiuqiu-master/backend/internal/companion/thread_observers.go:242)：每拍最多两条；未回答问题须有明确事实答案，承诺、预测和情绪话题使用确定性邀请底稿。可用记忆重措辞，Guard 不通过回到底稿。[watchconnection.go:414](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:414)：接入、session_opened 或终场扫描，普通档、TTL 60 秒；不走赛事 Gate/Director。Deliver 返回无错误后调用 AddressOpenThread；投递失败保持开放，关闭写入失败仍可能再次恢复。 |
| 初见与赛程异步补答 | [watchconnection.go:995](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:995)：初见先 SubmitProactive，普通档、TTL 30 秒，执行回调才调用 firstMeeting.Handle。另一个 session_opened 入口在 [watchconnection.go:959](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:959) 观察会话并直发 hello 表现，不能与初见规划顺序混淆。[user_turn_execution.go:155](E:/Documents/球球/qiuqiu-master/backend/cmd/server/user_turn_execution.go:155)：赛程先给等待文案再异步查询，确认仍为当前有效查询才入普通队列，执行时再次 Complete 确认。 |
| 调度边界 | [scheduler.go:195](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:195)：key 与有效期去重；用户新回合取消当前任务并插队。赛点 > 关键 > 普通只排序待执行主动任务，不主动抢占当前回合。[scheduler.go:143](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:143)：TTL 在启动前淘汰过期任务，不自动取消已启动任务。[scheduler.go:227](E:/Documents/球球/qiuqiu-master/backend/internal/conversation/scheduler.go:227)：登记音频后等待播放结束回报或超时，且任务回调已结束才释放槽。 |

提醒“登记已投递”和话题“关闭”均以 Deliver 返回无错误为调用边界，不代表客户端已经展示文字或完成音频播放。客户端回执、七态及恢复资格由 09 单独说明。图描述源码现状，不声称所有选配能力已经在某个线上环境启用。

赛事入口与专用入口经过前序两路只读审计与调度边界复核。前次交付经过两轮修正。本次根据用户授权修复复盘提醒接线，更新对应导读并重新执行 validate、deliver 及浏览器检查；本次候选无需几何修正，correction_rounds 为 0。最终冻结后未再编辑图源或 HTML。

## 浏览器证据及实际截图审阅

自动证据：[visual-check.json](E:/Documents/球球/qiuqiu-master/architecture/showcase/04-runtime-match-event.visual-check.json)。evidenceKind 为 automated-browser，状态 READ / Still，status 为 pass，HTML SHA-256 和字节数与上方一致。

| 桌面尺寸 | scrollWidth | scrollHeight | 结果 |
| --- | --- | --- | --- |
| 1440×900 | 1440 | 900 | 无溢出 |
| 1600×1000 | 1600 | 1000 | 无溢出 |
| 1920×1080 | 1920 | 1080 | 无溢出 |
| 2048×1320 | 2048 | 1320 | 无溢出 |

已通过图像工具实际审阅最终 1440×900、2048×1320 的浅色及深色四张截图：赛事主线清楚，三条专用入口汇入调度的箭头彼此分开，直发旁路线与节点不遮挡，图例、导读与结论卡片可见，画面未裁切，大屏纵向占用均衡。1440 下最小投影节点文字约 7.15px；细节可使用 Viewer 缩放。自动证据中的 visualReview:pending 保持原样，本记录的 passed 来自实际图像审阅。

本轮没有人工操作搜索、聚焦或导出，不将它们计为额外验收覆盖。应用修复的 `go test ./internal/proactive ./cmd/server -count=1` 与同范围 `go vet` 通过。未提交或删除旧图；00、README 和 Structurizr 未在本次修改。
