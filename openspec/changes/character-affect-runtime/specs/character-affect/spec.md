# Spec Delta

## Purpose

让球球在保持事实可信链、用户边界与既有评测基线的前提下，拥有连续、可解释、可测试的情绪动力学与稳定人格策略，并把情绪和关系阶段真正带入 realizer 的语言实现。

## ADDED Requirements

### Requirement: Affect dynamics respond to confirmed match events and explicit user signals with inertia and decay
系统 SHALL 继续以 `(user_id, match_id)` 为单位维护 `AffectState` 五维状态，并在每个信号到达时先按基线 + 指数衰减更新，再叠加比赛事件增量或用户显式互动增量。比赛事件增量 MUST 覆盖所有已确认公开事件类型（进球、VAR/点球/红黄牌/射门与错失、换人、半场、终场及比分更正等）；`EpisodeOnly` 信号与未确认/冲突事实 MUST NOT 重复计入情绪。用户回合增量 MUST 只依据显式 cue/意图/互动反馈计算并设单次上限，MUST NOT 推断用户情绪或镜像用户强烈情绪。情绪 MUST NOT 跨比赛延续。

#### Scenario: Event table updates affect deterministically
- **WHEN** 已确认的进球、VAR 检查、取消进球、红牌、半场/终场等事件依次到达同一 `/match`
- **THEN** 五维状态按确定性增量与衰减更新并 clamp 到合法范围，结果可重复且相同顺序产生相同状态

#### Scenario: User interaction changes affect without mirroring
- **WHEN** 用户明确接受球球判断、拒绝调侃、要求安静或给出修复反馈
- **THEN** 情绪按小幅显式增量变化（如接受判断提升确信/投入，安静请求降低外显投入），用户强烈负面情绪不会导致球球情绪同幅镜像

#### Scenario: Episode-only and retried signals do not double-apply affect
- **WHEN** 同一 `Signal.ID` 重试或仅用于 `match_episode` 撤销更新的 `EpisodeOnly` 信号到达
- **THEN** 情绪不重复叠加，既有幂等决策语义保持不变

### Requirement: Affect and relationship stage deterministically shape content strategy without changing hard priorities
系统 SHALL 在 `ContentPolicy` 中增加 `Tone`、`Stance`、`HedgeLevel` 等确定性字段，并依据 `AffectState`、关系阶段、修复状态、事实模式与动作调制 `MaxSentences`、`MaxCharacters`、`QuestionAllowed`、`AnalysisDepth`、`BanterScope`、`ProfanityLevel` 等已有策略。高紧张或低投入 MUST 收敛长度与追问；低确信度或未验证主张 MUST 增加保留语气；修复与用户边界 MUST 始终覆盖情绪/熟悉度。沟通动作主映射、事实路径、Match Fact Ledger 与关系阶段升级规则 MUST NOT 被情绪改变。

#### Scenario: High tension shortens and suppresses questions
- **WHEN** 当前情绪紧张度高于阈值且回合计划 `ActAsk` 或分析类回复
- **THEN** `ContentPolicy` 收敛句数/字数、取消追问并标记保留语气，同时事实锚点与禁止话题不变

#### Scenario: Repair and boundaries override familiarity and affect
- **WHEN** 关系处于熟悉/老球友阶段但修复激活或用户设置边界
- **THEN** `Tone=low_key`、长度限制、禁止调侃/分析等规则仍然生效，情绪强度不能解除它们

#### Scenario: Stable stance is marked for disagreement
- **WHEN** 用户提出与球球不同观点、未验证主张或进行个人羞辱
- **THEN** 策略产生 `Stance=reserve`（确定性事实纠偏为 `correct`），动作仍保持 disagree/opinion 边界与人格宪法约束

### Requirement: Realizer receives affect and stage context through a versioned character prompt
系统 SHALL 在 realizer 上下文组装中增加 `affect` 非受保护块（只提供定性描述，不暴露数值、向量或内部术语），并扩充 `relationship` 与 `content_policy` 块以表达阶段规范、修复/边界摘要、`Tone/Stance/HedgeLevel`。系统 SHALL 提供 `prompts/v1.1/` 版本化 prompt bundle（manifest 含 SHA-256/token/状态），写入稳定足球审美、阶段表达差异、反谄媚与表达边界；加载 MUST 按 v1.1 → v1.0 → 内置 fallback 顺序，并在 Trace 记录 `promptVersion/promptHash/promptSource`。

#### Scenario: Affect block is present and trimmed safely
- **WHEN** 用户回合调用 realizer 且上下文超预算
- **THEN** 请求包含 `affect`、`relationship`、`content_policy` 块；受保护块不被裁剪，`affect` 可按现有裁剪顺序裁剪且快照/hash 记录完整

#### Scenario: Prompt bundle precedence and fallback
- **WHEN** 服务加载 `prompts/v1.1` 成功或该目录缺失/损坏
- **THEN** 成功时 Trace 记录 `v1.1` 及其哈希；失败时回退 `v1.0` 或内置提示并标记来源，不影响回复

### Requirement: Deterministic validation enforces anti-sycophancy and stays bounded
当 `ContentPolicy.Stance=reserve` 时，系统 SHALL 在 realizer 校验中拒绝无条件附和/投降短语（如固定集合中的“你说得对”“完全同意”“听你的”等），并回退到确定性可靠底稿；校验 MUST 继续执行事实锚点、新实体、问句、调侃许可、称呼、人格羞辱、分级口语与近期重复检查，且 MUST NOT 调用主观 LLM judge 作为门禁。

#### Scenario: Sycophantic phrase rejected in reserve stance
- **WHEN** realizer 在 `Stance=reserve` 回合输出“你说得对，完全同意”
- **THEN** 校验以 `forbidden_sycophancy` 失败并返回可靠的保留意见底稿，Trace 记录失败原因

#### Scenario: Existing safety validations remain
- **WHEN** realizer 输出越过事实锚点、调侃许可、称呼或分级口语边界
- **THEN** 仍按既有规则失败并回退，现有回归测试保持通过

### Requirement: Affect transitions are observable, privacy-safe, and covered by eval gates
系统 SHALL 在 `Decision` 中记录可选 `AffectTransition`（before/after/各维增量/触发类别/是否衰减/耗时）并随现有 JSONB 持久化；旧 Trace 缺失该字段 MUST 可正常读取。导播台 MUST 提供只读脱敏的“情绪与策略”摘要（不展示用户原话、记忆正文、向量或密钥）。评测目录 SHALL 新增 `character.affect-transition` 与 `character.stage-consistency` 考点及对应用例，覆盖情绪过渡、阶段表达、反谄媚、修复与边界；现有 24 个评测与核心单测 MUST 保持通过。

#### Scenario: Trace reveals affect transition without sensitive content
- **WHEN** 一次进球→VAR→取消进球序列产生决策
- **THEN** Trace 的 `affectTransition` 记录前后情绪、增量与触发类别，导播台只读展示摘要且不出现用户原话或记忆正文；旧 Trace 无该字段时页面不报错

#### Scenario: Persona eval checkpoints pass in release gate
- **WHEN** 运行 `cmd/evals -suite all -gate full`
- **THEN** 新增 character 用例与既有 24 个用例全部通过，报告包含 `character.affect-transition`、`character.stage-consistency` 覆盖
