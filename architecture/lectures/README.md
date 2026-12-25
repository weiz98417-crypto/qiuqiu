# 00–06 授课材料

- 学生投屏：[统一图集入口](E:/Documents/球球/qiuqiu-master/architecture/showcase/index.html)，沿用原版双列目录，点击条目进入 00–06 单图，浏览器返回目录；07–11 仅列为待制作。
- 教师阅读：[完整逐字稿](E:/Documents/球球/qiuqiu-master/architecture/lectures/00-06-教师逐字稿.md)。方括号不必朗读，源码核验表集中在末尾附录。
- 维护来源：`chapters/<图集 slug>.md`，每章依次保存口语正文和 `## 教师备查`。

修改分章稿后运行 `node architecture/scripts/build-lecture.mjs`；修改图集状态后运行 `node architecture/scripts/build-index.mjs`。两者分别生成讲稿和展示入口，讲稿不进入 HTML，也不出现在展示导航中。

讲稿以真实源码和本版图源为依据，覆盖各图节点、主要关系、设计理由、失败与恢复条件。它不是线上部署证明。图的最终文件与验收依旧以 `showcase` 同名 receipt 为准；更新入口和讲稿不会重新冻结单张图。

本次内容、导航与源码补充修复的核验范围见 [授课材料核验记录](E:/Documents/球球/qiuqiu-master/architecture/lectures/00-06-教师逐字稿.receipt.md)。
