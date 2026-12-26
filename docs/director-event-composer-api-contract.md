# 导演台完整事件 API 契约 v1

2026-10-16；本文件是实施契约，新增端点不改变旧事件 API。

## 端点与 Go 接口

实际根路由 `/api/matches/{matchId}/compositions`，沿用现有运营认证及权限控制：

- `GET /` → `{compositions: Composition[], matchFactVersion: number}`
- `GET /{id}` → `Composition`
- `GET /{id}/revisions` → `{revisions: Composition[]}`，按修订顺序返回不可变历史
- `POST /preview` → `CompositionResult`，无写入，无 outbox
- `POST /` → `CompositionResult`
- `POST /{id}/revisions` → `CompositionResult`，请求内 `composition.id` 必须对应 URL

```go
type CompositionRepository interface {
 PreviewComposition(context.Context, string, CompositionCommand) (CompositionResult, error)
 PublishComposition(context.Context, string, CompositionCommand) (CompositionResult, error)
 Compositions(context.Context, string) ([]Composition, int64, error)
 Composition(context.Context, string, string) (Composition, error)
 CompositionHistory(context.Context, string, string) ([]Composition, error)
}
```

创建和修订统一使用 PublishComposition，expectedRevision=0 表示创建；修订端点要求 expectedRevision≥1，不能通过新建端点绕过更正权限。ErrConflict 映射409；ErrInvalid 映射400；ErrNotFound 映射404。同 commandId 同请求重放返回同一已提交结果；同 key 不同请求报409。commandId 持久化；前端在首次发送前写入本机草稿，失败重发必须复用。operatorId 始终由服务端认证身份覆盖。

## 请求示例

```json
{
 "commandId":"cmd-uuid", "expectedRevision":0, "expectedMatchFactVersion":12,
 "operatorId":"由服务端认证覆盖", "mode":"publish", "reason":"首次发布",
 "composition":{
  "id":"cmp-uuid", "matchId":"test", "revision":0,
  "period":"second_half", "clock":"62:00", "clockUnknown":false, "endClock":"62:08",
  "title":"连续攻防补射得分", "description":"西班牙补射得分",
  "source":"operator", "sourceDetail":"现场画面", "linkedEventIds":[],
  "actions":[{"id":"a1","kind":"pass","teamId":"home","actors":[{"kind":"player","state":"known","name":"亚马尔","teamId":"home"}],"targetActionId":"a2","relation":"precedes","result":{"main":"completed","ballDestination":"in_play","possession":"home"},"area":"右路","methods":["ground"],"clock":"62:00","note":"","evaluationTags":[],"evaluationReason":""}],
  "outcomes":[{"id":"g1","kind":"goal","actionIds":["a2"],"teamId":"home","ruling":"valid","review":"none","verification":"partial","source":"现场画面","description":"补射得分","goal":{"attribution":"normal","scorer":{"kind":"player","state":"unknown","teamId":"home"},"assist":{"state":"unknown"}}}],
  "substitutions":[], "tacticalStates":[], "shootoutKicks":[],
  "response":{"mode":"auto","intensity":3,"recommendedAction":"","manualText":""}
 }
}
```

动作 kind 字典：receive/pass/carry/dribble/shoot/run/screen/feint/dummy/press/mark/double_team/recover/tackle/intercept/block/clear/save/come_out/claim/punch/distribute/duel/aerial_duel/slide_tackle/hold/push/hand_contact/other。

发生时间无法确认时使用 `clockUnknown=true`，服务端清除草稿中从主时钟带出的猜测 clock，并返回待核实提示；已知结束时间可单独保留。稍后补录时间保留原 FactID、推进事实修订，不再计分，也不改主时钟。

人员 Actor：`kind=player|players|team|unknown`；单个人 `{kind,state,name,teamId}`；多人放 actors 数组。state=known|unknown|none|not_applicable，不能用空名假扮确认无人。

结果 `kind=goal|foul|restart|discipline|injury|review|phase|score_calibration|other`。公共字段 id/factId/factRevision/kind/actionIds/linkedEventId/teamId/participants/ruling/review/verification/source/description；participants 为 `{role,actor}`。ruling=valid|invalid|pending；review=none|checking|complete；verification=confirmed|partial|unknown。候选 mode=candidate 不计分，不触发球伴。

Goal `{attribution:normal|own_goal|unknown,scorer:Actor,assist:{state:unknown|none|known,player?:Actor},calibrationFactId?:string}`。正式助攻仅0或1；乌龙球员属于对方；允许射手待核实。

Score calibration `{before:Score,after:Score,reason:string}`，挂在 outcome.calibration。after 作为显式账本校准，不伪造进球；随后补录 goal.calibrationFactId 引用校准事实。系统校验容量与归属，补录不加分，取消对账进球减分。

Substitution `{id,teamId,off:Actor,on:Actor,clock?,reason?,source?}`，每组产生稳定子事实，不能跨队错配。TacticalState `{id,teamId,kind,content,startClock,endClock?,endsStateId?,source?}`。ShootoutKick `{id,opportunityId,teamId,kickNumber,attemptNumber,kicker:Actor,goalkeeper:Actor,result:scored|missed|saved|pending,ruling:valid|invalid|pending,previousAttemptId?}`，同一机会只允许一个有效尝试；主罚分独立于比赛分。

## 返回及权威来源

`CompositionResult={composition, snapshot, matchFactVersion, warnings, publication?, replayed?}`。Composition 附带 revision/status/createdAt/updatedAt；发布后每项 outcome/substitution/state/kick 有 factId/factRevision。preview 返回同样影响预测，publication 不落库。Snapshot 增加 shootoutScore、当前公开 compositions 和有效 tacticalStates；候选及已撤销编排不进入公开过程。

父编排拥有公共信息、动作和关系；正式结果的唯一权威为 MatchEvent / FactLedger 的新增 typed FormalOutcome 字段（独立 JSONB 列），不放 Evidence。父表只持有 outcomeId→FactID+revision 引用，读取时从事实恢复编辑字段。历史发布保留精确版本快照。动作／参与者／关联有独立表和键约束。无正式结果的纯过程也能发布，不造 operator_note 事实。

一次命令在比赛锁与一事务中校验 expectedMatchFactVersion、父版本和 commandId；然后写事实及修订、父编排、对子事实引用、比分对账归属、唯一 outbox。matchFactVersion 是由事实追加序列、编排发布和旧接口状态变更共同推进的比赛写入水位；旧事实确认／撤销／冲突裁决也推进独立持久水位，不改写原 RecordedSequence。事实子项不单独 enqueueMatchEvent。typed 子事实必须通过完整编排修订，旧单事实更正入口会拒绝拆开修改。

统一 publication 在既有 Subscribe / EventObserver 以一条 MatchEvent 传输；其新增 `publication` 字段包含 CompositionPublication。该消息是传输封套，不在 MatchEvent 事实账本中伪造记录。封套 `{id,compositionId,compositionRevision,matchId,responseMode,kind,composition,factIds,snapshot}`。kind=initial|supplement|correction；普通补充默认 responseMode=facts_only；重大新增及逆转使用 auto 或人工覆盖。球伴每封套一次决策，不按孩子循环触发。

## 比赛控制及历史

`PATCH /api/matches/{matchId}/clock` 使用独立 clock version 和 commandId，返回权威时钟；`GET /api/matches/{matchId}/clock/history` 返回最近的归因操作。阶段应用的事实、时钟、操作历史与通知 outbox 同事务提交；暂停计时只记录时钟操作，不生成比赛中断事实。最低补时、实际补时、校准前后值、来源／原因和操作者均保留。通知消费者读取最新时钟，迟到消息不能倒拨锚点。
