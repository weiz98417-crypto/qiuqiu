# Tasks

## 1. 情绪动力学与决策策略

- [x] 1.1 扩展 `relationship/affect.go`、`relationship/types.go`：新增 `AffectTransition` 与事件增量表（保留现有 goal/var_check/goal_cancelled/shot_missed 数值与衰减常量），补齐已确认比赛事件类型（红黄牌/点球/射门/错失/换人/半场/终场/比分更正等），实现 `EpisodeOnly` 不重复计入、单场生命周期与基线初始化；验证：表驱动单测覆盖各事件/衰减/clamp/EpisodeOnly/幂等，现有 `director_test.go`、`scenario_conformance_test.go` 通过。
- [x] 1.2 在 `relationship/policy.go` 落实用户回合显式 `user_delta`（接受判断/调侃、个人分享、分歧/未验证、修复反馈、要求安静、稳定偏好等；单次上限 ±0.25，不镜像用户、不推断情绪），确保每个 `Signal.ID` 只应用一次且刷新路径不重复叠加；验证：单测断言 user_delta 只由显式 cue/intent 触发、用户负面情绪不镜像、修复/边界优先、同一信号幂等。
- [x] 1.3 在 `relationship/types.go`/`policy.go` 为 `ContentPolicy` 新增 `Tone`、`Stance`、`HedgeLevel` 并按情绪/阶段/修复/事实模式确定性推导；调制高紧张/低投入的长度与追问阈值、`ActAsk`/`ActTease` 的既有门槛，保留 `ProfanityLevel` 现有逻辑与修复/边界覆盖；验证：`content_policy_test.go` 扩展表驱动测试（紧张降长度/禁问句、低确信保留语气、修复覆盖、阶段 tone、disagree reserve/correct），20 组场景与现有单测全绿。

## 2. 人格上下文、Prompt v1.1 与反谄媚校验

- [x] 2.1 新增 `backend/prompts/v1.1/manifest.json` 与 `realizer_system.txt`（人格宪法稳定足球审美、阶段表达规范、反谄媚与独立判断、表达边界与不编造人类经历；重新计算 SHA-256/token）；更新 `cmd/server/operator_handlers.go` 加载顺序为 v1.1 → v1.0 → 内置 fallback，更新 `DefaultRealizerSystemPrompt` 同步核心约束与 Trace 版本记录；验证：promptbundle 加载/校验/损坏回退/哈希与 `promptVersion` 测试通过（含 v1.0 回退）。
- [x] 2.2 更新 `companion/realize.go` 上下文组装：新增 `affect` 非受保护块（定性语气/紧张/确信/投入描述，不输出原始数值/内部术语），扩充 `relationship` 块为可读阶段规范 + 修复/边界摘要，`content_policy` 块加入 `Tone/Stance/HedgeLevel`；验证：内存 realizer 测试断言各块存在、受保护块不被裁剪、`affect` 按 `contextasm` 顺序可裁剪、快照 hash/预算与既有对话回归通过。
- [x] 2.3 在 `companion/realize_validation.go` 增加 `Stance=reserve` 时的 `forbidden_sycophancy` 确定性校验（固定无条件附和短语集合）并回退可靠底稿；保留所有既有校验规则；验证：单测覆盖“你说得对/完全同意/听你的”被拒并回退、保留意见底稿不含越界、非 reserve 回合正常输出、事实路径仍绕过 realizer。
- [x] 2.4 确保 `Decision.AffectTransition` 随 `relationship_decision` JSONB 持久化到 Trace/交互账本且旧 JSON 反序列化兼容；在 `client/assets/live2d/operator.html` 增加只读“情绪与策略”区块（transition 前后/增量/触发分类、Tone/Stance/HedgeLevel；不展示用户原话/记忆正文/密钥）；验证：Go JSON 兼容测试 + 导播台 Playwright 断言展示与脱敏、旧 Trace 缺字段不报错。

## 3. 评测、文档与集成验证

- [x] 3.1 扩展 `internal/evals/types.go`/`runner.go`：为 `TurnExpectation` 与 `ProactiveExpectation` 增加 `AffectExpectation`（五维上下界、Tone/Stance/HedgeLevel、RequireTransition 等），读取 `Trace.RelationshipDecision` 的 `Presentation.Affect`、`Speech.Content` 与 `AffectTransition` 做断言；验证：`internal/evals` 单测覆盖断言通过与失败分支、旧用例字段缺省兼容、case 校验通过。
- [x] 3.2 新增 `evals/cases/regression/character-affect-transition.json`（进球→VAR→取消进球的情绪惯性/过渡与 transition）与 `evals/cases/regression/character-stage-consistency.json`（阶段表达、分歧 reserve、修复收敛、边界优先）；在 `evals/catalog.json` 增加 `character.affect-transition`、`character.stage-consistency` 考点映射；更新 `README.md`、`docs/evals/README.md` 口径；验证：`go run ./cmd/evals -suite all -gate full` 全通过且报告覆盖新考点，既有 24 用例无回归。
- [x] 3.3 集成验证：`cd backend && go vet ./...`、`go test ./... -count=1`（含 `DATABASE_URL` PostgreSQL 子集）、`node scripts/evals/run.mjs --tier offline`、`node scripts/evals/run.mjs --tier pr`（必要时）、`./.tools/graphify/python.exe -m graphify update .`；验证：全部通过并记录结果（无新增迁移，不泄露任何密钥）。
