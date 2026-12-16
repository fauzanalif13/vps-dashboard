import { h, clear, icon, btn, iconBtn, act, poll, download, bytes, unixTime, empty, toast, fail, modal, confirmDialog, can } from '../ui.js';
import { t, titleParts } from '../i18n.js';

const DAYS = ['Minggu', 'Senin', 'Selasa', 'Rabu', 'Kamis', 'Jumat', 'Sabtu'];
const PEND_KEY = 'vd.backupPending';

function slug(s) {
  return s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 28) || 'backup';
}

function readPending() {
  try {
    const v = JSON.parse(localStorage.getItem(PEND_KEY) || '{}');
    return v && typeof v === 'object' ? v : {};
  } catch { return {}; }
}
function savePending(p) { try { localStorage.setItem(PEND_KEY, JSON.stringify(p)); } catch { /* ignore */ } }
function rememberPending(id, name) { const p = readPending(); p[id] = { name }; savePending(p); }
function forgetPending(id) { const p = readPending(); if (p[id]) { delete p[id]; savePending(p); } }

function schedText(j) {
  if (j.schedule === 'daily') return t('Tiap hari {time}', { time: j.time });
  if (j.schedule === 'weekly') return t('Tiap {day} {time}', { day: t(DAYS[j.weekday]), time: j.time });
  return t('Manual');
}

function kindLabel(k) {
  if (k === 'postgres') return 'Postgres';
  if (k === 'full') return t('Lengkap');
  return t('Folder');
}

function kindSource(j) {
  if (j.kind === 'postgres') return `${j.server} / ${j.database}`;
  if (j.kind === 'full') return t('Semua database + semua folder');
  return `${j.root}:${j.path || '/'}`;
}

export default function backups(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const [bA, bB] = titleParts(t('Back|up.'));
  const head = h('div', { class: 'head' }, h('h1', { class: 'display md' }, bA, h('em', null, bB)));
  const info = h('div', { class: 'chips' });
  head.append(info);
  const progressCard = h('div', { class: 'card flat' });
  const jobsCard = h('div', { class: 'card flat', style: { marginTop: '20px' }, dataset: { tour: 'backups-jobs' } });
  const filesCard = h('div', { class: 'card flat', style: { marginTop: '20px' } });
  el.append(head, progressCard, jobsCard, filesCard);
  let data = null;
  let anyRunning = false;
  let progress = null;
  const autoOpened = new Set();

  const load = async () => {
    try { data = await act('backups.list'); } catch (e) { clear(jobsCard, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    handleManual();
    draw();
  };

  // Manual backups are not kept on the VPS: when one finishes, download it
  // immediately (and the agent removes the temporary file after sending it).
  function handleManual() {
    const st = data.state || {};
    const pend = readPending();
    let changed = false;
    for (const [id, info] of Object.entries(pend)) {
      const s = st[id];
      const name = (info && info.name) || id;
      if (!s) { delete pend[id]; changed = true; continue; }
      if (s.downloadReady) {
        delete pend[id];
        changed = true;
        toast(t('Backup selesai, mengunduh ke perangkat…'));
        download('backups.fetch', { id });
        continue;
      }
      if (s.running) {
        const k = id + ':' + (s.lastStart || 0);
        if (!autoOpened.has(k)) {
          autoOpened.add(k);
          openProgress({ id, name });
        }
        continue;
      }
      delete pend[id];
      changed = true;
      if (s.lastError) toast(t('Backup gagal: {err}', { err: s.lastError }), true);
    }
    if (changed) savePending(pend);
  }

  function draw() {
    const st = data.state || {};
    anyRunning = Object.values(st).some((s) => s.running);
    const names = Object.fromEntries(data.jobs.map((j) => [j.id, j.name]));
    clear(info, h('span', { class: 'chip mono' }, data.dir), data.free != null && h('span', { class: 'chip' + (data.free < data.minFree ? ' bad' : '') }, t('Sisa {free}', { free: bytes(data.free) })));
    const running = Object.entries(st).filter(([, s]) => s.running);
    clear(progressCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Progres backup')), h('span', { class: 'muted' }, t('{n} berlangsung', { n: running.length }))),
      running.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Sumber')), h('th', null, t('Mulai')), h('th', null, t('Progres')), h('th', { class: 'act' }, ''))),
        h('tbody', null, running.map(([id, s]) => {
          const name = s.name || names[id] || id;
          const p = s.progress || {};
          const indet = !(p.total > 0);
          const pct = indet ? 0 : (p.percent || 0);
          let cur = p.current || '';
          if (p.section === 'database') cur = (p.items > 1 ? t('Database {i}/{n}', { i: p.item, n: p.items }) + ' · ' : '') + cur;
          else if (p.section === 'folder') cur = (p.items > 1 ? t('Folder {i}/{n}', { i: p.item, n: p.items }) + ' · ' : '') + cur;
          return h('tr', { style: { cursor: 'pointer' }, onclick: () => openProgress({ id, name }) },
            h('td', null, h('b', null, name), s.by && h('div', { class: 'faint', style: { fontSize: '12px' } }, s.by)),
            h('td', null, h('span', { class: 'badge' }, kindLabel(s.kind)), ' ', h('span', { class: 'mono' }, s.source || '')),
            h('td', { class: 'nowrap muted' }, unixTime(s.lastStart)),
            h('td', { style: { minWidth: '220px' } },
              h('div', { class: 'bar' + (indet ? ' indet' : ''), style: { margin: '0 0 6px', height: '8px' } }, h('i', { style: { width: pct + '%' } })),
              h('div', { class: 'muted', style: { fontSize: '12.5px' } }, `${indet ? t('Menyiapkan…') : pct + '%'}${cur ? ' · ' + cur : ''}`, p.detail ? h('div', { class: 'mono faint', style: { fontSize: '11.5px', overflowWrap: 'anywhere' } }, p.detail) : null)),
            h('td', { class: 'act' },
              h('span', { class: 'badge warn' }, s.paused ? t('dijeda') : t('berjalan')),
              btn(t('Lihat'), { sm: true, icon: 'eye', onclick: (e) => { e.stopPropagation(); openProgress({ id, name }); } })));
        })))) : empty(t('Tidak ada backup yang sedang berlangsung'), t('Mulai lewat Backup sekarang atau Jadwal, lalu klik baris untuk melihat progres.')));
    clear(jobsCard,
      h('div', { class: 'cardhead' },
        h('h2', { class: 'grow' }, t('Jadwal')),
        btn(t('Backup sekarang'), { kind: 'primary', icon: 'play', sm: true, onclick: openQuick }),
        admin && btn(t('Tambah jadwal'), { sm: true, icon: 'plus', onclick: () => editJob(null) })),
      data.error && h('div', { class: 'notice bad', style: { margin: '0 24px 16px' } }, data.error),
      data.jobs.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Sumber')), h('th', null, t('Jadwal')), h('th', { class: 'num' }, t('Simpan¦keep')), h('th', null, t('Terakhir')), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.jobs.map((j) => {
          const s = st[j.id] || {};
          return h('tr', null,
            h('td', null, h('b', null, j.name), h('div', { class: 'mono faint', style: { fontSize: '12px' } }, j.id)),
            h('td', null, h('span', { class: 'badge' }, kindLabel(j.kind)), ' ', h('span', { class: 'mono' }, kindSource(j))),
            h('td', { class: 'nowrap' }, schedText(j)),
            h('td', { class: 'num' }, j.keep),
            h('td', null, s.running
              ? h('button', { class: 'btn sm', type: 'button', title: t('Lihat progres'), style: { gap: '8px' }, onclick: () => openProgress({ id: j.id, name: j.name }) },
                h('span', { class: 'spinner', style: { width: '10px', height: '10px', borderWidth: '2px' } }),
                s.paused ? t('dijeda') : t('berjalan'),
                s.progress && s.progress.total > 0 ? ` ${s.progress.percent}%` : '')
              : s.lastEnd ? h('span', { title: s.lastError || '' }, h('span', { class: 'dot ' + (s.lastOk ? 'ok' : 'bad') }), ' ', unixTime(s.lastEnd), s.lastOk ? h('span', { class: 'muted' }, ' · ' + bytes(s.lastSize)) : h('div', { class: 'bad', style: { fontSize: '12.5px', maxWidth: '320px' } }, s.lastError))
                : h('span', { class: 'muted' }, t('belum pernah'))),
            h('td', { class: 'act' },
              btn(t('Jalankan'), { sm: true, icon: 'play', disabled: s.running, onclick: async () => {
                rememberPending(j.id, j.name);
                try {
                  await act('backups.run', { id: j.id, ephemeral: true });
                  toast(t('Backup dimulai.'));
                  await load();
                } catch (e) { forgetPending(j.id); fail(e); }
              } }),
              admin && iconBtn('edit', t('Ubah'), () => editJob(j), { sm: true }),
              admin && iconBtn('trash', t('Hapus jadwal'), async () => {
                if (!(await confirmDialog({ title: t('Hapus jadwal {name}?', { name: j.name }), text: t('File backup yang sudah ada tidak ikut terhapus.'), ok: t('Hapus'), danger: true }))) return;
                try { await act('backups.job.delete', { id: j.id }); toast(t('Jadwal dihapus.')); load(); } catch (e) { fail(e); }
              }, { sm: true })));
        })))) : empty(t('Belum ada jadwal backup'), t('Buat jadwal untuk database Postgres, folder, atau semua data sekaligus.'), admin && btn(t('Tambah jadwal'), { kind: 'primary', icon: 'plus', onclick: () => editJob(null) })));

    clear(filesCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('File backup')), h('span', { class: 'muted' }, t('{n} file · {size}', { n: data.files.length, size: bytes(data.files.reduce((s, f) => s + f.size, 0)) }))),
      data.files.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('File')), h('th', null, t('Jadwal')), h('th', null, t('Waktu')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.files.map((f) => h('tr', null,
          h('td', { class: 'mono' }, f.name), h('td', null, names[f.job] || h('span', { class: 'faint' }, t('{job} (dihapus)', { job: f.job }))),
          h('td', { class: 'nowrap muted' }, unixTime(f.mtime)), h('td', { class: 'num' }, bytes(f.size)),
          h('td', { class: 'act' },
            admin && iconBtn('download', t('Unduh'), () => download('backups.download', { file: f.name }), { sm: true }),
            admin && iconBtn('trash', t('Hapus'), async () => {
              if (!(await confirmDialog({ title: t('Hapus file backup?'), text: t('{name} akan dihapus permanen.', { name: f.name }), ok: t('Hapus'), danger: true }))) return;
              try { await act('backups.delete', { file: f.name }); toast(t('Dihapus.')); load(); } catch (e) { fail(e); }
            }, { sm: true }))))))) : empty(t('Belum ada file backup')),
      h('p', { class: 'hint', style: { padding: '0 24px 18px' } }, t('Backup manual (Backup sekarang / Jalankan) otomatis diunduh ke perangkat setelah selesai dan tidak disimpan di VPS. Backup terjadwal disimpan di folder backup. Postgres disimpan sebagai .sql.gz (pg_dump plain), folder dan backup lengkap sebagai .tar.gz; gunakan menu Pulihkan untuk memulihkan backup yang tersimpan.')));

    if (progress) {
      const s = st[progress.id];
      if (s) progress.update(s);
      else progress.update({ running: false, lastOk: false, lastError: t('Status backup tidak ditemukan.') });
    }
  }

  function openProgress(job) {
    if (progress) progress.close();
    const barFill = h('i');
    const bar = h('div', { class: 'bar' }, barFill);
    const pctEl = h('b', { class: 'mono' }, '0%');
    const statusBadge = h('span', { class: 'badge' }, '');
    const stepEl = h('div', { class: 'mono', style: { fontWeight: 700 } });
    const currentEl = h('div', { style: { fontWeight: 700, wordBreak: 'break-word' } });
    const detailEl = h('div', { class: 'mono muted', style: { fontSize: '12.5px', wordBreak: 'break-all' } });
    const bytesEl = h('span', { class: 'muted' });
    const resultEl = h('p', { hidden: true, style: { margin: 0, fontWeight: 700 } });
    const pauseBtn = btn(t('Jeda'), { icon: 'pause', sm: true, onclick: async () => {
      if (!progress) return;
      pauseBtn.disabled = true;
      try {
        await act(progress.paused ? 'backups.resume' : 'backups.pause', { id: progress.id });
        await load();
      } catch (e) { fail(e); } finally { if (progress) pauseBtn.disabled = false; }
    } });
    const m = modal({
      title: t('Progres backup: {name}', { name: job.name || job.id }),
      size: 'mid',
      body: h('div', { class: 'form' },
        h('div', { style: { display: 'flex', alignItems: 'center', gap: '10px', flexWrap: 'wrap' } }, statusBadge, bytesEl),
        bar,
        h('div', { style: { display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', gap: '12px' } }, pctEl),
        stepEl, currentEl, detailEl, resultEl),
      actions: [pauseBtn, (close) => btn(t('Tutup'), { onclick: close })],
      onClose: () => {
        if (progress && progress.modal === m) {
          clearTimeout(progress.closeTimer);
          progress = null;
        }
      },
    });
    progress = {
      id: job.id, modal: m, paused: false, finished: false, closeTimer: null,
      update(s) {
        if (!progress || progress.modal !== m) return;
        const p = s.progress || {};
        const paused = !!s.paused;
        this.paused = paused;
        statusBadge.className = 'badge' + (s.running ? ' warn' : s.lastOk ? ' ok' : ' bad');
        statusBadge.textContent = s.running ? (paused ? t('dijeda') : t('berjalan')) : (s.lastOk ? t('selesai') : t('gagal'));
        bytesEl.textContent = p.total > 0 ? `${bytes(p.done || 0)} / ${bytes(p.total)}` : (p.done ? bytes(p.done) : '');
        const indeterminate = s.running && !(p.total > 0);
        bar.classList.toggle('indet', indeterminate);
        if (indeterminate) {
          barFill.style.width = '';
          pctEl.textContent = t('Menyiapkan…');
        } else {
          const pct = s.running ? (p.percent || 0) : (s.lastOk ? 100 : (p.percent || 0));
          barFill.style.width = pct + '%';
          pctEl.textContent = pct + '%';
        }
        let sec = '';
        if (p.section === 'database') sec = p.items > 1 ? t('Database {i}/{n}', { i: p.item, n: p.items }) : t('Database');
        else if (p.section === 'folder') sec = p.items > 1 ? t('Folder {i}/{n}', { i: p.item, n: p.items }) : t('Folder');
        stepEl.textContent = sec || (s.running ? t('Menyiapkan backup…') : '');
        stepEl.hidden = !stepEl.textContent;
        currentEl.textContent = p.current || job.name || job.id;
        detailEl.textContent = p.detail || '';
        detailEl.hidden = !p.detail;
        pauseBtn.hidden = !s.running;
        pauseBtn.replaceChildren(icon(paused ? 'play' : 'pause', 15), document.createTextNode(paused ? t('Lanjutkan') : t('Jeda')));
        if (!s.running && !this.finished) {
          this.finished = true;
          resultEl.hidden = false;
          resultEl.className = s.lastOk ? 'muted' : 'bad';
          resultEl.textContent = s.lastOk ? t('Backup selesai.') : t('Backup gagal: {err}', { err: s.lastError || '' });
          if (s.lastOk) {
            this.closeTimer = setTimeout(() => { if (progress && progress.modal === m) progress.close(); }, 1500);
          }
        }
      },
      close() { m.close(); },
    };
    progress.update((data.state || {})[job.id] || { running: true, progress: {} });
  }
  // modal.close runs onClose; expose close on the object returned by modal.
  // (modal() returns {close, el}; wrap to keep our reference clearing.)

  // --- quick manual backup (one-off, downloaded to the device) ---
  function openQuick() {
    const kind = h('select', { class: 'field' },
      h('option', { value: 'full' }, t('Semua data (lengkap)')),
      h('option', { value: 'postgres' }, t('Database Postgres')),
      h('option', { value: 'files' }, t('Folder (tar.gz)')));
    const server = h('select', { class: 'field' });
    const database = h('select', { class: 'field' });
    const root = h('select', { class: 'field' });
    const path = h('input', { class: 'field mono', placeholder: t('contoh: proyek/infra/uploads') });
    const pg = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, t('Server'), server), h('label', { class: 'lbl' }, t('Database'), database));
    const fsBox = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, t('Folder dasar'), root), h('label', { class: 'lbl' }, t('Sub-folder'), path, h('span', { class: 'hint' }, t('Kosongkan untuk seluruh folder dasar.'))));
    const err = h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
    const sync = () => { pg.hidden = kind.value !== 'postgres'; fsBox.hidden = kind.value !== 'files'; };
    kind.onchange = sync;
    sync();
    const loadDBs = async () => {
      clear(database, h('option', null, t('Memuat…')));
      try {
        const r = await act('db.databases', { server: server.value });
        clear(database, r.databases.map((d) => h('option', { value: d.name }, `${d.name} (${bytes(d.size)})`)));
      } catch (e) { clear(database, h('option', { value: '' }, e.message)); }
    };
    server.onchange = loadDBs;
    act('db.servers').then((list) => {
      clear(server, list.filter((s) => s.enabled).map((s) => h('option', { value: s.name }, s.name)));
      if (server.value) loadDBs();
    }).catch(() => {});
    act('files.roots').then((r) => clear(root, r.roots.map((x) => h('option', { value: x.id }, `${x.name} (${x.path})`)))).catch(() => {});
    modal({
      title: t('Backup sekarang'), size: 'mid',
      body: h('div', { class: 'form cols' },
        h('p', { class: 'hint full', style: { margin: 0 } }, t('Backup manual langsung diunduh ke perangkat setelah selesai dan tidak disimpan di VPS.')),
        h('label', { class: 'lbl full' }, t('Jenis'), kind),
        pg, fsBox, err),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Mulai backup'), { kind: 'primary', icon: 'play', onclick: async () => {
        const params = { kind: kind.value };
        if (kind.value === 'postgres') {
          if (!server.value || !database.value) { err.textContent = t('Pilih server dan database.'); err.hidden = false; return; }
          params.server = server.value; params.database = database.value;
        } else if (kind.value === 'files') {
          if (!root.value) { err.textContent = t('Folder tujuan belum dipilih.'); err.hidden = false; return; }
          params.root = root.value; params.path = path.value.trim().replace(/^\/+/, '');
        }
        try {
          const r = await act('backups.quick', params);
          rememberPending(r.id, r.name);
          toast(t('Backup dimulai.'));
          close();
          await load();
        } catch (e) { err.textContent = e.message; err.hidden = false; }
      } })],
    });
  }

  async function editJob(job) {
    const isNew = !job;
    job = job || { id: '', name: '', kind: 'postgres', server: '', database: '', root: '', path: '', schedule: 'daily', time: '02:00', weekday: 0, keep: 7 };
    const name = h('input', { class: 'field', value: job.name, required: true });
    const kind = h('select', { class: 'field' }, h('option', { value: 'postgres', selected: job.kind === 'postgres' }, t('Database Postgres')), h('option', { value: 'files', selected: job.kind === 'files' }, t('Folder (tar.gz)')), h('option', { value: 'full', selected: job.kind === 'full' }, t('Semua data (lengkap)')));
    const server = h('select', { class: 'field' });
    const database = h('select', { class: 'field' });
    const root = h('select', { class: 'field' });
    const path = h('input', { class: 'field mono', value: job.path, placeholder: t('contoh: proyek/infra/uploads') });
    const sched = h('select', { class: 'field' }, [['daily', t('Tiap hari')], ['weekly', t('Tiap minggu')], ['off', t('Manual saja')]].map(([v, l]) => h('option', { value: v, selected: job.schedule === v }, l)));
    const time = h('input', { class: 'field', type: 'time', value: job.time || '02:00' });
    const weekday = h('select', { class: 'field' }, DAYS.map((d, i) => h('option', { value: i, selected: job.weekday === i }, t(d))));
    const keep = h('input', { class: 'field', type: 'number', min: 1, max: 365, value: job.keep });
    const pg = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, t('Server'), server), h('label', { class: 'lbl' }, t('Database'), database));
    const fsBox = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, t('Folder dasar'), root), h('label', { class: 'lbl' }, t('Sub-folder'), path, h('span', { class: 'hint' }, t('Kosongkan untuk seluruh folder dasar.'))));
    const fullNote = h('p', { class: 'hint full', style: { margin: 0 } }, t('Satu arsip .tar.gz berisi semua database Postgres (kecuali database sistem) dan semua folder di Berkas (Home, Docker volumes, Sertifikat). Folder backup sendiri tidak ikut.'));
    const timeBox = h('label', { class: 'lbl' }, t('Jam'), time);
    const dayBox = h('label', { class: 'lbl' }, t('Hari'), weekday);
    const err = h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
    const sync = () => { pg.hidden = kind.value !== 'postgres'; fsBox.hidden = kind.value !== 'files'; fullNote.hidden = kind.value !== 'full'; timeBox.hidden = sched.value === 'off'; dayBox.hidden = sched.value !== 'weekly'; };
    kind.onchange = sync; sched.onchange = sync;
    sync();
    const loadDBs = async () => {
      clear(database, h('option', null, t('Memuat…')));
      try {
        const r = await act('db.databases', { server: server.value });
        clear(database, r.databases.map((d) => h('option', { value: d.name, selected: d.name === job.database }, `${d.name} (${bytes(d.size)})`)));
      } catch (e) { clear(database, h('option', { value: '' }, e.message)); }
    };
    server.onchange = loadDBs;
    act('db.servers').then((list) => {
      clear(server, list.filter((s) => s.enabled).map((s) => h('option', { value: s.name, selected: s.name === job.server }, s.name)));
      if (server.value) loadDBs();
    }).catch(() => {});
    act('files.roots').then((r) => clear(root, r.roots.map((x) => h('option', { value: x.id, selected: x.id === job.root }, `${x.name} (${x.path})`)))).catch(() => {});

    modal({
      title: isNew ? t('Backup baru') : t('Ubah {name}', { name: job.name }), size: 'mid',
      body: h('div', { class: 'form cols' },
        h('label', { class: 'lbl full' }, t('Nama'), name),
        h('label', { class: 'lbl full' }, t('Jenis'), kind),
        pg, fsBox, fullNote,
        h('label', { class: 'lbl' }, t('Jadwal'), sched), timeBox, dayBox,
        h('label', { class: 'lbl' }, t('Jumlah disimpan'), keep, h('span', { class: 'hint' }, t('Backup lama di atas jumlah ini dihapus otomatis.'))),
        h('p', { class: 'hint full', style: { margin: 0 } }, t('Jam mengikuti zona waktu server. Backup ditolak bila sisa disk di bawah batas minimum di Pengaturan.')),
        err),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: async () => {
        const j = {
          id: job.id || slug(name.value) + '-' + Math.random().toString(36).slice(2, 5), name: name.value.trim(), kind: kind.value,
          schedule: sched.value, time: time.value || '02:00', weekday: +weekday.value, keep: +keep.value,
        };
        if (j.kind === 'postgres') { j.server = server.value; j.database = database.value; } else if (j.kind === 'files') { j.root = root.value; j.path = path.value.trim().replace(/^\/+/, ''); }
        try { await act('backups.job.save', j); toast(t('Jadwal disimpan.')); close(); load(); } catch (e) { err.textContent = e.message; err.hidden = false; }
      } })],
    });
  }

  load();
  return poll(() => (anyRunning ? load() : null), 1000);
}
