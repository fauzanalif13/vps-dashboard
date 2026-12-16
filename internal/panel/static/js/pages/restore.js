import { h, clear, btn, iconBtn, act, poll, bytes, unixTime, empty, toast, fail, modal, confirmDialog } from '../ui.js';
import { t, tr, titleParts } from '../i18n.js';

const errLine = () => h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
const showErr = (el, msg) => { el.textContent = msg; el.hidden = !msg; };
const fileKind = (name) => {
  const n = name.toLowerCase();
  if (n.endsWith('.sql.gz')) return 'postgres';
  if (n.endsWith('.tar.gz') || n.endsWith('.tgz') || n.endsWith('.tar')) return 'files';
  return 'other';
};

export default function restore(el, ctx) {
  const [a, b] = titleParts(t('Pulihkan |data.'));
  const head = h('div', { class: 'head' }, h('h1', { class: 'display md' }, a, h('em', null, b)));
  const info = h('div', { class: 'chips' });
  head.append(info);
  const stateCard = h('div', { class: 'card flat', style: { marginBottom: '20px' } });
  const filesCard = h('div', { class: 'card flat', dataset: { tour: 'restore-files' } });
  const uploadsCard = h('div', { class: 'card flat', style: { marginTop: '20px' } });
  el.append(head, stateCard, filesCard, uploadsCard);
  let data = null;
  let uploads = [];
  let anyRestore = false;
  let wasRunning = false;
  let rootsP = null;
  const rootsList = () => (rootsP ||= act('files.roots').then((r) => r.roots).catch((e) => { rootsP = null; throw e; }));

  const load = async () => {
    try {
      const [d, u] = await Promise.all([act('backups.list'), act('backups.uploads').catch(() => ({ uploads: [] }))]);
      data = d;
      uploads = (u && u.uploads) || [];
    } catch (e) { clear(filesCard, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    const rst = data.restore || {};
    if (wasRunning && !rst.running) {
      if (rst.lastOk) toast(t('Pemulihan selesai: {detail}', { detail: rst.lastDetail || '' }));
      else toast(t('Pemulihan gagal: {err}', { err: rst.lastError || '' }), true);
    }
    wasRunning = !!rst.running;
    anyRestore = wasRunning;
    draw();
  };

  function drawState() {
    const rst = (data && data.restore) || {};
    if (!rst.running && !rst.lastEnd) { stateCard.hidden = true; clear(stateCard); return; }
    stateCard.hidden = false;
    if (rst.running) {
      clear(stateCard,
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Pemulihan berjalan')), h('span', { class: 'muted' }, unixTime(rst.lastStart))),
        h('div', { style: { padding: '0 24px 20px', display: 'flex', gap: '12px', alignItems: 'center', flexWrap: 'wrap' } },
          h('span', { class: 'spinner', style: { width: '16px', height: '16px' } }),
          h('span', null, t('Memulihkan {file}…', { file: rst.lastFile || '' })),
          h('span', { class: 'badge' }, rst.lastKind || '')));
      return;
    }
    clear(stateCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Pemulihan terakhir')), h('span', { class: 'dot ' + (rst.lastOk ? 'ok' : 'bad') }), h('span', { class: 'muted' }, unixTime(rst.lastEnd))),
      h('div', { style: { padding: '0 24px 20px' } },
        h('div', { class: 'mono' }, rst.lastFile || ''),
        rst.lastOk ? h('p', { class: 'muted', style: { margin: '6px 0 0' } }, rst.lastDetail || '') : h('p', { class: 'bad', style: { margin: '6px 0 0', fontWeight: 700 } }, rst.lastError || '')));
  }

  function draw() {
    const rst = data.restore || {};
    clear(info, h('span', { class: 'chip mono' }, data.dir), h('span', { class: 'chip' }, t('{n} file · {size}', { n: data.files.length, size: bytes(data.files.reduce((s, f) => s + f.size, 0)) })));
    drawState();
    const names = Object.fromEntries(data.jobs.map((j) => [j.id, j.name]));
    clear(filesCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('File backup')), h('span', { class: 'muted' }, t('{n} file · {size}', { n: data.files.length, size: bytes(data.files.reduce((s, f) => s + f.size, 0)) }))),
      data.error && h('div', { class: 'notice bad', style: { margin: '0 24px 16px' } }, data.error),
      data.files.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('File')), h('th', null, t('Jenis')), h('th', null, t('Jadwal')), h('th', null, t('Waktu')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.files.map((f) => h('tr', null,
          h('td', { class: 'mono' }, f.name),
          h('td', null, h('span', { class: 'badge' }, fileKind(f.name) === 'postgres' ? 'Postgres' : fileKind(f.name) === 'files' ? t('Arsip') : t('Lainnya'))),
          h('td', null, names[f.job] || h('span', { class: 'faint' }, t('{job} (dihapus)', { job: f.job }))),
          h('td', { class: 'nowrap muted' }, unixTime(f.mtime)),
          h('td', { class: 'num' }, bytes(f.size)),
          h('td', { class: 'act' }, btn(t('Pulihkan'), { sm: true, icon: 'restore', disabled: rst.running, onclick: () => openRestore(f) }))))))) : empty(t('Belum ada file backup'), t('Buat backup di menu Backup terlebih dahulu.')),
      h('p', { class: 'hint', style: { padding: '0 24px 18px' } }, t('Pemulihan database menggantikan seluruh isi database tujuan. Pemulihan folder menimpa file dengan nama yang sama; file lain tidak dihapus. Hentikan container yang memakai Docker volume sebelum memulihkan volume.')));
    clear(uploadsCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Upload file backup')), btn(t('Upload backup'), { kind: 'primary', icon: 'upload', sm: true, onclick: pickUpload })),
      uploads.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('File')), h('th', null, t('Jenis')), h('th', null, t('Waktu')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'act' }, ''))),
        h('tbody', null, uploads.map((u) => h('tr', null,
          h('td', { class: 'mono' }, u.name),
          h('td', null, h('span', { class: 'badge' }, fileKind(u.name) === 'postgres' ? 'Postgres' : fileKind(u.name) === 'files' ? t('Arsip') : t('Lainnya'))),
          h('td', { class: 'nowrap muted' }, unixTime(u.mtime)),
          h('td', { class: 'num' }, bytes(u.size)),
          h('td', { class: 'act' },
            btn(t('Pulihkan'), { sm: true, icon: 'restore', disabled: rst.running, onclick: () => openRestore({ name: u.name, upload: u.id }) }),
            iconBtn('trash', t('Hapus'), async () => {
              if (!(await confirmDialog({ title: t('Hapus file upload?'), text: t('{name} akan dihapus dari daftar upload.', { name: u.name }), ok: t('Hapus'), danger: true }))) return;
              try { await act('backups.upload.delete', { upload: u.id }); toast(t('Dihapus.')); load(); } catch (e) { fail(e); }
            }, { sm: true }))))))) : empty(t('Tidak ada file upload'), t('Upload hasil backup dari perangkat untuk dipulihkan.')),
      h('p', { class: 'hint', style: { padding: '0 24px 18px' } }, t('Hanya file backup yang dibuat oleh dashboard VPS ini (bertanda tangan HMAC) yang diterima. File upload bersifat sementara dan otomatis dihapus setelah pemulihan berhasil atau setelah 24 jam.')));
  }

  function pickUpload() {
    const input = h('input', { type: 'file', hidden: true, onchange: () => { const f = input.files[0]; input.remove(); if (f) uploadFile(f); } });
    document.body.appendChild(input);
    input.click();
  }

  function uploadFile(file) {
    const barFill = h('i');
    const bar = h('div', { class: 'bar' }, barFill);
    const pctEl = h('b', { class: 'mono' }, '0%');
    const status = h('p', { class: 'muted', style: { margin: 0 } }, t('Mengunggah…'));
    const err = errLine();
    const m = modal({
      title: t('Upload backup'), size: 'mid',
      body: h('div', { class: 'form' },
        h('div', { class: 'mono', style: { fontWeight: 700, wordBreak: 'break-all' } }, file.name),
        h('span', { class: 'muted' }, bytes(file.size)),
        bar,
        h('div', { style: { display: 'flex', justifyContent: 'space-between' } }, pctEl),
        status, err,
        h('p', { class: 'hint', style: { margin: 0 } }, t('Hanya file backup yang dibuat oleh dashboard VPS ini (bertanda tangan HMAC) yang diterima.'))),
      actions: [(close) => btn(t('Tutup'), { onclick: close })],
    });
    const x = new XMLHttpRequest();
    x.open('POST', '/api/a/backups.upload?p=' + encodeURIComponent(JSON.stringify({ name: file.name })));
    x.setRequestHeader('X-Requested-With', 'vpsdash');
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => {
      if (!e.lengthComputable) return;
      const p = e.loaded / e.total;
      barFill.style.width = (p * 100).toFixed(1) + '%';
      pctEl.textContent = (p * 100).toFixed(1) + '%';
    };
    x.onload = async () => {
      let parsed = null;
      try { parsed = JSON.parse(x.responseText); } catch { /* ignore */ }
      if (x.status >= 200 && x.status < 300 && parsed && parsed.data) {
        barFill.style.width = '100%';
        pctEl.textContent = '100%';
        status.textContent = t('Upload selesai. Tanda tangan backup sah.');
        toast(t('Upload selesai. Tanda tangan backup sah.'));
        const res = parsed.data;
        setTimeout(async () => {
          m.close();
          await load();
          openRestore({ name: res.name, upload: res.id }, res);
        }, 300);
        return;
      }
      status.hidden = true;
      err.textContent = tr((parsed && parsed.error) || t('Upload gagal ({status})', { status: x.status }));
      err.hidden = false;
    };
    x.onerror = () => {
      status.hidden = true;
      err.textContent = t('Koneksi terputus');
      err.hidden = false;
    };
    x.send(file);
  }

  async function openRestore(file, preloaded) {
    const src = file.upload ? { upload: file.upload } : { file: file.name };
    let info = preloaded;
    if (!info) {
      try { info = await act('backups.inspect', src); } catch (e) { fail(e); return; }
    }
    if (info.kind === 'postgres') return postgresModal(file, src);
    if (info.kind === 'full') return fullModal(file, info, src);
    return filesModal(file, info, src);
  }

  function postgresModal(file, src) {
    const server = h('select', { class: 'field' });
    const db = h('input', { class: 'field mono', list: 'restore-db-list', placeholder: t('nama database'), autocomplete: 'off', spellcheck: 'false' });
    const dl = h('datalist', { id: 'restore-db-list' });
    const err = errLine();
    const loadDBs = async () => {
      clear(dl);
      try {
        const r = await act('db.databases', { server: server.value });
        clear(dl, r.databases.filter((d) => d.name !== 'postgres' && !d.name.startsWith('template')).map((d) => h('option', { value: d.name })));
      } catch (e) { showErr(err, e.message); }
    };
    server.onchange = () => { showErr(err, ''); loadDBs(); };
    act('db.servers').then((list) => {
      const ok = (list || []).filter((s) => s.enabled);
      clear(server, ok.map((s) => h('option', { value: s.name }, `${s.name} (${s.state})`)));
      if (ok.length) loadDBs();
    }).catch((e) => showErr(err, e.message));
    modal({
      title: t('Pulihkan database'), size: 'mid',
      body: h('div', { class: 'form cols' },
        h('p', { class: 'hint full', style: { margin: 0 } }, t('{file} akan dipulihkan sebagai database Postgres. Isi database tujuan akan diganti seluruhnya (database lama dihapus lalu dibuat ulang). Database sementara dipakai dulu, jadi bila dump rusak database lama tetap aman.', { file: file.name })),
        h('label', { class: 'lbl full' }, t('Server'), server),
        h('label', { class: 'lbl full' }, t('Database tujuan'), db, dl, h('span', { class: 'hint' }, t('Pilih dari daftar atau ketik nama database (akan dibuat bila belum ada).'))),
        err),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Pulihkan'), { kind: 'primary', icon: 'restore', onclick: async () => {
        const srv = server.value, name = db.value.trim();
        if (!srv || !name) return showErr(err, t('Server atau nama database belum dipilih.'));
        const ok = await confirmDialog({ title: t('Pulihkan database {db}?', { db: name }), text: t('Seluruh isi database {db} di server {server} akan diganti dengan isi {file}. Tindakan ini tidak bisa dibatalkan.', { db: name, server: srv, file: file.name }), ok: t('Pulihkan'), danger: true, typeToConfirm: t('PULIHKAN') });
        if (!ok) return;
        try { await act('backups.restore', { ...src, kind: 'postgres', server: srv, database: name }); toast(t('Pemulihan dimulai.')); close(); load(); } catch (e) { showErr(err, e.message); }
      } })],
    });
  }

  async function filesModal(file, info, src) {
    const root = h('select', { class: 'field' });
    const sub = h('input', { class: 'field mono', placeholder: t('Kosongkan untuk folder dasar.'), autocomplete: 'off', spellcheck: 'false' });
    const note = h('span', { class: 'hint' });
    const err = errLine();
    let roots = [];
    try { roots = await rootsList(); } catch (e) { showErr(err, e.message); }
    const job = (data?.jobs || []).find((j) => j.id === file.job && j.kind === 'files');
    clear(root, roots.map((r) => h('option', { value: r.id, selected: job && job.root === r.id }, `${r.name} (${r.path})${r.readOnly ? ' · ' + t('baca-saja') : ''}`)));
    const syncNote = () => {
      const r = roots.find((x) => x.id === root.value);
      const parts = [];
      if (r?.readOnly) parts.push(t('Folder {name} diatur baca-saja; pemulihan tetap diizinkan sebagai admin.', { name: r.name }));
      if (info.top?.length) parts.push(t('Isi arsip: {top}', { top: info.top.join(', ') }));
      note.textContent = parts.join(' ');
    };
    root.onchange = syncNote;
    syncNote();
    modal({
      title: t('Pulihkan folder'), size: 'mid',
      body: h('div', { class: 'form cols' },
        h('p', { class: 'hint full', style: { margin: 0 } }, t('Arsip {file} akan diekstrak ke folder tujuan. File dengan nama yang sama ditimpa.', { file: file.name })),
        h('label', { class: 'lbl full' }, t('Folder dasar'), root),
        h('label', { class: 'lbl full' }, t('Sub-folder tujuan'), sub, h('span', { class: 'hint' }, t('Kosongkan untuk folder dasar.')), note),
        err),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Pulihkan'), { kind: 'primary', icon: 'restore', onclick: async () => {
        const r = roots.find((x) => x.id === root.value);
        if (!r) return showErr(err, t('Folder tujuan belum dipilih.'));
        const rel = sub.value.trim().replace(/^\/+/, '');
        const dest = r.path.replace(/\/+$/, '') + '/' + (rel ? rel.replace(/\/+$/, '') + '/' : '');
        const ok = await confirmDialog({ title: t('Pulihkan folder {name}?', { name: r.name }), text: t('Isi arsip akan diekstrak ke {path} di folder {root}. File dengan nama sama ditimpa; file lain tidak dihapus.', { path: dest, root: r.name }), ok: t('Pulihkan'), danger: true, typeToConfirm: t('PULIHKAN') });
        if (!ok) return;
        try { await act('backups.restore', { ...src, kind: 'files', root: r.id, path: rel }); toast(t('Pemulihan dimulai.')); close(); load(); } catch (e) { showErr(err, e.message); }
      } })],
    });
  }

  async function fullModal(file, info, src) {
    const m = info.manifest || {};
    const err = errLine();
    const [rr, ss] = await Promise.all([rootsList().catch(() => []), act('db.servers').catch(() => [])]);
    const rootById = Object.fromEntries((rr || []).map((r) => [r.id, r]));
    const serverOK = Object.fromEntries((ss || []).filter((s) => s.enabled && s.state === 'running').map((s) => [s.name, s]));
    const dbRows = (m.databases || []).map((d) => {
      const ok = !!serverOK[d.server];
      const cb = h('input', { type: 'checkbox', checked: ok, disabled: !ok });
      return { d, cb, el: h('label', { class: 'check' }, cb, h('span', null, h('span', { class: 'mono' }, `${d.server} / ${d.database}`), !ok && [' ', h('span', { class: 'badge bad' }, t('tidak tersedia'))])) };
    });
    const rootRows = (m.roots || []).map((r) => {
      const cur = rootById[r.id];
      const ok = !!cur;
      const cb = h('input', { type: 'checkbox', checked: ok, disabled: !ok });
      return { r, cb, el: h('label', { class: 'check' }, cb, h('span', null, h('span', { class: 'mono' }, `${r.name} (${cur?.path || r.path})`), !ok && [' ', h('span', { class: 'badge bad' }, t('tidak tersedia'))])) };
    });
    modal({
      title: t('Pulihkan arsip lengkap'), size: 'mid',
      body: h('div', { class: 'form cols' },
        h('p', { class: 'hint full', style: { margin: 0 } }, t('Arsip lengkap dari {time}. Pilih bagian yang akan dipulihkan. Database diganti seluruhnya; file dengan nama sama ditimpa.', { time: unixTime(m.createdAt) })),
        m.serverName && h('p', { class: 'hint full', style: { margin: 0 } }, t('Dibuat di server: {name}', { name: m.serverName })),
        h('div', { class: 'full' }, h('b', null, t('Database')),
          dbRows.length ? h('div', { class: 'form', style: { marginTop: '10px' } }, dbRows.map((x) => x.el)) : h('p', { class: 'muted', style: { margin: '6px 0 0' } }, t('Tidak ada database di arsip ini.'))),
        h('div', { class: 'full' }, h('b', null, t('Folder')),
          rootRows.length ? h('div', { class: 'form', style: { marginTop: '10px' } }, rootRows.map((x) => x.el)) : h('p', { class: 'muted', style: { margin: '6px 0 0' } }, t('Tidak ada folder di arsip ini.'))),
        err),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Pulihkan'), { kind: 'primary', icon: 'restore', onclick: async () => {
        const databases = dbRows.filter((x) => x.cb.checked).map((x) => ({ server: x.d.server, database: x.d.database }));
        const roots = rootRows.filter((x) => x.cb.checked).map((x) => x.r.id);
        if (!databases.length && !roots.length) return showErr(err, t('Pilih minimal satu database atau folder.'));
        const ok = await confirmDialog({ title: t('Pulihkan {file}?', { file: file.name }), text: t('Database: {n}, folder: {m} akan dipulihkan. Isi database tujuan diganti dan file dengan nama sama ditimpa. Tindakan ini tidak bisa dibatalkan.', { n: databases.length, m: roots.length }), ok: t('Pulihkan'), danger: true, typeToConfirm: t('PULIHKAN') });
        if (!ok) return;
        try { await act('backups.restore', { ...src, kind: 'full', databases, roots }); toast(t('Pemulihan dimulai.')); close(); load(); } catch (e) { showErr(err, e.message); }
      } })],
    });
  }

  load();
  return poll(() => (anyRestore ? load() : null), 2500);
}
