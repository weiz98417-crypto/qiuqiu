# Memobase 删除屏障修复与复验

日期：2026-10-13。结论：**固定补丁的受控在线删除与隔离恢复通过，50/50 检查成功**。Docker 完整发布验收也通过。用户随后免除外部供应商日志、全部副本及 30 天淘汰验证，将阶段 0 验收接受并完成；本报告的实测范围仍限于受控在线清理与隔离恢复。

## 原因与修复

原版 0.0.42 的 DELETE 删除数据库并立即返回，不等待后台生成，也不清理 Redis 用户队列/锁。最终脚本固定原版镜像真实复现为 13/16 通过、3 项失败：在途模型仍运行、Redis 工作仍存在、返回后又发送私有输入。最终对照项目 `qiuqiu-memobase-acceptance-27071ceb`，cleanup.ok=true；此前 `9d7262e0` 与 `81f762f7` 历史报告和失败证据保留。

补丁从固定上游 digest 构建，校验 55 个源文件 SHA-256。每个用户 API、后台操作与模型调用遵守 PostgreSQL 持久墓碑及跨进程 advisory lease；独立 Task 不继承父 Task 的执行权。持久 operation claim 记录尚未结束的执行，数据库失锁本身不能作为排空证明。删除先建立屏障，等待任务结束，再清理七表与 Redis 画像/工作 key，并重新核验全零后持久化完成。

球球不能仅凭 DELETE 或 GET404 完成删除，必须读取 `qiuqiu.memobase-erasure.v1` 的实时 attestation，严格检查主体、状态、屏障及全部零计数。删除独立采用 90 秒 HTTP 预算，不受交互提取的 10 秒预算影响。曾经启用远端的独立登记保留不可降级配置来源；历史登记缺标记为 unknown，不能通过停用适配器或 `never-configured` 绕过清理。

恢复使用最新独立删除登记、隔离业务库及隔离 provider；对远端幂等 DELETE、复核本地和远端残留，并核验恢复期间水位未变。真实远端 PostgreSQL custom dump 和 Redis RDB 都恢复到隔离存储。遗留 operation claim 只有在 Docker/进程系统独立证明原 runtime 已停止后才允许受控回收；确认旗标不替操作者检查停止事实。

## 已执行与最终复验

- 第一轮补丁：`qiuqiu-memobase-acceptance-c1a606b1`，43/43 通过，临时资源清理成功。其后增加独立 lease pool、Redis 检查超时、失锁验证及来源保护，最终版本必须另行复验。
- 后端正式 Dockerfile 最终构建成功；完整发布验收 `qiuqiu-release-de53bf8d` 通过并清理。覆盖空库、匿名/正式身份、运营登录、真实 Chrome 管理台、知识 HTTP/WS、重启、旧 schema 升级和本地隔离恢复。本场景显式停用远端，由专用用例验收远端。
- 含真实 PostgreSQL 的 `go test ./... -count=1` 在最终版本全量通过；来源未知、共享登记跨实例启用和清理期间配置变化也通过回归。最终隔离 PG 容器 `qiuqiu-memobase-go-final-20261013` 已清理。
- Node 单元回归 30/30 通过、0 skip；provider asyncio/cleanup 回归 7/7 通过。
- 新增失锁测试的首次运行 `9d07dcd5`：DELETE 返回 503，attestation 为 pending、在途 claim 为 1，正确拒绝完成。用例提前释放 fixture，尚未验证网络取消和后续成功重试；最终用例保持 fixture 阻塞，必须先观察真实 HTTP 断开及 claim 清零，再重试并要求严格完成证明。

最终复验 `qiuqiu-memobase-acceptance-e683ab18`：**50/50 PASS、verdict=pass、cleanup.ok=true**。
provider 镜像 `qiuqiu-memobase:0.0.42-erasure-v1` 的实际 ID 为
`sha256:dc5d603d766d2ea7bfd98c9f2baffc28e84a0eeab90a3072dde91c5053dc24c9`；
backend/privacyctl 完整镜像为 `sha256:8aa381ae749d1299a6f0a4eed449b8b8e5f09be32cc5c267a7d9a5ba75d161c4`。
脚本将 provider 镜像锁定到实际 ID，全部 replica 与恢复实例一致；预期拒绝要求具体合同错误，不将任意 CLI 错误计为通过。

| 最终场景 | 实际结果 |
| --- | --- |
| 原三项失败与另一在线 replica | 删除等待在途工作，Redis 用户 queue/lock/cache 清零，完成后无新私有模型输入；另一实例拒绝旧主体新写入 |
| 完成证明、直接 SQL、重复删除和重启 | 完成字段全部明确全零；旧 UUID 创建及直接数据库写拒绝；重启和重复 DELETE 保持屏障；另一用户保留 |
| 删除请求中断 | DELETE 所在 replica 被杀后持久 pending，重启后重试成功 |
| 工作 runtime 崩溃 | 留下 claim 时拒绝完成；Docker 证明旧 runtime 停止后 scoped reclaim，再重试成功 |
| PostgreSQL lease 断连 | 精确终止主体持锁连接；尚未取消时 503/pending；fixture 一直 held，观察 HTTP 真断连及 claim 清零后重试成功，完成后无新私有调用 |
| Redis 故障 | 删除和证明均拒绝完成；存储恢复后重试通过 |
| PostgreSQL custom dump + Redis RDB 旧备份 | 隔离恢复后确实存在旧数据；最新独立登记自动重放，旧 claim 未受控回收时拒绝完成；证明原 runtime 已替换后清理远端和本地成功，其他主体保留 |
| 来源与实时再验证 | legacy unknown 和 configured 下的 never-configured 均拒绝；默认 unverified 保持隔离；恢复后新增 Redis 残留使 verify 失败，再重放清零；原版 provider 缺 attestation 拒绝 |

```powershell
docker build --progress plain -f deploy/memobase/Dockerfile -t qiuqiu-memobase:0.0.42-erasure-v1 deploy/memobase
docker build --progress plain -f backend/Dockerfile --build-arg GOPROXY=https://goproxy.cn,direct --build-arg PUB_HOSTED_URL=https://pub.flutter-io.cn --build-arg FLUTTER_STORAGE_BASE_URL=https://storage.flutter-io.cn -t qiuqiu-stage0-memobase-privacy .
node scripts/evals/memobase-deletion-e2e.mjs
```

实际结果、请求时序、镜像 ID、runtime 停止证据及清理记录位于忽略目录 `artifacts/evals/memobase-deletion/`；本轮完整后端构建与 Go 日志位于 `artifacts/evals/memobase-go/`。全部 fixture 数据均为合成内容，没有调用真实付费模型或测试终端用户投递。

## 最终审查

Standards 与 Spec 双轴审查发现的来源缺失、多实例配置变化、初始化发布顺序、reclaim 误导性保护及构建上下文问题均已修复；定向复查没有遗留问题。实际故障验收保留失败历史与明确拒绝原因，不把 503/pending 或清理证据缺失算成完成。

## 用户验收调整

2026-10-13 用户决定外部供应商日志、全部副本及 30 天淘汰无需进一步验证，按验收豁免记作完成，并授权进入阶段 1。这项决定没有追加供应商、日志、副本或定时任务的实测证据，也没有修改删除屏障、独立登记、30 天保留策略和隔离恢复的运行合同。完整断电点与兼容回滚的历史边界保留在发布记录。现有球球实例没有替换为验收镜像。
