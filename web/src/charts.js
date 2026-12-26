// Графики на SVG. Цвет в них означает только редкость, всё остальное
// нарисовано мелом: линии, штриховка, размерные стрелки.
import { NB, clamp, el, fill, lerp, num, put, random, short, tween, unit } from './util.js';

const s = (tag, props, ...c) => el('svg:' + tag, props, ...c);
const font = { draft: 'dim', text: 'lbl' };

/** Перерисовывает график под ширину места. */
export function responsive(render, cls = 'chart') {
  const box = el('div', { class: cls });
  let last = 0;
  const draw = () => { const w = Math.round(box.clientWidth); if (w > 20 && w !== last) { last = w; fill(box, render(w)); } };
  new ResizeObserver(draw).observe(box);
  box.redraw = () => { last = 0; draw(); };
  return box;
}

// --- Подсказка ---

const tipBox = () => document.getElementById('tip');
export const tip = {
  show(x, y, ...rows) {
    const t = tipBox();
    fill(t, rows.map(r => Array.isArray(r) ? el('div', { class: 'tip-row' }, el('b', {}, r[0]), ' ', el('span', {}, r[1])) : el('div', { class: 'tip-head' }, r)));
    t.hidden = false;
    const b = t.getBoundingClientRect();
    t.style.left = clamp(x + 14, 6, innerWidth - b.width - 6) + 'px';
    t.style.top = (y - b.height - 12 < 6 ? y + 18 : y - b.height - 12) + 'px';
  },
  hide() { tipBox().hidden = true; },
};
/** Вешает подсказку на знак графика: и для мыши, и для клавиатуры. */
function tipOn(node, ...rows) {
  node.addEventListener('pointermove', e => tip.show(e.clientX, e.clientY, ...rows));
  node.addEventListener('pointerleave', tip.hide);
  node.addEventListener('focus', () => { const b = node.getBoundingClientRect(); tip.show(b.left + b.width / 2, b.top, ...rows); });
  node.addEventListener('blur', tip.hide);
  return node;
}

// --- Место на рынке ---

const marks = v => v >= 10000 ? num(Math.round(v / 1000)) + NB + 'тыс.' : short(v);

/** Кривая рынка: слева слабые модели, справа мощные. */
export function marketCurve(r, color, prefix = '') {
  return responsive(w => {
    const own = r.mine != null && r.basis !== 'measured', h = own ? 144 : 126, top = 30, base = 104, { lo, hi, density: d } = r.curve, span = Math.log(hi / lo) || 1;
    const X = v => clamp(Math.log(v / lo) / span) * (w - 2) + 1, Y = q => base - q * (base - top);
    const at = q => { const i = clamp(q, 0, 1) * (d.length - 1), k = Math.floor(i); return lerp(d[k], d[Math.min(k + 1, d.length - 1)], i - k); };
    const x = X(r.perf), pts = d.map((q, i) => [i / (d.length - 1) * (w - 2) + 1, Y(q)]);
    const y = Y(at((x - 1) / (w - 2)));
    const path = p => p.map(([a, b], i) => (i ? 'L' : 'M') + a.toFixed(1) + ' ' + b.toFixed(1)).join('');
    const left = [...pts.filter(p => p[0] < x), [x, y]], right = [[x, y], ...pts.filter(p => p[0] > x)];
    const anchor = q => q < w * .22 ? 'start' : q > w * .78 ? 'end' : 'middle';
    const mx = X(r.median), u = r.unit ? NB + r.unit : '';
    const sum = d.reduce((a, b) => a + b, 0), cdf = []; d.reduce((a, b, i) => cdf[i] = a + b / sum, 0);
    const g = s('svg', { width: w, height: h, role: 'img', 'aria-label': `Распределение рынка. Предмет сильнее ${num(Math.floor(r.percentile * 100 + 1e-9))}${NB}% рынка` },
      s('path', { d: path(left) + `L${x} ${base}L1 ${base}Z`, fill: color, 'fill-opacity': .26 }),
      s('path', { d: path(right) + `L${w - 1} ${base}L${x} ${base}Z`, fill: '#cde4fa', 'fill-opacity': .07 }),
      s('path', { d: path(right), class: 'curve-rest' }), s('path', { d: path(left), fill: 'none', stroke: color, 'stroke-width': 2, 'stroke-linejoin': 'round' }),
      s('line', { x1: 0, x2: w, y1: base + .5, y2: base + .5, class: 'axis' }),
      s('line', { x1: mx, x2: mx, y1: top - 4, y2: base, class: 'ref' }),
      s('text', { x: mx, y: base + 17, class: font.draft, 'text-anchor': anchor(mx) }, 'типичный ' + marks(r.median)),
      s('line', { x1: x, x2: x, y1: 17, y2: base, stroke: color, 'stroke-width': 2 }),
      s('circle', { cx: x, cy: y, r: 6, fill: color, class: 'ring' }),
      s('text', { x, y: 11, class: font.draft + ' strong', 'text-anchor': anchor(x) }, prefix + marks(r.perf) + u));
    if (r.mine != null && r.basis !== 'measured') {
      const q = X(r.mine), text = 'ваш замер ' + marks(r.mine), tw = text.length * 7.4 + 12, tx = clamp(q - tw / 2, 0, w - tw - 6);
      put(g, [s('circle', { cx: q, cy: Y(at((q - 1) / (w - 2))), r: 5, class: 'own' }), s('circle', { cx: tx + 5, cy: base + 31, r: 5, class: 'own' }), s('text', { x: tx + 15, y: base + 36, class: font.draft }, text)]);
    }
    const hair = s('line', { y1: top, y2: base, class: 'hair', visibility: 'hidden' });
    g.append(hair);
    g.addEventListener('pointermove', e => {
      const b = g.getBoundingClientRect(), q = clamp((e.clientX - b.left) / b.width), v = lo * Math.exp(q * span);
      hair.setAttribute('x1', q * w); hair.setAttribute('x2', q * w); hair.setAttribute('visibility', 'visible');
      tip.show(e.clientX, e.clientY, [marks(v) + u, 'уровень'], [num(Math.floor(cdf[Math.round(q * (d.length - 1))] * 100)) + NB + '%', 'рынка слабее']);
    });
    g.addEventListener('pointerleave', () => { hair.setAttribute('visibility', 'hidden'); tip.hide(); });
    return g;
  });
}

// --- Состояние ---

let hatchId = 0;
/** Стальная полоса прочности: контур — новый предмет, штриховка — потерянное. */
export function wearBar(c, seed, { from = 100, height = 30, animate = true } = {}) {
  return responsive(w => {
    const id = 'h' + ++hatchId, r = random(seed), H = height, pad = 1.5, L = w - 2 * pad;
    const teeth = Array.from({ length: 6 }, (_, i) => [(r() - .5) * 13 + (i % 2 ? 5 : -5), i / 5 * (H - 2 * pad)]);
    const clip = s('path', {}), edge = s('path', { class: 'fracture' });
    const cut = p => {
      const x = pad + L * p / 100, whole = p > 99.4;
      const line = teeth.map(([dx, y]) => `${clamp(whole ? x : x + dx * Math.min(1, (100 - p) / 6), pad, w - pad).toFixed(1)} ${(pad + y).toFixed(1)}`);
      clip.setAttribute('d', `M${pad} ${pad}L${line.join('L')}L${pad} ${H - pad}Z`);
      edge.setAttribute('d', whole || p <= 0 ? '' : 'M' + line.join('L'));
    };
    const g = s('svg', { width: w, height: H, role: 'img', 'aria-label': c.known ? `Состояние ${num(c.percent)} % от заводского` : 'Состояние неизвестно' },
      s('defs', {},
        s('pattern', { id: id + 'a', width: 7, height: 7, patternUnits: 'userSpaceOnUse', patternTransform: 'rotate(45)' }, s('line', { x1: 0, y1: 0, x2: 0, y2: 7, class: 'hatch' })),
        s('linearGradient', { id: id + 's', x1: 0, y1: 0, x2: 0, y2: 1 }, ...[[0, '#f4f7fa'], [.18, '#c3ccd4'], [.5, '#97a3ae'], [.82, '#aeb9c3'], [1, '#6f7c88']].map(([o, k]) => s('stop', { offset: o, 'stop-color': k }))),
        s('clipPath', { id: id + 'c' }, clip)),
      s('rect', { x: pad, y: pad, width: L, height: H - 2 * pad, fill: `url(#${id}a)`, class: 'ghost' }));
    if (c.known) {
      put(g, [s('g', { 'clip-path': `url(#${id}c)` }, s('rect', { x: 0, y: 0, width: w, height: H, fill: `url(#${id}s)` }),
        ...Array.from({ length: 9 }, (_, i) => s('line', { x1: pad + L * (i + 1) / 10, x2: pad + L * (i + 1) / 10, y1: H - 9, y2: H, class: 'notch' }))), edge]);
      const a = animate ? from : c.percent;
      cut(a);
      if (a !== c.percent) setTimeout(() => tween(900, t => cut(lerp(a, c.percent, t))), 250);
    }
    return g;
  }, 'chart wearbar');
}

const digits = r => { const m = Math.max(Math.abs(r.factory), Math.abs(r.current)); return m >= 1000 ? 0 : m >= 100 ? 0 : m >= 20 ? 1 : 2; };

/** Показатель как размер на чертеже: сверху заводской, снизу нынешний. */
export function gauge(r) {
  // Ресурс тратится у любой детали, это не отклонение от нормы, пока он есть.
  const bad = r.spent ? r.percent <= 10 : !r.inSpec, pct = num(r.percent) + NB + '%';
  const verdict = r.spent ? 'осталось ' + pct : pct + (r.inSpec ? ', в норме' : ', хуже нормы');
  if (r.direction === 'zero') {
    return el('div', { class: 'gauge zero' + (r.inSpec ? '' : ' bad'), title: r.note || null },
      el('span', { class: 'gauge-name' }, r.name), el('span', { class: 'gauge-zero' }, r.inSpec ? 'нет, как у исправного' : num(r.current)));
  }
  const share = r.direction === 'lower' ? clamp(r.factory / r.current) : clamp((r.current - (r.floor || 0)) / (r.factory - (r.floor || 0)), 0, 1);
  const f = v => num(v, digits(r)) + (r.unit ? NB + r.unit : '');
  const body = responsive(w => {
    const h = 50, x2 = w - 1, cur = Math.max(1 + (w - 2) * share, 30), arrow = (x, y, dir) => `M${x} ${y}l${dir * 9} -3.2v6.4z`;
    const line = (y, end, text, cls) => {
      const tw = text.length * 7.6 + 14, mid = end / 2, outside = end < tw + 34;
      return [s('path', { d: outside ? `M1 ${y}H${end}` : `M1 ${y}H${mid - tw / 2}M${mid + tw / 2} ${y}H${end}`, class: cls }), s('path', { d: arrow(1, y, 1) + arrow(end, y, -1), class: cls + ' tipfill' }),
        s('text', { x: outside ? end + 10 : mid, y: y + 5, class: font.draft + ' ' + cls, 'text-anchor': outside ? 'start' : 'middle' }, text)];
    };
    return s('svg', { width: w, height: h, role: 'img', 'aria-label': `${r.name}: по заводу ${f(r.factory)}, сейчас ${f(r.current)}` },
      s('line', { x1: .5, x2: .5, y1: 2, y2: h - 2, class: 'ext' }), s('line', { x1: x2 + .5, x2: x2 + .5, y1: 2, y2: h - 2, class: 'ext' }),
      r.tolerance > 0 && r.direction === 'higher' && [s('rect', { x: 1 + (w - 2) * (1 - r.tolerance), y: 2, width: (w - 2) * r.tolerance, height: h - 4, class: 'tol' })],
      line(14, x2, f(r.factory), 'was'), line(36, Math.min(cur, x2), f(r.current), 'now'));
  }, 'chart dims');
  return el('div', { class: 'gauge' + (bad ? ' bad' : '') },
    el('div', { class: 'gauge-head' }, el('span', { class: 'gauge-name' }, r.name), el('span', { class: 'gauge-pct' }, verdict)), body,
    el('p', { class: 'fine' }, [r.tolerance > 0 && `Допуск ${num(r.tolerance * 100)}${NB}%.`, r.note && r.note + '.', r.source && 'Эталон: ' + r.source + '.'].filter(Boolean).join(' ')));
}

// --- Временные графики ---

const nice = span => { const p = 10 ** Math.floor(Math.log10(span)), k = span / p; return (k <= 1 ? .25 : k <= 2 ? .5 : k <= 5 ? 1 : 2) * p; };

/**
 * Линия во времени. group связывает несколько графиков общим курсором.
 * refs — пределы и эталоны, подписанные прямо на графике.
 */
export function timeline({ title, points, unit: u = '', refs = [], x0, x1, xText, height = 128, group, dig = 0, floor = null }) {
  const known = points.filter(p => p[1] != null);
  const box = responsive(w => {
    const h = height, L = 46, R = 10, T = 12, B = 22, vs = [...known.map(p => p[1]), ...refs.map(r => r.v)];
    if (!known.length) return el('p', { class: 'fine' }, 'Нет данных');
    let lo = floor ?? Math.min(...vs), hi = Math.max(...vs);
    const step = nice(Math.max(hi - lo, Math.abs(hi) * .05, 1e-6)); lo = Math.floor(lo / step) * step; hi = Math.ceil(hi / step + .05) * step;
    const X = t => L + (t - x0) / Math.max(x1 - x0, 1e-9) * (w - L - R), Y = v => T + (hi - v) / (hi - lo) * (h - T - B);
    const g = s('svg', { width: w, height: h, role: 'img', 'aria-label': `${title}: от ${num(Math.min(...known.map(p => p[1])), dig)} до ${num(Math.max(...known.map(p => p[1])), dig)} ${u}` });
    const ticks = []; for (let v = lo; v <= hi + step / 2; v += step) ticks.push(v);
    const every = Math.ceil(ticks.length / 4);
    ticks.forEach((v, i) => { if (i % every === 0) put(g, [s('line', { x1: L, x2: w - R, y1: Y(v), y2: Y(v), class: 'grid' }), s('text', { x: L - 7, y: Y(v) + 4, class: font.draft, 'text-anchor': 'end' }, num(v, step < 1 ? (step < .1 ? 2 : 1) : 0))]); });
    // Разрывы в данных остаются разрывами.
    let path = '', pen = false;
    for (const [t, v] of points) { if (v == null) { pen = false; continue; } path += (pen ? 'L' : 'M') + X(t).toFixed(1) + ' ' + Y(v).toFixed(1); pen = true; }
    // Подпись предела ставится с той стороны, где нет линии.
    const tail = known.filter(p => p[0] > lerp(x0, x1, .45)), above = v => tail.length > 0 && tail.reduce((q, p) => q + p[1], 0) / tail.length >= v && Y(v) + 18 < h - B;
    for (const r of refs) if (r.v >= lo && r.v <= hi) put(g, [s('line', { x1: L, x2: w - R, y1: Y(r.v), y2: Y(r.v), class: 'ref' }), s('text', { x: w - R, y: Y(r.v) + (above(r.v) ? 15 : -5), class: font.draft + ' halo2', 'text-anchor': 'end' }, r.name + ' ' + num(r.v, dig))]);
    const end = known.at(-1);
    put(g, [s('path', { d: path, class: 'line' }), s('circle', { cx: X(end[0]), cy: Y(end[1]), r: 4.5, class: 'dot ring' }), xText && [s('text', { x: L, y: h - 4, class: font.draft }, xText(x0)), s('text', { x: w - R, y: h - 4, class: font.draft, 'text-anchor': 'end' }, xText(x1))]]);
    const hair = s('line', { y1: T, y2: h - B, class: 'hair', visibility: 'hidden' }), dot = s('circle', { r: 4.5, class: 'dot ring', visibility: 'hidden' });
    put(g, [hair, dot]);
    box.at = t => {
      if (t == null) { hair.setAttribute('visibility', 'hidden'); dot.setAttribute('visibility', 'hidden'); return null; }
      const p = known.reduce((a, b) => Math.abs(b[0] - t) < Math.abs(a[0] - t) ? b : a);
      for (const [k, v] of [['x1', X(p[0])], ['x2', X(p[0])], ['visibility', 'visible']]) hair.setAttribute(k, v);
      dot.setAttribute('cx', X(p[0])); dot.setAttribute('cy', Y(p[1])); dot.setAttribute('visibility', 'visible');
      return { t: p[0], text: [num(p[1], dig) + (u ? NB + u : ''), title.toLowerCase()] };
    };
    g.addEventListener('pointermove', e => {
      const b = g.getBoundingClientRect(), t = lerp(x0, x1, clamp((e.clientX - b.left - L) / (w - L - R)));
      const rows = (group ?? [box]).map(c => c.at?.(t)).filter(Boolean);
      if (rows.length) tip.show(e.clientX, e.clientY, xText ? xText(rows[0].t) : '', ...rows.map(r => r.text));
    });
    g.addEventListener('pointerleave', () => { (group ?? [box]).forEach(c => c.at?.(null)); tip.hide(); });
    return g;
  });
  group?.push(box);
  return el('figure', { class: 'plot' }, el('figcaption', {}, title, el('span', { class: 'muted' }, u ? ', ' + u : '')), box);
}

/** Столбцы по дням. Дни до since заштрихованы: о них ничего не известно. */
export function columns(days, { value, label, rows, max: cap, since = '' }) {
  return responsive(w => {
    const h = 170, L = 34, B = 24, T = 10, n = days.length, band = (w - L) / n, bw = Math.min(band - 2, 24);
    const max = cap ?? Math.max(...days.map(value), 1), step = max > 12 ? 6 : max > 6 ? 3 : max > 2 ? 1 : .5, top = Math.ceil(max / step) * step;
    const Y = v => T + (1 - v / top) * (h - T - B), g = s('svg', { width: w, height: h, role: 'img', 'aria-label': label });
    for (let v = 0; v <= top + 1e-9; v += step) put(g, [s('line', { x1: L, x2: w, y1: Y(v), y2: Y(v), class: 'grid' }), s('text', { x: L - 7, y: Y(v) + 4, class: font.draft, 'text-anchor': 'end' }, num(v, step < 1 ? 1 : 0))]);
    const blind = days.filter(d => d.date < since).length;
    if (blind) {
      const id = 'h' + ++hatchId;
      put(g, [s('defs', {}, s('pattern', { id, width: 9, height: 9, patternUnits: 'userSpaceOnUse', patternTransform: 'rotate(45)' }, s('line', { x1: 0, y1: 0, x2: 0, y2: 9, class: 'hatch faint' }))),
        s('rect', { x: L, y: T, width: band * blind - 2, height: h - T - B, fill: `url(#${id})` }), band * blind > 190 && s('text', { x: L + band * blind / 2, y: T + (h - T - B) / 2 + 5, class: font.draft + ' halo', 'text-anchor': 'middle' }, 'журнал ещё не вёлся')]);
    }
    days.forEach((d, i) => {
      if (i < blind) return;
      const x = L + band * i + (band - bw) / 2, v = value(d), y = Y(v), r = Math.min(4, (Y(0) - y) / 2, bw / 2);
      const bar = s('path', { d: v > 0 ? `M${x} ${Y(0)}V${y + r}Q${x} ${y} ${x + r} ${y}H${x + bw - r}Q${x + bw} ${y} ${x + bw} ${y + r}V${Y(0)}Z` : '', class: 'bar' });
      const hit = s('rect', { x: L + band * i, y: T, width: band, height: h - T - B, class: 'hit', tabindex: 0, 'aria-label': rows(d).flat().join(' ') });
      put(g, [bar, tipOn(hit, ...rows(d))]);
      if ((n - 1 - i) % Math.ceil(56 / band) === 0) put(g, s('text', { x: x + bw / 2, y: h - 6, class: font.draft, 'text-anchor': 'middle' }, label2(d.date)));
    });
    return g;
  });
}
const label2 = d => { const [, m, a] = d.split('-'); return +a + '.' + m; };

const WEEK = ['пн', 'вт', 'ср', 'чт', 'пт', 'сб', 'вс'], WEEKDAY = ['понедельник', 'вторник', 'среда', 'четверг', 'пятница', 'суббота', 'воскресенье'];
/** Когда компьютер включён: дни недели на часы. Чем светлее, тем чаще. */
export function weekClock(clock) {
  return responsive(w => {
    const L = 30, B = 22, cw = (w - L) / 24, ch = Math.min(Math.max(cw * .82, 16), 26), h = ch * 7 + B, g = s('svg', { width: w, height: h, role: 'img', 'aria-label': 'Когда компьютер бывает включён, по дням недели и часам' });
    clock.forEach((row, d) => {
      put(g, s('text', { x: L - 8, y: ch * d + ch / 2 + 5, class: font.draft, 'text-anchor': 'end' }, WEEK[d]));
      row.forEach((v, q) => put(g, tipOn(s('rect', { x: L + cw * q + 1, y: ch * d + 1, width: cw - 2, height: ch - 2, rx: 2, class: 'cell', style: `--v:${(.05 + .85 * clamp(v)).toFixed(3)}` }), `${WEEKDAY[d]}, ${q}:00–${q + 1}:00`, [num(v * 100) + NB + '%', 'времени включён'])));
    });
    for (let q = 0; q < 24; q += w > 620 ? 2 : 4) put(g, s('text', { x: L + cw * q + 1, y: h - 5, class: font.draft }, q + ':00'));
    return g;
  });
}
