// Сборка интерфейса: один модуль, один файл стилей, шрифты. Результат лежит в
// dist и встраивается в программу, поэтому для сборки самой программы Node.js
// не нужен.
import { build } from 'esbuild';
import { cp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';

await rm('dist', { recursive: true, force: true });
await mkdir('dist/fonts', { recursive: true });
const result = await build({
  entryPoints: { app: 'src/app.js', style: 'src/style.css' },
  outdir: 'dist', bundle: true, minify: true, format: 'esm', target: ['chrome111', 'firefox115', 'safari16.4'],
  external: ['*.woff2'], legalComments: 'none', metafile: true, logLevel: 'warning',
});
await cp('src/index.html', 'dist/index.html');
await cp('src/boot.js', 'dist/boot.js');
await cp('src/icon.svg', 'dist/icon.svg');
for (const f of ['tektur.woff2', 'golos.woff2', 'draft.woff2']) await cp(`src/fonts/${f}`, `dist/fonts/${f}`);
// Лицензии того, что попало в сборку.
const parts = ['node_modules/three/LICENSE', 'src/fonts/Tektur-OFL.txt', 'src/fonts/GolosText-OFL.txt', 'src/fonts/OpenGost-OFL.txt', 'src/Go-LICENSE.txt'];
const titles = ['three.js', 'Шрифт Tektur', 'Шрифт Golos Text', 'Шрифт Kuznya Draft (на основе OpenGost Type B)', 'Go и golang.org/x/sys'];
let text = '';
for (const [i, p] of parts.entries()) text += `${titles[i]}\n${'='.repeat(titles[i].length)}\n\n${await readFile(p, 'utf8')}\n\n`;
await writeFile('dist/licenses.txt', text);
for (const [f, o] of Object.entries(result.metafile.outputs)) console.log(f, Math.round(o.bytes / 1024) + ' КБ');
