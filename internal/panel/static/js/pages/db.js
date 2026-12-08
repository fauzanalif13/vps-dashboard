import { h, clear, icon, btn, iconBtn, act, download, bytes, empty, loading, toast, fail, seg, can, confirmDialog } from '../ui.js';

export default function databases(el, ctx) {
  const q = ctx.route.query;
  const admin = can(ctx.user, 'admin');
  const st = { server: q.get('server') || '', db: q.get('db') || '', table: q.get('table') || '', tab: q.get('tab') || 'tables' };
  const setURL = () => {
    const p = new URLSearchParams();
    for (const k of ['server', 'db', 'table', 'tab']) if (st[k]) p.set(k, st[k]);
    history.replaceState(null, '', '#/db' + (p.toString() ? '?' + p : ''));
  };
  const head = h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'Data', h('em', null, 'base.')));
  const servers = h('div', { class: 'chips' });
  head.append(servers);
  const body = h('div', { class: 'stack', style: { gap: '20px' } });
  el.append(head, body);
  let serverList = [];

  async function start() {
    clear(body, loading());
    try { serverList = await act('db.servers'); } catch (e) { clear(body, h('p', { class: 'bad' }, e.message)); return; }
    const usable = serverList.filter((s) => s.enabled);
    if (!serverList.length) { clear(body, h('div', { class: 'card' }, empty('Tidak ada server Postgres', 'Dashboard mencari container dengan image postgres. Belum ada yang ditemukan.'))); return; }
    if (!st.server || !usable.find((s) => s.name === st.server)) st.server = usable[0]?.name || '';
    drawServers();
    showServer();
  }

  function drawServers() {
    clear(servers, serverList.map((s) => h('button', { class: 'chip', type: 'button', disabled: !s.enabled, title: s.enabled ? s.image : 'Dinonaktifkan di Pengaturan',
      style: s.name === st.server ? { background: 'var(--accent)', color: 'var(--on-accent)', borderColor: 'var(--accent)' } : (s.enabled ? null : { opacity: 0.5 }),
      onclick: () => { st.server = s.name; st.db = ''; st.table = ''; st.tab = 'tables'; drawServers(); showServer(); } },
    h('span', { class: 'dot ' + (s.state === 'running' ? 'ok' : 'bad') }), s.name)));
  }

  async function showServer() {
    setURL();
    if (!st.server) { clear(body, h('div', { class: 'card' }, empty('Semua server dinonaktifkan', 'Aktifkan di Pengaturan → Database.'))); return; }
    clear(body, loading());
    let r;
    try { r = await act('db.databases', { server: st.server }); } catch (e) { clear(body, h('div', { class: 'card' }, empty('Tidak bisa membuka server', e.message))); return; }
    if (!st.db) st.db = r.server.defaultDb && r.databases.find((d) => d.name === r.server.defaultDb) ? r.server.defaultDb : r.databases[0]?.name || '';
    const total = r.databases.reduce((s, d) => s + d.size, 0);
    const dbCard = h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, 'Database'), h('span', { class: 'muted' }, `${r.server.image} · user ${r.server.user || r.server.defaultUser} · ${bytes(total)}`)),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Nama'), h('th', null, 'Pemilik'), h('th', { class: 'hide-sm' }, 'Encoding'), h('th', { class: 'num' }, 'Koneksi'), h('th', { class: 'num' }, 'Ukuran'), h('th', { class: 'act' }, ''))),
        h('tbody', null, r.databases.map((d) => h('tr', { style: d.name === st.db ? { background: 'var(--accent-soft)' } : null },
          h('td', null, h('button', { class: 'linklike', onclick: () => { st.db = d.name; st.table = ''; showServer(); } }, h('span', { class: 'ficon dir' }, icon('db', 15)), d.name)),
          h('td', { class: 'muted' }, d.owner), h('td', { class: 'muted hide-sm' }, d.encoding), h('td', { class: 'num' }, d.connections), h('td', { class: 'num' }, bytes(d.size)),
          h('td', { class: 'act' }, admin && iconBtn('download', 'Dump (.sql.gz)', () => dump(d.name), { sm: true }))))))));
    const detail = h('div');
    clear(body, dbCard, detail);
    if (st.db) showDB(detail);
  }

  function dump(db) {
    toast('Membuat dump ' + db + '… unduhan dimulai sebentar lagi.');
    download('db.dump', { server: st.server, db });
  }

  function showDB(el) {
    setURL();
    const inner = h('div');
    clear(el, h('div', { class: 'row wrap', style: { marginBottom: '14px' } }, h('h2', { class: 'h2 grow' }, st.db),
      seg([['tables', 'Tabel'], ['query', 'Query SQL']], st.tab, (t) => { st.tab = t; st.table = ''; showDB(el); })), inner);
    if (st.tab === 'query') return queryView(inner);
    if (st.table) return rowsView(inner);
    tablesView(inner);
  }

  async function tablesView(el) {
    clear(el, loading());
    let list;
    try { list = await act('db.tables', { server: st.server, db: st.db }); } catch (e) { clear(el, h('p', { class: 'bad' }, e.message)); return; }
    let filter = '';
    const tbody = h('tbody');
    const draw = () => clear(tbody, list.filter((t) => !filter || (t.schema + '.' + t.name).toLowerCase().includes(filter)).map((t) => h('tr', null,
      h('td', null, h('button', { class: 'linklike', onclick: () => { st.table = t.schema + '.' + t.name; showDB(el.parentElement); } }, h('span', { class: 'ficon' }, icon('table', 15)), h('span', null, t.schema !== 'public' && h('span', { class: 'muted' }, t.schema + '.'), t.name))),
      h('td', { class: 'muted' }, t.kind), h('td', { class: 'num' }, t.kind.includes('view') && t.kind !== 'materialized view' ? '–' : '±' + t.rows.toLocaleString('id-ID')), h('td', { class: 'num' }, bytes(t.size)))));
    const search = h('input', { class: 'field sm', placeholder: 'Cari tabel…', style: { maxWidth: '240px' }, oninput: () => { filter = search.value.toLowerCase(); draw(); } });
    clear(el, h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h3', null, list.length + ' tabel & view'), h('span', { class: 'spacer' }), search),
      list.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' }, h('thead', null, h('tr', null, h('th', null, 'Nama'), h('th', null, 'Jenis'), h('th', { class: 'num' }, 'Baris (perkiraan)'), h('th', { class: 'num' }, 'Ukuran'))), tbody)) : empty('Belum ada tabel')));
    draw();
  }

  async function rowsView(el) {
    const [schema, ...rest] = st.table.split('.');
    const table = rest.join('.');
    let offset = 0;
    const limit = 50;
    const box = h('div');
    const pager = h('div', { class: 'row' });
    clear(el, h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, iconBtn('up', 'Kembali ke daftar tabel', () => { st.table = ''; showDB(el.parentElement); }, { sm: true }),
        h('h3', { class: 'grow mono' }, schema + '.' + table), pager),
      box));
    const load = async () => {
      clear(box, loading());
      try {
        const r = await act('db.rows', { server: st.server, db: st.db, schema, table, limit, offset });
        clear(pager, h('span', { class: 'muted' }, `${(offset + 1).toLocaleString('id-ID')}–${(offset + r.rows.length).toLocaleString('id-ID')}${r.total >= 0 ? ' dari ' + (r.total > 1000000 ? '>1.000.000' : r.total.toLocaleString('id-ID')) : ''}`),
          iconBtn('up', 'Sebelumnya', () => { offset = Math.max(0, offset - limit); load(); }, { sm: true, disabled: offset === 0 }),
          iconBtn('down', 'Berikutnya', () => { offset += limit; load(); }, { sm: true, disabled: !r.more }));
        clear(box, dataTable(r.columns, r.rows));
      } catch (e) { clear(box, h('p', { class: 'bad', style: { padding: '0 24px' } }, e.message)); }
    };
    load();
  }

  function queryView(el) {
    const key = 'vd.sql.' + st.server + '.' + st.db;
    const area = h('textarea', { class: 'field code', rows: 8, spellcheck: 'false', placeholder: 'SELECT * FROM nama_tabel LIMIT 100;', value: localStorage.getItem(key) || '' });
    const write = h('input', { type: 'checkbox' });
    const out = h('div');
    const runBtn = btn('Jalankan', { kind: 'primary', icon: 'play', onclick: () => run() });
    area.addEventListener('keydown', (e) => { if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') { e.preventDefault(); run(); } });
    const run = async () => {
      const sql = area.value.trim();
      if (!sql) return;
      localStorage.setItem(key, area.value);
      if (write.checked && !(await confirmDialog({ title: 'Jalankan query tulis?', text: 'Query ini boleh mengubah atau menghapus data di ' + st.db + '. Tercatat di log aktivitas. Pastikan sudah ada backup.', ok: 'Jalankan', danger: true }))) return;
      runBtn.disabled = true;
      clear(out, loading());
      try {
        const r = await act('db.query', { server: st.server, db: st.db, sql, write: write.checked });
        const meta = h('p', { class: 'muted', style: { margin: '0 0 10px' } }, `${r.ms} ms`, r.rows ? ` · ${r.rows.length} baris${r.more ? ' (dipotong di batas pengaturan)' : ''}` : '', r.truncated ? ' · output terpotong' : '');
        clear(out, h('div', { class: 'card flat', style: { padding: '16px 0 0' } }, h('div', { style: { padding: '0 24px' } }, meta),
          r.columns ? dataTable(r.columns, r.rows) : h('pre', { class: 'logs', style: { margin: '0 16px 16px' } }, r.text || '(tidak ada output)')));
      } catch (e) { clear(out, h('div', { class: 'notice bad' }, e.message)); } finally { runBtn.disabled = false; }
    };
    clear(el, h('div', { class: 'card stack' },
      area,
      h('div', { class: 'row wrap' }, runBtn, h('span', { class: 'hint' }, 'Ctrl+Enter untuk menjalankan.'), h('span', { class: 'spacer' }),
        admin ? h('label', { class: 'check', title: 'Tanpa ini, query berjalan dalam transaksi baca-saja' }, write, 'Izinkan mengubah data') : h('span', { class: 'badge' }, icon('lock', 12), 'baca-saja'))),
    h('div', { style: { height: '20px' } }), out);
    area.focus();
  }

  start();
}

function dataTable(cols, rows) {
  if (!rows.length) return empty('Tidak ada baris');
  return h('div', { class: 'tablewrap', style: { maxHeight: '65vh', overflow: 'auto' } }, h('table', { class: 't data' },
    h('thead', null, h('tr', null, cols.map((c) => h('th', { style: { textTransform: 'none', letterSpacing: '0', fontSize: '12px', fontFamily: 'var(--mono)' } }, c)))),
    h('tbody', null, rows.map((r) => h('tr', null, r.map((v) => h('td', { class: v === '∅' ? 'null' : '', title: v.length > 60 ? v.slice(0, 2000) : null }, v === '∅' ? 'NULL' : v)))))));
}
