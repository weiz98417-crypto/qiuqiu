# 导演台完整事件编排验证记录

日期：2026-10-16。实施基线：`435659041130602fab09a4a23ac6c9be110d5550`，当前分支 `master`。范围和细分任务见 [tasks.md](../openspec/changes/director-event-composer/tasks.md)，业务来源见[槽位基线](director-event-composer-slot-draft.md)、[实施方案](director-event-composer-implementation-plan.md)和[既有能力对照](director-event-composer-feature-parity.md)。

## 已落地范围

- 完整事件内维护双方多人动作、稳定关联和多个正式结果；正式结果仍由事实账本拥有，编排保存 FactID 引用与修订记录。
- 服务端统一预览及发布；整批原子保存、持久命令重放、父修订及比赛事实写入水位检查、单一发布封套。
- 正式助攻、乌龙、候选、校准后补录与取消、换人组、持续战术状态、独立点球机会及重罚。
- 比赛阶段与主钟独立于事件发生时间，保留开始／暂停／继续、补时、校时来源及归因历史；支持事件时间待核实及以后补录。
- 单一可恢复草稿、双方人员槽位、专用动作结果字典、整事件预览和修订差异；保留比分更正、模板、人工话术、强度、球伴动作、候选及历史操作。
- 语音设备选择、录音、转写编辑、逐项合并和精确撤回；统一通过完整事件发布。
- 客户端过程摘要及事实去重；球伴原子读取完整过程与当前有效结果，普通补充只更新事实，避免重复计分和重复响应。

## 自动验证

组件交互、HTTP 和数据库测试各自证明对应层的行为，不作为外部浏览器视觉验收。

| 检查 | 结果 |
|---|---|
| Go 全套 `go test ./... -count=1` | 全部通过，含 server、matchstate、companion、directordraft 及原有包 |
| 隔离 PostgreSQL 全后端 `run-pg-check.py ./... -p 1 -count=1` | 除 matchstate 空集合形状回归外均通过；修复空集合为 nil 后，matchstate 全包补跑通过（6.722s） |
| PostgreSQL 本任务覆盖 | 同事务／单连接、回滚、幂等回执、重开仓库、校准归属、时钟通知、旧事实写入水位及原子 ContextEvents |
| Console 全套 `npm.cmd test` | 14 文件，98 passed；首轮一条旧结果文案断言已同步专属动作字典并复测通过 |
| Console 类型检查及构建 `npm.cmd run build` | TypeScript 与 Vite 构建通过 |
| Flutter 相关三文件测试 | `director_composition_view_test.dart`、`match_view_data_test.dart`、`match_session_controller_test.dart`：55 passed |
| Dart 定向分析 | `match_view_data.dart`、`director_composition_view_test.dart`：No issues found |
| 暂存内容自包含检查 | 导出暂存树 `062bdc04cd27`：空白隔离 PostgreSQL 库运行 Go 全套通过；Console 类型检查／构建通过，串行全套 13 文件、96 passed |
| Graphify 增量更新 | `graphify update .` 已完成：27813 节点、68100 边；提示技能版本落后，不影响本次 AST 更新 |

暂存树不包含工作区原有 `DraftCard.test.tsx` 两条测试，因此 Console 为 96 条，工作区为 98 条。暂存树首次测试与其他构建并行时 4 条超时；全部串行复跑后通过，未放宽超时。隔离副本的额外 Flutter 复跑在输出测试结果前挂起，已停止该测试进程，不能记作通过；客户端依据此前工作区 55 条通过及定向分析结果。

## 业务旅程证据

下表编号对应实施方案第 9.1 节；界面流程由真实 React 组件交互驱动，正式事实及事务效果另由 Go 验证。外部浏览器中的视觉、真实麦克风和跨端联调均尚未验收。

| 旅程 | 自动验证证据 |
|---|---|
| 1、2 德西双方多人攻防、动作重排及稳定关联 | `EventComposer.test.tsx`、`DirectorLive.test.tsx`、`TestCompositionWholeEventAndReplay` |
| 3、4 结果先行、助攻未知／无／一人、VAR／乌龙 | `EventComposer.test.tsx`、`TestCompositionWholeEventAndReplay`、`composition_outcome_shape_test.go`、`composition_context_test.go` |
| 5 比分校准→补录不重复→取消 | `TestCompositionCalibrationAndCorrection`、`TestPostgresCompositionCalibrationRollbackAndSingleConnection`、比分校准组件用例 |
| 6、7 双方换人组和多个正式结果共存 | 专用模板组件用例、`composition_outcome_shape_test.go`、领域完整发布用例 |
| 8 点球同机会重罚、独立比分 | 点球组件用例、`composition_shootout_identity_test.go`、`TestCompositionCandidateAndShootoutRetake`、客户端投影测试 |
| 9 战术开始／结束及撤销 | 专用模板组件用例、`composition_tactical_test.go` |
| 10、19 语音进入同一草稿、逐项合并与精确撤回 | `VoiceInput.test.tsx`、`VoiceComposerIntegration.test.tsx`、`directordraft/composition_test.go`；设备采集使用受控媒体实现 |
| 11 丢回执、恢复、幂等及版本冲突 | `DirectorLive.test.tsx`、`EventComposer.test.tsx`、HTTP 和 PG 重放／冲突用例 |
| 12 历史时间不改主钟 | `TestSnapshotKeepsMatchClockIndependentFromEventTime`、历史更正组件用例、`composition_unknown_time_test.go` |
| 13 桌面／窄屏与长内容可操作 | 已实现响应式 CSS；真实浏览器布局待验收 |
| 14、15 开始／暂停／继续、补时、中场及下半场起点 | `clock_stage_test.go`、`clock_history_test.go`、`clock_postgres_test.go`、`MatchControlBar.test.tsx` |
| 16、17 显式应用阶段、保持草稿及校时归因／冲突 | `MatchControlBar.test.tsx`、`DirectorLive.test.tsx`、`TestClockHTTPPublishesStageWithAttributedHistory` |
| 18 加时起点／间歇与点球／赛后冻结 | `TestClockExtraTimeAnchorsAndShootoutFreeze`、`MatchControlBar.test.tsx`、客户端时钟测试 |
| 20 话术／强度／动画／模板、候选、历史修订及旧事实兼容 | `EventComposer.test.tsx`、`DirectorLive.test.tsx`，包括旧角色／多人／原时间和原比分保真，及读取竞态／保存后刷新失败 |

## 两轴独立审查

**Standards：** 独立按仓库 ADR 审查。发现球伴分两次读取父过程与有效事实会跨版本拼接，违反 ADR-0002。先以读取中撤销进球的确定性测试复现，再改为内存同锁快照、PG 同事务及比赛锁的 `ContextEvents`；单连接、调用方事务、回滚回归均通过。复核无剩余硬性标准问题。通知恢复继续遵守 ADR-0027，旧编排版本不会在撤销后复活。

**Spec：** 独立对照已确认槽位及 20 条旅程，发现动作结果未按动作区分且允许矛盾、预览缺少完整过程及影响、缺少显式未知时间。分别补齐专属结果字典及保守矛盾校验、完整预览／差异、`clockUnknown` 及补时间保持 FactID。额外修复 409 重读后成功发布没有推进下一草稿版本的问题。最终独立复核确认此前三项均已消除，无剩余阻断问题；真实浏览器布局验收仍未完成。

## 数据、提交及运行边界

测试使用 fixture 和专用隔离库 `qiuqiu_composer_test_20261016`。未重置现有演示比赛、知识条目、历史、登录或底图。工作区原有其他改动不纳入本次提交；混有既有改动的 `watchconnection.go` 仅选入完整事件／阶段事实跳过逐条响应的变更。

工作区还有其他任务尚未提交的迁移 062／063，本任务只提交 064–066。已应用 062／063 的数据库要求发布包同时保留它们，否则既有迁移完整性检查会拒绝启动。完整工作区 PG 结果不能证明仅本提交的发布包能直接连接该库；提交自包含验证使用另一空白隔离库。

首次提交时 `http://127.0.0.1:18090/` 和 `/console/` 仍是旧构建；此前自动审批曾拒绝浏览器自动化与服务重启。用户随后明确要求更新本地运行服务，现已完成下述更新。真实浏览器视觉和真实录音仍未验收。

## 本地运行服务更新

2026-10-16，按用户“那你就给我更新一下啊”的要求：

- 先备份运行数据库及旧二进制，向既有恢复迁移目录增量加入 064–066，保留 062／063 和本机恢复基线。
- 从当前工作区构建新后端，保留此前登录、底图、静态缓存及其他本地修复；运营静态目录切至 `console/dist-composer-f063e06`，用户端切至 `client/build/web-director-20261016`。
- 本机启动器显式按 UTF-8 读取配置并覆盖已失效的知识目录路径，避免中文路径被 Windows PowerShell 默认编码误读。配置值和密钥未写入此文档。
- `/health`、`/ready` 返回 200；数据库与远端记忆就绪。运营 HTML 现在返回 `no-store`，并引用新的完整事件工作区构建。
- 两端登录、完整编排列表、计时历史和不产生写入的双队动作整体预览通过；预览没有增加编排或改变比分。
- 核对更新前后数据：376 场内部比赛、476 条事件、121 条知识条目均保留；公开目录仍有 9 场，包含直播／未开始／已结束。`test` 保留用户当前西班牙 2–0 德国比分。
- HTTP 校验两端共 111 个构建资源与磁盘逐字节一致，含脚本、登录底图、业务图标字体及 Live2D。保留旧构建的 service worker 退役脚本，减少旧离线缓存影响。

机器核对记录保存在被忽略的 `artifacts/local-ui/composer-release-verification.json`。更新过程中未重置比赛或重建演示数据。浏览器标签图标／PWA 图标在源和原构建中均缺失，本轮未制作新品牌图标；业务界面图标字体已核对。外部浏览器渲染、实际麦克风和人工操作旅程仍需现场验收。


## 原型样式与选人修复（2026-10-16）

本次依据用户确认的 `docs/assets/director-event-composer-layout-v2.png`：恢复浅色画布、白色面板、蓝色控件、深蓝顶栏，导演台独立铺满工作区。宽屏三栏，641–1150px 编排与核对两栏、人员库抽屉，窄屏按顺序排列。动作及结果以可展开摘要卡呈现；详细字段、计时、阶段、语音、候选、发布与历史更正继续保留。

选人槽位显示可读名称，激活后切换正确球队、清空搜索并聚焦人员库；已选球员有明显选中标记，多人可连续添加。覆盖换人上下场、乌龙球员、射手／助攻、主罚与对方门将；未聚焦时点击名单仅浏览，不擅自填写动作。发布区汇总所有未知人员、时间和判定字段，比分变化仍由服务端预览确认。

- `npm.cmd test -- --maxWorkers=1`：14 文件、105 条通过。新增选人槽位、名单抽屉、卡片展开保留、待核实汇总以及校时／补时入口回归。
- `npm.cmd run build -- --outDir dist-director-prototype-20261016`：类型检查与构建通过。Vite 仍提示现有大包；登录背景以运行时绝对路径引用，构建产物包含对应图片。
- Standards 与 Spec 两轴复核发现旧媒体断点、历史更正弹窗网格作用域及待核实汇总问题，均已修复并再次复核。
- Graphify 增量更新完成。
- 用户要求 computer-use 逐按钮实测；已读取其 SKILL、guidance、confirmations 与 API。当前调用工具列表没有该技能要求的 `node_repl`，无法初始化 `@oai/sky`。未绕行调用 helper，未宣称完成真实浏览器／麦克风测试。逐按钮现场验收尚未完成。

运行目标为 `console/dist-director-prototype-20261016`；用户端目录、数据库、演示比赛及知识内容保持原值。

## 选人确认、事件入口和可见草稿（2026-10-16）

根据用户“在哪里确定／在哪里选事件／没有地方展示草稿”以及“整队和人员待核实没反应／模板和名单不能收起”的反馈：

- 人员库增加明确的确认入口。先浏览选人时，“确认人员，选择事件”把人员带到中栏事件选择；从已存在的槽位进入时，支持连续选人，“确认人员，返回草稿”完成选择并展开、滚动和聚焦原卡片。确认后名单收起；从槽位进入自动展开，名单始终有手动展开／收起按钮。
- 整队和人员待核实显示选中高亮、文字反馈与已选摘要；射手、助攻、换人和门将等个人槽位禁用整队并解释可使用待核实。直接浏览名单仍不会擅自建立动作或替换既有人员。
- 中栏顶部提供常用事件／动作按钮和完整类型下拉。确认的人员随明确选择带入新卡片，进球仍为待判定，助攻仍待核实；继续编排双方内容始终使用同一 Composition。
- 右栏常显“当前事件草稿”，直接根据已选的动作、结果、换人、持续状态与点球主罚生成可读摘要，不再依赖手写事件描述或展开完整核对清单。既有详细核对及更正差异仍保留。
- 话术模板受控展开／收起，顶部与列表底部均有收起按钮；采用一条后自动收起并返回摘要焦点，显示填入位置。切换填入目标不影响收起能力。
- 先添加失败回归确认上述缺口，再修复；定向两文件 29 条通过，覆盖多人确认、抽屉确认后的最终焦点、整队及待核实、双方保留、模板收起、刷新恢复，以及乌龙球／助攻不适用的摘要。TypeScript 和 Vite 构建通过。
- Standards 复核无文档标准违规；正确性复核发现草稿遗漏乌龙球和助攻不适用，已共享进球摘要函数并补回归。Spec 复核发现抽屉关闭动画可能覆盖目标焦点，已在明确确认时禁用默认焦点恢复，等待关闭完成后定位；两轴再次复核均无遗留必改问题。
- 最终全量 `npm.cmd test -- --maxWorkers=1`：14 文件 116 条通过；最终构建 `npm.cmd run build -- --outDir dist-director-flow-20261016` 通过。测试环境的 getComputedStyle 伪元素提示与现有 Vite 大包提示仍存在。
- 构建目标 `console/dist-director-flow-20261016`。当前环境仍无 computer-use 技能要求的 `node_repl`，逐按钮真实浏览器与麦克风验收保持待测；本记录中的通过指组件／构建验证。
- 已切换本地运行服务，功能修订 `af58c94`。`/health`、`/ready` 均 200，运营 HTML 返回 no-store 并引用本次新 JS／CSS；19 项发布核对通过，含两端登录、静态资源一致性、完整事件只预览不发布、数据保留。原有 376 场内部比赛、476 条事件、121 条知识条目及公开 9 场目录保留，test 比分仍为西班牙 2–0 德国。Graphify 增量更新完成。


本轮服务已切换至上述新目录，运行修订为 `40d4942`；健康与就绪均200，运营HTML返回no-store。只读发布核对脚本19项通过（含构建资源逐字节一致、两端登录与完整事件预览）；376场内部比赛、476条事件、121条知识和公开9场目录保留，test比分仍2–0。逐按钮现场项目见[computer-use验收清单](director-computer-use-checklist-20261016.md)，均明确标为待测。
