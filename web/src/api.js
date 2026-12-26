// Связь с программой: запросы и поток событий.

/** Ошибки программы начинаются со строчной буквы, а в окне это предложения. */
const sentence = s => s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.');

async function call(path, body) {
  const r = await fetch(path, body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(sentence(data.error || `программа ответила кодом ${r.status}`));
  return data;
}

export const api = {
  state: () => call('/api/state'),
  refresh: () => call('/api/refresh', {}),
  start: options => call('/api/trial', options),
  stop: () => call('/api/trial/stop', {}),
  gpu: report => call('/api/gpu', report),
  collector: enabled => call('/api/collector', { enabled }),
};

/** Подписывается на события. Браузер сам восстанавливает связь. */
export function listen(handlers) {
  const s = new EventSource('/api/events');
  for (const [type, f] of Object.entries(handlers)) if (type !== 'online') s.addEventListener(type, e => f(JSON.parse(e.data)));
  s.onopen = () => handlers.online?.(true);
  s.onerror = () => handlers.online?.(false);
  return s;
}
