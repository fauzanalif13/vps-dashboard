import { h, clear, icon, btn, iconBtn, act, poll, api, bytes, pct, empty, loading, toast, fail, confirmDialog, can } from '../ui.js';
import { openDrawer } from './docker.js';

// ~/ai-router (compose project ai-router): 9router and OmniRoute share
// 127.0.0.1:20128, so exactly one runs at a time; ai-router_forward
// publishes that port on the VPS's Tailscale address.
const PROJECT = 'ai-router';
const PORT = 20128;
const DIR = '/home/tamalanrea/ai-router';
const ROUTERS = [
  { name: '9router', label: '9router', env: 'NR_INITIAL_PASSWORD', text: 'Router asli (JavaScript). Ringan, ±150 MB RAM.' },
  { name: 'omniroute', label: 'OmniRoute', env: 'OR_INITIAL_PASSWORD', text: 'Fork TypeScript dari 9router: lebih banyak provider, cache & kompresi token. ±500 MB RAM.' },
];

// The dashboard may be opened as tamalanrea (forward), vpsdash.*.ts.net
// (tailscale container) or localhost (SSH tunnel). The router is published
// only on the VPS's own Tailscale name.
function routerHost() {
  const n = location.hostname;
  if (!n || n === 'localhost' || n.startsWith('127.') || n.startsWith('vpsdash')) return 'tamalanrea';
  return n;
}

function stateDot(c) {
  if (c.state === 'running') return /unhealthy|starting/.test(c.status) ? 'warn' : 'ok';
  if (c.state === 'paused' || c.state === 'restarting') return 'warn';
  return 'bad';
}

function copyRow(label, value) {
  const copy = async () => {
    try { await navigator.clipboard.writeText(value); toast('Disalin: ' + value); } catch { toast('Tidak bisa menyalin; salin manual.', true); }
  };
  return h('div', { class: 'row wrap', style: { gap: '10px', alignItems: 'center' } },
    h('span', { class: 'muted', style: { minWidth: '120px' } }, label),
    h('code', { class: 'mono grow ellipsis', title: value }, value),
    iconBtn('copy', 'Salin', copy, { sm: true }));
}

export default function airouter(el, ctx) {
  const canOp = can(ctx.user, 'operator');
  const canAdmin = can(ctx.user, 'admin');
  const base = `http://${routerHost()}:${PORT}`;
  const tbody = h('tbody');
  const summary = h('span', { class: 'muted' });
  const picker = h('div', { style: { display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))', gap: '12px' } });
  const activeLabel = h('em', null, '…');
  let list = null;
  let busy = false;

  // ---------- model picker ----------
  let providers = [], currentModel = '', usageDays = 7;
  const modelNow = h('span', { class: 'muted' }, 'Memuat…');
  const modelsNote = h('span', { class: 'muted', style: { fontSize: '13px' } });
  const provSel = h('select', { class: 'field', style: { width: '190px', flex: '0 1 190px' }, onchange: () => fillModels() });
  const modelSel = h('select', { class: 'field', style: { width: '260px', flex: '1 1 240px' } });
  const saveModelBtn = btn('Simpan model', { kind: 'primary', icon: 'check', sm: true, onclick: () => saveModel() });
  const usageHead = h('span', { class: 'muted' });
  const usageBody = h('tbody');
  const daysSel = h('select', { class: 'field sm', style: { width: '130px' }, onchange: () => { usageDays = +daysSel.value; loadUsage(); } },
    h('option', { value: '1' }, '24 jam'), h('option', { value: '7', selected: true }, '7 hari'), h('option', { value: '30' }, '30 hari'));

  const providerLabel = (id) => ({ auto: 'Otomatis', claude: 'Claude', deepseek: 'DeepSeek', gemini: 'Gemini',
    'codex-app-server': 'Codex', aihorde: 'AI Horde', 'cloudflare-playground': 'Cloudflare', 'duckduckgo-web': 'DuckDuckGo' }[id] || id);
  if (!canAdmin) modelNow.textContent = 'Hanya admin';

  const tok = (n) => {
    n = Number(n) || 0;
    if (n >= 1e9) return (n / 1e9).toFixed(1) + 'M';
    if (n >= 1e6) return (n / 1e6).toFixed(1) + 'jt';
    if (n >= 1e3) return (n / 1e3).toFixed(1) + 'rb';
    return String(n);
  };
  const ago = (iso) => {
    if (!iso) return '–';
    const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
    if (s < 60) return s + 's lalu';
    if (s < 3600) return Math.round(s / 60) + 'm lalu';
    if (s < 86400) return Math.round(s / 3600) + 'j lalu';
    return Math.round(s / 86400) + 'h lalu';
  };

  const bareModel = (id) => (id && id.includes('/')) ? id.slice(id.indexOf('/') + 1) : (id || '');
  function providerOfModel(id) {
    if (id === 'auto') return 'auto';
    const bare = bareModel(id);
    const p = providers.find((x) => x.models.some((m) => m === id || bareModel(m) === bare));
    if (p) return p.id;
    const pre = id.split('/')[0];
    return providers.some((x) => x.id === pre) ? pre : (providers[0] ? providers[0].id : 'auto');
  }

  function fillProviders() {
    if (!providers.length) {
      clear(provSel, h('option', { value: '' }, '— tidak tersedia —'));
      clear(modelSel, h('option', { value: '' }, '—'));
      return;
    }
    const want = providerOfModel(currentModel);
    clear(provSel, providers.map((p) => h('option', { value: p.id, selected: p.id === want }, providerLabel(p.id) + ' (' + p.models.length + ')')));
    fillModels(currentModel);
  }

  function fillModels(select) {
    const p = providers.find((x) => x.id === provSel.value);
    const models = p ? p.models.slice() : [];
    if (provSel.value === 'auto' && !models.includes('auto')) models.unshift('auto');
    clear(modelSel, models.map((id) => {
      const bare = id.includes('/') ? id.slice(id.indexOf('/') + 1) : id;
      const label = id === 'auto' ? 'auto — router memilih' : bare;
      const want = select || currentModel;
      return h('option', { value: id, selected: id === want || (!!want && bareModel(id) === bareModel(want)) }, label);
    }));
    if (!models.length) clear(modelSel, h('option', { value: '' }, '—'));
  }

  async function loadModel() {
    if (!canAdmin) return;
    try {
      const r = await api('/api/router/models');
      providers = r.providers || [];
      currentModel = r.current || '';
      modelsNote.textContent = providers.length + ' provider · ' + (r.count || 0) + ' model dari OmniRoute';
      fillProviders();
      modelNow.textContent = currentModel ? 'Sekarang: ' + (currentModel === 'auto' ? 'auto (router memilih)' : currentModel) : 'Belum diset';
    } catch (e) {
      providers = [];
      clear(provSel, h('option', { value: '' }, '—'));
      clear(modelSel, h('option', { value: '' }, '—'));
      modelNow.textContent = 'Tidak bisa memuat daftar model';
      modelsNote.textContent = e.message;
    }
    try {
      const last = await act('router.last');
      modelNow.textContent += last && last.found && last.model ? ' · terakhir dipakai: ' + last.model : '';
    } catch { /* optional */ }
  }

  async function saveModel() {
    const value = modelSel.value;
    if (!value) return;
    const label = value === 'auto' ? 'auto (router memilih)' : value;
    const ok = await confirmDialog({ title: 'Pakai model ini?', text: `Claude Code di VPS ini akan memakai ${label} untuk sesi baru. Sesi yang sedang berjalan tidak berubah.`, ok: 'Simpan' });
    if (!ok) return;
    try {
      await act('router.model.set', { model: value });
      currentModel = value;
      modelNow.textContent = 'Sekarang: ' + label;
      toast('Model disimpan. Berlaku untuk sesi Claude Code baru.');
    } catch (e) { fail(e); }
  }

  async function loadUsage() {
    if (!canOp) {
      clear(usageBody, h('tr', null, h('td', { colspan: 8 }, empty('Butuh operator', 'Pemakaian hanya terlihat oleh operator dan admin.'))));
      return;
    }
    try {
      const u = await act('router.usage', { days: usageDays });
      usageHead.textContent = `${u.requests || 0} permintaan · masuk ${tok(u.in)} · keluar ${tok(u.out)} · cache ${tok(u.cacheRead)}`;
      const rows = u.rows || [];
      if (!rows.length) {
        clear(usageBody, h('tr', null, h('td', { colspan: 8 }, empty('Belum ada pemakaian', 'Tidak ada request router pada rentang ini.'))));
        return;
      }
      clear(usageBody, rows.map((r) => h('tr', null,
        h('td', null, h('span', { class: 'badge' }, providerLabel(r.provider))),
        h('td', { class: 'mono' }, r.model),
        h('td', { class: 'num' }, String(r.requests)),
        h('td', { class: 'num' }, tok(r.in)),
        h('td', { class: 'num' }, tok(r.out)),
        h('td', { class: 'num' }, tok(r.cacheRead)),
        h('td', { class: 'num' }, (r.avgMs || 0) + ' ms'),
        h('td', { class: 'nowrap muted' }, ago(r.last)))));
    } catch (e) {
      clear(usageBody, h('tr', null, h('td', { colspan: 8 }, h('p', { class: 'bad' }, e.message))));
    }
  }


  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'AI Router ', activeLabel),
      h('div', { class: 'chips' },
        h('a', { class: 'btn primary', href: base + '/', target: '_blank', rel: 'noopener noreferrer' }, h('span', { class: 'bi' }, icon('link', 16)), 'Buka dashboard router'))),
    h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, 'Router aktif'), h('span', { class: 'muted' }, 'Satu alamat, satu router berjalan')),
      picker),
    h('div', { class: 'card flat', style: { marginTop: '16px' } },
      h('div', { class: 'cardhead' }, h('h2', null, 'Model Claude Code'), modelNow),
      canAdmin
        ? [h('div', { class: 'row wrap', style: { gap: '10px', alignItems: 'center' } },
            h('span', { class: 'muted' }, 'Provider'), provSel,
            h('span', { class: 'muted' }, 'Model'), modelSel, saveModelBtn),
          h('p', { class: 'muted', style: { margin: '6px 0 0', fontSize: '13px' } },
            'Daftar provider dan model diambil langsung dari OmniRoute. Pilihan ditulis ke ~/.claude/settings.json (ANTHROPIC_MODEL) dan berlaku untuk sesi Claude Code baru; sesi yang sedang berjalan tidak berubah. Menambah provider/model baru tetap lewat OmniRoute.'),
          modelsNote]
        : h('p', { class: 'muted' }, 'Hanya admin yang bisa mengubah model Claude Code.')),
    h('div', { class: 'card flat', style: { marginTop: '16px' } },
      h('div', { class: 'cardhead' }, h('h2', null, 'Pemakaian AI'),
        h('div', { class: 'row', style: { gap: '8px', alignItems: 'center' } }, usageHead, daysSel)),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null,
          h('th', null, 'Provider'), h('th', null, 'Model'), h('th', { class: 'num' }, 'Permintaan'),
          h('th', { class: 'num' }, 'Masuk'), h('th', { class: 'num' }, 'Keluar'), h('th', { class: 'num' }, 'Cache'),
          h('th', { class: 'num' }, 'Rata-rata'), h('th', null, 'Terakhir'))),
        usageBody))),
    h('div', { class: 'card flat', style: { marginTop: '16px' } },
      h('div', { class: 'cardhead' }, h('h2', null, 'Container'), summary),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Nama'), h('th', { class: 'hide-sm' }, 'Image'), h('th', null, 'Status'), h('th', { class: 'num' }, 'CPU'), h('th', { class: 'num' }, 'Memori'), h('th', { class: 'act' }, ''))),
        tbody))),
    h('div', { class: 'card flat', style: { marginTop: '16px' } },
      h('div', { class: 'cardhead' }, h('h2', null, 'Akses')),
      h('div', { style: { display: 'flex', flexDirection: 'column', gap: '10px', padding: '4px 0' } },
        copyRow('Dashboard', base + '/'),
        copyRow('Base URL API', base + '/v1'),
        h('p', { class: 'muted', style: { margin: '6px 0 0' } },
          'Alamat sama untuk kedua router; hanya bisa dibuka dari perangkat yang login ke Tailscale yang sama (tidak terbuka ke internet). ',
          'Password awal ada di ', h('code', null, DIR + '/.env'), ' (', h('code', null, 'NR_INITIAL_PASSWORD'), ' untuk 9router, ', h('code', null, 'OR_INITIAL_PASSWORD'), ' untuk OmniRoute); ganti dari Settings masing-masing setelah login. ',
          'Provider, akun, dan API key disimpan terpisah per router, jadi setelah pindah, aplikasi (Claude Code, Cursor, Cline, dsb.) perlu API key dari router yang aktif.'),
        canOp && h('div', { class: 'row wrap', style: { gap: '8px' } },
          btn('Buka folder data', { icon: 'folder', onclick: () => ctx.go('#/files?root=home&path=' + encodeURIComponent('ai-router')) })))));

  const byName = (n) => (list || []).find((c) => c.name === n);

  const switchTo = async (r) => {
    const others = ROUTERS.filter((o) => o.name !== r.name).map((o) => byName(o.name)).filter((c) => c && c.state === 'running');
    const ok = await confirmDialog({
      title: `Pindah ke ${r.label}?`,
      text: others.length
        ? `${others.map((c) => c.name).join(', ')} akan dihentikan dan ${r.label} dijalankan di alamat yang sama. Permintaan AI yang sedang berjalan akan terputus.`
        : `${r.label} akan dijalankan di ${base}.`,
      ok: 'Pindah',
    });
    if (!ok) return;
    busy = true; draw();
    try {
      for (const c of others) { toast(`Menghentikan ${c.name}…`); await act('docker.power', { name: c.name, op: 'stop' }); }
      toast(`Menjalankan ${r.label}…`);
      try {
        await act('docker.power', { name: r.name, op: 'start' });
      } catch (e) {
        // Put the previous router back so the address keeps working.
        for (const c of others) { try { await act('docker.power', { name: c.name, op: 'start' }); } catch { /* reported below */ } }
        throw e;
      }
      toast(`${r.label} aktif. Tunggu beberapa detik sampai siap.`);
      setTimeout(() => { if (canAdmin) loadModel(); }, 3000);
    } catch (e) { fail(e); } finally { busy = false; load(); }
  };

  const power = async (c, op) => {
    const label = op === 'restart' ? 'Restart' : op === 'stop' ? 'Hentikan' : 'Jalankan';
    if (op !== 'start' && !(await confirmDialog({ title: `${label} ${c.name}?`, text: c.name === 'ai-router_forward' ? 'Akses lewat Tailscale ke router akan terputus.' : 'Permintaan AI yang sedang berjalan akan terputus.', ok: label, danger: op === 'stop' }))) return;
    try {
      toast(`${label} ${c.name}…`);
      await act('docker.power', { name: c.name, op });
      toast(`${c.name}: ${label.toLowerCase()} selesai.`);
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
    activeLabel.textContent = (active ? active.label : 'mati') + '.';
    clear(picker, ROUTERS.map((r) => {
      const c = byName(r.name);
      const on = active === r;
      return h('div', { class: 'card', style: { margin: 0, padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px', outline: on ? '2px solid var(--accent)' : 'none' } },
        h('div', { class: 'row', style: { gap: '8px', alignItems: 'center' } },
          h('span', { class: 'dot ' + (c ? stateDot(c) : 'bad') }), h('b', { class: 'grow' }, r.label),
          on && h('span', { class: 'badge accent' }, 'aktif')),
        h('span', { class: 'muted', style: { fontSize: '13px' } }, r.text),
        h('span', { class: 'mono muted', style: { fontSize: '12px' } }, c ? c.status : 'belum dibuat'),
        canOp && !on && (c
          ? btn(`Pindah ke ${r.label}`, { kind: 'primary', icon: 'play', sm: true, disabled: busy, onclick: () => switchTo(r) })
          : h('span', { class: 'muted', style: { fontSize: '12px' } }, `Buat dulu: cd ${DIR} && ./switch.sh ${r.name}`)));
    }));
    summary.textContent = `${mine.filter((c) => c.state === 'running').length} berjalan dari ${mine.length}`;
    if (!mine.length) {
      return clear(tbody, h('tr', null, h('td', { colspan: 6 }, empty('AI router belum terpasang', `Jalankan: cd ${DIR} && ./switch.sh 9router`))));
    }
    clear(tbody, mine.map((c) => {
      const up = c.state === 'running';
      const isRouter = ROUTERS.some((r) => r.name === c.name);
      return h('tr', null,
        h('td', null, h('button', { class: 'linklike', onclick: () => canOp && openDrawer(c, 'logs', ctx) },
          h('span', { class: 'dot ' + stateDot(c) }), h('span', { class: 'ellipsis' }, c.name))),
        h('td', { class: 'mono muted hide-sm ellipsis', style: { maxWidth: '220px' }, title: c.image }, c.image),
        h('td', { class: 'nowrap' }, c.status),
        h('td', { class: 'num' }, up && c.cpu != null ? pct(c.cpu) : '–'),
        h('td', { class: 'num' }, up && c.mem != null ? bytes(c.mem) : '–'),
        h('td', { class: 'act' },
          // Starting a stopped router here would clash on the port: use the picker.
          canOp && (up
            ? [iconBtn('restart', 'Restart', () => power(c, 'restart'), { sm: true, disabled: busy }), iconBtn('stop', 'Hentikan', () => power(c, 'stop'), { sm: true, disabled: busy })]
            : !isRouter && iconBtn('play', 'Jalankan', () => power(c, 'start'), { sm: true })),
          canOp && iconBtn('logs', 'Log', () => openDrawer(c, 'logs', ctx), { sm: true }),
          canOp && iconBtn('info', 'Detail', () => openDrawer(c, 'info', ctx), { sm: true })));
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
