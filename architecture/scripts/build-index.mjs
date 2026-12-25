import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const manifest = JSON.parse(fs.readFileSync(path.join(root, 'atlas-manifest.json'), 'utf8'));
const escapeHTML = value => String(value).replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]));
const ready = manifest.diagrams.filter(item => item.status === 'ready');
if (!ready.length) throw new Error('No delivered diagrams');
for (const item of manifest.diagrams) {
  if (!/^\d{2}-[a-z0-9-]+$/.test(item.slug)) throw new Error(`Invalid diagram slug: ${item.slug}`);
  if (item.status === 'ready' && !fs.existsSync(path.join(root, 'showcase', `${item.slug}.html`))) {
    throw new Error(`Missing delivered diagram: ${item.slug}`);
  }
}
function entry(item) {
  const content = `<span class="num">${escapeHTML(item.number)}</span><span><span class="title">${escapeHTML(item.title)}</span><br><span class="meta">${escapeHTML(item.question)}</span></span>`;
  return item.status === 'ready'
    ? `        <a class="item" href="${item.slug}.html">${content}<span class="arrow">↗</span></a>`
    : `        <div class="item pending" aria-disabled="true">${content}<span class="status">录播课内容</span></div>`;
}
const sections = [
  ['第一层｜产品级叙事', manifest.diagrams.filter(item => Number(item.number) <= 3)],
  ['第二层｜工程下钻', manifest.diagrams.filter(item => Number(item.number) >= 4)],
].map(([title, items]) => `    <section>\n      <h2>${title}</h2>\n      <div class="grid">\n${items.map(entry).join('\n')}\n      </div>\n    </section>`).join('\n');

// Template preserves 8d317f6:architecture/showcase/index.html and its original CSS.
const template = fs.readFileSync(path.join(root, 'scripts/atlas-index.template.html'), 'utf8');
const values = {SECTIONS: sections, RANGE: `${ready[0].number}–${ready.at(-1).number}`, NUMBERING: escapeHTML(manifest.numbering), READY: ready.length, TOTAL: manifest.diagrams.length};
const html = template.replace(/\{\{([A-Z]+)\}\}/g, (_, key) => {
  if (!Object.hasOwn(values, key)) throw new Error(`Unknown template key: ${key}`);
  return values[key];
});
const redirect = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta http-equiv="refresh" content="0; url=showcase/index.html">
  <title>球球｜架构图集</title>
  <script>window.location.replace('showcase/index.html');</script>
</head>
<body>
  <p>正在打开球球架构图集……</p>
  <p><a href="showcase/index.html">如果没有自动打开，请点击这里</a></p>
</body>
</html>
`;
fs.writeFileSync(path.join(root, 'showcase/index.html'), html);
fs.writeFileSync(path.join(root, 'index.html'), redirect);
console.log(`Original atlas navigation restored: ${ready.length}/${manifest.diagrams.length} diagrams ready`);
