// Экран испытаний: выбор, кузница и живые показания.
import { TRIALS, duration } from './card.js';
import { timeline, wearBar } from './charts.js';
import { NB, clock, el, fill, num, put, short, span, when } from './util.js';

const LENGTHS = [[1, 'Быстро'], [5, '5 минут'], [15, '15 минут'], [30, '30 минут']];
const ABOUT = {
  all: 'Все детали по очереди: этого хватит, чтобы узнать состояние каждой.',
  cpu: 'Трассирует лучи, шифрует, сжимает и считает на всех ядрах, а затем проверяет, какую частоту процессор держит горячим.',
  gpu: 'Рисует тяжёлые кадры и сверяет каждый с эталоном. Испорченный кадр означает неисправность.',
  ram: 'Измеряет скорость, потом заполняет половину свободной памяти узорами и проверяет, не потерялся ли хоть один бит.',
  disk: 'Пишет и читает пробный файл мимо кэша и сверяет данные. После испытания файл удаляется.',
  full: 'Процессор, память, накопитель и видеоядро работают разом. Так проявляются слабое питание и нехватка охлаждения.',
};
const STATUS = { done: 'Испытание пройдено', stopped: 'Испытание остановлено', overheat: 'Остановлено защитой от перегрева', failed: 'Испытание не удалось' };

export class TrialsScreen {
  constructor(app) { this.app = app; this.choice = 'all'; this.minutes = 1; this.points = []; this.box = el('div', { class: 'trials', onscroll: () => app.follow() }); }

  /** Предметы, у которых есть испытание. */
  get targets() {
    const { system, items } = this.app.state.forge;
    return [...items.filter(i => i.trial), system];
  }
  find(id) { return this.targets.find(i => i.id === id); }
  seconds(item) { const t = TRIALS[item.trial]; return item.trial === 'disk' ? t.seconds : item.trial === 'full' ? Math.max(this.minutes * 60, 120) : this.minutes === 1 ? t.seconds : this.minutes * 60; }

  reset() { this.outcome = null; this.stageItem(); this.render(); }

  choose(id) { this.choice = id; this.outcome = null; this.stageItem(); this.render(); }

  stageItem() {
    const run = this.app.busy, r = this.outcome;
    const item = run ? this.current() : r ? (r.batch ? this.app.state.forge.system : this.itemOf(r)) : this.find(this.choice) ?? this.targets[0];
    this.app.stage?.forge.setItem(item);
  }
  current() { const b = this.app.busy; return b && (b.kind === 'full' ? this.app.state.forge.system : this.app.state.forge.items.find(i => i.trial === b.kind && (!i.target || !b.target || i.target === b.target))); }

  start() {
    const list = this.choice === 'all' ? this.targets.filter(i => i.kind !== 'system') : [this.find(this.choice)];
    this.outcome = null; this.batch = this.choice === 'all' ? [] : null;
    this.app.run(list.map(i => ({ kind: i.trial, target: i.target || '', seconds: this.choice === 'all' ? TRIALS[i.trial].seconds : this.seconds(i) })));
  }

  render() {
    const { app } = this, busy = app.busy, all = this.targets.filter(i => i.kind !== 'system');
    const total = all.reduce((s, i) => s + TRIALS[i.trial].seconds + 9, 0);
    const row = (id, name, sub, state) => el('li', {}, el('button', { type: 'button', class: 'quest', 'aria-pressed': String(this.choice === id), disabled: !!busy, onclick: () => this.choose(id) }, el('b', {}, name), sub && el('span', {}, sub), state && el('span', { class: 'muted' }, state)));
    const condition = i => i.condition.known ? `${num(i.condition.percent)}${NB}%, ${i.condition.gradeName.toLowerCase()}` : 'не испытано';
    const picked = this.choice === 'all' ? null : this.find(this.choice), canLong = picked && picked.trial !== 'disk';
    this.left = el('aside', { class: 'quests', 'aria-label': 'Список испытаний' },
      el('h2', {}, 'Испытания'),
      el('ul', {}, row('all', 'Всё по очереди', `${num(all.length)} ${all.length < 5 ? 'испытания' : 'испытаний'}, около ${duration(total)}`),
        all.map(i => row(i.id, i.slot, i.name, condition(i))), row('system', 'Весь компьютер', 'Всё снаряжение под нагрузкой разом', this.app.state.forge.system.last && 'Прошлое: ' + when(this.app.state.forge.system.last.time))),
      canLong && el('fieldset', { class: 'lengths', disabled: !!busy }, el('legend', {}, 'Длительность'), LENGTHS.map(([m, t]) => el('label', {}, el('input', { type: 'radio', name: 'len', checked: this.minutes === m, onchange: () => { this.minutes = m; this.render(); } }), el('span', {}, m === 1 && picked.trial === 'full' ? '2 минуты' : t)))));
    this.mid = el('section', { class: 'anvil', 'aria-live': 'polite' });
    this.right = el('aside', { class: 'meters', 'aria-label': 'Показания' });
    fill(this.box, this.left, this.mid, this.right);
    this.renderMid(); this.renderRight();
    return this.box;
  }

  /** Середина экрана. Сцене нужно знать, сколько места занял текст. */
  renderMid() { this.fillMid(); requestAnimationFrame(() => this.app.layout()); }

  fillMid() {
    const { app } = this, b = app.busy;
    if (b) {
      this.bar = el('div', { class: 'bar' }, el('i', { style: { width: b.frac * 100 + '%' } }));
      this.left2 = el('span', { class: 'dim' }, clock(b.left)); this.phaseName = el('h2', {}, b.title); this.phaseNote = el('p', {}, b.note); this.readout = el('p', { class: 'readout' });
      const n = app.queue.length;
      fill(this.mid, el('div', { class: 'phase' }, el('p', { class: 'slot' }, this.current()?.name ?? TRIALS[b.kind].name, n > 0 && `, затем ещё ${n}`), this.phaseName, this.phaseNote, this.readout, el('div', { class: 'progress' }, this.bar, this.left2),
        el('button', { class: 'secondary', type: 'button', onclick: () => app.stop() }, 'Остановить')));
      return;
    }
    if (this.outcome?.batch) {
      const c = app.state.forge.system.condition;
      fill(this.mid, el('div', { class: 'phase' }, el('h2', {}, 'Всё испытано'), el('p', {}, c.known ? `Компьютер сохранил ${num(c.percent)}${NB}% заводского состояния.` : 'Показания записаны в летопись.'),
        el('div', { class: 'buttons' }, el('button', { class: 'primary', type: 'button', onclick: () => app.open('system') }, 'Открыть снаряжение'), el('button', { class: 'secondary', type: 'button', onclick: () => this.reset() }, 'К списку испытаний'))));
      return;
    }
    if (this.outcome) {
      const r = this.outcome, item = this.itemOf(r);
      fill(this.mid, el('div', { class: 'phase' }, el('h2', {}, STATUS[r.status]), el('p', {}, r.reason ? r.reason[0].toUpperCase() + r.reason.slice(1).replace(/\.$/, '') + '.' : item?.condition.known ? `${item.slot}: ${num(item.condition.percent)}${NB}% от заводского, ${item.condition.gradeName.toLowerCase()}.` : 'Показания записаны в летопись.'),
        el('div', { class: 'buttons' }, item && el('button', { class: 'primary', type: 'button', onclick: () => app.open(item.id) }, 'Открыть предмет'), el('button', { class: 'secondary', type: 'button', onclick: () => this.reset() }, 'К списку испытаний'))));
      return;
    }
    const id = this.choice, item = this.find(id), kind = id === 'all' ? 'all' : item.trial, bat = app.sample?.onBattery;
    fill(this.mid, el('div', { class: 'phase' }, el('h2', {}, id === 'all' ? 'Всё по очереди' : item.slot), el('p', {}, ABOUT[kind]),
      bat && el('p', { class: 'note' }, 'Компьютер работает от батареи. Подключите зарядку: без неё железо замедляется, и состояние определить не получится.'),
      el('button', { class: 'primary', type: 'button', onclick: () => this.start() }, 'Начать испытание'), el('p', { class: 'fine' }, 'Компьютер нагреется и зашумит. Сохраните работу и закройте тяжёлые программы.')));
  }

  itemOf(r) { const f = this.app.state.forge; return r.kind === 'full' ? f.system : f.items.find(i => i.trial === r.kind && (!i.target || !r.target || i.target === r.target || r.kind === 'gpu')); }

  /** Графики показаний: температура, частота, скорость работы. */
  charts(points, kind, rateUnit) {
    if (points.length < 2) return [];
    const inv = this.app.limits(), x0 = points[0].t, x1 = points.at(-1).t, group = [], gpu = kind === 'gpu';
    const pick = k => points.map(p => [p.t, p[k]]), has = k => points.some(p => p[k] != null), out = [], xText = t => span(t);
    const add = o => out.push(timeline({ x0, x1, group, xText, ...o }));
    if (kind === 'disk') { if (has('diskTempC')) add({ title: 'Температура накопителя', points: pick('diskTempC'), unit: '°C' }); }
    else if (gpu && has('gpuTempC')) add({ title: 'Температура видеоядра', points: pick('gpuTempC'), unit: '°C', refs: inv.gpuC ? [{ v: inv.gpuC, name: 'предел' }] : [] });
    else if (has('cpuTempC')) add({ title: 'Температура процессора', points: pick('cpuTempC'), unit: '°C', refs: inv.cpuC ? [{ v: inv.cpuC, name: 'заводской предел' }] : [] });
    const ghz = k => points.map(p => [p.t, p[k] == null ? null : p[k] / 1000]);
    if (gpu && has('gpuMHz')) add({ title: 'Частота видеоядра', points: ghz('gpuMHz'), unit: 'ГГц', dig: 2, floor: 0, refs: inv.gpuGHz ? [{ v: inv.gpuGHz, name: 'заводская' }] : [] });
    if ((kind === 'cpu' || kind === 'full') && has('cpuMHz')) add({ title: 'Частота ядер', points: ghz('cpuMHz'), unit: 'ГГц', dig: 2, floor: 0, refs: inv.baseGHz ? [{ v: inv.baseGHz, name: 'заводская база' }] : [] });
    if (gpu || kind === 'disk') if (has('rate')) add({ title: 'Скорость работы', points: pick('rate'), unit: rateUnit || '', floor: 0 });
    if (kind === 'full' && has('gpuMHz')) add({ title: 'Частота видеоядра', points: ghz('gpuMHz'), unit: 'ГГц', dig: 2, floor: 0 });
    if (has('fanRPM') && kind !== 'disk') add({ title: 'Вентилятор', points: pick('fanRPM'), unit: 'об/мин', floor: 0, height: 96 });
    return out;
  }

  renderRight() {
    const b = this.app.busy;
    if (b) { fill(this.right, el('h3', {}, 'Показания'), this.points.length > 1 ? this.charts(this.points, b.kind, b.unit) : el('p', { class: 'muted' }, 'Первые числа появятся через пару секунд.')); return; }
    if (this.outcome?.batch) {
      const { system, items } = this.app.state.forge;
      fill(this.right, el('h3', {}, 'Состояние после испытаний'), el('ul', { class: 'tally' }, [...items, system].map(i => el('li', {}, el('button', { type: 'button', onclick: () => this.app.open(i.id) },
        el('span', {}, i.slot), el('b', {}, i.condition.known ? num(i.condition.percent) + NB + '%' : 'неизвестно'), wearBar(i.condition, i.id + i.name, { height: 20 }))))));
      return;
    }
    const r = this.outcome ?? this.app.state.trials.find(t => this.choice === 'all' || (this.find(this.choice)?.trial === t.kind && (!this.find(this.choice).target || t.kind === 'gpu' || this.find(this.choice).target === t.target)));
    if (!r) { fill(this.right, el('h3', {}, 'Показания'), el('p', { class: 'muted' }, 'Здесь появятся температура, частота и скорость. Программа остановит нагрузку сама, если железо превысит заводской предел нагрева.')); return; }
    const item = this.itemOf(r), last = item?.last?.id === r.id ? item.last : null;
    fill(this.right, el('h3', {}, this.outcome ? 'Итог' : `${TRIALS[r.kind].name}, ${when(r.time)}`), last && el('dl', { class: 'lines' }, last.lines.map(l => el('div', {}, el('dt', {}, l.name), el('dd', {}, l.value, l.note && el('small', {}, l.note))))), this.charts(r.track ?? [], r.kind));
  }

  /** Живое событие испытания. */
  onEvent(e) {
    if (e.trial !== this.trial) { this.trial = e.trial; this.points = []; this.peak = 0; this.phase = null; this.stageItem(); this.render(); this.app.stage?.forge.run(true, { gpu: 12, full: 10, cpu: 20 }[e.kind] ?? 40); this.app.stage?.setEco(true); }
    if (e.phase !== this.phase) { this.phase = e.phase; this.peak = 0; if (this.phaseName) { this.phaseName.textContent = e.title; this.phaseNote.textContent = e.note ?? ''; } }
    if (this.bar) { this.bar.firstChild.style.width = e.frac * 100 + '%'; this.left2.textContent = clock(e.left); }
    const p = e.point;
    if (!p) return;
    this.points.push(p);
    this.peak = Math.max(this.peak, p.rate ?? 0);
    const temp = e.kind === 'gpu' ? p.gpuTempC ?? p.cpuTempC : e.kind === 'disk' ? p.diskTempC : p.cpuTempC;
    this.app.stage?.forge.feed({ pace: p.rate && this.peak ? p.rate / this.peak : p.cpuMHz && this.points[0]?.cpuMHz ? p.cpuMHz / Math.max(...this.points.slice(0, 12).map(q => q.cpuMHz ?? 0)) : 1, tempC: temp, errors: e.errors });
    if (this.readout) fill(this.readout, [p.rate != null && [short(p.rate) + NB + (e.unit ?? ''), 'скорость'], (e.kind === 'gpu' ? p.gpuMHz : p.cpuMHz) != null && [num((e.kind === 'gpu' ? p.gpuMHz : p.cpuMHz) / 1000, 2) + NB + 'ГГц', 'частота'], temp != null && [num(temp) + NB + '°C', 'нагрев'], [num(e.errors), 'ошибок']].filter(Boolean).map(([v, k]) => el('span', {}, el('b', {}, v), k)));
    if (this.app.screen === 'trials' && this.points.length % (this.points.length > 120 ? 5 : 2) === 0) this.renderRight();
  }

  /** Итог. more означает, что в очереди есть следующее испытание. */
  onResult(r, more) {
    this.trial = null;
    this.batch?.push(r);
    this.outcome = more ? null : this.batch?.length > 1 && r.status === 'done' ? { batch: true } : r;
    if (more) return;
    this.batch = null;
    this.app.stage?.forge.run(false); this.app.stage?.setEco(false);
    this.stageItem();
    if (this.app.screen === 'trials') this.render();
  }
}
