# 03 身份、权限与用户数据生命周期 · 验收记录

```text
diagram_type: architecture
output: E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.html
specification: E:/Documents/球球/qiuqiu-master/architecture/archify/03-identity-data-lifecycle.json
specification_sha256: 03f33886690ed67d6ff1d2a6b4a0ef2858888c7e865ec10a4b661d38b38e39bb
specification_bytes: 15329
artifact_sha256: d9977a3d2f6ec09955c379ca7f3247b8b1cbaafdf16efb1f72fdc66fb17e3f50
artifact_bytes: 733930
validation: 9/9 showcase, 0 errors, 0 warnings
browser_evidence: passed
visual_review: passed
correction_rounds: 0
```

本记录绑定 2026-10-15 新编号版的最终文件。correction_rounds 仅统计本轮编号整改，前序语义与布局修正保留在历史归档。本轮仅修改编号、标题和跨图引用，未改业务语义、拓扑、源码引用或布局数值，未重新运行业务测试；下文测试与修复内容为前序源码核查证据。

## 本次编号整理与核查基线

本次统一为 00–11 新图集编号，并同步文件名和跨图引用；旧图、原交付及原浏览器证据仅保留在历史归档。下文保留前序真实源码核查和修复依据，新的生成物哈希、浏览器检查与截图审阅由本次交付记录单独绑定，不沿用旧验收结果。

源码目录：`E:/Documents/球球/qiuqiu-master`；核查基线：`master / 435659041130602fab09a4a23ac6c9be110d5550`，包含已完成的工作树业务修复。

## 源码基线与主题

源码目录 E:/Documents/球球/qiuqiu-master；master 提交 435659041130602fab09a4a23ac6c9be110d5550。
本图回答“谁可以访问或修改哪些数据，删除后如何阻止数据回来”，包含 12 个节点、12 条关系、5 段导读和 36 个源码引用。路径、行号及提交引用检查通过。
身份权限、本地生命周期和远端删除分别经过只读源码审计；最终候选另经身份权限及远端语义复核，未发现必须修改的事实错误。

上排为用户访问，第二排左侧为独立运营授权；右侧向下再向左展开删除清理与现场核验。虚线分支标示从未配置远端时的本地完成路径，以及 failed 重新领取任务。
节点与边界按职责合组，不表示全部都是独立服务。“独立删除登记与任务”包含两个存储位置：独立文件登记保存权威删除义务、远端配置历史和恢复水位；删除工作租约保存在主 PostgreSQL。
本次统一图集编号、文件名及跨图引用，旧图与原交付资料仅保留在历史归档。事实发布、调度投递、记忆综合和部署分别归 09、05、06、07，不在本图展开。

## 关键语义核查

- 匿名优先。注册给当前主体绑定账号凭证，登录验证既有账号后切换主体，两者先要求有效用户会话；登录不自动合并本机匿名数据。identifier 支持邮箱或 3–32 位字母数字用户名，密码最低 7 位，以 ADR0020 末尾修订及实现为准。
- 用户密码保存 Argon2id 哈希；访问令牌为自定义 HMAC 格式，不能画成运营 JWT。刷新轮换检测到旧值重用会吊销整条会话；正式账号仍只有 user:chat、user:read。登出撤销会话并返回设备匿名身份，不能等同删除。
- WebSocket 验 Origin、用户令牌和 user:chat；令牌来自 Authorization 或子协议。用户数据归属来自 claims.Subject；当前用户画像、手记、导出及 DELETE data 均检查 user:read，未虚构 user:write。
- 导出从主库读取当前主体的账户归属数据，去除 password_hash、token_hash、refresh_token、access_token、lease_id；没有调用远端 Memobase 导出。专门字段有有效期过滤，Data 清单按 user_id 导出，不声称所有字段使用相同过滤规则。
- 删除状态查询的例外为无 Bearer 时凭随机 jobId 查询，响应清除 UserID。已删除用户的旧会话不可正常使用；30 天后会清理进度 jobId 等操作元数据，保留防止旧主体复活的墓碑。
- 运营身份独立于用户身份。人类通道用 HS256 JWT，机器通道用个人令牌查表；director 有赛事写入、事实确认、事实修订和证据读取四类作用域，auditor 仅读证据。临时密码未更换的 JWT 无 scopes。个人令牌撤销影响下一请求，JWT 依签名与到期验证。
- 有运营记录时 APP_TOKEN 不授予运营权限；无记录才进入兼容路径，非生产空 APP_TOKEN 有开发旁路。/mcp 使用专用运营鉴权，不继承兼容旁路。图中幂等审计指受控业务写入，不表示所有认证或管理请求使用同一写入机制。
- 删除先写独立登记，再写主库 tombstone，再回写登记；受理成功才关闭当前进程的用户连接、忘记 WatchSession 并唤醒 worker。没有画 Redis 跨实例断连广播。
- pending、failed、completed 均持续阻止旧主体访问和写入。WithUser 使用 privacy-external: advisory lock；提交触发器取得 privacy: 事务锁并拒绝非活动主体及 user_id 所有权变更。060 migration 安装用户表触发器，061 对新增 journal_generation_tasks 延续该屏障。认证、读守卫、外写锁、提交守卫和断连取消是不同层次，不声称所有读取/输出都全程持有同一锁。
- 先尝试进程 participants 和本地清理；本地 PostgreSQL 事务按 user_id 清理清单中的 27 张用户表，覆盖凭证、设备映射、会话、对话、私有观察、三类证据账本、关系、画像、反思、向量、提醒、手记及任务。保留公共比赛事实和删除墓碑。participant 失败仍尝试本地清理，但阻止远端完成阶段。
- 后台逐个领取到期任务，PG 租约 2 分钟，单任务时限 90 秒；失败写通用 cleanup_failed，10 秒后可再领取，没有固定上限或独立 DLQ。运营 RecoverDeletion 只重启既有 incomplete 删除，completed 幂等返回，不能强制完成或恢复已删除数据。
- Go 经 Bearer HTTP 调 Memobase，本地主体确定性映射 UUID v5，删除不经过创建用户路径。远端先立墓碑、阻止新工作，排空执行屏障及持久 operation claim，清理 7 类用户业务表和 3 类用户 Redis 键，保留删除墓碑。API/后台租约、LLM/embedding 前后检查点与 PG 写触发器共同防晚写；崩溃遗留 claim 不按年龄自动释放，须确认原 runtime 停止后受控回收。
- DELETE 成功或 404 本身不代表完成。Go 验证 qiuqiu.memobase-erasure.v1、同 UUID、completed、fenced、in_flight/database_rows/redis_keys 均存在且为零，并要求用户 GET 404，才清 Go 的用户映射缓存。当前或历史配置过 Memobase 就保留远端义务；历史未知或能力不可用不能完成。图中“确证从未配置远端”分支以生产登记资格为前提。
- 本地与必需远端均通过后登记 online_complete，并以租约更新主库任务。备份恢复必须隔离执行 privacyctl replay/verify，重放墓碑、清本地、重验远端现场及稳定登记水位后人工切流；旧 completed 不能作为恢复资格。在线删除与备份最迟淘汰日期分开，不能宣称所有副本已物理擦除。
- 当前 Flutter 未发现 /api/me/data、/export、/privacy 调用；图标注已实现用户数据 API，未虚构隐私设置页。删除完成后同设备可以取得新的匿名主体，旧身份不复活。

补充源码依据：
[本地提交屏障](E:/Documents/球球/qiuqiu-master/backend/migrations/060_user_data_write_barrier.sql:1)、
[手记任务提交屏障](E:/Documents/球球/qiuqiu-master/backend/migrations/061_journal_generation_tasks.sql:16)、
[受控删除任务恢复](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/recovery.go:10)、
[删除元数据到期清理](E:/Documents/球球/qiuqiu-master/backend/internal/privacy/postgres.go:347)、
[备份隔离与登记水位](E:/Documents/球球/qiuqiu-master/scripts/backup/run.mjs:87)、
[崩溃 claim 受控回收](E:/Documents/球球/qiuqiu-master/deploy/memobase/privacy.py:402)。

## 本次浏览器证据

独立机器证据：[delivery](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.delivery.json) · [validation](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.validation.json) · [visual-check](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.visual-check.json)。自动检查采用 READ / Still，最新 visual-check 对同一 HTML 的四尺寸检查及四截图采集均通过。

| 视口 | 主题 | 页面尺寸 | 容纳检查 |
| --- | --- | --- | --- |
| 1440×900 | light | 1440×900 | 通过 |
| 1600×1000 | light | 1600×1000 | 通过 |
| 1920×1080 | light | 1920×1080 | 通过 |
| 2048×1320 | light | 2048×1320 | 通过 |

## 本次实际截图审阅

审阅者：atlas_visual_review（可读取图像的代理）；审阅对象：以下四张实际 PNG，绑定 HTML SHA-256 `d9977a3d2f6ec09955c379ca7f3247b8b1cbaafdf16efb1f72fdc66fb17e3f50`，733930 bytes。

- [1440×900 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.visual-check.1440x900.light.png)
- [1440×900 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.visual-check.1440x900.dark.png)
- [2048×1320 · light](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.visual-check.2048x1320.light.png)
- [2048×1320 · dark](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.visual-check.2048x1320.dark.png)

本轮编号整理后的四张截图均已实际审阅通过，无须图形修正。 新编号、图内下钻引用、节点、连线标签、箭头终点、分组边界、图例和底部卡片无可见遮挡或裁切；浅深色和最大桌面尺寸均已检查。顶部专题导览在较窄桌面使用横向访问，不影响主画布与卡片。

自动 visual-check 的 `visualReview: pending` 保持原样；`visual_review: passed` 是上述实际截图审阅的独立结论。未在本次单独测试搜索、聚焦、演示或导出交互。图集入口 index.html 仅完成静态目录与链接核验，未列入这张图的浏览器或视觉通过声明。
