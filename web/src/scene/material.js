// Материалы предметов. Износ виден только формой: сбитые углы, царапины,
// трещины, раковины. Накал показывает настоящую температуру.
import * as THREE from 'three';

const NOISE = /* glsl */`
uniform float uWear, uHeat, uReveal, uTime, uGlint, uRimPower, uFloor, uTop;
uniform vec3 uRim;
uniform vec2 uHalf;
varying vec3 vPart;
varying vec3 vPartN;
float hash31(vec3 p) { p = fract(p * vec3(.1031, .1030, .0973)); p += dot(p, p.yxz + 33.33); return fract((p.x + p.y) * p.z); }
float noise3(vec3 x) {
  vec3 i = floor(x), f = fract(x); f = f * f * (3. - 2. * f);
  return mix(mix(mix(hash31(i), hash31(i + vec3(1, 0, 0)), f.x), mix(hash31(i + vec3(0, 1, 0)), hash31(i + vec3(1, 1, 0)), f.x), f.y),
             mix(mix(hash31(i + vec3(0, 0, 1)), hash31(i + vec3(1, 0, 1)), f.x), mix(hash31(i + vec3(0, 1, 1)), hash31(i + vec3(1, 1, 1)), f.x), f.y), f.z);
}
vec2 hash22(vec2 p) { vec3 q = fract(p.xyx * vec3(.1031, .1030, .0973)); q += dot(q, q.yzx + 33.33); return fract((q.xx + q.yz) * q.zy); }
/** Расстояние до излома: граница между ячейками Вороного. */
float shard(vec2 p) {
  vec2 n = floor(p), f = fract(p), near, r; float d = 8., e = 8.;
  for (int j = -1; j <= 1; j++) for (int i = -1; i <= 1; i++) { vec2 g = vec2(i, j), o = g + hash22(n + g) - f; float q = dot(o, o); if (q < d) { d = q; near = o; } }
  for (int j = -2; j <= 2; j++) for (int i = -2; i <= 2; i++) { vec2 g = vec2(i, j); r = g + hash22(n + g) - f; if (dot(near - r, near - r) > .0001) e = min(e, dot(.5 * (near + r), normalize(r - near))); }
  return e;
}
float fbm(vec3 p) { return .53 * noise3(p) + .27 * noise3(p * 2.03 + 5.) + .2 * noise3(p * 4.1 + 9.); }
`;

/** Создаёт набор материалов одного предмета с общими параметрами износа. */
export function palette() {
  const uniforms = {
    uWear: { value: 0 }, uHeat: { value: 0 }, uReveal: { value: 1 }, uTime: { value: 0 }, uGlint: { value: -1 },
    uRim: { value: new THREE.Color('#A6B4C2') }, uRimPower: { value: .35 }, uFloor: { value: 0 }, uTop: { value: 1 }, uHalf: { value: new THREE.Vector2(5, 5) },
  };
  const cache = new Map();
  const spec = {
    steel: ['#aab3bb', 1, .3, 1], nickel: ['#ced1d4', 1, .2, .8], alu: ['#98a2ac', 1, .4, .35], gunmetal: ['#4c565f', .9, .38, .9],
    dark: ['#262d34', .35, .5, .3], black: ['#12161a', .1, .55, 0], rubber: ['#171b1f', 0, .85, 0], pcb: ['#173229', .15, .48, 0], board: ['#14202a', .15, .5, 0],
    gold: ['#cfa85e', 1, .28, .5], chip: ['#1a1e22', .05, .42, 0], silicon: ['#566173', .95, .13, 0], ceramic: ['#a8957a', .1, .6, 0], cell: ['#39414a', .45, .42, 0],
    key: ['#2a3138', .05, .62, 0], white: ['#d8dee3', .05, .5, .1],
  };
  const patch = (m, rust, brittle = 1) => {
    m.onBeforeCompile = s => {
      Object.assign(s.uniforms, uniforms, { uRust: { value: rust }, uBrittle: { value: brittle } });
      s.vertexShader = s.vertexShader
        .replace('#include <common>', `#include <common>\n${NOISE}`)
        .replace('#include <begin_vertex>', `#include <begin_vertex>
          vPart = position; vPartN = normal;
          #ifdef USE_INSTANCING
            vPart = (instanceMatrix * vec4(position, 1.)).xyz;
          #endif
          float corner = 1. - max(max(abs(normal.x), abs(normal.y)), abs(normal.z));
          transformed -= normal * corner * smoothstep(.12, 1., uWear) * .42 * smoothstep(.35, .8, noise3(vPart * 1.9 + 3.));`);
      s.fragmentShader = s.fragmentShader
        .replace('#include <common>', `#include <common>\n${NOISE}\nuniform float uRust, uBrittle;\nfloat wGrime, wPit, wCrack, wEdge, wScratch, wHeight;`)
        .replace('#include <clipping_planes_fragment>', `#include <clipping_planes_fragment>
          float cut = mix(uFloor - .02, uTop + .02, uReveal);
          if (vPart.y > cut) discard;`)
        .replace('#include <color_fragment>', `#include <color_fragment>
          wGrime = wPit = wCrack = wEdge = wScratch = wHeight = 0.;
          if (uWear > .002) {
            // Каждый вид повреждений начинается со своей степени износа:
            // сначала царапины и потёртые грани, потом грязь, трещины и ржавчина.
            float w = uWear;
            float mid = fbm(vPart * 2.6 + 11.), fine = noise3(vPart * 9. + 31.), dust = fbm(vPart * 1.1 + 3.) + .22 * (fine - .5);
            wGrime = smoothstep(.62 - .22 * w, 1.02 - .3 * w, dust) * smoothstep(.06, .6, w);
            float thr = .72 - .24 * w + .22 * (1. - uRust); wPit = smoothstep(thr, thr + .035, mid + .12 * (fine - .5)) * smoothstep(.2, .4, w) * step(.01, uRust);
            float k = clamp((w - .22) / .78, 0., 1.); // трещины: у крепкой детали их ещё нет
            if (k > 0. && uBrittle > .5) {
              vec2 c = vPart.xz + vPart.y * vec2(.6, .8) + .16 * vec2(noise3(vPart * 3.1), noise3(vPart * 3.1 + 17.));
              float vein = shard(c * .62 + 4.), hair = shard(c * 1.7 + 9.), zone = noise3(vPart * .42 + 20.);
              float seam = .004 + .02 * w * noise3(vPart * 1.3 + 7.);
              wCrack = (1. - smoothstep(seam, seam + fwidth(vein) * 1.3 + .002, vein)) * smoothstep(.80 - .72 * k, .85 - .72 * k, zone) * smoothstep(0., .12, k);
              wCrack = max(wCrack, .8 * (1. - smoothstep(.006, .006 + fwidth(hair) * 1.3, hair)) * smoothstep(.86 - .5 * k, .9 - .5 * k, zone) * smoothstep(.15, .5, k));
            }
            float bevel = 1. - max(max(abs(vPartN.x), abs(vPartN.y)), abs(vPartN.z));
            wEdge = smoothstep(.03, .2, bevel) * smoothstep(.02, .3, w) * smoothstep(.80 - .75 * w, 1. - .7 * w, noise3(vPart * 2.4) + .2 * fine);
            vec2 q = mat2(.8, -.6, .6, .8) * vPart.xz;
            float cover = .955 - .05 * smoothstep(0., .5, w), len = noise3(vPart * .9 + 60.);
            wScratch = smoothstep(cover, cover + .03, noise3(vec3(q.x * .5, q.y * 24., 2.))) + smoothstep(cover + .01, cover + .04, noise3(vec3(q.y * .4 + 9., q.x * 19., 7.)));
            wScratch *= smoothstep(.0, .12, w) * smoothstep(.62 - .6 * w, .74 - .6 * w, len) * step(.5, vPartN.y);
            wHeight = -wCrack * .06 - wPit * .02 - wScratch * .004;
            vec3 clean = diffuseColor.rgb;
            float lum = dot(clean, vec3(.3, .5, .2));
            diffuseColor.rgb = mix(clean, clean * .5 + vec3(.012, .011, .010), wGrime * .7);
            diffuseColor.rgb = mix(diffuseColor.rgb, vec3(1., .40, .14) * (.05 + .16 * lum) * (.4 + 1.1 * fine), wPit * .96);
            diffuseColor.rgb = mix(diffuseColor.rgb, min(clean * 1.7 + .10, vec3(.62)), clamp(wEdge * .8 + wScratch * .5, 0., 1.));
            diffuseColor.rgb *= 1. - .92 * wCrack;
          }`)
        .replace('#include <metalnessmap_fragment>', `#include <metalnessmap_fragment>
          roughnessFactor = mix(roughnessFactor, .92, clamp(max(wGrime * .7, wPit) + wCrack, 0., 1.));
          roughnessFactor = mix(roughnessFactor, .35, wEdge * .6);
          metalnessFactor = mix(mix(metalnessFactor, .85, wEdge * .6), .05, clamp(wPit + wCrack, 0., 1.));`)
        .replace('#include <normal_fragment_maps>', `#include <normal_fragment_maps>
          if (uWear > .002) {
            vec3 px = dFdx(-vViewPosition), py = dFdy(-vViewPosition);
            vec3 r1 = cross(py, normal), r2 = cross(normal, px);
            float det = dot(px, r1) * faceDirection;
            vec3 grad = sign(det) * (dFdx(wHeight) * r1 + dFdy(wHeight) * r2);
            normal = normalize(abs(det) * normal - grad);
          }`)
        .replace('#include <emissivemap_fragment>', `#include <emissivemap_fragment>
          float rim = pow(1. - clamp(dot(normalize(vViewPosition), nonPerturbedNormal), 0., 1.), 3.2);
          totalEmissiveRadiance += uRim * rim * uRimPower;
          float band = vPart.x * .8 + vPart.z * .35 - uGlint;
          totalEmissiveRadiance += (uRim * .5 + .5) * exp(-band * band * 7.) * .55 * step(-90., uGlint);
          if (uHeat > .001) {
            // Цвет каления: тёмно-красный, вишнёвый, оранжевый, соломенный. Середина
            // горячее краёв, рисунок детали остаётся виден.
            float core = 1. - .5 * smoothstep(.0, 1., length(vPart.xz / uHalf));
            float t = clamp(uHeat * core * (.86 + .3 * fbm(vPart * .7 + vec3(0., uTime * .25, 0.))), 0., 1.15);
            vec3 hot = vec3(smoothstep(.0, .55, t), .62 * smoothstep(.16, 1.05, t), .2 * smoothstep(.75, 1.3, t));
            float ink = dot(diffuseColor.rgb, vec3(.3, .5, .2));
            totalEmissiveRadiance += hot * hot * (.34 + 1.5 * smoothstep(.0, .22, ink)) * smoothstep(.0, .4, t) * (1. - .6 * wCrack);
            diffuseColor.rgb *= 1. - .7 * smoothstep(.2, .9, t);
          }
          if (uReveal < 1.) totalEmissiveRadiance += (uRim + .35) * exp(-(cut - vPart.y) * 16.) * 1.8;`);
    };
    m.customProgramCacheKey = () => 'wear';
    return m;
  };
  const get = name => {
    if (!cache.has(name)) {
      const [color, metalness, roughness, rust] = spec[name];
      cache.set(name, patch(new THREE.MeshStandardMaterial({ color, metalness, roughness, envMapIntensity: metalness > .5 ? 1.15 : .7 }), rust, name === 'cell' || name === 'rubber' ? 0 : 1)); // мягкое не трескается
    }
    return cache.get(name);
  };
  return {
    uniforms, get,
    /** Материал с рисунком: наклейки, кристаллы, экраны. */
    textured(map, { metalness = .1, roughness = .5, emissive = 0, rust = 0 } = {}) {
      const m = new THREE.MeshStandardMaterial({ map, metalness, roughness, envMapIntensity: .8 });
      if (emissive) Object.assign(m, { emissive: new THREE.Color('#ffffff'), emissiveMap: map, emissiveIntensity: emissive });
      cache.set(Symbol(), m);
      return patch(m, rust);
    },
    glass: () => {
      const m = new THREE.MeshPhysicalMaterial({ color: '#9fc4e6', metalness: 0, roughness: .06, transparent: true, opacity: .16, envMapIntensity: 1.6, depthWrite: false });
      cache.set(Symbol(), m);
      return m;
    },
    dispose() { for (const m of cache.values()) { m.map?.dispose(); m.dispose(); } },
  };
}
