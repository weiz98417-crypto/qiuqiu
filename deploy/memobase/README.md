# Memobase（记忆综合服务）

ADR-0006 的分工：本地 Interaction Ledger 保持 append-only、可重放，是事实源；Memobase 只承载**可变的综合记忆**（用户画像、事件摘要）。适配器代码在 `backend/internal/memory`，只用 Go 标准库镜像官方 Go SDK 的 HTTP 调用（不给 `go.mod` 加依赖）。

## 服务拓扑（docker-compose.yml）

| 服务 | 镜像 | 说明 |
| --- | --- | --- |
| `memobase` | `qiuqiu-memobase:0.0.42-erasure-v1` | 固定上游 digest 加本仓库删除屏障；构建入口 `deploy/memobase/Dockerfile`，容器内 8000，宿主机映射 `8019:8000` |
| `memobase-postgres` | `pgvector/pgvector:pg16` | Memobase 专用，卷 `memobase_postgres_data`，**不与球球的 pg 共用**；关闭嵌入时上游仍创建 vector 列 |
| `memobase-redis` | `redis:7-alpine` | Memobase 专用，仅 compose 内网可达 |

## 环境变量

### 球球 backend（适配器客户端）

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `MEMOBASE_URL` | `http://localhost:8019`（compose 内 `http://memobase:8000`） | Memobase API 地址，客户端拼接 `/api/v1` |
| `MEMOBASE_TOKEN` | 空 | 访问令牌（即服务端 `ACCESS_TOKEN`）；**为空 = 记忆层停用**，观察入队直接跳过、检索回退 `conversation.read_recent`，对用户不可见 |
| `MEMOBASE_EXTRACTION_TIMEOUT_MS` | `10000` | Memobase HTTP 超时（含 flush 的 LLM 提取等待） |

### memobase 服务端

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `ACCESS_TOKEN` | `secret` | 客户端用 `Authorization: Bearer <MEMOBASE_TOKEN>` 认证，生产必须改掉 |
| `MEMOBASE_LLM_API_KEY` | —（必填） | 提取 LLM 的 key，复用后端 `MIMO_API_KEY` |
| `MEMOBASE_LLM_BASE_URL` | `https://api.xiaomimimo.com/v1` | 提取 LLM 的 OpenAI 兼容地址，复用 `MIMO_BASE_URL` |
| `MEMOBASE_BEST_LLM_MODEL` | `mimo-v2.5-pro` | 提取模型，复用 `MIMO_MODEL` |
| `MEMOBASE_ENABLE_EVENT_EMBEDDING` | `false` | v1 关闭事件向量依赖（config.yaml 中同样为 false） |
| `MEMOBASE_POSTGRES_PASSWORD` | `memobase` | 专用 Postgres 密码（服务端与数据库容器共用） |
| `PROJECT_ID` | `qiuqiu` | Memobase 项目标识 |
| `QIUQIU_PRIVACY_DRAIN_TIMEOUT` | `75` | 删除排空秒数，Compose 从 `MEMOBASE_PRIVACY_DRAIN_TIMEOUT_SECONDS` 读取；超时保留墓碑并返回失败 |

`MEMOBASE_*` 前缀是 Memobase 官方的 env 覆盖约定（任意 config.yaml 键均可覆盖）。

## 行为要点

- **写入异步**：回合只写 Ledger；Moment 进 `backend/internal/memory` 的有界队列，后台插入 ChatBlob 并 flush（LLM 提取发生在服务端），重试指数退避，失败落本地 `memory_backlog` 表，恢复后回放。
- **重要性**：入队时由确定性启发式打分（`heuristic.go`），审计表 `memory_extraction_audit` 记录每次提取决策的 reason code；Memobase 综合只细化画像，不改写入分数。
- **降级**：连接失败/5xx ⇒ 适配器进入 degraded，`Recall` 返回空，agent 回退 `read_recent`；成功调用自动恢复。`MEMOBASE_TOKEN` 为空时整个记忆层静默停用。
- **反思节拍**：`cmd/server/main.go` 的 `runReflectionBeat`（赛后 + 空闲 ticker）触发 flush + 画像刷新，审计写 `memory_reflection_audit`，洞察引用账本序号。

## 用户画像（C3 球球懂我）

画像 = Memobase profile（可变综合层）+ 本地覆盖层（`portrait_overlays` 表，migrations/041）。综合方向由 config.yaml 的 `event_theme_requirement` 加各槽位 description 驱动（basic_info / preferences / interaction_patterns 三个 topic，共 16 个槽位），输出保持中文。

| 接口 | 说明 |
| --- | --- |
| `GET /api/me/portrait` | 读合并后的画像（会话 Bearer 认证，与 `/api/me/privacy` 同一传输模式；画像按账号组织、与单场比赛无关，因此不走 WS） |
| `PATCH /api/me/portrait` | 用户改写一个槽位 `{topic, subTopic, content, entryId?}`；先写本地覆盖层，再 best-effort 转发 Memobase `PUT /users/profile/{id}/{profileID}` |
| `DELETE /api/me/portrait` | 忘掉一个槽位 `{topic, subTopic, entryId?}` 或整个画像（空 body `{}`）；本地写删除墓碑，再 best-effort 转发 Memobase `DELETE` |

关键行为：

- **删除即时生效**：墓碑落在本地表，`memory.Queue` 组装画像时先应用墓碑（提示词注入与页面读同一入口）——下一轮对话的实现层上下文立即退回「无」，不依赖 Memobase 可达性，也不受其 profile 缓存（`cache_user_profiles_ttl`）与重新提取（旧 blob 把已删事实复活）的影响。
- **编辑分层**：本地覆盖层是对外可见的权威（含用户新建的槽位）；Memobase 只在槽位 id 已知时同步，失败仅记日志，下一轮看到的仍是用户编辑后的内容。
- **隐私生命周期**：覆盖层的读写全部过 `privacy.CheckDeletion`；全账号删除（`/api/me/data`）会同时清掉该用户的画像覆盖行。
- **画像纪律**：画像块以「不得据此新增赛况事实」进入实现层提示词，ForbiddenClaims 纪律不变；画像只影响语气与自然带过，绝不参与赛况断言。

## 本地验证

```bash
docker compose build memobase
docker compose up -d memobase-postgres memobase-redis memobase
curl -H "Authorization: Bearer $MEMOBASE_TOKEN" http://localhost:8019/api/v1/healthcheck
```

## 固定版本与完整删除

上游固定为 `ghcr.io/memodb-io/memobase@sha256:1647d7c706434273f9b5738cadec767ff9b90af0010156198740a191a1e0262f`
（0.0.42，revision `358c16bbc6d687937d79bc2f984a11c3be8da901`）。构建时校验 55 个相关源文件的 SHA-256；升级上游需重新审查和真实验收。
不可混跑未补丁的实例：旧实例绕过应用屏障仍会处理缓存内容。

删除先提交只含 UUID、状态和时间的持久墓碑，阻止旧 UUID 创建、读写和新模型调用；
等待跨进程在途任务结束后清理七张用户表和 Redis 工作/画像缓存。
球球删除参与者除了 `GET users` 的 404，还必须读取 `GET /api/v1/privacy/users/{uuid}`，
确认 `qiuqiu.memobase-erasure.v1`、持久屏障、无在途任务、数据库与 Redis 均为零。
超时、存储故障、未补丁服务或缺失证据都保持失败并重试。

数据库连接失锁也不能作为任务结束的证明：持久操作 claim 在协程退出后才移除。
执行进程崩溃或恢复旧备份留下 claim 时，需要独立证明对应 runtime 停止，再受控回收并重试；
详见 [屏障与恢复合同](PRIVACY.md)。回收旗标是操作者确认，命令不会自行判断容器是否停止。
backend 为全账号删除使用独立 90 秒 HTTP 超时，不复用交互提取的 10 秒预算。

画像单槽位删除仍按本地覆盖层合同执行；上述协议针对全账号硬删除。
协议证明受控 Memobase 在线状态，不能代替外部 LLM 供应商日志删除和备份副本淘汰。
删除前备份必须隔离恢复，按 [部署恢复步骤](../README.md) 重放独立登记；含用户数据的副本最多保留 30 天。
