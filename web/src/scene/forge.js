// Кузница: предмет испытывают на наковальне. Всё движение привязано к
// измерениям: молот бьёт чаще, когда железо работает быстрее, металл светится
// по настоящей температуре, трещина — это ошибка.
import * as THREE from 'three';
import { mergeGeometries } from 'three/examples/jsm/utils/BufferGeometryUtils.js';
import { buildPart, screenMap } from './parts.js';
import { palette } from './material.js';
import { calm, clamp, colorOf, ease, lerp } from '../util.js';

const SPARKS = 240, FACE = 5.1; // высота рабочей плоскости наковальни

export class Forge {
  constructor(stage) {
    this.stage = stage;
    this.group = new THREE.Group(); this.group.visible = false;
    this.active = false; this.fps = 24; this.pace = 1; this.heat = 0; this.heatGoal = 0; this.phase = 0; this.flash = 0; this.wear = 0; this.wearGoal = 0; this.shake = 0;
    this.build();
  }

  build() {
    const m = this.mats = palette();
    m.uniforms.uTop.value = 99; m.uniforms.uFloor.value = -9;
    m.uniforms.uWear.value = .13; m.uniforms.uRimPower.value = .12;
    // Профиль наковальни: лапы, шейка, тело, рог.
    const s = new THREE.Shape();
    s.moveTo(-3.4, 0); s.lineTo(3.4, 0); s.lineTo(3.2, .75); s.quadraticCurveTo(1.75, 1.05, 1.6, 2.1); s.quadraticCurveTo(1.7, 3.1, 3.5, 3.5); s.lineTo(4.6, 3.75); s.lineTo(4.6, FACE);
    s.lineTo(-3.6, FACE); s.lineTo(-3.6, FACE - .3); s.lineTo(-4.3, FACE - .34); s.quadraticCurveTo(-2.4, 3.2, -1.6, 2.1); s.quadraticCurveTo(-1.75, 1.05, -3.2, .75); s.closePath();
    const body = new THREE.ExtrudeGeometry(s, { depth: 2.7, bevelEnabled: true, bevelThickness: .16, bevelSize: .1, bevelSegments: 3, curveSegments: 10 }).translate(0, 0, -1.35).toNonIndexed();
    const horn = new THREE.CylinderGeometry(.12, 1.12, 4.4, 28, 6).rotateZ(Math.PI / 2).toNonIndexed(), p = horn.attributes.position;
    for (let i = 0; i < p.count; i++) { const u = (2.2 - p.getX(i)) / 4.4; p.setY(i, p.getY(i) * .78 + (u ** 2) * .55); }
    horn.translate(-6.2, FACE - 1.16, 0); horn.computeVertexNormals();
    const anvil = new THREE.Mesh(mergeGeometries([body, horn]), m.get('gunmetal'));
    const block = new THREE.Mesh(new THREE.CylinderGeometry(4.5, 4.9, 3.4, 40).translate(0, -1.7, 0), new THREE.MeshStandardMaterial({ color: '#4a3524', roughness: .9 }));
    const ring = new THREE.Mesh(new THREE.TorusGeometry(4.62, .16, 8, 48).rotateX(Math.PI / 2).translate(0, -.7, 0), m.get('gunmetal'));
    // Молот на длинной рукояти. Ось качания далеко справа.
    this.arm = new THREE.Group(); this.arm.position.set(11.5, FACE + 1.3, 0);
    const head = new THREE.Group(); head.position.set(-11.2, 0, 0);
    const steel = m.get('steel');
    head.add(new THREE.Mesh(new THREE.CylinderGeometry(1.02, 1.02, 1.1, 8).rotateY(Math.PI / 8).translate(0, -.75, 0), steel), new THREE.Mesh(new THREE.BoxGeometry(1.5, 1.6, 1.5).translate(0, .3, 0), m.get('gunmetal')),
      new THREE.Mesh(new THREE.CylinderGeometry(.35, .95, 1.5, 8).rotateY(Math.PI / 8).translate(0, 1.8, 0), steel));
    const shaft = new THREE.Mesh(new THREE.CylinderGeometry(.23, .33, 11.5, 14).rotateZ(Math.PI / 2).translate(-5.4, .35, 0), new THREE.MeshStandardMaterial({ color: '#7a5636', roughness: .65 }));
    this.arm.add(head, shaft);
    this.holder = new THREE.Group(); this.holder.position.set(.35, FACE + .04, 0);
    this.glow = new THREE.PointLight('#ff8a35', 0, 26, 1.7); this.glow.position.set(.4, FACE + 1.6, 1.6);
    this.group.add(anvil, block, ring, this.arm, this.holder, this.glow);
    this.group.traverse(o => { if (o.isMesh) o.castShadow = o.receiveShadow = true; });
    this.group.position.y = 3.4;
    // Искры — короткие отрезки вдоль скорости.
    const g = new THREE.BufferGeometry();
    this.sp = { pos: new Float32Array(SPARKS * 3), vel: new Float32Array(SPARKS * 3), life: new Float32Array(SPARKS), next: 0 };
    g.setAttribute('position', new THREE.BufferAttribute(new Float32Array(SPARKS * 6), 3)); g.setAttribute('color', new THREE.BufferAttribute(new Float32Array(SPARKS * 6), 3));
    this.sparks = new THREE.LineSegments(g, new THREE.LineBasicMaterial({ vertexColors: true, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false, toneMapped: false }));
    this.sparks.frustumCulled = false;
    this.group.add(this.sparks);
  }

  points() {
    const y = this.group.position.y;
    return [[-8.6, y + FACE, 0], [6.6, y, 0], [-4.4, y - 3.4, 3], [4.8, y - 3.4, 3], [0, y + 13, 0]].map(p => new THREE.Vector3(...p));
  }

  /** Кладёт предмет на наковальню. */
  setItem(item) {
    const key = JSON.stringify(item?.look);
    this.item = item;
    if (this.key !== key) {
      this.key = key;
      if (this.part) { this.holder.remove(this.part.body); this.part.mats.dispose(); this.part.body.traverse(o => o.geometry?.dispose()); this.part = null; }
      if (item) {
        const p = this.part = buildPart(item.look), k = Math.min(7.2 / p.w, 5 / p.d, 1.25);
        p.body.scale.setScalar(k); p.k = k;
        for (const s of p.screens) { const map = screenMap(item); s.material.map?.dispose(); s.material.map = s.material.emissiveMap = map; }
        this.holder.add(p.body);
      }
    }
    if (this.part) { this.part.uniforms.uRim.value.set(colorOf(item)); this.part.uniforms.uRimPower.value = .3; }
    this.stage.wake(800);
  }

  /** Начинает или заканчивает ковку. */
  run(on, fps = 24) {
    this.active = on; this.fps = fps;
    if (on) { this.phase = .3; this.wearGoal = 0; }
    else this.heatGoal = 0;
    this.stage.wake(3500);
  }

  /** pace — скорость работы относительно начальной, tempC — температура. */
  feed({ pace, tempC, errors }) {
    if (pace != null && Number.isFinite(pace)) this.pace = clamp(pace, .3, 1.6);
    if (tempC != null) this.heatGoal = clamp((tempC - 48) / 50) ** 1.15;
    if (errors) this.wearGoal = clamp(.45 + errors * .04, 0, 1);
  }

  strike() {
    this.flash = 1; this.shake = 1;
    const { pos, vel, life } = this.sp, n = Math.round(lerp(10, 34, this.heat));
    for (let i = 0; i < n; i++) {
      const j = this.sp.next = (this.sp.next + 1) % SPARKS, a = Math.random() * 6.283, v = 5 + Math.random() * 13;
      pos.set([.35 + (Math.random() - .5) * 1.6, FACE + .5, (Math.random() - .5) * 1.4], j * 3);
      vel.set([Math.cos(a) * v * .8, 3 + Math.random() * 8, Math.sin(a) * v * .55], j * 3);
      life[j] = .45 + Math.random() * .55;
    }
  }

  update(dt, k) {
    this.heat += (this.heatGoal - this.heat) * k(1.6);
    this.wear += (this.wearGoal - this.wear) * k(3);
    if (this.active && !calm.matches) {
      const before = this.phase;
      this.phase = (this.phase + dt * this.pace / 1.05) % 1;
      if (before < .97 && (this.phase >= .97 || this.phase < before)) this.strike();
      if (before > this.phase && before < .97) this.phase = 0;
    }
    // Подъём медленный, удар быстрый, после удара лёгкий отскок.
    const t = this.phase, rest = .5;
    const up = t < .1 ? .12 * Math.sin(t / .1 * Math.PI) : t < .74 ? ease.inOut((t - .1) / .64) : t < .84 ? 1 : 1 - ((t - .84) / .13) ** 2;
    const goal = this.active ? clamp(up) : rest;
    this.angle = this.active && !calm.matches ? goal : lerp(this.angle ?? rest, goal, k(4));
    const thick = this.part ? this.part.height * this.part.k : 0, tall = thick > 4;
    this.arm.position.y = FACE + 1.34 + (tall ? 0 : thick);
    this.arm.rotation.z = -(tall ? .16 + this.angle * .3 : this.angle * .4);
    this.flash = Math.max(this.flash - dt * 5, 0); this.shake *= 1 - k(14);
    if (this.part) {
      const u = this.part.uniforms;
      u.uHeat.value = clamp(this.heat + this.flash * .16 * (.4 + this.heat), 0, 1.15); u.uTime.value += dt; u.uWear.value = this.wear;
      this.part.body.scale.y = this.part.k * (1 - this.shake * .05);
      if (!calm.matches) for (const s of this.part.spinners) s.rotation.y -= dt * (this.active ? 16 : 1.5);
    }
    this.glow.intensity = this.heat * 130 * (1 + this.flash * .5) + this.flash * 26;
    this.stage.camera.position.y += this.shake * .05 * Math.sin(this.stage.time * 70);
    this.fly(dt);
  }

  fly(dt) {
    const { pos, vel, life } = this.sp, a = this.sparks.geometry.attributes, P = a.position.array, C = a.color.array;
    let alive = false;
    for (let j = 0; j < SPARKS; j++) {
      const i = j * 3, o = j * 6;
      if (life[j] <= 0) { P.fill(0, o, o + 6); C.fill(0, o, o + 6); continue; }
      alive = true; life[j] -= dt;
      vel[i + 1] -= 24 * dt;
      for (let c = 0; c < 3; c++) pos[i + c] += vel[i + c] * dt;
      if (pos[i + 1] < -3.3) { pos[i + 1] = -3.3; vel[i + 1] *= -.35; vel[i] *= .6; vel[i + 2] *= .6; }
      const b = clamp(life[j] * 2.2);
      for (let c = 0; c < 3; c++) { P[o + c] = pos[i + c]; P[o + 3 + c] = pos[i + c] - vel[i + c] * .028; }
      C[o] = 2.4 * b; C[o + 1] = 1.35 * b * b; C[o + 2] = .45 * b * b * b; C[o + 3] = .9 * b * b; C[o + 4] = .22 * b * b * b; C[o + 5] = 0;
    }
    a.position.needsUpdate = a.color.needsUpdate = true;
    this.sparks.visible = alive;
  }
}
