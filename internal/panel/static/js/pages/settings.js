import { t, titleParts } from '../i18n.js';
import { h, clear, icon, btn, iconBtn, act, api, bytes, ago, unixTime, empty, loading, toast, fail, modal, confirmDialog, seg, can, ROLE_LABEL } from '../ui.js';

const TABS = [
  ['general', 'Umum', 'admin'], ['files', 'File', 'admin'], ['docker', 'Docker', 'admin'], ['db', 'Database', 'admin'],
  ['backup', 'Backup', 'admin'], ['users', 'Pengguna', 'admin'], ['account', 'Akun saya', 'viewer'],
];

export default function settings(el, ctx) {
  const tabs = TABS.filter((x) => can(ctx.user, x[2]));
  let tab = ctx.route.rest[0] || tabs[0][0];
  if (!tabs.find((x) => x[0] === tab)) tab = tabs[0][0];
  const [ha, hb] = titleParts(t('Peng|aturan.'));
  const body = h('div', { dataset: { tour: 'settings-body' } });
  el.append(h('div', { class: 'head' }, h('h1', { class: 'display md' }, ha, h('em', null, hb)),
    h('div', { class: 'chips', dataset: { tour: 'settings-tabs' } }, seg(tabs.map((x) => [x[0], t(x[1])]), tab, (x) => ctx.go('#/settings/' + x)))), body);
  const views = { general, files, docker, db, backup, users, account };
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
  try { const c = await act('settings.save', patch); toast(t('Pengaturan disimpan.')); return c; } catch (e) { fail(e); return null; } finally { button && (button.disabled = false); }
}

function section(title, desc, ...kids) {
  return h('div', { class: 'card stack', style: { marginBottom: '20px', gap: '16px' } }, h('div', null, h('h2', null, title), desc && h('p', { class: 'muted', style: { margin: '6px 0 0' } }, desc)), ...kids);
}

function num(value, attrs = {}) { return h('input', { class: 'field', type: 'number', value, ...attrs }); }

// ---------- Umum ----------
function general(el, ctx) {
  withConfig(el, async (s) => {
    const name = h('input', { class: 'field', value: s.config.serverName, maxlength: 40 });
    const saveName = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: async () => { const c = await savePatch({ serverName: name.value.trim() }, saveName); if (c) ctx.setServerName(c.serverName); } });
    el.append(section(t('Server'), t('Nama yang tampil di dashboard.'), h('label', { class: 'lbl' }, t('Nama server'), name), h('div', null, saveName)));

    let ps;
    try { ps = (await api('/api/panel-settings')).settings; } catch (e) { el.append(h('p', { class: 'bad' }, e.message)); return; }
    const idle = num(ps.idleMinutes, { min: 5, max: 1440 });
    const maxH = num(ps.maxHours, { min: 1, max: 720 });
    const att = num(ps.lockAttempts, { min: 3, max: 20 });
    const lockM = num(ps.lockMinutes, { min: 1, max: 1440 });
    const save = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: async () => {
      save.disabled = true;
      try { await api('/api/panel-settings', { method: 'POST', body: { idleMinutes: +idle.value, maxHours: +maxH.value, lockAttempts: +att.value, lockMinutes: +lockM.value } }); toast(t('Disimpan.')); } catch (e) { fail(e); } finally { save.disabled = false; }
    } });
    el.append(section(t('Sesi & login'), t('Semua akun wajib password + kode autentikator (2FA).'),
      h('div', { class: 'form cols' },
        h('label', { class: 'lbl' }, t('Keluar otomatis bila diam (menit)'), idle),
        h('label', { class: 'lbl' }, t('Umur maksimum sesi (jam)'), maxH),
        h('label', { class: 'lbl' }, t('Kunci setelah gagal login (kali)'), att),
        h('label', { class: 'lbl' }, t('Lama terkunci (menit)'), lockM)),
      h('div', null, save)));
    el.append(section(t('Akses'), null,
      h('p', { style: { margin: 0 } }, t('Dashboard hanya mendengar di '), h('code', null, '127.0.0.1'), t(' VPS. Buka lewat SSH tunnel dari komputer Anda:')),
      h('pre', { class: 'logs', style: { minHeight: 0, flex: 'none' } }, `ssh -N -L 8443:127.0.0.1:${location.port || 'PORT'} user@IP-VPS\n${t('# lalu buka http://localhost:8443')}`),
      h('p', { class: 'hint', style: { margin: 0 } }, t('Mengubah cara akses (misalnya membuka ke publik) sengaja tidak bisa dari dashboard: lakukan lewat SSH di docker-compose.yml.'))));
  });
}

// ---------- File ----------
function files(el) {
  withConfig(el, (s) => {
    const roots = s.config.roots.map((r) => ({ ...r }));
    const list = h('div', { class: 'stack' });
    const draw = () => clear(list, roots.length ? roots.map((r, i) => h('div', { class: 'row wrap', style: { gap: '10px', paddingBottom: '10px', borderBottom: '1px solid var(--line-soft)' } },
      h('input', { class: 'field', style: { flex: '1 1 160px' }, value: r.name, placeholder: t('Nama'), 'aria-label': t('Nama folder'), oninput: (e) => { r.name = e.target.value; } }),
      h('input', { class: 'field mono', style: { flex: '3 1 280px' }, value: r.path, placeholder: '/home/user/proyek', 'aria-label': t('Path di host'), oninput: (e) => { r.path = e.target.value; } }),
      h('label', { class: 'check' }, h('input', { type: 'checkbox', checked: r.readOnly, onchange: (e) => { r.readOnly = e.target.checked; } }), t('Baca-saja')),
      iconBtn('trash', t('Hapus folder {name}', { name: r.name }), () => { roots.splice(i, 1); draw(); }, { sm: true }))) : empty(t('Belum ada folder')));
    draw();
    const add = btn(t('Tambah folder'), { icon: 'plus', sm: true, onclick: () => { const base = (roots.find((x) => x.id === 'home')?.path || '/home').replace(/\/+$/, '') + '/'; roots.push({ id: '', name: '', path: base, readOnly: false }); draw(); list.lastChild.querySelector('input').focus(); } });
    const saveRoots = btn(t('Simpan folder'), { kind: 'primary', icon: 'check', onclick: async () => {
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
    el.append(section(t('Folder yang bisa dibuka'), t('Path dihitung dari root VPS. Semua akses dikurung di dalam folder ini (symlink pun tidak bisa keluar). /proc, /sys, /dev dan /run ditolak; / hanya boleh baca-saja.'),
      list, h('div', { class: 'row' }, add, h('span', { class: 'spacer' }), saveRoots)));

    const edit = num(Math.round(s.config.maxEditBytes / 1024), { min: 64, max: 32768 });
    const up = num(Math.round(s.config.maxUploadBytes / 1048576), { min: 1, max: 65536 });
    const hidden = h('input', { type: 'checkbox', checked: s.config.showHidden });
    const save = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => savePatch({ maxEditBytes: +edit.value * 1024, maxUploadBytes: +up.value * 1048576, showHidden: hidden.checked }, save) });
    el.append(section(t('Batas'), null, h('div', { class: 'form cols' },
      h('label', { class: 'lbl' }, t('Ukuran maksimum file yang bisa diedit (KB)'), edit),
      h('label', { class: 'lbl' }, t('Ukuran maksimum upload (MB)'), up),
      h('label', { class: 'check full' }, hidden, t('Tampilkan file tersembunyi (.env, .git, …) secara bawaan'))), h('div', null, save)));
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
    const save = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => savePatch({ protected: [...prot], logTail: +tail.value }, save) });
    el.append(section(t('Container dilindungi'), t('Stop, restart dan jeda container ini hanya boleh oleh admin, dan harus mengetik namanya untuk konfirmasi. Cocok untuk gateway dan database.'), boxes),
      section(t('Log'), null, h('label', { class: 'lbl', style: { maxWidth: '320px' } }, t('Jumlah baris log bawaan'), tail)),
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
      h('td', null, h('input', { class: 'field sm mono', value: x.user || '', placeholder: t('{user} (bawaan)', { user: x.defaultUser }), oninput: (e) => { servers[x.name].user = e.target.value.trim(); } }))));
    const timeout = num(s.config.queryTimeoutSec, { min: 1, max: 600 });
    const maxRows = num(s.config.queryMaxRows, { min: 10, max: 50000 });
    const writes = h('input', { type: 'checkbox', checked: s.config.allowDbWrites });
    const save = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => savePatch({ dbServers: servers, queryTimeoutSec: +timeout.value, queryMaxRows: +maxRows.value, allowDbWrites: writes.checked }, save) });
    el.append(
      section(t('Server Postgres'), t('Ditemukan otomatis dari container ber-image postgres. Dashboard menjalankan psql/pg_dump di dalam container itu sendiri, jadi tidak menyimpan password database.'),
        s.dbServers.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' }, h('thead', null, h('tr', null, h('th', null, t('Aktif')), h('th', null, t('Image')), h('th', null, t('User')))), h('tbody', null, rows))) : empty(t('Tidak ada server Postgres'))),
      section(t('Query'), null, h('div', { class: 'form cols' },
        h('label', { class: 'lbl' }, t('Batas waktu query (detik)'), timeout),
        h('label', { class: 'lbl' }, t('Baris maksimum yang ditampilkan'), maxRows),
        h('label', { class: 'check full' }, writes, t('Izinkan admin menjalankan query yang mengubah data')),
        h('p', { class: 'hint full', style: { margin: 0 } }, t('Bila mati, semua query berjalan dalam transaksi baca-saja (default_transaction_read_only).')))),
      h('div', null, save));
  });
}

// ---------- Backup ----------
function backup(el) {
  withConfig(el, (s) => {
    const dir = h('input', { class: 'field mono', value: s.config.backupDir });
    const minFree = num((s.config.minFreeBytes / 1073741824).toFixed(1), { min: 0, max: 1000, step: 0.5 });
    const save = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => savePatch({ backupDir: dir.value.trim(), minFreeBytes: Math.round(+minFree.value * 1073741824) }, save) });
    el.append(section(t('Penyimpanan backup'), t('Jadwal backup diatur di menu Backup.'), h('div', { class: 'form cols' },
      h('label', { class: 'lbl full' }, t('Folder backup di VPS'), dir, h('span', { class: 'hint' }, t('Dibuat otomatis (izin 0700) dengan pemilik yang sama seperti folder induknya.'))),
      h('label', { class: 'lbl' }, t('Sisa disk minimum (GB)'), minFree, h('span', { class: 'hint' }, t('Backup, upload, salin dan ekstrak ditolak bila sisa disk akan di bawah angka ini.')))),
    h('div', null, save)));
  });
}

// ---------- Pengguna ----------
function users(el, ctx) {
  const card = h('div', { class: 'card flat' });
  el.append(card, h('div', { class: 'card', style: { marginTop: '20px' } }, h('h2', null, t('Peran')),
    h('dl', { class: 'kv', style: { marginTop: '14px' } },
      h('dt', null, 'Viewer'), h('dd', null, t('Melihat ringkasan, daftar container, image dan volume.')),
      h('dt', null, 'Operator'), h('dd', null, t('Viewer + log & detail container, start/stop/restart (kecuali yang dilindungi), membaca dan mengunduh file, menjelajah database dengan query baca-saja, menjalankan backup.')),
      h('dt', null, 'Admin'), h('dd', null, t('Semua: mengubah file, container dilindungi, query tulis, dump & unduh backup, pulihkan backup, pengaturan, pengguna, log aktivitas.')))));
  const load = async () => {
    clear(card, loading());
    let r;
    try { r = await api('/api/users'); } catch (e) { clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    clear(card, h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Pengguna')), btn(t('Tambah pengguna'), { kind: 'primary', icon: 'plus', sm: true, onclick: create })),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Peran')), h('th', null, '2FA'), h('th', null, t('Terakhir aktif')), h('th', { class: 'act' }, ''))),
        h('tbody', null, r.users.map((u) => h('tr', null,
          h('td', null, h('b', null, u.username), u.id === ctx.user.id && h('span', { class: 'badge accent', style: { marginLeft: '8px' } }, t('Anda')), u.disabled && h('span', { class: 'badge bad', style: { marginLeft: '8px' } }, t('nonaktif'))),
          h('td', null, h('select', { class: 'field sm', style: { width: '140px' }, onchange: (e) => update(u, { role: e.target.value }) }, ['admin', 'operator', 'viewer'].map((x) => h('option', { value: x, selected: x === u.role }, ROLE_LABEL[x])))),
          h('td', null, u.twoFactor ? h('span', { class: 'badge ok' }, t('aktif')) : h('span', { class: 'badge warn' }, t('menunggu'))),
          h('td', { class: 'muted nowrap' }, u.lastSeen ? ago(u.lastSeen * 1000) : t('belum pernah')),
          h('td', { class: 'act' },
            iconBtn('key', t('Reset password'), () => resetPassword(u), { sm: true }),
            iconBtn('shield', t('Reset 2FA'), async () => { if (await confirmDialog({ title: t('Reset 2FA {name}?', { name: u.username }), text: t('Autentikator lama tidak berlaku. Saat login berikutnya {name} harus memindai QR baru.', { name: u.username }), ok: t('Reset'), danger: true })) update(u, { reset2FA: true }); }, { sm: true }),
            u.id !== ctx.user.id && iconBtn(u.disabled ? 'play' : 'pause', u.disabled ? t('Aktifkan') : t('Nonaktifkan'), () => update(u, { disabled: !u.disabled }), { sm: true }),
            u.id !== ctx.user.id && iconBtn('trash', t('Hapus'), async () => {
              if (!(await confirmDialog({ title: t('Hapus {name}?', { name: u.username }), text: t('Akun dan semua sesinya dihapus.'), ok: t('Hapus'), danger: true }))) return;
              try { await api('/api/users/delete', { method: 'POST', body: { id: u.id } }); toast(t('Pengguna dihapus.')); load(); } catch (e) { fail(e); }
            }, { sm: true }))))))));
  };
  const update = async (u, patch) => {
    try { await api('/api/users/update', { method: 'POST', body: { id: u.id, ...patch } }); toast(t('Disimpan.')); } catch (e) { fail(e); }
    load();
  };
  const resetPassword = (u) => {
    const p = h('input', { class: 'field', type: 'password', autocomplete: 'new-password', minlength: 10 });
    modal({ title: t('Password baru untuk {name}', { name: u.username }), body: h('label', { class: 'lbl' }, t('Password baru'), p, h('span', { class: 'hint' }, t('Minimal 10 karakter. Semua sesi pengguna ini diakhiri.'))),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: async () => { await update(u, { password: p.value }); close(); } })] });
  };
  const create = () => {
    const name = h('input', { class: 'field', autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false' });
    const role = h('select', { class: 'field' }, ['operator', 'viewer', 'admin'].map((x) => h('option', { value: x }, ROLE_LABEL[x])));
    const pass = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
    const err = h('p', { class: 'bad', hidden: true, style: { margin: 0, fontWeight: 700 } });
    modal({ title: t('Pengguna baru'), body: h('div', { class: 'form' }, h('label', { class: 'lbl' }, t('Nama pengguna'), name), h('label', { class: 'lbl' }, t('Peran'), role),
      h('label', { class: 'lbl' }, t('Password awal'), pass, h('span', { class: 'hint' }, t('Minimal 10 karakter. Saat login pertama, pengguna memasang autentikator sendiri.'))), err),
    actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Buat'), { kind: 'primary', icon: 'check', onclick: async () => {
      try { await api('/api/users/create', { method: 'POST', body: { username: name.value.trim(), role: role.value, password: pass.value } }); toast(t('Pengguna dibuat.')); close(); load(); } catch (e) { err.textContent = e.message; err.hidden = false; }
    } })] });
  };
  load();
}

// ---------- Akun saya ----------
function account(el, ctx) {
  const cur = h('input', { class: 'field', type: 'password', autocomplete: 'current-password' });
  const next = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
  const next2 = h('input', { class: 'field', type: 'password', autocomplete: 'new-password' });
  const savePw = btn(t('Ganti password'), { kind: 'primary', icon: 'check', onclick: async () => {
    if (next.value !== next2.value) return fail(new Error(t('Password baru tidak sama.')));
    savePw.disabled = true;
    try { await api('/api/account/password', { method: 'POST', body: { current: cur.value, next: next.value } }); toast(t('Password diganti. Sesi lain diakhiri.')); cur.value = next.value = next2.value = ''; } catch (e) { fail(e); } finally { savePw.disabled = false; }
  } });
  el.append(section(t('Akun {name}', { name: ctx.user.username }), t('Peran: {role}', { role: ROLE_LABEL[ctx.user.role] }),
    h('div', { class: 'form cols' }, h('label', { class: 'lbl full' }, t('Password saat ini'), cur), h('label', { class: 'lbl' }, t('Password baru'), next), h('label', { class: 'lbl' }, t('Ulangi password baru'), next2)),
    h('div', null, savePw)));

  const pw2 = h('input', { class: 'field', type: 'password', autocomplete: 'current-password', style: { maxWidth: '320px' } });
  const box = h('div', { class: 'stack' });
  el.append(section(t('Autentikator (2FA)'), t('Pindah ke HP baru? Daftarkan autentikator baru. Yang lama tetap berlaku sampai yang baru dikonfirmasi.'),
    h('div', { class: 'row wrap' }, pw2, btn(t('Daftarkan ulang'), { icon: 'shield', onclick: async () => {
      let r;
      try { r = await api('/api/account/2fa', { method: 'POST', body: { password: pw2.value } }); } catch (e) { return fail(e); }
      const code = h('input', { class: 'field codein', inputmode: 'numeric', maxlength: 6, style: { maxWidth: '220px' } });
      clear(box, h('img', { class: 'qr', src: r.enroll.qr, alt: t('Kode QR'), style: { margin: 0 } }), h('p', { class: 'secret' }, r.enroll.secret),
        h('div', { class: 'row' }, code, btn(t('Konfirmasi'), { kind: 'primary', icon: 'check', onclick: async () => {
          try { await api('/api/enroll', { method: 'POST', body: { ticket: r.enroll.ticket, code: code.value } }); toast(t('Autentikator baru aktif. Sesi lain diakhiri.')); clear(box); pw2.value = ''; } catch (e) { fail(e); }
        } })));
      code.focus();
    } })), box));

  const sess = h('div');
  el.append(section(t('Sesi aktif'), null, sess));
  const loadS = async () => {
    try {
      const r = await api('/api/account/sessions');
      clear(sess, h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Perangkat')), h('th', null, t('Alamat')), h('th', null, t('Masuk¦signedin')), h('th', null, t('Terakhir')), h('th', { class: 'act' }, ''))),
        h('tbody', null, (r.sessions || []).map((s) => h('tr', null,
          h('td', { class: 'ellipsis', style: { maxWidth: '320px' }, title: s.ua }, s.ua || '–', s.current && h('span', { class: 'badge accent', style: { marginLeft: '8px' } }, t('ini'))),
          h('td', { class: 'mono muted' }, s.ip), h('td', { class: 'muted nowrap' }, unixTime(s.created)), h('td', { class: 'muted nowrap' }, ago(s.seen * 1000)),
          h('td', { class: 'act' }, !s.current && iconBtn('close', t('Akhiri sesi'), async () => { await api('/api/account/sessions/revoke', { method: 'POST', body: { id: s.id } }).catch(fail); loadS(); }, { sm: true }))))))),
      h('div', { style: { marginTop: '12px' } }, btn(t('Akhiri semua sesi lain'), { sm: true, icon: 'logout', onclick: async () => { await api('/api/account/sessions/revoke', { method: 'POST', body: { others: true } }).catch(fail); loadS(); } })));
    } catch (e) { clear(sess, h('p', { class: 'bad' }, e.message)); }
  };
  loadS();
  void icon; void bytes;
}
