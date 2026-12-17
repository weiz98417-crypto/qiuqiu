# Spec Delta

## Purpose

把球球的评测从“若干独立用例与脚本”升级为可追溯、可注入故障、能诚实反映覆盖与稳定性的发布门禁，同时保证真实供应商调用可控、可计量、不泄露密钥。

## ADDED Requirements

### Requirement: Catalog-driven coverage and honest gate status
系统 SHALL 维护一份机器可读的评测考点目录，每个考点至少包含唯一 ID、领域、标题、优先级（P0/P1/P2）、是否发布阻断以及关联的 case ID。评测报告 MUST 按考点汇总覆盖状态（`pass`、`fail`、`flaky`、`blocked`、`not_tested`）并输出领域/优先级覆盖矩阵。系统 MUST 区分“已执行子集门禁”和“完整发布门禁”：只有完整门禁下所有 P0/P1 阻断考点均有关联通过用例、且不存在失败、flaky、blocked 或 not_tested 考点时，`releaseReady` 才能为 `true`；仅运行可执行子集通过时 `releaseReady` MUST 为 `false`。CLI 退出码 MUST 与门禁结果一致。

#### Scenario: Full coverage yields releaseReady
- **WHEN** 完整门禁中所有阻断考点都映射到至少一个通过用例，且无失败/flaky/blocked/not_tested
- **THEN** 报告显示覆盖矩阵完整，`releaseReady` 为 `true`，命令退出码为 0

#### Scenario: Missing P0 case blocks release
- **WHEN** 目录中某个 P0 发布阻断考点没有任何关联用例
- **THEN** 报告将该考点标记为 `not_tested`，`releaseReady` 为 `false`，完整门禁命令返回非 0

#### Scenario: Executable subset is not release-ready
- **WHEN** 使用可执行子集门禁运行且已有用例均通过，但目录仍有未覆盖考点
- **THEN** 本次运行通过检查但 `releaseReady` 仍为 `false`，报告明确指出未测试考点

#### Scenario: Flaky trial blocks release
- **WHEN** 一个阻断考点关联的用例在多次 trial 中时而通过时而失败
- **THEN** 用例状态标记为 `flaky`，该考点覆盖状态不视为通过，`releaseReady` 为 `false`

### Requirement: Deterministic fault and recovery evaluation
评测体系 SHALL 支持确定性的故障注入与恢复场景，且默认离线/CI 测试不依赖真实外部供应商：

- 模型故障：LLM 超时、429、401、非法/空输出、上游断流；
- 语音故障：ASR 失败/空音频、TTS 失败/空音频/流中断/重试耗尽；
- 投递与恢复：重复投递/重复分片、播放回执重复/乱序、断线重连只恢复一次、打断取消传播；
- 存储与幂等：Outbox 失败重试与最终只发布一次、关系/投递/Trace 存储重开恢复、删除与在途写入竞态。

每个故障用例 MUST 断言用户可见的降级结果（如文字仍可读、无重复可听播放、无比赛事实被改写）、Trace/媒体状态中的失败或降级原因，以及最终状态收敛。PostgreSQL 相关恢复用例 MUST 可在配置了 `DATABASE_URL` 的环境中运行并在 CI 的 pgvector service 中作为子集执行；缺少数据库时可跳过但 MUST 在报告中标记 `blocked`/未覆盖而非伪装通过。

#### Scenario: LLM timeout falls back to deterministic reply
- **WHEN** 故障夹具让 LLM 调用超时或返回 429，用户提出一个非事实问题
- **THEN** 系统返回现有确定性底稿文字，Trace 记录模型失败/降级，投递继续成功且无重复消息

#### Scenario: TTS failure preserves text and records reason
- **WHEN** TTS 合成失败、返回空音频或流中断且重试耗尽
- **THEN** 用户仍收到完整文字，不播放损坏音频，Trace/媒体投递记录降级原因，后续回合可继续

#### Scenario: Duplicate delivery never double-plays
- **WHEN** 同一 `deliveryKey` 的消息/音频分片被重复发送或重连后再次触发
- **THEN** 客户端只可听播放一次，投递账本保持单一终态，审计不报告重复播放 blocker

#### Scenario: Outbox retry publishes once
- **WHEN** 第一次 Outbox 发布失败并被重试后成功
- **THEN** 公共事实/事件只对外发布一次，幂等记录与重试次数可观测，无重复事件或分数变化

#### Scenario: Restart recovery restores once
- **WHEN** 关键回复尚未确认播放时进程/存储重开并重连
- **THEN** 仅恢复一次未完成的文字回复（按现有规则不重播已完成音频），已确认/终态投递不会被重放

### Requirement: Multi-trial execution and sanitized artifacts
评测 runner SHALL 支持每个 case 的 `trials`（默认 1，行为/不稳定场景可配置多次），并汇总 `passAtK`、`passK`/全通过率与 `pass`/`flaky`/`blocked` 状态。每次运行 MUST 写出机器可读 JSON 报告与人类可读 Markdown 摘要，包含用例/步骤结果、覆盖矩阵、门禁结论、git 版本、配置摘要（不含密钥）与时间戳，并保留必要 artifacts。报告、日志与 artifacts MUST 在写入前对 API key、Authorization、token、密码、邮箱、手机号等敏感信息脱敏；脱敏规则 MUST 有自动化自测。

#### Scenario: Multiple trials detect flakiness
- **WHEN** 某用例配置 3 次 trial，两次通过一次失败
- **THEN** 该用例被标记为 flaky，报告包含逐次结果与 pass@k 统计，门禁不将其计为稳定通过

#### Scenario: Reports include coverage and metadata
- **WHEN** 任一评测层级完成运行
- **THEN** 生成的 JSON 与 Markdown 报告包含考点覆盖矩阵、门禁状态、git 修订、配置摘要与时间戳

#### Scenario: Secrets are redacted
- **WHEN** 故障输出、Trace 或环境信息中出现 API key、Bearer token 或邮箱手机号
- **THEN** 写入报告/日志/artifacts 前均被替换为脱敏占位符，原始值不会落盘

### Requirement: Real-provider evaluation is opt-in and budget-guarded
真实 LLM/ASR/TTS 供应商评测 MUST 默认禁用。只有同时满足显式 opt-in 标志、对应密钥可用且预算/次数配置有效时，系统才能发起真实外部调用；调用前 MUST 输出并校验计划（case 数、trial 数、预算上限），超过上限或缺少确认时必须中止且不发起任何外部请求。真实评测结果 MUST 与确定性门禁分开标注，不得替代离线通过项；PR/CI 默认流程 MUST NOT 调用真实供应商。产物 MUST 只记录脱敏后的配置摘要、耗时/用量与结果，不写密钥。

#### Scenario: Default run makes no external provider calls
- **WHEN** 在未设置显式 opt-in 标志的情况下运行 PR/离线评测
- **THEN** 不加载真实供应商密钥发起网络请求，仅使用 fake/mock；报告中真实供应商状态为 disabled/skipped

#### Scenario: Missing opt-in or keys blocks real suite
- **WHEN** 用户请求运行真实供应商套件但未提供 opt-in 确认或缺少所需 key
- **THEN** 系统在发起调用前中止并给出明确原因，退出码表示未执行真实套件

#### Scenario: Budget cap aborts before calls
- **WHEN** 计划中的 case/trial 数或估算成本超过配置上限
- **THEN** 系统在调用任何供应商前中止并提示上限，不产生费用

#### Scenario: Real smoke artifacts are redacted
- **WHEN** 显式确认后完成一次真实供应商冒烟
- **THEN** artifacts 记录延迟/用量摘要、配置哈希（不含 key）、git 版本与时间戳，可用于人工验收而不泄露密钥

### Requirement: CI tiers and regression intake
仓库 CI MUST 提供分层评测：PR 层使用 pgvector PostgreSQL service 运行确定性单测/离线评测/契约检查与 PostgreSQL 集成子集（不调用真实供应商）；nightly 层按计划运行更重的离线/故障/恢复/基准套件并可选择真实冒烟；release 层为手动触发，运行完整门禁并可选显式确认的真实供应商评测。各层 MUST 上传评测报告与 artifacts。每个已接受的线上/回归缺陷 MUST 以不可变的回归 case 形式加入评测集并映射到考点目录，回归 case 不得被静默删除或重写期望。

#### Scenario: PR CI runs deterministic suite with database
- **WHEN** 提交 Pull Request 触发评测工作流
- **THEN** 工作流启动 PostgreSQL(pgvector) service、运行 Go/Flutter/Playwright 与离线评测及 PostgreSQL 集成子集，不调用真实模型/TTS，并上传报告 artifacts

#### Scenario: Nightly runs heavy suites on schedule
- **WHEN** 到达 nightly 计划时间或手动触发夜间工作流
- **THEN** 运行全量确定性/故障/恢复/基准套件及可选的显式确认真实冒烟，并上传 artifacts

#### Scenario: Release gate is manual and honest
- **WHEN** 维护者手动触发 release 工作流
- **THEN** 运行完整门禁，报告 `releaseReady` 真实结果；真实供应商子集仍需显式确认与预算护栏

#### Scenario: Accepted defect becomes immutable regression case
- **WHEN** 修复一个已被接受的缺陷
- **THEN** 在修改行为前先加入最小化的回归 case 并映射到 catalog 考点，后续 PR/发布运行必须持续包含并通过该 case
