import { h, clear, icon, btn, iconBtn, api, toast, fail, modal, choose, confirmDialog, seg, empty, loading, bytes, pct, unixTime, ago, can, trackOverlay } from '../ui.js';
import { t, titleParts } from '../i18n.js';

// ============================================================================
// Halaman Notifikasi: catatan kegiatan VPS, gateway WhatsApp (wa-go), penerima,
// kategori & template pesan, bot asisten WA, dan pengaturan pengiriman.
// ============================================================================

const WA_LABEL = {
  connected: 'Tersambung', qr: 'Menunggu QR', starting: 'Menyiapkan…',
  stopped: 'Belum tersambung', failed: 'Gagal', unreachable: 'Gateway tidak terjangkau', disabled: 'Belum dikonfigurasi',
};
const WA_DOT = { connected: 'ok', qr: 'warn', starting: 'warn', stopped: 'bad', failed: 'bad', unreachable: 'bad', disabled: 'bad' };

function since(sec) { return sec ? ago(sec * 1000) : '–'; }
function waBadge(st) {
  return h('span', { class: 'badge ' + (st === 'connected' ? 'ok' : st === 'qr' || st === 'starting' ? 'warn' : 'bad') },
    h('span', { class: 'dot ' + (WA_DOT[st] || '') }), t(WA_LABEL[st] || st || 'Belum tersambung'));
}
function statusBadge(s) {
  const cls = { terkirim: 'ok', sebagian: 'warn', menunggu: 'warn', gagal: 'bad', tercatat: '' }[s] || '';
  const label = { terkirim: 'Terkirim', sebagian: 'Sebagian', menunggu: 'Menunggu', gagal: 'Gagal', tercatat: 'Tercatat' }[s] || s;
  return h('span', { class: 'badge ' + cls }, t(label));
}
function catName(cats, key) {
  const c = (cats || []).find((x) => x.key === key);
  return c ? c.name : key;
}
function section(title, desc, ...kids) {
  return h('div', { class: 'card stack', style: { gap: '14px' } },
    h('div', null, h('h2', null, title), desc && h('p', { class: 'muted', style: { margin: '6px 0 0' } }, desc)), ...kids);
}
function statCard(eyebrow, value, sub, extra) {
  return h('div', { class: 'card', style: { minHeight: '160px', display: 'flex', flexDirection: 'column' } },
    h('div', { class: 'eyebrow accent' }, eyebrow),
    h('div', { class: 'h2', style: { fontSize: '32px', marginTop: '12px' } }, value),
    sub && h('div', { class: 'muted', style: { marginTop: '6px', fontSize: '13px' } }, sub),
    extra && h('div', { style: { marginTop: 'auto', paddingTop: '10px' } }, extra));
}
function noteText(s) {
  return h('div', { class: 'note-preview' }, s || h('span', { class: 'muted' }, t('(kosong)')));
}

export default function notifyPage(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const ALL_TABS = [
    ['ringkasan', 'Ringkasan', false],
    ['kegiatan', 'Kegiatan', false],
    ['whatsapp', 'WhatsApp', true],
    ['penerima', 'Penerima', true],
    ['pesan', 'Kategori & Template', true],
    ['bot', 'Bot', true],
    ['pengaturan', 'Pengaturan', true],
  ];
  const tabs = ALL_TABS.filter((x) => admin || !x[2]);
  let tab = ctx.route.rest[0] || 'ringkasan';
  if (!tabs.find((x) => x[0] === tab)) tab = 'ringkasan';
  const [a, b] = titleParts(t('Notifi|kasi.'));
  const body = h('div');
  el.append(
    h('div', { class: 'head' },
      h('h1', { class: 'display md' }, a, h('em', null, b)),
      h('div', { class: 'chips', dataset: { tour: 'notify-tabs' } }, seg(tabs.map((x) => [x[0], t(x[1])]), tab, (k) => ctx.go('#/notify/' + k)))),
    h('p', { class: 'sub' }, t('Catatan kegiatan yang berjalan di VPS, notifikasi WhatsApp lewat wa-go, template dan kategori pesan yang bisa diatur, serta bot asisten WA.')),
    body);
  const views = { ringkasan, kegiatan, whatsapp, penerima, pesan, bot, pengaturan };
  return views[tab] ? views[tab](body, ctx, admin) : null;
}

// ============================================================================
// Ringkasan
// ============================================================================

function ringkasan(el) {
  let timer = null, stopped = false, tick = 0;
  const cards = h('div', { class: 'grid g4', dataset: { tour: 'notify-stats' } });
  const running = h('div', { class: 'grid g2', style: { marginTop: '20px' } });
  const logCard = h('div', { class: 'card flat', style: { marginTop: '20px' }, dataset: { tour: 'notify-log' } });
  el.append(cards, running, logCard);

  const drawStats = (st) => {
    const live = st.live || {};
    const wa = st.wa || {};
    const stats = st.stats || {};
    clear(cards,
      statCard(t('WhatsApp Gateway'), waBadge(wa.state),
        wa.state === 'connected' ? [wa.phone ? '+' + wa.phone : '', wa.pushName || ''].filter(Boolean).join(' · ') : (wa.error || t('Buka tab WhatsApp untuk menautkan nomor.')),
        h('button', { class: 'btn sm', type: 'button', onclick: () => location.hash = '#/notify/whatsapp' }, icon('link', 15), t('Buka WhatsApp'))),
      statCard(t('Notifikasi'), st.enabled ? t('Aktif') : t('Nonaktif'),
        t('{c} dari {n} kategori aktif · {r} penerima aktif', { c: st.activeCats, n: (st.categories || []).length, r: st.activeRecs }),
        h('div', { class: 'row wrap', style: { gap: '6px' } },
          h('span', { class: 'badge ' + (live.agentOK ? 'ok' : 'bad') }, h('span', { class: 'dot ' + (live.agentOK ? 'ok' : 'bad') }), t('Agent')),
          h('span', { class: 'badge ' + (live.hostOK ? 'ok' : 'warn') }, h('span', { class: 'dot ' + (live.hostOK ? 'ok' : 'warn') }), t('Terminal'))),
      ),
      statCard(t('Hari Ini'), String(stats.todaySent ?? 0),
        t('{l} tercatat · {f} gagal · {p} menunggu', { l: stats.todayLogged ?? 0, f: stats.todayFailed ?? 0, p: stats.pending ?? 0 }),
        h('span', { class: 'muted', style: { fontSize: '12px' } }, stats.lastSentAt ? t('Terakhir terkirim {x}', { x: since(stats.lastSentAt) }) : t('Belum ada pengiriman'))),
      statCard(t('Pemantauan'), String((live.terminals || []).length),
        t('{n} pekerjaan berjalan · diperbarui {x}', { n: (live.running || []).length, x: live.updated ? since(live.updated) : '–' }),
        h('button', { class: 'btn sm', type: 'button', onclick: () => location.hash = '#/notify/kegiatan' }, icon('activity', 15), t('Lihat kegiatan'))),
    );

    // Terminal sessions card
    const terms = live.terminals || [];
    const termCard = h('div', { class: 'card stack', style: { gap: '12px' } },
      h('div', { class: 'row' }, h('h2', { class: 'grow' }, t('Terminal & Claude Code')), h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('{n} sesi', { n: terms.length }))),
      !live.hostOK
        ? h('div', { class: 'notice info' }, t('Pemantau terminal (hostwatch) belum berjalan di host. Pasang dengan skrip deploy/notify/install.sh.'))
        : terms.length === 0
          ? h('p', { class: 'muted', style: { margin: 0 } }, t('Tidak ada sesi terminal yang sedang berjalan.'))
          : h('ul', { class: 'list' }, terms.map((s) => h('li', { style: { alignItems: 'flex-start' } },
            h('span', { class: 'dot ' + (s.status === 'aktif' ? 'ok' : 'warn'), style: { marginTop: '6px' } }),
            h('div', { class: 'grow' },
              h('b', null, s.kind_label, ' · ', h('span', { class: 'mono muted', style: { fontSize: '12px', fontWeight: 400 } }, s.cwd || '–')),
              h('div', { class: 'muted', style: { fontSize: '12.5px', marginTop: '2px' } },
                (s.active || s.command || '–'), ' · ', t(s.status === 'aktif' ? 'aktif' : 'menunggu'), ' · ', durationShort(s.elapsed), ' · CPU ', pct(s.cpu)),
              s.last_summary && h('div', { class: 'faint', style: { fontSize: '12px', marginTop: '4px', overflowWrap: 'anywhere' } }, clip(s.last_summary, 180)))))));

    // Running jobs + resources card
    const jobs = live.running || [];
    const mem = live.mem || {};
    const disks = live.disks || [];
    const jobCard = h('div', { class: 'card stack', style: { gap: '12px' } },
      h('div', { class: 'row' }, h('h2', { class: 'grow' }, t('Progres Berjalan')), h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('{n} pekerjaan', { n: jobs.length }))),
      jobs.length === 0
        ? h('p', { class: 'muted', style: { margin: 0 } }, t('Tidak ada backup atau pemulihan yang sedang berjalan.'))
        : jobs.map((j) => {
          const p = j.progress || {};
          const pctv = Math.max(0, Math.min(100, p.percent || 0));
          return h('div', { class: 'stack', style: { gap: '5px' } },
            h('div', { class: 'row wrap' }, h('b', { class: 'grow' }, j.name || j.id),
              j.paused && h('span', { class: 'badge warn' }, t('Dijeda')),
              h('span', { class: 'mono' }, pctv + '%')),
            h('div', { class: 'progress' + (pctv >= 100 ? '' : '') }, h('i', { style: { width: pctv + '%' } })),
            h('div', { class: 'muted', style: { fontSize: '12.5px' } },
              [p.current, p.detail, p.items > 1 ? `${p.item}/${p.items}` : '', j.source].filter(Boolean).join(' · ') || t('Menyiapkan…')));
        }),
      h('div', { class: 'row wrap', style: { gap: '8px', marginTop: '4px' } },
        mem.total > 0 && h('span', { class: 'chip' }, t('RAM {v}%', { v: Math.round(mem.percent || 0) })),
        ...disks.slice(0, 4).map((d) => h('span', { class: 'chip' }, `${d.mount} ${d.total ? Math.round((d.used / d.total) * 100) : 0}%`)),
        live.load && h('span', { class: 'chip' }, t('Load {v}', { v: Number(live.load[0] || 0).toFixed(2) }))),
    );
    clear(running, termCard, jobCard);
  };

  const drawLog = (entries) => {
    const cats = [];
    const rows = entries.map((e) => h('tr', { style: { cursor: 'pointer' }, onclick: () => openLogDetail(e) },
      h('td', { class: 'nowrap muted' }, unixTime(e.ts)),
      h('td', { class: 'nowrap' }, h('span', { class: 'badge' }, e.category)),
      h('td', null, h('b', null, e.title), e.detail && h('div', { class: 'muted', style: { fontSize: '12.5px', marginTop: '2px' } }, clip(e.detail, 140))),
      h('td', { class: 'nowrap' }, statusBadge(e.status), e.note && h('div', { class: 'faint', style: { fontSize: '11.5px' } }, e.note))));
    clear(logCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Catatan Kegiatan Terbaru')),
        h('button', { class: 'btn sm', type: 'button', onclick: () => location.hash = '#/notify/kegiatan' }, t('Lihat semua'))),
      entries.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, t('Waktu')), h('th', null, t('Kategori')), h('th', null, t('Kegiatan')), h('th', null, t('Status')))),
          h('tbody', null, rows)))
        : empty(t('Belum ada kegiatan tercatat'), t('Kegiatan container, backup, terminal, dan Claude Code akan muncul di sini.')));
    void cats;
  };

  const load = async () => {
    try {
      const [st, lg] = await Promise.all([api('/api/notify/status'), api('/api/notify/log?limit=12')]);
      if (stopped) return;
      drawStats(st);
      drawLog(lg.entries || []);
    } catch (e) {
      if (!stopped) clear(cards, h('div', { class: 'notice bad' }, e.message));
    }
    tick++;
    if (!stopped) timer = setTimeout(load, 5000);
  };
  clear(cards, loading());
  load();
  return () => { stopped = true; clearTimeout(timer); };
}

function durationShort(sec) {
  if (!sec) return '0 dtk';
  const d = Math.floor(sec / 86400), hh = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  if (d) return `${d}h ${hh}j`;
  if (hh) return `${hh}j ${m}m`;
  return `${m}m`;
}
function clip(s, n) { s = String(s || ''); return s.length > n ? s.slice(0, n - 1) + '…' : s; }

function openLogDetail(e) {
  const body = h('div', { class: 'stack', style: { gap: '14px' } },
    h('div', { class: 'row wrap', style: { gap: '8px' } },
      h('span', { class: 'badge' }, e.category),
      statusBadge(e.status),
      h('span', { class: 'muted' }, unixTime(e.ts))),
    h('div', null, h('b', null, e.title), e.note && h('div', { class: 'muted', style: { fontSize: '12.5px', marginTop: '4px' } }, e.note)),
    e.detail && h('div', null, h('div', { class: 'eyebrow muted' }, t('Detail')), h('p', { style: { margin: '6px 0 0', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' } }, e.detail)),
    e.data && Object.keys(e.data).length > 0 && h('div', null, h('div', { class: 'eyebrow muted' }, t('Data')),
      h('div', { class: 'card', style: { padding: '14px 16px', marginTop: '6px', background: 'var(--card2)', borderRadius: '18px' } },
        h('dl', { class: 'kv' }, Object.entries(e.data).map(([k, v]) => [h('dt', null, k), h('dd', null, v || '–')])))),
    e.deliveries && e.deliveries.length > 0 && h('div', null, h('div', { class: 'eyebrow muted' }, t('Pengiriman')),
      h('ul', { class: 'list', style: { marginTop: '6px' } }, e.deliveries.map((d) => h('li', null,
        h('span', { class: 'dot ' + (d.status === 'terkirim' ? 'ok' : 'bad') }),
        h('div', { class: 'grow' }, h('b', null, d.name || d.target), h('div', { class: 'muted', style: { fontSize: '12px' } }, d.target, d.error ? ' · ' + d.error : '')),
        h('span', { class: 'badge ' + (d.status === 'terkirim' ? 'ok' : 'bad') }, d.status))))));
  modal({ title: e.title || t('Detail kegiatan'), body, size: 'mid' });
}

// ============================================================================
// Kegiatan (log lengkap)
// ============================================================================

function kegiatan(el) {
  let stopped = false, timer = null;
  let offset = 0, limit = 50, category = '', status = '', cats = [];
  const selectCat = h('select', { class: 'field sm', style: { width: 'auto' }, onchange: () => { category = selectCat.value; offset = 0; load(); } });
  const selectStatus = h('select', { class: 'field sm', style: { width: 'auto' }, onchange: () => { status = selectStatus.value; offset = 0; load(); } },
    h('option', { value: '' }, t('Semua status')),
    ...['terkirim', 'sebagian', 'menunggu', 'gagal', 'tercatat'].map((s) => h('option', { value: s }, t(s))));
  const pager = h('div', { class: 'row' });
  const tbody = h('tbody');
  const card = h('div', { class: 'card flat', dataset: { tour: 'notify-kegiatan' } },
    h('div', { class: 'cardhead' }, h('h2', null, t('Catatan Kegiatan')), selectCat, selectStatus, h('span', { class: 'spacer' }), pager),
    h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, h('th', null, t('Waktu')), h('th', null, t('Kategori')), h('th', null, t('Kegiatan')), h('th', null, t('Status')))),
      tbody)));
  el.append(card);

  const load = async () => {
    clear(tbody, h('tr', null, h('td', { colspan: 4 }, loading())));
    try {
      const qs = new URLSearchParams({ offset: String(offset), limit: String(limit) });
      if (category) qs.set('category', category);
      if (status) qs.set('status', status);
      const r = await api('/api/notify/log?' + qs);
      if (stopped) return;
      const total = r.total || 0;
      clear(pager,
        h('span', { class: 'muted', style: { fontSize: '12.5px' } }, total ? t('{from}–{to} dari {total}', { from: offset + 1, to: Math.min(offset + limit, total), total }) : ''),
        iconBtn('up', t('Lebih baru'), () => { offset = Math.max(0, offset - limit); load(); }, { sm: true, disabled: offset === 0 }),
        iconBtn('down', t('Lebih lama'), () => { offset += limit; load(); }, { sm: true, disabled: offset + limit >= total }),
        iconBtn('refresh', t('Muat ulang'), load, { sm: true }));
      clear(tbody, (r.entries || []).length ? r.entries.map((e) => h('tr', { style: { cursor: 'pointer' }, onclick: () => openLogDetail(e) },
        h('td', { class: 'nowrap muted' }, unixTime(e.ts)),
        h('td', { class: 'nowrap mono', style: { fontSize: '12.5px' } }, e.category),
        h('td', null, h('b', null, e.title), e.detail && h('div', { class: 'muted', style: { fontSize: '12.5px', marginTop: '2px' } }, clip(e.detail, 180))),
        h('td', { class: 'nowrap' }, statusBadge(e.status), e.note && h('div', { class: 'faint', style: { fontSize: '11.5px' } }, e.note))))
        : h('tr', null, h('td', { colspan: 4 }, empty(t('Belum ada kegiatan'), t('Ubah filter atau tunggu kegiatan baru tercatat.')))));
    } catch (e) {
      if (!stopped) clear(tbody, h('tr', null, h('td', { colspan: 4 }, h('p', { class: 'bad', style: { padding: '16px' } }, e.message))));
    }
  };
  const init = async () => {
    try {
      const st = await api('/api/notify/status');
      cats = st.categories || [];
      clear(selectCat, h('option', { value: '' }, t('Semua kategori')), ...cats.map((c) => h('option', { value: c.key }, c.name)));
    } catch { /* ignore */ }
    load();
    if (!stopped) timer = setTimeout(init2, 10000);
  };
  const init2 = () => { load(); if (!stopped) timer = setTimeout(init2, 10000); };
  init();
  return () => { stopped = true; clearTimeout(timer); };
}

// ============================================================================
// WhatsApp gateway
// ============================================================================

function whatsapp(el, ctx, admin) {
  if (!admin) { el.append(empty(t('Hanya admin'), t('Pengaturan WhatsApp hanya untuk admin.'))); return; }
  let stopped = false, timer = null, wa = null, config = null;
  let mode = 'qr', code = '', phone = '', busy = false;
  const conn = h('div', { dataset: { tour: 'notify-wa' } });
  const testCard = h('div');
  el.append(h('div', { class: 'grid g2' }, conn, h('div', { class: 'stack', style: { gap: '20px' } }, testCard)));

  const waiting = () => wa && (wa.state === 'qr' || wa.state === 'starting');

  const refresh = async () => {
    const prev = wa;
    try { wa = await api('/api/notify/wa/status'); } catch (e) { wa = { state: 'unreachable', error: e.message }; }
    if (stopped) return;
    const busyState = wa.state === 'qr' || wa.state === 'starting';
    const sameBusy = prev && prev.state === wa.state && busyState;
    // Avoid rebuilding the form while the user is typing a pairing code or
    // when nothing changed (QR rotates on its own; redraw only when it changes).
    const skip = sameBusy && (mode === 'kode' || (mode === 'qr' && prev.qr === wa.qr));
    if (!skip) drawConn();
    schedule();
  };
  const schedule = () => { clearTimeout(timer); if (!stopped) timer = setTimeout(refresh, waiting() ? 2500 : 10000); };

  const action = async (path, body, okMsg) => {
    busy = true;
    try {
      const r = await api(path, { method: 'POST', body: body || {} });
      if (r && r.state) wa = r;
      if (okMsg) toast(t(okMsg));
      await refresh();
    } catch (e) { fail(e); } finally { busy = false; drawConn(); }
  };

  const drawConn = () => {
    if (!wa) return clear(conn, loading());
    const st = wa.state;
    const kids = [
      h('div', { class: 'row wrap' }, h('h2', { class: 'grow' }, t('Nomor WhatsApp Gateway')), waBadge(st)),
    ];
    if (wa.error) kids.push(h('div', { class: 'notice' + (st === 'unreachable' || st === 'failed' ? ' bad' : '') }, wa.error));
    if (st === 'connected') {
      kids.push(h('dl', { class: 'kv' },
        h('dt', null, t('Nomor')), h('dd', { class: 'mono' }, wa.phone ? '+' + wa.phone : '–'),
        wa.pushName && [h('dt', null, t('Nama')), h('dd', null, wa.pushName)],
        h('dt', null, t('Status')), h('dd', null, t('Tersambung dan siap mengirim/menerima pesan.'))));
      kids.push(h('div', { class: 'row wrap' },
        btn(t('Mulai ulang sesi'), { icon: 'refresh', onclick: () => action('/api/notify/wa/restart', {}, 'Sesi dimulai ulang.') }),
        btn(t('Putuskan WhatsApp'), { kind: 'danger', onclick: async () => {
          if (!(await confirmDialog({ title: t('Putuskan WhatsApp?'), text: t('Nomor akan dikeluarkan dari perangkat tertaut. Notifikasi otomatis berhenti sampai ditautkan lagi.'), ok: t('Putuskan'), danger: true }))) return;
          action('/api/notify/wa/logout', {}, 'WhatsApp diputus.');
        } })));
    } else if (st === 'disabled' || st === 'unreachable') {
      kids.push(h('p', { class: 'muted', style: { margin: 0 } }, t('Pastikan layanan wa-go berjalan dan variabel VD_WA_URL / VD_WA_KEY sudah diisi di .env panel.')));
      kids.push(h('div', { class: 'row wrap' },
        btn(t('Coba sambungkan'), { kind: 'primary', icon: 'refresh', disabled: busy, onclick: () => action('/api/notify/wa/connect', {}, 'Mencoba menyambungkan…') }),
        btn(t('Muat ulang'), { icon: 'refresh', onclick: refresh })));
    } else if (st === 'qr' || st === 'starting') {
      kids.push(h('div', { class: 'row wrap', style: { gap: '6px' } }, seg([['qr', t('Pindai QR')], ['kode', t('Kode pairing')]], mode, (k) => { mode = k; drawConn(); })));
      if (mode === 'qr') {
        kids.push(h('ol', { class: 'muted', style: { margin: '0', paddingLeft: '20px', fontSize: '13px', lineHeight: 1.7 } },
          h('li', null, t('Di ponsel nomor bot: WhatsApp › Perangkat tertaut › Tautkan perangkat.')),
          h('li', null, t('Pindai QR di bawah. QR berganti otomatis sampai berhasil.'))));
        if (wa.qr) kids.push(h('div', { style: { display: 'flex', justifyContent: 'center' } }, h('img', { class: 'qr', src: wa.qr, alt: 'QR WhatsApp', style: { width: '240px', height: '240px' } })));
        else kids.push(h('p', { class: 'muted' }, t('Menyiapkan QR…')));
      } else {
        const inp = h('input', { class: 'field', inputmode: 'tel', placeholder: '0812 3456 7890', value: phone, oninput: (e) => { phone = e.target.value; } });
        kids.push(h('ol', { class: 'muted', style: { margin: '0', paddingLeft: '20px', fontSize: '13px', lineHeight: 1.7 } },
          h('li', null, t('Isi nomor WhatsApp yang akan dijadikan bot, lalu tekan Minta kode.')),
          h('li', null, t('Di ponsel: Perangkat tertaut › Tautkan perangkat › Tautkan dengan nomor telepon.')),
          h('li', null, t('Masukkan kode 8 karakter yang tampil di sini.'))));
        kids.push(inp);
        if (code) kids.push(h('div', { class: 'card', style: { textAlign: 'center', background: 'var(--card2)', padding: '16px' } },
          h('div', { class: 'eyebrow muted' }, t('Kode pairing')),
          h('div', { class: 'mono', style: { fontSize: '30px', fontWeight: 700, letterSpacing: '.2em', marginTop: '6px' } }, code.slice(0, 4) + '-' + code.slice(4))));
        kids.push(h('div', { class: 'row wrap' },
          btn(t('Minta kode'), { kind: 'primary', icon: 'key', disabled: busy, onclick: async () => {
            if (!phone.trim()) return toast(t('Isi nomor WhatsApp dulu.'), true);
            busy = true; drawConn();
            try { const r = await api('/api/notify/wa/pair', { method: 'POST', body: { phone } }); code = r.code || ''; toast(t('Kode pairing dibuat.')); }
            catch (e) { fail(e); } finally { busy = false; await refresh(); }
          } }),
          btn(t('Mulai ulang sesi'), { icon: 'refresh', disabled: busy, onclick: () => action('/api/notify/wa/restart', {}, 'Sesi dimulai ulang.') })));
      }
    } else {
      kids.push(h('p', { class: 'muted', style: { margin: 0 } }, t('Sesi WhatsApp belum berjalan. Tekan sambungkan untuk membuat sesi dan menampilkan QR.')));
      kids.push(btn(t('Sambungkan & tampilkan QR'), { kind: 'primary', icon: 'link', disabled: busy, onclick: () => action('/api/notify/wa/connect', {}, 'Menyambungkan…') }));
    }
    clear(conn, h('div', { class: 'card stack', style: { gap: '14px' } }, ...kids));
  };

  const drawTest = () => {
    if (!config) return clear(testCard, loading());
    const recs = config.recipients || [];
    const sel = h('select', { class: 'field' }, h('option', { value: '' }, t('— pilih penerima —')), ...recs.map((r) => h('option', { value: r.id }, `${r.name} (${r.target})`)));
    const free = h('input', { class: 'field', placeholder: '0812 3456 7890' });
    const send = btn(t('Kirim pesan uji'), { kind: 'primary', icon: 'check', onclick: async () => {
      const body = sel.value ? { recipientId: sel.value } : { target: free.value.trim() };
      if (!body.recipientId && !body.target) return toast(t('Pilih penerima atau isi nomor tujuan.'), true);
      send.disabled = true;
      try { await api('/api/notify/test', { method: 'POST', body }); toast(t('Pesan uji terkirim.')); }
      catch (e) { fail(e); } finally { send.disabled = false; }
    } });
    clear(testCard,
      section(t('Uji Pengiriman'), t('Kirim pesan sungguhan lewat gateway untuk memastikan nomor bisa menerima notifikasi.'),
        h('label', { class: 'lbl' }, t('Penerima terdaftar'), sel),
        h('label', { class: 'lbl' }, t('Atau nomor tujuan langsung'), free),
        h('div', null, send)),
      section(t('Info Gateway'), null,
        h('p', { class: 'muted', style: { margin: 0, lineHeight: 1.7 } },
          t('Gateway memakai wa-go dengan API key dari Variabel VD_WA_KEY. Panel tidak pernah mengirim API key ke browser.'),
          h('br'), t('Webhook pesan masuk diarahkan ke panel (/api/wa/inbound) dan ditandatangani HMAC; bot hanya membalas nomor di daftar izin tab Bot.')),
        h('div', { class: 'row wrap' }, h('span', { class: 'chip mono' }, 'session: default'), h('span', { class: 'chip' }, t('API key: tersimpan di server')))));
  };

  const init = async () => {
    try { config = await api('/api/notify/config'); } catch { /* ignore */ }
    if (stopped) return;
    drawTest();
    refresh();
  };
  conn.append(loading());
  init();
  return () => { stopped = true; clearTimeout(timer); };
}

// ============================================================================
// Penerima
// ============================================================================

function penerima(el, ctx, admin) {
  if (!admin) { el.append(empty(t('Hanya admin'), t('Pengaturan penerima hanya untuk admin.'))); return; }
  let config = null, waState = '';
  const card = h('div', { class: 'card flat' });
  el.append(card);
  const load = async () => {
    try {
      config = await api('/api/notify/config');
      try { const s = await api('/api/notify/status'); waState = s.wa ? s.wa.state : ''; } catch { /* ignore */ }
      draw();
    } catch (e) { clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); }
  };
  const draw = () => {
    const recs = config.recipients || [];
    const cats = config.categories || [];
    clear(card,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Penerima Notifikasi')),
        h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('{n} penerima', { n: recs.length })),
        btn('+ ' + t('Tambah penerima'), { kind: 'primary', sm: true, icon: 'plus', onclick: () => openForm(null) })),
      recs.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Tujuan')), h('th', null, t('Kategori')),
            h('th', null, t('Aktif')), h('th', { class: 'act' }, ''))),
          h('tbody', null, recs.map((r) => h('tr', null,
            h('td', null, h('b', null, r.name), r.type === 'grup' && h('span', { class: 'badge', style: { marginLeft: '8px' } }, 'grup')),
            h('td', { class: 'mono', style: { fontSize: '12.5px' } }, r.target),
            h('td', null, (r.categories || []).length === 0
              ? h('span', { class: 'badge accent' }, t('Semua'))
              : h('div', { class: 'row wrap', style: { gap: '4px' } }, r.categories.map((k) => h('span', { class: 'badge' }, catName(cats, k))))),
            h('td', null, h('span', { class: 'badge ' + (r.enabled ? 'ok' : '') }, r.enabled ? t('Aktif') : t('Nonaktif'))),
            h('td', { class: 'act' },
              iconBtn('check', t('Kirim pesan uji'), async () => {
                try { await api('/api/notify/test', { method: 'POST', body: { recipientId: r.id } }); toast(t('Pesan uji terkirim.')); } catch (e) { fail(e); }
              }, { sm: true }),
              iconBtn('edit', t('Ubah'), () => openForm(r), { sm: true }),
              iconBtn('trash', t('Hapus'), async () => {
                if (!(await confirmDialog({ title: t('Hapus penerima?'), text: t('"{name}" tidak akan menerima notifikasi lagi.', { name: r.name }), ok: t('Hapus'), danger: true }))) return;
                try { await api('/api/notify/recipient/delete', { method: 'POST', body: { id: r.id } }); toast(t('Penerima dihapus.')); load(); } catch (e) { fail(e); }
              }, { sm: true })))))))
        : empty(t('Belum ada penerima'), t('Tambahkan nomor WhatsApp pribadi atau grup tujuan notifikasi.')));
  };

  const openForm = (rec) => {
    const isNew = !rec;
    const name = h('input', { class: 'field', value: rec ? rec.name : '', placeholder: t('Contoh: Budi / Grup Ops') });
    const type = h('select', { class: 'field' }, h('option', { value: 'pribadi' }, t('Nomor pribadi')), h('option', { value: 'grup' }, t('Grup WhatsApp')));
    if (rec) type.value = rec.type || 'pribadi';
    const target = h('input', { class: 'field', value: rec ? rec.target : '', placeholder: '0812 3456 7890 atau ID grup @g.us' });
    const groupWrap = h('div', { hidden: type.value !== 'grup' });
    const groupBtn = btn(t('Pilih dari grup WhatsApp'), { sm: true, icon: 'search', onclick: async () => {
      try {
        const r = await api('/api/notify/wa/groups');
        const groups = r.groups || [];
        if (!groups.length) return toast(t('Belum ada grup yang bisa dibaca (pastikan WhatsApp tersambung).'), true);
        choose({ title: t('Pilih grup WhatsApp'), items: groups.map((g) => ({ value: g.id, label: g.subject || g.id, hint: g.id })),
          onPick: (id) => { target.value = id; type.value = 'grup'; groupWrap.hidden = false; } });
      } catch (e) { fail(e); }
    } });
    groupWrap.append(groupBtn);
    type.onchange = () => { groupWrap.hidden = type.value !== 'grup'; };
    const enabled = h('input', { type: 'checkbox', checked: rec ? rec.enabled : true });
    const catBoxes = new Map();
    const catWrap = h('div', { class: 'row wrap', style: { gap: '8px 16px' } },
      (config.categories || []).map((c) => {
        const cb = h('input', { type: 'checkbox', checked: rec ? (rec.categories || []).includes(c.key) : false });
        catBoxes.set(c.key, cb);
        return h('label', { class: 'check' }, cb, t(c.name));
      }));
    const body = h('div', { class: 'form' },
      h('label', { class: 'lbl' }, t('Nama penerima'), name),
      h('label', { class: 'lbl' }, t('Jenis'), type),
      h('label', { class: 'lbl' }, t('Nomor / ID tujuan'), target, h('span', { class: 'hint' }, t('Nomor 08xx otomatis diubah ke 62xx. Grup memakai format ...@g.us.'))),
      groupWrap,
      h('label', { class: 'check' }, enabled, t('Aktif')),
      h('div', { class: 'stack', style: { gap: '6px' } },
        h('span', { class: 'lbl' }, t('Terima kategori')),
        h('span', { class: 'hint' }, t('Kosongkan semua untuk menerima semua kategori.'))),
      catWrap);
    let done = false;
    const saveBtn = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: async () => {
      const show = (m) => { const p = m.querySelector('.bad'); p.textContent = ''; p.hidden = false; };
      if (!name.value.trim()) { toast(t('Nama penerima wajib diisi.'), true); name.focus(); return; }
      const cats = [...catBoxes.entries()].filter(([, cb]) => cb.checked).map(([k]) => k);
      saveBtn.disabled = true;
      try {
        await api('/api/notify/recipient', { method: 'POST', body: { id: rec ? rec.id : '', name: name.value.trim(), type: type.value, target: target.value.trim(), enabled: enabled.checked, categories: cats } });
        done = true;
        m.close();
        toast(isNew ? t('Penerima ditambahkan.') : t('Penerima disimpan.'));
        load();
      } catch (e) { fail(e); } finally { saveBtn.disabled = false; }
      void show;
    } });
    const m = modal({ title: isNew ? t('Tambah penerima') : t('Ubah penerima'), body,
      actions: [(close) => btn(t('Batal'), { onclick: close }), () => saveBtn],
      onClose: () => { void done; } });
  };
  load();
}

// ============================================================================
// Kategori & Template
// ============================================================================

function pesan(el, ctx, admin) {
  if (!admin) { el.append(empty(t('Hanya admin'), t('Pengaturan kategori dan template hanya untuk admin.'))); return; }
  let config = null, sel = null, draft = null, previewTimer = null, previewSeq = 0;
  const left = h('div', { class: 'card stack', style: { gap: '10px' } });
  const right = h('div', { class: 'card stack', style: { gap: '14px' } });
  el.append(h('div', { class: 'notify-split' }, left, right));

  const load = async (keepSel) => {
    try {
      config = await api('/api/notify/config');
      if (!keepSel || !config.categories.find((c) => c.key === sel)) sel = config.categories[0] ? config.categories[0].key : null;
      selectCat(sel);
      drawLeft();
    } catch (e) { fail(e); }
  };
  const selectCat = (key) => {
    sel = key;
    const c = (config.categories || []).find((x) => x.key === key);
    draft = c ? { key: c.key, name: c.name, description: c.description, enabled: c.enabled, template: c.template, builtin: c.builtin } : null;
    clearTimeout(previewTimer);
    drawLeft();
    drawRight();
  };
  const drawLeft = () => {
    if (!config) return clear(left, loading());
    clear(left,
      h('div', { class: 'row' }, h('h2', { class: 'grow' }, t('Kategori')), btn('+ ' + t('Baru'), { sm: true, icon: 'plus', onclick: newCategory })),
      h('p', { class: 'muted', style: { margin: 0, fontSize: '12.5px' } }, t('Klik kategori untuk mengatur saklar dan template pesannya.')),
      ...(config.categories || []).map((c) => h('button', {
        type: 'button', class: 'choose-item' + (c.key === sel ? ' on' : ''), style: { width: '100%' },
        onclick: () => selectCat(c.key),
      },
      h('span', { class: 'dot ' + (c.enabled ? 'ok' : ''), style: { marginTop: '2px', alignSelf: 'flex-start' } }),
      h('span', { class: 'grow' },
        h('b', { style: { display: 'block' } }, c.name),
        h('span', { class: 'muted', style: { fontWeight: 400, fontSize: '12px' } }, c.builtin ? t('Bawaan') : t('Kustom'))))));
  };
  const drawRight = () => {
    if (!config) return clear(right, loading());
    if (!draft) return clear(right, empty(t('Pilih kategori')));
    const catDef = (config.categories || []).find((c) => c.key === draft.key);
    const vars = [...new Set([...(catDef.vars || []), 'server', 'waktu', 'tanggal', 'kategori'])];
    const name = h('input', { class: 'field', value: draft.name, disabled: draft.builtin, oninput: (e) => { draft.name = e.target.value; } });
    const desc = h('input', { class: 'field', value: draft.description, disabled: draft.builtin, oninput: (e) => { draft.description = e.target.value; } });
    const enabled = h('input', { type: 'checkbox', checked: draft.enabled, onchange: (e) => { draft.enabled = e.target.checked; } });
    const ta = h('textarea', { class: 'field mono', style: { minHeight: '190px', fontSize: '13px', lineHeight: 1.55 }, spellcheck: 'false', oninput: (e) => { draft.template = e.target.value; schedulePreview(); } });
    ta.value = draft.template;
    const preview = h('div');
    const insert = (k) => {
      const token = '{' + k + '}';
      const a = ta.selectionStart ?? draft.template.length, b = ta.selectionEnd ?? a;
      draft.template = draft.template.slice(0, a) + token + draft.template.slice(b);
      ta.value = draft.template;
      ta.focus();
      ta.setSelectionRange(a + token.length, a + token.length);
      schedulePreview();
    };
    const schedulePreview = () => {
      clearTimeout(previewTimer);
      previewTimer = setTimeout(async () => {
        const seq = ++previewSeq;
        try {
          const r = await api('/api/notify/preview', { method: 'POST', body: { categoryKey: draft.key, template: draft.template } });
          if (seq !== previewSeq) return;
          clear(preview, h('div', { class: 'note-preview' }, r.text || t('(kosong)')));
        } catch (e) { clear(preview, h('p', { class: 'bad' }, e.message)); }
      }, 300);
    };
    const save = btn(t('Simpan kategori'), { kind: 'primary', icon: 'check', onclick: async () => {
      save.disabled = true;
      try {
        await api('/api/notify/category', { method: 'POST', body: { key: draft.key, name: draft.name, description: draft.description, enabled: draft.enabled, template: draft.template } });
        toast(t('Kategori disimpan.'));
        await load(true);
      } catch (e) { fail(e); } finally { save.disabled = false; }
    } });
    const actions = [save];
    if (draft.builtin) {
      actions.push(btn(t('Kembalikan template bawaan'), { icon: 'refresh', onclick: async () => {
        if (!(await confirmDialog({ title: t('Kembalikan template?'), text: t('Template akan dikembalikan ke bawaan.'), ok: t('Kembalikan') }))) return;
        try { await api('/api/notify/category/reset', { method: 'POST', body: { key: draft.key } }); toast(t('Template dikembalikan.')); await load(true); } catch (e) { fail(e); }
      } }));
    } else {
      actions.push(btn(t('Hapus kategori'), { kind: 'danger', icon: 'trash', onclick: async () => {
        if (!(await confirmDialog({ title: t('Hapus kategori?'), text: t('Kategori "{name}" akan dihapus.', { name: draft.name }), ok: t('Hapus'), danger: true }))) return;
        try { await api('/api/notify/category/delete', { method: 'POST', body: { key: draft.key } }); toast(t('Kategori dihapus.')); await load(false); } catch (e) { fail(e); }
      } }));
    }
    clear(right,
      h('div', { class: 'row wrap' }, h('h2', { class: 'grow' }, draft.name || t('Kategori')), draft.builtin ? h('span', { class: 'badge' }, t('Bawaan')) : h('span', { class: 'badge accent' }, t('Kustom'))),
      h('label', { class: 'check' }, enabled, t('Aktif — kirim notifikasi untuk kategori ini')),
      h('div', { class: 'form cols' },
        h('label', { class: 'lbl' }, t('Nama kategori'), name),
        h('label', { class: 'lbl' }, t('Deskripsi singkat'), desc)),
      h('label', { class: 'lbl' }, t('Template pesan WhatsApp'), ta,
        h('span', { class: 'hint' }, t('Gunakan *tebal* dan _miring_ sesuai format WhatsApp. Baris yang semua isiannya kosong otomatis dihilangkan.'))),
      h('div', null,
        h('div', { class: 'eyebrow muted', style: { marginBottom: '6px' } }, t('Isian tersedia — klik untuk menyisipkan')),
        h('div', { class: 'row wrap', style: { gap: '6px' } }, vars.map((k) => h('button', {
          type: 'button', class: 'chip mono', style: { height: '28px', fontSize: '12px' }, onclick: () => insert(k),
        }, '{' + k + '}')))),
      h('div', null, h('div', { class: 'eyebrow muted', style: { marginBottom: '6px' } }, t('Pratinjau dengan data contoh')), preview),
      h('div', { class: 'row wrap' }, ...actions));
    schedulePreview();
  };
  const newCategory = () => {
    const name = h('input', { class: 'field', placeholder: t('Contoh: Kegiatan Khusus') });
    const desc = h('input', { class: 'field', placeholder: t('Deskripsi singkat') });
    const m = modal({
      title: t('Kategori baru'),
      body: h('div', { class: 'form' },
        h('label', { class: 'lbl' }, t('Nama kategori'), name),
        h('label', { class: 'lbl' }, t('Deskripsi'), desc),
        h('p', { class: 'muted', style: { margin: 0, fontSize: '12.5px' } }, t('Kategori kustom berguna untuk event/otomasi tambahan; template awalnya bisa langsung Anda ubah.'))),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Tambah'), { kind: 'primary', icon: 'check', onclick: async () => {
        if (!name.value.trim()) return toast(t('Nama kategori wajib diisi.'), true);
        try {
          const r = await api('/api/notify/category', { method: 'POST', body: { key: '', name: name.value.trim(), description: desc.value.trim(), enabled: true, template: '' } });
          close(); toast(t('Kategori ditambahkan.'));
          await load(false);
          selectCat(r.key);
        } catch (e) { fail(e); }
      } })],
    });
    setTimeout(() => name.focus(), 40);
    void m;
  };
  load(false);
  return () => clearTimeout(previewTimer);
}

// ============================================================================
// Bot WhatsApp
// ============================================================================

function chatBubble(m, botName) {
  const user = m.role !== 'assistant';
  const who = user
    ? t('Pengirim') + ': ' + (m.name || 'Pengguna')
    : t('Penerima') + ': ' + (m.name || botName || t('Asisten'));
  const meta = [m.source, m.model].filter(Boolean).join(' · ');
  return h('div', { style: { display: 'flex', flexDirection: 'column', alignItems: user ? 'flex-end' : 'flex-start', gap: '3px' } },
    h('div', { class: 'faint', style: { fontSize: '11px', margin: '0 4px' } }, who, meta ? ' · ' + meta : ''),
    h('div', {
      style: {
        maxWidth: '86%', padding: '9px 12px', borderRadius: '14px',
        background: user ? 'var(--accent)' : 'var(--card2)',
        color: user ? 'var(--on-accent)' : 'inherit',
        border: user ? 'none' : '1.5px solid var(--line)',
        whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', fontSize: '13.5px', lineHeight: 1.55,
      },
    }, m.text));
}

function chatStream(messages, botName, emptyText) {
  const box = h('div', {
    style: {
      display: 'flex', flexDirection: 'column', gap: '10px', padding: '14px',
      background: 'var(--field)', border: '1.5px solid var(--line)', borderRadius: '16px',
      minHeight: '160px', maxHeight: '420px', overflowY: 'auto',
    },
  });
  const draw = (msgs, pending) => {
    clear(box);
    if (!msgs.length && !pending) {
      box.append(h('div', { class: 'muted', style: { fontSize: '13px', padding: '18px', textAlign: 'center' } }, emptyText));
      return;
    }
    for (const m of msgs) box.append(chatBubble(m, botName));
    if (pending) {
      box.append(h('div', { class: 'muted', style: { fontSize: '12.5px', padding: '4px 6px' } }, t('Asisten sedang mengetik…')));
    }
    box.scrollTop = box.scrollHeight;
  };
  draw(messages, false);
  return { box, draw };
}

function bot(el, ctx, admin) {
  if (!admin) { el.append(empty(t('Hanya admin'), t('Pengaturan bot hanya untuk admin.'))); return; }
  let config = null;
  let selectedChat = null;
  let threads = [];
  const wrap = h('div', { class: 'stack', style: { gap: '20px' }, dataset: { tour: 'notify-bot' } });
  el.append(wrap);

  const draw = () => {
    const b = config.bot || { templates: {} };
    const ai = Object.assign({}, config.botAIDefaults || {}, b.ai || {});
    const enabled = h('input', { type: 'checkbox', checked: b.enabled !== false });
    const allow = h('textarea', { class: 'field', style: { minHeight: '70px' }, spellcheck: 'false', placeholder: '6281234567890, 62812...' });
    allow.value = (b.allow || []).join(', ');

    const mode = h('select', { class: 'field' },
      h('option', { value: 'natural' }, t('Natural — AI menjawab semua pesan (disarankan)')),
      h('option', { value: 'hybrid' }, t('Hibrida — perintah kata kunci cepat, sisanya AI')),
      h('option', { value: 'template' }, t('Template saja — tanpa AI')));
    mode.value = ai.mode || 'natural';

    const modelInput = h('input', { class: 'field', value: ai.model || '', placeholder: t('Kosongkan = ikuti model router'), spellcheck: 'false' });
    modelInput.setAttribute('list', 'bot-model-list');
    const modelList = h('datalist', { id: 'bot-model-list' });
    api('/api/router/models').then((m) => {
      const cur = m.current || '';
      modelInput.placeholder = cur ? t('Kosongkan = ikuti model router') + ' (' + cur + ')' : t('Kosongkan = ikuti model router');
      for (const p of (m.providers || [])) {
        for (const id of (p.models || [])) modelList.append(h('option', { value: id }));
      }
    }).catch(() => {});

    const aiName = h('input', { class: 'field', value: ai.name || '' });
    const temp = h('input', { class: 'field', type: 'number', step: '0.1', min: '0.1', max: '1.5', value: ai.temperature ?? 0.6 });
    const maxWords = h('input', { class: 'field', type: 'number', min: '20', max: '600', value: ai.maxWords ?? 120 });
    const history = h('input', { class: 'field', type: 'number', min: '0', max: '40', value: ai.historyTurns ?? 12 });
    const delay = h('input', { class: 'field', type: 'number', min: '0', max: '5000', step: '100', value: ai.typingDelayMs ?? 500 });
    const persona = h('textarea', { class: 'field', style: { minHeight: '170px' } });
    persona.value = ai.persona || '';
    const knowledge = h('textarea', { class: 'field', style: { minHeight: '120px' } });
    knowledge.value = ai.knowledge || '';

    const greet = h('textarea', { class: 'field', style: { minHeight: '80px' } });
    greet.value = (b.templates && b.templates.greeting) || '';
    const help = h('textarea', { class: 'field', style: { minHeight: '110px' } });
    help.value = (b.templates && b.templates.help) || '';
    const unknown = h('textarea', { class: 'field', style: { minHeight: '90px' } });
    unknown.value = (b.templates && b.templates.unknown) || '';
    const forward = h('textarea', { class: 'field', style: { minHeight: '90px' } });
    forward.value = (b.templates && b.templates.forward) || '';

    const saveBot = async (ev) => {
      const button = ev && ev.currentTarget;
      if (button) button.disabled = true;
      try {
        const payload = {
          enabled: enabled.checked,
          allow: allow.value.split(/[\s,;]+/).map((s) => s.trim()).filter(Boolean),
          ai: {
            mode: mode.value,
            model: modelInput.value.trim(),
            temperature: +temp.value,
            maxWords: +maxWords.value,
            historyTurns: +history.value,
            typingDelayMs: +delay.value,
            name: aiName.value.trim(),
            persona: persona.value,
            knowledge: knowledge.value,
          },
          templates: { greeting: greet.value, help: help.value, unknown: unknown.value, forward: forward.value },
        };
        await api('/api/notify/bot', { method: 'POST', body: payload });
        toast(t('Pengaturan bot disimpan.'));
        await load();
      } catch (e) { fail(e); } finally { if (button) button.disabled = false; }
    };
    // One button node can only live in one parent at a time; create a fresh
    // button for every section so each one stays visible.
    const makeSave = () => btn(t('Simpan pengaturan bot'), { kind: 'primary', icon: 'check', onclick: saveBot });
    const reset = btn(t('Kembalikan template bawaan'), { icon: 'refresh', onclick: () => {
      const d = config.botDefaults || {};
      greet.value = d.greeting || ''; help.value = d.help || ''; unknown.value = d.unknown || ''; forward.value = d.forward || '';
      toast(t('Template dikembalikan ke bawaan (belum disimpan).'));
    } });

    // ---------- Interactive test chat ----------
    let testMsgs = Array.isArray(config.botTestChat) ? config.botTestChat.slice() : [];
    const botLabel = aiName.value.trim() || t('Asisten');
    const testStream = chatStream(testMsgs, botLabel, t('Belum ada percakapan uji. Tulis pesan untuk mencoba asisten.'));
    const testInput = h('textarea', { class: 'field', style: { minHeight: '54px' }, placeholder: t('Tulis pesan uji… (Enter untuk kirim)') });
    const testSend = btn(t('Kirim'), { kind: 'primary', icon: 'play', onclick: null });
    let testBusy = false;
    const sendTest = async () => {
      const text = testInput.value.trim();
      if (!text || testBusy) return;
      testBusy = true;
      testSend.disabled = true;
      testInput.value = '';
      testMsgs.push({ ts: Math.floor(Date.now() / 1000), role: 'user', name: t('Kamu (uji)'), text });
      testStream.draw(testMsgs, true);
      try {
        const res = await api('/api/notify/bot/chat', { method: 'POST', body: { text } });
        testMsgs.push({ ts: Math.floor(Date.now() / 1000), role: 'assistant', name: botLabel, text: res.reply, source: res.source, model: res.model });
        if (res.aiError) toast(res.aiError, 'error');
      } catch (e) {
        fail(e);
        testMsgs.push({ ts: Math.floor(Date.now() / 1000), role: 'assistant', name: botLabel, text: t('(gagal: ') + e.message + ')' });
      } finally {
        testBusy = false;
        testSend.disabled = false;
        testStream.draw(testMsgs, false);
      }
    };
    testSend.onclick = sendTest;
    testInput.onkeydown = (ev) => {
      if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); sendTest(); }
    };
    const testReset = btn(t('Reset uji coba'), { icon: 'trash', onclick: async () => {
      try {
        await api('/api/notify/bot/chat/clear', { method: 'POST', body: { chat: '__test__' } });
        testMsgs = [];
        testStream.draw(testMsgs, false);
      } catch (e) { fail(e); }
    } });

    // ---------- Conversation history (sender & receiver) ----------
    const threadsCard = h('div', { class: 'card stack', style: { gap: '14px' } });
    const drawThreads = () => {
      clear(threadsCard);
      const clearAll = btn(t('Kosongkan semua riwayat'), { icon: 'trash', onclick: async () => {
        if (!await confirmDialog({ title: t('Kosongkan semua riwayat percakapan bot?'), text: t('Semua pesan tersimpan akan dihapus.'), ok: t('Kosongkan'), danger: true })) return;
        try {
          await api('/api/notify/bot/chat/clear', { method: 'POST', body: { chat: '*' } });
          threads = [];
          selectedChat = null;
          drawThreads();
          toast(t('Riwayat percakapan dikosongkan.'));
        } catch (e) { fail(e); }
      } });
      threadsCard.append(
        h('div', { class: 'cardhead' },
          h('h2', null, t('Riwayat percakapan')),
          h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('{n} percakapan tersimpan', { n: threads.length })),
          clearAll),
        !threads.length
          ? empty(t('Belum ada riwayat percakapan'), t('Pesan masuk dan balasan bot dari nomor yang diizinkan akan tersimpan dan tampil di sini.'))
          : h('div', { class: 'grid g2', style: { alignItems: 'start' } },
            h('div', { class: 'stack', style: { gap: '8px', maxHeight: '440px', overflowY: 'auto' } },
              threads.map((th) => {
                const active = selectedChat === th.chat;
                return h('button', {
                  type: 'button',
                  class: 'btn sm',
                  style: { justifyContent: 'flex-start', textAlign: 'left', width: '100%', borderColor: active ? 'var(--accent)' : undefined },
                  onclick: () => { selectedChat = th.chat; drawThreads(); },
                },
                h('div', { style: { display: 'flex', flexDirection: 'column', gap: '2px', minWidth: 0 } },
                  h('b', null, th.name || '+' + th.chat),
                  h('span', { class: 'faint', style: { fontSize: '11.5px' } }, '+' + th.chat, ' · ', t('{n} pesan', { n: th.count }), ' · ', ago(th.lastTs * 1000))));
              })),
            (() => {
              const th = threads.find((x) => x.chat === selectedChat) || threads[0];
              if (!th) return h('div');
              selectedChat = th.chat;
              const stream = chatStream(th.messages, botLabel, t('Belum ada pesan.'));
              const clearOne = btn(t('Kosongkan chat ini'), { icon: 'trash', sm: true, onclick: async () => {
                try {
                  await api('/api/notify/bot/chat/clear', { method: 'POST', body: { chat: th.chat } });
                  await loadThreads();
                } catch (e) { fail(e); }
              } });
              return h('div', { class: 'stack', style: { gap: '10px', minWidth: 0 } },
                h('div', { class: 'row wrap', style: { gap: '8px', alignItems: 'center' } },
                  h('b', null, th.name || '+' + th.chat),
                  h('span', { class: 'mono muted', style: { fontSize: '12px' } }, '+' + th.chat),
                  h('span', { class: 'grow' }),
                  clearOne),
                stream.box);
            })()));
    };
    const loadThreads = async () => {
      try {
        const d = await api('/api/notify/bot/chats');
        threads = d.threads || [];
      } catch (e) { threads = []; }
      drawThreads();
    };

    const logRows = (config.botLog || []).map((l) => h('tr', null,
      h('td', { class: 'nowrap muted' }, unixTime(l.ts)),
      h('td', { class: 'mono' }, l.chat, l.name && h('div', { class: 'faint', style: { fontSize: '11.5px' } }, l.name)),
      h('td', null, h('div', null, clip(l.in, 120)), l.out && h('div', { class: 'muted', style: { fontSize: '12px', marginTop: '2px' } }, '→ ' + clip(l.out, 180))),
      h('td', { class: 'nowrap' }, h('span', { class: 'badge ' + (l.ok ? 'ok' : 'bad') }, l.ok ? t('terkirim') : t('gagal')),
        l.source && h('div', { class: 'faint', style: { fontSize: '11.5px' } }, [l.source, l.model].filter(Boolean).join(' · ')),
        l.error && h('div', { class: 'faint', style: { fontSize: '11.5px', color: 'var(--bad)' } }, clip(l.error, 100)))));

    clear(wrap,
      section(t('Asisten WhatsApp'), t('Bot membalas chat pribadi ke nomor di daftar izin. Nomor privasi WhatsApp (@lid) otomatis dipetakan ke nomor telepon aslinya sebelum dicek.'),
        h('label', { class: 'check' }, enabled, t('Aktifkan bot asisten')),
        h('label', { class: 'lbl' }, t('Nomor yang diizinkan'), allow, h('span', { class: 'hint' }, t('Pisahkan dengan koma atau baris baru. Kosongkan berarti bot tidak membalas siapa pun.'))),
        h('div', { class: 'form cols' },
          h('label', { class: 'lbl' }, t('Mode jawaban'), mode),
          h('label', { class: 'lbl' }, t('Nama asisten'), aiName)),
        h('div', { class: 'notice info' },
          h('b', null, t('Kendali terminal tetap eksplisit: ')),
          t('pesan berawalan '), h('b', null, '!'), t(' dikirim langsung ke terminal: '),
          h('b', null, '!all'), t(' daftar sesi, '), h('b', null, '!s 2'), t(' pilih sesi nomor 2, '),
          h('b', null, '!"pesan"'), t(' kirim ke sesi aktif, '),
          h('b', null, '!c "pesan"'), t(' buat sesi Claude baru + langsung jalan, '),
          h('b', null, '!b "perintah"'), t(' buat sesi bash baru + langsung jalan, '),
          h('b', null, '!close 2'), t(' tutup sesi nomor 2. Aturannya sama dengan AI Assistant; selengkapnya di Dokumentasi → Terminal lewat WhatsApp. Selain itu semua pesan dijawab natural oleh asisten.')),
        h('div', null, makeSave())),

      section(t('Model AI & percakapan'), t('Asisten memakai AI Router (OmniRoute) dengan API key yang sama seperti Claude Code. Kosongkan model untuk mengikuti model router aktif.'),
        h('label', { class: 'lbl' }, t('Model AI'), modelInput, modelList,
          h('span', { class: 'hint' }, t('Ketik untuk mencari, atau pilih dari daftar model yang aktif di router.'))),
        h('div', { class: 'form cols' },
          h('label', { class: 'lbl' }, t('Temperature (0.1–1.5)'), temp),
          h('label', { class: 'lbl' }, t('Maks. kata per balasan'), maxWords),
          h('label', { class: 'lbl' }, t('Ingat N pesan terakhir'), history),
          h('label', { class: 'lbl' }, t('Jeda mengetik (ms)'), delay)),
        h('p', { class: 'muted', style: { margin: 0, fontSize: '12.5px' } },
          t('Jeda mengetik menampilkan indikator "sedang mengetik" dan menunda balasan sebentar agar terasa natural (0 = mati). Siaran data VPS terkini otomatis disertakan ke model.')),
        h('div', null, makeSave())),

      section(t('Kepribadian & pengetahuan'), t('Atur gaya bahasa dan informasi khusus yang selalu diketahui asisten. Perubahan berlaku setelah disimpan.'),
        h('label', { class: 'lbl' }, t('Kepribadian / instruksi sistem'), persona,
          h('span', { class: 'hint' }, t('Gaya bicara, bahasa, panjang jawaban, aturan khusus. Data VPS terkini ditambahkan otomatis oleh sistem.'))),
        h('label', { class: 'lbl' }, t('Pengetahuan tambahan'), knowledge,
          h('span', { class: 'hint' }, t('Misalnya nama pemilik, proyek penting, kontak, aturan operasional, atau FAQ yang perlu dijawab asisten.'))),
        h('div', null, makeSave())),

      section(t('Uji coba percakapan'), t('Coba langsung dari dashboard tanpa mengirim WhatsApp. Percakapan uji ikut memakai riwayat dan konfigurasi yang sudah disimpan.'),
        testStream.box,
        h('div', { class: 'row', style: { gap: '8px', alignItems: 'flex-end' } }, h('div', { class: 'grow' }, testInput), testSend, testReset)),

      threadsCard,

      h('details', { class: 'card stack', style: { gap: '12px' } },
        h('summary', { style: { cursor: 'pointer', fontWeight: 600 } }, t('Template cadangan & perintah (dipakai saat mode template/hibrida atau bila AI gagal)')),
        h('div'),
        h('label', { class: 'lbl' }, t('Sapaan'), greet),
        h('label', { class: 'lbl' }, t('Menu / bantuan'), help),
        h('label', { class: 'lbl' }, t('Tidak dipahami'), unknown),
        h('label', { class: 'lbl' }, t('Konfirmasi pesan diteruskan ke terminal'), forward),
        h('div', { class: 'row wrap' }, reset, makeSave())),

      h('div', { class: 'card flat' },
        h('div', { class: 'cardhead' }, h('h2', null, t('Log aktivitas bot')), h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('{n} aktivitas terakhir', { n: (config.botLog || []).length }))),
        (config.botLog || []).length
          ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
            h('thead', null, h('tr', null, h('th', null, t('Waktu')), h('th', null, t('Nomor')), h('th', null, t('Pesan')), h('th', null, t('Status')))),
            h('tbody', null, logRows)))
          : empty(t('Belum ada chat masuk'), t('Chat dari nomor yang diizinkan akan tercatat di sini.'))));
    drawThreads();
    loadThreads();
  };

  const load = async () => {
    try { config = await api('/api/notify/config'); draw(); } catch (e) { clear(wrap, h('p', { class: 'bad' }, e.message)); }
  };
  clear(wrap, loading());
  load();
}

// ============================================================================
// Pengaturan
// ============================================================================

function pengaturan(el, ctx, admin) {
  if (!admin) { el.append(empty(t('Hanya admin'), t('Pengaturan notifikasi hanya untuk admin.'))); return; }
  let config = null;
  const wrap = h('div', { class: 'stack', style: { gap: '20px' } });
  el.append(wrap);
  const load = async () => {
    try { config = await api('/api/notify/config'); draw(); } catch (e) { clear(wrap, h('p', { class: 'bad' }, e.message)); }
  };
  const draw = () => {
    const s = config.settings;
    const enabled = h('input', { type: 'checkbox', checked: s.enabled });
    const tz = h('select', { class: 'field' }, (config.timezones || []).map((z) => h('option', { value: z }, z)));
    tz.value = s.timezone;
    const qOn = h('input', { type: 'checkbox', checked: s.quietEnabled });
    const qStart = h('input', { class: 'field', type: 'time', value: s.quietStart });
    const qEnd = h('input', { class: 'field', type: 'time', value: s.quietEnd });
    const disk = h('input', { class: 'field', type: 'number', min: 50, max: 99, value: s.diskPercent });
    const mem = h('input', { class: 'field', type: 'number', min: 50, max: 99, value: s.memPercent });
    const repeat = h('input', { class: 'field', type: 'number', min: 1, max: 168, value: s.alertRepeatHours });
    const save = btn(t('Simpan pengaturan'), { kind: 'primary', icon: 'check', onclick: async () => {
      save.disabled = true;
      try {
        await api('/api/notify/settings', { method: 'POST', body: {
          enabled: enabled.checked, quietEnabled: qOn.checked, quietStart: qStart.value, quietEnd: qEnd.value,
          timezone: tz.value, diskPercent: +disk.value, memPercent: +mem.value, alertRepeatHours: +repeat.value,
        } });
        toast(t('Pengaturan disimpan.'));
        await load();
      } catch (e) { fail(e); } finally { save.disabled = false; }
    } });
    const refresh = btn(t('Periksa & kirim antrean sekarang'), { icon: 'refresh', onclick: async () => {
      refresh.disabled = true;
      try { await api('/api/notify/refresh', { method: 'POST', body: {} }); toast(t('Pemeriksaan selesai.')); await load(); }
      catch (e) { fail(e); } finally { refresh.disabled = false; }
    } });
    const liveCard = h('div', { class: 'card stack', style: { gap: '12px' } },
      h('h2', null, t('Sumber data')),
      h('p', { class: 'muted', style: { margin: 0 } }, t('Kegiatan diambil dari agent (container Docker, backup, progres) dan hostwatch (sesi terminal & Claude Code). Semua kegiatan tetap dicatat di tab Kegiatan walau notifikasi dimatikan.')));
    api('/api/notify/status').then((st) => {
      const l = st.live || {};
      clear(liveCard,
        h('h2', null, t('Sumber data')),
        h('div', { class: 'row wrap', style: { gap: '8px' } },
          h('span', { class: 'badge ' + (l.agentOK ? 'ok' : 'bad') }, h('span', { class: 'dot ' + (l.agentOK ? 'ok' : 'bad') }), t('Agent') + (l.agentOK ? ': aktif' : ': tidak terjangkau')),
          h('span', { class: 'badge ' + (l.hostOK ? 'ok' : 'warn') }, h('span', { class: 'dot ' + (l.hostOK ? 'ok' : 'warn') }), t('Hostwatch') + (l.hostOK ? ': aktif' : ': belum berjalan')),
          h('span', { class: 'badge' }, t('Diperbarui {x}', { x: l.updated ? since(l.updated) : '–' }))),
        l.lastError && h('div', { class: 'notice bad' }, l.lastError),
        h('p', { class: 'muted', style: { margin: 0 } }, t('Kegiatan diambil dari agent (container Docker, backup, progres) dan hostwatch (sesi terminal & Claude Code). Semua kegiatan tetap dicatat di tab Kegiatan walau notifikasi dimatikan.')),
        h('div', { class: 'row wrap' }, refresh));
    }).catch(() => {});
    clear(wrap,
      section(t('Pengiriman'), t('Saklar utama menentukan apakah kejadian baru dikirim ke WhatsApp. Template & penerima diatur di tab masing-masing.'),
        h('label', { class: 'check' }, enabled, t('Aktifkan pengiriman notifikasi WhatsApp')),
        h('div', { class: 'form cols' },
          h('label', { class: 'lbl' }, t('Zona waktu pesan'), tz),
          h('div', null)),
        h('label', { class: 'check' }, qOn, t('Aktifkan jam tenang')),
        h('div', { class: 'form cols' },
          h('label', { class: 'lbl' }, t('Jam tenang mulai'), qStart),
          h('label', { class: 'lbl' }, t('Jam tenang selesai'), qEnd)),
        h('p', { class: 'muted', style: { margin: 0, fontSize: '12.5px' } }, t('Pesan yang muncul saat jam tenang ditunda dan dikirim setelah jam tenang selesai.')),
        h('div', null, save)),
      section(t('Peringatan sumber daya'), t('Batas peringatan disk dan memori. Peringatan yang sama diulang paling cepat setelah interval yang dipilih.'),
        h('div', { class: 'form cols' },
          h('label', { class: 'lbl' }, t('Batas disk (%)'), disk),
          h('label', { class: 'lbl' }, t('Batas memori (%)'), mem),
          h('label', { class: 'lbl' }, t('Ulangi peringatan tiap (jam)'), repeat)),
        h('div', null, save)),
      liveCard);
  };
  clear(wrap, loading());
  load();
}

void trackOverlay;
