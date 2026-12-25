# 球球架构图集

本版采用一套连续新编号：**00–10 为 11 张现状主图，11 为演进附录，共 12 张**。编号、标题、文件名及制作状态以 [atlas-manifest.json](E:/Documents/球球/qiuqiu-master/architecture/atlas-manifest.json) 为唯一目录依据。

从 [图集入口](E:/Documents/球球/qiuqiu-master/architecture/showcase/index.html) 开始阅读。当前已制作的 00–06 按新编号重新生成、冻结并验收；07–11 待制作，不能作为已完成交付项。每张图的最终校验和截图审阅结论以同名验收记录为准。

入口沿用原版“球球｜架构图集”的深色背景、橙色编号与双列分组目录，点击条目直接进入对应单图；浏览器返回即可回到目录。[原入口路径](E:/Documents/球球/qiuqiu-master/architecture/index.html) 也可打开图集。00–06 的 [教师逐字稿](E:/Documents/球球/qiuqiu-master/architecture/lectures/00-06-教师逐字稿.md) 独立保存，包含节点讲解、课堂互动和源码备查；展示 HTML 不包含讲稿或讲稿链接。

## 阅读目录

| 编号 | 主题 | 当前交付 |
| --- | --- | --- |
| 00 | 系统总览 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/00-system-overview.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/00-system-overview.receipt.md) |
| 01 | 陪伴决策与人味运行时 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/01-companion-decision.receipt.md) |
| 02 | 技术模块与依赖 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/02-technical-modules.receipt.md) |
| 03 | 身份、权限与用户数据生命周期 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/03-identity-data-lifecycle.receipt.md) |
| 04 | 用户语音时序 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/04-user-voice.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/04-user-voice.receipt.md) |
| 05 | 主动触发与调度 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/05-proactive-scheduling.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/05-proactive-scheduling.receipt.md) |
| 06 | 长期记忆、反思与球友手记 | [查看](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.html) · [验收](E:/Documents/球球/qiuqiu-master/architecture/showcase/06-memory-journal.receipt.md) |
| 07 | 当前服务与部署拓扑 | 待制作 |
| 08 | 投递状态与回执契约 | 待制作 |
| 09 | 事实资格与发布恢复 | 待制作 |
| 10 | 证据、观测与评测 | 待制作 |
| 11 | 演进附录 | 待制作 |

00 帮助定位系统和专题，01–03 解释决策、职责和数据权限，04–06 展开运行链路，07–10 解释实际部署及工程契约，11 说明有依据的待实现或待验证事项。各图的独立问题及边界见 [分工与源码复核记录](E:/Documents/球球/qiuqiu-master/architecture/diagram-plan-review.md)。

## 文件与维护

- `archify/<新编号与主题>.json` 是本版图的可编辑事实源，事实必须对应真实代码和配置；源码引用不能只来自旧图。
- `showcase/` 是同名交付成品、验收记录、浏览器证据及截图，HTML 由 Archify 生成，不手工改图。阅读、搜索、演示及导出使用页面自带功能。
- `scripts/build-index.mjs` 根据 manifest 与 `scripts/atlas-index.template.html` 生成统一图集入口，模板沿用原版导航的布局与样式；不重新生成或改写已经冻结的单张图。
- `lectures/chapters/` 保存 00–06 分章教师稿，`scripts/build-lecture.mjs` 将课堂正文和源码备查分别合并成独立总稿；源码或图稿变化后应先复核分章内容再生成总稿。
- 图名、正文下钻引用、文件名和图集导航统一使用 manifest 的编号。新编号含义固定，未完成项不得借用历史图填充。
- 每次修改源图后，重新校验、生成并冻结成品，更新哈希和字节数绑定，执行 1440×900、1600×1000、1920×1080、2048×1320 浏览器检查，并实际审阅浅深色截图。
- 主要业务能力在总览完整覆盖；相同流程、状态规则或恢复条件只在所属专题详细展开。逻辑职责、独立进程、已配置能力和已部署状态分别说明。
- Redis 按真实消费者绘制：Memobase 专用 Redis 已有缓存、队列及锁的实现；主 Redis 的配置存在，不等于 Go 已有会话协调消费者。PostgreSQL、Outbox、Memobase 和本地覆盖的职责须分别取证。
- 除专有技术名词、协议和源码标识外，使用中文。色彩配合线型、文字表达语义，不能单靠颜色区分现状与规划。

编号统一前的混合快照已移入 [历史归档说明](E:/Documents/球球/qiuqiu-master/architecture/history/2026-10-15-before-renumber/README.md)，退出正式交付导航。原 Structurizr DSL 仅作历史参考，当前没有已验证的新 DSL，见 [Structurizr 状态说明](E:/Documents/球球/qiuqiu-master/architecture/structurizr/README.md)。
