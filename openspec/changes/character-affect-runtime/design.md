# Design

## Context

- `relationship.AffectState` 已含 `Valence/Arousal/Tension/Confidence/Engagement` 五维与 `UpdatedAt`，`affect.go` 已实现基线保护、指数衰减（Valence/Engagement 10m、Arousal 90s、Tension/Confidence 2m）与 `goal/var_check/goal_cancelled/shot_missed` 增量；但 `policy.go` 只在 `SignalMatchEvent` 分支调用 `updateAffect`，用户回合与 `EpisodeOnly` 回合没有用户情绪增量；`AffectState` 只通过 `PresentationPlan.Affect` 出现在决策里。
- `ContentPolicy` 当前包含 `Goal/RequiredAnchors/ForbiddenClaims/ForbiddenTopics/MaxSentences/MaxCharacters/QuestionAllowed/AnalysisDepth/BanterScope/ProfanityLevel/Addressing/RecentPhraseHashes`，情绪只在 `ProfanityLevel` 的 `Arousal` 阈值和 `ActAsk` 的四回合冷却中被间接使用；没有 `Tone/Stance/HedgeLevel`，也没有把关系阶段差异写进策略。
- `LLMReplyRealizer.buildMessages` 组装 `persona/relationship/memories/facts/content_policy/user_input` 六个 `contextasm` 块；`contextasm` 的裁剪顺序已经预留 `affect`（`recent_turns → memories → relationship → affect`），但 realizer 没有传 `affect` 块；`relationship` 块只输出 `关系阶段：<枚举>`、修复类别和动作名。
- Prompt bundle 位于 `backend/prompts/v1.0/manifest.json` + `realizer_system.txt`（282 tokens，SHA-256 记录在 manifest），`cmd/server/operator_handlers.go` 固定尝试 `prompts/v1.0`；`DefaultRealizerSystemPrompt` 是内置回退。
- Trace 通过 `relationship_decision JSONB` 持久化完整 `relationship.Decision`（`internal/companion/trace.go` 与 `interaction` 的 `decision JSONB`），因此给 `Decision`/`ContentPolicy` 增加可选字段不需要数据库迁移；旧 Trace 反序列化缺省为零值。
- 已有 20 组 `TestHumanityScenarioConformance`、`content_policy_test.go`、`director_test.go`、`realizer_integration_test.go` 与 24 个离线评测用例构成回归基线；`evals/catalog.json` 当前没有 character/affect 相关考点。

## Goals / Non-Goals

**Goals:**
- 让情绪真正响应完整比赛节奏与用户显式互动，保持惯性、衰减、混合度与确定性；不镜像用户、不推断高敏感情绪。
- 让情绪、关系阶段与修复状态确定性影响语言内容策略，并通过 realizer 上下文和版本化 prompt 进入实际回复。
- 将稳定足球审美、阶段表达规范、反谄媚与表达边界固化到 `prompts/v1.1`，并用确定性校验兜底。
- 情绪变化可观测、可测试、可回放：Trace 记录 transition，导播台只读展示脱敏摘要；新增评测考点与用例，且现有 24 个评测与核心单测不回归。

**Non-Goals:**
- 不修改 `PresentationPlan` 推导规则或客户端 Live2D/语音播放（由后续 `affect-presentation-consistency` 负责）。
- 不新增用户可见设置项、人格配置后台或角色编辑；不新增用户情绪识别（语音/摄像头/文本情感分类）。
- 不让情绪跨比赛延续或建立用户级长期情绪；不改 `(user_id, match_id)` 状态主键。
- 不改变 Match Fact Ledger、事实路径绕过 realizer、关系阶段升级规则、记忆主存/召回语义。
- 不做依赖/恋爱化表达、不编造人类经历；不引入新的 LLM 调用循环或外部服务。

## Decisions

### 1. 情绪更新的输入与生命周期

- 保留 `AffectState` 字段与范围：`Valence ∈ [-1,1]`，`Arousal/Tension/Confidence/Engagement ∈ [0,1]`。所有信号到达时先 `ensureAffect` 初始化基线（`Arousal=0.2, Tension=0.1, Confidence=0.6, Engagement=0.4, Valence=0`）并按 `elapsed` 衰减：`value = baseline + (value-baseline) * exp(-elapsed/decay)`；然后叠加 `match_delta` 或 `user_delta` 并 clamp。`EpisodeOnly` 信号仍只更新记忆，不重复计入情绪；`FactStatus` 明确为 `provisional/conflict/revoked` 的事实只做衰减（`Deltas=0`、`source=match_unconfirmed`），不叠加 `match_delta`；`FactStatus` 为空视作旧数据兼容。`session_opened` 仅衰减/初始化，不叠加额外增量。单场生命周期：状态只存在于 `match_companion_states.affect`，新比赛从基线开始；终场事件做收束增量并自然衰减。
- `match_delta` 在保留现有值的前提下补齐公开事件类型（确定性表，未知或非比赛事件无变化；`intensity` 不改变符号，只作为可选强度缩放并保持现有 goal/var_check/goal_cancelled 值不变以兼容回归）：

| 事件类型 | Valence | Arousal | Tension | Confidence | Engagement |
| --- | --- | --- | --- | --- | --- |
| `goal` | +0.8 | +0.8 | +0.1 | +0.3 | +0.4 |
| `var_check` / `var_result` | 0 | +0.1 | +0.6 | -0.5 | +0.2 |
| `goal_cancelled` | -1.2 | -0.25 | -0.2 | +0.3 | 0 |
| `shot_missed` / `miss` | -0.2 | +0.15 | +0.1 | 0 | 0 |
| `big_chance` / `penalty_awarded` | 0 | +0.25 | +0.3 | 0 | +0.2 |
| `shot` / `save` | 0 | +0.1 | +0.1 | 0 | +0.05 |
| `red_card` | 0 | +0.3 | +0.3 | -0.1 | +0.2 |
| `yellow_card` | 0 | +0.1 | +0.1 | 0 | 0 |
| `score_correction` | -0.3 | 0 | +0.1 | -0.2 | 0 |
| `halftime` | 0 | -0.15 | -0.2 | 0 | 0 |
| `fulltime` / `match_end` | -0.1 | -0.25 | -0.3 | +0.1 | -0.1 |
| `foul` / `substitution` / `pressure` / `tactical_shift` / `injury` / `kickoff` | 0 | +0.05 | +0.05 | 0 | +0.05 |

- `user_delta` 只在 `SignalUserTurn` 按显式 cue/intent/反馈计算一次，采用小幅增量并设单次上限（每维 ±0.25）；用户明显负面情绪不作为镜像目标：
  - `CueAcceptedJudgment`: Confidence +0.15, Valence +0.1, Engagement +0.1
  - `CueAcceptedInitiative`: Engagement +0.2, Confidence +0.05
  - `CueBanterAllowed`: Valence +0.1, Engagement +0.1；`CueBanterDenied`: Tension +0.1, Engagement -0.1
  - `CueStablePreference` / `CueContinuedThread` / `CueOpenThreadReady`: Engagement +0.1, Valence +0.05
  - `CueSharedMomentRecalled`: Valence +0.1, Engagement +0.1
  - `CueOpinionConflict` / 个人羞辱拒绝: Tension +0.15, Engagement +0.05（不降低 Valence、不镜像愤怒）
  - `CueNeedsSilence` / 安静请求: Engagement -0.25, Arousal -0.2, Tension -0.1
  - 修复反馈（`interactionFeedback`）: Engagement -0.15, Valence -0.1, Tension +0.1
  - 口语/工作边界记录: Tension +0.05, Engagement -0.05（仅微调，不替代边界规则）
  - `emotion_reaction` intent: Engagement +0.1, Tension +0.05（只表示在场与收敛）；`personal_share`: Engagement +0.15, Valence +0.1
  - 未验证/冲突的用户主张: Confidence -0.15, Tension +0.1
- 情绪只在对应信号被导演接受时更新一次；同一 `Signal.ID` 幂等复用已有决策，不重复叠加。状态更新与决策仍走现有 CAS；刷新关键事实时重新计算 `Presentation`/`Speech` 但不得重复叠加 `match_delta`。

### 2. 情绪/人格对内容策略的影响

- `ContentPolicy` 新增可选枚举字段：`Tone`（`polite|relaxed|playful|low_key|reserved`）、`Stance`（`independent|reserve|correct`）、`HedgeLevel`（`none|mild|strong`）。
  - `Tone` 由阶段/动作/修复/情绪确定性推导：修复活跃或动作含 `repair` → `low_key`；`Tension >= 0.7` 或 `Engagement < 0.3` → `reserved`（修复/低_key 优先）；存在分歧/未验证主张 → `reserved`；动作含 `tease` → `playful`；`first_meeting` → `polite`；其余 `relaxed`。
  - `Stance`：事实模式为 `deterministic` 且动作含 `disagree` → `correct`；`unverified`、用户主张冲突、个人羞辱拒绝或动作含 `disagree` 但非确定性事实 → `reserve`；否则 `independent`。
  - `HedgeLevel` 按 `Confidence` 与事实模式推导：`unverified` → `strong`；`Confidence < 0.2` → `strong`；`Confidence < 0.35` → `mild`；否则 `none`（零值按最低档处理，不设正值保护）。
- 情绪调制已有阈值与长度，不改变动作主映射（动作仍由信号/阶段/边界/事实模式决定）：
  - `Tension >= 0.7` 或 `Engagement < 0.3`：`MaxSentences` 上限降至 2、`MaxCharacters` 上限降至 56（`analyze` 也不得超过 120），`QuestionAllowed=false`，`Tone=reserved` 除非修复/低_key 优先。
  - `ActAsk` 的稳定偏好追问除现有四回合冷却外，要求 `Tension < 0.7` 且 `Engagement >= 0.3`；`ActTease` 在 `Tension >= 0.8` 或修复活跃时不再追加（已有场景默认基线下行为不变）。
  - 修复活跃保持现有覆盖（`MaxSentences=2, MaxCharacters=40, AnalysisDepth=none, BanterScope="", ProfanityLevel="none"`）；用户边界与禁止话题始终优先。
  - 现有 `ProfanityLevel` 的 `Arousal` + 阶段阈值保持不变，确保 `content_policy_test.go` 现有断言通过。
- `Decision.Speech.Content` 与 `Presentation` 一并写入 Trace/交互账本，旧记录缺新字段按空值处理。

### 3. Realizer 上下文、Prompt v1.1 与稳定立场

- `LLMReplyRealizer.buildMessages` 增加 `affect` 非受保护块（置于 `relationship` 之后、`facts` 之前；利用现有 `contextasm` 裁剪顺序），内容只给可读定性描述，例如“当前更偏兴奋/专注、紧张度偏低、确信度中等、投入度中等；语气保持口语、克制、不报数值/不自称有真实情绪”；不传原始浮点、不暴露内部枚举名。
- `relationship` 块从裸枚举改成可读阶段说明 + 修复类别 + 允许的调侃范围 + 当前边界摘要；阶段规范：`first_meeting` 客气短回应不调侃不自来熟、`familiar` 可自然提偏好但不宜擅自调侃、`watch_buddy` 可省略表达/轻度调侃/回收未完话题、`old_ballmate` 可更直接分歧但仍禁止恋爱化/依赖/现实脆弱点玩笑。
- `content_policy` 块增加 `Tone`、`Stance`、`HedgeLevel` 文本；`Stance=reserve` 明确要求保留独立判断、不得无条件附和用户；`Stance=correct` 要求纠正事实但保持分寸。
- 新增 `backend/prompts/v1.1/`（`manifest.json` 版本 `v1.1`，SHA-256 与 token 重新计算）写入人格宪法：身份与优先级（事实/安全 > 用户边界 > 修复连续性 > 稳定立场 > 当前情绪 > 自然度）、稳定足球审美（欣赏果断勇敢配合进攻/敢承担球员，对拖时间、假摔、无意义倒脚与恶意犯规耐心低）、表达气质（短、松弛、可吐槽不刻薄、热起来明显但不持续尖叫）、反谄媚（有独立判断、被纠正不防御、不因用户压力改口）、禁恋爱化/排他/依赖/人类经历声明、不为讨好而堆梗或分析。加载器优先 `v1.1`，缺失/损坏时回退 `v1.0` 再内置 `DefaultRealizerSystemPrompt`，Trace 继续记录 `promptVersion/promptHash/promptSource`。
- 确定性校验扩展：
  - 当 `ContentPolicy.Stance == "reserve"` 时新增 `forbidden_sycophancy` 规则，拒绝无条件附和/投降短语（至少包含“你说得对”“你说得有道理”“完全同意”“听你的”“你说了算”“我完全同意”等固定集合）；命中时回退到现有确定性可靠底稿（由导演/Agent 已有可靠文本），不二次自由补写。失败时 Trace 的 `response.emit_companion_reply` 工具调用参数记录具体 `rule`（如 `forbidden_sycophancy`），流式与非流式路径一致。
  - 保留现有事实锚点、新球员/事件、问句、调侃许可、称呼、人格羞辱、分级口语、近期重复等校验规则。
  - `reserve` 场景的底稿和真实实现测试都要断言含保留/不同意见语义且不冒犯；不引入语义模型评审作为门禁。

### 4. Trace、导播台与评测

- 新增 `AffectTransition` 结构并在 `Decision` 中添加可选字段 `affectTransition`：`before`、`after`、`deltas`（各维增量，区分 `match`/`user`）、`trigger`（事件类型或 cue/意图标签，内部枚举脱敏）、`decayed`、`elapsedMs`。它随 `relationship_decision` JSONB 持久化到 Trace 与交互账本，无 schema 迁移；旧 Trace 无该字段时不报错。
- 导播台 Trace 详情增加只读“情绪与策略”区块：展示 transition 各维 before/after 变化、触发类别、`Tone/Stance/HedgeLevel` 与提示；不展示记忆正文/用户原话/向量/密钥。保留现有“记忆召回”“记忆控制审计”区块不变。
- 评测：
  - `evals/types.go` 为 `TurnExpectation` 与 `ProactiveExpectation` 增加可选 `AffectExpectation`（`Min/MaxValence/Arousal/Tension/Confidence/Engagement`、`Tone`、`Stance`、`HedgeLevel`、`RequireTransition` 等，按最终字段命名在测试中固定）；`runner.go` 读取 `Trace.RelationshipDecision` 的 `Presentation.Affect`、`Speech.Content` 与 `AffectTransition` 断言。
  - 新增 `evals/cases/regression/character-affect-transition.json`：覆盖进球 → VAR/未决 → 取消进球的情绪惯性/过渡与 `requireTransition`；新增 `evals/cases/regression/character-stage-consistency.json`：覆盖关系阶段发展后的表达策略、分歧保留（`Stance=reserve`）、修复收敛与边界不被情绪覆盖。
  - `evals/catalog.json` 新增考点 `character.affect-transition`（P1，requiredForRelease=true）与 `character.stage-consistency`（P1，requiredForRelease=true），映射上述用例；`docs/evals/README.md` 与 `README.md` 补充口径。

## Risks / Trade-offs

- [情绪更新影响既有场景/单测] → 保持现有 goal/var/cancel 增量与默认衰减参数；对旧场景零值状态先 `ensureAffect` 基线，补充回归测试；现有 20 场景与 24 评测必须通过，必要时仅更新明确语义变更的断言并记录原因。
- [情绪影响策略过度或压制正常表达] → 只调制已有阈值/长度/语气字段，不改动作主映射与事实/边界/修复优先级；阈值从保守值开始，全部由表驱动单测固定。
- [LLM 仍可能谄媚或越界] → prompt v1.1 + `Stance=reserve` 确定性校验 + 可靠底稿回退 + 新评测用例；主观质量不作为自动门禁。
- [Prompt 版本切换/哈希漂移] → manifest 记录新 SHA-256/token；加载顺序 v1.1→v1.0→内置并在 Trace 记录来源；测试覆盖缺失/损坏回退与 `promptVersion` 可追溯。
- [Trace 增大/隐私] → `AffectTransition` 只含维度数值、事件/意图分类标签，不含用户原话/记忆正文/密钥；导播台只读脱敏摘要；旧字段兼容。
- [无迁移假设失效] → 所有新增字段均放在现有 JSONB 结构中；若实现发现某路径落定列，仅新增递增迁移（下一个可用编号 `042_...`），不修改 001–041。

## Migration Plan

- 无计划数据库迁移：`AffectState` 已在 `match_companion_states.affect`，新增 `Decision`/`ContentPolicy`/`AffectTransition` 字段均随现有 JSONB 列保存；旧记录缺字段按零值/空值读取。
- 发布顺序：后端 prompt v1.1 + 策略/上下文先上线（旧客户端无需变化），随后启用新评测考点；若需回滚，可回退 prompt loader 到 v1.0 或回退代码，状态字段向前兼容。
- 配置：不新增环境变量；不读写任何密钥到日志/文档/OpenSpec。

## Open Questions

- 无阻塞问题。`HedgeLevel` 与 `Tone` 的具体枚举名、`user_delta` 表格数值与阈值在实现时可按表驱动测试微调，但必须满足“不镜像用户、不越过事实/边界/修复优先、现有回归全绿”的约束。
