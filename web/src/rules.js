// Как считается: наглядное доказательство, что две оценки независимы, и все
// пороги с источниками данных.
import { CLASSES, classMark, pips } from './card.js';
import { wearBar } from './charts.js';
import { NB, RARITY, clamp, date, el, fill, num } from './util.js';

/** Рынок процессоров, восстановленный по кривой плотности. */
function sampler(r) {
  const { lo, hi, density: d } = r.curve, span = Math.log(hi / lo), sum = d.reduce((a, b) => a + b, 0), cdf = [0];
  d.forEach(q => cdf.push(cdf.at(-1) + q / sum));
  const share = v => { const x = clamp(Math.log(v / lo) / span) * d.length, i = Math.min(Math.floor(x), d.length - 1); return cdf[i] + (cdf[i + 1] - cdf[i]) * (x - i); };
  const level = q => { let i = cdf.findIndex(c => c >= q); i = Math.max(i, 1); return lo * Math.exp(span * (i - 1 + (q - cdf[i - 1]) / Math.max(cdf[i] - cdf[i - 1], 1e-9)) / d.length); };
  return { share, level, median: r.median, top: level(.995), bottom: level(.005) };
}

function demo(rules, r) {
  const m = sampler(r), out = el('div', { class: 'demo-item' }), last = { wear: 72, q: .7 };
  const step = (list, v) => list.reduce((a, s) => v >= s.from ? s : a, list[0]);
  const paint = animate => {
    const v = m.level(last.q), rarity = step(rules.rarity, m.share(v)), d = Math.log(v / m.median), pos = clamp(d / (d < 0 ? Math.log(m.median / m.bottom) : Math.log(m.top / m.median)), -1, 1), cls = step(rules.class, pos);
    const item = { rating: { class: cls.id, rarity: rarity.id } }, grade = step(rules.grade, last.wear);
    out.style.setProperty('--rarity', RARITY[rarity.id]);
    fill(out, el('div', { class: 'demo-head' }, classMark(item, 92), el('div', {}, el('p', { class: 'rarity big' }, rarity.name), pips(rarity.id), el('p', { class: 'muted' }, `Сильнее ${num(Math.floor(m.share(v) * 100 + 1e-9))}${NB}% процессоров, ${CLASSES[cls.id]}`))),
      wearBar({ known: true, percent: last.wear }, 'демо', { animate: false }), el('p', { class: 'grade' }, el('b', {}, num(last.wear) + NB + '%'), ' ', grade.name.toLowerCase()));
  };
  const slider = (label, note, value, set) => el('label', { class: 'slider' }, el('b', {}, label), el('input', { type: 'range', min: 0, max: 100, value, style: { '--p': value + '%' }, oninput: e => { e.target.style.setProperty('--p', e.target.value + '%'); set(+e.target.value); paint(); } }), el('span', { class: 'fine' }, note));
  paint();
  return el('section', { class: 'demo' }, el('div', {}, slider('Мощность модели', 'Меняет класс и редкость. Состояние остаётся прежним.', 70, v => { last.q = clamp(v / 100, .001, .999); }), slider('Износ экземпляра', 'Меняет состояние. Класс и редкость остаются прежними.', 28, v => { last.wear = 100 - v; })), out);
}

const pct = v => num(v * 100) + NB + '%';

export function rules(app) {
  const { rules: R, sources, built } = app.state;
  const next = (list, i) => list[i + 1]?.from;
  return el('div', { class: 'pages rules' },
    el('div', { class: 'page' },
      el('h2', {}, 'Как считается'),
      el('p', { class: 'lead' }, 'У каждого предмета две оценки, и они не влияют друг на друга. Изношенная мощная деталь остаётся редкой, а новая слабая не становится редкой оттого, что она новая.'),
      demo(R, R.example),
      el('section', {}, el('h3', {}, 'Редкость: сколько моделей на рынке слабее'), el('p', {}, 'Программа берёт производительность модели и считает, какую долю рынка она обходит. Ни возраст, ни температура, ни износ в расчёт не входят, поэтому у двух одинаковых деталей редкость всегда одинакова.'),
        el('ul', { class: 'steps' }, R.rarity.map((s, i) => el('li', { style: { '--rarity': RARITY[s.id] } }, pips(s.id), el('b', {}, s.name), el('span', {}, next(R.rarity, i) ? `от ${pct(s.from)} до ${pct(next(R.rarity, i))}` : `от ${pct(s.from)}`))))),
      el('section', {}, el('h3', {}, 'Класс: насколько модель мощнее типичной'), el('p', {}, 'Класс показывает расстояние до середины рынка по логарифмической шкале: C начинается ровно с типичной модели, S занимает верхнюю четверть пути до самых мощных.'),
        el('ul', { class: 'steps classes' }, [...R.class].reverse().map(c => el('li', {}, el('b', { class: 'letter' }, c.id), el('span', {}, CLASSES[c.id]))))),
      el('section', {}, el('h3', {}, 'Состояние: ваш экземпляр против нового с завода'), el('p', {}, 'Каждый показатель делится на заводское значение с учётом допуска. Деталь изношена настолько, насколько изношен худший из них. Состояние всего компьютера — среднее гармоническое состояний деталей: слабая тянет вниз сильнее, чем крепкие вытягивают вверх. Кончившийся ресурс ещё не поломка: пока накопитель работает без ошибок, он не хуже «ветхого».'),
        el('ul', { class: 'steps grades' }, [...R.grade].reverse().map((g, i, a) => el('li', {}, wearBar({ known: true, percent: i ? (g.from + a[i - 1].from) / 2 : 100 }, g.id, { height: 18, animate: false }), el('b', {}, g.name), el('span', {}, i ? `от ${num(g.from)}${NB}%` : `от ${num(g.from)}${NB}% до ${100}${NB}%`)))))),
    el('div', { class: 'page side' },
      el('section', {}, el('h3', {}, 'Что с чем сравнивается'), el('dl', { class: 'versus' }, [
        ['Процессор', 'частота одного ядра против предельной по паспорту, частота прогретых ядер против базовой, ошибки вычислений против нуля'],
        ['Видеоядро', 'частота под нагрузкой против предела, заданного заводом; испорченные кадры против нуля'],
        ['Память', 'неверные биты против нуля, скорость чтения против теоретической'],
        ['Накопитель', 'остаток ресурса и запасных блоков против полного, ошибки против нуля, скорость против паспорта'],
        ['Аккумулятор', 'нынешняя ёмкость против заводской'],
      ].map(([a, b]) => el('div', {}, el('dt', {}, a), el('dd', {}, b)))), el('p', { class: 'fine' }, 'Помехи программа не выдаёт за износ. Если частоту сдержали батарея, настройка, чужая нагрузка или слабое питание, показатель не засчитывается, а причина пишется в карточке.')),
      el('section', {}, el('h3', {}, 'Откуда данные о рынке'), el('p', { class: 'fine' }, `Каталог встроен в программу, собран ${date(built)} и работает без интернета.`), el('ul', { class: 'sources' }, sources.map(s => el('li', {}, el('b', {}, s.name), el('p', {}, s.use), el('p', { class: 'fine' }, [s.url, s.license, s.records > 0 && `записей: ${num(s.records)}`].filter(Boolean).join(', '))))),
        el('p', { class: 'fine' }, 'Лицензии чужого кода и шрифтов лежат в файле ', el('a', { href: '/licenses.txt', target: '_blank' }, 'licenses.txt'), '.'))));
}
