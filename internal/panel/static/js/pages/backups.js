import { h, clear, icon, btn, iconBtn, act, poll, download, bytes, unixTime, empty, loading, toast, fail, modal, confirmDialog, can } from '../ui.js';
import { t, titleParts } from '../i18n.js';

const DAYS = ['Minggu', 'Senin', 'Selasa', 'Rabu', 'Kamis', 'Jumat', 'Sabtu'];

function slug(s) {
  return s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 28) || 'backup';
}

function schedText(j) {
  if (j.schedule === 'daily') return t('Tiap hari {time}', { time: j.time });
  if (j.schedule === 'weekly') return t('Tiap {day} {time}', { day: t(DAYS[j.weekday]), time: j.time });
  return t('Manual');
}

export default function backups(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const [bA, bB] = titleParts(t('Back|up.'));
  const head = h('div', { class: 'head' }, h('h1', { class: 'display md' }, bA, h('em', null, bB)));
  const info = h('div', { class: 'chips' });
  head.append(info);
  const jobsCard = h('div', { class: 'card flat' });
  const filesCard = h('div', { class: 'card flat', style: { marginTop: '20px' } });
  el.append(head, jobsCard, filesCard);
  let data = null;
  let anyRunning = false;

  const load = async () => {
    try { data = await act('backups.list'); } catch (e) { clear(jobsCard, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    draw();
  };

  function draw() {
    const st = data.state || {};
    anyRunning = Object.values(st).some((s) => s.running);
    clear(info, h('span', { class: 'chip mono' }, data.dir), data.free != null && h('span', { class: 'chip' + (data.free < data.minFree ? ' bad' : '') }, t('Sisa {free}', { free: bytes(data.free) })));
    clear(jobsCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Jadwal')), admin && btn(t('Tambah backup'), { kind: 'primary', icon: 'plus', sm: true, onclick: () => editJob(null) })),
      data.error && h('div', { class: 'notice bad', style: { margin: '0 24px 16px' } }, data.error),
      data.jobs.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Sumber')), h('th', null, t('Jadwal')), h('th', { class: 'num' }, t('Simpan¦keep')), h('th', null, t('Terakhir')), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.jobs.map((j) => {
          const s = st[j.id] || {};
          return h('tr', null,
            h('td', null, h('b', null, j.name), h('div', { class: 'mono faint', style: { fontSize: '12px' } }, j.id)),
            h('td', null, h('span', { class: 'badge' }, j.kind === 'postgres' ? 'Postgres' : j.kind === 'full' ? t('Lengkap') : t('Folder')), ' ', h('span', { class: 'mono' }, j.kind === 'postgres' ? `${j.server} / ${j.database}` : j.kind === 'full' ? t('Semua database + semua folder') : `${j.root}:${j.path || '/'}`)),
            h('td', { class: 'nowrap' }, schedText(j)),
            h('td', { class: 'num' }, j.keep),
            h('td', null, s.running ? h('span', { class: 'badge warn' }, h('span', { class: 'spinner', style: { width: '10px', height: '10px', borderWidth: '2px' } }), t('berjalan'))
              : s.lastEnd ? h('span', { title: s.lastError || '' }, h('span', { class: 'dot ' + (s.lastOk ? 'ok' : 'bad') }), ' ', unixTime(s.lastEnd), s.lastOk ? h('span', { class: 'muted' }, ' · ' + bytes(s.lastSize)) : h('div', { class: 'bad', style: { fontSize: '12.5px', maxWidth: '320px' } }, s.lastError))
                : h('span', { class: 'muted' }, t('belum pernah'))),
            h('td', { class: 'act' },
              btn(t('Jalankan'), { sm: true, icon: 'play', disabled: s.running, onclick: async () => { try { await act('backups.run', { id: j.id }); toast(t('Backup dimulai.')); load(); } catch (e) { fail(e); } } }),
              admin && iconBtn('edit', t('Ubah'), () => editJob(j), { sm: true }),
              admin && iconBtn('trash', t('Hapus jadwal'), async () => {
                if (!(await confirmDialog({ title: t('Hapus jadwal {name}?', { name: j.name }), text: t('File backup yang sudah ada tidak ikut terhapus.'), ok: t('Hapus'), danger: true }))) return;
                try { await act('backups.job.delete', { id: j.id }); toast(t('Jadwal dihapus.')); load(); } catch (e) { fail(e); }
              }, { sm: true })));
        })))) : empty(t('Belum ada jadwal backup'), t('Buat jadwal untuk database Postgres atau folder penting.'), admin && btn(t('Tambah backup'), { kind: 'primary', icon: 'plus', onclick: () => editJob(null) })));

    const names = Object.fromEntries(data.jobs.map((j) => [j.id, j.name]));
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
      h('p', { class: 'hint', style: { padding: '0 24px 18px' } }, t('Postgres disimpan sebagai .sql.gz (pg_dump plain), folder dan backup lengkap sebagai .tar.gz. Gunakan menu Pulihkan untuk memulihkan backup. File backup ada di VPS yang sama; salin juga ke tempat lain secara berkala.')));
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
    const timeBox = h('label', { class: 'lbl' }, t('Jam'), time);
    const dayBox = h('label', { class: 'lbl' }, t('Hari'), weekday);
    const fullNote = h('p', { class: 'hint full', style: { margin: 0 } }, t('Satu arsip .tar.gz berisi semua database Postgres (kecuali database sistem) dan semua folder di Berkas (Home, Docker volumes, Sertifikat). Folder backup sendiri tidak ikut.'));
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
  return poll(() => (anyRunning ? load() : null), 4000);
}
