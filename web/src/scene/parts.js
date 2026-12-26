// Процедурные модели железа. Каждая деталь одновременно строит три вещи: тело
// предмета, его чертёж на листе (вид сверху) и контур заводского эталона.
import * as THREE from 'three';
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js';
import { mergeGeometries } from 'three/examples/jsm/utils/BufferGeometryUtils.js';
import { palette } from './material.js';
import { RARITY, num, random } from '../util.js';

/** Рисует текстуру на холсте. */
export function paint(w, h, draw, { mip = true } = {}) {
  const c = Object.assign(document.createElement('canvas'), { width: w, height: h });
  draw(c.getContext('2d'), w, h);
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  t.anisotropy = 8;
  t.generateMipmaps = mip;
  return t;
}

/** Подбирает размер шрифта, чтобы строка поместилась по ширине. */
function fitText(g, text, x, y, max, size, font = 'Tektur', weight = 600) {
  do g.font = `${weight} ${size}px ${font}`; while (g.measureText(text).width > max && --size > 8);
  g.fillText(text, x, y);
  return size;
}

class Kit {
  constructor(look) {
    this.look = look;
    this.mats = palette();
    this.rand = random(look.label + look.form);
    this.group = new THREE.Group();
    this.bins = new Map();
    this.thick = []; this.thin = []; this.texts = []; this.edges = [];
    this.spinners = []; this.swellers = []; this.screens = [];
    this.at = new THREE.Matrix4();
  }

  push(mat, g, m) {
    if (g.index) g = g.toNonIndexed();
    for (const k of Object.keys(g.attributes)) if (!['position', 'normal', 'uv'].includes(k)) g.deleteAttribute(k);
    g.applyMatrix4(m ? this.at.clone().multiply(m) : this.at);
    if (!this.bins.has(mat)) this.bins.set(mat, []);
    this.bins.get(mat).push(g);
  }

  /** Брусок: x и z — середина, y — низ. */
  box(mat, x, y, z, w, h, d, { r = .05, seg = 2, plan = true, ghost = false, ry = 0, thin = false } = {}) {
    const m = new THREE.Matrix4().makeRotationY(ry).setPosition(x, y + h / 2, z);
    this.push(mat, r > 0 ? new RoundedBoxGeometry(w, h, d, seg, Math.min(r, w / 2.01, h / 2.01, d / 2.01)) : new THREE.BoxGeometry(w, h, d), m);
    if (plan && !ry) this.rect(x, z, w, d, thin);
    if (ghost) {
      const e = new THREE.EdgesGeometry(new THREE.BoxGeometry(w, h, d)).applyMatrix4(this.at.clone().multiply(m));
      this.edges.push(...e.attributes.position.array);
      e.dispose();
    }
    return this;
  }

  cyl(mat, x, y, z, rad, h, { seg = 36, plan = true, r2 = rad, thin = true, cross = false } = {}) {
    this.push(mat, new THREE.CylinderGeometry(r2, rad, h, seg), new THREE.Matrix4().setPosition(x, y + h / 2, z));
    if (plan) this.circle(x, z, rad, thin);
    if (cross) this.cross(x, z, rad * 1.35);
    return this;
  }

  /** Плоская картинка, лежащая на предмете лицом вверх. */
  decal(x, y, z, w, d, map, o = {}) {
    const m = new THREE.Mesh(new THREE.PlaneGeometry(w, d), this.mats.textured(map, o));
    m.rotation.x = -Math.PI / 2;
    m.position.set(x, y, z);
    m.geometry.applyMatrix4(m.matrix.compose(m.position, m.quaternion, m.scale));
    m.position.set(0, 0, 0); m.rotation.set(0, 0, 0);
    this.group.add(m);
    return m;
  }

  // --- Чертёж на листе ---
  line(x1, z1, x2, z2, thin = false) { (thin ? this.thin : this.thick).push(x1, 0, z1, x2, 0, z2); }
  rect(x, z, w, d, thin) {
    const [a, b, c, e] = [x - w / 2, x + w / 2, z - d / 2, z + d / 2];
    this.line(a, c, b, c, thin); this.line(b, c, b, e, thin); this.line(b, e, a, e, thin); this.line(a, e, a, c, thin);
  }
  circle(x, z, r, thin) {
    const n = Math.max(12, Math.round(r * 26));
    for (let i = 0; i < n; i++) {
      const a = i / n * 2 * Math.PI, b = (i + 1) / n * 2 * Math.PI;
      this.line(x + r * Math.cos(a), z + r * Math.sin(a), x + r * Math.cos(b), z + r * Math.sin(b), thin);
    }
  }
  /** Осевые линии штрихпунктиром. */
  cross(x, z, r) { this.axis(x - r, z, x + r, z); this.axis(x, z - r, x, z + r); }
  axis(x1, z1, x2, z2) {
    const len = Math.hypot(x2 - x1, z2 - z1), at = t => [x1 + (x2 - x1) * t / len, z1 + (z2 - z1) * t / len];
    for (let t = 0; t < len; t += .78) {
      this.line(...at(t), ...at(Math.min(t + .5, len)), true);
      if (t + .66 < len) this.line(...at(t + .6), ...at(t + .66), true);
    }
  }
  /** Размерная линия с выносными и стрелками. side: 'x' — под предметом, 'z' — слева. */
  dim(side, from, to, base, off, text) {
    const at = base + off, k = Math.sign(off), arrow = .34, w = .085;
    const p = side === 'x' ? (u, v) => [u, v] : (u, v) => [v, u];
    const seg = (u1, v1, u2, v2) => this.line(...p(u1, v1), ...p(u2, v2), true);
    seg(from, base + k * .12, from, at + k * .22); seg(to, base + k * .12, to, at + k * .22);
    seg(from, at, to, at);
    for (const [u, s] of [[from, 1], [to, -1]]) { seg(u, at, u + s * arrow, at + w); seg(u, at, u + s * arrow, at - w); }
    const [x, z] = p((from + to) / 2, at - (side === 'x' ? .36 : .4));
    this.texts.push({ x, z, text, turn: side === 'z' });
  }

  /** Вентилятор: вращается отдельно от корпуса. */
  fan(x, y, z, r, { blades = 9, mat = 'dark' } = {}) {
    this.push('black', new THREE.TorusGeometry(r, r * .055, 6, 40).rotateX(Math.PI / 2), new THREE.Matrix4().setPosition(x, y, z));
    this.circle(x, z, r, true); this.circle(x, z, r * .3, true); this.cross(x, z, r * 1.12);
    const parts = [new THREE.CylinderGeometry(r * .28, r * .3, r * .16, 24).toNonIndexed()];
    for (let i = 0; i < blades; i++) {
      const b = new THREE.BoxGeometry(r * .66, r * .025, r * .3, 4, 1, 1).toNonIndexed(), p = b.attributes.position;
      for (let j = 0; j < p.count; j++) { const u = p.getX(j) / (r * .66) + .5; p.setY(j, p.getY(j) + p.getZ(j) * (.42 - .16 * u)); p.setZ(j, p.getZ(j) * (.75 + .6 * u) + u * u * r * .2); }
      b.translate(r * .59, 0, 0).rotateY(i / blades * 2 * Math.PI);
      b.computeVertexNormals();
      parts.push(b);
    }
    const m = new THREE.Mesh(mergeGeometries(parts), this.mats.get(mat));
    m.position.set(x, y, z);
    this.group.add(m);
    this.spinners.push(m);
  }

  /** Мелкие одинаковые детали: конденсаторы, выводы. */
  scatter(mat, list, w, h, d) {
    for (const [x, y, z, turn] of list) this.push(mat, new THREE.BoxGeometry(turn ? d : w, h, turn ? w : d), new THREE.Matrix4().setPosition(x, y + h / 2, z));
  }

  build(size) {
    for (const [name, list] of this.bins) {
      const m = new THREE.Mesh(mergeGeometries(list), this.mats.get(name));
      this.group.add(m);
      for (const g of list) g.dispose();
    }
    const box = new THREE.Box3().setFromObject(this.group);
    this.mats.uniforms.uFloor.value = box.min.y;
    this.mats.uniforms.uTop.value = box.max.y;
    this.mats.uniforms.uHalf.value.set(Math.max(box.max.x, -box.min.x), Math.max(box.max.z, -box.min.z));
    this.group.traverse(o => { if (o.isMesh) { o.castShadow = !o.material.transparent; o.receiveShadow = true; } });
    return { ...size, height: box.max.y, body: this.group, thick: this.thick, thin: this.thin, texts: this.texts, edges: this.edges,
      uniforms: this.mats.uniforms, spinners: this.spinners, swellers: this.swellers, screens: this.screens, mats: this.mats };
  }
}

// --- Рисунки ---

const engraved = (lines, w = 512, h = 512, { ink = 'rgba(40,46,52,.82)', base = '#c6cace', mark = true } = {}) => paint(w, h, g => {
  g.fillStyle = base; g.fillRect(0, 0, w, h);
  for (let i = 0; i < 900; i++) { g.fillStyle = `rgba(${i % 2 ? 255 : 90},${i % 2 ? 255 : 95},${i % 2 ? 255 : 100},.05)`; g.fillRect(0, i * 7919 % h, w, 1); }
  g.fillStyle = ink; g.textAlign = 'center'; g.textBaseline = 'middle';
  const step = h * .17;
  lines.forEach((t, i) => fitText(g, t, w / 2, h / 2 + (i - (lines.length - 1) / 2) * step, w * .84, i ? h * .1 : h * .15));
  if (mark) { g.beginPath(); g.moveTo(w * .06, h * .94); g.lineTo(w * .06, h * .84); g.lineTo(w * .16, h * .94); g.fill(); }
});

/** Рисунок кристалла: ядра, кэш, контроллеры. */
function dieMap(rand, kind) {
  return paint(512, 384, (g, w, h) => {
    const base = g.createLinearGradient(0, 0, w, h);
    base.addColorStop(0, '#74809a'); base.addColorStop(.5, '#4d5870'); base.addColorStop(1, '#6d6f8e');
    g.fillStyle = base; g.fillRect(0, 0, w, h);
    const block = (x, y, bw, bh, tone) => {
      g.fillStyle = `rgba(${tone},.5)`; g.fillRect(x, y, bw, bh);
      g.strokeStyle = 'rgba(20,26,38,.55)'; g.lineWidth = 2; g.strokeRect(x + 1, y + 1, bw - 2, bh - 2);
      for (let i = 0; i < bw * bh / 260; i++) { g.fillStyle = `rgba(${rand() > .5 ? '210,222,240' : '18,22,34'},${.1 + rand() * .2})`; g.fillRect(x + 3 + rand() * (bw - 12), y + 3 + rand() * (bh - 8), 2 + rand() * 9, 1 + rand() * 4); }
    };
    if (kind === 'gpu') {
      for (let r = 0; r < 4; r++) for (let c = 0; c < 8; c++) block(20 + c * 59, 24 + r * 72, 54, 64, c % 2 ? '126,140,172' : '104,120,156');
      block(20, 318, 472, 46, '66,78,108');
    } else {
      for (let c = 0; c < 6; c++) { block(24 + c * 78, 20, 72, 118, '122,136,166'); block(24 + c * 78, 246, 72, 118, c < 4 ? '122,136,166' : '96,112,146'); }
      for (let c = 0; c < 6; c++) block(24 + c * 78, 146, 72, 92, '70,84,116');
    }
  });
}

const chipText = (lines, ink = 'rgba(205,216,226,.7)') => paint(256, 200, (g, w, h) => {
  g.fillStyle = '#1b2024'; g.fillRect(0, 0, w, h);
  g.fillStyle = ink; g.textBaseline = 'middle'; g.textAlign = 'left';
  lines.forEach((t, i) => fitText(g, t, 22, 48 + i * 42, w - 44, 32, 'Tektur', 500));
  g.beginPath(); g.arc(w - 26, h - 26, 7, 0, 7); g.fill();
});

const sticker = (title, rows, { w = 1024, h = 512, base = '#dfe5ea', ink = '#1c2730' } = {}) => paint(w, h, g => {
  g.fillStyle = base; g.fillRect(0, 0, w, h);
  g.strokeStyle = ink; g.lineWidth = 5; g.strokeRect(18, 18, w - 36, h - 36);
  g.fillStyle = ink; g.textBaseline = 'middle'; g.textAlign = 'left';
  const size = fitText(g, title, 48, h * .24, w - 96, h * .17, 'Tektur', 700);
  g.fillRect(48, h * .24 + size * .75, w - 96, 4);
  rows.forEach((t, i) => fitText(g, t, 48, h * .5 + i * h * .13, w - 96, h * .1, '"Golos Text"', 500));
});

/** Экран компьютера: на нём класс и редкость всего снаряжения. */
export function screenMap(item, w = 1024, h = 640) {
  return paint(w, h, g => {
    const color = RARITY[item?.rating?.rarity] ?? '#EAF3FB';
    const bg = g.createLinearGradient(0, 0, 0, h);
    bg.addColorStop(0, '#0e2c4c'); bg.addColorStop(1, '#081a30');
    g.fillStyle = bg; g.fillRect(0, 0, w, h);
    g.strokeStyle = 'rgba(205,228,250,.09)'; g.lineWidth = 1;
    for (let i = 32; i < w; i += 32) { g.beginPath(); g.moveTo(i, 0); g.lineTo(i, h); g.stroke(); }
    for (let i = 32; i < h; i += 32) { g.beginPath(); g.moveTo(0, i); g.lineTo(w, i); g.stroke(); }
    const [cx, cy, r] = [w / 2, h * .44, h * .27];
    g.strokeStyle = color; g.lineWidth = 9; g.lineJoin = 'round';
    g.beginPath(); for (let i = 0; i < 6; i++) g.lineTo(cx + r * Math.sin(i * Math.PI / 3), cy - r * Math.cos(i * Math.PI / 3)); g.closePath(); g.stroke();
    g.lineWidth = 2; g.beginPath(); g.arc(cx, cy, r * .78, 0, 7); g.stroke();
    g.fillStyle = color; g.textAlign = 'center'; g.textBaseline = 'middle';
    g.font = `800 ${r * 1.05}px Tektur`; g.fillText(item?.rating?.class ?? '?', cx, cy + r * .06);
    g.font = `600 ${h * .085}px Tektur`; g.fillText(item?.rating?.rarityName ?? 'Кузня', cx, h * .86);
  });
}

// --- Детали ---

const caps = (k, list) => k.scatter('ceramic', list, .16, .07, .09);

const forms = {
  /** Процессор ноутбука, припаянный к плате. */
  bga(k) {
    const [w, d] = [8.6, 4.5];
    k.box('pcb', 0, 0, 0, w, .2, d, { r: .06, ghost: true });
    const intel = k.look.maker === 'Intel';
    const dies = intel ? [[-1.35, -.1, 3.5, 1.75], [2.35, .15, 1.75, 1.35]] : [[0, 0, 3.6, 2.5]];
    dies.forEach(([x, z, dw, dd], i) => {
      k.box('silicon', x, .2, z, dw, .15, dd, { r: .02, ghost: true });
      k.decal(x, .356, z, dw - .06, dd - .06, dieMap(k.rand, i ? 'gpu' : 'cpu'), { metalness: .85, roughness: .16 });
    });
    const c = [];
    for (let i = 0; i < 15; i++) { const x = -3.9 + i * .557; for (const z of [-1.95, 1.95]) if (k.rand() > .18) c.push([x, .2, z]); }
    for (let i = 0; i < 6; i++) for (const x of [-3.98, 3.98]) c.push([x, .2, -1.4 + i * .56, 1]);
    caps(k, c);
    k.cross(0, 0, 0); k.axis(-w / 2 - .5, 0, w / 2 + .5, 0); k.axis(0, -d / 2 - .5, 0, d / 2 + .5);
    return { w, d };
  },
  /** Процессор с крышкой для настольного компьютера. */
  ihs(k) {
    const w = 6.6;
    k.box('pcb', 0, 0, 0, w, .2, w, { r: .05, ghost: true });
    k.box('nickel', 0, .2, 0, w - .9, .16, w - .9, { r: .12, ghost: true });
    k.box('nickel', 0, .34, 0, w - 1.9, .26, w - 1.7, { r: .2, seg: 3, ghost: true });
    const name = k.look.label.replace(/^(Intel|AMD)\s+/, '').split(' ');
    k.decal(0, .604, 0, w - 2.3, w - 2.1, engraved([k.look.maker || 'CPU', name.slice(0, 2).join(' '), name.slice(2).join(' ')].filter(Boolean)), { metalness: .9, roughness: .3, rust: .6 });
    const c = [];
    for (let i = 0; i < 12; i++) { const x = -2.95 + i * .536; c.push([x, .2, 3.08], [x, .2, -3.08]); }
    caps(k, c);
    k.axis(-w / 2 - .5, 0, w / 2 + .5, 0); k.axis(0, -w / 2 - .5, 0, w / 2 + .5);
    return { w, d: w };
  },
  /** Видеоядро внутри процессора: голый кристалл. */
  die(k) {
    k.box('pcb', 0, 0, 0, 5.4, .2, 4.6, { r: .06, ghost: true });
    k.box('silicon', 0, .2, 0, 3.7, .2, 2.8, { r: .02, ghost: true });
    k.decal(0, .406, 0, 3.64, 2.74, dieMap(k.rand, 'gpu'), { metalness: .85, roughness: .14 });
    const c = [];
    for (let i = 0; i < 8; i++) c.push([-2.1 + i * .6, .2, 1.95], [-2.1 + i * .6, .2, -1.95]);
    caps(k, c);
    k.axis(-3.2, 0, 3.2, 0); k.axis(0, -2.8, 0, 2.8);
    return { w: 5.4, d: 4.6 };
  },
  /** Видеокарта. */
  card(k) {
    const [w, d] = [16, 7];
    k.box('board', .1, .5, -.1, w - .4, .14, d - .3, { r: .03 });
    k.box('dark', .3, .62, 0, w - .8, 1.55, d, { r: .3, seg: 3, ghost: true });
    k.box('gunmetal', .3, .25, 0, w - .8, .16, d - .1, { r: .05, plan: false });
    for (const x of [-4.95, .3, 5.55]) k.fan(x, 2.12, 0, 2.35);
    k.box('steel', -w / 2 + .02, .1, 0, .16, 2.3, d + .5, { r: .03, ghost: true });
    k.box('gold', -2.6, .5, d / 2 + .1, 5.4, .13, .55, { r: 0 });
    k.box('black', 4.4, 1.3, -d / 2 - .05, 1.6, .7, .3, { r: .05 });
    k.decal(.3, 2.181, d / 2 - .42, 5.2, .5, paint(1024, 98, (g, a, b) => { g.fillStyle = '#262d34'; g.fillRect(0, 0, a, b); g.fillStyle = 'rgba(214,226,238,.85)'; g.textAlign = 'center'; g.textBaseline = 'middle'; fitText(g, k.look.label, a / 2, b / 2 + 4, a * .94, 72); }), { metalness: .3, roughness: .5 });
    return { w: w + .2, d: d + .7 };
  },
  dimm(k) { return sticks(k, 13.3, 3.1, Math.min(k.look.count, 4), 8, [133.35, 31.25]); },
  sodimm(k) { return sticks(k, 9, 3.9, Math.min(k.look.count, 2), 4, [69.6, 30]); },
  /** Память, распаянная на плате. */
  chips(k) {
    const [w, d] = [9, 3.6];
    k.box('board', 0, 0, 0, w, .18, d, { r: .04, ghost: true });
    for (let i = 0; i < 4; i++) {
      const x = -3.2 + i * 2.13;
      k.box('chip', x, .18, 0, 1.75, .16, 2.05, { r: .03, ghost: true });
      k.decal(x, .346, 0, 1.7, 1.33, chipText([k.look.label || 'DRAM']), { roughness: .45 });
    }
    const c = [];
    for (let i = 0; i < 14; i++) if (k.rand() > .25) c.push([-4 + i * .6, .18, 1.45]);
    caps(k, c);
    for (let i = 0; i < 5; i++) k.line(-w / 2, -1.5 + i * .12, w / 2, -1.5 + i * .12, true);
    return { w, d };
  },
  /** Накопитель M.2: 80 × 22 мм. */
  m2(k) {
    const [w, d] = [11.6, 3.19];
    k.box('board', 0, 0, 0, w, .13, d, { r: .02, ghost: true });
    k.box('chip', -2.7, .13, 0, 1.7, .16, 1.7, { r: .03, ghost: true });
    k.box('alu', -2.7, .29, 0, 1.35, .04, 1.35, { r: .01, plan: false });
    for (const x of [.1, 2.9]) { k.box('chip', x, .13, 0, 2.2, .17, 2.4, { r: .03, ghost: true }); k.decal(x, .306, 0, 2.15, 1.68, chipText(['NAND']), { roughness: .45 }); }
    k.box('chip', -4.35, .13, -.55, .9, .13, 1.2, { r: .02 });
    for (let i = 0; i < 17; i++) if (i < 3 || i > 5) k.scatter('gold', [[-w / 2 + .23, .13, -1.36 + i * .17]], .44, .015, .11);
    k.cyl('gold', w / 2 - .32, .125, 0, .36, .03, { seg: 28, cross: true });
    const c = []; for (let i = 0; i < 9; i++) c.push([-4.9 + i * .42, .13, 1.2]); caps(k, c.filter(() => k.rand() > .3));
    k.dim('x', -w / 2, w / 2, d / 2, .75, '80'); k.dim('z', -d / 2, d / 2, -w / 2, -.7, '22');
    return { w, d, dims: true };
  },
  /** Накопитель 2,5″. */
  ssd25(k) {
    const [w, d] = [9.4, 6.57];
    k.box('alu', 0, 0, 0, w, .66, d, { r: .12, ghost: true });
    k.decal(-.3, .665, 0, w - 1.7, d - 1.2, sticker(k.look.label, ['SATA, 2,5 дюйма'], { h: 640 }), { roughness: .55 });
    k.box('black', w / 2 - .12, .1, .7, .3, .34, 3.4, { r: .02 });
    for (const x of [-4.2, 4.2]) for (const z of [-2.9, 2.9]) k.cyl('steel', x, .62, z, .16, .06, { seg: 14 });
    k.dim('x', -w / 2, w / 2, d / 2, .75, '100'); k.dim('z', -d / 2, d / 2, -w / 2, -.7, '69,85');
    return { w, d, dims: true };
  },
  /** Жёсткий диск 3,5″. */
  hdd(k) {
    const [w, d] = [11.6, 8.02];
    k.box('gunmetal', 0, 0, 0, w, 1.7, d, { r: .12, ghost: true });
    k.box('alu', 0, 1.68, 0, w - .35, .16, d - .35, { r: .06, ghost: true });
    k.cyl('steel', -1.4, 1.83, 0, 3.35, .05, { seg: 72, thin: false, cross: true });
    k.cyl('alu', -1.4, 1.86, 0, 3.05, .05, { seg: 72 });
    k.cyl('steel', -1.4, 1.9, 0, .55, .05);
    k.cyl('steel', 4.1, 1.83, 2, .62, .05); k.cyl('steel', 4.1, 1.86, 2, .22, .06);
    for (const [x, z] of [[-5.3, -3.5], [-5.3, 3.5], [5.3, -3.5], [5.3, 3.5], [2.3, -3.6], [2.3, 3.6]]) k.cyl('steel', x, 1.83, z, .17, .05, { seg: 14 });
    k.decal(-1.4, 1.917, 1.55, 4.2, 1.5, sticker(k.look.label, ['Жёсткий диск'], { h: 366 }), { roughness: .55 });
    k.dim('x', -w / 2, w / 2, d / 2, .75, '147'); k.dim('z', -d / 2, d / 2, -w / 2, -.7, '101,6');
    return { w, d, dims: true };
  },
  flash(k) {
    k.box('dark', .9, 0, 0, 5.2, .8, 2.1, { r: .25, seg: 3, ghost: true });
    k.box('steel', -2.5, .16, 0, 1.7, .48, 1.5, { r: .03, ghost: true });
    k.box('black', -2.9, .3, 0, 1, .2, 1.2, { r: .01, plan: false });
    k.axis(-3.8, 0, 4, 0);
    return { w: 6.9, d: 2.1 };
  },
  /** Аккумулятор: секции вздуваются по мере потери ёмкости. */
  cell(k) {
    const n = Math.min(Math.max(k.look.count, 1), 6), w = Math.min(4.6 * n, 15.5), d = 5, cw = w / n;
    k.box('black', 0, 0, 0, w + .3, .14, d + .3, { r: .05, ghost: true });
    for (let i = 0; i < n; i++) {
      const x = -w / 2 + cw * (i + .5), g = pillow(cw - .16, .42, d - .1);
      const m = new THREE.Mesh(g, k.mats.get('cell'));
      m.geometry.translate(x, .12, 0);
      m.geometry.morphAttributes.position[0].applyMatrix4(new THREE.Matrix4().setPosition(x, .12, 0)); // вторая форма сама не сдвигается
      k.group.add(m); k.swellers.push(m);
      k.rect(x, 0, cw - .16, d - .1, true);
      const e = new THREE.EdgesGeometry(new THREE.BoxGeometry(cw - .16, .42, d - .1)).translate(x, .33, 0);
      k.edges.push(...e.attributes.position.array);
    }
    k.box('board', 0, .1, -d / 2 - .32, w * .62, .16, .5, { r: .03 });
    k.box('white', w * .22, .14, -d / 2 - .85, 1.3, .22, .5, { r: .04 });
    const wires = [-.24, -.08, .08, .24];
    for (const z of wires) k.push('rubber', new THREE.TorusGeometry(.9, .06, 6, 16, Math.PI / 2).rotateX(Math.PI / 2), new THREE.Matrix4().setPosition(w * .22 + z * 1.6 - .9, .3, -d / 2 - 1.05));
    return { w: w + .3, d: d + 1.5, shift: -.6 };
  },
  /** Ноутбук, открытый над листом. */
  laptop(k) {
    const [w, d] = [15.4, 10.4];
    k.box('alu', 0, 0, 0, w, .42, d, { r: .18, seg: 3, ghost: true });
    k.box('dark', 0, .4, -1.55, w - 1.3, .05, 4.9, { r: .02 });
    const rows = [[14, .82, 0], [14, .82, .5], [13, .88, .3], [12, .94, .45], [10, .86, .2]];
    rows.forEach(([n, s], r) => { const z = -3.55 + r * .98, full = w - 1.7, step = full / n; for (let i = 0; i < n; i++) k.box('key', -full / 2 + step * (i + .5), .43, z, step - .13, .1, s - .06, { r: .03, seg: 1, plan: false }); });
    k.rect(0, -1.55, w - 1.3, 4.9, true);
    k.box('gunmetal', 0, .41, 3.05, 5, .025, 3.1, { r: .01, thin: true });
    k.cyl('black', 0, .28, -d / 2 + .12, .2, .01, { plan: false });
    const tilt = -Math.PI * .1, lid = new THREE.Matrix4().makeRotationX(tilt).setPosition(0, .42, -d / 2 + .1);
    k.at = lid;
    k.box('alu', 0, 0, -.1, w, 9.9, .2, { r: .09, seg: 3, plan: false, ghost: true });
    k.box('black', 0, .12, .02, w - .35, 9.6, .04, { r: .015, plan: false });
    const s = new THREE.Mesh(new THREE.PlaneGeometry(w - .8, 9.1), k.mats.textured(screenMap(null), { roughness: .25, emissive: .85, rust: 0 }));
    s.geometry.translate(0, 4.95, .046).applyMatrix4(lid);
    k.at = new THREE.Matrix4();
    k.group.add(s); k.screens.push(s);
    k.line(-w / 2, -d / 2 - .25, w / 2, -d / 2 - .25);
    k.axis(0, -d / 2 - .8, 0, d / 2 + .6);
    return { w, d: d + .3, tall: true };
  },
  /** Системный блок, лежащий на боку прозрачной стенкой вверх. */
  desktop(k) {
    const [w, d, h] = [15, 14, 6];
    k.box('dark', 0, 0, 0, w, .3, d, { r: .1, ghost: true });
    for (const z of [-d / 2 + .15, d / 2 - .15]) k.box('dark', 0, .2, z, w, h - .2, .3, { r: .1, plan: false });
    for (const x of [-w / 2 + .15, w / 2 - .15]) k.box('dark', x, .2, 0, .3, h - .2, d, { r: .1, plan: false });
    k.edges.push(...new THREE.EdgesGeometry(new THREE.BoxGeometry(w, h, d)).translate(0, h / 2, 0).attributes.position.array);
    k.box('board', -1.6, .3, -1.9, 9.6, .2, 8.6, { r: .03 });
    k.box('gunmetal', -1.8, .5, -3.4, 3.4, 1.6, 3.4, { r: .1 }); k.fan(-1.8, 2.25, -3.4, 1.55);
    for (let i = 0; i < 4; i++) k.box('gunmetal', .85 + i * .5, .5, -3.4, .26, 1.9, 5, { r: .04, thin: true });
    k.box('dark', -1.9, .5, 1.4, 10, 2.9, 1.7, { r: .15 }); k.box('steel', -1.9, 3.35, 1.4, 9.4, .06, 1.3, { r: .02, plan: false });
    k.box('gunmetal', -1, .3, 4.9, 12, 4.6, 3.2, { r: .12 });
    for (const z of [-4.4, -.7]) { k.push('black', new THREE.TorusGeometry(1.6, .12, 6, 36).rotateY(Math.PI / 2), new THREE.Matrix4().setPosition(w / 2 - .55, 3, z)); }
    const g = new THREE.Mesh(new THREE.BoxGeometry(w - .4, .12, d - .4).translate(0, h - .06, 0), k.mats.glass());
    k.group.add(g);
    for (const x of [-w / 2 + .5, w / 2 - .5]) for (const z of [-d / 2 + .5, d / 2 - .5]) k.cyl('steel', x, h - .02, z, .22, .1, { seg: 18 });
    return { w, d };
  },
  mini(k) {
    k.box('alu', 0, 0, 0, 9, 2.5, 9, { r: .7, seg: 5, ghost: true });
    k.box('black', 0, .5, 4.45, 3.6, .5, .14, { r: .05, plan: false });
    k.cyl('steel', 3.2, .55, 4.5, .18, .06, { plan: false });
    k.circle(0, 0, 2.2, true); k.cross(0, 0, 5.2);
    return { w: 9, d: 9 };
  },
  aio(k) {
    k.box('alu', 0, 0, .6, 6.4, .16, 5.2, { r: .07, ghost: true });
    k.at = new THREE.Matrix4().makeRotationX(-.1).setPosition(0, 0, -.4);
    k.box('alu', 0, .1, -.4, 2.4, 5, .22, { r: .08, plan: false });
    k.box('alu', 0, 2.4, 0, 16, 9.8, .45, { r: .2, seg: 3, plan: false, ghost: true });
    const s = new THREE.Mesh(new THREE.PlaneGeometry(15.3, 8.5), k.mats.textured(screenMap(null, 1152, 640), { roughness: .25, emissive: .85, rust: 0 }));
    s.geometry.translate(0, 7.55, .235).applyMatrix4(k.at);
    k.group.add(s); k.screens.push(s);
    k.at = new THREE.Matrix4();
    k.rect(0, -.6, 16, .5); k.axis(0, -2, 0, 4);
    return { w: 16, d: 6.4, tall: true };
  },
  server(k) {
    const [w, d, h] = [15, 14, 2.6];
    k.box('gunmetal', 0, 0, 0, w, h, d, { r: .06, ghost: true });
    for (let i = 0; i < 8; i++) k.box('black', -w / 2 + 1.35 + i * 1.75, .35, d / 2 + .02, 1.6, 1.9, .14, { r: .04, plan: false });
    for (let i = 0; i < 8; i++) k.box('steel', -w / 2 + 1.35 + i * 1.75, 1.05, d / 2 + .1, .9, .22, .1, { r: .02, plan: false });
    for (const x of [-w / 2 - .2, w / 2 + .2]) k.box('steel', x, .3, d / 2 - .2, .4, 2, .5, { r: .05 });
    for (let i = 0; i < 22; i++) k.line(-4.4 + i * .42, -4.6, -4.4 + i * .42, -2.4, true);
    k.rect(0, 1.4, w - 2, 6, true); k.axis(0, -d / 2 - .5, 0, d / 2 + .7);
    return { w: w + .8, d };
  },
  tablet(k) {
    k.box('alu', 0, 0, 0, 13.4, .34, 9.4, { r: .16, seg: 3, ghost: true });
    k.box('black', 0, .33, 0, 13, .03, 9, { r: .01, thin: true });
    const s = new THREE.Mesh(new THREE.PlaneGeometry(12.2, 8.2).rotateX(-Math.PI / 2).translate(0, .368, 0), k.mats.textured(screenMap(null), { roughness: .2, emissive: .8, rust: 0 }));
    k.group.add(s); k.screens.push(s);
    return { w: 13.4, d: 9.4 };
  },
  /** Виртуальная машина: тела у неё нет, есть только чертёж. */
  vm(k) {
    k.rect(0, 0, 12, 9); k.rect(0, 0, 10.6, 7.6, true); k.cross(0, 0, 6.8);
    k.edges.push(...new THREE.EdgesGeometry(new THREE.BoxGeometry(12, 4, 9)).translate(0, 2, 0).attributes.position.array);
    const b = new THREE.Mesh(new THREE.BoxGeometry(12, 4, 9).translate(0, 2, 0), k.mats.glass());
    k.group.add(b);
    return { w: 12, d: 9 };
  },
};

/** Планки памяти, разложенные рядом. */
function sticks(k, w, d, n, chips, mm) {
  const gap = .55, all = n * d + (n - 1) * gap;
  for (let s = 0; s < n; s++) {
    const z = -all / 2 + d / 2 + s * (d + gap);
    k.box('board', 0, 0, z, w, .14, d, { r: .02, ghost: true });
    for (let i = 0; i < chips; i++) k.box('chip', -w / 2 + (i + .5 + (i >= chips / 2 ? .22 : -.22)) * w / chips * .96 + .18, .14, z - .3, w / chips * .72, .14, d * .5, { r: .02 });
    for (let i = 0; i < 40; i++) if (Math.abs(i - 21) > .6) k.scatter('gold', [[-w / 2 + .35 + i * (w - .7) / 39, .14, z + d / 2 - .2]], .2, .012, .34);
    k.decal(-w * .02, .285, z - .3, w * .2, d * .26, chipText([k.look.label || 'DRAM', k.look.maker].filter(Boolean)), { roughness: .5 });
  }
  k.dim('x', -w / 2, w / 2, all / 2, .75, num(mm[0], mm[0] % 1 ? 2 : 0).replace(/0$/, '')); k.dim('z', -all / 2, -all / 2 + d, -w / 2, -.7, num(mm[1], mm[1] % 1 ? 2 : 0));
  return { w, d: all, dims: true };
}

/** Подушка с двумя формами: ровная с завода и вздувшаяся. */
function pillow(w, h, d) {
  const make = swell => {
    const g = new THREE.BoxGeometry(w, h, d, 14, 3, 18).translate(0, h / 2, 0), p = g.attributes.position;
    for (let i = 0; i < p.count; i++) {
      const u = p.getX(i) / w * 2, v = p.getZ(i) / d * 2, lobe = (1 - u ** 4) * (1 - v ** 4), top = p.getY(i) / h;
      p.setY(i, top * (h * (.72 + .28 * lobe) + swell * lobe));
      p.setX(i, p.getX(i) * (1 - .03 * (2 * top - 1) ** 2));
    }
    g.computeVertexNormals();
    return g;
  };
  const a = make(0), b = make(1.05);
  a.morphAttributes.position = [b.attributes.position]; a.morphAttributes.normal = [b.attributes.normal];
  return a;
}

/** Собирает модель по описанию внешнего вида. */
export function buildPart(look) {
  const k = new Kit(look);
  const size = (forms[look.form] ?? forms.desktop)(k);
  return k.build(size);
}
