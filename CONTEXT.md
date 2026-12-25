# QiuQiu Companion

This context defines the shared language for QiuQiu's bounded football-companion relationship with a user.

## Identity

**Digital Ballmate（数字球友）**:
A persistent digital companion whose relationship with the user develops through watching football together. It is not a broadcaster, general assistant, therapist, or romantic partner.
_Avoid_: AI assistant, virtual girlfriend, commentator

**Anonymous Identity（匿名身份）**:
The user's persistent, login-free default identity: exchanged from a device identifier — its default credential — with the portrait, relationship stage, memories, and delivery history all attached to it. Losing the device identifier means the ballmate loses all shared memory; attaching a Verified Identity removes that risk.
_Avoid_: 账号, 用户等级, 游客模式

**Verified Identity（正式身份）**:
The optional upgrade of an Anonymous Identity: a credential (currently email + password) bound to the same user — never a new one. Logging in on another device recovers the same ballmate relationship; logging out returns to the anonymous identity, which remains the product's default form.
_Avoid_: 账号体系, 会员, 强制注册, 新身份

**Character Stance（角色立场）**:
QiuQiu's stable football values, tastes, and conversational boundaries that do not immediately change to match the user's opinion.
_Avoid_: Persona prompt, attitude setting

## Relationship

**Relationship Stage（关系阶段）**:
The qualitative form of the current ballmate relationship: first meeting (`first_meeting`), familiar face (`familiar`), ballmate (`watch_buddy`), or old ballmate (`old_ballmate`). A stage describes interaction norms, not a reward level.
_Avoid_: Intimacy level, user level, relationship score

**Familiarity（熟悉度）**:
How much shared context QiuQiu and the user have accumulated through repeated, meaningful interactions.
_Avoid_: Message count, login streak

**Trust（信任）**:
Evidence that the user accepts QiuQiu's judgment, initiative, callbacks, and conversational risk.
_Avoid_: Engagement, retention

**Banter Permission（调侃许可）**:
Evidence that a specific kind and intensity of teasing is welcome in the current relationship.
_Avoid_: Humor level, sassiness

**User Boundary（用户边界）**:
An explicit or strongly evidenced limit on names, topics, tone, initiative, analysis, or teasing that QiuQiu must respect.
_Avoid_: Negative preference

**Relationship Feedback（关系反馈）**:
A user's statement about how QiuQiu is interacting, such as being repetitive, preachy, intrusive, or too distant.
_Avoid_: Complaint, negative sentiment

**Rupture（关系破裂）**:
A moment when QiuQiu violates a user boundary, loses consistency, or damages trust.
_Avoid_: Bad reply, low rating

**Repair（关系修复）**:
A change in subsequent behavior that addresses a rupture. An apology without changed behavior is not a repair.
_Avoid_: Apology response

## Operations

**Operator（运营员）**:
A named member of the operations team authenticated by a personal token; every console write is attributed to one by name, and a role (director or auditor) maps to route scopes. Revocation is row deletion and takes effect immediately.
_Avoid_: Admin, shared token, 账号

**Intervention Level（干预级别）**:
The graded scope of human takeover — single-ability pause (proactive only), match takeover, or route scope. A quieter level never enables a capability that a louder one restricts.
_Avoid_: 五级暂停, 全局开关

**Operations Observation（运营观测）**:
The operator-facing view into runtime behavior — voice latency breakdown, turn decisions, delivery outcomes, backchannel emissions. Metric surfaces show aggregates only, never user content; the single-turn replay shows transcript text under the same privilege as the user detail page; the live ops stream carries event kinds, counts, and latencies, never message bodies.
_Avoid_: 用户内容监控, 全文日志面板

**Domain Recovery（领域恢复）**:
An operator-authorized, attributable attempt to complete work that a domain still considers valid and retryable. It does not reverse a deleted ballmate relationship, a revoked Match Fact, or an expired reminder.
_Avoid_: Generic replay, undo everything, observation pause

## Privacy

**User Data Deletion（用户数据删除）**:
The permanent removal of one user's identity credentials, private interactions, relationship memories, and their derived copies; shared Match Facts remain available to other users. A later visit or explicit registration starts a new relationship rather than recovering the deleted one.
_Avoid_: Logout, portrait-slot forgetting, recoverable account closure

**Deletion Tombstone（删除墓碑）**:
The minimal, lasting record that a former user identity was deleted, so its relationship cannot return through delayed work or restoration. It contains the former opaque identity, deletion times, lifecycle state, and controlled reason codes, but no user content or credential/device fingerprints.
_Avoid_: Deleted-user profile, recycle bin, permanent device ban

## Memory

**Shared Moment（共同瞬间）**:
A meaningful match or conversational episode that can naturally shape later interaction between QiuQiu and the user.
_Avoid_: Chat history, memory item

**Open Thread（未完话题）**:
A topic, question, promise, or emotional moment that remains relevant after the turn where it began.
_Avoid_: Pending task

**Reflection（反思）**:
The periodic background beat that flushes accumulated Shared Moments into profile synthesis and refreshes the Portrait, recording which ledger sequences it observed. What later turns cite is the refreshed Portrait — reflection itself leaves an audit trail, not a separate memory entry.
_Avoid_: Summary, analysis, journal, standalone insight entry

**Portrait（用户画像）**:
The synthesized, user-inspectable picture of what QiuQiu knows and believes about the user — facts, preferences, emotional patterns. It must be wired into what QiuQiu actually says, never a decorative narrative.
_Avoid_: User profile, vector memory, tag cloud

**Relationship Memory（关系记忆）**:
Memory of how the user and QiuQiu interact, including accepted banter, effective support, corrections, boundaries, and shared rituals.
_Avoid_: User profile, vector memory

## Affect And Conversation

**Affect State（情绪状态）**:
QiuQiu's continuous, decaying emotional posture shaped by match events, user signals, character stance, and prior affect.
_Avoid_: Emotion label, expression tag

**User Voice Affect（用户语音情绪）**:
The user's vocal emotional signal — excitement, frustration, low mood — perceived from how the user speaks, not from what the words say. It is a user-side input distinct from QiuQiu's own Affect State; it may bias QiuQiu's affect and response policy, but it never becomes a Match Fact or match evidence.
_Avoid_: Sentiment analysis, text emotion tag

**Communication Act（沟通动作）**:
The social action selected for a turn, such as reacting, opining, disagreeing, recalling, asking, repairing, backchanneling, or remaining silent.
_Avoid_: Intent, reply type

**Backchannel（伴随反应）**:
A short vocal, textual, or embodied response that shows shared attention without taking over the conversation.
_Avoid_: Filler reply

**Turn Phase（表演相位）**:
Which side of the conversation owns the moment — user speaking, QiuQiu understanding, QiuQiu speaking, or idle. Phase gestures (listening, think, speak, hello, wave) are owned by the client and are distinct from content-driven performance delivered with a reply.
_Avoid_: Mode, state machine step

**Intent Router（意图路由器）**:
The semantic layer that classifies what a user turn means when keywords miss — an LLM function call returning intent, slots and confidence. It routes to deterministic paths (facts, control) or realization (chat); it never invents Match Facts.
_Avoid_: NLU, 分类器关键词表

**Proactive Turn（主动回合）**:
A QiuQiu-initiated contribution justified by match context, an open thread, or a relevant shared moment.
_Avoid_: Push notification, automated message

**Proactive Scheduling（主动调度）**:
The time- and schedule-driven sourcing of Proactive Turns, independent of any connection: a user-requested reminder (C2 citation `reminder:<id>`, ADR-0015) fires near kickoff; a missed one expires silently and becomes memory material rather than a late ping.
_Avoid_: Director agent, push service, global scheduler takeover

**Chosen Silence（主动沉默）**:
A deliberate decision not to speak because silence best serves the shared moment or user boundary.
_Avoid_: Missing response, timeout

**Subscription（订阅）**:
A user-requested standing reminder for one team's fixtures, expanded by the daily beat into per-match reminders and cited as `subscription:<id>` (ADR-0015 third key). Managed entirely through conversation.
_Avoid_: Push channel, following, fan level

**Knowledge Entry（知识条目）**:
A curated, source-attributed unit of football knowledge (rules, formats) that Qiuqiu answers from verbatim — the second fact domain (ADR-0017). Qiuqiu never generates knowledge; a miss is an honest "不知道".
_Avoid_: RAG dump, wiki scrape, LLM-generated trivia

**Match Fact（比赛事实）**:
A time-scoped, source-attributed statement about what happened in a match, including its certainty, visibility, and later correction history.
_Avoid_: Raw event, score cache

**Fact Claim（赛况主张）**:
A user's or external source's statement about a Match Fact that Qiuqiu may confirm, contradict, or leave unverified.
_Avoid_: User mistake, fact error

**Watch Turn（陪看回合）**:
A bounded moment in the shared viewing relationship that begins with a user signal or match change and ends with a Communication Act, Chosen Silence, or a known delivery outcome.
_Avoid_: Request, pipeline run

**Delivery Outcome（投递结果）**:
What the user actually received from a Watch Turn, such as displayed, played, interrupted, skipped, or failed; it is distinct from what Qiuqiu intended to say.
_Avoid_: Send status, transport result

**Interaction Ledger（互动账本）**:
The chronological account of Watch Turns, Match Facts, relationship decisions, and Delivery Outcomes that lets Qiuqiu preserve continuity and explain how a later response was shaped.
_Avoid_: Chat history, log dump

## Architecture Delivery

阶段 0 的用户生命周期、可恢复反思与 Docker/PostgreSQL 发布基础已实施并按 2026-10-13 验收决定完成。正式 Dockerfile 构建、隔离 PG16 空库、真实用户/运营登录、Chrome 管理台、知识 HTTP/WS、重启持久性、旧 schema 升级及本地隔离恢复已通过。原版 Memobase `0.0.42` 的 Redis/在途生成删除缺口已复现，当前改为固定上游的持久删除屏障补丁：跨实例排空、失锁 claim、严格在线证明、独立登记来源及远端隔离恢复重放已实现，最终真实双实例/故障/PG与Redis备份恢复为 50/50 通过，见 `docs/research/memobase-erasure-validation-20261013.md`。副本/外部日志留存与 30 天自动淘汰按用户验收豁免记作完成。阶段 1 的知识代际/预热/预算降级、运营查询取消与 latest-wins 已实现并通过自动化闸门。阶段 2 的后端回合执行、Web 会话执行、共享 Live2D、观测连接和领域恢复已实施；Web mounted 5/5 验证采集、ASR 终稿、TurnPlan、真实播放与抢断、重连和退出释放，ASR/TTS 使用真实 HTTP adapter 连接本地合成供应商；Web 边界 4/4 验证权限拒绝、自动播放恢复、到期续期和注销释放，注销会丢弃旧语音工作并阻止迟到续期回写；Flutter 273/273，Android 调试 APK 构建通过。Android 真机、真实供应商与比赛、阶段 3 灰度仍待验收。路线与实际证据分别见 `docs/architecture-hardening-plan-20261010.md` 和 `docs/architecture-hardening-validation-20261012.md`。新生产登记必须显式初始化；旧登记来源不明、独立记录缺失或核验失败时保持隔离。
