# 球球 (QiuQiu) — AI 足球陪看数字球友

球球是一个具备 Live2D 虚拟形象、全双工实时语音交互、足球百科 RAG 与长期情感记忆的 AI 足球陪看数字球友。她既可以在比赛进行时跟着赛况节奏实时陪看、接话与复盘，也能在没有比赛的日常时段通过「找球球聊球」虚拟客厅随时聊战术、查规则、聊球队历史与最新转会动态。

---

## 核心能力

### 实时语音与 Live2D 表演
- **流式语音合成与词级口型驱动**：默认采用 BreezeBlue `breeze-tts-2`（音色 `voc_d7fhsuhdaptx`）的 HTTP `/stream/with-timestamps` 流式输出（24kHz PCM16 + 原生 `word_timestamps`），支持首句抢跑切分与副语言分流（字幕剥离 `[笑]`/`[叹气]` 并补全表情提示，TTS 原样保留声学标签），同时保留 MiMo TTS 手动备选与自托管本地 TTS 供给开关。
- **精细中文口型同步**：基于 Live2D Cubism 5，客户端内置 `lipsync-text.js` + `pinyin-pro` 中文音素口型驱动（由原生 `word_timestamps` 精准对齐），向下兼容 `wLipSync` 与音量包络兜底。
- **自适应防误打断与语义判停**：播报期间对 `< 400ms` 的纯附和词（「嗯嗯」「对呀」「哈哈」等）执行过滤不中断播报，真实插话与手动打断立即止损；支持客户端端侧轮次检测与服务端语义判停兜底。
- **话痨档位控制**：支持安静（`quiet`）、正常（`normal`）、活泼（`lively`）三档主动互动频率，覆盖主回合发言与微反应通道。

### 足球知识与实时信息
- **足球百科混合检索（RAG）**：在保留既有 121 条高置信策展知识库优先采信的基础上，接入 676 篇已核验中文足球语料（3,944 个切片，覆盖规则、战术、历史名局、俱乐部与球星）与 229 个足球实体别名表，基于 PostgreSQL 16 + `pgvector` 构建中文 2-gram 全文检索 + `Qwen/Qwen3-Embedding-0.6B`（1024 维）双路 RRF 召回 + `Qwen/Qwen3-Reranker-0.6B` 精排；184 题静态评测集实测 `hit@4 = 99.46%`、`MRR = 0.8619`。
- **外部信息与防剧透守卫**：支持 `football-data.org` / `TheSportsDB` 跨场次积分榜、赛程与近期赛果查询，支持 BBC / Sky Sports / Guardian 足球 RSS 新闻 72 小时自动摘要窗口，并支持可热开关的 MiMo 原生联网搜索兜底；赛中进行中自动隔离当前场次剧透。
- **提示注入防线与输出清洗**：全部检索文本与外部工具结果统一以随机 `nonce` Spotlighting 边界包裹，模型输出统一过滤潜在 `<tool_call>` 泄漏标签。

### 长期关系、情感记忆与日常客厅
- **统一运行时人格与记忆组装**：运营台可在线分片编辑、版本发布与一键回滚球球人格规范，发布后即时刷新静态系统前缀（KV-Cache 友好）。
- **T0–T4 情感温度衰减与 Sleep-time 整合**：按记忆类型（情感/情景 14 天、语义 30 天、程序性 90 天）执行惰性半衰期衰减与沉底，用户显式主队/偏好/雷区豁免衰减，再次提及时自动复活；主动发言严格屏蔽 T0 与 T4 私密记忆；后台定期执行低峰去重与沉底整合。
- **足球迷生活池**：内置 84 条贴合球球人设的足球迷日常素材，严格遵循赛中禁发、单用户 7 天冷却与 65 字预算上限。
- **日常聊球客厅（`lounge`）**：作为独立虚拟房态与比赛目录完全隔离，支持无比赛时段随时进入，不触发赛中播报事件，也不生成比赛赛后手记。
- **隐私删除与写屏障**：所有新增记忆与冷却表均已注册隐私删库参与者并在写路径加装用户删除屏障，删除账号后零残留。

### 赛事可信链与运营管理台（`/console/`）
- **可信赛事事实与延迟协调**：基于事件账本重放驱动公共比分与赛况，支持导播台实时编排、事实确认/撤销/纠偏与直播延迟下的待确认观察协调。
- **全功能 React 运营台**：提供运营概览（含语音供给主备切换与 Breeze 计费统计）、赛事导播台、实时观测流、足球百科管理（文档增删改、检索测试、RSS 源与联网开关）、人格与生活池版本管理、知识策展、引用审计（主动记忆引用 + 足球百科引用）、检索评测看板、未完话题、用户画像与故障恢复，所有写操作均执行实名运营归属与幂等审计。

---

## 技术架构

```
┌───────────────────────────┐   HTTP / WebSocket   ┌──────────────────────────────────────────┐
│  Flutter Client (Web/App) │ ◄──────────────────► │             Go Backend (1.25+)           │
│  ├─ Live2D Cubism 5       │  PCM / WAV +         │  ├─ Companion Agent + RuntimeContext     │
│  ├─ lipsync-text.js       │  wordTimestamps +    │  ├─ Curated KB + 676-Doc Encyclopedia RAG│
│  ├─ VAD / Barge-in / ASR  │  Event Stream        │  ├─ Live Football Query + RSS + WebSearch│
│  └─ Match Room & Lounge   │                      │  ├─ ResponseDelivery (Breeze/MiMo/Local) │
└───────────────────────────┘                      │  └─ Console / Match / Privacy / MCP API  │
                                                   └───────┬───────────────┬────────────┬─────┘
┌───────────────────────────┐   HTTP / JWT                 │               │            │
│  React Console (/console) │ ◄────────────────────┘       ▼               ▼            ▼
│  Director / Encyclopedia /│                      ┌──────────────┐ ┌───────────┐ ┌──────────┐
│  Persona / Evals / Audit  │                      │ PostgreSQL16 │ │  Redis 7  │ │ Memobase │
└───────────────────────────┘                      │  (pgvector)  │ │           │ │ (Memory) │
                                                   └──────────────┘ └───────────┘ └──────────┘
```

### 默认模型与服务栈

| 能力 | 默认实现 | 备选 / 降级 |
|---|---|---|
| 主对话 LLM | MiMo `mimo-v2.6-pro-ultraspeed` | `mimo-v2.6-flash` |
| 路由 / 判停 / 新闻摘要 / 记忆抽取 | MiMo `mimo-v2.6-flash` | 规则兜底 |
| 语音识别（ASR） | MiMo `mimo-v2.5-asr` | — |
| 语音合成（TTS） | BreezeBlue `breeze-tts-2`（`voc_d7fhsuhdaptx`） | 运营台手动切 MiMo TTS / 本地 Fun-CosyVoice3 |
| 百科向量嵌入与精排 | SiliconFlow `Qwen/Qwen3-Embedding-0.6B` + `Qwen/Qwen3-Reranker-0.6B` | 兼容本地 Ollama；精排超时自动降级 RRF |
| 足球数据与资讯 | `football-data.org` + `TheSportsDB` + BBC/Sky/Guardian RSS | MiMo 原生 `web_search`（非赛中） |

---

## 目录结构

```
qiuqiu/
├── backend/                          # Go 1.25+ 后端服务
│   ├── cmd/
│   │   ├── server/                   # 主服务入口（WS / Match / Console / Persona / Encyclopedia）
│   │   ├── ingest-encyclopedia/      # 676 篇足球百科增量切片、嵌入与实体导入工具
│   │   ├── eval-encyclopedia/        # 足球百科检索 hit@4 / MRR 与防注入评测工具
│   │   ├── evals/                    # 陪伴对话与边界行为评测运行器
│   │   ├── privacyctl/               # 用户隐私删除与远端排空命令行工具
│   │   └── latency-test/             # 语音链路延迟测试工具
│   ├── internal/
│   │   ├── companion/                # 核心陪伴 Agent、RuntimeContextProvider、百科桥接、语言实现
│   │   ├── encyclopedia/             # 混合检索、切片、Spotlighting、精排与 RSS 抓取
│   │   ├── datasource/               # 赛事源管理、football-data / TheSportsDB 实时查询与防剧透
│   │   ├── conversation/             # 富媒体投递服务、调度器、主动门控与会话账本
│   │   ├── tts/                      # BreezeBlue 流式词级时间戳、MiMo、本地 TTS 与主备供给开关
│   │   ├── speech/                   # 语义判停与 400ms 附和防误打断过滤
│   │   ├── memory/                   # Memobase 适配、T0-T4 情感温度衰减、Sleep-time 整合与画像
│   │   ├── relationship/             # 关系状态机、表演映射与 84 条足球迷生活池
│   │   ├── matchstate/               # 赛事事实账本、时钟与 lounge 虚拟房态定义
│   │   ├── privacy/                  # 用户删除生命周期、参与者注册与事务写屏障
│   │   ├── knowledge/                # 121 条策展知识库
│   │   ├── journal/                  # 赛后球友手记与赛季记忆册
│   │   ├── interaction/              # 统一互动事件账本
│   │   ├── proactive/                # 赛前提醒与赛季订阅
│   │   ├── llm/                      # MiMo 文本生成、原生联网搜索与 <tool_call> 输出守卫
│   │   ├── router/                   # 意图路由（受 ADR-0009 字节锁保护）
│   │   └── asr/ auth/ consoleauth/ operatorauth/ operatorwrite/ mcpserve/ ...
│   └── migrations/                   # PostgreSQL 自动迁移脚本（至 068）
├── client/                           # Flutter 客户端（Web / Android / iOS）
│   ├── lib/
│   │   ├── screens/                  # 赛事目录（含日常聊球入口）、陪看主屏、画像、手记、设置
│   │   ├── services/                 # WS 会话控制器、VAD、音频播放、状态机
│   │   └── widgets/                  # Live2D 视图与 Web/Native 词级时间戳桥接
│   └── assets/live2d/                # Cubism 5 模型、live2d.html、lipsync-text.js 与 wLipSync
├── console/                          # React + Vite + Ant Design 运营管理台
│   └── src/
│       ├── pages/                    # Overview / DirectorLive / Encyclopedia / Persona / Evals /
│       │                             # CitationAudit / Knowledge / LiveMonitor / Threads / User /
│       │                             # Recovery / Observation / Operators
│       ├── components/               # TtsSupplyCard、ConsolePageShell 等共享组件
│       └── api/                      # 强类型 API 客户端与幂等写封装
├── evals/                            # 陪伴评测集、211 题足球知识评测集与语料上下文快照
├── scripts/                          # 迁移校验、端到端演示与评测脚本
├── tests/                            # Playwright E2E 与 Node 单元测试（含 lipsync-text 单测）
├── docs/                             # ADR 架构决策记录与专项设计文档
├── openspec/                         # 变更提案与任务归档
└── docker-compose.yml                # PostgreSQL(pgvector) + Redis + Memobase + 后端编排
```

---

## 快速开始

### 环境要求

- Go 1.25+
- Node.js 22+（用于构建 Console 与运行迁移/前端测试）
- Flutter 3.4+（仅修改或构建客户端时需要）
- Docker & Docker Compose（推荐，含 `pgvector/pgvector:pg16`、`redis:7-alpine` 与 Memobase）

### 1. 配置环境变量

```bash
cp .env.example .env
```

编辑 `.env`，填写基础必需项与按需增强项：

- **基础必需**：`APP_TOKEN`、`SESSION_SIGNING_KEY`（≥32 位）、`ALLOWED_ORIGINS`、`POSTGRES_PASSWORD`、`MIMO_API_KEY`、`MEMOBASE_POSTGRES_PASSWORD`、`QIUQIU_JWT_SECRET`（≥32 位）
- **流式语音与词级口型（推荐）**：`BREEZE_API_KEY`（默认使用 `breeze-tts-2` 与 `voc_d7fhsuhdaptx`）
- **足球百科向量检索与精排（推荐）**：`SILICONFLOW_API_KEY`（默认使用 `Qwen/Qwen3-Embedding-0.6B` 与 `Qwen/Qwen3-Reranker-0.6B`）
- **外部实时足球数据与自动新闻（可选）**：`FOOTBALL_DATA_TOKEN`、`THESPORTSDB_KEY`、`WEB_SEARCH_ENABLED=true`、`RSS_AUTO_FETCH_MINUTES=0`（默认手动抓取，设为正整数开启定时抓取）

### 2. Docker 一键启动

```bash
docker compose up -d --build
```

启动后访问：
- 用户端 Web：`http://localhost:8080/`
- 运营管理台：`http://localhost:8080/console/`
- 就绪探针：`http://localhost:8080/ready`

### 3. 导入足球百科语料（可选离线重导入）

如需从 Markdown 足球语料目录全量或增量导入至 PostgreSQL 百科库：

```bash
cd backend
go run ./cmd/ingest-encyclopedia \
  --kb-dir <足球语料目录> \
  --context-jsonl ../evals/snapshots/encyclopedia-context.jsonl \
  --entities-json ../evals/snapshots/football-entities.json
```

导入完成后可运行足球百科检索与防注入验收门禁：

```bash
cd backend
go run ./cmd/eval-encyclopedia --questions ../evals/football-kb-questions.jsonl
```

### 4. 本地源码开发

**后端服务**：
```bash
cd backend
go run ./cmd/server
```

**运营管理台（Console）**：
```bash
cd console
npm install
npm run dev       # 本地开发
npm run build     # 生成 console/dist 供 Go 后端同源托管
```

**Flutter 客户端**：
```bash
cd client
flutter pub get
flutter run --dart-define=QIUQIU_WS_URL=ws://127.0.0.1:8080/ws/match/lounge
```

---

## 运营管理台登录（ADR-0010）

1. **初始化导演账号**：可通过环境变量 `QIUQIU_BOOTSTRAP_OPERATOR=name:token` 引导首位导演，或由已有 `director` 在「运营员」页签新建账号（一次性返回机器通道个人令牌与人类通道临时密码）。
2. **浏览器登录**：访问 `/console/` 使用用户名 + 密码登录，首登强制修改为 ≥10 位新密码；服务端签发 15 分钟 HS256 访问令牌与 30 天单次轮换刷新令牌。
3. **双角色权限**：`director` 拥有读写与发布权限，`auditor` 为全站只读；全部写操作均走 `Idempotency-Key` 幂等保护并写入 `operator_audit`。

---

## 测试与校验

```bash
# 后端全量单测与集成测试
cd backend && go test -timeout 30s ./...

# 迁移序号与嘴型驱动单测
node scripts/lint-migrations.mjs
node --test tests/unit/lipsync-text.test.mjs tests/unit/lint-migrations.test.mjs

# 运营台类型检查、生产构建与 Vitest 单测
cd console && npm run build && npx vitest run --testTimeout=15000
```

---

## 核心架构与可信链文档

- [核心可信链改造方案](docs/security-facts-privacy-idempotency-plan.md)
- [直播延迟下的事实协调方案](docs/live-latency-fact-coordination-solution.md)
- 架构决策记录索引见 [docs/adr/](docs/adr/)

## License

MIT
