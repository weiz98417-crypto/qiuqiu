# Memobase 删除与反思副作用合同核验

日期：2026-10-12。核验包含官方源码、本地 HTTP adapter 和固定真实镜像的隔离容器验收。

## 可固定的版本

官方 `v0.0.40` tag 对应 commit `f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94`。原 compose 的 `latest` 无法作为固定版本证据；当前改为从固定上游 digest 构建本仓库删除屏障，并校验 55 个相关源文件的 SHA-256。发布时保存实际构建镜像 ID/digest 与源码版本的对应证明。

本轮实际镜像为 `ghcr.io/memodb-io/memobase@sha256:1647d7c706434273f9b5738cadec767ff9b90af0010156198740a191a1e0262f`。
OCI label 指向版本 `0.0.42`、revision `358c16bbc6d687937d79bc2f984a11c3be8da901`。
真实删除和恢复证据见 [隔离验收报告](memobase-live-acceptance-20261012.md)。

## 官方源码证据

- [用户 API](https://github.com/memodb-io/memobase/blob/f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94/src/server/api/memobase_server/api_layer/user.py) 的删除入口委托 `controllers.user.delete_user`。
- [用户 controller](https://github.com/memodb-io/memobase/blob/f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94/src/server/api/memobase_server/controllers/user.py) 在事务内删除 User，提交后刷新画像缓存。不存在主体返回 NOT_FOUND。
- [数据库 model](https://github.com/memodb-io/memobase/blob/f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94/src/server/api/memobase_server/models/database.py) 的 User 关系和用户外键覆盖 general blobs、buffer zones、profiles、events、event gists、statuses，带 ORM delete-orphan/FK cascade。
- [响应合同](https://github.com/memodb-io/memobase/blob/f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94/src/server/api/memobase_server/models/response.py) 定义 `UUID = UUID4 | UUID5`。旧 adapter 的 `qiuqiu-usr_*` 会违反这个合同；现改为 DNS namespace 中 `qiuqiu:user:<opaque ID>` 的稳定 UUIDv5。此 UUID 只供 provider 关联使用，不是长期凭证墓碑。
- [后台 buffer controller](https://github.com/memodb-io/memobase/blob/f0ebb9796bded8b3a4bc2f4fcf68eabcb483df94/src/server/api/memobase_server/controllers/buffer_background.py) 使用用户 Redis lock 与队列，后台生成可能独立于调用方连接继续运行。`delete_user` 没有明确等待或撤销这些后台任务。

## adapter 的保证及限制

`Memobase.DeleteUser` 直接 DELETE `/api/v1/users/{remoteID}`，读取 `/api/v1/privacy/users/{remoteID}` 的实时完成证明，再 GET 确认 404；不会调用 `ensureUser`。严格要求合同版本、主体、completed、持久屏障及在途/数据库/Redis 明确零计数，缺字段或任一残留均失败。删除独立使用 90 秒 HTTP 预算并尊重调用方取消；成功后删除进程内映射 cache。

原版真实 `0.0.42` 镜像已复现 DELETE 返回时仍有用户队列、锁和一个在途 LLM 请求；释放延迟响应后仍继续处理。原版 DELETE+404 不能通过新合同。补丁以持久墓碑、跨进程排空和不可由失锁消除的 operation claim 提供受控在线证明；外部供应商日志、备份和全部副本仍需独立验证。

反思以固定素材集合、稳定 task ID、租约代次和持久 step checkpoint 执行。已确认步骤重试时不再发起；外部调用成功与本地 checkpoint 之间崩溃仍可能重复调用。官方 blob/flush 接口没有已核验的幂等请求键，因此这里只承诺至少一次尝试和本地幂等完成审计，不承诺 provider 严格一次副作用。

## 当前验证

内存 adapter 与真实 PostgreSQL 公共 seam 已验证发现、重启租约恢复、并发领取、固定素材完成及重复完成审计。
HTTP fixture 已验证删除无创建、完整字段校验、异常不误报及删除/交互预算分离。原版数据库与手工恢复通过，但 Redis 与在途生成失败的历史证据保留。
本仓库固定补丁、独立删除登记来源和 `privacyctl memobase-fenced` 隔离重放已实现；真实双实例、失锁/崩溃及 PG/Redis 恢复的最终证据见 [2026-10-13 验收记录](memobase-erasure-validation-20261013.md)。外部供应商日志、全部副本和 30 天淘汰按用户验收豁免记作完成，不新增实测证据。
