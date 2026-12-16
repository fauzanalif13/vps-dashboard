import { h, clear, icon, iconBtn, api, act, choose, toast, fail, empty, loading, confirmDialog, bytes, ApiError } from '../ui.js';
import { t, locale, titleParts } from '../i18n.js';

// Terminal: a real shell on the VPS (as the login user), the same as over
// SSH, so Claude Code runs here too. Sessions keep running when the page is
// closed; opening the page again replays the screen and carries on.

let mod = null;
async function loadXterm() {
  if (!mod) {
    if (!document.querySelector('link[data-xterm]')) document.head.append(h('link', { rel: 'stylesheet', href: '/assets/vendor/xterm/xterm.css', 'data-xterm': '' }));
    const [x, f] = await Promise.all([import('/assets/vendor/xterm/xterm.esm.js'), import('/assets/vendor/xterm/addon-fit.esm.js')]);
    mod = { Terminal: x.Terminal, FitAddon: f.FitAddon };
  }
  return mod;
}

const enc = new TextEncoder();
const shellQuote = (s) => (/^[\w@%+=:,./-]+$/.test(s) ? s : "'" + s.replace(/'/g, "'\\''") + "'");

// Coalesce PTY output into one write per animation frame. High-output commands
// (build logs, `cat` of a big file) then cost one render per frame instead of
// one per WebSocket message, which keeps long output smooth and cheap.
function makeWriter(term) {
  let parts = [], total = 0, raf = 0;
  const flush = () => {
    raf = 0;
    if (!parts.length) return;
    let buf;
    if (parts.length === 1) buf = parts[0];
    else {
      buf = new Uint8Array(total);
      let off = 0;
      for (const p of parts) { buf.set(p, off); off += p.length; }
    }
    parts = []; total = 0;
    term.write(buf);
  };
  return {
    write(u8) {
      parts.push(u8); total += u8.length;
      // Flush at once if a burst gets large (or while the tab is hidden and
      // no frames are being drawn), so memory stays bounded.
      if (total >= (1 << 20)) flush();
      else if (!raf) raf = requestAnimationFrame(flush);
    },
    flush() { if (raf) { cancelAnimationFrame(raf); raf = 0; } flush(); },
  };
}

async function upload(file) {
  let res;
  try {
    res = await fetch('/api/term/upload?name=' + encodeURIComponent(file.name || 'gambar.png'), {
      method: 'POST', body: file, credentials: 'same-origin',
      headers: { 'X-Requested-With': 'vpsdash', 'Content-Type': 'application/octet-stream' },
    });
  } catch { throw new ApiError(0, t('Tidak bisa menghubungi server.')); }
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new ApiError(res.status, (data && data.error) || t('Galat {n}', { n: res.status }));
  return data;
}

export default function terminal(el, ctx) {
  let stopped = false, info = null, sessions = [], current = null, ws = null, term = null, fit = null, ro = null, sink = null;
  let retryT = null, pollT = null, modelT = null, retries = 0, exited = false, lastSig = '', fitRaf = 0;
  let lastCols = 0, lastRows = 0;
  let lastBoxW = 0, lastBoxH = 0;
  let dragId = null, body = null;
  let vertical = false, order = [];
  let routerModels = [], modelPickValue = '', pendingCmd = null;
  let modelCtx = {}, currentModel = '', selectedProvider = 'auto';
  let usageStatus = new Map(), providerStatus = new Map();
  let sessionModel = {}, lastCall = null;
  try { sessionModel = JSON.parse(localStorage.getItem('vd.term.models') || '{}') || {}; } catch { sessionModel = {}; }
  try { vertical = localStorage.getItem('vd.term.layout') === 'vertical'; } catch { /* private mode */ }
  try { order = JSON.parse(localStorage.getItem('vd.term.order') || '[]') || []; } catch { order = []; }
  try { modelPickValue = localStorage.getItem('vd.term.model') || ''; } catch { /* private mode */ }
  const coarse = window.matchMedia('(pointer: coarse)').matches;
  let showKeys = coarse;
  try { const k = localStorage.getItem('vd.term.keys'); if (k === 'show') showKeys = true; else if (k === 'hide') showKeys = false; } catch { /* private mode */ }

  const tabs = h('div', { class: 'termtabs', role: 'tablist', 'aria-label': t('Sesi terminal') });
  const status = h('span', { class: 'termstatus' });
  const host = h('div', { class: 'termhost' });
  const dropHint = h('div', { class: 'termdrop', hidden: true }, icon('upload', 28), h('b', null, t('Lepas untuk upload')), h('span', null, t('Path file langsung diketik ke terminal')));
  const box = h('div', { class: 'termbox' }, host, dropHint);
  const fileIn = h('input', { type: 'file', accept: 'image/*', multiple: true, hidden: true, onchange: () => { const f = [...fileIn.files]; fileIn.value = ''; if (f.length) sendFiles(f); } });
  const card = h('div', { class: 'card flat termcard', dataset: { tour: 'term-card' } });
  const chip = h('span', { class: 'chip' }, h('span', { class: 'dot' }), t('Memeriksa…'));
  // The model OmniRoute actually routed the newest request to. Claude Code
  // itself only sees "auto", so this is read from the router's call log.
  const modelBadge = h('span', { class: 'termmodel', title: t('Model yang benar-benar dipakai router') }, '');
  // Model for the NEXT Claude Code tab. Passed as `claude --model ...`, so it
  // works per session without touching the global ANTHROPIC_MODEL setting.
  const provText = h('span', null, t('Provider: …'));
  const modelText = h('span', null, t('Model: default'));
  const provBtn = h('button', { class: 'termkey', type: 'button', title: t('Pilih provider'), onclick: () => pickProvider() }, provText);
  const modelBtn = h('button', { class: 'termkey', type: 'button', title: t('Pilih model — langsung disimpan dan membuka tab Claude Code baru'), onclick: () => pickModel() }, modelText);
  const reloadBtn = iconBtn('refresh', t('Muat ulang daftar provider/model dari OmniRoute (tanpa reload halaman)'), () => reloadRouter(), { sm: true });

  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, ...(([a, b]) => [a, h('em', null, b)])(titleParts(t('Termi|nal.')))), h('div', { class: 'chips' }, chip)),
    h('p', { class: 'sub' }, t('Shell asli di VPS, sama seperti lewat SSH. Sesi tetap berjalan walau halaman ditutup. Pilih Provider dan Model untuk langsung membuka tab Claude Code dengan model itu; tab bisa ditarik, klik tengah menutup, ikon kisi memindahkan tab ke samping.')),
    card, fileIn);

  // ---------- keys for phones (no Esc, Tab or arrows on the keyboard) ----------
  const key = (label, seq, title) => h('button', { class: 'termkey', type: 'button', title: title || label,
    onmousedown: (e) => e.preventDefault(),
    onclick: () => { send(typeof seq === 'function' ? seq() : seq); term?.focus(); } }, label);
  const app = () => term && term.modes.applicationCursorKeysMode;
  const arrow = (c) => () => (app() ? '\x1bO' : '\x1b[') + c;
  const keybar = h('div', { class: 'termkeys' + (showKeys ? '' : ' hide') },
    key('Esc', '\x1b', t('Escape (hentikan Claude)')), key('Tab', '\t'), key('⇧Tab', '\x1b[Z', t('Shift+Tab (ganti mode Claude)')),
    key('Ctrl+C', '\x03'), key('Ctrl+D', '\x04'),
    key('↑', arrow('A'), t('Atas')), key('↓', arrow('B'), t('Bawah')), key('←', arrow('D'), t('Kiri')), key('→', arrow('C'), t('Kanan')), key('⏎', '\r', 'Enter'),
    h('button', { class: 'termkey', type: 'button', title: t('Salin teks yang dipilih (Cmd/Ctrl+C)'), onmousedown: (e) => e.preventDefault(), onclick: copySelection }, t('Salin')),
    h('button', { class: 'termkey', type: 'button', title: t('Tempel dari clipboard'), onmousedown: (e) => e.preventDefault(), onclick: pasteClipboard }, t('Tempel')));

  // One tidy toolbar above the terminal: model choice, real routed model,
  // connection status, and the few utility actions. The on-screen keyboard
  // keys live in their own row and are hidden on desktop by default.
  const topbar = h('div', { class: 'termtop' },
    reloadBtn, provBtn, modelBtn,
    h('span', { class: 'spacer' }), modelBadge, status,
    iconBtn('upload', t('Upload gambar ke VPS & ketik path-nya'), () => { if (!current) return toast(t('Buka sesi dulu.'), true); fileIn.click(); }, { sm: true }),
    iconBtn('grid', t('Susunan tab: vertikal (samping) / horizontal (atas)'), () => setVertical(!vertical), { sm: true }),
    iconBtn('sidebar', t('Layar penuh'), () => { card.classList.toggle('termfull'); setTimeout(doFit, 50); term?.focus(); }, { sm: true }),
    iconBtn('terminal', t('Tampilkan/sembunyikan tombol keyboard di layar'), () => toggleKeys(), { sm: true }));

  function setStatus(text, kind = '') { status.textContent = text; status.className = 'termstatus ' + kind; }

  function setVertical(v) {
    vertical = v;
    body?.classList.toggle('vertical', v);
    try { localStorage.setItem('vd.term.layout', v ? 'vertical' : 'horizontal'); } catch { /* private mode */ }
    scheduleFit();
  }

  function toggleKeys() {
    showKeys = !showKeys;
    keybar.classList.toggle('hide', !showKeys);
    try { localStorage.setItem('vd.term.keys', showKeys ? 'show' : 'hide'); } catch { /* private mode */ }
    scheduleFit();
    term?.focus();
  }

  function saveSessionModels() {
    try { localStorage.setItem('vd.term.models', JSON.stringify(sessionModel)); } catch { /* private mode */ }
  }

  // Reload only the provider/model data, not the whole page.
  async function reloadRouter() {
    reloadBtn.disabled = true;
    try {
      const ok = await loadModels(true);
      if (ok) {
        await loadUsageStatus();
        toast(t('Daftar provider/model dimuat ulang dari OmniRoute.'));
      } else {
        toast(t('Gagal memuat ulang daftar model.'), true);
      }
    } finally {
      reloadBtn.disabled = false;
    }
  }

  // Picking a model both persists it as the default and opens a fresh Claude
  // Code tab, so there is no separate "Simpan model" step. A small toast tells
  // the user the choice stuck.
  async function useModel(id) {
    const label = id === 'auto' ? t('auto (router memilih)') : bareId(id);
    try {
      await act('router.model.set', { model: id });
      currentModel = id;
      toast(t('Model disimpan: {label}', { label }));
    } catch (e) {
      fail(e);
    }
    create('claude');
  }

  // ---------- model for the next Claude tab ----------
  const bareId = (id) => (id && id.includes('/')) ? id.slice(id.indexOf('/') + 1) : (id || '');
  const provLabel = (id) => ({ auto: t('Otomatis'), claude: 'Claude', deepseek: 'DeepSeek', gemini: 'Gemini',
    'codex-app-server': 'Codex', aihorde: 'AI Horde', 'cloudflare-playground': 'Cloudflare', 'duckduckgo-web': 'DuckDuckGo' }[id] || id);
  const statusText = (st) => !st ? '' : st === 200 ? t('terakhir OK') : t('terakhir HTTP {st}', { st });

  // Last outcome per model/provider, so a quota-exhausted or deprecated model
  // is visible in the picker before a tab is opened.
  async function loadUsageStatus() {
    try {
      const u = await act('router.usage', { days: 1 });
      usageStatus = new Map((u.rows || []).map((r) => [r.model, r.lastStatus]));
      providerStatus = new Map((u.providers || []).map((r) => [r.provider, r.lastStatus]));
      renderModelBtns();
    } catch { /* optional */ }
  }

  const allProviders = () => {
    const list = routerModels.slice();
    if (!list.some((p) => p.id === 'auto')) list.unshift({ id: 'auto', models: ['auto'] });
    return list;
  };
  const modelsOf = (pid) => {
    const p = allProviders().find((x) => x.id === pid);
    if (!p) return [];
    const ms = (p.models || []).slice();
    if (pid === 'auto' && !ms.includes('auto')) ms.unshift('auto');
    return ms;
  };
  function providerOfModel(id) {
    if (id === 'auto') return 'auto';
    const bare = bareId(id);
    const p = allProviders().find((x) => (x.models || []).some((m) => m === id || bareId(m) === bare));
    if (p) return p.id;
    const pre = (id || '').split('/')[0];
    return allProviders().some((x) => x.id === pre) ? pre : 'auto';
  }
  function saveModelChoice() {
    try { localStorage.setItem('vd.term.model', modelPickValue); } catch { /* private mode */ }
  }
  function renderModelBtns() {
    const pst = providerStatus.get(selectedProvider);
    const mst = modelPickValue ? usageStatus.get(bareId(modelPickValue)) : 0;
    const pl = provLabel(selectedProvider);
    const ml = modelPickValue ? (modelPickValue === 'auto' ? 'auto' : bareId(modelPickValue)) : t('default');
    provText.textContent = t('Provider: {name}', { name: pl });
    modelText.textContent = t('Model: {name}', { name: ml });
    provBtn.title = t('Pilih provider — sekarang {name}', { name: pl }) +
      (pst && pst !== 200 ? ' · ' + t('terakhir HTTP {st}', { st: pst }) : '');
    modelBtn.title = t('Pilih model untuk tab Claude Code berikutnya — sekarang {name}', { name: ml }) +
      (mst && mst !== 200 ? ' · ' + t('terakhir HTTP {st}', { st: mst }) : '');
  }
  function pickProvider() {
    choose({ title: t('Pilih provider'), value: selectedProvider,
      items: allProviders().map((p) => ({ value: p.id, label: p.id === 'auto' ? t('Otomatis (router memilih)') : provLabel(p.id),
        hint: [t('{n} model', { n: modelsOf(p.id).length }), statusText(providerStatus.get(p.id))].filter(Boolean).join(' · ') })),
      onPick: (id) => {
        selectedProvider = id;
        const ms = modelsOf(id);
        if (!modelPickValue || !ms.some((m) => m === modelPickValue || bareId(m) === bareId(modelPickValue))) {
          modelPickValue = ms[0] || '';
          saveModelChoice();
        }
        renderModelBtns();
      } });
  }
  function pickModel() {
    const ms = modelsOf(selectedProvider);
    choose({ title: t('Pilih model — {name}', { name: provLabel(selectedProvider) }), value: modelPickValue,
      items: [{ value: '', label: t('Default — ikut pengaturan global') }, ...ms.map((id) => ({ value: id, label: id === 'auto' ? t('auto — router memilih') : bareId(id),
        hint: statusText(usageStatus.get(bareId(id))) }))],
      onPick: (id) => {
        modelPickValue = id;
        saveModelChoice();
        if (!id) {
          selectedProvider = providerOfModel(currentModel);
          renderModelBtns();
          return;
        }
        selectedProvider = providerOfModel(id);
        renderModelBtns();
        // Auto-save and open a fresh tab: a running Claude Code process cannot
        // change its model, so using the new model means a new tab.
        useModel(id);
      } });
  }
  async function loadModels(force) {
    try {
      const r = await api('/api/router/models' + (force ? '?refresh=1' : ''));
      routerModels = r.providers || [];
      modelCtx = r.contexts || {};
      if (!modelCtx.auto) modelCtx.auto = 1048576; // auto combo: 1m window, no warning
      currentModel = r.current || '';
      // A saved model that is no longer offered falls back to the default.
      if (modelPickValue && !allProviders().some((p) => modelsOf(p.id).some((m) => m === modelPickValue || bareId(m) === bareId(modelPickValue)))) {
        modelPickValue = '';
        saveModelChoice();
      }
      selectedProvider = providerOfModel(modelPickValue || currentModel);
      renderModelBtns();
      return true;
    } catch (e) {
      routerModels = [];
      modelCtx = {};
      renderModelBtns();
      provBtn.title = t('Daftar provider tidak tersedia: {msg}', { msg: e.message });
      return false;
    }
  }

  // ---------- real model badge ----------
  // Claude Code asks the router for "auto"; the router's call log has the
  // model it actually chose. Poll it while the page is open.
  const agoText = (ms) => {
    const s = Math.max(0, Math.round((Number(ms) || 0) / 1000));
    if (s < 2) return t('baru saja');
    if (s < 60) return t('{n}s lalu', { n: s });
    if (s < 3600) return t('{n}m lalu', { n: Math.round(s / 60) });
    return t('{n}j lalu', { n: Math.round(s / 3600) });
  };

  // Badge follows the ACTIVE tab: a tab opened with a chosen model shows that
  // model; a default tab shows what the router last picked for auto. Two lines
  // keep every detail visible: small label on top, model and meta below.
  function setBadge(label, value, meta, title) {
    const line = h('span', { class: 'tmval' }, value);
    if (meta) line.append(h('span', { class: 'tmmeta' }, ' · ' + meta));
    modelBadge.replaceChildren(h('span', { class: 'tmmain' }, label), line);
    modelBadge.title = title;
  }

  function renderModelBadge() {
    const pinned = current ? sessionModel[current] : '';
    if (pinned) {
      setBadge(t('tab ini'), pinned === 'auto' ? 'auto' : bareId(pinned), '',
        t('Model yang diminta untuk tab ini: {model}', { model: pinned }) +
        '\n' + t('Model yang benar-benar dipakai terlihat di statusline Claude Code (baris bawah).'));
      return;
    }
    const r = lastCall;
    if (!r || !r.found) {
      setBadge(t('router'), '–', '', t('Belum ada catatan request dari router.'));
      return;
    }
    const name = r.model || r.requestedModel || '?';
    const meta = [
      r.provider,
      r.ageMs != null ? agoText(r.ageMs) : '',
      r.status && r.status !== 200 ? 'HTTP ' + r.status : '',
    ].filter(Boolean).join(' · ');
    const tok = r.tokens || {};
    setBadge(t('router terakhir'), name + (r.combo === 'auto' ? ' (auto)' : ''), meta, [
      t('Model: {name}', { name: (r.requestedModel || name) + (r.provider ? ' (' + r.provider + ')' : '') }),
      r.account ? t('Akun: {name}', { name: r.account }) : '',
      t('Status: {st} · {ms} ms', { st: r.status ?? '?', ms: r.durationMs ?? '?' }),
      t('Token: masuk {in}, keluar {out}, cache {cache}', { in: tok.in ?? '?', out: tok.out ?? '?', cache: tok.cacheRead ?? 0 }),
      r.timestamp ? t('Waktu: {time}', { time: r.timestamp }) : '',
    ].filter(Boolean).join('\n'));
  }

  async function pollModel() {
    if (document.visibilityState !== 'visible') return;
    try {
      lastCall = await act('router.last');
    } catch {
      lastCall = null; // router down or no permission: keep the terminal usable
    }
    renderModelBadge();
  }

  function send(data) {
    if (ws && ws.readyState === 1) ws.send(typeof data === 'string' ? enc.encode(data) : data);
  }

  // ---------- copy / paste ----------
  // xterm handles Cmd/Ctrl+C/V itself, but only when its hidden textarea keeps
  // focus and the browser delivers the clipboard events to it. These handlers
  // make both work the same way everywhere (including over plain HTTP, where
  // navigator.clipboard is unavailable): copy reads the terminal selection,
  // paste feeds the clipboard text straight into the session.
  function clipText(e) {
    try { return e.clipboardData ? e.clipboardData.getData('text/plain') : ''; } catch { return ''; }
  }

  async function copySelection() {
    const sel = term ? term.getSelection() : '';
    if (!sel) return toast(t('Pilih teks di terminal dulu.'), true);
    let ok = false;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) { await navigator.clipboard.writeText(sel); ok = true; }
    } catch { /* fall back below */ }
    if (!ok) {
      // execCommand('copy') works over HTTP too; it needs a real selection.
      const ta = h('textarea', { style: { position: 'fixed', top: '-1000px', left: '-1000px', opacity: '0' } });
      ta.value = sel; document.body.appendChild(ta); ta.select();
      try { ok = document.execCommand('copy'); } catch { ok = false; }
      ta.remove();
    }
    toast(ok ? (sel.length > 40 ? t('Disalin {n} karakter', { n: sel.length }) : t('Disalin {text}', { text: JSON.stringify(sel) })) : t('Tidak bisa menyalin otomatis.'), !ok);
    term?.focus();
  }

  async function pasteClipboard() {
    if (!current) return toast(t('Buka sesi dulu.'), true);
    try {
      if (navigator.clipboard && navigator.clipboard.readText) {
        const text = await navigator.clipboard.readText();
        if (text) { term.paste(text); term.focus(); return; }
        return toast(t('Clipboard kosong.'), true);
      }
    } catch { /* not allowed: fall back to the keyboard */ }
    term?.focus();
    toast(t('Browser tidak mengizinkan akses clipboard otomatis; tekan Cmd/Ctrl+V.'), true);
  }

  // ---------- sessions ----------
  const sessionSig = (list) => list.map((s) => s.id + ':' + (s.alive ? 1 : 0) + ':' + s.title).join('|');

  // Tab order is a browser-like convenience kept in this browser. Sessions the
  // server knows about but the saved order does not keep their server order,
  // after the ones that are ranked.
  function applyOrder() {
    if (!order.length) return;
    const rank = new Map(order.map((id, i) => [id, i]));
    sessions.sort((a, b) => {
      const ra = rank.has(a.id) ? rank.get(a.id) : Number.MAX_SAFE_INTEGER;
      const rb = rank.has(b.id) ? rank.get(b.id) : Number.MAX_SAFE_INTEGER;
      return ra - rb;
    });
  }

  function saveOrder() {
    order = sessions.map((s) => s.id);
    try { localStorage.setItem('vd.term.order', JSON.stringify(order)); } catch { /* private mode */ }
  }

  function moveTab(fromId, toId) {
    if (!fromId || !toId || fromId === toId) return;
    const ids = sessions.map((s) => s.id);
    const from = ids.indexOf(fromId), to = ids.indexOf(toId);
    if (from < 0 || to < 0) return;
    ids.splice(to, 0, ids.splice(from, 1)[0]);
    order = ids;
    applyOrder();
    saveOrder();
    drawTabs();
  }

  async function refresh() {
    try {
      const r = await api('/api/term/sessions');
      const next = r.sessions || [];
      const sig = sessionSig(next);
      sessions = next;
      applyOrder();
      let pruned = false;
      for (const id of Object.keys(sessionModel)) {
        if (!sessions.some((x) => x.id === id)) { delete sessionModel[id]; pruned = true; }
      }
      if (pruned) saveSessionModels();
      // Only rebuild the tab strip when something actually changed, so the
      // periodic check does not touch the DOM while the shell is being used.
      if (sig !== lastSig) { lastSig = sig; drawTabs(); }
      return true;
    } catch (e) { if (!stopped) setStatus(e.message, 'bad'); return false; }
  }

  function drawTabs() {
    clear(tabs, sessions.map((s) => h('div', {
      class: 'termtab' + (s.id === current ? ' on' : ''), role: 'tab', 'aria-selected': String(s.id === current),
      draggable: 'true',
      ondragstart: (e) => {
        dragId = s.id;
        e.dataTransfer.effectAllowed = 'move';
        try { e.dataTransfer.setData('text/plain', s.id); } catch { /* older browsers */ }
      },
      ondragover: (e) => { if (dragId && dragId !== s.id) { e.preventDefault(); e.dataTransfer.dropEffect = 'move'; } },
      ondrop: (e) => { e.preventDefault(); moveTab(dragId, s.id); dragId = null; },
      ondragend: () => { dragId = null; },
      // Browser-like: middle click closes the tab.
      onmousedown: (e) => { if (e.button === 1) e.preventDefault(); },
      onauxclick: (e) => { if (e.button === 1) { e.preventDefault(); kill(s); } },
    },
      h('button', { type: 'button', class: 'termtab-main', title: t('{title} · dibuka {time} oleh {actor} · tarik untuk mengurutkan', { title: s.title, time: new Date(s.started).toLocaleString(locale()), actor: s.actor || '?' }), onclick: () => { if (s.id !== current) connect(s.id); else term?.focus(); } },
        h('span', { class: 'dot ' + (s.alive ? 'ok' : '') }), icon((s.kind === 'claude' || s.title.startsWith('Claude')) ? 'shield' : 'terminal', 15), h('span', { class: 'ellipsis' }, s.title)),
      h('button', { type: 'button', class: 'termtab-x', title: s.alive ? t('Hentikan & tutup sesi') : t('Tutup'), 'aria-label': t('Tutup {title}', { title: s.title }), onclick: () => kill(s) }, icon('close', 13)))),
    h('button', { type: 'button', class: 'termtab add', title: t('Shell baru'), onclick: () => create('shell') }, icon('plus', 15), 'Shell'),
    info && info.claude && h('button', { type: 'button', class: 'termtab add accent', title: modelPickValue ? t('Sesi Claude Code baru dengan {model}', { model: bareId(modelPickValue) }) : t('Sesi Claude Code baru'), onclick: () => create('claude') }, icon('plus', 15), 'Claude Code'));
  }

  async function create(kind) {
    try {
      const dims = term ? { cols: term.cols, rows: term.rows } : {};
      const model = kind === 'claude' ? (modelPickValue || '') : '';
      const useModel = !!(kind === 'claude' && model);
      // A model is passed to Claude Code as `claude --model ...`, typed into a
      // normal shell. That keeps the choice per tab and leaves the global
      // ANTHROPIC_MODEL setting (and other tabs) alone.
      const body = { kind: useModel ? 'shell' : kind, ...dims };
      if (useModel) body.title = 'Claude · ' + bareId(model);
      const s = await api('/api/term/sessions', { method: 'POST', body });
      sessions.push(s);
      sessionModel[s.id] = useModel ? model : '';
      saveSessionModels();
      saveOrder();
      if (useModel) {
        // Tell Claude Code the real window for a custom model id, otherwise it
        // assumes 1m and prints an unrecognized-model warning.
        const ctx = modelCtx[model];
        const env = ctx ? 'CLAUDE_CODE_MAX_CONTEXT_TOKENS=' + ctx + ' ' : '';
        pendingCmd = { id: s.id, cmd: env + 'claude --model ' + shellQuote(model) + '\r' };
      } else {
        pendingCmd = null;
      }
      lastSig = ''; // force a redraw on the next tick
      connect(s.id);
    } catch (e) { fail(e); }
  }

  async function kill(s) {
    if (s.alive && !(await confirmDialog({ title: t('Hentikan {title}?', { title: s.title }), text: t('Semua proses di sesi ini (termasuk Claude Code yang sedang bekerja) akan dihentikan.'), ok: t('Hentikan'), danger: true }))) return;
    try {
      await api(`/api/term/sessions/${s.id}/kill`, { method: 'POST', body: {} });
      delete sessionModel[s.id];
      saveSessionModels();
      if (s.id === current) { disconnect(); current = null; }
      await refresh();
      if (!current) pickDefault();
    } catch (e) { fail(e); }
  }

  function remember(id) {
    localStorage.setItem('vd.term', id || '');
    history.replaceState(null, '', id ? '#/terminal/' + id : '#/terminal');
  }

  function pickDefault() {
    const want = ctx.route.rest[0] || localStorage.getItem('vd.term');
    const s = sessions.find((x) => x.id === want) || sessions.find((x) => x.alive) || sessions[0];
    if (s) connect(s.id); else showEmpty();
  }

  function showEmpty() {
    current = null;
    remember(null);
    drawTabs();
    renderModelBadge();
    sink?.flush();
    term?.reset();
    term?.write('\x1b[2m' + t('Belum ada sesi. Klik "Shell" atau "Claude Code" di atas untuk mulai.') + '\x1b[0m\r\n');
    setStatus('');
  }

  // ---------- connection ----------
  function disconnect() {
    clearTimeout(retryT);
    if (ws) { const w = ws; ws = null; w.onclose = null; try { w.close(); } catch { /* ignore */ } }
  }

  function sendResize(cols, rows) {
    if (!ws || ws.readyState !== 1) return;
    if (cols === lastCols && rows === lastRows) return;
    lastCols = cols; lastRows = rows;
    ws.send(JSON.stringify({ type: 'resize', cols, rows }));
  }

  function connect(id) {
    if (pendingCmd && pendingCmd.id !== id) pendingCmd = null;
    disconnect();
    current = id;
    renderModelBadge();
    exited = false;
    remember(id);
    drawTabs();
    sink?.flush();
    term.reset();
    setStatus(t('Menyambung…'));
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const sock = new WebSocket(`${proto}//${location.host}/api/term/sessions/${encodeURIComponent(id)}/attach`);
    sock.binaryType = 'arraybuffer';
    ws = sock;
    sock.onopen = () => {
      if (ws !== sock) return;
      retries = 0;
      setStatus(t('Tersambung'), 'ok');
      lastCols = lastRows = 0;
      sendResize(term.cols, term.rows);
      term.focus();
      if (pendingCmd && pendingCmd.id === id) {
        const cmd = pendingCmd.cmd;
        pendingCmd = null;
        // A short pause lets the login shell draw its prompt first.
        setTimeout(() => { if (ws === sock) send(cmd); }, 150);
      }
    };
    sock.onmessage = (e) => {
      if (typeof e.data !== 'string') { const u8 = new Uint8Array(e.data); if (sink) sink.write(u8); else term.write(u8); return; }
      let m = null;
      try { m = JSON.parse(e.data); } catch { return; }
      if (m.type === 'exit') {
        exited = true;
        sink?.flush();
        term.write(`\r\n\x1b[2m${t('[proses selesai, kode {code}. Buka sesi baru dari tombol di atas.]', { code: m.code })}\x1b[0m\r\n`);
        setStatus(t('Selesai'));
        refresh();
      }
    };
    sock.onclose = async () => {
      if (ws !== sock || stopped) return;
      ws = null;
      if (exited) return;
      setStatus(t('Terputus, menyambung ulang…'), 'warn');
      if (!(await refresh())) { retryT = setTimeout(() => connect(id), Math.min(15000, 1000 * 2 ** retries++)); return; }
      if (!sessions.find((x) => x.id === id)) { toast(t('Sesi sudah tidak ada.'), true); pickDefault(); return; }
      retryT = setTimeout(() => { if (current === id && !stopped) connect(id); }, Math.min(15000, 500 * 2 ** retries++));
    };
  }

  // Reconnect at once when the phone/tab comes back.
  const onVisible = () => { if (document.visibilityState === 'visible' && current && !ws && !exited) connect(current); };
  document.addEventListener('visibilitychange', onVisible);

  // ---------- uploads ----------
  async function sendFiles(files) {
    if (!current || !ws) return toast(t('Buka sesi terminal dulu.'), true);
    const paths = [];
    for (const f of files) {
      if (info && f.size > info.maxUpload) { toast(t('{name}: lebih dari {size}', { name: f.name, size: bytes(info.maxUpload) }), true); continue; }
      setStatus(t('Mengunggah {name} ({size})…', { name: f.name || t('gambar'), size: bytes(f.size) }), 'warn');
      try { const r = await upload(f); paths.push(r.path); } catch (e) { fail(e); }
    }
    setStatus(ws ? t('Tersambung') : t('Terputus'), ws ? 'ok' : 'warn');
    if (!paths.length) return;
    // Typed as a paste, the same as dropping a file into a native terminal,
    // so Claude Code picks images up as attachments.
    term.paste(paths.map(shellQuote).join(' ') + ' ');
    term.focus();
    toast(paths.length === 1 ? t('Diunggah ke {path}', { path: paths[0] }) : t('{n} file diunggah.', { n: paths.length }));
  }

  // Intercept copy/paste at the box so it does not depend on xterm keeping
  // focus: an image or file on the clipboard is uploaded, and text is handed
  // straight to the session.
  box.addEventListener('copy', (e) => {
    if (!term || !term.hasSelection() || !e.clipboardData) return;
    e.preventDefault(); e.stopPropagation();
    e.clipboardData.setData('text/plain', term.getSelection());
  }, true);
  box.addEventListener('paste', (e) => {
    if (!term) return;
    const files = [...(e.clipboardData?.files || [])];
    if (files.length) { e.preventDefault(); e.stopPropagation(); sendFiles(files); return; }
    const text = clipText(e);
    if (!text) return; // nothing textual: let the browser/xterm handle it
    e.preventDefault(); e.stopPropagation();
    term.paste(text);
    term.focus();
  }, true);
  // Clicking anywhere in the terminal area returns focus to the shell, so
  // Cmd/Ctrl+V and typing land in the session.
  box.addEventListener('click', () => term?.focus());

  box.addEventListener('dragover', (e) => { if (e.dataTransfer.types.includes('Files')) { e.preventDefault(); dropHint.hidden = false; } });
  box.addEventListener('dragleave', (e) => { if (!box.contains(e.relatedTarget)) dropHint.hidden = true; });
  box.addEventListener('drop', (e) => { e.preventDefault(); dropHint.hidden = true; if (e.dataTransfer.files.length) sendFiles([...e.dataTransfer.files]); });

  function doFit() {
    // Only fit when the box really changed; fitting on every observer tick
    // made xterm clear and redraw the screen repeatedly (flicker).
    if (!box.clientWidth || !box.clientHeight) return;
    if (term && box.clientWidth === lastBoxW && box.clientHeight === lastBoxH) return;
    lastBoxW = box.clientWidth; lastBoxH = box.clientHeight;
    try { fit?.fit(); term?.refresh(0, Math.max(0, term.rows - 1)); } catch { /* not visible yet */ }
  }
  function scheduleFit() { if (fitRaf) return; fitRaf = requestAnimationFrame(() => { fitRaf = 0; doFit(); }); }

  // ---------- start ----------
  async function start() {
    clear(card, loading());
    // Service info and the xterm module are independent: fetch both at once so
    // the first paint isn't two serial round-trips. index.html preloads xterm,
    // so after the first visit this resolves straight from cache.
    const [infoRes, xtermRes] = await Promise.all([
      api('/api/term/info').then((v) => ({ v }), (e) => ({ e })),
      loadXterm().then((v) => ({ v }), (e) => ({ e })),
    ]);
    if (stopped) return;
    if (infoRes.e) {
      clear(chip, h('span', { class: 'dot bad' }), t('Tidak aktif'));
      clear(card, h('div', { style: { padding: '24px' } }, empty(t('Layanan terminal belum berjalan'), infoRes.e.message)));
      return;
    }
    if (xtermRes.e) { clear(card, empty(t('Gagal memuat terminal'), xtermRes.e.message)); return; }
    info = infoRes.v;
    const X = xtermRes.v;
    clear(chip, h('span', { class: 'dot ok' }), info.user + ' @ VPS');
    chip.title = t('Shell: {shell} · upload ke {dir}', { shell: info.shell, dir: info.uploadDir });
    body = h('div', { class: 'termbody' + (vertical ? ' vertical' : '') }, tabs, box);
    clear(card, topbar, body, keybar);
    term = new X.Terminal({
      cursorBlink: true, fontSize: window.matchMedia('(max-width: 600px)').matches ? 12 : 14, scrollback: 10000,
      fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, "Cascadia Mono", "DejaVu Sans Mono", "Liberation Mono", "DM Mono", monospace',
      allowProposedApi: false, macOptionIsMeta: true, rightClickSelectsWord: true,
      theme: { background: '#0e0e10', foreground: '#f4f2ec', cursor: '#cfff4a', cursorAccent: '#0e0e10', selectionBackground: 'rgba(207,255,74,.28)',
        black: '#1d1d22', brightBlack: '#75757d', red: '#ff8a7a', brightRed: '#ffa89b', green: '#4fbf67', brightGreen: '#cfff4a',
        yellow: '#ffc76a', brightYellow: '#ffd98f', blue: '#9ed8ff', brightBlue: '#bfe6ff', magenta: '#b4a0ff', brightMagenta: '#cfc2ff',
        cyan: '#7fe0d6', brightCyan: '#a8efe7', white: '#d8d6d0', brightWhite: '#ffffff' },
    });
    fit = new X.FitAddon();
    term.loadAddon(fit);
    term.open(host);
    sink = makeWriter(term);
    term.onData((d) => send(d));
    term.onBinary((d) => { const b = new Uint8Array(d.length); for (let i = 0; i < d.length; i++) b[i] = d.charCodeAt(i) & 255; send(b); });
    term.onResize(({ cols, rows }) => sendResize(cols, rows));
    ro = new ResizeObserver(scheduleFit);
    ro.observe(box);
    doFit();
    await refresh();
    if (stopped) return;
    loadModels();
    loadUsageStatus();
    pickDefault();
    renderModelBadge();
    pollT = setInterval(() => { if (document.visibilityState === 'visible') refresh(); }, 12000);
    pollModel();
    modelT = setInterval(pollModel, 5000);
  }
  start();

  return () => {
    stopped = true;
    clearInterval(pollT);
    clearInterval(modelT);
    if (fitRaf) cancelAnimationFrame(fitRaf);
    document.removeEventListener('visibilitychange', onVisible);
    disconnect();
    ro?.disconnect();
    sink?.flush();
    sink = null;
    term?.dispose();
  };
}
