# 导演台原型：现有功能保留对照

状态：2026-10-16，按用户“现有功能不能在改造中丢失”的要求核查并实施。此表与修订后的[原型图](assets/director-event-composer-layout.png)共同约束实现；代码及交互测试证据见[验证记录](director-event-composer-validation-20261016.md)，浏览器视觉验收仍待完成。下表源码行号为设计核查时的位置。

## 保留清单

| 当前确有的能力 | 源码证据（核查时位置） | 修订原型的位置／行为 |
|---|---|---|
| 当前比分与修改比分 | [DirectorLive.tsx](../console/src/pages/DirectorLive.tsx#L393) | 顶部比赛控制区；保留当前草稿；改分与有效进球对账 |
| 阶段选择、开始／暂停、±10 秒校时 | [DirectorLive.tsx](../console/src/pages/DirectorLive.tsx#L408) | 顶部常驻，增加明确的继续、校准时间及阶段应用；版本冲突重读并显示反馈 |
| 麦克风选择／刷新、开始／停止录音、采集状态及异常 | [VoiceDraft.tsx](../console/src/director/VoiceDraft.tsx#L214) | 三栏工作区上方常驻语音区；按钮区分录音、转写忙碌与失败，可重试 |
| 可编辑转写、结构化解析 | [VoiceDraft.tsx](../console/src/director/VoiceDraft.tsx#L123)、[转写框](../console/src/director/VoiceDraft.tsx#L243) | 同一区编辑识别文本，核对差异后合入当前完整事件 |
| 撤回本次语音 | [VoiceDraft.tsx](../console/src/director/VoiceDraft.tsx#L163) | 语音区独立入口；只撤回本次语音带来的变更，保留手工内容与后续编辑 |
| 字段冲突采用识别／保留当前值 | [VoiceDraft.tsx](../console/src/director/VoiceDraft.tsx#L250) | 语音区展开差异卡；人员、球队、时间等冲突逐项选择，不静默覆盖 |
| 双方名单与姓名／号码搜索 | [DirectorLive.tsx](../console/src/pages/DirectorLive.tsx#L485) | 左栏，明确聚焦动作／结果槽位；切名单不清内容 |
| 行为快捷选择与事件类型选择 | [BehaviorBar.tsx](../console/src/director/BehaviorBar.tsx)、[DraftCard.tsx](../console/src/director/DraftCard.tsx) | 中栏模板、动作及结果入口承接原有事件能力；原 18 类按过程、正式结果或特殊模板呈现，不能因为改了分类就丢掉其业务语义和效果 |
| 事件时间、描述、清空草稿与校验反馈 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L107) | 中栏事件公共信息和清空入口；右栏显示阻断项／待核实项，字段附近定位错误 |
| 事实候选状态、暂存候选、确认发布 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L181)、[发布操作](../console/src/director/DraftCard.tsx#L301) | 结果卡保留来源／核实及事实资格；右栏“暂存候选”与正式发布并存。候选不因暂存而产生正式比分效果 |
| 事件强度 1–5 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L171) | 右栏球伴响应设置；不与动作评价或正式判定混用 |
| 推荐球伴动作／表现 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L191) | 右栏明确标作“球伴动作”；不是足球动作，也不自动判定球员行为 |
| 自动／只记事实／人工话术 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L201)、[话术框](../console/src/director/DraftCard.tsx#L259) | 右栏保留三种处理方式；人工模式展开可编辑话术，自动模式按完整事件作一次响应决策 |
| 可搜索模板、描述／话术填入与发送预览 | [DraftCard.tsx](../console/src/director/DraftCard.tsx#L271) | 右栏“描述／话术模板”和“发送预览”入口；只更新选定字段，不清除双方动作 |
| 事实时间线、历史版本、参与人、上报／生效比分、主动话术及更正原因 | [FactTimeline.tsx](../console/src/director/FactTimeline.tsx#L85) | 底部历史区及详情抽屉；完整事件分组，不丢子结果和修订 |
| 候选确认、拉回更正、撤销、开放冲突裁决 | [FactTimeline.tsx](../console/src/director/FactTimeline.tsx#L66)、[历史操作](../console/src/director/FactTimeline.tsx#L109) | 历史区常驻候选／冲突入口；每条历史保留详情、拉回更正、撤销；候选和冲突面板提供各自操作 |
| 刷新比赛状态 | [DirectorLive.tsx](../console/src/pages/DirectorLive.tsx#L574) | 导航右上角保留刷新入口；更新失败有明确反馈 |

## 统一编排下的语音流程

选择麦克风 → 开始录音 → 停止并识别 → 修改转写 → 解析并查看合并差异 → 逐项处理冲突 → 合入当前草稿 → 右栏统一核对 → 暂存候选或发布完整事件。

人工操作和语音使用同一份草稿。音频开始采集时保存时间参考，长录音或跨阶段录音的发生时间可核对；不能把转写返回时刻当成事件时间。语音解析能够建议双方多人动作与结果，未知项显式待核实，不自动确认为正式结果。

现有单独的“确认语音并发布事件”改为合入当前草稿，再从统一入口发布；语音输入、编辑、冲突处理和撤回能力全部保留。转写失败、麦克风拒绝或解析失败不会清空手工内容。撤回操作以本次合并差异为范围；若同一字段在合入后又经手工修改，需显示差异处理，不能整体回滚旧快照。

## 外围入口与现状边界

比赛设置、阵容以及数据源与人工接管目前在[比赛设置页](../console/src/components/MatchSettings.tsx#L319)，新版顶栏提供直达入口。导演页原有的刷新能力保留；连接／重连信息目前属于监控页，不能冒称导演页已有实时连接指示。

人工／语音来源归因保留，可选择来源、本机持久草稿恢复、完整多人动作链、加时／点球阶段细化已经实现；当前运行服务尚未切换到本轮构建。

旧 parity-checklist 是历史资料；退役边界以 [ADR-0013](adr/0013-operator-retirement.md) 为准。本次保留审计不恢复已经明确关闭的旧功能或旧 operator 页面，也不把不可达按钮当作现状能力。

## 实施验收要求

上述每项在实现时都要有实际操作路径，折叠项必须可以找到和展开。语音至少覆盖正常录入、设备拒绝／无声、转写失败、手改转写、同字段冲突、撤回且保留手改、跨阶段采集及发布失败恢复。人工话术、候选确认、撤销、更正和冲突裁决不得只剩 API。

本轮已修改应用代码并添加领域、HTTP、持久性和 React 真实组件交互测试。现有比赛、知识、登录及背景数据未重置。静态图和组件测试均未计作浏览器视觉验收。
