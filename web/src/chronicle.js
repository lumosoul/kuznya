// Летопись: когда и как пользуются компьютером, как меняется износ и чем
// закончились испытания.
import { TRIALS } from './card.js';
import { columns, timeline, weekClock } from './charts.js';
import { NB, bytes, count, date, day, el, num, short, span, unit, when } from './util.js';

const STATUS = { done: 'пройдено', stopped: 'остановлено', overheat: 'перегрев', failed: 'не удалось' };

const summary = (u, reading) => {
  if (reading) return 'Читаю журнал включений…';
  if (!u.sessions) return 'Журналы системы не хранят историю включений.';
  const parts = [`С ${date(u.since)} компьютер включали и будили ${count(u.sessions, 'раз', 'раза', 'раз')}, и он проработал ${count(Math.round(u.hours), 'час', 'часа', 'часов')}.`];
  if (u.perDay != null) parts.push(`В среднем это ${span(u.perDay * 3600)} в день, а самый долгий сеанс длился ${span(u.longest * 3600)}.`);
  if (u.crashes) parts.push(`${count(u.crashes, 'раз', 'раза', 'раз')} питание пропадало без завершения работы.`);
  return parts.join(' ');
};

/** День по местному времени в том же виде, в каком его присылает программа. */
const isoDay = t => { const d = new Date(t); return [d.getFullYear(), d.getMonth() + 1, d.getDate()].map(n => String(n).padStart(2, '0')).join('-'); };

const result = r => {
  if (r.status !== 'done') return r.reason || '';
  const c = r.cpu, g = r.gpu, m = r.ram, d = r.disk;
  switch (r.kind) {
    case 'cpu': return [c.peakMHz && `${num(c.peakMHz / 1000, 2)}${NB}ГГц на одном ядре`, c.sustainedMHz && `${num(c.sustainedMHz / 1000, 2)}${NB}ГГц на всех`, `ошибок ${num(c.errors)}`].filter(Boolean).join(', ');
    case 'gpu': return `${short(g.endRate)}${NB}млрд операций/с, кадров с ошибками ${num(g.artifacts)}`;
    case 'ram': return `чтение ${short(m.readGBs)}${NB}ГБ/с, проверено ${bytes(m.checked)}, неверных слов ${num(m.errors)}`;
    case 'disk': return `чтение ${unit(d.seqRead, 0, 'МБ/с')}, запись ${unit(d.seqWrite, 0, 'МБ/с')}, искажений ${num(d.mismatches)}`;
  }
  return `ошибок: процессор ${num(c?.errors ?? 0)}, память ${num(m?.errors ?? 0)}, накопитель ${num(d?.mismatches ?? 0)}` + (g ? `, видеоядро ${num(g.artifacts)}` : '');
};

/** Как нагружен компьютер: только по дням, за которыми наблюдала сама программа. */
function burden(days) {
  const sum = f => days.reduce((a, d) => a + f(d), 0), seconds = sum(d => d.load.n), hot = Math.max(...days.filter(d => d.temp.n > 0).map(d => d.temp.max));
  const rows = [['Средняя загрузка процессора', num(sum(d => d.load.avg * d.load.n) / seconds) + NB + '%'], ['Под заметной нагрузкой', span(sum(d => d.active) * 3600)], hot > 0 && ['Самый сильный нагрев процессора', num(hot) + NB + '°C'],
    sum(d => d.rd) > 0 && ['Прочитано с накопителей', bytes(sum(d => d.rd))], sum(d => d.wr) > 0 && ['Записано на накопители', bytes(sum(d => d.wr))]];
  return el('section', {}, el('h3', {}, 'Как компьютер нагружен'), el('dl', { class: 'lines' }, rows.filter(Boolean).map(([k, v]) => el('div', {}, el('dt', {}, k), el('dd', {}, v)))), el('p', { class: 'fine' }, `Программа наблюдала ${span(seconds)} за ${count(days.length, 'день', 'дня', 'дней')}.`));
}

/** Как менялся износ устройства. Показывается, когда есть что сравнить. */
function wearHistory(app) {
  const out = [], T = d => +new Date(d) / 864e5;
  for (const item of app.state.forge.items) {
    const h = app.state.wear?.[item.id] ?? [];
    if (h.length < 2) continue;
    const x0 = T(h[0].t), x1 = T(h.at(-1).t), xText = t => day(t * 864e5);
    if (item.kind === 'battery' && h.some(w => w.fullWh != null)) out.push(el('div', {}, timeline({ title: `${item.name}, ёмкость`, points: h.map(w => [T(w.t), w.fullWh]), unit: 'Вт·ч', dig: 1, x0, x1, xText })));
    else if (h.some(w => w.written != null)) out.push(el('div', {}, timeline({ title: `${item.name}, записано всего`, points: h.map(w => [T(w.t), w.written == null ? null : w.written / 1e12]), unit: 'ТБ', dig: 1, x0, x1, xText })));
  }
  return out;
}

export function chronicle(app) {
  const s = app.state, u = s.usage, days = u.days, watched = days.filter(d => d.load.n > 0);
  const byDay = d => [[span(d.hours * 3600), 'включён'], ...(d.load.n > 0 ? [[num(d.load.avg) + NB + '%', 'средняя загрузка']] : []), ...(d.temp.n > 0 ? [[num(d.temp.max) + NB + '°C', 'самый сильный нагрев']] : []), ...(d.wr > 0 ? [[bytes(d.wr), 'записано на диск']] : [])];
  const wear = wearHistory(app), T = d => +new Date(d.date) / 864e5;
  const toggle = el('input', { type: 'checkbox', id: 'collector', checked: s.collector.enabled, onchange: e => app.setCollector(e.target) });
  const temps = watched.filter(d => d.temp.n > 0).length > 1 && timeline({ title: 'Самый сильный нагрев процессора за день', points: days.map(d => [T(d), d.temp.n > 0 ? d.temp.max : null]), unit: '°C', x0: T(days[0]), x1: T(days.at(-1)), xText: t => day(t * 864e5), height: 150 });
  return el('div', { class: 'pages' },
    el('div', { class: 'page' },
      el('h2', {}, 'Летопись'), el('p', { class: 'lead' }, summary(u, s.reading)),
      u.sessions > 0 && [
        el('section', {}, el('h3', {}, 'Часы работы за 30 дней'), columns(days, { value: d => d.hours, max: Math.max(...days.map(d => d.hours), 4), label: 'Часы работы по дням', since: isoDay(u.since), rows: d => [day(d.date), ...byDay(d)] })),
        el('section', {}, el('h3', {}, 'Когда компьютер бывает включён'), weekClock(u.clock), el('p', { class: 'fine legend' }, 'Реже ', [.08, .3, .5, .7, .9].map(v => el('i', { style: { '--v': v } })), ' чаще')),
        el('details', {}, el('summary', {}, 'Те же данные таблицей'), el('table', {}, el('thead', {}, el('tr', {}, ['День', 'Включён', 'Загрузка', 'Нагрев', 'Записано'].map(t => el('th', { scope: 'col' }, t)))), el('tbody', {}, days.filter(d => d.hours > 0).reverse().map(d => el('tr', {}, el('td', {}, day(d.date)), el('td', {}, span(d.hours * 3600)), el('td', {}, d.load.n > 0 ? num(d.load.avg) + NB + '%' : '—'), el('td', {}, d.temp.n > 0 ? num(d.temp.max) + NB + '°C' : '—'), el('td', {}, d.wr > 0 ? bytes(d.wr) : '—'))))))],
      watched.length > 0 && burden(watched), temps && el('section', {}, temps), wear.length > 0 && el('section', {}, el('h3', {}, 'Износ со временем'), wear)),
    el('div', { class: 'page side' },
      el('section', {}, el('h3', {}, 'Сбор статистики в фоне'), el('label', { class: 'switch', for: 'collector' }, toggle, el('span', {}, 'Записывать загрузку и нагрев всегда')),
        el('p', { class: 'fine' }, 'Пока выключено, загрузка и температура записываются только при открытом окне. В фоне программа раз в 15 секунд снимает датчики и не мешает работе. Данные остаются на этом компьютере: ', el('span', { class: 'path' }, s.dataDir), '.')),
      el('section', {}, el('h3', {}, 'Испытания'), s.trials.length ? el('ol', { class: 'log' }, s.trials.slice(0, 24).map(r => el('li', { class: r.status }, el('div', {}, el('b', {}, TRIALS[r.kind].name), el('span', { class: 'muted' }, when(r.time))), el('p', {}, STATUS[r.status] + (result(r) ? ': ' + result(r) : ''))))) : el('p', { class: 'muted' }, 'Пока ни одного. Начните с испытания «Всё по очереди».'))));
}
