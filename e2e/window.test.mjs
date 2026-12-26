// Сквозные проверки окна в настоящем браузере.
//
//   node --test e2e/window.test.mjs
//
// Нужны Node 22+, Go и Chrome или Edge. Снимки экрана складываются в e2e/shots.
// Переменная KUZNYA_GPU=1 разрешает рисовать настоящему видеоядру, без неё
// работает программная отрисовка: так проверки идут и там, где видеоядра нет.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { kuznya, launch, sleep } from './cdp.mjs';

const ROOT = dirname(dirname(fileURLToPath(import.meta.url))), SHOTS = join(ROOT, 'e2e', 'shots');
const exe = process.platform === 'win32' ? '.exe' : '', gpu = process.env.KUZNYA_GPU === '1';
let dir, demo, real, chrome;

before(async () => {
  mkdirSync(SHOTS, { recursive: true });
  dir = mkdtempSync(join(process.env.KUZNYA_TMP || tmpdir(), 'kuznya-e2e-'));
  demo = join(dir, 'demo' + exe); real = join(dir, 'kuznya' + exe);
  for (const [out, pkg] of [[demo, './e2e/demo'], [real, './cmd/kuznya']]) execFileSync('go', ['build', '-o', out, pkg], { cwd: ROOT, env: { ...process.env, CGO_ENABLED: '0' }, stdio: 'inherit' });
  chrome = await launch({ gpu });
}, { timeout: 300000 });

after(async () => { await chrome?.close(); rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 300 }); });

/** Открывает окно с вымышленным компьютером. */
async function open(t, machine, { width = 1440, height = 900, args = [], media, browser = chrome } = {}) {
  const app = await kuznya(demo, {}, ['-machine', machine, ...args]);
  const p = await browser.page();
  t.after(async () => { await p.close(); app.stop(); await app.exited; });
  p.size = { width, height };
  if (media) await p.media(media);
  await p.open(app.url);
  await p.wait('window.kuznya?.state', 30000, 'данные о компьютере');
  await p.wait('document.querySelectorAll(".tag").length > 0');
  return p;
}
const text = (p, sel) => p.eval(`document.querySelector(${JSON.stringify(sel)})?.innerText ?? ''`);
// Сорванную загрузку окно повторяет само, поэтому ошибкой она не считается.
const clean = p => assert.deepEqual(p.errors.filter(e => !e.includes('ERR_NO_BUFFER_SPACE')), [], 'ошибки на странице');
/** Служебные слова в тексте означают, что показаны несуществующие данные. */
const sane = (s, what) => assert.doesNotMatch(s, /undefined|NaN|null|Infinity|\[object/, what);

for (const machine of ['desktop', 'macbook', 'veteran', 'titan', 'vm']) {
  test(`снаряжение: ${machine}`, { timeout: 120000 }, async t => {
    const p = await open(t, machine);
    const items = await p.eval('kuznya.items().map(i => ({ id: i.id, slot: i.slot, name: i.name, kind: i.kind, rated: !!i.rating, known: i.condition.known }))');
    assert.equal(await p.eval('document.querySelectorAll(".tag").length'), items.length, 'у каждого предмета есть подпись');
    for (const i of items) {
      await p.eval(`kuznya.select(${JSON.stringify(i.id)})`);
      const card = await text(p, '.panel');
      sane(card, i.slot);
      assert.ok(card.includes(i.name), `${i.slot}: в карточке нет названия`);
      assert.match(card, /Место на рынке\s+Зависит только от (модели|мощности)/, i.slot);
      assert.match(card, /Состояние\s+Зависит только от (вашего экземпляра|износа деталей)/, i.slot);
      assert.ok(i.rated ? /Класс [SABCDEF]: /.test(card) : /неизвестно/.test(card), `${i.slot}: класс`);
      assert.ok(i.known ? /\d+\s%/.test(card) : /не испытано/.test(card), `${i.slot}: состояние`);
    }
    await p.eval(`kuznya.select('system')`);
    await sleep(gpu ? 3500 : 6000);
    await p.shot(join(SHOTS, `${machine}.png`));
    for (const s of ['trials', 'chronicle', 'rules']) {
      await p.eval(`location.hash = '${s}'`);
      await sleep(400);
      sane(await text(p, '#screen'), `${machine}, ${s}`);
    }
    clean(p);
  });
}

// Главное требование: мощность двигает только класс и редкость, износ — только
// состояние.
test('две оценки не влияют друг на друга', async t => {
  const p = await open(t, 'desktop');
  await p.eval(`location.hash = 'rules'`);
  await p.wait('document.querySelectorAll(".slider input").length === 2');
  const set = (n, v) => p.eval(`(() => { const e = document.querySelectorAll('.slider input')[${n}]; e.value = ${v}; e.dispatchEvent(new Event('input', { bubbles: true })); })()`);
  const read = async () => ({ rank: await text(p, '.demo-head'), wear: await text(p, '.demo .grade'), mark: await p.eval(`document.querySelector('.demo .mark').getAttribute('aria-label')`) });
  const ranks = new Set(), grades = new Set();
  const start = await read();
  for (const v of [0, 30, 60, 80, 90, 97, 100]) { await set(0, v); const r = await read(); ranks.add(r.rank); assert.equal(r.wear, start.wear, 'мощность изменила состояние'); }
  const top = await read();
  for (const v of [0, 10, 30, 50, 70, 90]) { await set(1, v); const r = await read(); grades.add(r.wear); assert.equal(r.rank, top.rank, 'износ изменил редкость'); assert.equal(r.mark, top.mark, 'износ изменил класс'); }
  assert.ok(ranks.size === 7 && grades.size === 6, `проверка ничего не меняла: ${ranks.size}, ${grades.size}`);
  await p.shot(join(SHOTS, 'rules.png'));
  clean(p);
});

test('видеоядро испытывается в окне', { timeout: 150000 }, async t => {
  const p = await open(t, 'desktop');
  await p.eval(`location.hash = 'trials'`);
  await p.press('Видеокарта', '.quest');
  await p.press('Начать испытание');
  await p.wait('kuznya.busy?.phase === "gpu"', 20000, 'начало нагрузки');
  await sleep(6000);
  await p.shot(join(SHOTS, 'trial.png'));
  await p.wait('kuznya.trials.outcome', 110000, 'итог испытания');
  const r = await p.eval('(({ track, ...r }) => r)(kuznya.trials.outcome)');
  assert.equal(r.status, 'done', r.reason);
  assert.ok(r.gpu.frames > 3 && r.gpu.endRate > 0, JSON.stringify(r.gpu));
  assert.equal(r.gpu.artifacts, 0, 'исправное видеоядро не ошибается');
  assert.ok(r.gpu.renderer, 'видеоядро не названо');
  sane(await text(p, '#screen'), 'итог');
  clean(p);
});

test('испытание останавливается по кнопке', { timeout: 60000 }, async t => {
  const p = await open(t, 'vm');
  await p.eval(`location.hash = 'trials'`);
  await p.press('Память', '.quest');
  await p.press('Начать испытание');
  await p.wait('kuznya.busy', 10000, 'начало испытания');
  await p.press('Остановить');
  await p.wait('kuznya.trials.outcome', 20000, 'итог');
  assert.equal(await p.eval('kuznya.trials.outcome.status'), 'stopped');
  assert.match(await text(p, '.anvil'), /остановлено/i);
  clean(p);
});

test('управление с клавиатуры', async t => {
  const p = await open(t, 'desktop'), at = () => p.eval('kuznya.selected');
  const ids = await p.eval('kuznya.items().map(i => i.id)');
  await p.key('ArrowRight'); assert.equal(await at(), ids[1]);
  await p.key('ArrowRight'); assert.equal(await at(), ids[2]);
  await p.key('ArrowLeft'); assert.equal(await at(), ids[1]);
  await p.key('Escape'); assert.equal(await at(), 'system');
  // Клавишей Tab можно дойти до каждой кнопки, и у каждой есть имя.
  const names = [];
  for (let i = 0; i < 40; i++) {
    await p.key('Tab');
    const n = await p.eval(`(() => { const e = document.activeElement; return e === document.body ? '' : (e.getAttribute('aria-label') || e.innerText || '').trim() || '?' + e.outerHTML.slice(0, 80); })()`);
    if (n) names.push(n);
  }
  assert.deepEqual(names.filter(n => n.startsWith('?')), [], 'безымянные элементы');
  for (const want of ['Испытания', 'Испытать', 'Сохранить данные', 'Следующий предмет']) assert.ok(names.some(n => n.startsWith(want)), `до «${want}» не дойти клавишей Tab: ${names.join(', ')}`);
  clean(p);
});

test('спокойный режим: без движения', async t => {
  const p = await open(t, 'desktop', { media: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
  await sleep(gpu ? 2500 : 7000);
  const frames = await p.eval(`(async () => { const i = kuznya.stage.renderer.info.render, a = i.frame; await new Promise(r => setTimeout(r, 2500)); return i.frame - a; })()`);
  assert.equal(frames, 0, 'сцена движется сама');
  assert.equal(await p.eval(`[...document.querySelectorAll('.tag')].every(t => +t.style.opacity === 1)`), true, 'предметы не видны');
  clean(p);
});

test('узкое окно', { timeout: 180000 }, async t => {
  for (const width of [420, 760, 1100]) {
    const p = await open(t, 'desktop', { width, height: 820 });
    for (const s of ['gear', 'trials', 'chronicle', 'rules']) {
      await p.eval(`location.hash = '${s}'`);
      await sleep(500);
      const wide = await p.eval(`(() => { const bad = []; for (const e of document.querySelectorAll('#screen *, #top *, #stamp *')) { if (e.closest('svg, .tags, .live') || !e.getClientRects().length) continue; const b = e.getBoundingClientRect(); if (b.right > innerWidth + 1 || b.left < -1) bad.push(e.className + ' ' + (e.textContent || '').slice(0, 30)); } return bad.slice(0, 4); })()`);
      assert.deepEqual(wide, [], `${s} при ширине ${width}: не помещается`);
      await p.shot(join(SHOTS, `narrow-${width}-${s}.png`));
    }
    clean(p);
  }
});

test('без WebGL окно остаётся полезным', { timeout: 60000 }, async t => {
  const blind = await launch({ gpu: false, args: ['--disable-3d-apis'] });
  t.after(() => blind.close());
  const p = await open(t, 'desktop', { browser: blind });
  assert.match(await p.eval('document.body.className'), /flat/);
  await p.press('Видеокарта', '.tag');
  assert.match(await text(p, '.panel'), /GeForce RTX 4070/);
  assert.equal(await p.eval(`[...document.querySelectorAll('.tag')].every(t => t.getBoundingClientRect().width > 80)`), true);
  await p.shot(join(SHOTS, 'flat.png'));
});

test('сорванная загрузка повторяется', { timeout: 60000 }, async t => {
  const app = await kuznya(demo, {}, ['-machine', 'desktop']);
  const p = await chrome.page();
  t.after(async () => { await p.close(); app.stop(); await app.exited; });
  await p.breakLoads('/app.js', 3);
  await p.open(app.url);
  await p.wait('document.querySelectorAll(".tag").length > 0', 30000, 'окно после трёх обрывов');
  assert.equal(p.errors.filter(e => e.includes('/app.js')).length, 3);
});

// Настоящая программа на настоящем компьютере: осмотр, данные, выход.
test('настоящий компьютер', { timeout: 150000 }, async t => {
  const app = await kuznya(real, { KUZNYA_DATA: join(dir, 'data'), TMPDIR: dir, TMP: dir, TEMP: dir });
  t.after(async () => { app.stop(); await app.exited; });
  const p = await chrome.page();
  await p.open(app.url);
  await p.wait('window.kuznya?.state', 60000, 'осмотр компьютера');
  assert.match(await text(p, '.panel'), /Перейти к испытаниям/);
  const kinds = await p.eval('kuznya.state.forge.items.map(i => i.kind)');
  assert.ok(kinds.includes('cpu') && kinds.includes('ram'), kinds.join());
  for (const id of await p.eval('kuznya.items().map(i => i.id)')) { await p.eval(`kuznya.select(${JSON.stringify(id)})`); sane(await text(p, '.panel'), id); }
  assert.equal(await p.eval(`fetch('/api/export').then(r => r.json()).then(s => s.forge.items.length)`), kinds.length);
  await p.shot(join(SHOTS, 'real.png'));
  clean(p);
  // Эта копия лежит во временной папке и скоро исчезнет: сбор в фоне из неё
  // включать нельзя.
  await p.eval(`location.hash = 'chronicle'`);
  await p.wait('document.getElementById("collector")');
  await p.eval('document.getElementById("collector").click()');
  await p.wait('document.getElementById("toast").textContent.match(/временн(ой|ую) копи/)', 5000, 'отказ');
  assert.equal(await p.eval('document.getElementById("collector").checked'), false);
  // Окно закрыто — программа завершается сама.
  await p.close();
  const gone = await Promise.race([app.exited.then(() => true), sleep(70000).then(() => false)]);
  assert.ok(gone, 'программа осталась работать без окна');
  assert.equal(app.proc.exitCode, 0);
});
