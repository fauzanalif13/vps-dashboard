import { h, clear, icon, btn, iconBtn, act, poll, download, bytes, unixTime, empty, loading, toast, fail, modal, confirmDialog, can } from '../ui.js';

const DAYS = ['Minggu', 'Senin', 'Selasa', 'Rabu', 'Kamis', 'Jumat', 'Sabtu'];

function slug(s) {
  return s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 28) || 'backup';
}

function schedText(j) {
  if (j.schedule === 'daily') return 'Tiap hari ' + j.time;
  if (j.schedule === 'weekly') return 'Tiap ' + DAYS[j.weekday] + ' ' + j.time;
  return 'Manual';
}

export default function backups(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const head = h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'Back', h('em', null, 'up.')));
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
    clear(info, h('span', { class: 'chip mono' }, data.dir), data.free != null && h('span', { class: 'chip' + (data.free < data.minFree ? ' bad' : '') }, 'Sisa ' + bytes(data.free)));
    clear(jobsCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Jadwal'), admin && btn('Tambah backup', { kind: 'primary', icon: 'plus', sm: true, onclick: () => editJob(null) })),
      data.error && h('div', { class: 'notice bad', style: { margin: '0 24px 16px' } }, data.error),
      data.jobs.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Nama'), h('th', null, 'Sumber'), h('th', null, 'Jadwal'), h('th', { class: 'num' }, 'Simpan'), h('th', null, 'Terakhir'), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.jobs.map((j) => {
          const s = st[j.id] || {};
          return h('tr', null,
            h('td', null, h('b', null, j.name), h('div', { class: 'mono faint', style: { fontSize: '12px' } }, j.id)),
            h('td', null, h('span', { class: 'badge' }, j.kind === 'postgres' ? 'Postgres' : 'Folder'), ' ', h('span', { class: 'mono' }, j.kind === 'postgres' ? `${j.server} / ${j.database}` : `${j.root}:${j.path || '/'}`)),
            h('td', { class: 'nowrap' }, schedText(j)),
            h('td', { class: 'num' }, j.keep),
            h('td', null, s.running ? h('span', { class: 'badge warn' }, h('span', { class: 'spinner', style: { width: '10px', height: '10px', borderWidth: '2px' } }), 'berjalan')
              : s.lastEnd ? h('span', { title: s.lastError || '' }, h('span', { class: 'dot ' + (s.lastOk ? 'ok' : 'bad') }), ' ', unixTime(s.lastEnd), s.lastOk ? h('span', { class: 'muted' }, ' · ' + bytes(s.lastSize)) : h('div', { class: 'bad', style: { fontSize: '12.5px', maxWidth: '320px' } }, s.lastError))
                : h('span', { class: 'muted' }, 'belum pernah')),
            h('td', { class: 'act' },
              btn('Jalankan', { sm: true, icon: 'play', disabled: s.running, onclick: async () => { try { await act('backups.run', { id: j.id }); toast('Backup dimulai.'); load(); } catch (e) { fail(e); } } }),
              admin && iconBtn('edit', 'Ubah', () => editJob(j), { sm: true }),
              admin && iconBtn('trash', 'Hapus jadwal', async () => {
                if (!(await confirmDialog({ title: 'Hapus jadwal ' + j.name + '?', text: 'File backup yang sudah ada tidak ikut terhapus.', ok: 'Hapus', danger: true }))) return;
                try { await act('backups.job.delete', { id: j.id }); toast('Jadwal dihapus.'); load(); } catch (e) { fail(e); }
              }, { sm: true })));
        })))) : empty('Belum ada jadwal backup', 'Buat jadwal untuk database Postgres atau folder penting.', admin && btn('Tambah backup', { kind: 'primary', icon: 'plus', onclick: () => editJob(null) })));

    const names = Object.fromEntries(data.jobs.map((j) => [j.id, j.name]));
    clear(filesCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'File backup'), h('span', { class: 'muted' }, `${data.files.length} file · ${bytes(data.files.reduce((s, f) => s + f.size, 0))}`)),
      data.files.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'File'), h('th', null, 'Jadwal'), h('th', null, 'Waktu'), h('th', { class: 'num' }, 'Ukuran'), h('th', { class: 'act' }, ''))),
        h('tbody', null, data.files.map((f) => h('tr', null,
          h('td', { class: 'mono' }, f.name), h('td', null, names[f.job] || h('span', { class: 'faint' }, f.job + ' (dihapus)')),
          h('td', { class: 'nowrap muted' }, unixTime(f.mtime)), h('td', { class: 'num' }, bytes(f.size)),
          h('td', { class: 'act' },
            admin && iconBtn('download', 'Unduh', () => download('backups.download', { file: f.name }), { sm: true }),
            admin && iconBtn('trash', 'Hapus', async () => {
              if (!(await confirmDialog({ title: 'Hapus file backup?', text: f.name + ' akan dihapus permanen.', ok: 'Hapus', danger: true }))) return;
              try { await act('backups.delete', { file: f.name }); toast('Dihapus.'); load(); } catch (e) { fail(e); }
            }, { sm: true }))))))) : empty('Belum ada file backup'),
      h('p', { class: 'hint', style: { padding: '0 24px 18px' } }, 'Postgres disimpan sebagai .sql.gz (pg_dump plain). Pulihkan dengan: gunzip -c FILE | docker exec -i CONTAINER psql -U USER -d DB. File backup ada di VPS yang sama; salin juga ke tempat lain secara berkala.'));
  }

  async function editJob(job) {
    const isNew = !job;
    job = job || { id: '', name: '', kind: 'postgres', server: '', database: '', root: '', path: '', schedule: 'daily', time: '02:00', weekday: 0, keep: 7 };
    const name = h('input', { class: 'field', value: job.name, required: true });
    const kind = h('select', { class: 'field' }, h('option', { value: 'postgres', selected: job.kind === 'postgres' }, 'Database Postgres'), h('option', { value: 'files', selected: job.kind === 'files' }, 'Folder (tar.gz)'));
    const server = h('select', { class: 'field' });
    const database = h('select', { class: 'field' });
    const root = h('select', { class: 'field' });
    const path = h('input', { class: 'field mono', value: job.path, placeholder: 'contoh: tamalanrea-server/infra/uploads' });
    const sched = h('select', { class: 'field' }, [['daily', 'Tiap hari'], ['weekly', 'Tiap minggu'], ['off', 'Manual saja']].map(([v, l]) => h('option', { value: v, selected: job.schedule === v }, l)));
    const time = h('input', { class: 'field', type: 'time', value: job.time || '02:00' });
    const weekday = h('select', { class: 'field' }, DAYS.map((d, i) => h('option', { value: i, selected: job.weekday === i }, d)));
    const keep = h('input', { class: 'field', type: 'number', min: 1, max: 365, value: job.keep });
    const pg = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, 'Server', server), h('label', { class: 'lbl' }, 'Database', database));
    const fsBox = h('div', { class: 'form cols full' }, h('label', { class: 'lbl' }, 'Folder dasar', root), h('label', { class: 'lbl' }, 'Sub-folder', path, h('span', { class: 'hint' }, 'Kosongkan untuk seluruh folder dasar.')));
    const timeBox = h('label', { class: 'lbl' }, 'Jam', time);
    const dayBox = h('label', { class: 'lbl' }, 'Hari', weekday);
    const err = h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
    const sync = () => { pg.hidden = kind.value !== 'postgres'; fsBox.hidden = kind.value !== 'files'; timeBox.hidden = sched.value === 'off'; dayBox.hidden = sched.value !== 'weekly'; };
    kind.onchange = sync; sched.onchange = sync;
    sync();
    const loadDBs = async () => {
      clear(database, h('option', null, 'Memuat…'));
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
      title: isNew ? 'Backup baru' : 'Ubah ' + job.name, size: 'mid',
      body: h('div', { class: 'form cols' },
        h('label', { class: 'lbl full' }, 'Nama', name),
        h('label', { class: 'lbl full' }, 'Jenis', kind),
        pg, fsBox,
        h('label', { class: 'lbl' }, 'Jadwal', sched), timeBox, dayBox,
        h('label', { class: 'lbl' }, 'Jumlah disimpan', keep, h('span', { class: 'hint' }, 'Backup lama di atas jumlah ini dihapus otomatis.')),
        h('p', { class: 'hint full', style: { margin: 0 } }, 'Jam mengikuti zona waktu server. Backup ditolak bila sisa disk di bawah batas minimum di Pengaturan.'),
        err),
      actions: [(close) => btn('Batal', { onclick: close }), (close) => btn('Simpan', { kind: 'primary', icon: 'check', onclick: async () => {
        const j = {
          id: job.id || slug(name.value) + '-' + Math.random().toString(36).slice(2, 5), name: name.value.trim(), kind: kind.value,
          schedule: sched.value, time: time.value || '02:00', weekday: +weekday.value, keep: +keep.value,
        };
        if (j.kind === 'postgres') { j.server = server.value; j.database = database.value; } else { j.root = root.value; j.path = path.value.trim().replace(/^\/+/, ''); }
        try { await act('backups.job.save', j); toast('Jadwal disimpan.'); close(); load(); } catch (e) { err.textContent = e.message; err.hidden = false; }
      } })],
    });
  }

  load();
  return poll(() => (anyRunning ? load() : null), 4000);
}
