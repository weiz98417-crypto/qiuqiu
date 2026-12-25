# Memobase 真实容器删除与恢复验收

日期：2026-10-12。本报告保留**上游原版未通过完整硬删除闸门**的复现证据。网络已恢复到能够拉取镜像并执行真实容器测试；原版剩余阻塞是 provider 行为，不是构建网络。后续补丁与复验见 [2026-10-13 修复验收](memobase-erasure-validation-20261013.md)。

## 版本与复现

- Memobase：`ghcr.io/memodb-io/memobase@sha256:1647d7c706434273f9b5738cadec767ff9b90af0010156198740a191a1e0262f`，镜像标签版本 `0.0.42`，源码 revision `358c16bbc6d687937d79bc2f984a11c3be8da901`。
- PostgreSQL：`pgvector/pgvector:pg16`，本次镜像 ID/digest `sha256:1d533553fefe4f12e5d80c7b80622ba0c382abb5758856f52983d8789179f0fb`，服务器 `16.14`。
- Redis：`redis:7-alpine`，本次镜像 ID/digest `sha256:6ab0b6e7381779332f97b8ca76193e45b0756f38d4c0dcda72dbb3c32061ab99`，服务器 `7.4.9`。
- 原版复现命令：`node --check scripts/evals/memobase-deletion-e2e.mjs`，再运行 `node scripts/evals/memobase-deletion-e2e.mjs --baseline`。默认入口现在验证本仓库补丁。脚本返回非零表示闸门不通过，不应改成忽略失败。
- PostgreSQL 镜像可用 `QIUQIU_MEMOBASE_POSTGRES_IMAGE` 覆盖；每次实际镜像 ID、digest、版本均写入结果。镜像需要 pgvector，即使关闭 embeddings，provider 仍创建 vector 列。

脚本创建独立的 `qiuqiu-memobase-acceptance-*` 容器、网络及匿名存储，端口随机分配；不连接既有球球服务，不调用真实付费模型。LLM 是本机 OpenAI HTTP fixture，只处理合成私有标记。结果与日志保存在忽略目录 `artifacts/evals/memobase-deletion/`，包括 `result.json`、按项目保存的结果/日志及 `pre-deletion.dump`。完成后清理该次隔离资源，并记录清理失败。

## 已验证行为

真实 API 建立用户与画像，正常 flush 生成事件历史和 gist；状态 fixture 使用 SQL 设置，因为固定镜像没有公开创建状态的 API。随后通过真实后台 flush 形成一个在途 LLM 请求和第二批 Redis 排队工作。删除前 `users`、`user_profiles`、`general_blobs`、`buffer_zones`、`user_events`、`user_event_gists`、`user_statuses` 七表均有该用户数据。

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| 服务连接 PostgreSQL/Redis；用户/画像/正常历史写入 | 通过 | 健康检查与 API 响应；七表非空 |
| 删除后七表清零、画像缓存清除、GET 用户返回 404 | 通过 | DELETE `errno=0`；逐表直接查询，不以 404 单独推断清理 |
| 其他用户保留 | 通过 | 另一用户仍可读取，保留其合成字段 |
| 已删除主体不会由本次在途任务写回数据库 | 通过本场景 | 在途生成继续后，FK 拒绝写入；释放任务并重启后七表仍为 0 |
| DELETE 等待或取消在途生成 | **未通过** | fixture 尚持有 1 个 LLM 请求，DELETE 已返回成功 |
| DELETE 完成时清理 Redis 用户工作 | **未通过** | 真实生成的 `user_lock` 和 `user_buffer_queue` 均仍存在 |
| 删除后停止向模型发私有输入 | **未通过** | fixture 请求 trace 记录 DELETE 响应之后的新请求包含合成私有输入 |
| provider 能力边界：同旧远端 ID 可重建 | 信息性观察 | DELETE 后 POST `/api/v1/users` 指定相同 UUID 成功，随后 GET 成功；测试后再次删除；此项不单独否决本地墓碑合同 |

“fixture 返回私有标记”只表示本机 mock LLM 向 Memobase 回复，**没有测试或证明内容传给终端用户**。更直接的证据是 Memobase 在删除响应之后仍向 fixture 发新请求，且请求包含合成私有输入。旧远端 ID 重建只证明 provider 不保留删除屏障；如果所有外写遵守球球的本地持久墓碑，这个 provider 能力边界不单独构成合同违约。

## 恢复边界

删除前的 custom-format dump 恢复到另一数据库 `memobase_restore`，没有挂到可访问的 Memobase 服务。未重放时旧用户、画像和历史仍存在；手工 SQL 按旧用户 UUID 执行 DELETE 后七表清零。恢复数据库还检查另一用户行仍为 1；未逐字段验证其他数据内容不变。

这是**隔离数据库中的手工删除重放**，不是独立删除登记的自动 provider 恢复流程验收。没有证明 Redis 旧备份恢复、所有外部副本、模型供应商日志、30 天备份淘汰或线上恢复开放闸门已完成。已保存 dump 仅含合成数据，用于复现，不应解释为生产备份策略验证。

## 修复方向

原版不能构成球球 remote-memory 生命周期 participant 的完成证据。固定 provider 版本的删除屏障修复必须先阻止旧主体的新写入与新模型调用，取消或等待已接受任务，清理 profile/blob/buffer/history 和对应 Redis 工作，最后逐存储检查才能回报完成。屏障需要在多进程和重启之后仍有效；不能仅加进程内锁或以等待超时充当完成证据。

恢复工具必须消费独立、不可回退的删除登记，在隔离环境中对 provider 数据库、Redis 及派生副本重放，核对删除水位后才开放流量。上述改造与故障/并发回归通过前，当前 provider 的 DELETE 成功不能提升为阶段 0 全部验收通过。
