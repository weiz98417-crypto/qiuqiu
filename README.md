# 球球 (QiuQiu) — AI 足球陪看助手

球球是一个 AI 驱动的虚拟足球陪看助手，拥有 Live2D 虚拟形象，支持实时语音对话。她能陪你一起看球、聊球，像一个懂球的朋友一样互动。

## 功能特性

- **Live2D 虚拟角色** — 3D 渲染的二次元角色，带表情和动作系统
- **语音对话** — 支持 ASR 语音识别 + LLM 对话生成 + TTS 语音合成，端到端语音交互
- **足球陪看** — 实时比赛事件理解，自然的中文足球解说和闲聊
- **话痨调节** — 三档（quiet / normal / active）跨比赛持久化的对话频率控制，支持语音/文本控制命令
- **流式语音与口型** — BreezeBlue 分句流式 TTS（24kHz PCM16LE）经 WebSocket 分段下发，服务端生成确定性 20ms 口型时间线驱动 Live2D；失败自动文字兜底
- **渐进文本修订** — realizer 流式生成逐句校验，`qiuqiu_reply` 以 `streaming/revision/final/fallback` 修订更新字幕
- **可观测与评测** — 结构化 JSON 日志与密钥脱敏、轻量 span 追踪（JSONL/OTLP JSON 导出）、`/health` 与 `/ready`、版本化 prompt bundle 与模型调用账本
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

## 核心可信链改造方案

已确认的鉴权、比赛事实、隐私生命周期和导播幂等改造方案见：

- [核心可信链改造方案](docs/security-facts-privacy-idempotency-plan.md)
- [直播延迟下的事实协调方案](docs/live-latency-fact-coordination-solution.md)

直播延迟事实协调默认开启。用户先看到现场时，球球会立即回应但不会把用户说法写进公共比分；导播台或外部数据源确认、撤销事实后，服务端只向对应用户补充确认或纠正，并在断线重连后继续未完成的跟进。可通过 `PENDING_OBSERVATION_COORDINATION=false` 暂停新增观察与异步跟进。

公共比分、公共事件、客户端 WebSocket 初始快照和球球比赛上下文默认使用事实账本重放结果。紧急回退时可设置 `FACT_LEDGER_PUBLIC_READS=false` 恢复旧公共投影；影子差异审计仍会保留。

## License

MIT
