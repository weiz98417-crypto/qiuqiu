import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const manifest = JSON.parse(fs.readFileSync(path.join(root, 'atlas-manifest.json'), 'utf8'));
const lessons = manifest.diagrams.filter(item => Number(item.number) <= 6);
if (lessons.length !== 7 || lessons.some(item => item.status !== 'ready')) throw new Error('00–06 must all be ready');
const chapters = lessons.map(item => {
  const source = fs.readFileSync(path.join(root, 'lectures/chapters', `${item.slug}.md`), 'utf8').replace(/\r\n/g, '\n');
  const appendixStart = source.search(/^## 教师备查/m);
  if (appendixStart < 0) throw new Error(`Missing source appendix: ${item.slug}`);
  const body = source.slice(0, appendixStart).replace(/^# .*\n/, '').replace(/^>.*\n/gm, '').trim();
  const appendix = source.slice(appendixStart).replace(/^## .*\n/, '').trim();
  return {...item, body, appendix};
});
const cnCount = chapters.reduce((count, item) => count + (item.body.match(/[\u3400-\u9fff]/g) || []).length, 0);
const target = path.join(root, 'lectures/00-06-教师逐字稿.md');
const repo = path.dirname(root).replaceAll('\\', '/');
const toAbsolute = relative => `${repo}/architecture/${relative}`;
const times = ['15–20', '20–25', '20–25', '20–25', '25–30', '25–30', '25–30'];
const objectives = [
  '定位用户、事实、决策、交付与记忆的关系',
  '解释持续关系、五维情绪和受约束的回应决策',
  '找到真实代码职责、依赖与数据权威',
  '区分身份、授权、删除受理与可核验完成',
  '沿真实先后解释采集、收口、打断和媒体交付',
  '比较赛事、补答、微反应、提醒与话题恢复',
  '解释素材、反思、画像主权、瞬间和手记的边界',
];
const toc = chapters.map((item, index) => `| ${item.number} | [${item.title}](#${item.number}-${item.title.replace(/[、，]/g, '')}) | ${objectives[index]} | ${times[index]} 分钟 |`).join('\n');
const intro = `# 球球项目架构课｜00–06 教师逐字稿

教师独立阅读版 · 2026-10-15 · 对照当前代码工作树及新版图集

## 授课前使用说明（不必朗读）

投屏打开 [架构图集总页面](${toAbsolute('showcase/index.html')})，按目录中的 00–06 条目进入单张图，讲完后用浏览器返回目录，再进入下一张。入口沿用原版双列分组目录。学生观看的 HTML 只展示架构图及导航，讲稿单独保存在本文件。

正文从“课堂开场”起可以直接照读。方括号是指图、停顿或互动提示，不必念出来。各章按读图顺序逐个解释节点，并说明关键连线的条件、设计理由与失败边界。章末源码材料已统一移到最后的“教师备查附录”，授课时无需在正文与代码表之间来回跳转。

七章正文约 ${cnCount.toLocaleString('zh-CN')} 个汉字，不含备查源码表。下列时间包含指图和课堂互动，仅供安排；完整讲授可分成两次，或在 03 结束后休息。若时间有限，可把互动留作课后问题，保留节点职责和实现边界的解释。

| 图号 | 主题 | 本章要教会什么 | 建议用时 |
| --- | --- | --- | --- |
${toc}

所有案例为教学假设，台词是职责示意，不是固定产品输出或线上实测记录。源码基线为提交 435659041130602fab09a4a23ac6c9be110d5550 加当前工作树；已实现、按配置启用、尚待评测与实际部署分别说明。后续 07–11 尚未完成，不属于今天交付的授课图。

## 课堂开场

[打开图集总页面，停在 00。]

同学们，今天我们用球球这个项目，学习怎样从真实代码读懂一个能够陪伴用户看球的系统。大家不需要先记住所有包名和函数名，我们先训练四个问题：一项输入从哪里来，谁有资格处理，它最终产生什么，失败以后谁负责。

七张图会从不同角度回答这些问题。先建立全貌，再研究决策和技术职责，接着看身份与数据边界，最后沿着用户语音、主动触发和长期记忆把实际过程串起来。同一个模块会在几张图里出现，因为它参与了不同过程；每次我们只展开这张图负责的问题。读完之后，希望大家能沿着图找到代码，也能用代码检验一张图有没有夸大或遗漏。

接下来，我们从 00 系统总览开始。
`;
const body = chapters.map((item, index) => {
  const chapter = item.body.replace(/^## /gm, '### ');
  const pause = index === 3 ? '\n\n[教师提示：这里可安排休息。回来后打开 04，从用户语音时序继续。]' : '';
  return `## ${item.number} ${item.title}\n\n[切换到图 ${item.number}：${item.title}。]\n\n${chapter}${pause}`;
}).join('\n\n');
const appendices = chapters.map(item => `### ${item.number} ${item.title}\n\n${item.appendix.replace(/^## /gm, '#### ')}`).join('\n\n');
const appendixIntro = `## 教师备查附录（不必朗读）

以下按图列出节点覆盖和可核验源码入口。源码链接用于备课，不属于学生投屏页面。行号对应本稿核查时的工作树，代码继续迭代后应重新定位；完整图源、哈希与截图验收保存在每张图的同名 receipt 中。Graphify 的项目解释器指针缺失，本轮采用图源范围内的直接源码阅读与交叉核查，未把知识图谱作为当前实现的替代证据。
`;
fs.writeFileSync(target, `${intro}\n${body}\n\n${appendixIntro}\n${appendices}\n`, 'utf8');
console.log(`Teacher manuscript: ${chapters.length} chapters; ${cnCount} Chinese characters in chapter bodies`);
