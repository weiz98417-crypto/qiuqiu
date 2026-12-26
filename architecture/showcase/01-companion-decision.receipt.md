# 01 陪伴决策与人味运行时 · 验收记录

```text
diagram_type: architecture
output: E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.html
specification: E:/Documents/球球/qiuqiu-master/architecture/archify/01-companion-decision.json
specification_sha256: 334c6b7612b067f2a1365dada3f5f2e4dac2de93f3314a5e3bafce264ff9d658
specification_bytes: 15192
artifact_sha256: d326a0b847b6ec6ce18736407b6e772bb9f9f8b2c6e7f588ca58120c412b8583
artifact_bytes: 729969
validation: 9/9 showcase, 0 errors, 0 warnings
browser_evidence: passed
visual_review: passed
correction_rounds: 1
```

本记录绑定 2026-10-15 新编号版的最终文件。correction_rounds 仅统计本轮编号整改，前序语义与布局修正保留在历史归档。本轮仅修改编号、标题和跨图引用，未改业务语义、拓扑、源码引用或布局数值，未重新运行业务测试；下文测试与修复内容为前序源码核查证据。

## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

## 源码基线与职责

核查源码目录 E:/Documents/球球/qiuqiu-master，master 提交 435659041130602fab09a4a23ac6c9be110d5550。
本图包含 10 个职责节点、13 条关系、5 段导读和 30 个源码引用；仓库路径及行号检查通过。
定稿另经独立只读审稿逐节点、逐边对照源码，未发现必须修正的事实错误。
本图讲决策分支、人味运行时的持续关系与情绪状态、关系与画像输入、台词及表现计划；执行作为边界接口，语音时序、主动调度、投递状态分别交给 04、05、08。
“外部系统”类型表示在智能体职责边界之外，不代表调度交付是独立进程。本次统一图集编号、文件名及跨图引用，原交付资料已归档。

## 关键语义复核

- Plan 接受用户、赛事、初见、观察补答和交付反馈五类输入。确定性用户答复仍经过关系决策，可靠底稿可直接进入计划；只有观察补答使用可靠原文及固定表现并跳过 Director/Realizer。交付反馈不形成新台词。
- 关键词未命中才尝试可选 Router。合格聊天建议经 Guard 可免第二次 LLM；可选生成失败或校验拒绝保留底稿。Guard 作用于适用生成、建议及记忆衔接，不是所有输出的总闸。选择静默也仅适用 allowRealize 分支。
- 比赛事实只读，提醒、订阅、用户设置属于可写业务状态。赛事处理器已有中场比分摘要、订阅队失球安慰和判罚知识附句，不能把这些都归于 LLM。
- 长期画像既参与措辞，也向赛事决策注入支持球队和球员信号。实际 applyMemoryBias 只修改进球时的 Valence：球队 +0.2、球员再 +0.15，每步限制在 [-1,1]。加成发生在输出资格、安静档及冷却限制之后，不放宽发言资格，不改变优先级。超时或失败按空信号处理。
- 显式设置优先于语句推断与话多档；选配语音情绪偏置默认关闭。仅当低落标签、置信门及支持队落后等条件同时满足时，把战术问答转为安慰，不能概括成普遍的情绪控制。
- 关系 Repository 的状态与关系记忆独立于长期记忆队列、画像和反思。Director 按 SignalID 去重、进行关系/场景版本 CAS，并限制关键事实刷新次数。
- 台词约束和表现计划分别产出，无台词也可能有表现。图上的“底稿／独立表现”是编排所得输出的归组，不表示 Director 自己完成所有底稿检索。
- 适用回合写入决策及交互记录并观察记忆；展示与语音状态可反馈关系，初见展示影响欢迎语去重。回执终态和迟到实报不在本图展开，也不直接回写 Trace 本体。
- 用户先调度再规划、赛事先门控和规划再调度台词；图中的执行接口不表示每种输入都在规划完成后才第一次调度。提醒、话题恢复及赛程补答有专用入口。

关键源码：
[回合分派](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:326)、
[用户分支](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:661)、
[观察补答](E:/Documents/球球/qiuqiu-master/backend/internal/companion/agent.go:399)、
[画像信号](E:/Documents/球球/qiuqiu-master/backend/internal/companion/memory_signals.go:18)、
[画像偏置](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:650)、
[用户情绪偏置](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/user_affect_policy.go:50)、
[设置优先级](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:50)。

## 人味运行时修订

前序修订明确标出陪伴决策器中的人味运行时；关系状态与关系记忆节点补充阶段、边界、修复与共同瞬间。第三导读展开状态对沟通动作、情绪、独立表现和适用反馈的影响，第二卡片强调持续状态，不新增重复流程或独立服务。

- `main.go:521` 将 `relationship.Director` 实际装配到陪伴智能体；02 只标明这一模块位置。
- `policy.go:91` 在新赛事信号中调用 `updateAffect`，后者先按已过时间衰减，再更新五维情绪。用户回合与播放反馈不重算衰减，不能描述为后台持续模拟。
- 适用反馈更新状态及记忆使用，不自动增加信任。台词约束与表现独立，无台词仍可有表现。
- 完整动态表演编排仍待实现，明确归入 11 演进附录；本次没有把该规划画成现有能力。

源码：[运行装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:521)、[赛事触发](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/policy.go:91)、[情绪更新与衰减](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/affect.go:9)、[状态与决策更新](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/director.go:123)、[关系状态](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/types.go:136)、[关系记忆](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/memory.go:11)。

## 本次浏览器证据

独立机器证据：[delivery](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.delivery.json) · [validation](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.validation.json) · [visual-check](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.visual-check.json)。自动检查采用 READ / Still，最新 visual-check 对同一 HTML 的四尺寸检查及四截图采集均通过。

| 视口 | 主题 | 页面尺寸 | 容纳检查 |
| --- | --- | --- | --- |
| 1440×900 | light | 1440×900 | 通过 |
| 1600×1000 | light | 1600×1000 | 通过 |
| 1920×1080 | light | 1920×1080 | 通过 |
| 2048×1320 | light | 2048×1320 | 通过 |

## 本次实际截图审阅

审阅者：root（可读取图像的代理）；审阅对象：以下四张实际 PNG，绑定 HTML SHA-256 `d326a0b847b6ec6ce18736407b6e772bb9f9f8b2c6e7f588ca58120c412b8583`，729969 bytes。

- [1440×900 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.visual-check.1440x900.light.png)
- [1440×900 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.visual-check.1440x900.dark.png)
- [2048×1320 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.visual-check.2048x1320.light.png)
- [2048×1320 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.visual-check.2048x1320.dark.png)

独立复核发现导读“执行、回执与恢复”与编号 04／05／08 的顺序不符，已改为“执行、恢复与回执”，重新校验、交付并采集四张截图后实际审阅通过。 新编号、图内下钻引用、节点、连线标签、箭头终点、分组边界、图例和底部卡片无可见遮挡或裁切；浅深色和最大桌面尺寸均已检查。顶部专题导览在较窄桌面使用横向访问，不影响主画布与卡片。

自动 visual-check 的 `visualReview: pending` 保持原样；`visual_review: passed` 是上述实际截图审阅的独立结论。未在本次单独测试搜索、聚焦、演示或导出交互。图集入口 index.html 仅完成静态目录与链接核验，未列入这张图的浏览器或视觉通过声明。
