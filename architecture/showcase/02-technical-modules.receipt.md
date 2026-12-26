# 02 技术模块与依赖 · 验收记录

```text
diagram_type: architecture
output: E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.html
specification: E:/Documents/球球/qiuqiu-master/architecture/archify/02-technical-modules.json
specification_sha256: 07bb5f4774962c6470b369917237f7058a3431d595a7ac74fbcc8ff9b2ce7a64
specification_bytes: 15630
artifact_sha256: 03a45ab881a630f78740e02ff3d9cb983309abd4db6b78592067212dac051516
artifact_bytes: 733558
validation: 9/9 showcase, 0 errors, 0 warnings
browser_evidence: passed
visual_review: passed
correction_rounds: 0
```

本记录绑定 2026-10-15 新编号版的最终文件。correction_rounds 仅统计本轮编号整改，前序语义与布局修正保留在历史归档。本轮仅修改编号、标题和跨图引用，未改业务语义、拓扑、源码引用或布局数值，未重新运行业务测试；下文测试与修复内容为前序源码核查证据。

## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

## 源码基线与职责

核查源码目录 E:/Documents/球球/qiuqiu-master，master 提交 435659041130602fab09a4a23ac6c9be110d5550。
本图合并历史技术分层图与技术模块图的职责，包含 12 个节点、18 条主要依赖、5 段导读及 34 个源码引用。引用路径与行号检查通过，更新候选另经独立只读源码复核，未发现必须修改的事实错误。
本图只回答职责和依赖；节点按领域职责连同 server 装配归组，不等同于单个 Go 包、单个数据库或独立进程。箭头由调用方指向依赖方，不表达统一执行顺序。语音时序、决策分支、投递状态和部署副本各归专题。本次统一图集编号、文件名及跨图引用，原交付资料已归档。

## 关键语义复核

- Flutter 的身份/用户数据 HTTP API 与直连 watchConnection 的 WebSocket 分别画边；会话调用身份与删除屏障，运营 API 调用权限及幂等审计。删除回调反向关闭连接的动作留在治理导读，避免把两个方向混为一条鉴权边。
- 会话依赖 conversation 的调度和投递、ws、ASR/TTS，直接查询提醒、登记送达及订阅恢复通知，也读取记忆偏好和引用。turnSidecar 文本结束判定、ambient 环境观察、userAffect 语音情绪为选配旁路，不能作为比赛事实来源。具体模型现状与迁移留给 04/11。
- 赛事域拥有 datasource、matchstate、observation、时钟、事实账本及 Outbox；智能体只读公开比赛事实。运营写入与受控恢复有实现，不能继续归为规划；观察装配存在开关。本图不展开事实资格或发布重试状态。
- 运营对知识库有策展读写依赖；directordraft 使用 ASR 与 LLM 提取待确认事件草稿，不是直接发布事实。知识库有数据库时读 PostgreSQL，YAML 作种子；无数据库直读 YAML 为开发形态。生产配置要求 PostgreSQL、KnowledgeDir 与 DeletionRegistryDir。
- memory 拥有长期记忆、反思、画像、召回、引用及未完话题台账；proactive 管提醒与订阅展开，companion 执行话题恢复。会话提醒与智能体业务写入各有依赖，不把所有主动供给统称为智能体规划。
- 手记的公开比赛事实与画像素材由 server/journal_service 装配读取；journal 包本身不反向依赖 memory。主图保留画像与 Store 边，公开事实来源在节点及导读中说明。反思恢复由 server/reflection_recovery 从 Interaction 重建素材并核验公开事实，作为装配职责说明，不虚构 memory 包导入 matchstate。
- 召回的 Memobase 腿按适配器配置启用；内容精确与向量腿一起受 vectorEnabled（vectorStore 与 embedder 均配置）控制。嵌入故障时向量腿可弃权，内容检索不依赖本次嵌入成功；不能写成内容腿默认常开。
- 存储节点归组各领域 Store 与外部记忆适配，不表示所有数据只用同一 Store。主 Redis 在 Compose 和 Go 配置中存在，但当前 Go 代码未发现业务消费者；Go 经 HTTP 使用 Memobase，其专用 Redis 有缓存、队列、锁及删除清理消费。未画网关直连 Redis 的会话协调。
- 运营分别查询 Trace、Interaction、Delivery 账本；ClientHealth 是进程内环形缓冲，OpsStream 是有界元数据旁路。runtimehealth 提供 /health 和 /ready，Grafana 同源反代选配。/mcp 使用运营鉴权，仅向外提供只读事实与赛程工具，不能混同为三类账本的总查询入口或智能体调用外部 MCP。
- 用户数据 API 涉及画像、话题、共同瞬间与手记；权限、删除屏障及各领域持久化是横切职责，使用节点与导读说明，不重复绘制 03/06/07 的完整流程。

补充源码依据：
[语音草稿装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:204)、
[提醒送达](E:/Documents/球球/qiuqiu-master/backend/cmd/server/watchconnection.go:455)、
[知识策展](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:769)、
[反思恢复装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/reflection_recovery.go:37)、
[健康探针与用户数据 API](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:701)、
[内容与向量召回](E:/Documents/球球/qiuqiu-master/backend/internal/memory/queue.go:535)、
[生产配置要求](E:/Documents/球球/qiuqiu-master/backend/internal/config/config.go:257)。

## 人味运行时修订

前序修订将陪伴节点明确命名为“陪伴智能体与人味内核”，保留 `companion · relationship · router` 的代码归属；源码标记指向 `main.go:521` 的实际 Director 装配。导读区分 `relationship` 的人味状态与关系记忆、`memory` 的反思与画像、`proactive` 的提醒订阅及 `companion` 的话题恢复职责。

第一卡片说明 `relationship` 管人味运行时，决策细节下钻 01。持续关系、情绪衰减及反馈规则只在 01 展开，本图没有重复流程，也没有新增独立运行时服务。完整动态表演编排的未实现部分归 11 演进附录。

源码：[人味内核装配](E:/Documents/球球/qiuqiu-master/backend/cmd/server/main.go:521)、[Director](E:/Documents/球球/qiuqiu-master/backend/internal/relationship/director.go:23)。

## 本次浏览器证据

独立机器证据：[delivery](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.delivery.json) · [validation](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.validation.json) · [visual-check](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.visual-check.json)。自动检查采用 READ / Still，最新 visual-check 对同一 HTML 的四尺寸检查及四截图采集均通过。

| 视口 | 主题 | 页面尺寸 | 容纳检查 |
| --- | --- | --- | --- |
| 1440×900 | light | 1440×900 | 通过 |
| 1600×1000 | light | 1600×1000 | 通过 |
| 1920×1080 | light | 1920×1080 | 通过 |
| 2048×1320 | light | 2048×1320 | 通过 |

## 本次实际截图审阅

审阅者：atlas_visual_review（可读取图像的代理）；审阅对象：以下四张实际 PNG，绑定 HTML SHA-256 `03a45ab881a630f78740e02ff3d9cb983309abd4db6b78592067212dac051516`，733558 bytes。

- [1440×900 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.visual-check.1440x900.light.png)
- [1440×900 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.visual-check.1440x900.dark.png)
- [2048×1320 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.visual-check.2048x1320.light.png)
- [2048×1320 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.visual-check.2048x1320.dark.png)

本轮编号整理后的四张截图均已实际审阅通过，无须图形修正。 新编号、图内下钻引用、节点、连线标签、箭头终点、分组边界、图例和底部卡片无可见遮挡或裁切；浅深色和最大桌面尺寸均已检查。顶部专题导览在较窄桌面使用横向访问，不影响主画布与卡片。

自动 visual-check 的 `visualReview: pending` 保持原样；`visual_review: passed` 是上述实际截图审阅的独立结论。未在本次单独测试搜索、聚焦、演示或导出交互。图集入口 index.html 仅完成静态目录与链接核验，未列入这张图的浏览器或视觉通过声明。
