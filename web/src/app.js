// Главный модуль: состояние программы, экраны и связь с железом.
import { api, listen } from './api.js';
import { card } from './card.js';
import { chronicle } from './chronicle.js';
import { gpuLoad } from './gpu.js';
import { rules } from './rules.js';
import { Stage } from './scene/stage.js';
import { TrialsScreen } from './trials.js';
import { NB, colorOf, date, el, fill, num, unit } from './util.js';

const $ = id => document.getElementById(id);
const SCREENS = { gear: 'Снаряжение', trials: 'Испытания', chronicle: 'Летопись', rules: 'Как считается' };

class App {
  screen = 'gear'; selected = 'system'; queue = []; busy = null; sample = null; seenWear = new Map();

  async start() {
    this.trials = new TrialsScreen(this);
    this.frame();
    try {
      // Подписи на деталях рисуются шрифтами, поэтому сначала нужны шрифты.
      [this.state] = await Promise.all([api.state(), ...['600 40px Tektur', '40px "Kuznya Draft"', '500 20px "Golos Text"'].map(f => document.fonts.load(f, 'Жя09'))]);
    } catch (e) { this.fatal(e); return; }
    try { this.stage = new Stage($('stage'), { pick: id => this.select(id ?? 'system'), hover: id => this.mark(id), frame: () => this.place() }); }
    catch { document.body.classList.add('flat'); }
    this.stage?.setItems(this.items());
    addEventListener('hashchange', () => this.route());
    addEventListener('keydown', e => this.key(e));
    this.route();
    this.stamp();
    this.stage?.intro();
    this.events = listen({ online: on => this.online(on), sample: s => this.onSample(s), trial: e => this.onTrial(e), history: () => this.onHistory() });
    document.addEventListener('visibilitychange', () => this.awake(!!this.busy));
    if (this.state.busy) this.onTrial(this.state.busy);
  }

  items() { return [this.state.forge.system, ...this.state.forge.items]; }
  item(id) { return this.items().find(i => i.id === id); }
  limits() { const l = this.state.limits; return { cpuC: l.cpuC, baseGHz: l.baseMHz && l.baseMHz / 1000, gpuC: l.gpuC, gpuGHz: l.gpuMHz && l.gpuMHz / 1000 }; }

  // --- Рамка листа ---

  frame() {
    fill($('top'), el('a', { class: 'logo', href: '#gear' }, el('img', { src: '/icon.svg', alt: '', width: 30, height: 30 }), 'Кузня'),
      el('nav', { 'aria-label': 'Разделы' }, Object.entries(SCREENS).map(([id, name]) => el('a', { href: '#' + id, data: { id } }, name))),
      el('div', { class: 'live', id: 'live', 'aria-label': 'Показания датчиков' }));
  }

  route() {
    const id = location.hash.slice(1), next = SCREENS[id] ? id : 'gear';
    this.screen = next;
    for (const a of document.querySelectorAll('nav a')) a.toggleAttribute('aria-current', a.dataset.id === next);
    document.body.dataset.screen = next;
    document.title = next === 'gear' ? 'Кузня' : SCREENS[next] + ' — Кузня';
    this.render();
  }

  render() {
    const m = $('screen');
    if (!this.state) return;
    this.stage?.show({ gear: 'gear', trials: 'forge' }[this.screen] ?? 'off');
    if (this.screen === 'gear') { fill(m, this.tags = el('div', { class: 'tags' }), this.panel = el('aside', { class: 'panel', 'aria-label': 'Карточка предмета' })); this.renderTags(); this.renderCard(); }
    else if (this.screen === 'trials') { fill(m, this.trials.render()); this.trials.stageItem(); }
    else fill(m, this.screen === 'chronicle' ? chronicle(this) : rules(this));
    this.layout();
  }

  /** В узком окне испытания листаются, и наковальня уезжает вместе с ними. */
  follow() { $('stage').style.transform = this.screen === 'trials' && innerWidth < 900 ? `translateY(${-this.trials.box.scrollTop}px)` : ''; }

  /** Сообщает сцене, какая часть окна свободна от панелей. */
  layout() {
    if (!this.stage) return;
    this.follow();
    const top = $('top').offsetHeight + 10, bottom = $('stamp').offsetHeight + 12, narrow = innerWidth < 900;
    if (this.screen === 'gear') this.stage.setPad(narrow ? { l: 12, r: 12, t: top, b: innerHeight * .52 } : { l: 26, r: this.panel.offsetWidth + 26, t: top + 14, b: bottom + 26 });
    if (this.screen === 'trials') { const [l, m, r] = this.trials.box.children; this.stage.setPad(narrow ? { l: 12, r: 12, t: top, b: innerHeight - (m.firstChild?.offsetTop ?? innerHeight * .4) - $('top').offsetHeight + 4 } : { l: l.offsetWidth + 10, r: r.offsetWidth + 10, t: top + 6, b: bottom + (m.firstChild?.offsetHeight ?? 150) + 30 }); }
  }

  stamp() {
    const s = this.state, m = s.machine, cell = (k, v, cls) => el('div', { class: cls }, el('span', {}, k), el('b', {}, v));
    fill($('stamp'), cell('Изделие', s.forge.system.name, 'wide'), cell('Система', m.os), cell('Осмотрено', date(s.now)), cell('Каталог рынка', date(s.built)),
      el('div', { class: 'tools' }, el('button', { type: 'button', class: 'quiet', onclick: () => this.refresh(true) }, 'Осмотреть заново'), el('a', { class: 'quiet', href: '/api/export', download: '' }, 'Сохранить данные')));
  }

  online(on) { document.body.classList.toggle('offline', !on); if (!on) this.toast('Связь с программой прервалась. Если окно не оживёт, запустите «Кузню» заново.'); else if (this.wasOff) { this.refresh(); $('toast').hidden = true; } this.wasOff = !on; }

  toast(text, ms = 7000) { const t = $('toast'); t.textContent = text; t.hidden = false; clearTimeout(this.toastTimer); if (ms) this.toastTimer = setTimeout(() => { t.hidden = true; }, ms); }

  fatal(e) { fill($('screen'), el('div', { class: 'phase' }, el('h2', {}, 'Не удалось осмотреть компьютер'), el('p', {}, e.message), el('button', { class: 'primary', onclick: () => location.reload() }, 'Повторить'))); }

  // --- Снаряжение ---

  renderTags() {
    this.tagOf = new Map();
    fill(this.tags, this.items().map(i => {
      const c = i.condition, b = el('button', { type: 'button', class: 'tag', data: { id: i.id }, 'aria-pressed': String(this.selected === i.id), style: { '--rarity': colorOf(i) }, onclick: () => this.select(i.id), onfocus: () => this.stage?.hover(i.id), onblur: () => this.stage?.hover(null) },
        el('span', { class: 'tag-slot' }, i.slot), el('b', {}, i.rating ? `${i.rating.rarityName}, ${i.rating.class}` : 'Неопознанное'), el('span', { class: 'tag-wear' }, el('i', { style: { '--p': c.known ? c.percent + '%' : '0%' } }), c.known ? num(c.percent) + NB + '%' : 'не испытано'));
      b.addEventListener('pointerenter', () => this.stage?.hover(i.id)); b.addEventListener('pointerleave', () => this.stage?.hover(null));
      this.tagOf.set(i.id, b);
      return b;
    }));
    this.place();
  }

  /** Ставит подписи рядом с предметами. Вызывается после каждого кадра. */
  place() {
    if (this.screen !== 'gear' || !this.stage || !this.tagOf) return;
    const right = this.stage.w - this.stage.pad.r + 8, zoomed = this.selected !== 'system' && this.zoom;
    for (const [id, b] of this.tagOf) {
      const a = this.stage.anchor(id);
      if (!a) continue;
      const out = zoomed || a.x < -40 || a.x > right - 60 || a.y < 40 || a.y > this.stage.h - 30;
      b.style.transform = `translate(${a.x.toFixed(1)}px, ${a.y.toFixed(1)}px)`;
      b.style.opacity = out ? 0 : a.shown; b.style.pointerEvents = out || a.shown < .5 ? 'none' : '';
    }
  }

  mark(id) { for (const [i, b] of this.tagOf ?? []) b.classList.toggle('hot', i === id); }

  /** Выбирает предмет. Второй щелчок по выбранному возвращает общий вид. */
  select(id, { zoom = id !== 'system' } = {}) {
    if (id === this.selected && this.zoom === zoom) return;
    this.selected = id; this.zoom = zoom;
    this.stage?.compare(false);
    this.stage?.select(zoom ? id : null);
    if (this.screen !== 'gear') return;
    for (const [i, b] of this.tagOf) b.setAttribute('aria-pressed', String(i === id));
    this.renderCard();
    this.panel.scrollTop = 0;
  }

  open(id) { this.trials.outcome = null; this.screen = 'gear'; location.hash = 'gear'; this.route(); this.select(id); }

  renderCard() {
    const i = this.item(this.selected) ?? this.state.forge.system, all = this.items(), at = all.indexOf(i), go = d => this.select(all[(at + d + all.length) % all.length].id);
    const from = this.seenWear.get(i.id) ?? 100;
    if (i.condition.known) this.seenWear.set(i.id, i.condition.percent);
    const fresh = !this.state.trials.length && i.id === 'system';
    fill(this.panel, el('div', { class: 'pager' }, el('button', { type: 'button', class: 'quiet', onclick: () => go(-1), 'aria-label': 'Предыдущий предмет' }, '‹'), el('span', {}, `${num(at + 1)} из ${num(all.length)}`), el('button', { type: 'button', class: 'quiet', onclick: () => go(1), 'aria-label': 'Следующий предмет' }, '›'), this.selected !== 'system' && el('button', { type: 'button', class: 'quiet end', onclick: () => this.select('system') }, 'Всё снаряжение')),
      fresh && el('div', { class: 'welcome' }, el('p', {}, 'Износ процессора, видеоядра и памяти виден только в деле. Испытайте их один раз, и карточки заполнятся.'), el('button', { type: 'button', class: 'primary', disabled: !!this.busy, onclick: () => { this.trials.choice = 'all'; location.hash = 'trials'; } }, 'Перейти к испытаниям')),
      card(i, { busy: !!this.busy, from, onTrial: x => this.goTrial(x), onCompare: this.stage && this.zoom ? on => this.stage.compare(on) : null }),
      this.state.gaps.length > 0 && i.id === 'system' && el('section', { class: 'gaps' }, el('h3', {}, 'Чего узнать не удалось'), el('ul', {}, this.state.gaps.map(g => el('li', {}, el('b', {}, g.what), ' ', g.why + '.', g.fix && ' ' + g.fix + '.')))));
  }

  goTrial(item) { this.trials.choice = item.id; this.trials.outcome = null; location.hash = 'trials'; }

  key(e) {
    if (e.target.matches?.('input, textarea, select') || e.metaKey || e.ctrlKey || e.altKey || this.screen !== 'gear') return;
    const all = this.items(), at = all.findIndex(i => i.id === this.selected);
    if (e.key === 'Escape') this.select('system');
    else if (e.key === 'ArrowRight') this.select(all[(at + 1) % all.length].id);
    else if (e.key === 'ArrowLeft') this.select(all[(at - 1 + all.length) % all.length].id);
    else return;
    e.preventDefault();
  }

  // --- Данные ---

  async refresh(force = false) {
    try { this.state = await (force ? api.refresh() : api.state()); } catch (e) { this.toast(e.message); return; }
    this.stage?.setItems(this.items());
    this.stamp(); this.render();
    if (force) this.toast('Железо осмотрено заново.', 2500);
  }

  /** Журнал включений читается дольше остального и приходит вдогонку. */
  async onHistory() {
    try { this.state = await api.state(); } catch { return; }
    if (this.screen === 'chronicle') this.render();
  }

  onSample(s) {
    this.sample = s;
    const cells = [['процессор', [unit(s.cpuTempC, 0, '°C'), s.cpuLoad != null && num(s.cpuLoad) + NB + '%'], s.cpuTempC != null || s.cpuLoad != null], ['видеоядро', [s.gpuTempC != null && unit(s.gpuTempC, 0, '°C'), s.gpuLoad != null && num(s.gpuLoad) + NB + '%'], s.gpuLoad != null || s.gpuTempC != null], ['память', [num(s.ramUsed) + NB + '%'], s.ramUsed != null], ['накопитель', [unit(s.diskTempC, 0, '°C')], s.diskTempC != null]];
    fill($('live'), cells.filter(c => c[2]).map(([k, v]) => el('span', {}, k, ' ', el('b', {}, v.filter(x => x && x !== '—').join(', ')))));
  }

  // --- Испытания ---

  async run(list) { this.queue = list.slice(1); await this.launch(list[0]); }

  async launch(o) {
    try { await api.start(o); }
    catch (e) { this.queue = []; this.toast(e.message); this.render(); }
  }

  stop() { this.queue = []; api.stop().catch(e => this.toast(e.message)); }

  onTrial(e) {
    if (e.result) { this.finish(e.result); return; }
    const first = !this.busy;
    this.busy = e;
    if (first) this.awake(true);
    this.onPoint(e.point);
    if (first && this.screen === 'gear') this.renderCard();
    this.trials.onEvent(e);
    if ((e.phase === 'gpu' || e.phase === 'all') && this.gpuTrial !== e.trial) this.paintGPU(e);
  }

  onPoint(p) { if (p) this.onSample({ cpuTempC: p.cpuTempC, gpuTempC: p.gpuTempC, gpuLoad: p.gpuLoad, diskTempC: p.diskTempC, cpuLoad: null, ramUsed: null, onBattery: this.sample?.onBattery }); }

  async finish(r) {
    this.busy = null; this.gpuAbort?.abort();
    await this.refresh();
    if (r.status !== 'done') this.queue = [];
    const next = this.queue.shift();
    this.trials.onResult(r, !!next);
    if (next) await this.launch(next);
    else if (this.screen !== 'trials') this.toast('Испытание окончено, карточки обновлены.');
    if (!this.busy) this.awake(false);
  }

  /** Не даёт экрану погаснуть, пока идёт испытание: следом система усыпила бы компьютер. Скрытому окну браузер этого не разрешает, поэтому при возвращении окна просьба повторяется. */
  async awake(on) {
    this.wantAwake = on;
    if (on && !document.hidden && (!this.wake || this.wake.released)) this.wake = await navigator.wakeLock?.request('screen').catch(() => null);
    if (!this.wantAwake) { this.wake?.release(); this.wake = null; }
  }

  /** Нагружает видеоядро. Если окон несколько, работает только одно. */
  async paintGPU(e) {
    this.gpuTrial = e.trial;
    const abort = this.gpuAbort = new AbortController(), send = r => api.gpu({ trial: e.trial, ...r });
    const work = async () => {
      try {
        const own = this.state.forge.items.find(i => i.id === e.target)?.look.form === 'die';
        const out = await gpuLoad({ seconds: e.seconds, power: own ? 'low-power' : 'high-performance', signal: abort.signal, onReport: r => send(r).catch(() => abort.abort()) });
        if (!abort.signal.aborted) await send({ ...out, done: true });
      } catch (err) { if (!abort.signal.aborted) await send({ error: err.message }).catch(() => {}); }
    };
    if (navigator.locks) await navigator.locks.request('gpu', { ifAvailable: true }, lock => lock ? work() : undefined); else await work();
  }

  async setCollector(box) {
    box.disabled = true;
    try { const r = await api.collector(box.checked); this.state.collector = r; this.toast(r.enabled ? 'Статистика теперь собирается и при закрытом окне.' : 'Фоновый сбор выключен.', 3500); }
    catch (e) { box.checked = !box.checked; this.toast(e.message); }
    box.disabled = false;
  }
}

const app = new App();
window.kuznya = app; // для проверок
addEventListener('resize', () => app.layout());
app.start();
