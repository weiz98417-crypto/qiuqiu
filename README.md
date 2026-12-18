# 球球 (QiuQiu) — AI 足球陪看助手

球球是一个 AI 驱动的虚拟足球陪看助手，拥有 Live2D 虚拟形象，支持实时语音对话。她能陪你一起看球、聊球，像一个懂球的朋友一样互动。

## 功能特性

- **Live2D 虚拟角色** — 3D 渲染的二次元角色，带表情和动作系统
- **语音对话** — 支持 ASR 语音识别 + LLM 对话生成 + TTS 语音合成，端到端语音交互
- **足球陪看** — 实时比赛事件理解，自然的中文足球解说和闲聊
- **话痨调节** — 三档（quiet / normal / active）跨比赛持久化的对话频率控制，支持语音/文本控制命令
- **流式语音与口型** — BreezeBlue 分句流式 TTS（24kHz PCM16LE）经 WebSocket 分段下发，服务端生成确定性 20ms 口型时间线驱动 Live2D；失败自动文字兜底
- **渐进文本修订** — realizer 流式生成逐句校验，`qiuqiu_reply` 以 `streaming/revision/final/fallback` 修订更新字幕
- **关系记忆与混合召回** — `taste_evidence/open_thread/shared_moment/match_episode/boundary/procedure` 关系记忆，可配置 OpenAI 兼容 embedding 与词法/向量 RRF 混合召回、阶段节点比赛摘要、可重建派生索引与确定性降级
- **记忆用户控制** — 设置页「球球记住的事」支持查看、单条删除与清空全部；`/api/me/memories` 与 WebSocket `memory_control` 硬删除内容并写脱敏审计
- **情绪动力学与人格策略** — 按 `(user_id, match_id)` 维护五维情绪状态，覆盖全部已确认比赛事件与用户显式互动增量（不镜像用户、不推断情绪）；情绪/阶段/修复驱动 `ContentPolicy` 的 `Tone/Stance/HedgeLevel`，并通过 `prompts/v1.1` 人格 prompt、`affect` 上下文块与反谄媚校验进入 realizer
- **多模态表现一致性** — 统一表现状态机（`baseline/attention/reaction/waiting/dialogue/repair/quiet/closing/greeting`）驱动 `presentation` 的表情、动作、语音风格、保持时间与恢复模式；客户端复用现有 Live2D 动作组并在支持保持音调的整段音频路径消费夹紧后的 `voiceSpeed`（流式/原生显式降级）
- **可观测与评测** — 结构化 JSON 日志与密钥脱敏、轻量 span 追踪（JSONL/OTLP JSON 导出）、`/health` 与 `/ready`、版本化 prompt bundle（v1.1）与模型调用账本、Trace `affectTransition` 与导播台脱敏情绪/策略展示
- **多平台客户端** — Flutter 客户端，支持 Android / iOS / Web

## 技术架构

```
┌─────────────────┐     WebSocket      ┌─────────────────┐
│  Flutter Client  │ ◄──────────────► │   Go Backend     │
│  (Live2D + VAD)  │    Audio stream   │  (Pipeline)      │
└─────────────────┘                    │  ├─ ASR          │
                                       │  ├─ LLM (MiMo)    │
                                       │  └─ TTS (MiMo)    │
                                       └────────┬────────┘
                                                │
                                          ┌─────┴─────┐
                                          │   Redis    │
                                          └───────────┘
```

## 目录结构

```
qiuqiu/
├── backend/                  # Go 后端服务
│   ├── cmd/
│   │   ├── server/           # 主服务入口
│   │   ├── evals/            # 离线评测 CLI
│   │   ├── eval-audit/       # 线上 Trace 审计
│   │   └── latency-test/     # 延迟测试工具
│   ├── internal/
│   │   ├── asr/              # 语音识别客户端
│   │   ├── tts/              # Breeze 流式 TTS 与口型时间线
│   │   ├── companion/        # 陪看 Agent（流式 realizer/校验/记忆工具）
│   │   ├── contextasm/       # 受保护上下文块组装与预算裁剪
│   │   ├── promptbundle/     # 版本化 prompt bundle 校验
│   │   ├── modelgateway/     # 角色模型路由与调用账本
│   │   ├── observability/    # 结构化日志脱敏与 span 导出
│   │   ├── conversation/     # 投递账本、调度与流式播放投递
│   │   └── relationship/     # 关系状态、话痨策略与持久化
│   ├── prompts/v1.0/         # 版本化 Prompt Bundle (manifest + realizer_system.txt)
│   ├── Dockerfile
│   └── go.mod
├── client/                   # Flutter 前端
│   ├── lib/
│   │   ├── screens/          # 页面 (比赛画面等)
│   │   ├── services/         # 服务层 (WebSocket, VAD, 音频播放)
│   │   └── widgets/          # 组件 (Live2D 视图)
│   ├── assets/live2d/        # Live2D 模型和 Cubism SDK
│   ├── android/              # Android 配置
│   └── web/                  # Web 平台支持
├── openspec/                 # 设计文档和变更记录
│   └── changes/              # 各功能模块的设计提案
├── 演进计划文档/               # 详细的演进计划和技术文档
├── docker-compose.yml        # 一键部署配置
└── README.md
```

## 快速开始

### 环境要求

- Go 1.22+
- Flutter 3.4+
- Redis 7+
- Docker (推荐)

### Docker 部署

```bash
# 1. 配置环境变量
cp backend/.env.example .env
# 编辑 .env 填入:
#   - APP_TOKEN: 随机生成的导播台运营口令（生产环境必填）
#   - SESSION_SIGNING_KEY: 至少 32 位的用户会话签名密钥（生产环境必填）
#   - ALLOWED_ORIGINS: 用户端和企业控制台的 HTTPS 来源
#   - POSTGRES_PASSWORD: 独立的数据库强密码
#   - MIMO_API_KEY: 对话与语音识别（LLM/ASR）密钥
#   - BREEZE_API_KEY: BreezeBlue TTS 语音合成密钥（缺失时自动文字兜底）
#   - BREEZE_TTS_MODEL / BREEZE_TTS_LANGUAGE / BREEZE_TTS_VOICE / BREEZE_MAX_CONCURRENCY（默认 breeze-tts-2 / zh / voc_d7fhsuhdaptx / 2）
#   - COMPANION_REALIZER_MODEL: realizer 角色模型覆盖（默认沿用 MIMO_MODEL）
#   - CONTEXT_TARGET_TOKENS / CONTEXT_HARD_TOKENS: 上下文预算（0 使用默认 2500/4000）
#   - VOICE_STREAMING_ENABLED: 流式 PCM/口型投递开关（新客户端部署后设为 true）
#   - LOG_LEVEL / LOG_FORMAT: 结构化日志（json 默认，text 可选）
#   - QIUQIU_TRACE_EXPORTER / QIUQIU_TRACE_FILE: span 导出（stdout/jsonl；默认仅内存记录）
#   - OTEL_EXPORTER_OTLP_ENDPOINT: 设置后按 OTLP HTTP JSON 导出 span（无需额外 collector 也可运行）
#   - PENDING_OBSERVATION_COORDINATION: 直播延迟事实协调开关（默认 true）
#   - FACT_LEDGER_PUBLIC_READS: 事实账本公共读路径开关（默认 true；设为 false 回退旧投影）
#   - EMBEDDING_BASE_URL / EMBEDDING_API_KEY / EMBEDDING_MODEL / EMBEDDING_TIMEOUT_MS: OpenAI 兼容 /embeddings 配置（key 或 model 为空即禁用向量分支，默认超时 3000ms；仓库不含任何 key）
#   - MEMORY_RECALL_ENABLED / MEMORY_RECALL_TOP_K / MEMORY_RECALL_MAX_PER_KIND / MEMORY_RECALL_MIN_SCORE / MEMORY_RECALL_RRF_K / MEMORY_RECALL_VECTOR_WEIGHT / MEMORY_RECALL_LEXICAL_WEIGHT / MEMORY_RECALL_HALF_LIFE_DAYS: 混合召回参数（默认 true / 3 / 1 / 0.15 / 60 / 0.5 / 0.5 / 30）
#   - MATCH_EPISODE_TTL_DAYS: 阶段节点 match_episode 记忆有效期（默认 90 天）

# 2. 构建并启动服务（镜像内会自行编译 Flutter Web）
docker compose up -d --build
```

### 本地开发

**后端:**

```bash
cd backend
cp .env.example .env   # 本地可不设置 APP_TOKEN；生产环境必须设置
go run ./cmd/server
```

**客户端:**

```bash
cd client
flutter pub get
flutter run \
  --dart-define=QIUQIU_WS_URL=ws://10.0.2.2:8080/ws/match/test
```

客户端启动时会向后端申请短期匿名会话，服务端把用户身份绑定在会话令牌上，客户端不再编译服务端口令。由后端提供 Web 页面时，客户端默认使用当前域名的同源 WebSocket；只有 Flutter 开发服务或前后端分开部署时，才需要覆盖 `QIUQIU_WS_URL`。浏览器若拦截首次主动语音，字幕和动作仍会立即出现，第一次触碰页面会继续播放待播语音。企业控制台若启用口令，通过浏览器本地存储键 `qiuqiu.operator.token` 保存，不再把口令放进 URL。

## 对话管道

球球的对话处理管道按以下流程运作：

1. **VAD (Voice Activity Detection)** — 检测用户是否在说话
2. **ASR (Automatic Speech Recognition)** — 将语音转为文字
3. **事件引擎 (Event Engine)** — 融合比赛上下文和用户输入
4. **LLM 生成** — 调用 MiMo 生成自然的陪看回应
5. **TTS 合成** — 通过 BreezeBlue 将文字转为语音（支持流式 PCM 与词时间戳；失败/未配置时保留文字）
6. **表情动作** — 根据对话内容触发 Live2D 表情和动作

## 话痨调节

通过 `talkativeness` 三档偏好控制球球的主动说话频率（跨比赛保存在用户关系偏好中，默认 `normal`）：

| 档位 | 说明 |
|------|------|
| `quiet` | 安静 — 只保留关键比赛事件、对用户的直接回复和导播手动台词；普通自动比赛反应静默 |
| `normal` | 正常 — 保持现有自动化策略与冷却（默认 90 秒） |
| `active` | 热闹 — 在导播允许的事件类型内，普通比赛事件冷却缩短为基础冷却的一半（最低 8 秒） |

用户可以在设置中选择档位，也可以直接说“少说点 / 安静点”“多说说 / 热闹点”或“安静模式 / 正常模式 / 活跃模式”调整；档位不会绕过导播的自动化暂停、事件白名单或用户边界。客户端通过 WebSocket `set_preferences` 同步，服务端通过 `preferences` 消息确认并回传生效档位。

## 关系记忆与混合召回

- **主存与派生索引**：关系记忆的唯一事实源保存在关系状态存储（`relationship_states.state` JSONB 关系状态与同事务写入的 `relationship_memories` 记录）；`relationship_memory_index`（迁移 `040_relationship_memory_recall.sql`，PostgreSQL + pgvector）仅是可由主存全量/按用户重建的派生索引，包含 `content_hash`、`search_text`、中文 bigram + 拉丁词 `search_tokens` 与可选 embedding。索引写入失败不会回滚关系状态或阻塞回复，召回自动退回主存词法/结构化规则；服务启动时会按用户修复索引，读取路径也会对缺失/过期条目懒修复。
- **`match_episode` 阶段摘要**：在 `halftime`、`fulltime`、`match_end` 等阶段节点，由已确认公开的 Match Fact Ledger 事件与用户明确表达（如未完话题/偏好）确定性生成单场摘要（对阵、比分、关键事件、明确片段），同一 `matchID + phase` 幂等；不调用自由 realizer、不编造事实。已撤销/更正的事实会从已有摘要移除并重新生成摘要。
- **Embedding 与降级**：`modelgateway` 的 `embedding` 角色通过 OpenAI 兼容 `POST {EMBEDDING_BASE_URL}/embeddings` 调用，支持批处理、超时、熔断、usage/延迟/脱敏错误记录；`EMBEDDING_API_KEY` 或 `EMBEDDING_MODEL` 为空时不发起任何网络请求。索引同步按内容哈希缓存（内容未变不重复调用），模型切换时按 `embedding_model` 重算；429/5xx/超时/非法响应时该记忆仍以 `embedding=NULL` 写入词法索引，并在 Trace 记录向量降级原因。日志、Trace 与报告不包含 embedding 输入原文或密钥。
- **混合召回口径**：仅用户回合执行召回；硬过滤同一 `user_id`、`active`、未过期与类型约束，`boundary/procedure` 作为关系策略块不进入回忆候选，参与候选的类型为 `taste_evidence / open_thread / shared_moment / match_episode`。词法分数 = 查询 token 覆盖 + 加权 Jaccard（中文 bigram + 拉丁词），向量分数为同模型余弦相似度；两路分别排名后按 RRF `sum(weight / (k + rank))` 融合，叠加显式回忆 cue（如“还记得/上次/那场”）加权、时间衰减（`match_episode` 使用更慢衰减）和每类型配额，再按 `MEMORY_RECALL_MIN_SCORE` 阈值裁剪。事实模式非 `none`、带 `RequiredAnchors` 的锚定事实回合、确定性事实意图与沉默回合绝不注入自由语义记忆；相同输入产生确定性结果。
- **Trace 证据**：`Trace.memoryRecall`（持久化到 `agent_traces.memory_recall` JSONB）只记录脱敏摘要：策略/抑制原因、候选与选中记忆 ID/类型、词法/向量/RRF/衰减/cue 分数、排名、向量/词法降级标记与配额/阈值/`top_k` 裁剪原因，不包含记忆正文、原始向量或密钥。导播台「球球日志」只读展示脱敏后的记忆召回与记忆控制审计摘要；旧 Trace 缺少该字段可正常读取。

## 用户记忆控制与隐私

- **设置页**：`设置 → 球球记住的事` 按“你的偏好 / 聊到一半的事 / 一起记住的瞬间 / 一起看过的比赛 / 相处约定”分组展示球球保存的关系记忆，支持单条删除（二次确认）、清空全部（显式二次确认）、加载/空态/失败重试；不提供正文编辑，界面不展示内部 ID、Trace、向量或提示词。
- **REST API**（需用户会话 Bearer，与隐私接口共用鉴权、CORS 与隐私删除锁/墓碑语义）：
  - `GET /api/me/memories` → `{ memories: [{ id, kind, kindLabel, summary, createdAt, lastUsedAt?, source }], total, updatedAt }`；`source` 为 `match`（看比赛时）或 `conversation`（聊天时）。
  - `DELETE /api/me/memories/{id}` → `200 { deleted: true, id }`；不存在、重复删除或跨用户统一返回 `404`（不泄露他人记忆是否存在）。
  - `DELETE /api/me/memories`（`?confirm=true` 或 JSON `{"confirm":true}`；缺少确认返回 `400`）→ `200 { deletedCount }`。
- **WebSocket**：`{"type":"memory_control","action":"list|delete|clear","memoryId":"...","confirm":true}` 返回 `{"type":"memory_control_result","action":...,"ok":true,...}`；`clear` 同样要求 `confirm:true`，鉴权身份来自连接会话/identify，与 REST 共用同一应用服务与错误语义（`not_found` / `invalid_action` / `confirmation_required` / `privacy_deletion_in_progress` / `data_deleted`）。
- **硬删除与脱敏审计**：单条删除会通过现有 CAS 版本重试从主存移除该记忆，并同步清理对应边界/修复规则、pending 引用、派生记忆状态（如偏好派生条目）与 `relationship_memory_index` 行；清空全部移除当前用户全部关系记忆（含 `match_episode` 与相处规则），但保留关系阶段、话痨/昵称等偏好与比赛事实。审计仅在交互账本写入 `memory_control` 事件（动作、记忆类型、条数、脱敏 ID 哈希与时间，不保留记忆正文/摘要）；导播台「球球日志」的“记忆控制审计”只读展示脱敏记录。删除后召回、隐私导出与后续对话不再使用被删内容。
- **隐私导出/删除**：`GET /api/me/export` 包含剩余关系记忆（含 `match_episode`）、`relationship_memory_index` 元数据（不含 embedding 向量原文）与 `agent_traces.memory_recall` 摘要，导出时会过滤已删除记忆在历史决策/Trace 中的引用；`DELETE /api/me/data` 同步清理该用户的 `relationship_memory_index`、关系记忆、Trace、交互账本与审计关联。删除进行中或已完成时，记忆控制接口返回既有隐私错误语义（409/410）。

## 情绪动力学、人格策略与多模态表现

- **情绪状态与生命周期**：`AffectState`（愉悦/激活/紧张/确信/投入）继续按 `baseline + (prev-baseline) * exp(-elapsed/decay)` 衰减，再叠加比赛事件增量或用户显式互动增量；比赛事件覆盖已确认的进球、VAR/点球、红黄牌、射门/错失、换人、半场、终场与比分更正等（`EpisodeOnly` 记忆撤销更新不重复计入）；用户回合只按显式 cue/意图/反馈产生小幅 `user_delta`（单次每维上限 ±0.25），不镜像用户强烈情绪、不推断用户情绪。情绪按 `(user_id, match_id)` 单场维护，不跨比赛延续；关系阶段与记忆跨场持久化。事实、用户边界、修复优先级始终高于情绪。
- **内容策略**：`ContentPolicy` 新增 `Tone`（`polite/relaxed/playful/low_key/reserved`）、`Stance`（`independent/reserve/correct`）、`HedgeLevel`（`none/mild/strong`）；高紧张（`Tension >= 0.7`）或低投入降低句数/字数并关闭追问、抑制 `ActAsk`/`ActTease` 的既有门槛，低确信度增加保留语气；修复与用户边界覆盖熟悉度/情绪。沟通动作主映射与事实路径不变。
- **Prompt 与 Realizer 上下文**：realizer 新增只列定性描述、不暴露数值/内部术语的 `affect` 非受保护上下文块；`relationship` 块包含可读阶段表达规范、修复与边界摘要；`content_policy` 传入 `Tone/Stance/HedgeLevel`。`backend/prompts/v1.1/` 固化人格宪法中的稳定足球审美、阶段表达、反谄媚与禁止恋爱化/依赖/编造人类经历；加载顺序 v1.1 → v1.0 → 内置 fallback，Trace 继续记录 `promptVersion/promptHash/promptSource`。`Stance=reserve` 时 realizer 校验以 `forbidden_sycophancy` 拒绝“你说得对/完全同意/听你的”等无条件附和短语并回退可靠底稿；不引入主观 LLM judge 门禁。
- **多模态表现状态机**：服务端 `PresentationFor` 以固定优先级（quiet/repair > waiting 未决事实 > greeting/dialogue > reaction/attention > closing > baseline）推导 `PresentationPlan`（新增可选 `state` 字段），`director`、observation 与 schedule lookup 共用该入口。动作词表复用 Live2D HTML 已有动作组（`tense/analysis/agree/miss/celebrate/complain/wave` 等）并保留 `deflated/settle/low/hold` 等兼容别名；`client/assets/live2d/live2d.html` 为 `focus` 补齐 `motionGroups` 映射。
- **客户端消费**：Flutter `presentation_state.dart` 扩展白名单与别名、解析可选 `state`，未知/注入值仍拒绝；`holdMs/returnMode` 沿用现有恢复定时器并取消陈旧定时器。`voiceSpeed` 解析后夹紧到 `[0.9, 1.1]`：Web 整段音频播放设置 `playbackRate` + `preservesPitch=true`；原生与 PCM 流式路径显式保持 1.0 不改变音高（Breeze 未提供风格/语速参数，`voiceStyle/voiceEnergy` 仅随 Trace/语义约束使用，不伪造供应商能力）。WS 消息、去重、打断与播放回执语义不变。
- **Trace、导播台与评测**：`Decision.affectTransition`（before/after/增量/触发类别/是否衰减/耗时）随现有 JSONB 持久化，旧 Trace 缺字段兼容；导播台 Trace 详情增加只读「情绪与策略」摘要（脱敏、不展示用户原话/记忆正文/向量/密钥）。评测新增考点与用例：`character.affect-transition`（进球→VAR→取消）、`character.stage-consistency`（阶段表达/分歧 reserve/修复收敛/调侃权限）、`presentation.embodiment-consistency`（状态机/动作词表/语音与恢复）；eval 支持 `stage` 关系阶段准备夹具、`cancel` 取消进球步骤以及 `affect`/`presentation` 断言。

## 核心可信链改造方案

已确认的鉴权、比赛事实、隐私生命周期和导播幂等改造方案见：

- [核心可信链改造方案](docs/security-facts-privacy-idempotency-plan.md)
- [直播延迟下的事实协调方案](docs/live-latency-fact-coordination-solution.md)

直播延迟事实协调默认开启。用户先看到现场时，球球会立即回应但不会把用户说法写进公共比分；导播台或外部数据源确认、撤销事实后，服务端只向对应用户补充确认或纠正，并在断线重连后继续未完成的跟进。可通过 `PENDING_OBSERVATION_COORDINATION=false` 暂停新增观察与异步跟进。

公共比分、公共事件、客户端 WebSocket 初始快照和球球比赛上下文默认使用事实账本重放结果。紧急回退时可设置 `FACT_LEDGER_PUBLIC_READS=false` 恢复旧公共投影；影子差异审计仍会保留。

## License

MIT
