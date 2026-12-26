// Трёхмерная сцена. Предметы лежат на листе «синьки», каждый над своим
// чертежом: чертёж — это заводской эталон, предмет — то, что с ним стало.
import * as THREE from 'three';
import { RoomEnvironment } from 'three/examples/jsm/environments/RoomEnvironment.js';
import { LineSegments2 } from 'three/examples/jsm/lines/LineSegments2.js';
import { LineSegmentsGeometry } from 'three/examples/jsm/lines/LineSegmentsGeometry.js';
import { LineMaterial } from 'three/examples/jsm/lines/LineMaterial.js';
import { buildPart, paint, screenMap } from './parts.js';
import { Forge } from './forge.js';
import { calm, clamp, colorOf, ease, lerp } from '../util.js';

const PAPER = new THREE.Color('#123253'), DEEP = new THREE.Color('#0A1F38'), CHALK = new THREE.Color('#DCEBFA');
const LIFT = .55;
/** Место под подпись предмета на экране, в пикселях. Ширины совпадают со стилями. */
const tagSize = w => w < 600 ? { w: 112, h: 78 } : { w: 150, h: 112 };
/** Мельче предметы не делаются, даже если подписям тесно: пикселей на единицу сцены. */
const SMALLEST = 7;

/** Переводит процент состояния в силу износа для шейдера. */
export const wearOf = c => c?.known ? clamp((100 - c.percent) / 92) : 0;

/** Сила свечения редкости. */
const AURA = { common: .1, uncommon: .28, rare: .42, epic: .58, legendary: .8, mythic: 1 };

export class Stage {
  constructor(canvas, hooks) {
    this.canvas = canvas; this.hooks = hooks;
    this.parts = new Map(); this.order = [];
    this.mode = 'off'; this.selected = null; this.hovered = null; this.until = this.glintUntil = 0; this.last = 0; this.time = 0;
    this.low = 0; this.lag = 16; this.seen = 0;
    this.pad = { l: 0, r: 0, t: 0, b: 0 };
    const r = this.renderer = new THREE.WebGLRenderer({ canvas, antialias: true, powerPreference: 'low-power' });
    r.shadowMap.enabled = true; r.shadowMap.type = THREE.PCFShadowMap;
    r.toneMapping = THREE.ACESFilmicToneMapping; r.toneMappingExposure = 1.05;
    this.scene = new THREE.Scene();
    this.scene.background = DEEP;
    const env = new THREE.PMREMGenerator(r);
    this.scene.environment = env.fromScene(new RoomEnvironment(), .04).texture;
    this.scene.environmentIntensity = .62;
    env.dispose();
    this.camera = new THREE.PerspectiveCamera(26, 1, 1, 400);
    this.view = { eye: new THREE.Vector3(0, 60, 40), at: new THREE.Vector3() };
    this.goal = null; this.pointer = new THREE.Vector2(); this.drift = new THREE.Vector2();
    this.gear = new THREE.Group(); this.scene.add(this.gear);
    this.lights(); this.paper();
    this.forge = new Forge(this);
    this.scene.add(this.forge.group);
    this.listen();
    this.resize();
  }

  lights() {
    const key = this.key = new THREE.DirectionalLight('#fff4e4', 2.7);
    key.castShadow = true; key.shadow.mapSize.set(2048, 2048); key.shadow.radius = 5; key.shadow.bias = -.0006; key.shadow.normalBias = .03;
    const fill = new THREE.DirectionalLight('#8fc0f5', .8); fill.position.set(-30, 26, -18);
    this.scene.add(key, key.target, fill);
  }

  paper() {
    const m = this.paperMat = new THREE.ShaderMaterial({
      uniforms: { uPaper: { value: PAPER }, uDeep: { value: DEEP }, uCenter: { value: new THREE.Vector2() }, uSpan: { value: 30 }, uDim: { value: 0 } },
      vertexShader: 'varying vec2 p; void main() { vec4 w = modelMatrix * vec4(position, 1.); p = w.xz; gl_Position = projectionMatrix * viewMatrix * w; }',
      fragmentShader: `uniform vec3 uPaper, uDeep; uniform vec2 uCenter; uniform float uSpan, uDim; varying vec2 p;
        float grid(float s, float w) { vec2 q = p / s, d = abs(fract(q - .5) - .5) / fwidth(q); return clamp(w - min(d.x, d.y), 0., 1.); }
        float h(vec2 v) { return fract(sin(dot(v, vec2(12.98, 78.23))) * 43758.5); }
        void main() {
          float far = smoothstep(uSpan * .75, uSpan * 2.1, length((p - uCenter) * vec2(.8, 1.)));
          vec3 c = mix(uPaper, uDeep, max(far, uDim));
          float fade = (1. - far) * (1. - uDim * .7);
          c += vec3(.62, .78, .95) * (grid(1., 1.) * .035 + grid(5., 1.2) * .075) * fade;
          c += (h(gl_FragCoord.xy) - .5) * .009;
          gl_FragColor = vec4(c, 1.);
          #include <colorspace_fragment>
        }`,
    });
    const plane = new THREE.Mesh(new THREE.PlaneGeometry(500, 500).rotateX(-Math.PI / 2), m);
    const shade = new THREE.Mesh(new THREE.PlaneGeometry(500, 500).rotateX(-Math.PI / 2), new THREE.ShadowMaterial({ color: '#03101f', opacity: .5 }));
    shade.position.y = .012; shade.receiveShadow = true;
    this.sheet = new THREE.Group(); this.sheet.add(plane, shade);
    this.scene.add(this.sheet);
    this.lineThick = new LineMaterial({ color: CHALK, linewidth: 1.7, transparent: true, opacity: .8 });
    this.lineThin = new LineMaterial({ color: CHALK, linewidth: 1, transparent: true, opacity: .42 });
    this.lineGhost = new LineMaterial({ color: '#EAF3FB', linewidth: 1.4, transparent: true, opacity: 0, depthTest: true });
  }

  listen() {
    const c = this.canvas;
    addEventListener('resize', () => this.resize());
    const local = e => { const b = c.getBoundingClientRect(); return [(e.clientX - b.left) / b.width * 2 - 1, 1 - (e.clientY - b.top) / b.height * 2]; };
    c.addEventListener('pointermove', e => {
      this.pointer.set(...local(e));
      if (this.drag) { this.drag.yaw += (e.clientX - this.drag.x) * .008; this.drag.pitch = clamp(this.drag.pitch + (e.clientY - this.drag.y) * .006, -.9, .7); this.drag.x = e.clientX; this.drag.y = e.clientY; this.drag.moved = true; }
      else this.hover(this.pick()?.id ?? null);
      this.wake(900);
    });
    c.addEventListener('pointerleave', () => { this.hover(null); this.pointer.set(0, 0); this.wake(900); });
    c.addEventListener('pointerdown', e => {
      const p = this.pick();
      this.down = { x: e.clientX, y: e.clientY, id: p?.id ?? null };
      if (p && p.id === this.selected) { this.drag = this.spin = { x: e.clientX, y: e.clientY, yaw: this.spin?.yaw ?? 0, pitch: this.spin?.pitch ?? 0 }; c.setPointerCapture(e.pointerId); }
    });
    c.addEventListener('pointerup', e => {
      const moved = Math.hypot(e.clientX - (this.down?.x ?? 0), e.clientY - (this.down?.y ?? 0)) > 5;
      this.drag = null;
      if (this.down && !moved && this.mode === 'gear') this.hooks.pick?.(this.down.id);
      this.down = null;
    });
    document.addEventListener('visibilitychange', () => this.wake(600));
    addEventListener('focus', () => this.wake(600));
  }

  resize() {
    const w = this.canvas.clientWidth || innerWidth, h = this.canvas.clientHeight || innerHeight;
    this.w = w; this.h = h;
    this.sharpness();
    this.camera.aspect = w / h; this.camera.updateProjectionMatrix();
    this.arrange();
    this.frameUp(true);
    this.wake(400);
  }

  sharpness() {
    this.renderer.setPixelRatio(Math.min(devicePixelRatio, this.eco ? 1 : [1.6, 1, .6][this.low]));
    this.renderer.setSize(this.w, this.h, false);
  }

  /** Если видеоядро не успевает, сцена упрощается: сначала тени и чёткость, потом движение в покое. */
  strain(gap) {
    this.lag = lerp(this.lag, gap, .2);
    if (++this.seen < 8 || this.lag < 90 || this.low > 1) return;
    this.low++; this.seen = 0; this.lag = 40;
    this.key.castShadow = false;
    this.sharpness();
  }

  /** Сколько места по краям занято панелями, в пикселях. */
  setPad(pad) {
    if (Object.keys(pad).every(k => Math.abs(this.pad[k] - pad[k]) < 1)) return;
    Object.assign(this.pad, pad);
    this.arrange(); this.frameUp();
  }

  // --- Предметы ---

  /** Обновляет предметы. Модель перестраивается, только если изменился её вид. */
  setItems(items) {
    const seen = new Set();
    this.order = items.map(i => i.id);
    let relayout = false;
    for (const item of items) {
      seen.add(item.id);
      const key = JSON.stringify(item.look);
      let p = this.parts.get(item.id);
      if (!p || p.key !== key) {
        if (p) this.drop(p);
        p = this.make(item, key);
        relayout = true;
      }
      p.item = item;
      this.dress(p);
    }
    for (const [id, p] of this.parts) if (!seen.has(id)) { this.drop(p); this.parts.delete(id); relayout = true; }
    if (relayout) { this.arrange(); this.frameUp(!this.shown); }
    this.wake(1500);
  }

  make(item, key) {
    const m = buildPart(item.look), root = new THREE.Group(), lift = new THREE.Group();
    lift.add(m.body); root.add(lift);
    const lines = (pos, mat) => { const g = new LineSegmentsGeometry(); g.setPositions(pos.length ? pos : [0, 0, 0, 0, 0, 0]); const l = new LineSegments2(g, mat); l.userData.total = pos.length / 6; return l; };
    const plan = new THREE.Group();
    plan.position.y = .03;
    const thick = lines(m.thick, this.lineThick), thin = lines(m.thin, this.lineThin);
    plan.add(thin, thick);
    const labels = m.texts.map(t => {
      const map = paint(256, 96, (g, w, h) => { g.fillStyle = '#DCEBFA'; g.font = '68px "Kuznya Draft"'; g.textAlign = 'center'; g.textBaseline = 'middle'; g.fillText(t.text, w / 2, h / 2); });
      const o = new THREE.Mesh(new THREE.PlaneGeometry(2, .75).rotateX(-Math.PI / 2), new THREE.MeshBasicMaterial({ map, transparent: true, opacity: 0, depthWrite: false, toneMapped: false }));
      o.position.set(t.x, 0, t.z); if (t.turn) o.rotation.y = Math.PI / 2;
      plan.add(o);
      return o;
    });
    const ghost = lines(m.edges, this.lineGhost);
    lift.add(ghost);
    ghost.visible = false;
    // Свечение редкости повторяет контур предмета и гаснет наружу.
    const aura = new THREE.Mesh(new THREE.PlaneGeometry(1, 1).rotateX(-Math.PI / 2), new THREE.ShaderMaterial({
      uniforms: { c: { value: new THREE.Color() }, k: { value: 0 }, s: { value: new THREE.Vector2(m.w / 2, m.d / 2) }, t: { value: 0 } }, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending,
      vertexShader: 'varying vec2 q; void main() { vec4 v = modelMatrix * vec4(position, 1.); q = (v.xyz - modelMatrix[3].xyz).xz; gl_Position = projectionMatrix * viewMatrix * v; }',
      fragmentShader: `uniform vec3 c; uniform vec2 s; uniform float k, t; varying vec2 q;
        void main() {
          vec2 d = abs(q) - s + .25; float e = length(max(d, 0.)) + min(max(d.x, d.y), 0.);
          float a = atan(q.y / s.y, q.x / s.x), ray = .82 + .18 * sin(a * 7. + t * .5) * sin(a * 11. - t * .34);
          float g = exp(-max(e, 0.) * mix(1.8, .95, k)) * ray + .5 * exp(-max(e, 0.) * 5.);
          g *= smoothstep(8.4, 4.5, e);
          gl_FragColor = vec4(c * g * k * .4, 1.);
          #include <colorspace_fragment>
        }`,
    }));
    aura.scale.set(m.w + 17, 1, m.d + 17); aura.position.y = .02;
    root.add(aura, plan);
    this.gear.add(root);
    const p = { id: item.id, key, model: m, root, lift, plan, thick, thin, labels, ghost, aura, item, born: null, wear: 0, wearGoal: 0, rise: 0, hover: 0, focus: 0, yaw: 0, pitch: 0, box: new THREE.Box3().setFromObject(m.body), glint: null };
    if (this.shown) p.born = calm.matches ? -99 : this.time;
    this.parts.set(item.id, p);
    return p;
  }

  /** Применяет редкость и износ к внешнему виду. */
  dress(p) {
    const color = new THREE.Color(colorOf(p.item)), u = p.model.uniforms;
    u.uRim.value.copy(color);
    u.uRimPower.value = .25 + (AURA[p.item.rating?.rarity] ?? .05) * .75;
    p.aura.material.uniforms.c.value.copy(color);
    p.auraGoal = AURA[p.item.rating?.rarity] ?? .05;
    p.wearGoal = wearOf(p.item.condition);
    for (const s of p.model.screens) {
      const key = JSON.stringify([p.item.rating?.class, p.item.rating?.rarity]);
      if (s.userData.key === key) continue;
      s.userData.key = key;
      const map = screenMap(p.item);
      s.material.map?.dispose(); s.material.map = s.material.emissiveMap = map;
    }
  }

  drop(p) {
    this.gear.remove(p.root);
    p.root.traverse(o => { o.geometry?.dispose(); });
    p.model.mats.dispose();
    for (const l of p.labels) { l.material.map.dispose(); l.material.dispose(); }
  }

  /** Раскладывает предметы на листе: компьютер, рядом столбец деталей, ниже ряды. */
  arrange() {
    const all = this.order.map(id => this.parts.get(id)).filter(Boolean);
    if (!all.length || !this.w) return;
    const [head, ...rest] = all, GX = 2.6;
    const free = { w: Math.max(this.w - this.pad.l - this.pad.r, 200), h: Math.max(this.h - this.pad.t - this.pad.b, 200) }, TAG = tagSize(this.w);
    const D = p => p.model.d + (p.model.dims ? .9 : .2), back = Math.max(0, -head.box.min.z - head.model.d / 2) * .8 + head.box.max.y * .57;
    // Подпись занимает на экране постоянное место, поэтому отступы зависят от
    // масштаба, а масштаб от отступов: подбираем вместе.
    let best = null, scale = 18;
    for (let turn = 0; turn < 5; turn++) {
      const GZ = TAG.h / scale / .82 + .5, W = p => Math.max(p.model.w + (p.model.dims ? 1.3 : 0), TAG.w / scale);
      const split = (list, limit) => { const rows = [[]]; let x = 0; for (const p of list) { if (x && x + W(p) > limit) { rows.push([]); x = 0; } rows.at(-1).push(p); x += W(p) + GX; } return rows.filter(r => r.length); };
      best = null;
      for (let k = 0; k <= Math.min(rest.length, 4); k++) {
        const side = rest.slice(0, k), below = rest.slice(k);
        const sideW = Math.max(0, ...side.map(W)), sideD = side.reduce((s, p) => s + D(p) + GZ, 0);
        const topW = W(head) + (k ? sideW + GX : 0), topD = Math.max(D(head) + GZ + back, sideD);
        for (const limit of [topW, topW * 1.25, topW * 1.6, topW * 2.1]) {
          const rows = split(below, limit), w = Math.max(topW, ...rows.map(r => r.reduce((s, p) => s + W(p) + GX, -GX)));
          const d = topD + rows.reduce((s, r) => s + Math.max(...r.map(D)) + GZ, 0);
          const fit = Math.min(free.w / (w + 1.5), free.h / (d * .82 + 1));
          if (!best || fit > best.fit * 1.02) best = { fit, side, rows, w, d, topW, topD, sideW, GZ, W };
        }
      }
      if (Math.abs(best.fit / scale - 1) < .02 || (scale === SMALLEST && best.fit < scale)) break;
      scale = Math.max(best.fit, SMALLEST);
    }
    const { side, rows, w, d, topD, topW, sideW, GZ, W } = best, x0 = -w / 2, z0 = -d / 2;
    const set = (p, x, z) => p.root.position.set(x, 0, z);
    const slack = Math.min((w - topW) / 3, 3);
    set(head, side.length ? x0 + slack + W(head) / 2 : 0, z0 + topD - GZ - D(head) / 2);
    const spare = side.length ? Math.max(0, topD - side.reduce((s, p) => s + D(p) + GZ, 0)) / side.length : 0;
    let z = z0 + spare / 2;
    for (const p of side) { set(p, w / 2 - slack - sideW + W(p) / 2, z + p.model.d / 2); z += D(p) + GZ + spare; }
    z = z0 + topD;
    for (const r of rows) {
      const depth = Math.max(...r.map(D)), used = r.reduce((s, p) => s + W(p), 0), gap = r.length > 1 ? (w - used) / (r.length - 1) : 0;
      let x = r.length > 1 ? x0 : -used / 2;
      for (const p of r) { set(p, x + p.model.w / 2 + (p.model.dims ? 1.2 : 0), z + depth - D(p) + p.model.d / 2); x += W(p) + gap; }
      z += depth + GZ;
    }
    this.extent = { w, d, tag: TAG.h / scale / .82 };
    this.paperMat.uniforms.uSpan.value = Math.max(w, d) * .75;
    const s = Math.max(w, d) * .75 + 6, sh = this.key.shadow.camera;
    this.key.position.set(s * .55, s * 1.5, s * .5);
    Object.assign(sh, { left: -s, right: s, top: s, bottom: -s, near: 1, far: s * 4 }); sh.updateProjectionMatrix();
  }

  // --- Камера ---

  /** Подбирает положение камеры, при котором точки помещаются в свободную часть окна. */
  solve(points, dir, margin = 1) {
    const cam = this.camera.clone(), at = new THREE.Vector3(), v = new THREE.Vector3();
    points.forEach(p => at.add(p)); at.divideScalar(points.length);
    const rect = { l: this.pad.l, r: this.w - this.pad.r, t: this.pad.t, b: this.h - this.pad.b };
    const rw = (rect.r - rect.l) / margin, rh = (rect.b - rect.t) / margin, cx = (rect.l + rect.r) / 2, cy = (rect.t + rect.b) / 2;
    let dist = 60;
    for (let i = 0; i < 14; i++) {
      cam.position.copy(at).addScaledVector(dir, dist); cam.lookAt(at); cam.updateMatrixWorld(); cam.updateProjectionMatrix();
      let [x1, x2, y1, y2] = [1e9, -1e9, 1e9, -1e9];
      for (const p of points) { v.copy(p).project(cam); const x = (v.x + 1) / 2 * this.w, y = (1 - v.y) / 2 * this.h; x1 = Math.min(x1, x); x2 = Math.max(x2, x); y1 = Math.min(y1, y); y2 = Math.max(y2, y); }
      const perPx = 2 * dist * Math.tan(cam.fov * Math.PI / 360) / this.h;
      const right = new THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 0), up = new THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 1);
      at.addScaledVector(right, ((x1 + x2) / 2 - cx) * perPx).addScaledVector(up, -((y1 + y2) / 2 - cy) * perPx);
      dist *= clamp(Math.max((x2 - x1) / rw, (y2 - y1) / rh), .3, 3);
    }
    return { eye: at.clone().addScaledVector(dir, dist), at };
  }

  frameUp(now = false) {
    if (!this.w || !this.parts.size) return;
    let goal;
    const cs = (b, m) => [0, 1, 2, 3, 4, 5, 6, 7].map(i => new THREE.Vector3(i & 1 ? b.max.x : b.min.x, i & 2 ? b.max.y : b.min.y, i & 4 ? b.max.z : b.min.z).applyMatrix4(m));
    if (this.mode === 'forge') goal = this.solve(this.forge.points(), new THREE.Vector3(.32, .42, 1).normalize(), 1.02);
    else {
      const p = this.parts.get(this.selected), up = new THREE.Matrix4();
      if (p) {
        // Предмет вращается, поэтому берём круг, который он описывает, и чертёж под ним.
        const r = Math.hypot(p.model.w, p.model.d) * .5, c = p.root.position, y = this.raised(p), h = p.box.max.y;
        const pts = [[-r, y, 0], [r, y, 0], [0, y, -r], [0, y, r * .9], [0, y + h, -r * .5], [0, 0, p.model.d / 2 + 1], [-p.model.w / 2, 0, p.model.d / 2 + 1], [p.model.w / 2, 0, p.model.d / 2 + 1]].map(q => new THREE.Vector3(c.x + q[0], q[1], c.z + q[2]));
        goal = this.solve(pts, new THREE.Vector3(.0, .86, 1).normalize(), 1.12);
      } else {
        const pts = [];
        for (const q of this.parts.values()) {
          // Откинутая крышка ноутбука выступает за чертёж назад.
          const back = Math.min(q.box.min.z, -q.model.d / 2), top = q.box.max.y + LIFT;
          const b = new THREE.Box3(new THREE.Vector3(-q.model.w / 2, 0, back), new THREE.Vector3(q.model.w / 2, top, q.model.d / 2 + this.extent.tag));
          pts.push(...cs(b, up.makeTranslation(q.root.position)));
        }
        goal = this.solve(pts, new THREE.Vector3(0, 1.42, 1).normalize(), 1.02);
      }
    }
    if (now || calm.matches || !this.shown) { this.view.eye.copy(goal.eye); this.view.at.copy(goal.at); this.goal = null; this.wake(100); }
    else { this.goal = { from: { eye: this.view.eye.clone(), at: this.view.at.clone() }, to: goal, t: 0 }; this.wake(1200); }
  }

  raised(p) { return p.box.max.y > 6 ? 1.2 : 3.2; }

  // --- Режимы ---

  show(mode) {
    if (this.mode === mode) return;
    this.mode = mode;
    const forge = mode === 'forge';
    this.forge.group.visible = forge; this.gear.visible = !forge;
    this.canvas.style.visibility = mode === 'off' ? 'hidden' : 'visible';
    this.paperMat.uniforms.uDim.value = forge ? .72 : 0;
    this.hover(null);
    this.frameUp(true);
    this.wake(1500);
  }

  /** Экономный режим: во время испытания сцена не должна отбирать мощность. */
  setEco(on) { if (this.eco !== on) { this.eco = on; this.resize(); } }

  select(id) {
    if (this.selected === id) return;
    this.selected = id; this.spin = null;
    this.hover(null);
    this.frameUp();
    this.wake(2000);
  }

  hover(id) {
    if (this.hovered === id) return;
    this.hovered = id;
    this.canvas.style.cursor = id && this.mode === 'gear' ? (id === this.selected ? 'grab' : 'pointer') : '';
    this.hooks.hover?.(id);
    this.wake(500);
  }

  /** Показывает предмет таким, каким его выпустил завод. */
  compare(on) { this.factory = on; this.wake(2500); }

  /** Проигрывает появление: чертёж, тело, износ. */
  intro() {
    this.shown = true;
    const now = this.time;
    this.order.forEach((id, i) => { const p = this.parts.get(id); if (p) p.born = calm.matches ? -99 : now + .15 + i * .16; });
    this.wake(5200);
    this.glint();
  }

  pick() {
    if (this.mode !== 'gear') return null;
    const ray = this.ray ??= new THREE.Raycaster();
    ray.setFromCamera(this.pointer, this.camera);
    let best = null, near = 1e9;
    const inv = new THREE.Matrix4(), r = new THREE.Ray(), hit = new THREE.Vector3();
    for (const p of this.parts.values()) {
      r.copy(ray.ray).applyMatrix4(inv.copy(p.lift.matrixWorld).invert());
      if (r.intersectBox(p.box, hit)) { const d = hit.applyMatrix4(p.lift.matrixWorld).distanceTo(ray.ray.origin); if (d < near) { near = d; best = p; } }
    }
    return best;
  }

  // --- Кадры ---

  /** Просит рисовать ещё ms миллисекунд. Без анимации всё меняется сразу, и хватает пары кадров. */
  wake(ms = 0) {
    this.until = Math.max(this.until, performance.now() + (calm.matches ? Math.min(ms, 120) : ms));
    if (!this.raf && this.mode !== 'off') { this.last = 0; this.raf = requestAnimationFrame(t => this.tick(t)); }
  }

  /** Частота кадров. В покое сцена не рисуется и не греет железо. */
  rate(now) {
    if (this.mode === 'off' || document.hidden) return 0;
    if (this.mode === 'forge' && this.forge.active) return calm.matches ? 2 : this.forge.fps;
    if (now < this.until) return 60;
    if (calm.matches || this.low > 1 || !document.hasFocus()) return 0;
    if (this.mode === 'gear' && (now < this.glintUntil || (this.selected && now < this.until + 45e3))) return 30;
    return 0;
  }

  /** Время от времени по редкому предмету пробегает блик. */
  glint() {
    clearTimeout(this.glintTimer);
    this.glintTimer = setTimeout(() => {
      const rich = [...this.parts.values()].filter(p => p.auraGoal > .2);
      if (rich.length && this.mode === 'gear' && !document.hidden && document.hasFocus() && !calm.matches) {
        const p = rich[Math.floor(Math.random() * rich.length)];
        p.glint = 0; this.glintUntil = performance.now() + 1500;
        if (!this.raf) { this.last = 0; this.raf = requestAnimationFrame(t => this.tick(t)); }
      }
      this.glint();
    }, 3500 + Math.random() * 3000);
  }

  tick(now) {
    this.raf = 0;
    const fps = this.rate(now);
    if (!fps) return;
    this.raf = requestAnimationFrame(t => this.tick(t));
    if (this.last && now - this.last < 1000 / fps - 3) return;
    const gap = this.last && now - this.last, dt = gap ? Math.min(gap / 1000, .3) : .016;
    if (gap && !this.forge.active) this.strain(gap);
    this.last = now; this.time += dt;
    this.update(dt);
    this.odd = !this.odd; this.renderer.shadowMap.autoUpdate = !this.eco || this.odd;
    this.renderer.render(this.scene, this.camera);
    this.hooks.frame?.(this);
  }

  update(dt) {
    const k = calm.matches ? () => 1 : r => 1 - Math.exp(-dt * r);
    if (this.goal) {
      const g = this.goal; g.t = Math.min(g.t + dt / .95, 1);
      const e = ease.inOut(g.t);
      this.view.eye.lerpVectors(g.from.eye, g.to.eye, e); this.view.at.lerpVectors(g.from.at, g.to.at, e);
      if (g.t >= 1) this.goal = null;
    }
    const sway = calm.matches ? 0 : this.mode === 'forge' ? .5 : .9;
    this.drift.lerp(this.pointer, k(3));
    this.camera.position.copy(this.view.eye);
    this.camera.position.x += this.drift.x * sway; this.camera.position.y += this.drift.y * sway * .5;
    this.camera.lookAt(this.view.at);
    if (this.mode === 'forge') this.forge.update(dt, k);
    else for (const p of this.parts.values()) this.animate(p, dt, k);
    this.camera.updateMatrixWorld();
  }

  animate(p, dt, k) {
    const u = p.model.uniforms, sel = p.id === this.selected, t = this.time;
    // Появление: линии чертежа, рост тела по слоям, подъём и старение.
    const age = p.born == null ? -1 : t - p.born;
    const draw = clamp(age / .55), grow = clamp((age - .4) / .75), up = ease.out(clamp((age - 1.05) / .5)), old = ease.inOut(clamp((age - 1.45) / 1.1));
    p.thick.geometry.instanceCount = Math.ceil(p.thick.userData.total * draw); p.thin.geometry.instanceCount = Math.ceil(p.thin.userData.total * draw);
    p.thick.visible = p.thin.visible = draw > 0;
    for (const l of p.labels) l.material.opacity = clamp(age - .5) * .85;
    u.uReveal.value = grow >= 1 ? 1 : grow; p.model.body.visible = grow > 0;
    if (!!p.solid !== (grow >= 1)) { p.solid = grow >= 1; p.model.body.traverse(o => { if (o.isMesh && !o.material.transparent) o.castShadow = p.solid; }); }
    p.hover += ((this.hovered === p.id && !sel ? 1 : 0) - p.hover) * k(10);
    p.focus += ((sel ? 1 : 0) - p.focus) * k(5);
    p.lift.position.y = up * LIFT + p.hover * .8 + p.focus * this.raised(p);
    // Выбранный предмет поворачивается к зрителю и слегка покачивается.
    const tall = p.box.max.y > 6, sway = calm.matches ? 0 : Math.sin(t * .45) * .28;
    const yaw = sel ? (this.spin ? this.spin.yaw : sway) : 0, pitch = sel ? (this.spin?.pitch ?? 0) + (tall ? 0 : .22) : 0;
    p.yaw += (yaw - p.yaw) * k(this.drag ? 24 : 5); p.pitch += (pitch - p.pitch) * k(this.drag ? 24 : 5);
    p.lift.rotation.set(p.pitch, p.yaw, 0, 'YXZ');
    const target = (this.factory && sel ? 0 : p.wearGoal) * old;
    p.wear += (target - p.wear) * k(4);
    u.uWear.value = p.wear < .004 ? 0 : p.wear;
    for (const s of p.model.swellers) s.morphTargetInfluences[0] = p.wear;
    p.aura.material.uniforms.k.value += (p.auraGoal * up * (1 + p.hover * .5) - p.aura.material.uniforms.k.value) * k(6);
    p.aura.material.uniforms.t.value = calm.matches ? 0 : t;
    const half = p.model.w / 2 + 3;
    if (p.glint != null && (p.glint += dt / 1.3) >= 1) p.glint = null;
    u.uGlint.value = p.glint != null && old >= 1 ? lerp(-half * 1.2, half * 1.2, p.glint) : -99;
    u.uTime.value = t;
    if (!calm.matches) for (const s of p.model.spinners) s.rotation.y -= dt * (sel ? 5 : 1.2);
    p.ghost.visible = p.focus > .02;
    if (sel) this.lineGhost.opacity = p.focus * (this.factory ? .95 : .3);
  }

  /** Точка на экране, к которой крепится подпись предмета. */
  anchor(id) {
    const p = this.parts.get(id);
    if (!p) return null;
    const v = this.tmp ??= new THREE.Vector3();
    v.set(p.root.position.x - p.model.w / 2, 0, p.root.position.z + p.model.d / 2 + (p.model.dims ? 1.25 : .45)).project(this.camera);
    const age = p.born == null ? -1 : this.time - p.born;
    return { x: (v.x + 1) / 2 * this.w, y: (1 - v.y) / 2 * this.h, shown: clamp((age - 1.2) / .4) };
  }
}
