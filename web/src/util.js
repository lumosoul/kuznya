// Общие мелочи: разметка, числа, русские окончания.

const NB = '\u00a0';

/** Создаёт элемент. Текст всегда попадает в узлы как текст, а не как HTML. */
export function el(tag, props = {}, ...children) {
  const svg = tag.startsWith('svg:');
  const e = svg ? document.createElementNS('http://www.w3.org/2000/svg', tag.slice(4)) : document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v == null || v === false) continue;
    if (k === 'class') e.setAttribute('class', v);
    else if (k === 'style' && typeof v === 'object') for (const [n, x] of Object.entries(v)) e.style.setProperty(n, x);
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'data') Object.assign(e.dataset, v);
    else if (k in e && !svg && typeof v !== 'string') e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  put(e, children);
  return e;
}

export function put(parent, children) {
  for (const c of [children].flat(Infinity)) if (c != null && c !== false) parent.append(c);
  return parent;
}

export const fill = (parent, ...children) => { parent.replaceChildren(); return put(parent, children); };

export const clamp = (v, a = 0, b = 1) => Math.min(Math.max(v, a), b);
export const lerp = (a, b, t) => a + (b - a) * t;
export const ease = { out: t => 1 - (1 - t) ** 3, inOut: t => t < .5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2, back: t => 1 + 2.2 * (t - 1) ** 3 + 1.2 * (t - 1) ** 2 };
export const calm = matchMedia('(prefers-reduced-motion: reduce)');

/** Число по-русски: запятая в дробях, пробелы между разрядами с пяти цифр. */
export function num(v, digits = 0) {
  if (v == null || !Number.isFinite(v)) return '—';
  let [whole, frac] = Math.abs(v).toFixed(digits).split('.');
  if (whole.length > 4) whole = whole.replace(/\B(?=(\d{3})+$)/g, NB);
  const s = frac ? `${whole},${frac}` : whole;
  return v < 0 && /[1-9]/.test(s) ? '−' + s : s;
}

/** Около трёх значащих цифр. */
export function short(v) {
  if (v == null || !Number.isFinite(v)) return '—';
  const a = Math.abs(v);
  const s = num(v, a >= 100 || a === 0 ? 0 : a >= 10 ? 1 : 2);
  return s.includes(',') ? s.replace(/,?0+$/, '') : s;
}

export const unit = (v, digits, u) => v == null ? '—' : num(v, digits) + (u ? NB + u : '');

export function plural(n, one, few, many) {
  n = Math.abs(Math.trunc(n));
  const d = n % 10, h = n % 100;
  if (d === 1 && h !== 11) return one;
  return d >= 2 && d <= 4 && (h < 12 || h > 14) ? few : many;
}

export const count = (n, ...forms) => num(n) + NB + plural(n, ...forms);

export function bytes(b) {
  for (const [k, u] of [[1e15, 'ПБ'], [1e12, 'ТБ'], [1e9, 'ГБ'], [1e6, 'МБ']]) if (b >= k) return short(b / k) + NB + u;
  return short(b / 1e3) + NB + 'КБ';
}

/** Длительность: «2 мин 5 с», а от трёх суток — «4 дня». */
export function span(sec) {
  const s = Math.round(sec);
  if (s < 60) return num(s) + NB + 'с';
  if (s < 3600) return num(Math.floor(s / 60)) + NB + 'мин' + (s % 60 ? NB + (s % 60) + NB + 'с' : '');
  const m = Math.floor(s / 60), h = Math.round(m / 60);
  if (h >= 72) return count(Math.round(h / 24), 'день', 'дня', 'дней'); // минуты здесь уже ничего не говорят
  return num(Math.floor(m / 60)) + NB + 'ч' + (m % 60 ? NB + (m % 60) + NB + 'мин' : '');
}

/** Обратный отсчёт: «1:05». */
export const clock = sec => { const s = Math.max(Math.ceil(sec), 0); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`; };

const dateFmt = new Intl.DateTimeFormat('ru', { day: 'numeric', month: 'long', year: 'numeric' });
const timeFmt = new Intl.DateTimeFormat('ru', { hour: '2-digit', minute: '2-digit' });
const dayFmt = new Intl.DateTimeFormat('ru', { day: 'numeric', month: 'long' });
export const date = d => dateFmt.format(new Date(d)).replace(/\s?г\.$/, '');
export const time = d => timeFmt.format(new Date(d));
export const day = d => dayFmt.format(new Date(d));

/** Когда это было: «сегодня в 14:05», «вчера в 9:10», «3 мая в 10:00». */
export function when(d) {
  const t = new Date(d), now = new Date();
  const days = Math.round((new Date(now.getFullYear(), now.getMonth(), now.getDate()) - new Date(t.getFullYear(), t.getMonth(), t.getDate())) / 864e5);
  return (days === 0 ? 'сегодня' : days === 1 ? 'вчера' : day(t)) + ' в' + NB + time(t);
}

/** Псевдослучайные числа, одинаковые для одного и того же предмета. */
export function random(seed) {
  let h = 2166136261;
  for (const c of String(seed)) h = Math.imul(h ^ c.charCodeAt(0), 16777619);
  return () => { h |= 0; h = h + 0x6d2b79f5 | 0; let t = Math.imul(h ^ h >>> 15, 1 | h); t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t; return ((t ^ t >>> 14) >>> 0) / 4294967296; };
}

/** Плавно меняет число и на каждом шаге вызывает f. */
export function tween(ms, f, curve = ease.out) {
  if (calm.matches || ms <= 0) { f(1); return () => {}; }
  let stop = false;
  const from = performance.now();
  const step = now => {
    if (stop) return;
    const t = clamp((now - from) / ms);
    f(curve(t));
    if (t < 1) requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
  return () => { stop = true; };
}

export const RARITY = { common: '#A6B4C2', uncommon: '#66E6A8', rare: '#3C93FF', epic: '#D9A0FF', legendary: '#FFC23F', mythic: '#FF5F54' };
export const RARITIES = Object.keys(RARITY);
export const colorOf = item => RARITY[item?.rating?.rarity] ?? RARITY.common;
export { NB };
