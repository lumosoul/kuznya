// Нагрузка для видеоядра. Каждый кадр решает одну и ту же задачу, поэтому у
// исправного ядра все кадры одинаковы. Целые числа сверяются с ответом,
// который заранее посчитал процессор, дробные — с первым кадром.

const MAX = 1 << 17, clamp = (v, a, b) => Math.min(Math.max(v, a), b);
const SIZE = 512, OPS = 4 * 12 + 24; // операций на пиксель за один шаг цикла

const VERT = `#version 300 es
void main() { vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2); gl_Position = vec4(p * 2. - 1., 0., 1.); }`;

const FRAG = `#version 300 es
precision highp float; precision highp int;
uniform int uSteps;
out uvec4 o;
void main() {
  uvec2 q = uvec2(gl_FragCoord.xy);
  uvec4 h = uvec4(q.x * 1597334677u, q.y * 3812015801u, q.x ^ (q.y << 9), q.x + q.y * 65537u);
  vec4 a = vec4(h & 1023u) / 1024., b = a.wzyx, c = a.yxwz, d = a.zwxy;
  for (int i = 0; i < uSteps; i++) {
    a = a * .61 + b * .3713; b = b * .57 + c * .4177; c = c * .53 + d * .4591; d = d * .59 + a.yzwx * .3989;
    h = h * 1664525u + 1013904223u;
    h.x += h.y * h.w; h.y += h.z * h.x; h.z += h.x * h.y; h.w += h.y * h.z;
    h ^= h >> 16u;
  }
  o = uvec4(h.x ^ h.z, h.y ^ h.w, floatBitsToUint(a.x + b.y + c.z + d.w), floatBitsToUint(a.w - b.x + c.y - d.z));
}`;

/** Та же целочисленная задача на процессоре. */
export function answer(x, y, steps) {
  const m = Math.imul;
  let [a, b, c, d] = [m(x, 1597334677), m(y, 3812015801), x ^ (y << 9), x + m(y, 65537)];
  for (let i = 0; i < steps; i++) {
    a = m(a, 1664525) + 1013904223 | 0; b = m(b, 1664525) + 1013904223 | 0; c = m(c, 1664525) + 1013904223 | 0; d = m(d, 1664525) + 1013904223 | 0;
    a = a + m(b, d) | 0; b = b + m(c, a) | 0; c = c + m(a, b) | 0; d = d + m(b, c) | 0;
    a ^= a >>> 16; b ^= b >>> 16; c ^= c >>> 16; d ^= d >>> 16;
  }
  return [(a ^ c) >>> 0, (b ^ d) >>> 0];
}

/** Имя видеоядра без обёртки, в которую его заворачивает браузер. */
export function rendererName(raw) {
  const m = /^ANGLE \((.*)\)$/.exec(raw || '');
  if (!m) return raw || '';
  const parts = m[1].split(', ');
  return (parts[1] || parts[0]).replace(/^ANGLE Metal Renderer: /, '').replace(/^Vulkan [\d.]+ \((.*)\)$/, '$1').replace(/\s*\(0x[0-9A-Fa-f]+\)/g, '').replace(/ Direct3D\d+.*$/, '').replace(/^.*?(NVIDIA|AMD|Intel)(?=.*\1)/, '').trim();
}

const wait = ms => new Promise(r => setTimeout(r, ms));

/** Готовит видеоядро к работе. Бросает ошибку с понятным объяснением. */
function open(power) {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 4;
  const gl = canvas.getContext('webgl2', { antialias: false, depth: false, alpha: false, powerPreference: power });
  if (!gl) throw new Error('Браузер не даёт доступа к видеоядру. Включите в его настройках аппаратное ускорение.');
  const info = gl.getExtension('WEBGL_debug_renderer_info');
  const raw = String(gl.getParameter(info ? info.UNMASKED_RENDERER_WEBGL : gl.RENDERER) || '');
  const shader = (type, src) => { const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s); return s; };
  const prog = gl.createProgram();
  gl.attachShader(prog, shader(gl.VERTEX_SHADER, VERT)); gl.attachShader(prog, shader(gl.FRAGMENT_SHADER, FRAG)); gl.linkProgram(prog);
  if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) throw new Error('Видеодрайвер не собрал программу испытания: ' + gl.getProgramInfoLog(prog));
  const tex = gl.createTexture(); gl.bindTexture(gl.TEXTURE_2D, tex); gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA32UI, SIZE, SIZE);
  const fbo = gl.createFramebuffer(); gl.bindFramebuffer(gl.FRAMEBUFFER, fbo); gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  gl.viewport(0, 0, SIZE, SIZE); gl.useProgram(prog); gl.bindVertexArray(gl.createVertexArray());
  const pbo = gl.createBuffer(); gl.bindBuffer(gl.PIXEL_PACK_BUFFER, pbo); gl.bufferData(gl.PIXEL_PACK_BUFFER, SIZE * SIZE * 16, gl.STREAM_READ);
  const steps = gl.getUniformLocation(prog, 'uSteps');
  return {
    gl, raw, name: rendererName(raw), software: /swiftshader|llvmpipe|softpipe|basic render|\bwarp\b|software/i.test(raw),
    draw(n) { gl.uniform1i(steps, n); gl.drawArrays(gl.TRIANGLES, 0, 3); return gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0); },
    async done(sync, every = 4) {
      gl.flush();
      for (;;) {
        const s = gl.clientWaitSync(sync, 0, 0);
        if (s === gl.ALREADY_SIGNALED || s === gl.CONDITION_SATISFIED) break;
        if (gl.isContextLost() || s === gl.WAIT_FAILED) throw new Error('Видеодрайвер сбросился под нагрузкой. Так бывает при перегреве, нехватке питания или неисправности видеоядра.');
        await wait(every);
      }
      gl.deleteSync(sync);
    },
    async read() {
      gl.readPixels(0, 0, SIZE, SIZE, gl.RGBA_INTEGER, gl.UNSIGNED_INT, 0);
      await this.done(gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0));
      const out = new Uint32Array(SIZE * SIZE * 4);
      gl.getBufferSubData(gl.PIXEL_PACK_BUFFER, 0, out);
      return out;
    },
    close() { gl.getExtension('WEBGL_lose_context')?.loseContext(); },
  };
}

/** Проверяет кадр по ответам процессора в нескольких точках. */
function checkInts(frame, steps) {
  for (let i = 0; i < 24; i++) {
    const x = (i * 211 + 17) % SIZE, y = (i * 97 + 5) % SIZE, [u, v] = answer(x, y, steps), k = (y * SIZE + x) * 4;
    if (frame[k] !== u || frame[k + 1] !== v) return false;
  }
  return true;
}

/**
 * Нагружает видеоядро seconds секунд и раз в секунду сообщает скорость.
 * Возвращает итог. Остановить можно через signal.
 */
export async function gpuLoad({ seconds, power = 'high-performance', signal, onReport }) {
  const g = open(power), base = { renderer: g.name, software: g.software };
  const out = { ...base, rate: 0, frames: 0, artifacts: 0 };
  try {
    // Подбираем длину кадра: около 10 мс. Короткие кадры грузили бы не столько
    // видеоядро, сколько процессор. Измеряем пачкой, чтобы ожидание не мешало.
    let steps = 64;
    for (const end = performance.now() + 2500; ;) {
      const from = performance.now(), batch = 6;
      for (let i = 1; i < batch; i++) g.gl.deleteSync(g.draw(steps));
      await g.done(g.draw(steps), 0);
      const ms = Math.max(performance.now() - from, .5) / batch;
      if ((ms > 8 && ms < 14) || steps >= MAX || performance.now() > end) break;
      steps = Math.round(Math.min(Math.max(steps * clamp(10 / ms, .25, 6), 16), MAX));
    }
    await g.done(g.draw(steps));
    const etalon = await g.read();
    if (!checkInts(etalon, steps)) out.artifacts++;
    const work = SIZE * SIZE * steps * OPS / 1e9, queue = [], started = performance.now();
    let mark = started, done = 0, checked = started;
    while (!signal.aborted && performance.now() - started < seconds * 1000) {
      while (queue.length < 4) queue.push(g.draw(steps));
      await g.done(queue.shift()); out.frames++; done++;
      const now = performance.now();
      if (now - checked > 700) {
        checked = now;
        while (queue.length) { await g.done(queue.shift()); out.frames++; done++; }
        const frame = await g.read();
        for (let i = 0; i < frame.length; i++) if (frame[i] !== etalon[i]) { out.artifacts++; break; }
      }
      if (now - mark >= 1000) { out.rate = done * work / ((now - mark) / 1000); done = 0; mark = now; await onReport?.({ ...out }); }
    }
    while (queue.length) await g.done(queue.shift());
    return out;
  } finally { g.close(); }
}
