# 部署运维备忘

## 首次部署与删除记录

生产后端只读取已经初始化的独立 `deletion_registry` 卷，缺失或损坏时拒绝启动。
全新环境在启动后端之前显式初始化该卷：

```bash
docker compose build backend
docker compose run --rm --no-deps backend /privacyctl init --registry /app/deletion-registry
docker compose up -d
```

初始化只适用于从未接收用户数据的全新部署。升级沿用原卷，无需再次初始化。
已有部署丢失删除记录时必须恢复原删除记录并保持业务数据隔离；禁止自动初始化空账本或用空卷恢复服务。
旧业务库备份不能替代独立删除记录，也不能覆盖该卷。

Docker 引擎可运行并不代表构建能访问镜像仓库或依赖下载站点。引擎代理负责镜像拉取，
构建中的 Go/Flutter 下载可通过 `.env` 的 `GOPROXY`、`PUB_HOSTED_URL` 和
`FLUTTER_STORAGE_BASE_URL` 指定可达源；默认仍使用官方源。受限网络下本轮使用
`https://goproxy.cn,direct`、`https://pub.flutter-io.cn` 和 `https://storage.flutter-io.cn`。
这些参数只传给构建阶段，运行镜像不保存下载源设置或代理凭证。

用户外写屏障采用独立 PostgreSQL 锁连接池，避免持锁任务耗尽业务连接池。
数据库容量需计入生命周期存储的业务池与锁池，两者分别遵循连接串的池配置。

全新空登记初始化时保存 `never-configured` 来源证明；后端启用远端记忆前改为不可降级的
`configured` 标记。以后即使清空 Memobase 配置，删除仍须清理远端。旧登记缺少来源证明为
`unknown`，不能作为本地删除完成或恢复放流的依据；不能靠停用 adapter 绕过清理。
升级前已启用 Memobase 的环境，应带原远端配置启动新版本，或先执行仅增加清理义务的迁移：

```bash
docker compose run --rm --no-deps backend /privacyctl mark-remote-configured --registry /app/deletion-registry
```

历史来源不明的登记不提供转成 `never-configured` 的捷径。来源标记参与删除水位，必须先完成迁移，
再获取备份或恢复水位；丢失标记时仍须保持隔离。

## postgres_data 备份与恢复

`postgres_data` 卷保存业务数据；独立 `deletion_registry` 卷保存长期删除记录，不能随业务库回滚。
备份工具使用 custom dump、SHA-256 和删除水位 manifest，备份及其副本最多保留 30 天。
工具需要 Node 24、PostgreSQL 客户端及从本版本编译的 `privacyctl` 在 PATH。

> 知识条目（`knowledge_entries`，knowledge-curation-console 起 DB 为唯一可写源、
> repo YAML 只是 seed）也在整库 dump 内——上表即备份，无需单独导出；策展台
> 编辑后记得确认当日备份任务在跑。

```bash
node scripts/backup/run.mjs create --database-url "$DATABASE_URL" \
  --registry "$QIUQIU_DELETION_REGISTRY_DIR" --directory backups
node scripts/backup/run.mjs prune --directory backups
```

### 定时备份（crontab -e，每日 03:30）

```cron
30 3 * * * cd /path/to/qiuqiu && node scripts/backup/run.mjs create --directory backups && node scripts/backup/run.mjs prune --directory backups
```

备份副本也必须采用相同的淘汰期限及受控访问。上面的命令只是部署操作说明，不会自动安装定时任务。
`prune` 遇到缺失或损坏的 manifest 会保留对应 dump 并报告失败，仍清理其他可验证的过期备份。
运营必须修复这些未决 manifest 或完成受控淘汰，不能将失败结果视为已满足 30 天期限。

### 恢复步骤

```bash
node scripts/backup/run.mjs restore --database-url "$DATABASE_URL" \
  --registry "$QIUQIU_DELETION_REGISTRY_DIR" --directory backups \
  --dump qiuqiu-YYYY-MM-DD-UUID.dump
```

恢复只创建 `qiuqiu_restore_<随机值>` 新数据库，不覆盖已有数据库，不启动后端，不切换流量。
重放最新独立 registry 后核验所有用户表；registry 在恢复中变化则仍阻止放流。
上游 Memobase `0.0.42` 的 DELETE 没有完整排空保证；本仓库使用固定 digest 的删除屏障补丁，
发布前须执行 [真实验收](../docs/research/memobase-live-acceptance-20261012.md)。默认 `unverified` 的恢复仍保持隔离并失败。
只有新初始化的独立登记及备份 manifest 都明确证明 `remoteMemoryProvenance=never-configured`，
备份和恢复才可以显式传 `--remote-mode never-configured`。旧 manifest 缺少该字段属于未知。
该声明不适用于曾经启用、现在停用或恢复了 Memobase 副本的环境。远端备份同样最多保留 30 天。

曾配置 Memobase 的环境先把它的备份恢复到独立 PG/Redis 和补丁镜像，阻断业务访问，
再向该隔离实例重放当前独立 registry。`privacyctl` 与备份 CLI 支持 `memobase-fenced`：
当前独立登记必须先持有 `configured` 来源标记，不能在获取恢复水位之后再改变标记。

```bash
# MEMOBASE_TOKEN 应为隔离实例的 token；不要把正式服务地址传进恢复命令。
node scripts/backup/run.mjs restore --database-url "$DATABASE_URL" \
  --registry "$QIUQIU_DELETION_REGISTRY_DIR" --directory backups \
  --dump qiuqiu-YYYY-MM-DD-UUID.dump --remote-mode memobase-fenced \
  --memobase-url http://isolated-memobase:8000 --remote-timeout 90s
```

每条登记执行远端幂等 DELETE，校验在线屏障、在途任务、七张用户表和 Redis，
随后再核验本地所有用户表及删除水位。旧 provider、缺字段、远端不可达、残留或水位变化都会拒绝放流。
CLI 要求显式的隔离 Memobase 地址，避免误用继承的正式环境地址。
这条命令不负责获取或还原 Memobase 备份，不会自动切换业务或远端流量；
所有待切换的远端副本必须分别重放和验证，之后才能由运营切换。

## 向量数据迁移与再生（semantic-memory）

`embedding_moments` 表存的是 Moment 文本的 bge-m3 向量（语义召回缓存），
**不进 git**。跨机器两种做法：

1. 默认：不迁移。新机 `docker compose up` 后迁移脚本自动建表（046），
   配好 `EMBEDDING_BASE_URL`（本地 Ollama bge-m3）后向量随新对话重新积累；
   积累前语义召回自动降级为关键词路，功能不受影响。
2. 要带走已积累的向量（换机前提：两端同为 bge-m3/1024 维，否则向量不可比）：

   ```bash
   pg_dump qiuqiu -t embedding_moments > vectors.sql   # 旧机导出
   psql "$DATABASE_URL" -f vectors.sql                 # 新机导入
   ```

知识 YAML 随镜像作为幂等 seed；生产策展结果以 `knowledge_entries` 为权威，随业务库备份恢复。
