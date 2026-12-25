# 固定版本的用户删除屏障

此补丁只支持 Dockerfile 中的 Memobase 0.0.42 digest。构建时校验 55 个相关源码文件的 SHA-256；上游版本或代码改变时构建失败，必须重新审查和真实验收。所有共享同一数据存储的 provider 实例均须使用本镜像，禁止混跑未补丁实例。模型模式仅支持 `openai`，关闭 SDK 隐式重试；`doubao_cache` 的远端上下文缓存没有本协议所需的删除接口，因此启动拒绝。

## 执行与完成证据

用户 API、用户控制器、后台 buffer 处理函数均从首次读数据至协程退出持有该 UUID 的 PostgreSQL shared advisory lock。嵌套的同一 asyncio Task 复用 lease；继承 ContextVar 的独立子 Task 必须取得自己的 lease。每个 LLM/embedding 调用前后检查持久墓碑；删除开始后的流水线停止追加处理，已发送的调用等待终止。UUID 的创建在随机 ID 确定后取得同一屏障。

长期 lease 使用独立的有界连接池（每进程最多 20 个、无 overflow、获取超时 5 秒），避免等待模型的 lease 占满 ORM pool 并使自身数据库操作或删除饥饿；预算耗尽时拒绝新执行，返回 503。

`DELETE /api/v1/users/{uuid}` 只允许 root token。它先提交 `qiuqiu_privacy_tombstones` 的 `pending` 墓碑，再等待该 UUID 的 exclusive advisory lock。取得排他执行权后核验无操作 claim，删除七张用户表并清理所有项目中该 UUID 的画像 cache、后台 queue 和 lock。只有再次核验数据库、Redis、在途 claim 均为零，才持久化 `completed`。不存在的 UUID 和重复删除也是这个路径。等待超出 `QIUQIU_PRIVACY_DRAIN_TIMEOUT`（默认 75 秒）或任一存储故障返回 503；墓碑继续阻止旧 UUID 读写和创建。

墓碑只长期保留随机 UUID、状态与删除时间。SQL trigger 同时检查新旧 owner UUID，阻止直接写入以及把已删内容换 owner 复活。provider API 的 `GET users` 保留 404 语义，其他旧用户数据 API 返回 410。

root 认证的 `GET /api/v1/privacy/users/{uuid}` 每次重新查询数据库、Redis和执行排他权，响应 `data` 包含：

```json
{"contract":"qiuqiu.memobase-erasure.v1","user_id":"UUID","state":"completed","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":0}
```

以上全部字段同时符合才构成在线完成证据。墓碑曾经 completed、但 Redis 或 DB 恢复了旧数据时，响应会变为 pending 并显示残留；不能靠旧 receipt 放行。

## 崩溃与隔离恢复

advisory lock 因 DB 断连释放时，旧 provider 可能仍存活并持有模型请求。为避免虚假完成，每个独立操作另有 `qiuqiu_privacy_operations` 持久 claim：随机 token、旧 UUID、随机 runtime owner UUID、开始时间。后台监测 lease 断连会取消所属协程；仅在协程退出的 finally 中删除 claim。任何无法证明已结束的 claim 都使删除保持 pending。不能以 claim 年龄或 `pg_stat_activity` 中已无 PID 为依据自动移除。

正常取消、重复删除、删除请求所在 replica 重启后可直接重试。执行用户工作的 runtime 本身被杀，或恢复备份包含旧 claim 时，必须先隔离 provider，再依据容器/进程管理系统证明对应旧 runtime 已彻底停止。root 可由 `GET /api/v1/privacy/runtime` 的 `data.owner_id` 记录 runtime ID；claim 的 `owner_id` 同为这个 UUID。只有证明全部该 owner 的执行实例停止后，才允许在健康 provider 的容器中执行：

```bash
/app/.venv/bin/python -m memobase_server.privacy reclaim --owner OLD_RUNTIME_UUID --confirmed-runtime-stopped
```

此命令要求显式确认并仅移除该 owner 的 transient claim；它不会自行检测容器、不会删除墓碑，也不会完成删除。CLI 是一个新进程，自己的随机 runtime UUID 无法判断服务 runtime 是否仍在运行；`--confirmed-runtime-stopped` 只表示操作者确认已有外部停止证据，并非自动验证。操作者须保留容器/进程停止证据与恢复审计，然后重放独立最新删除登记，重复 DELETE 并核验 attestation。不存在证据时维持隔离。运行中的 owner 不允许回收；误确认会破坏屏障，不能用该命令处理慢任务。数据库恢复也不得回滚独立删除登记。

## 边界与验证

本协议证明受控 provider 的在线任务、七张数据库用户表和三类真实 Redis 用户 key 已清理；不能抹除已向外部模型供应商发送的内容或供应商日志。必须另外核验供应商留存，以及备份、副本的 30 天淘汰策略。上游历史日志可能含内容和连接 URL，本构建对新日志去掉用户 context、错误 payload、SQL bind/stack details 和 HTTP query，并隐藏 DB/Redis 连接 URL；历史日志仍需独立治理。

`test_privacy.py` 回归 asyncio Task 的 lease 和 cleanup 边界。真实双 replica/PG/Redis/可延迟模型、删除中断、旧 UUID 拒绝、恢复重放闸门由 `scripts/evals/memobase-deletion-e2e.mjs` 运行，测试必须使用合成内容和隔离容器项目。
