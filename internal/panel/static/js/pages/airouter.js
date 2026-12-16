import { h, clear, icon, btn, iconBtn, act, poll, api, choose, bytes, pct, empty, loading, toast, fail, confirmDialog, can } from '../ui.js';
import { openDrawer } from './docker.js';
import aiKeys from './airouter-keys.js';
import { t, locale, titleParts } from '../i18n.js';

// ~/ai-router (compose project ai-router): OmniRoute on
// 127.0.0.1:20128; ai-router_forward publishes that port on the VPS's
// Tailscale address.
const PROJECT = 'ai-router';
const PORT = 20128;
const DIR = '~/ai-router';
const ROUTERS = [
  { name: 'omniroute', label: 'OmniRoute', env: 'OR_INITIAL_PASSWORD', text: 'Router AI: banyak provider, cache & kompresi token. ±500 MB RAM.' },
];

// The dashboard may be opened as <nama-vps> (forward), vpsdash.*.ts.net
// (tailscale container) or localhost (SSH tunnel). The router is published
// only on the VPS's own Tailscale name.
function routerHost() {
  const n = location.hostname;
  if (!n || n === 'localhost' || n.startsWith('127.') || n.startsWith('vpsdash')) return 'vpsdash';
  return n;
}

function stateDot(c) {
  if (c.state === 'running') return /unhealthy|starting/.test(c.status) ? 'warn' : 'ok';
  if (c.state === 'paused' || c.state === 'restarting') return 'warn';
  return 'bad';
}

function copyRow(label, value) {
  const copy = async () => {
    try { await navigator.clipboard.writeText(value); toast(t('Disalin: {value}', { value })); } catch { toast(t('Tidak bisa menyalin; salin manual.'), true); }
  };
  return h('div', { class: 'ar-kv' },
    h('span', { class: 'muted' }, label),
    h('code', { class: 'mono', title: value }, value),
    iconBtn('copy', t('Salin'), copy, { sm: true }));
}

export default function airouter(el, ctx) {
  const canOp = can(ctx.user, 'operator');
  const canAdmin = can(ctx.user, 'admin');
  const base = `http://${routerHost()}:${PORT}`;
  const tbody = h('tbody');
  const summary = h('span', { class: 'muted' });
  const picker = h('div', { class: 'ar-grid' });
  const toggleBtn = h('span');
  const activeLabel = h('em', null, '…');
  let list = null;
  let busy = false;

  // ---------- model picker ----------
  let providers = [], currentModel = '', usageDays = 7;
  let selectedProvider = 'auto', selectedModel = '';
  let usageStatus = new Map(), providerStatus = new Map();
  const modelNow = h('span', { class: 'muted' }, t('Memuat…'));
  const modelsNote = h('span', { class: 'muted', style: { fontSize: '13px' } });
  const provText = h('span', null, t('Provider: …'));
  const modelText = h('span', null, t('Model: …'));
  const provBtn = h('button', { class: 'btn sm', type: 'button', onclick: () => pickProvider() }, icon('network', 16), provText);
  const modelBtn = h('button', { class: 'btn sm', type: 'button', onclick: () => pickModel() }, icon('layers', 16), modelText);
  const saveModelBtn = btn(t('Simpan model'), { kind: 'primary', icon: 'check', sm: true, onclick: () => saveModel() });
  const usageHead = h('span', { class: 'muted' });
  const usageBody = h('tbody');
  const daysSel = h('select', { class: 'field sm', style: { width: '130px' }, onchange: () => { usageDays = +daysSel.value; loadUsage(); } },
    h('option', { value: '1' }, t('24 jam')), h('option', { value: '7', selected: true }, t('7 hari')), h('option', { value: '30' }, t('30 hari')));

  const providerLabel = (id) => ({ auto: t('Otomatis'), claude: 'Claude', deepseek: 'DeepSeek', gemini: 'Gemini',
    'codex-app-server': 'Codex', aihorde: 'AI Horde', 'cloudflare-playground': 'Cloudflare', 'duckduckgo-web': 'DuckDuckGo' }[id] || id);
  const statusText = (st) => !st ? '' : st === 200 ? t('terakhir OK') : t('terakhir HTTP {st}', { st });
  if (!canAdmin) modelNow.textContent = t('Hanya admin');

  const tok = (n) => {
    n = Number(n) || 0;
    if (n >= 1e9) return (n / 1e9).toFixed(1) + 'M';
    if (n >= 1e6) return (n / 1e6).toFixed(1) + t('jt');
    if (n >= 1e3) return (n / 1e3).toFixed(1) + t('rb');
    return String(n);
  };
  const ago = (iso) => {
    if (!iso) return '–';
    const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
    if (s < 60) return t('{n}s lalu', { n: s });
    if (s < 3600) return t('{n}m lalu', { n: Math.round(s / 60) });
    if (s < 86400) return t('{n}j lalu', { n: Math.round(s / 3600) });
    return t('{n}h lalu', { n: Math.round(s / 86400) });
  };

  const bareModel = (id) => (id && id.includes('/')) ? id.slice(id.indexOf('/') + 1) : (id || '');
  const allProviders = () => {
    const list = providers.slice();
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
    const bare = bareModel(id);
    const p = allProviders().find((x) => (x.models || []).some((m) => m === id || bareModel(m) === bare));
    if (p) return p.id;
    const pre = id.split('/')[0];
    return allProviders().some((x) => x.id === pre) ? pre : 'auto';
  }
  function renderModelBtns() {
    const pl = providerLabel(selectedProvider);
    const ml = selectedModel === 'auto' ? 'auto' : bareModel(selectedModel);
    provText.textContent = t('Provider: {name}', { name: pl });
    modelText.textContent = t('Model: {name}', { name: ml || t('pilih') });
    provBtn.title = t('Pilih provider — sekarang {name}', { name: pl });
    modelBtn.title = t('Pilih model — sekarang {name}', { name: ml || t('belum dipilih') });
  }
  function pickProvider() {
    choose({ title: t('Pilih provider'), value: selectedProvider,
      items: allProviders().map((p) => ({ value: p.id, label: p.id === 'auto' ? t('Otomatis (router memilih)') : providerLabel(p.id),
        hint: [t('{n} model', { n: modelsOf(p.id).length }), statusText(providerStatus.get(p.id))].filter(Boolean).join(' · ') })),
      onPick: (id) => {
        selectedProvider = id;
        const ms = modelsOf(id);
        if (!ms.includes(selectedModel) && !ms.some((m) => bareModel(m) === bareModel(selectedModel))) selectedModel = ms[0] || '';
        renderModelBtns();
      } });
  }
  function pickModel() {
    const ms = modelsOf(selectedProvider);
    choose({ title: t('Pilih model — {name}', { name: providerLabel(selectedProvider) }), value: selectedModel,
      items: ms.map((id) => ({ value: id, label: id === 'auto' ? t('auto — router memilih') : bareModel(id),
        hint: statusText(usageStatus.get(bareModel(id))) })),
      onPick: (id) => { selectedModel = id; renderModelBtns(); } });
  }

  async function loadModel() {
    if (!canAdmin) return;
    try {
      const r = await api('/api/router/models');
      providers = r.providers || [];
      currentModel = r.current || '';
      selectedProvider = providerOfModel(currentModel);
      selectedModel = currentModel || modelsOf(selectedProvider)[0] || '';
      renderModelBtns();
      modelsNote.textContent = t('{p} provider · {n} model siap pakai', { p: providers.length, n: r.count || 0 }) +
        (r.filtered ? ' ' + t('(hanya yang sudah diisi API key-nya)') : '');
      modelNow.textContent = currentModel ? t('Sekarang: {name}', { name: currentModel === 'auto' ? t('auto (router memilih)') : currentModel }) : t('Belum diset');
    } catch (e) {
      providers = [];
      selectedProvider = 'auto';
      selectedModel = '';
      renderModelBtns();
      modelNow.textContent = t('Tidak bisa memuat daftar model');
      modelsNote.textContent = e.message;
    }
    try {
      const last = await act('router.last');
      if (last && last.found && last.model) {
        modelNow.textContent += ' · ' + t('terakhir dipakai: {model}', { model: last.model }) +
          (last.status && last.status !== 200 ? ' (HTTP ' + last.status + ')' : '');
      }
    } catch { /* optional */ }
  }

  async function saveModel() {
    const value = selectedModel;
    if (!value) return;
    const label = value === 'auto' ? t('auto (router memilih)') : value;
    const ok = await confirmDialog({ title: t('Pakai model ini?'), text: t('Claude Code di VPS ini akan memakai {label} untuk sesi baru. Sesi yang sedang berjalan tidak berubah.', { label }), ok: t('Simpan') });
    if (!ok) return;
    try {
      await act('router.model.set', { model: value });
      currentModel = value;
      selectedModel = value;
      modelNow.textContent = t('Sekarang: {name}', { name: label });
      renderModelBtns();
      toast(t('Model disimpan. Berlaku untuk sesi Claude Code baru.'));
    } catch (e) { fail(e); }
  }

  async function loadUsage() {
    if (!canOp) {
      clear(usageBody, h('tr', null, h('td', { colspan: 8 }, empty(t('Butuh operator'), t('Pemakaian hanya terlihat oleh operator dan admin.')))));
      return;
    }
    try {
      const u = await act('router.usage', { days: usageDays });
      usageHead.textContent = t('{n} permintaan · masuk {in} · keluar {out} · cache {cache}', { n: u.requests || 0, in: tok(u.in), out: tok(u.out), cache: tok(u.cacheRead) });
      const rows = u.rows || [];
      usageStatus = new Map(rows.map((r) => [r.model, r.lastStatus]));
      providerStatus = new Map((u.providers || []).map((r) => [r.provider, r.lastStatus]));
      if (!rows.length) {
        clear(usageBody, h('tr', null, h('td', { colspan: 8 }, empty(t('Belum ada pemakaian'), t('Tidak ada request router pada rentang ini.')))));
        return;
      }
      clear(usageBody, rows.map((r) => h('tr', null,
        h('td', null, h('span', { class: 'badge' }, providerLabel(r.provider))),
        h('td', { class: 'mono' }, r.model),
        h('td', { class: 'num' }, String(r.requests)),
        h('td', { class: 'num' }, tok(r.in)),
        h('td', { class: 'num' }, tok(r.out)),
        h('td', { class: 'num' }, tok(r.cacheRead)),
        h('td', { class: 'num' }, t('{n} ms', { n: r.avgMs || 0 })),
        h('td', { class: 'nowrap muted' }, ago(r.last)))));
    } catch (e) {
      clear(usageBody, h('tr', null, h('td', { colspan: 8 }, h('p', { class: 'bad' }, e.message))));
    }
  }


  const card = (title, aside, ...body) => h('div', { class: 'card flat' },
    h('div', { class: 'cardhead' }, h('h2', null, title), aside),
    h('div', { class: 'ar-body' }, ...body));

  el.append(h('div', { class: 'ar', dataset: { tour: 'airouter-main' } },
    h('div', { class: 'head', style: { margin: '8px 0 10px' } }, h('h1', { class: 'display md' }, t('AI Router') + ' ', activeLabel),
      h('div', { class: 'chips' }, toggleBtn,
        h('a', { class: 'btn primary', href: base + '/', target: '_blank', rel: 'noopener noreferrer' }, h('span', { class: 'bi' }, icon('link', 16)), t('Buka dashboard router')))),
    card(t('Router'), h('small', null, t('OmniRoute di alamat Tailscale VPS')), picker),
    canAdmin && h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, t('API Key AI')),
        h('small', null, t('OpenAI, Anthropic, Kimi, DeepSeek, atau Custom — tanpa lewat OmniRoute'))),
      aiKeys()),
    card(t('Model Claude Code'), modelNow,
      ...(canAdmin
        ? [h('div', { class: 'ar-model' }, provBtn, modelBtn, saveModelBtn),
          h('p', { class: 'ar-note' },
            t('Hanya provider yang sudah diisi API key-nya yang muncul. Pilihan ditulis ke ~/.claude/settings.json (ANTHROPIC_MODEL) dan berlaku untuk sesi Claude Code baru; sesi yang sedang berjalan tidak berubah. Menambah provider/model baru tetap lewat OmniRoute.')),
          modelsNote]
        : [h('p', { class: 'muted' }, t('Hanya admin yang bisa mengubah model Claude Code.'))])),
    h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, t('Pemakaian AI')),
        h('div', { class: 'row', style: { gap: '8px', marginLeft: 'auto' } }, usageHead, daysSel)),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null,
          h('th', null, t('Provider')), h('th', null, 'Model'), h('th', { class: 'num' }, t('Permintaan')),
          h('th', { class: 'num' }, t('Masuk¦in')), h('th', { class: 'num' }, t('Keluar¦out')), h('th', { class: 'num' }, 'Cache'),
          h('th', { class: 'num' }, t('Rata-rata')), h('th', null, t('Terakhir')))),
        usageBody))),
    h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, t('Container')), summary),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', { class: 'hide-sm' }, 'Image'), h('th', null, 'Status'), h('th', { class: 'num' }, 'CPU'), h('th', { class: 'num' }, t('Memori')), h('th', { class: 'act' }, ''))),
        tbody))),
    card(t('Akses'), null,
      copyRow('Dashboard', base + '/'),
      copyRow('Base URL API', base + '/v1'),
      h('p', { class: 'ar-note' },
        t('Hanya bisa dibuka dari perangkat yang login ke Tailscale yang sama (tidak terbuka ke internet).') + ' ',
        t('Password awal ada di'), ' ', h('code', null, DIR + '/.env'), ' (', h('code', null, 'OR_INITIAL_PASSWORD'), '); ', t('ganti dari Settings OmniRoute setelah login.')),
      canOp && h('div', { class: 'ar-actions' },
        btn(t('Buka folder data'), { icon: 'folder', onclick: () => ctx.go('#/files?root=home&path=' + encodeURIComponent('ai-router')) })))));

  const byName = (n) => (list || []).find((c) => c.name === n);

  const power = async (c, op) => {
    const label = op === 'restart' ? t('Restart') : op === 'stop' ? t('Hentikan') : t('Jalankan¦start');
    if (op !== 'start' && !(await confirmDialog({ title: t('{label} {name}?', { label, name: c.name }), text: c.name === 'ai-router_forward' ? t('Akses lewat Tailscale ke router akan terputus.') : c.name === 'omniroute' ? t('OmniRoute dimatikan: Claude Code yang memakai router tidak bisa menjawab sampai diaktifkan lagi atau dialihkan ke API Key AI lain. Data tetap aman.') : t('Permintaan AI yang sedang berjalan akan terputus.'), ok: label, danger: op === 'stop' }))) return;
    try {
      toast(t('{label} {name}…', { label, name: c.name }));
      await act('docker.power', { name: c.name, op });
      toast(t('{name}: {label} selesai.', { name: c.name, label: label.toLowerCase() }));
      load();
    } catch (e) { fail(e); }
  };

  const draw = () => {
    if (!list) {
      clear(picker, loading());
      return clear(tbody, h('tr', null, h('td', { colspan: 6 }, loading())));
    }
    const mine = list.filter((c) => c.project === PROJECT);
    const active = ROUTERS.find((r) => byName(r.name)?.state === 'running');
    activeLabel.textContent = (active ? active.label : t('mati')) + '.';
    clear(picker, ROUTERS.map((r) => {
      const c = byName(r.name);
      const on = active === r;
      return h('div', { class: 'ar-tile' + (on ? ' on' : '') },
        h('div', { class: 'top' },
          h('span', { class: 'dot ' + (c ? stateDot(c) : 'bad') }), h('b', null, r.label),
          h('span', { class: 'badge ' + (on ? 'accent' : '') }, on ? t('aktif') : t('nonaktif'))),
        h('span', { class: 'ar-note' }, t(r.text)),
        h('span', { class: 'mono muted', style: { fontSize: '12px' } }, c ? c.status : t('belum dibuat')),
        canOp && !c && h('span', { class: 'ar-note' }, t('Buat dulu: cd {dir} && docker compose up -d', { dir: DIR })));
    }));
    const omni = byName('omniroute');
    clear(toggleBtn, canOp && omni && (omni.state === 'running'
      ? btn(t('Nonaktifkan OmniRoute'), { icon: 'stop', disabled: busy, onclick: () => power(omni, 'stop') })
      : btn(t('Aktifkan OmniRoute'), { kind: 'primary', icon: 'play', onclick: () => power(omni, 'start') })));
    summary.textContent = t('{n} berjalan dari {total}', { n: mine.filter((c) => c.state === 'running').length, total: mine.length });
    if (!mine.length) {
      return clear(tbody, h('tr', null, h('td', { colspan: 6 }, empty(t('AI router belum terpasang'), t('Jalankan: cd {dir} && docker compose up -d', { dir: DIR })))));
    }
    clear(tbody, mine.map((c) => {
      const up = c.state === 'running';
      return h('tr', null,
        h('td', null, h('button', { class: 'linklike', onclick: () => canOp && openDrawer(c, 'logs', ctx) },
          h('span', { class: 'dot ' + stateDot(c) }), h('span', { class: 'ellipsis' }, c.name))),
        h('td', { class: 'mono muted hide-sm ellipsis', style: { maxWidth: '220px' }, title: c.image }, c.image),
        h('td', { class: 'nowrap' }, c.status),
        h('td', { class: 'num' }, up && c.cpu != null ? pct(c.cpu) : '–'),
        h('td', { class: 'num' }, up && c.mem != null ? bytes(c.mem) : '–'),
        h('td', { class: 'act' },
          canOp && (up
            ? [iconBtn('restart', t('Restart'), () => power(c, 'restart'), { sm: true, disabled: busy }), iconBtn('stop', t('Hentikan'), () => power(c, 'stop'), { sm: true, disabled: busy })]
            : iconBtn('play', t('Jalankan¦start'), () => power(c, 'start'), { sm: true })),
          canOp && iconBtn('logs', t('Log'), () => openDrawer(c, 'logs', ctx), { sm: true }),
          canOp && iconBtn('info', t('Detail'), () => openDrawer(c, 'info', ctx), { sm: true })));
    }));
  };
  const load = async () => {
    if (busy) return;
    try { list = await act('docker.list'); draw(); } catch (e) { fail(e); }
  };
  draw();
  if (canAdmin) loadModel();
  const stopDocker = poll(load, 8000);
  const stopUsage = poll(loadUsage, 30000);
  return () => { stopDocker(); stopUsage(); };
}
