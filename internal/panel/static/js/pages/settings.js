import { h, clear, icon, btn, iconBtn, act, api, bytes, ago, unixTime, empty, loading, toast, fail, modal, confirmDialog, seg, can, ROLE_LABEL } from '../ui.js';

const TABS = [
  ['general', 'Umum', 'admin'], ['files', 'File', 'admin'], ['docker', 'Docker', 'admin'], ['db', 'Database', 'admin'],
  ['backup', 'Backup', 'admin'], ['ai', 'AI & API Key', 'admin'], ['users', 'Pengguna', 'admin'], ['account', 'Akun saya', 'viewer'],
];

export default function settings(el, ctx) {
  const tabs = TABS.filter((t) => can(ctx.user, t[2]));
  let tab = ctx.route.rest[0] || tabs[0][0];
  if (!tabs.find((t) => t[0] === tab)) tab = tabs[0][0];
  const body = h('div');
  el.append(h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'Peng', h('em', null, 'aturan.')),
    h('div', { class: 'chips' }, seg(tabs.map((t) => [t[0], t[1]]), tab, (t) => ctx.go('#/settings/' + t)))), body);
  const views = { general, files, docker, db, backup, ai, users, account };
  views[tab](body, ctx);
}

// Shared: load agent config, render a form, save a partial patch.
async function withConfig(el, render) {
  clear(el, loading());
  let s;
  try { s = await act('settings.get'); } catch (e) { clear(el, h('p', { class: 'bad' }, e.message)); return; }
  clear(el);
  render(s);
}

async function savePatch(patch, button) {
  button && (button.disabled = true);
  try { const c = await act('settings.save', patch); toast('Pengaturan disimpan.'); return c; } catch (e) { fail(e); return null; } finally { button && (button.disabled = false); }
}

function section(title, desc, ...kids) {
  return h('div', { class: 'card stack', style: { marginBottom: '20px', gap: '16px' } }, h('div', null, h('h2', null, title), desc && h('p', { class: 'muted', style: { margin: '6px 0 0' } }, desc)), ...kids);
}

function num(value, attrs = {}) { return h('input', { class: 'field', type: 'number', value, ...attrs }); }

// ---------- Umum ----------
function general(el, ctx) {
  withConfig(el, async (s) => {
    const name = h('input', { class: 'field', value: s.config.serverName, maxlength: 40 });
    const saveName = btn('Simpan', { kind: 'primary', icon: 'check', onclick: async () => { const c = await savePatch({ serverName: name.value.trim() }, saveName); if (c) ctx.setServerName(c.serverName); } });
    el.append(section('Server', 'Nama yang tampil di dashboard.', h('label', { class: 'lbl' }, 'Nama server', name), h('div', null, saveName)));

    let ps;
    try { ps = (await api('/api/panel-settings')).settings; } catch (e) { el.append(h('p', { class: 'bad' }, e.message)); return; }
    const idle = num(ps.idleMinutes, { min: 5, max: 1440 });
    const maxH = num(ps.maxHours, { min: 1, max: 720 });
    const att = num(ps.lockAttempts, { min: 3, max: 20 });
    const lockM = num(ps.lockMinutes, { min: 1, max: 1440 });
    const save = btn('Simpan', { kind: 'primary', icon: 'check', onclick: async () => {
      save.disabled = true;
      try { await api('/api/panel-settings', { method: 'POST', body: { idleMinutes: +idle.value, maxHours: +maxH.value, lockAttempts: +att.value, lockMinutes: +lockM.value } }); toast('Disimpan.'); } catch (e) { fail(e); } finally { save.disabled = false; }
    } });
    el.append(section('Sesi & login', 'Semua akun wajib password + kode autentikator (2FA).',
      h('div', { class: 'form cols' },
        h('label', { class: 'lbl' }, 'Keluar otomatis bila diam (menit)', idle),
        h('label', { class: 'lbl' }, 'Umur maksimum sesi (jam)', maxH),
        h('label', { class: 'lbl' }, 'Kunci setelah gagal login (kali)', att),
        h('label', { class: 'lbl' }, 'Lama terkunci (menit)', lockM)),
      h('div', null, save)));
    el.append(section('Akses', null,
      h('p', { style: { margin: 0 } }, 'Dashboard hanya mendengar di ', h('code', null, '127.0.0.1'), ' VPS. Buka lewat SSH tunnel dari komputer Anda:'),
      h('pre', { class: 'logs', style: { minHeight: 0, flex: 'none' } }, `ssh -N -L 8443:127.0.0.1:${location.port || 'PORT'} user@IP-VPS\n# lalu buka http://localhost:8443`),
      h('p', { class: 'hint', style: { margin: 0 } }, 'Mengubah cara akses (misalnya membuka ke publik) sengaja tidak bisa dari dashboard: lakukan lewat SSH di docker-compose.yml.')));
  });
}

// ---------- File ----------
function files(el) {
  withConfig(el, (s) => {
    const roots = s.config.roots.map((r) => ({ ...r }));
    const list = h('div', { class: 'stack' });
    const draw = () => clear(list, roots.length ? roots.map((r, i) => h('div', { class: 'row wrap', style: { gap: '10px', paddingBottom: '10px', borderBottom: '1px solid var(--line-soft)' } },
      h('input', { class: 'field', style: { flex: '1 1 160px' }, value: r.name, placeholder: 'Nama', 'aria-label': 'Nama folder', oninput: (e) => { r.name = e.target.value; } }),
      h('input', { class: 'field mono', style: { flex: '3 1 280px' }, value: r.path, placeholder: '/home/user/proyek', 'aria-label': 'Path di host', oninput: (e) => { r.path = e.target.value; } }),
      h('label', { class: 'check' }, h('input', { type: 'checkbox', checked: r.readOnly, onchange: (e) => { r.readOnly = e.target.checked; } }), 'Baca-saja'),
      iconBtn('trash', 'Hapus folder ' + r.name, () => { roots.splice(i, 1); draw(); }, { sm: true }))) : empty('Belum ada folder'));
    draw();
    const add = btn('Tambah folder', { icon: 'plus', sm: true, onclick: () => { const base = (roots.find((x) => x.id === 'home')?.path || '/home').replace(/\/+$/, '') + '/'; roots.push({ id: '', name: '', path: base, readOnly: false }); draw(); list.lastChild.querySelector('input').focus(); } });
    const saveRoots = btn('Simpan folder', { kind: 'primary', icon: 'check', onclick: async () => {
      const used = new Set(roots.filter((r) => r.id).map((r) => r.id));
      for (const r of roots) {
        if (r.id) continue;
        let base = r.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 24) || 'folder', id = base, n = 2;
        while (used.has(id)) id = base + '-' + n++;
        r.id = id; used.add(id);
      }
      const c = await savePatch({ roots }, saveRoots);
      if (c) { roots.splice(0, roots.length, ...c.roots.map((r) => ({ ...r }))); draw(); }
    } });
    el.append(section('Folder yang bisa dibuka', 'Path dihitung dari root VPS. Semua akses dikurung di dalam folder ini (symlink pun tidak bisa keluar). /proc, /sys, /dev dan /run ditolak; / hanya boleh baca-saja.',
      list, h('div', { class: 'row' }, add, h('span', { class: 'spacer' }), saveRoots)));

    const edit = num(Math.round(s.config.maxEditBytes / 1024), { min: 64, max: 32768 });
    const up = num(Math.round(s.config.maxUploadBytes / 1048576), { min: 1, max: 65536 });
    const hidden = h('input', { type: 'checkbox', checked: s.config.showHidden });
    const save = btn('Simpan', { kind: 'primary', icon: 'check', onclick: () => savePatch({ maxEditBytes: +edit.value * 1024, maxUploadBytes: +up.value * 1048576, showHidden: hidden.checked }, save) });
    el.append(section('Batas', null, h('div', { class: 'form cols' },
      h('label', { class: 'lbl' }, 'Ukuran maksimum file yang bisa diedit (KB)', edit),
      h('label', { class: 'lbl' }, 'Ukuran maksimum upload (MB)', up),
      h('label', { class: 'check full' }, hidden, 'Tampilkan file tersembunyi (.env, .git, …) secara bawaan')), h('div', null, save)));
  });
}

// ---------- Docker ----------
function docker(el) {
  withConfig(el, (s) => {
    const prot = new Set(s.config.protected);
    const names = [...new Set([...s.containers, ...s.config.protected])].sort();
    const boxes = h('div', { class: 'row wrap', style: { gap: '8px 18px' } }, names.map((n) => h('label', { class: 'check', style: { minWidth: '220px' } },
      h('input', { type: 'checkbox', checked: prot.has(n), onchange: (e) => (e.target.checked ? prot.add(n) : prot.delete(n)) }), h('span', { class: 'mono' }, n))));
    const tail = num(s.config.logTail, { min: 50, max: 10000 });
    const save = btn('Simpan', { kind: 'primary', icon: 'check', onclick: () => savePatch({ protected: [...prot], logTail: +tail.value }, save) });
    el.append(section('Container dilindungi', 'Stop, restart dan jeda container ini hanya boleh oleh admin, dan harus mengetik namanya untuk konfirmasi. Cocok untuk gateway dan database.', boxes),
      section('Log', null, h('label', { class: 'lbl', style: { maxWidth: '320px' } }, 'Jumlah baris log bawaan', tail)),
      h('div', null, save));
  });
}

// ---------- Database ----------
function db(el) {
  withConfig(el, (s) => {
    const servers = {};
    for (const x of s.dbServers) servers[x.name] = { enabled: x.enabled, user: x.user || '' };
    const rows = s.dbServers.map((x) => h('tr', null,
      h('td', null, h('label', { class: 'check' }, h('input', { type: 'checkbox', checked: x.enabled, onchange: (e) => { servers[x.name].enabled = e.target.checked; } }), h('span', { class: 'mono' }, x.name))),
      h('td', { class: 'mono muted' }, x.image),
      h('td', null, h('input', { class: 'field sm mono', value: x.user || '', placeholder: x.defaultUser + ' (bawaan)', oninput: (e) => { servers[x.name].user = e.target.value.trim(); } }))));
    const timeout = num(s.config.queryTimeoutSec, { min: 1, max: 600 });
    const maxRows = num(s.config.queryMaxRows, { min: 10, max: 50000 });
    const writes = h('input', { type: 'checkbox', checked: s.config.allowDbWrites });
    const save = btn('Simpan', { kind: 'primary', icon: 'check', onclick: () => savePatch({ dbServers: servers, queryTimeoutSec: +timeout.value, queryMaxRows: +maxRows.value, allowDbWrites: writes.checked }, save) });
    el.append(
      section('Server Postgres', 'Ditemukan otomatis dari container ber-image postgres. Dashboard menjalankan psql/pg_dump di dalam container itu sendiri, jadi tidak menyimpan password database.',
        s.dbServers.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' }, h('thead', null, h('tr', null, h('th', null, 'Aktif'), h('th', null, 'Image'), h('th', null, 'User'))), h('tbody', null, rows))) : empty('Tidak ada server Postgres')),
      section('Query', null, h('div', { class: 'form cols' },
        h('label', { class: 'lbl' }, 'Batas waktu query (detik)', timeout),
        h('label', { class: 'lbl' }, 'Baris maksimum yang ditampilkan', maxRows),
        h('label', { class: 'check full' }, writes, 'Izinkan admin menjalankan query yang mengubah data'),
        h('p', { class: 'hint full', style: { margin: 0 } }, 'Bila mati, semua query berjalan dalam transaksi baca-saja (default_transaction_read_only).'))),
      h('div', null, save));
  });
}

// ---------- Backup ----------
function backup(el) {
  withConfig(el, (s) => {
    const dir = h('input', { class: 'field mono', value: s.config.backupDir });
    const minFree = num((s.config.minFreeBytes / 1073741824).toFixed(1), { min: 0, max: 1000, step: 0.5 });
    const save = btn('Simpan', { kind: 'primary', icon: 'check', onclick: () => savePatch({ backupDir: dir.value.trim(), minFreeBytes: Math.round(+minFree.value * 1073741824) }, save) });
    el.append(section('Penyimpanan backup', 'Jadwal backup diatur di menu Backup.', h('div', { class: 'form cols' },
      h('label', { class: 'lbl full' }, 'Folder backup di VPS', dir, h('span', { class: 'hint' }, 'Dibuat otomatis (izin 0700) dengan pemilik yang sama seperti folder induknya.')),
      h('label', { class: 'lbl' }, 'Sisa disk minimum (GB)', minFree, h('span', { class: 'hint' }, 'Backup, upload, salin dan ekstrak ditolak bila sisa disk akan di bawah angka ini.'))),
    h('div', null, save)));
  });
}

// ---------- Pengguna ----------
function users(el, ctx) {
  const card = h('div', { class: 'card flat' });
  el.append(card, h('div', { class: 'card', style: { marginTop: '20px' } }, h('h2', null, 'Peran'),
    h('dl', { class: 'kv', style: { marginTop: '14px' } },
      h('dt', null, 'Viewer'), h('dd', null, 'Melihat ringkasan, daftar container, image dan volume.'),
      h('dt', null, 'Operator'), h('dd', null, 'Viewer + log & detail container, start/stop/restart (kecuali yang dilindungi), membaca dan mengunduh file, menjelajah database dengan query baca-saja, menjalankan backup.'),
      h('dt', null, 'Admin'), h('dd', null, 'Semua: mengubah file, container dilindungi, query tulis, dump & unduh backup, pengaturan, pengguna, log aktivitas.'))));
  const load = async () => {
    clear(card, loading());
    let r;
    try { r = await api('/api/users'); } catch (e) { clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    clear(card, h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Pengguna'), btn('Tambah pengguna', { kind: 'primary', icon: 'plus', sm: true, onclick: create })),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Nama'), h('th', null, 'Peran'), h('th', null, '2FA'), h('th', null, 'Terakhir aktif'), h('th', { class: 'act' }, ''))),
        h('tbody', null, r.users.map((u) => h('tr', null,
          h('td', null, h('b', null, u.username), u.id === ctx.user.id && h('span', { class: 'badge accent', style: { marginLeft: '8px' } }, 'Anda'), u.disabled && h('span', { class: 'badge bad', style: { marginLeft: '8px' } }, 'nonaktif')),
          h('td', null, h('select', { class: 'field sm', style: { width: '140px' }, onchange: (e) => update(u, { role: e.target.value }) }, ['admin', 'operator', 'viewer'].map((x) => h('option', { value: x, selected: x === u.role }, ROLE_LABEL[x])))),
          h('td', null, u.twoFactor ? h('span', { class: 'badge ok' }, 'aktif') : h('span', { class: 'badge warn' }, 'menunggu')),
          h('td', { class: 'muted nowrap' }, u.lastSeen ? ago(u.lastSeen * 1000) : 'belum pernah'),
          h('td', { class: 'act' },
            iconBtn('key', 'Reset password', () => resetPassword(u), { sm: true }),
            iconBtn('shield', 'Reset 2FA', async () => { if (await confirmDialog({ title: 'Reset 2FA ' + u.username + '?', text: 'Autentikator lama tidak berlaku. Saat login berikutnya ' + u.username + ' harus memindai QR baru.', ok: 'Reset', danger: true })) update(u, { reset2FA: true }); }, { sm: true }),
            u.id !== ctx.user.id && iconBtn(u.disabled ? 'play' : 'pause', u.disabled ? 'Aktifkan' : 'Nonaktifkan', () => update(u, { disabled: !u.disabled }), { sm: true }),
            u.id !== ctx.user.id && iconBtn('trash', 'Hapus', async () => {
              if (!(await confirmDialog({ title: 'Hapus ' + u.username + '?', text: 'Akun dan semua sesinya dihapus.', ok: 'Hapus', danger: true }))) return;
              try { await api('/api/users/delete', { method: 'POST', body: { id: u.id } }); toast('Pengguna dihapus.'); load(); } catch (e) { fail(e); }
            }, { sm: true }))))))));
  };
  const update = async (u, patch) => {
    try { await api('/api/users/update', { method: 'POST', body: { id: u.id, ...patch } }); toast('Disimpan.'); } catch (e) { fail(e); }
    load();
  };
  const resetPassword = (u) => {
    const p = h('input', { class: 'field', type: 'password', autocomplete: 'new-password', minlength: 10 });
    modal({ title: 'Password baru untuk ' + u.username, body: h('label', { class: 'lbl' }, 'Password baru', p, h('span', { class: 'hint' }, 'Minimal 10 karakter. Semua sesi pengguna ini diakhiri.')),
      actions: [(close) => btn('Batal', { onclick: close }), (close) => btn('Simpan', { kind: 'primary', icon: 'check', onclick: async () => { await update(u, { password: p.value }); close(); } })] });
  };
  const create = () => {
    const name = h('input', { class: 'field', autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false' });
    const role = h('select', { class: 'field' }, ['operator', 'viewer', 'admin'].map((x) => h('option', { value: x }, ROLE_LABEL[x])));
    const pass = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
    const err = h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
    modal({ title: 'Pengguna baru', body: h('div', { class: 'form' }, h('label', { class: 'lbl' }, 'Nama pengguna', name), h('label', { class: 'lbl' }, 'Peran', role),
      h('label', { class: 'lbl' }, 'Password awal', pass, h('span', { class: 'hint' }, 'Minimal 10 karakter. Saat login pertama, pengguna memasang autentikator sendiri.')), err),
    actions: [(close) => btn('Batal', { onclick: close }), (close) => btn('Buat', { kind: 'primary', icon: 'check', onclick: async () => {
      try { await api('/api/users/create', { method: 'POST', body: { username: name.value.trim(), role: role.value, password: pass.value } }); toast('Pengguna dibuat.'); close(); load(); } catch (e) { err.textContent = e.message; err.hidden = false; }
    } })] });
  };
  load();
}

// ---------- Akun saya ----------
function account(el, ctx) {
  const cur = h('input', { class: 'field', type: 'password', autocomplete: 'current-password' });
  const next = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
  const next2 = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
  const savePw = btn('Ganti password', { kind: 'primary', icon: 'check', onclick: async () => {
    if (next.value !== next2.value) return fail(new Error('Password baru tidak sama.'));
    savePw.disabled = true;
    try { await api('/api/account/password', { method: 'POST', body: { current: cur.value, next: next.value } }); toast('Password diganti. Sesi lain diakhiri.'); cur.value = next.value = next2.value = ''; } catch (e) { fail(e); } finally { savePw.disabled = false; }
  } });
  el.append(section('Akun ' + ctx.user.username, `Peran: ${ROLE_LABEL[ctx.user.role]}`,
    h('div', { class: 'form cols' }, h('label', { class: 'lbl full' }, 'Password saat ini', cur), h('label', { class: 'lbl' }, 'Password baru', next), h('label', { class: 'lbl' }, 'Ulangi password baru', next2)),
    h('div', null, savePw)));

  const pw2 = h('input', { class: 'field', type: 'password', autocomplete: 'current-password', style: { maxWidth: '320px' } });
  const box = h('div', { class: 'stack' });
  el.append(section('Autentikator (2FA)', 'Pindah ke HP baru? Daftarkan autentikator baru. Yang lama tetap berlaku sampai yang baru dikonfirmasi.',
    h('div', { class: 'row wrap' }, pw2, btn('Daftarkan ulang', { icon: 'shield', onclick: async () => {
      let r;
      try { r = await api('/api/account/2fa', { method: 'POST', body: { password: pw2.value } }); } catch (e) { return fail(e); }
      const code = h('input', { class: 'field codein', inputmode: 'numeric', maxlength: 6, style: { maxWidth: '220px' } });
      clear(box, h('img', { class: 'qr', src: r.enroll.qr, alt: 'Kode QR', style: { margin: 0 } }), h('p', { class: 'secret' }, r.enroll.secret),
        h('div', { class: 'row' }, code, btn('Konfirmasi', { kind: 'primary', icon: 'check', onclick: async () => {
          try { await api('/api/enroll', { method: 'POST', body: { ticket: r.enroll.ticket, code: code.value } }); toast('Autentikator baru aktif. Sesi lain diakhiri.'); clear(box); pw2.value = ''; } catch (e) { fail(e); }
        } })));
      code.focus();
    } })), box));

  const sess = h('div');
  el.append(section('Sesi aktif', null, sess));
  const loadS = async () => {
    try {
      const r = await api('/api/account/sessions');
      clear(sess, h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Perangkat'), h('th', null, 'Alamat'), h('th', null, 'Masuk'), h('th', null, 'Terakhir'), h('th', { class: 'act' }, ''))),
        h('tbody', null, (r.sessions || []).map((s) => h('tr', null,
          h('td', { class: 'ellipsis', style: { maxWidth: '320px' }, title: s.ua }, s.ua || '–', s.current && h('span', { class: 'badge accent', style: { marginLeft: '8px' } }, 'ini')),
          h('td', { class: 'mono muted' }, s.ip), h('td', { class: 'muted nowrap' }, unixTime(s.created)), h('td', { class: 'muted nowrap' }, ago(s.seen * 1000)),
          h('td', { class: 'act' }, !s.current && iconBtn('close', 'Akhiri sesi', async () => { await api('/api/account/sessions/revoke', { method: 'POST', body: { id: s.id } }).catch(fail); loadS(); }, { sm: true }))))))),
      h('div', { style: { marginTop: '12px' } }, btn('Akhiri semua sesi lain', { sm: true, icon: 'logout', onclick: async () => { await api('/api/account/sessions/revoke', { method: 'POST', body: { others: true } }).catch(fail); loadS(); } })));
    } catch (e) { clear(sess, h('p', { class: 'bad' }, e.message)); }
  };
  loadS();
  void icon; void bytes;
}

// ---------- AI & API Key ----------
// External AI providers outside the built-in router. Values are stored by the
// agent in ~/.claude/providers.json; keys never come back to the browser in
// full (only "tersimpan (…tail)"). "Gunakan" writes the endpoint + key into
// ~/.claude/settings.json so new Claude Code sessions use it at once.
function ai(el) {
  const list = h('div', { class: 'stack', style: { gap: '14px' } });
  const status = h('p', { class: 'muted', style: { margin: '0 0 4px', fontSize: '13px' } });
  el.append(section('Provider AI',
    'Pilih penyedia AI di luar AI Router bawaan VPS ini. "Gunakan" menulis Base URL, API key, dan model ke ~/.claude/settings.json sehingga sesi Claude Code baru langsung memakainya; sesi yang sedang berjalan tidak berubah.',
    status, list));

  const labelOf = (d, id) => {
    if (id === 'router') return 'Router bawaan';
    const p = (d.providers || []).find((x) => x.id === id);
    return p ? p.label : id;
  };

  const load = async () => {
    clear(list, loading());
    let d;
    try { d = await act('ai.provider.list'); } catch (e) { clear(list, h('p', { class: 'bad' }, e.message)); return; }
    const active = d.active || 'router';
    const eff = d.effective || {};
    status.textContent = 'Aktif sekarang: ' + labelOf(d, active) +
      (eff.baseURL ? ' · ' + eff.baseURL : '') +
      (eff.model ? ' · model ' + eff.model : '');

    const cards = [routerCard(d.router || {}, active, load)];
    for (const p of d.providers || []) cards.push(providerCard(p, active, load));
    clear(list, ...cards);
  };

  const routerCard = (r, active, load) => {
    const on = active === 'router';
    return h('div', { class: 'card', style: { margin: 0, padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px', outline: on ? '2px solid var(--accent)' : 'none' } },
      h('div', { class: 'row', style: { gap: '8px', alignItems: 'center' } },
        h('b', { class: 'grow' }, 'Router bawaan'),
        on && h('span', { class: 'badge accent' }, 'aktif')),
      h('span', { class: 'muted', style: { fontSize: '13px' } }, '9router / OmniRoute yang terpasang di VPS ini. Claude Code memakainya secara bawaan.'),
      r.baseURL && h('span', { class: 'mono muted', style: { fontSize: '12px' } }, 'Base URL: ' + r.baseURL + (r.model ? ' · model ' + r.model : '')),
      h('div', null, btn(on ? 'Aktif' : 'Kembali ke router bawaan', { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: async () => {
        if (!(await confirmDialog({ title: 'Kembali ke router bawaan?', text: 'Claude Code di VPS ini kembali memakai AI Router (9router / OmniRoute). Sesi yang sedang berjalan tidak berubah.', ok: 'Kembali' }))) return;
        try { await act('ai.provider.use', { id: 'router' }); toast('Router bawaan aktif.'); load(); } catch (e) { fail(e); }
      } })));
  };

  const providerCard = (p, active, load) => {
    const on = active === p.id;
    const base = h('input', { class: 'field mono', value: p.baseURL || p.defaultBaseURL || '', placeholder: 'https://…', autocomplete: 'off', spellcheck: 'false' });
    const model = h('input', { class: 'field mono', value: p.model || p.defaultModel || '', placeholder: 'nama model', autocomplete: 'off', spellcheck: 'false' });
    const key = h('input', { class: 'field mono', type: 'password', autocomplete: 'off', spellcheck: 'false', placeholder: p.hasKey ? 'tersimpan (' + p.keyTail + ')' : 'sk-…' });

    const save = async (use) => {
      const body = { id: p.id, baseURL: base.value.trim(), model: model.value.trim(), apiKey: key.value.trim() };
      if (use) {
        if (!(await confirmDialog({ title: 'Gunakan ' + p.label + '?', text: 'Claude Code di VPS ini akan memakai ' + p.label + ' untuk sesi baru. Sesi yang sedang berjalan tidak berubah.', ok: 'Gunakan' }))) return;
        try { await act('ai.provider.save', body); await act('ai.provider.use', { id: p.id }); toast(p.label + ' aktif. Berlaku untuk sesi Claude Code baru.'); load(); }
        catch (e) { fail(e); }
      } else {
        try { await act('ai.provider.save', body); toast(p.label + ' disimpan.' + (key.value.trim() ? '' : ' Key lama dipertahankan.')); load(); }
        catch (e) { fail(e); }
      }
    };

    return h('div', { class: 'card', style: { margin: 0, padding: '16px', display: 'flex', flexDirection: 'column', gap: '12px', outline: on ? '2px solid var(--accent)' : 'none' } },
      h('div', { class: 'row', style: { gap: '8px', alignItems: 'center' } },
        h('b', { class: 'grow' }, p.label),
        on && h('span', { class: 'badge accent' }, 'aktif'),
        h('span', { class: 'badge ' + (p.hasKey ? 'ok' : 'warn') }, p.hasKey ? 'key tersimpan' : 'belum ada key')),
      p.hint && h('span', { class: 'muted', style: { fontSize: '13px' } }, p.hint),
      h('div', { class: 'form cols' },
        h('label', { class: 'lbl full' }, 'Base URL', base),
        h('label', { class: 'lbl' }, 'Model', model),
        h('label', { class: 'lbl' }, 'API Key', key)),
      h('div', { class: 'row wrap', style: { gap: '8px' } },
        btn('Simpan', { kind: 'primary', icon: 'check', sm: true, onclick: () => save(false) }),
        btn(on ? 'Aktif' : 'Gunakan', { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: () => save(true) }),
        p.hasKey && iconBtn('trash', 'Hapus key ' + p.label, async () => {
          if (!(await confirmDialog({ title: 'Hapus key ' + p.label + '?', text: 'Key yang tersimpan dihapus. Provider ini tidak bisa dipakai sampai key baru diisi.', ok: 'Hapus', danger: true }))) return;
          try { await act('ai.provider.clear', { id: p.id }); toast('Key dihapus.'); load(); } catch (e) { fail(e); }
        }, { sm: true })));
  };

  load();
}
