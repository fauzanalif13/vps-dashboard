// Small DOM and API helpers. Everything is built with textContent, never
// innerHTML, so data from the server can't inject markup.
import { t, tr, locale } from './i18n.js';

export function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  if (props) {
    for (const [k, v] of Object.entries(props)) {
      if (v == null || v === false) continue;
      if (k === 'class') el.className = v;
      else if (k === 'style' && typeof v === 'object') Object.assign(el.style, v);
      else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2).toLowerCase(), v);
      else if (k === 'value') el.value = v;
      else if (k === 'checked' || k === 'disabled' || k === 'selected' || k === 'indeterminate') el[k] = !!v;
      else if (k === 'dataset') Object.assign(el.dataset, v);
      else el.setAttribute(k, v === true ? '' : v);
    }
  }
  add(el, kids);
  return el;
}

function add(el, kids) {
  for (const k of kids) {
    if (k == null || k === false) continue;
    if (Array.isArray(k)) add(el, k);
    else if (k instanceof Node) el.appendChild(k);
    else el.appendChild(document.createTextNode(String(k)));
  }
}

export function clear(el, ...kids) { el.replaceChildren(); add(el, kids); return el; }

// Icons: simple 24px stroke paths.
const P = {
  grid: 'M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z',
  box: 'M21 8 12 3 3 8v8l9 5 9-5zM3 8l9 5 9-5M12 13v8',
  folder: 'M3 6.5A1.5 1.5 0 0 1 4.5 5H9l2 2.5h8.5A1.5 1.5 0 0 1 21 9v9.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18.5z',
  db: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3',
  archive: 'M3 4h18v5H3zM5 9v11h14V9M10 13h4',
  activity: 'M3 12h4l3-8 4 16 3-8h4',
  settings: 'M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0M14 4v4M8 10v4M16 16v4',
  sidebar: 'M4 5h16v14H4zM9 5v14',
  menu: 'M4 7h16M4 12h16M4 17h16',
  logout: 'M15 4h4v16h-4M10 8l-4 4 4 4M6 12h10',
  sun: 'M12 4V2M12 22v-2M4 12H2M22 12h-2M5.6 5.6 4.2 4.2M19.8 19.8l-1.4-1.4M5.6 18.4l-1.4 1.4M19.8 4.2l-1.4 1.4M12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10z',
  moon: 'M20 14.5A8 8 0 0 1 9.5 4 8 8 0 1 0 20 14.5z',
  play: 'M7 4v16l13-8z',
  stop: 'M6 6h12v12H6z',
  restart: 'M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7',
  pause: 'M7 5h4v14H7zM13 5h4v14h-4z',
  logs: 'M5 4h14v16H5zM8 8h8M8 12h8M8 16h5',
  info: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 11v6M12 7.5v.5',
  up: 'M12 19V5M6 11l6-6 6 6',
  down: 'M12 5v14M6 13l6 6 6-6',
  arrow: 'M5 12h14M13 6l6 6-6 6',
  plus: 'M12 5v14M5 12h14',
  upload: 'M12 16V4M7 9l5-5 5 5M4 16v4h16v-4',
  download: 'M12 4v12M7 11l5 5 5-5M4 20h16',
  trash: 'M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3',
  edit: 'M4 20h4L20 8l-4-4L4 16zM14 6l4 4',
  copy: 'M8 8h12v12H8zM16 8V4H4v12h4',
  move: 'M5 12h14M15 8l4 4-4 4M9 4h10v4',
  file: 'M6 3h8l5 5v13H6zM14 3v5h5',
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  zip: 'M6 3h12v18H6zM11 3v2h2v2h-2v2h2v2h-2v3',
  search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM20 20l-4-4',
  refresh: 'M4 12a8 8 0 0 1 14-5.3L20 9M20 4v5h-5M20 12a8 8 0 0 1-14 5.3L4 15M4 20v-5h5',
  eye: 'M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12zM12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
  lock: 'M6 11h12v10H6zM8 11V7a4 4 0 0 1 8 0v4',
  key: 'M8.5 20a4.5 4.5 0 1 1 3.2-7.7L19 5M16 8l3 3M14 10l2 2',
  shield: 'M12 3 4 6v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V6z',
  close: 'M6 6l12 12M18 6 6 18',
  check: 'M5 12l5 5 9-10',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  table: 'M4 5h16v14H4zM4 10h16M4 15h16M10 5v14',
  terminal: 'M4 5h16v14H4zM7 9l3 3-3 3M12 15h5',
  user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0',
  clock: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2',
  chmod: 'M12 3 4 6v6c0 5 3.5 8 8 9M15 15h6v6h-6zM16.5 15v-2a1.5 1.5 0 0 1 3 0v2',
  extract: 'M6 3h12v18H6zM9 14l3 3 3-3M12 9v8',
  layers: 'M12 3 2 8l10 5 10-5zM2 13l10 5 10-5M2 18l10 5 10-5',
  network: 'M12 3v6M5 21v-6h14v6M12 9v6M3 21h4M10 21h4M17 21h4',
  monitor: 'M3 5h18v12H3zM8 21h8M12 17v4M6 11h3l2-3 2 5 2-2h3',
  broom: 'M9.06 11.9l8.07-8.06a2.85 2.85 0 1 1 4.03 4.03l-8.06 8.07M7.07 14.94c-1.66 0-3 1.35-3 3.02 0 1.33-2.5 1.52-2 2.02 1.08 1.1 2.49 2.02 4 2.02 2.2 0 4-1.8 4-4.04a3.01 3.01 0 0 0-3-3.02z',
  restore: 'M12 3v10M8 9l4 4 4-4M4 17h16v4H4z',
  bell: 'M12 3a5 5 0 0 0-5 5v3.5L5 15h14l-2-3.5V8a5 5 0 0 0-5-5zM10 19a2 2 0 0 0 4 0',
  tour: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM9.5 9a2.5 2.5 0 1 1 3.5 2.3c-.7.3-1 .9-1 1.7M12 17v.01',
  sparkles: 'M12 3l1.8 4.7L18.5 9.5l-4.7 1.8L12 16l-1.8-4.8L5.5 9.5l4.7-1.8zM19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9zM5 14l.7 1.6L7.3 16.3l-1.6.7L5 18.6l-.7-1.6L2.7 16.3l1.6-.7z',
  chat: 'M4 5h16v11h-7l-4 4v-4H4z',
};

export function icon(name, size = 20) {
  const ns = 'http://www.w3.org/2000/svg';
  const s = document.createElementNS(ns, 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('width', size);
  s.setAttribute('height', size);
  s.setAttribute('fill', 'none');
  s.setAttribute('stroke', 'currentColor');
  s.setAttribute('stroke-width', '1.9');
  s.setAttribute('stroke-linecap', 'round');
  s.setAttribute('stroke-linejoin', 'round');
  s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(ns, 'path');
  p.setAttribute('d', P[name] || P.info);
  s.appendChild(p);
  return s;
}

export function btn(label, opts = {}) {
  const cls = ['btn', opts.kind || '', opts.sm ? 'sm' : '', opts.kind === 'primary' && !opts.icon ? 'plain' : ''].join(' ');
  const kids = [];
  if (opts.icon) kids.push(opts.kind === 'primary' ? h('span', { class: 'bi' }, icon(opts.icon, opts.sm ? 14 : 16)) : icon(opts.icon, 17));
  kids.push(label);
  return h('button', { class: cls, type: opts.type || 'button', onclick: opts.onclick, disabled: opts.disabled, title: opts.title }, kids);
}

export function iconBtn(name, title, onclick, opts = {}) {
  return h('button', { class: 'iconbtn' + (opts.sm ? ' sm' : ''), type: 'button', title, 'aria-label': title, onclick, disabled: opts.disabled }, icon(name, opts.size || 18));
}

// API
export class ApiError extends Error {
  constructor(status, msg) { super(msg); this.status = status; }
}

let onUnauthorized = () => {};
export function setUnauthorized(fn) { onUnauthorized = fn; }

export async function api(path, { method = 'GET', body } = {}) {
  const opts = { method, headers: { 'X-Requested-With': 'vpsdash' }, credentials: 'same-origin' };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try { res = await fetch(path, opts); } catch { throw new ApiError(0, t('Tidak bisa menghubungi server. Apakah Tailscale/tunnel SSH masih tersambung?')); }
  let data = null;
  const ct = res.headers.get('Content-Type') || '';
  if (ct.includes('json')) data = await res.json().catch(() => null);
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/api/login') && !path.startsWith('/api/enroll')) onUnauthorized();
    throw new ApiError(res.status, (data && data.error) ? tr(data.error) : t('Galat {n}', { n: res.status }));
  }
  return data;
}

// act calls an agent action and returns its data.
export async function act(name, params = {}) {
  const r = await api('/api/a/' + name, { method: 'POST', body: params });
  return r ? r.data : null;
}

export function actURL(name, params = {}) {
  return '/api/a/' + name + '?p=' + encodeURIComponent(JSON.stringify(params));
}

export function download(name, params) {
  const a = h('a', { href: actURL(name, params), download: '' });
  document.body.appendChild(a);
  a.click();
  a.remove();
}

// Toasts and dialogs
export function toast(msg, bad = false) {
  const t = h('div', { class: 'toast' + (bad ? ' bad' : ''), role: bad ? 'alert' : 'status' }, msg);
  document.getElementById('toasts').appendChild(t);
  setTimeout(() => t.remove(), bad ? 7000 : 3500);
}

export function fail(e) { toast(e && e.message ? e.message : String(e), true); }

// Open overlays (dialogs, drawers) are closed when the page changes.
const overlays = new Set();
export function trackOverlay(close) { overlays.add(close); return () => overlays.delete(close); }
export function closeOverlays() { for (const c of [...overlays]) { try { c(); } catch { /* ignore */ } } overlays.clear(); }

// choose opens a searchable picker in a modal. Used by model/provider buttons:
// a button shows the current choice, and clicking it opens this list.
export function choose({ title, items, value, onPick, empty = t('Tidak ada pilihan.') }) {
  const search = h('input', { class: 'field', placeholder: t('Cari…'), autocomplete: 'off', spellcheck: 'false' });
  const list = h('div', { class: 'choose-list' });
  const m = modal({ title, body: h('div', { class: 'form' }, search, list) });
  const draw = () => {
    const q = search.value.trim().toLowerCase();
    const shown = items.filter((it) => !q || it.label.toLowerCase().includes(q) || (it.hint || '').toLowerCase().includes(q));
    if (!shown.length) return clear(list, h('p', { class: 'muted' }, empty));
    clear(list, shown.map((it) => h('button', { class: 'choose-item' + (it.value === value ? ' on' : ''), type: 'button',
      onclick: () => { m.close(); onPick(it.value); } },
      h('span', { class: 'grow' }, it.label),
      it.hint && h('span', { class: 'muted' }, it.hint),
      it.value === value && icon('check', 16))));
  };
  search.oninput = draw;
  draw();
  return m;
}

export function modal({ title, body, actions = [], size = '', onClose }) {
  let untrack = () => {};
  const close = () => { untrack(); back.remove(); document.removeEventListener('keydown', esc); onClose && onClose(); };
  const esc = (e) => { if (e.key === 'Escape') close(); };
  const foot = actions.length ? h('footer', null, actions.map((a) => (typeof a === 'function' ? a(close) : a))) : null;
  const m = h('div', { class: 'modal ' + size, role: 'dialog', 'aria-modal': 'true', 'aria-label': title },
    h('header', null, h('h2', { class: 'grow' }, title), iconBtn('close', t('Tutup'), close)),
    h('div', { class: 'body' }, body), foot);
  const back = h('div', { class: 'modal-back', onmousedown: (e) => { if (e.target === back) close(); } }, m);
  document.body.appendChild(back);
  document.addEventListener('keydown', esc);
  untrack = trackOverlay(close);
  setTimeout(() => { const f = m.querySelector('input:not([type=checkbox]), textarea, select'); (f || m.querySelector('footer .btn.primary') || m).focus?.(); }, 30);
  return { close, el: m };
}

export function confirmDialog({ title, text, ok = t('Lanjutkan'), danger = false, typeToConfirm }) {
  return new Promise((resolve) => {
    let done = false;
    const input = typeToConfirm ? h('input', { class: 'field', placeholder: typeToConfirm, autocomplete: 'off', spellcheck: 'false' }) : null;
    const okBtn = btn(ok, { kind: danger ? 'danger solid' : 'primary', icon: danger ? null : 'check' });
    const finish = (v, close) => { done = true; resolve(v); close(); };
    const m = modal({
      title,
      body: h('div', { class: 'stack' }, h('p', { style: { margin: 0 } }, text),
        input && h('label', { class: 'lbl' }, h('span', null, t('Ketik '), h('code', null, typeToConfirm), t(' untuk konfirmasi')), input)),
      actions: [(close) => btn(t('Batal'), { onclick: () => finish(false, close) }), (close) => { okBtn.onclick = () => { if (input && input.value !== typeToConfirm) { input.focus(); return; } finish(true, close); }; return okBtn; }],
      onClose: () => { if (!done) resolve(false); },
    });
    if (input) input.addEventListener('keydown', (e) => { if (e.key === 'Enter') okBtn.click(); });
    return m;
  });
}

export function promptDialog({ title, label, value = '', ok = t('Simpan'), hint }) {
  return new Promise((resolve) => {
    let done = false;
    const input = h('input', { class: 'field', value, spellcheck: 'false', autocomplete: 'off' });
    const go = (close) => { done = true; resolve(input.value); close(); };
    const m = modal({
      title,
      body: h('label', { class: 'lbl' }, label, input, hint && h('span', { class: 'hint' }, hint)),
      actions: [(close) => btn(t('Batal'), { onclick: () => { done = true; resolve(null); close(); } }), (close) => btn(ok, { kind: 'primary', icon: 'check', onclick: () => go(close) })],
      onClose: () => { if (!done) resolve(null); },
    });
    input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); go(m.close); } });
    setTimeout(() => { input.focus(); const dot = value.lastIndexOf('.'); input.setSelectionRange(0, dot > 0 ? dot : value.length); }, 40);
  });
}

// Formatting
export function bytes(n, d = 1) {
  if (n == null || isNaN(n)) return '–';
  if (n < 1024) return n + ' B';
  const u = ['KB', 'MB', 'GB', 'TB'];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
  return n.toFixed(n >= 100 ? 0 : d) + ' ' + u[i];
}

export function bytesParts(n) {
  const s = bytes(n);
  const [v, u] = s.split(' ');
  return [v, u || ''];
}

const dtfs = {};
const dtf = { format: (d) => (dtfs[locale()] ||= new Intl.DateTimeFormat(locale(), { dateStyle: 'medium', timeStyle: 'short' })).format(d) };
export function dateTime(ts) { return ts ? dtf.format(new Date(ts)) : '–'; }
export function unixTime(s) { return s ? dtf.format(new Date(s * 1000)) : '–'; }

// Short name of the browser's timezone (WITA, UTC, GMT+8, …): shown next to
// monitoring times so they read as local access time.
export function tzName() {
  try {
    const z = new Intl.DateTimeFormat(locale(), { timeZoneName: 'short' }).formatToParts(new Date()).find((x) => x.type === 'timeZoneName');
    return z ? z.value : '';
  } catch { return ''; }
}

// Browser offset in seconds east of UTC (WITA = 28800), for server-rendered times.
export function tzOffset() { return -new Date().getTimezoneOffset() * 60; }

export function ago(ts) {
  if (!ts) return '–';
  const s = Math.round((Date.now() - ts) / 1000);
  if (s < 60) return t('baru saja');
  if (s < 3600) return t('{n} mnt lalu', { n: Math.floor(s / 60) });
  if (s < 86400) return t('{n} jam lalu', { n: Math.floor(s / 3600) });
  if (s < 86400 * 30) return t('{n} hari lalu', { n: Math.floor(s / 86400) });
  return dtf.format(new Date(ts));
}

export function duration(sec) {
  const d = Math.floor(sec / 86400), hh = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  if (d) return t('{d} hr {h} j', { d, h: hh });
  if (hh) return t('{h} j {m} m', { h: hh, m });
  return t('{m} m', { m });
}

export function pct(n) { return n == null ? '–' : (n < 10 ? n.toFixed(1) : Math.round(n)) + '%'; }

export function empty(title, text, action) {
  return h('div', { class: 'empty' }, h('b', null, title), text && h('span', null, text), action);
}

export function loading() { return h('div', { class: 'empty' }, h('div', { class: 'spinner' })); }

export function seg(options, value, onchange) {
  const wrap = h('div', { class: 'seg', role: 'tablist' });
  const render = (v) => {
    clear(wrap, options.map(([k, label]) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(k === v), class: k === v ? 'on' : '', onclick: () => { render(k); onchange(k); } }, label)));
  };
  render(value);
  return wrap;
}

// poll runs fn now and every ms while the tab is visible; returns a stopper.
export function poll(fn, ms) {
  let t = null, stopped = false;
  const tick = async () => {
    if (stopped) return;
    if (document.visibilityState === 'visible') { try { await fn(); } catch (e) { /* shown by fn */ } }
    if (!stopped) t = setTimeout(tick, ms);
  };
  tick();
  return () => { stopped = true; clearTimeout(t); };
}

export const ROLE_LABEL = { admin: 'Admin', operator: 'Operator', viewer: 'Viewer' };
export const can = (user, role) => ({ viewer: 1, operator: 2, admin: 3 }[user.role] || 0) >= ({ viewer: 1, operator: 2, admin: 3 }[role]);
