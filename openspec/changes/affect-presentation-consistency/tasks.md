# Tasks

## 1. 服务端统一表现状态机

- [x] 1.1 在 `relationship` 新增/收敛确定性表现推导入口（`presentation.go` 或重构 `affect.go`）并扩展 `PresentationPlan` 增加可选 `state` 字段；实现固定优先级（quiet/repair > waiting/未决事实 > greeting/dialogue > reaction/attention > closing/baseline）、关系阶段调制与情绪驱动的 energy/speed/hold 计算；保留现有 goal/greeting/dialogue/quiet/goal_cancelled/var_check 既有输出值兼容；验证：表驱动单测覆盖所有 state/事件/阶段/情绪组合、确定性与 clamp，现有 `director_test.go`、`scenario_conformance_test.go`、`relationship_shadow_test.go` 通过。
- [x] 1.2 将 `companion/agent_observation.go` 的 `observationPresentation` 与 `agent_schedule.go` 的 `scheduleLookupPresentation` 改为复用统一表现入口（保留 confirmed/contradicted/pending 与 schedule 视觉语义）；验证：`go test ./internal/companion ./internal/relationship` 全通过，`observation_integration_test.go` 现有断言不回退。

## 2. 客户端消费与 Live2D 映射

- [x] 2.1 更新 `client/lib/services/presentation_state.dart` 白名单与别名：动作扩展至 Live2D HTML 既有动作组（`celebrate/miss/complain/analysis/tense/agree/wave` 等，保留 `hold→tense`、`settle→idle`、`slump→miss`、`focus` 兼容映射），新增可选 `state` 解析，保持未知值/注入值仍返回 `null`（含显式非法 `state`）；同步 `match_screen.dart` 的旧表情/事件动作映射、`client/lib/widgets/live2d_view.dart` 原生内联 `playMotion` 映射，并在 `client/assets/live2d/live2d.html` 为 `focus` 补充 `motionGroups` 映射；验证：Dart `reply_display_test.dart` 扩展覆盖旧别名、新动作与非法值拒绝；Playwright 断言新动作进入 `__presentationActions`、去重且旧别名不回退。
- [x] 2.2 在客户端消费 `holdMs/returnMode`（含 waiting/closing/repair/quiet）并处理 `voiceSpeed`：解析夹紧 `[0.9,1.1]`，`match_session_controller` 将当前表现速度带入整段 `PlayAudioCommand`/`PendingAudio`，Web `audio_player_web.dart` 的 `playEncoded` 使用 `playbackRate` + `preservesPitch=true`；原生与 PCM 流式路径显式保持 1.0 降级；不改变 WS 协议/去重/打断/播放回执；验证：Dart 单测覆盖 speed 夹紧/传递、陈旧定时器取消、`match_session_controller_test.dart` 与流式协议测试全通过，Playwright `tests/evals/character-presentation.spec.mjs` 覆盖表现下发、去重与旧别名。
- [x] 2.3 更新 `README.md` 客户端表现契约/语音速度降级边界与 `client/test/` 相关测试说明；验证：文档与实现字段/白名单一致，不写任何密钥。

## 3. 评测、联动验证与收尾

- [x] 3.1 扩展 `internal/evals/types.go`/`runner.go` 的 `PresentationExpectation`（`state/expression/motion/voiceStyle/voiceSpeedMin/Max/holdMs/returnMode`，可挂在 `TurnExpectation`/`ProactiveExpectation` 上，缺省不校验）；新增 `evals/cases/regression/presentation-embodiment.json`（goal→VAR→取消→终场、quiet、repair、analyze/tease）并在 `evals/catalog.json` 增加 `presentation.embodiment-consistency` 考点；验证：`go run ./cmd/evals -suite all -gate full` 全通过并报告新考点，旧 24 用例无回归。
- [x] 3.2 集成验证：`cd backend && go vet ./...`、`go test ./... -count=1`（含 `DATABASE_URL` PG 子集）、Flutter 容器内 `flutter pub get && dart analyze lib test && flutter test --no-pub && flutter build web --release --no-pub`、`node scripts/evals/run.mjs --tier offline`、`node scripts/evals/run.mjs --tier pr`（含 Playwright）；验证：全部通过并记录结果；若需要调整既有断言，逐条记录原因且不放松事实/边界/记忆/语音断言。
- [x] 3.3 更新 `./.tools/graphify/python.exe -m graphify update .` 并确认工作区只包含本 change 预期文件；验证：无迁移/无密钥/无无关构建产物变更。
