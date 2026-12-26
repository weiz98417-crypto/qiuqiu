# 编号统一前的架构图集快照

快照日期：2026-10-15。这里保存的是统一新编号前的**混合状态**：包含尚未改写的早期图、已经根据当前源码重写的图，以及它们当时的验收与浏览器证据。不能把本目录全部称为最初旧版，也不能按文件名认定所有图都已更新。

本目录只供历史比对和恢复，退出正式交付导航。当前版本入口是 [架构图集 README](E:/Documents/球球/qiuqiu-master/architecture/README.md)，当前编号及状态以 [atlas-manifest.json](E:/Documents/球球/qiuqiu-master/architecture/atlas-manifest.json) 为准。

## 保存范围

- `archify/`：编号统一前的 16 份 JSON，包含已重写及尚未重写的源图。
- `showcase/`：7 张当时已交付图的 56 个成品、receipt、自动浏览器记录及截图文件。
- `structurizr/workspace.dsl`：原 DSL，只作历史参考，没有随本轮新图验证。
- [README 原文](E:/Documents/球球/qiuqiu-master/architecture/history/2026-10-15-before-renumber/README.before-renumber.md)：原图集入口及维护约定。
- [原计划记录](E:/Documents/球球/qiuqiu-master/architecture/history/2026-10-15-before-renumber/diagram-plan-review.md)：统一前的分工、源码发现和制作过程，保留当时编号。

历史 receipt 的哈希绑定其原始成品。归档移动不会重新声明验收；部分历史正文或绝对链接仍指向移动前路径，查看快照应按本目录中的同名文件定位。新图重新生成后使用独立验收记录，不能复用旧成品的哈希或截图结论。

## 旧标识与新图的对应

| 历史标识或文件主题 | 新编号与承接主题 | 说明 |
| --- | --- | --- |
| 00-overview | 00 系统总览 | 保留完整系统覆盖，统一专题引用。 |
| A1 / agent-core | 01 陪伴决策与人味运行时 | 原已重写决策图按新编号交付。 |
| A2-L / technical-layers、A2-M / technical-modules | 02 技术模块与依赖 | 合并职责与实际依赖，不再独立保留逻辑层级图。 |
| A3 / identity-data-lifecycle | 03 身份、权限与用户数据生命周期 | 原已重写权限及删除专题。 |
| 01-context | 00 系统总览 | 外部边界并入总览，不独立交付。 |
| 02-containers-mvp、06-deployment-mvp | 07 当前服务与部署拓扑 | 合并实际进程、服务、存储关系；新图待制作。 |
| 03-runtime-voice | 04 用户语音时序 | 原已重写语音专题按新编号交付。 |
| 04-runtime-match-event | 05 主动触发与调度 | 原已重写主动工作流按新编号交付。 |
| 05-event-flow | 06 长期记忆、反思与球友手记 | 此快照内该图已经重写为记忆专题，不再是最初事件流。 |
| 07-deployment-production | 11 演进附录 | 有证据的待实现事项重新研究，不能直接承诺旧生产拓扑；新图待制作。 |
| 08-control-reliability | 03、01、05、08、09 | 旧大控制面拆分由权限删除、人格关系、主动调度、投递及事实恢复分别承接，不新增同名大图。 |
| 09-realtime-contract | 08 投递状态与回执契约 | 新图待制作。 |
| 10-fact-reliability | 09 事实资格与发布恢复 | 新图待制作。 |
| 11-delivery-assurance | 10 证据、观测与评测 | 新图待制作；媒介及回执细节由 04、08 分担。 |

表中的对应关系用于追踪内容归属，不表示把旧文件改名即已完成新专题。正式交付只采用新 00–11 编号。
