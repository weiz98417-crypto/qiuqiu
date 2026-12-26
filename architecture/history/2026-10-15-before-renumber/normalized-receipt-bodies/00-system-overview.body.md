## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

## 核查版本

仓库：E:/Documents/球球/qiuqiu-master，master。
提交：435659041130602fab09a4a23ac6c9be110d5550。
提交时间：2026-10-14 14:30:40 +0800。
前序源码核查记录包含 36 个源码引用，并通过当时的仓库路径及行号检查；本次统一图集编号、文件名及跨图引用，原交付资料已归档。

## Redis 纠正

此前“项目未使用 Redis”的说法错误：遗漏了独立 Memobase 服务的真实存储依赖。

- 主 redis：Compose 注入 REDIS_ADDR、声明 backend 启动依赖并定义服务；这版 Go 源码只找到配置字段和 getter，未找到业务消费。不能据此宣称整个项目不使用 Redis。依据 docker-compose.yml:27、66、94；backend/internal/config/config.go:28、128、175。
- memobase-redis：Compose 为 Memobase 指定独立 REDIS_URL，与主 Redis 隔离；真实用于画像缓存、用户缓冲工作队列与用户锁。依据 docker-compose.yml:109、133、153；deploy/memobase/privacy.py:293。
- Go 通过 HTTP 调用 Memobase；完整删除还要求在线核验专用 PostgreSQL、Redis 和在途工作。依据 backend/cmd/server/main.go:288、580、625；deploy/memobase/privacy.py:340、357；backend/internal/memory/memobase_delete.go:61。
- 总览现有独立 Memobase 节点，显式标注专用 PostgreSQL / Redis；主 Redis 的配置与消费状态写入运行边界卡片。

## 其他关键纠正

- 保留仍被 main.go:521 装配的 Director，区分关系状态与长期记忆。
- 用户入口、赛事来源、运营写入口分权；用户未核实主张进入 Observation，不能由 Agent 改写比赛事实。
- 用户先调度后规划；赛事由连接事件泵门控、规划后调度；到期提醒通过 Scheduler 直接投递，绕过 Agent。依据 user_turn_execution.go:94；watchconnection.go:481、742、778。
- Agent 的确定性、Router、Realizer 分支不是每轮必经管线；图标为可选 LLM，并用导读说明。
- 使用真实 TurnPlan；交付先文字与表现，再整段 TTS。回执分写 Delivery / Interaction 并反馈关系，Trace 本体不被直接重写。
- 恢复限于符合条件的关键文字，不能解释为完整赛事或旧音频回放。
- 当前代码的 Native 可选 EOU 为 LiveKit v0.4.1-intl 文本模型，约 396MB；Web 未接远程 EOU。Smart Turn v3.2 音频 8MB 仍待真实中文评测及影子运行。未验证本机模型是否已启用。
- 总览只选画关键关系；Memobase 专用数据库不属于球球主 PostgreSQL。各域存储与细节由节点来源和导读说明。
