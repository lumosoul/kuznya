// Маленький клиент к протоколу отладки Chrome. Нужен только Node 22+ и сам
// браузер: никаких зависимостей.
import { spawn } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const CHROMES = [process.env.CHROME, '/usr/bin/google-chrome', '/usr/bin/google-chrome-stable', '/usr/bin/chromium', '/usr/bin/chromium-browser', '/snap/bin/chromium',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
  'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'];
export const sleep = ms => new Promise(r => setTimeout(r, ms));

/** Запускает невидимый Chrome. gpu: true просит настоящее видеоядро. */
export async function launch({ width = 1440, height = 900, gpu = true, args = [] } = {}) {
  const bin = CHROMES.find(p => p && existsSync(p));
  if (!bin) throw new Error('Chrome не найден: укажите путь в переменной CHROME');
  const dir = mkdtempSync(join(process.env.KUZNYA_TMP || tmpdir(), 'kuznya-chrome-'));
  const proc = spawn(bin, ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${dir}`, `--window-size=${width},${height}`, '--no-first-run', '--no-default-browser-check', '--disable-background-networking', '--disable-component-update', '--disable-sync', '--mute-audio', '--hide-scrollbars=false',
    ...(gpu ? ['--ignore-gpu-blocklist', '--enable-gpu', ...(process.platform === 'linux' ? ['--use-angle=gl-egl'] : [])] : ['--use-angle=swiftshader', '--enable-unsafe-swiftshader']), ...(process.env.CI && process.platform === 'linux' ? ['--no-sandbox'] : []), ...args, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  const ws = await new Promise((ok, no) => {
    let log = '';
    proc.stderr.on('data', d => { log += d; const m = /DevTools listening on (ws:\S+)/.exec(log); if (m) ok(m[1]); });
    proc.on('exit', c => no(new Error(`Chrome завершился с кодом ${c}: ${log.slice(-600)}`)));
    setTimeout(() => no(new Error('Chrome не ответил: ' + log.slice(-600))), 30000).unref();
  });
  const root = await connect(ws);
  return {
    async page() {
      const { targetId } = await root.send('Target.createTarget', { url: 'about:blank' });
      const { sessionId } = await root.send('Target.attachToTarget', { targetId, flatten: true });
      return new Page(root, sessionId, targetId, { width, height });
    },
    async close() {
      await Promise.race([root.send('Browser.close').catch(() => {}), sleep(3000)]);
      if (proc.exitCode == null) proc.kill();
      for (let i = 0; i < 10; i++) { try { rmSync(dir, { recursive: true, force: true }); break; } catch { await sleep(300); } }
    },
  };
}

async function connect(url) {
  const ws = new WebSocket(url), waiting = new Map(), handlers = [];
  await new Promise((ok, no) => { ws.onopen = ok; ws.onerror = () => no(new Error('Нет связи с Chrome')); });
  let id = 0;
  ws.onmessage = e => {
    const m = JSON.parse(e.data);
    if (m.id) { const w = waiting.get(m.id); waiting.delete(m.id); m.error ? w.no(new Error(m.error.message)) : w.ok(m.result); } else handlers.forEach(h => h(m));
  };
  // Закрытый браузер уже ничего не ответит: без этого ждать пришлось бы вечно.
  ws.onclose = () => { waiting.forEach(w => w.no(new Error('Chrome закрыт'))); waiting.clear(); };
  return {
    on: h => handlers.push(h),
    send: (method, params = {}, sessionId) => new Promise((ok, no) => {
      if (ws.readyState !== WebSocket.OPEN) { no(new Error('Chrome закрыт')); return; }
      waiting.set(++id, { ok, no });
      ws.send(JSON.stringify({ id, method, params, sessionId }));
    }),
  };
}

class Page {
  constructor(root, session, target, size) {
    this.root = root; this.session = session; this.target = target; this.size = size; this.errors = []; this.logs = [];
    root.on(m => {
      if (m.sessionId !== session) return;
      const p = m.params;
      if (m.method === 'Runtime.exceptionThrown') this.errors.push(p.exceptionDetails.exception?.description ?? p.exceptionDetails.text);
      if (m.method === 'Runtime.consoleAPICalled') { const t = p.args.map(a => a.value ?? a.description ?? '').join(' '); this.logs.push(`${p.type}: ${t}`); if (p.type === 'error') this.errors.push(t); }
      if (m.method === 'Log.entryAdded' && p.entry.level === 'error') this.errors.push(p.entry.text + ' ' + (p.entry.url ?? ''));
    });
  }
  send(method, params) { return this.root.send(method, params, this.session); }
  async open(url) {
    for (const d of ['Page', 'Runtime', 'Log', 'Network']) await this.send(d + '.enable');
    await this.resize(this.size.width, this.size.height);
    await this.send('Page.navigate', { url });
  }
  /** Обрывает первые n загрузок файла, дальше пропускает. */
  async breakLoads(path, n) {
    this.root.on(m => {
      if (m.sessionId !== this.session || m.method !== 'Fetch.requestPaused') return;
      const { requestId } = m.params;
      (n-- > 0 ? this.send('Fetch.failRequest', { requestId, errorReason: 'ConnectionAborted' }) : this.send('Fetch.continueRequest', { requestId })).catch(() => {});
    });
    await this.send('Fetch.enable', { patterns: [{ urlPattern: '*' + path }] });
  }
  close() { return this.root.send('Target.closeTarget', { targetId: this.target }).catch(() => {}); }
  resize(width, height, scale = 1) { return this.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile: false }); }
  media(features) { return this.send('Emulation.setEmulatedMedia', { features }); }
  async eval(code) {
    const r = await this.send('Runtime.evaluate', { expression: code, awaitPromise: true, returnByValue: true, userGesture: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
    return r.result.value;
  }
  async wait(code, ms = 15000, what = code) { for (const end = Date.now() + ms; ;) { if (await this.eval(`!!(${code})`).catch(() => false)) return; if (Date.now() > end) throw new Error('Не дождались: ' + what + (this.errors.length ? '\nОшибки страницы: ' + this.errors.join('\n') : '')); await sleep(100); } }
  async shot(file) { const { data } = await this.send('Page.captureScreenshot', { format: 'png' }); writeFileSync(file, Buffer.from(data, 'base64')); return file; }
  async click(x, y) { for (const type of ['mouseMoved', 'mousePressed', 'mouseReleased']) await this.send('Input.dispatchMouseEvent', { type, x, y, button: type === 'mouseMoved' ? 'none' : 'left', clickCount: 1 }); }
  move(x, y) { return this.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y }); }
  /** Щёлкает по видимому элементу с заданным текстом. */
  async press(text, selector = 'button, a, label') {
    const p = await this.eval(`(() => { const e = [...document.querySelectorAll(${JSON.stringify(selector)})].find(e => e.textContent.trim().startsWith(${JSON.stringify(text)}) && e.getClientRects().length && !e.disabled); if (!e) return null; e.scrollIntoView({ block: 'nearest' }); const b = e.getBoundingClientRect(); return [b.left + b.width / 2, b.top + b.height / 2]; })()`);
    if (!p) throw new Error('Нет кнопки: ' + text);
    await this.click(...p);
  }
  async key(key, modifiers = 0) { const code = { Enter: 13, Escape: 27, Tab: 9, ArrowLeft: 37, ArrowRight: 39, ' ': 32 }[key]; for (const type of ['keyDown', 'keyUp']) await this.send('Input.dispatchKeyEvent', { type, key, code: key === ' ' ? 'Space' : key, windowsVirtualKeyCode: code, modifiers, ...(type === 'keyDown' && key === 'Enter' ? { text: '\r' } : {}) }); }
}

/** Запускает «Кузню» без окна и возвращает её адрес. */
export async function kuznya(bin, env = {}, args = []) {
  const proc = spawn(bin, args, { env: { ...process.env, KUZNYA_NO_WINDOW: '1', ...env }, stdio: ['ignore', 'pipe', 'pipe'] });
  let err = ''; proc.stderr.on('data', d => { err += d; });
  const url = await new Promise((ok, no) => {
    let out = '';
    proc.stdout.on('data', d => { out += d; const m = /http:\S+/.exec(out); if (m) ok(m[0]); });
    proc.on('exit', c => no(new Error(`«Кузня» завершилась с кодом ${c}: ${err}`)));
    setTimeout(() => no(new Error('«Кузня» не назвала адрес: ' + err)), 30000).unref();
  });
  return { url, proc, exited: new Promise(r => proc.on('exit', r)), stop: () => { if (proc.exitCode == null) proc.kill('SIGTERM'); } };
}
