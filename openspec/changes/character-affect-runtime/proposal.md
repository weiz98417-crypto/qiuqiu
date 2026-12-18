# character-affect-runtime — 情绪动力学、人格策略与 Realizer 人格上下文

## Why

球球已经有 `relationship.AffectState`、关系阶段、沟通动作、`ContentPolicy` 和版本化 realizer prompt，但“人味”仍停留在骨架层：情绪只被 4 类比赛事件更新（`goal/var_check/goal_cancelled/shot_missed`），用户互动不会影响情绪，也没有进入 realizer 上下文（`contextasm` 只有 persona/relationship/memories/facts/content_policy/user_input，没有 affect 块）；`ContentPolicy` 对情绪、关系阶段和稳定立场几乎没有确定性策略；`prompts/v1.0/realizer_system.txt` 也没有完整表达人格宪法中的稳定足球审美、阶段表达差异和反谄媚要求。

结果是在跨比赛记忆已经落地后，球球仍容易表现为“有记忆但情绪扁平、说话方式不随关系和情境变化”的助手。本 change 作为 Wave 3 人格情绪深化的第一步，先把后端情绪动力学、人格策略、realizer 上下文/prompt 与可验证证据做扎实。

## What Changes

- **情绪动力学扩展**：`AffectState` 五维状态继续按基线 + 指数衰减更新；在保留现有进球/VAR/取消进球增量的基础上补齐全部已确认比赛事件类型（红黄牌、点球、射门/错失、换人、半场/终场等，未确认/冲突/仅 episode 更新不重复计入）；用户回合按显式互动信号（接受判断/调侃、个人分享、分歧/纠正、修复反馈、要求安静等）施加小幅 `user_delta`，不推断用户情绪、不镜像用户；情绪保持按 `(user_id, match_id)` 单场生命周期，不跨场延续。
- **情绪与人格影响内容策略**：`ContentPolicy` 新增确定性的 `Tone`、`Stance`、`HedgeLevel` 字段，并按情绪/关系阶段/修复状态/动作调制已有阈值（高紧张降低句数与字数、限制问句、抑制调侃阈值；低确信度增加保留语气；修复状态覆盖熟悉度与强度）；沟通动作的主映射、事实路径、用户边界与修复优先顺序保持不变。
- **Realizer 人格上下文与 Prompt 版本化**：新增 `contextasm` 的 `affect` 非受保护块（定性描述，不暴露数值/内部术语），扩充 `relationship` 块（阶段表达规范、修复、边界摘要），`content_policy` 传入 `Tone/Stance/HedgeLevel`；新增 `backend/prompts/v1.1/`（manifest + `realizer_system.txt`）写入人格宪法中的稳定足球审美、阶段表达、反谄媚与表达边界，加载顺序 v1.1 → v1.0 → 内置 fallback。
- **稳定立场与反谄媚校验**：分歧/未验证/讽刺类回合标记 `Stance=reserve`；realizer 校验新增 `forbidden_sycophancy` 规则拒绝无条件附和短语，失败仍回退到确定性可靠底稿；不新增可调人格配置或用户画像。
- **Trace、导播台与评测证据**：`Decision` 记录 `AffectTransition`（before/after/增量/触发/衰减），随现有 JSONB 存储且兼容旧 Trace；导播台只读展示脱敏“情绪与策略”摘要；新增评测考点 `character.affect-transition` 与 `character.stage-consistency`、扩展 eval schema/runner 断言并补充用例；补充 README/评测文档。

## Capabilities

### New Capabilities

- `character-affect`: 后端情绪动力学扩展、情绪/阶段驱动的内容策略、人格 prompt v1.1 与 realizer 反谄媚校验、情绪变化可观测与评测门禁。

### Modified Capabilities

- 无。复用现有 `relationship` 导演状态与 CAS 写入、`contextasm`/`promptbundle`、Trace JSON 存储与 `evals` 运行器；不修改 Match Fact Ledger、关系阶段升级规则、记忆主存或客户端表现协议。

## Impact

- 后端：`internal/relationship`（`affect.go`、`policy.go`、`types.go` 及测试）、`internal/companion`（`realize.go`、`realize_validation.go`、Trace 相关测试）、`backend/prompts/v1.1/`、`cmd/server/operator_handlers.go`（prompt 加载优先級）、`internal/evals`（types/runner 断言扩展）、`evals/catalog.json` 与新增回归用例。
- 客户端：无协议破坏；客户端已忽略未知字段。导播台 `client/assets/live2d/operator.html` 增加只读情绪与内容策略展示及对应 Playwright 测试。
- 数据：沿用现有 `relationship_states`/`match_companion_states`/`agent_traces`/`interaction` JSONB 字段，不新增迁移；旧 Trace 缺 `affectTransition`/新 ContentPolicy 字段时正常读取。
- 文档：`README.md`、`docs/evals/README.md` 补充情绪动力学、人格策略、prompt bundle 版本与评测口径；不写任何密钥。
