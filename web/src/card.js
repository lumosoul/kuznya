// Карточка предмета. Два блока оценок намеренно разделены: первый говорит о
// модели среди всех на рынке, второй — об этом экземпляре против нового.
import { gauge, marketCurve, wearBar } from './charts.js';
import { NB, RARITIES, colorOf, count, el, num, when } from './util.js';

export const KINDS = {
  cpu: ['моделей процессоров', 'типичного процессора', 'мощнее', 'слабее', 'Мощность'], gpu: ['моделей видеокарт и видеоядер', 'типичной видеокарты', 'мощнее', 'слабее', 'Мощность'],
  ram: ['комплектов памяти', 'типичной памяти', 'быстрее', 'медленнее', 'Скорость'], storage: ['моделей накопителей', 'типичного накопителя', 'быстрее', 'медленнее', 'Скорость'],
  battery: ['моделей аккумуляторов', 'типичного аккумулятора', 'вместительнее', 'меньше', 'Ёмкость'], system: ['компьютеров', 'типичного компьютера', 'мощнее', 'слабее', 'Мощность'],
};
export const CLASSES = {
  S: 'вершина рынка', A: 'почти вершина', B: 'высокий уровень', C: 'средний уровень и чуть выше', D: 'ниже среднего', E: 'низкий уровень', F: 'самый низ рынка',
};
export const TRIALS = {
  cpu: { name: 'Процессор', seconds: 60 }, gpu: { name: 'Видеоядро', seconds: 45 }, ram: { name: 'Память', seconds: 30 }, disk: { name: 'Накопитель', seconds: 10 }, full: { name: 'Весь компьютер', seconds: 180 },
};

/** Клеймо класса: головка болта на чертеже, с осевыми линиями. */
export function classMark(item, size = 74) {
  const r = item?.rating, c = r ? colorOf(item) : '#86A5C4', pt = (k, a) => `${(50 + k * Math.sin(a * Math.PI / 3)).toFixed(1)},${(50 - k * Math.cos(a * Math.PI / 3)).toFixed(1)}`;
  const hex = [0, 1, 2, 3, 4, 5].map(i => pt(40, i)).join(' ');
  const s = (t, p, ...x) => el('svg:' + t, p, ...x);
  return s('svg', { class: 'mark', viewBox: '0 0 100 100', width: size, height: size, role: 'img', 'aria-label': r ? `Класс ${r.class}: ${CLASSES[r.class]}` : 'Класс не определён' },
    s('path', { d: 'M50 0V100M0 50H100', class: 'axisline' }), s('polygon', { points: hex, fill: '#0C2440', stroke: c, 'stroke-width': 4, 'stroke-linejoin': 'round' }),
    s('circle', { cx: 50, cy: 50, r: 31, fill: 'none', stroke: c, 'stroke-width': 1, 'stroke-opacity': .6 }),
    s('text', { x: 50, y: 65, 'text-anchor': 'middle', class: 'mark-letter', fill: c }, r?.class ?? '?'));
}

/** Ступени редкости: шесть гранёных меток, заполнены до нынешней. */
export function pips(rarity) {
  const n = RARITIES.indexOf(rarity) + 1;
  return el('span', { class: 'pips', 'aria-hidden': 'true' }, RARITIES.map((_, i) => el('i', { class: i < n ? 'on' : '' })));
}

const cap = s => s[0].toUpperCase() + s.slice(1);
const times = (r, kind) => {
  const t = r.timesMedian, [, who, more, less, what] = KINDS[kind];
  if (t > .95 && t < 1.05) return `${what} на уровне ${who}.`;
  const k = t >= 1 ? t : 1 / t, q = k < 9.95 ? Math.round(k * 10) / 10 : Math.round(k), word = num(q, q % 1 ? 1 : 0), whole = q % 1 === 0;
  const form = !whole || ([2, 3, 4].includes(q % 10) && !(q % 100 > 11 && q % 100 < 15)) ? 'раза' : 'раз';
  return `В ${word}${NB}${form} ${t >= 1 ? more : less} ${who}.`;
};

/** Доля рынка слабее предмета. Округляем вниз: 84,9 % — это ещё не 85 %. */
const place = (r, kind) => {
  const [, , more, less] = KINDS[kind], p = r.percentile * 100, d = p < 1 || p > 98 ? 1 : 0, v = Math.floor(p * 10 ** d + 1e-9) / 10 ** d;
  return v > 0 ? `${cap(more)} ${num(v, v % 1 ? 1 : 0)}${NB}%` : `${cap(less)} почти всех`;
};

const table = (title, rows) => rows.length > 0 && el('section', { class: 'spec' }, el('h3', {}, title),
  el('dl', {}, rows.map(r => el('div', {}, el('dt', {}, r.name), el('dd', {}, r.value, r.note && el('small', {}, r.note))))));

/** Собирает карточку. */
export function card(item, { onTrial, onCompare, busy, from }) {
  const r = item.rating, c = item.condition, color = colorOf(item), t = TRIALS[item.trial];
  const peers = r && (r.below.length || r.above.length) ? el('p', { class: 'fine' },
    r.above.length > 0 && [`Чуть ${KINDS[item.kind][2]}: `, r.above.map(p => p.name).join(', '), '. '], r.below.length > 0 && [`Чуть ${KINDS[item.kind][3]}: `, r.below.map(p => p.name).reverse().join(', '), '.']) : null;
  const root = el('article', { class: 'card', style: { '--rarity': color }, 'aria-label': item.name });
  const compare = c.known && c.percent < 99.5 && onCompare && el('button', { class: 'quiet', type: 'button', 'aria-pressed': 'false', onclick: e => {
    const on = e.currentTarget.getAttribute('aria-pressed') !== 'true';
    e.currentTarget.setAttribute('aria-pressed', String(on)); e.currentTarget.textContent = on ? 'Показать как сейчас' : 'Показать новым с завода'; onCompare(on);
  } }, 'Показать новым с завода');
  root.append(...[
    el('header', { class: 'card-head' },
      el('div', { class: 'card-title' }, el('p', { class: 'slot' }, item.slot), el('h2', {}, item.name), item.title && el('p', { class: 'muted' }, item.title),
        r ? el('p', { class: 'rarity' }, pips(r.rarity), r.rarityName) : el('p', { class: 'rarity none' }, 'Место на рынке неизвестно')),
      classMark(item)),
    el('section', { class: 'market' },
      el('div', { class: 'section-head' }, el('h3', {}, 'Место на рынке'), el('p', { class: 'fine' }, item.kind === 'system' ? 'Зависит только от мощности' : 'Зависит только от модели')),
      r ? [marketCurve(r, color, item.kind === 'system' ? 'индекс ' : ''), el('p', {}, el('b', {}, place(r, item.kind)), ` из ${num(r.count)} ${KINDS[item.kind][0]}. `, times(r, item.kind), ` Класс ${r.class}: ${CLASSES[r.class]}.`), peers, el('p', { class: 'fine' }, r.source + '.')]
        : el('p', { class: 'note' }, item.ratingGap)),
    el('section', { class: 'wear' },
      el('div', { class: 'section-head' }, el('h3', {}, 'Состояние'), el('p', { class: 'fine' }, item.kind === 'system' ? 'Зависит только от износа деталей' : 'Зависит только от вашего экземпляра')),
      el('div', { class: 'wear-row' }, wearBar(c, item.id + item.name, { from }), el('p', { class: 'grade' }, c.known ? [el('b', {}, num(c.percent) + NB + '%'), ' ', c.gradeName.toLowerCase()] : 'не испытано')),
      item.conditionGap && el('p', { class: 'note' }, item.conditionGap), compare, c.readings.map(gauge)),
    t && el('div', { class: 'act' },
      el('button', { class: 'primary', type: 'button', disabled: busy, onclick: () => onTrial(item) }, item.last ? 'Испытать ещё раз' : 'Испытать'),
      el('p', { class: 'fine' }, busy ? 'Идёт другое испытание' : item.last ? 'Прошлое испытание было ' + when(item.last.time) : `Займёт около ${duration(t.seconds)}`)),
    item.advice.length > 0 && el('section', { class: 'advice' }, el('h3', {}, 'Что стоит сделать'), el('ul', {}, item.advice.map(a => el('li', { class: a.level }, a.text)))),
  ].filter(Boolean));
  for (const x of [table('Наработка', item.usage), table('Характеристики', item.stats), item.last && table('Последнее испытание', item.last.lines)]) if (x) root.append(x);
  return root;
}

export const duration = s => s < 60 ? 'минуты' : s < 90 ? 'минуты' : count(Math.round(s / 60), 'минуты', 'минут', 'минут');
