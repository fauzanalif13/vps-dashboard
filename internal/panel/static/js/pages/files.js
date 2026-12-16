import { h, clear, icon, btn, iconBtn, act, download, bytes, dateTime, empty, loading, toast, fail, modal, confirmDialog, promptDialog, can, actURL } from '../ui.js';
import { t, tr, locale, titleParts } from '../i18n.js';

const ARCHIVE = /\.(zip|tar|tar\.gz|tgz)$/i;
const join = (dir, name) => (dir && dir !== '.' ? dir + '/' + name : name);
const parent = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');

export default function files(el, ctx) {
  const admin = can(ctx.user, 'admin');
  let info = null; // roots, limits
  let rootId = ctx.route.query.get('root') || localStorage.getItem('vd.root') || '';
  let path = ctx.route.query.get('path') || '';
  let entries = [];
  let readOnly = true;
  let hidden = localStorage.getItem('vd.hidden') === '1';
  const sel = new Set();
  let stopped = false;

  const rootsBar = h('div', { class: 'chips' });
  const crumbs = h('div', { class: 'crumbs grow' });
  const toolbar = h('div', { class: 'row wrap' });
  const selbar = h('div', { class: 'selbar', hidden: true });
  const tbody = h('tbody');
  const status = h('div', { class: 'muted', style: { padding: '12px 24px', fontSize: '12.5px' } });
  const card = h('div', { class: 'card flat', dataset: { tour: 'files-card' } },
    h('div', { class: 'cardhead' }, crumbs, toolbar),
    selbar,
    h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null,
        h('th', { style: { width: '36px' } }, h('input', { type: 'checkbox', 'aria-label': t('Pilih semua'), onchange: (e) => { sel.clear(); if (e.target.checked) entries.forEach((x) => sel.add(x.name)); drawRows(); } })),
        h('th', null, t('Nama')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'hide-sm' }, t('Izin')), h('th', { class: 'hide-sm' }, t('Pemilik')), h('th', { class: 'hide-sm' }, t('Diubah')), h('th', { class: 'act' }, ''))),
      tbody)),
    status);
  const [ta, tb] = titleParts(t('File |server.'));
  el.append(h('div', { class: 'head' }, h('h1', { class: 'display md' }, ta, h('em', null, tb)), rootsBar), card);

  const setURL = () => {
    const q = new URLSearchParams({ root: rootId });
    if (path) q.set('path', path);
    history.replaceState(null, '', '#/files?' + q.toString());
    localStorage.setItem('vd.root', rootId);
  };
  const nav = (p) => { path = p; sel.clear(); setURL(); load(); };
  const root = () => info.roots.find((r) => r.id === rootId);
  const writable = () => admin && !readOnly;

  // Drag and drop upload
  card.addEventListener('dragover', (e) => { if (writable() && e.dataTransfer.types.includes('Files')) { e.preventDefault(); card.classList.add('drop'); } });
  card.addEventListener('dragleave', (e) => { if (!card.contains(e.relatedTarget)) card.classList.remove('drop'); });
  card.addEventListener('drop', (e) => { e.preventDefault(); card.classList.remove('drop'); if (writable() && e.dataTransfer.files.length) upload([...e.dataTransfer.files]); });

  async function start() {
    clear(tbody, h('tr', null, h('td', { colspan: 7 }, loading())));
    try { info = await act('files.roots'); } catch (e) { clear(tbody, h('tr', null, h('td', { colspan: 7 }, h('p', { class: 'bad' }, e.message)))); return; }
    if (!info.roots.length) { clear(card, empty(t('Belum ada folder'), t('Tambahkan folder di Pengaturan → File.'), admin && h('a', { class: 'btn primary plain', href: '#/settings/files' }, t('Buka pengaturan')))); return; }
    if (!root()) { rootId = info.roots[0].id; path = ''; }
    if (ctx.route.query.get('hidden') == null && info.showHidden && localStorage.getItem('vd.hidden') == null) hidden = true;
    drawRoots();
    setURL();
    load();
  }

  function drawRoots() {
    clear(rootsBar, info.roots.map((r) => h('button', { class: 'chip', type: 'button', style: r.id === rootId ? { background: 'var(--accent)', color: 'var(--on-accent)', borderColor: 'var(--accent)' } : null,
      title: r.ok ? t('{path} · sisa {size}', { path: r.path, size: bytes(r.free) }) : t('{path} · tidak bisa dibuka', { path: r.path }), onclick: () => { rootId = r.id; drawRoots(); nav(''); } },
    r.readOnly ? icon('lock', 14) : icon('folder', 14), r.name)));
  }

  async function load() {
    if (stopped) return;
    try {
      const r = await act('files.list', { root: rootId, path, hidden });
      entries = r.entries;
      readOnly = r.readOnly;
      path = r.path === '.' ? '' : r.path;
      for (const n of [...sel]) if (!entries.find((x) => x.name === n)) sel.delete(n);
      drawCrumbs();
      drawToolbar();
      drawRows();
      const rt = root();
      status.textContent = [
        r.count > entries.length ? t('{n} item ({m} tersembunyi/terpotong)', { n: r.count, m: r.count - entries.length }) : t('{n} item', { n: r.count }),
        rt.path + (path ? '/' + path : ''),
        rt.ok ? t('sisa disk {size}', { size: bytes(rt.free) }) : null,
        readOnly ? t('baca-saja') : null,
      ].filter(Boolean).join(' · ');
    } catch (e) {
      clear(tbody, h('tr', null, h('td', { colspan: 7 }, empty(t('Tidak bisa dibuka'), e.message, path && btn(t('Kembali ke atas'), { onclick: () => nav(parent(path)) })))));
    }
  }

  function drawCrumbs() {
    const parts = path ? path.split('/') : [];
    const kids = [h('button', { type: 'button', onclick: () => nav('') }, root().name)];
    parts.forEach((p, i) => { kids.push(h('span', { class: 'sl' }, '/')); kids.push(h('button', { type: 'button', onclick: () => nav(parts.slice(0, i + 1).join('/')) }, p)); });
    clear(crumbs, kids);
  }

  function drawToolbar() {
    clear(toolbar,
      iconBtn('search', t('Cari file'), searchDialog, { sm: true }),
      h('label', { class: 'check', style: { fontSize: '13px' } }, h('input', { type: 'checkbox', checked: hidden, onchange: (e) => { hidden = e.target.checked; localStorage.setItem('vd.hidden', hidden ? '1' : '0'); load(); } }), t('Tersembunyi')),
      iconBtn('refresh', t('Muat ulang'), load, { sm: true }),
      writable() && btn(t('Folder'), { sm: true, icon: 'plus', onclick: newFolder }),
      writable() && btn(t('File'), { sm: true, icon: 'file', onclick: newFile }),
      writable() && btn(t('Upload'), { sm: true, kind: 'primary', icon: 'upload', onclick: pickUpload }));
  }

  function drawSelbar() {
    selbar.hidden = sel.size === 0;
    if (!sel.size) return;
    const paths = [...sel].map((n) => join(path, n));
    clear(selbar, h('span', null, t('{n} dipilih', { n: sel.size })), h('span', { class: 'spacer' }),
      btn(t('Unduh'), { sm: true, icon: 'download', onclick: () => download('files.download', { root: rootId, paths }) }),
      writable() && btn(t('Kompres'), { sm: true, icon: 'zip', onclick: () => compress(paths) }),
      writable() && btn(t('Hapus'), { sm: true, icon: 'trash', onclick: () => remove(paths) }),
      btn(t('Batal'), { sm: true, onclick: () => { sel.clear(); drawRows(); } }));
  }

  function drawRows() {
    drawSelbar();
    const rows = [];
    if (path) rows.push(h('tr', null, h('td'), h('td', { colspan: 6 }, h('button', { class: 'linklike', onclick: () => nav(parent(path)) }, h('span', { class: 'ficon' }, icon('up', 16)), '..'))));
    for (const e of entries) {
      const isDir = e.type === 'dir' || e.type === 'dirlink';
      const p = join(path, e.name);
      rows.push(h('tr', null,
        h('td', null, h('input', { type: 'checkbox', 'aria-label': t('Pilih {name}', { name: e.name }), checked: sel.has(e.name), onchange: (ev) => { ev.target.checked ? sel.add(e.name) : sel.delete(e.name); drawSelbar(); } })),
        h('td', { class: 'fill' }, h('button', { class: 'linklike', style: { maxWidth: '100%' }, onclick: () => (isDir ? nav(p) : e.type === 'file' ? openFile(p, e) : null) },
          h('span', { class: 'ficon' + (isDir ? ' dir' : '') }, icon(isDir ? 'folder' : e.type === 'link' ? 'link' : ARCHIVE.test(e.name) ? 'zip' : 'file', 16)),
          h('span', { class: 'ellipsis' }, e.name)),
          e.target && h('div', { class: 'muted mono ellipsis', style: { fontSize: '12px', paddingLeft: '42px' } }, '→ ' + e.target)),
        h('td', { class: 'num' }, isDir ? '' : bytes(e.size)),
        h('td', { class: 'mono muted hide-sm', title: e.mode }, e.perm),
        h('td', { class: 'muted hide-sm nowrap' }, e.owner + ':' + e.group),
        h('td', { class: 'muted hide-sm nowrap' }, dateTime(e.mtime)),
        h('td', { class: 'act' }, rowMenu(e, p, isDir))));
    }
    if (!entries.length) rows.push(h('tr', null, h('td', { colspan: 7 }, empty(t('Folder kosong'), writable() ? t('Tarik file ke sini untuk upload.') : ''))));
    clear(tbody, rows);
  }

  function rowMenu(e, p, isDir) {
    const items = [
      !isDir && e.type === 'file' && ['eye', t('Buka'), () => openFile(p, e)],
      ['download', isDir ? t('Unduh (zip)') : t('Unduh'), () => download('files.download', { root: rootId, path: p })],
      writable() && ['edit', t('Ganti nama'), () => rename(p, e.name)],
      writable() && ['move', t('Pindahkan'), () => move(p)],
      writable() && ['copy', t('Salin'), () => copy(p, e.name)],
      writable() && ['chmod', t('Izin (chmod)'), () => chmod(p, e)],
      writable() && !isDir && ARCHIVE.test(e.name) && ['extract', t('Ekstrak'), () => extract(p, e.name)],
      writable() && isDir && ['zip', t('Kompres'), () => compress([p])],
      writable() && ['trash', t('Hapus'), () => remove([p])],
    ].filter(Boolean);
    const wrap = h('span', { class: 'rel', style: { display: 'inline-block' } });
    const b = iconBtn('more', t('Aksi untuk {name}', { name: e.name }), () => {
      if (wrap.querySelector('.menu')) { wrap.querySelector('.menu').remove(); return; }
      document.querySelectorAll('.filemenu').forEach((m) => m.remove());
      const m = h('div', { class: 'menu filemenu', role: 'menu', style: { textAlign: 'left' } }, items.map(([ic, label, fn]) => h('button', { role: 'menuitem', class: ic === 'trash' ? 'bad' : '', onclick: () => { m.remove(); fn(); } }, icon(ic, 17), label)));
      wrap.appendChild(m);
      const off = (ev) => { if (!wrap.contains(ev.target)) { m.remove(); document.removeEventListener('click', off); } };
      setTimeout(() => document.addEventListener('click', off));
    }, { sm: true });
    wrap.appendChild(b);
    return wrap;
  }

  // ----- actions -----
  async function run(name, params, okMsg) {
    try { const r = await act(name, { root: rootId, ...params }); if (okMsg) toast(okMsg); sel.clear(); await load(); return r || true; } catch (e) { fail(e); return null; }
  }
  async function newFolder() {
    const n = await promptDialog({ title: t('Folder baru'), label: t('Nama folder'), ok: t('Buat') });
    if (n) run('files.mkdir', { path: join(path, n.trim()) }, t('Folder dibuat.'));
  }
  async function newFile() {
    const n = await promptDialog({ title: t('File baru'), label: t('Nama file'), ok: t('Buat') });
    if (!n) return;
    const p = join(path, n.trim());
    if (await run('files.write', { path: p, content: '' })) openFile(p, { name: n.trim(), size: 0 });
  }
  async function rename(p, name) {
    const n = await promptDialog({ title: t('Ganti nama'), label: t('Nama baru'), value: name, ok: t('Ganti') });
    if (n && n !== name) run('files.rename', { path: p, to: join(parent(p), n.trim()) }, t('Nama diganti.'));
  }
  async function move(p) {
    const n = await promptDialog({ title: t('Pindahkan'), label: t('Path tujuan (relatif dari {root})', { root: root().name }), value: p, ok: t('Pindahkan'), hint: t('Contoh: arsip/{name}. Folder tujuan harus sudah ada.', { name: p.split('/').pop() }) });
    if (n && n !== p) run('files.rename', { path: p, to: n.trim().replace(/^\/+/, '') }, t('Dipindahkan.'));
  }
  async function copy(p, name) {
    const dot = name.lastIndexOf('.');
    const def = join(parent(p), dot > 0 ? name.slice(0, dot) + t(' (salinan)') + name.slice(dot) : name + t(' (salinan)'));
    const n = await promptDialog({ title: t('Salin'), label: t('Path salinan'), value: def, ok: t('Salin') });
    if (n) run('files.copy', { path: p, to: n.trim().replace(/^\/+/, '') }, t('Disalin.'));
  }
  async function remove(paths) {
    const many = paths.length > 1;
    const ok = await confirmDialog({ title: many ? t('Hapus {n} item?', { n: paths.length }) : t('Hapus {name}?', { name: paths[0].split('/').pop() }), text: t('Penghapusan permanen, tidak ada tempat sampah. Folder ikut terhapus beserta isinya.'), ok: t('Hapus'), danger: true, typeToConfirm: many || entries.find((x) => join(path, x.name) === paths[0])?.type === 'dir' ? t('hapus') : null });
    if (ok) run('files.delete', { paths }, t('Dihapus.'));
  }
  async function compress(paths) {
    const base = paths.length === 1 ? paths[0].split('/').pop() : t('arsip');
    const fmt = h('select', { class: 'field' }, h('option', { value: 'zip' }, '.zip'), h('option', { value: 'tar.gz' }, '.tar.gz'));
    const name = h('input', { class: 'field', value: base });
    modal({ title: t('Kompres'), body: h('div', { class: 'form' }, h('label', { class: 'lbl' }, t('Nama arsip'), name), h('label', { class: 'lbl' }, t('Format'), fmt)),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Kompres'), { kind: 'primary', icon: 'zip', onclick: async () => {
        close();
        toast(t('Mengompres…'));
        run('files.compress', { paths, to: join(path, name.value.trim() + '.' + fmt.value), format: fmt.value }, t('Arsip dibuat.'));
      } })] });
  }
  async function extract(p, name) {
    const def = join(parent(p), name.replace(ARCHIVE, ''));
    const to = h('input', { class: 'field', value: def });
    const ow = h('input', { type: 'checkbox' });
    modal({ title: t('Ekstrak {name}', { name }), body: h('div', { class: 'form' }, h('label', { class: 'lbl' }, t('Ke folder'), to, h('span', { class: 'hint' }, t('Relatif dari {root}. Dibuat jika belum ada. Symlink di dalam arsip dilewati.', { root: root().name }))), h('label', { class: 'check' }, ow, t('Timpa file yang sudah ada'))),
      actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Ekstrak'), { kind: 'primary', icon: 'extract', onclick: async () => {
        close();
        toast(t('Mengekstrak…'));
        const r = await run('files.extract', { path: p, to: to.value.trim().replace(/^\/+/, ''), overwrite: ow.checked });
        if (r) toast(t('{n} file diekstrak.', { n: r.files }));
      } })] });
  }
  async function chmod(p, e) {
    const mode = h('input', { class: 'field mono', value: e.perm.replace(/^0(?=\d{3}$)/, ''), maxlength: 4 });
    const rec = h('input', { type: 'checkbox' });
    modal({ title: t('Izin {name}', { name: e.name }), body: h('div', { class: 'form' }, h('label', { class: 'lbl' }, t('Mode (oktal)'), mode, h('span', { class: 'hint' }, t('Umum: 644 file, 755 folder/skrip, 600 rahasia. Sekarang: {mode}', { mode: e.mode }))),
      (e.type === 'dir') && h('label', { class: 'check' }, rec, t('Terapkan ke semua isi folder'))),
    actions: [(close) => btn(t('Batal'), { onclick: close }), (close) => btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => { close(); run('files.chmod', { path: p, mode: mode.value.trim(), recursive: rec.checked }, t('Izin diubah.')); } })] });
  }
  async function searchDialog() {
    const q = h('input', { class: 'field', placeholder: t('Bagian nama file…') });
    const out = h('div', { class: 'stack', style: { marginTop: '12px' } });
    const go = async () => {
      clear(out, loading());
      try {
        const r = await act('files.search', { root: rootId, path, q: q.value });
        clear(out, r.results.length ? h('ul', { class: 'list' }, r.results.map((x) => h('li', null, h('span', { class: 'ficon' + (x.type === 'dir' ? ' dir' : '') }, icon(x.type === 'dir' ? 'folder' : 'file', 15)),
          h('button', { class: 'linklike grow', onclick: () => { m.close(); if (x.type === 'dir') nav(x.path); else { nav(parent(x.path)); openFile(x.path, { name: x.path.split('/').pop() }); } } }, h('span', { class: 'mono', style: { overflowWrap: 'anywhere' } }, x.path))))) : empty(t('Tidak ditemukan')),
        r.partial && h('p', { class: 'hint' }, t('Pencarian dihentikan lebih awal (terlalu banyak file atau hasil). Persempit foldernya.')));
      } catch (e) { clear(out, h('p', { class: 'bad' }, e.message)); }
    };
    q.addEventListener('keydown', (e) => { if (e.key === 'Enter') go(); });
    const m = modal({ title: t('Cari di {name}', { name: path || root().name }), size: 'mid', body: h('div', null, h('div', { class: 'row' }, q, btn(t('Cari'), { kind: 'primary', icon: 'search', onclick: go })), h('p', { class: 'hint' }, t('Mencari nama file di folder ini dan subfoldernya (node_modules dan .git dilewati).')), out) });
  }

  // ----- upload -----
  function pickUpload() {
    const input = h('input', { type: 'file', multiple: true, hidden: true, onchange: () => { upload([...input.files]); input.remove(); } });
    document.body.appendChild(input);
    input.click();
  }
  async function upload(list) {
    const bars = list.map((f) => {
      const bar = h('i');
      const line = h('div', { class: 'stack', style: { gap: '6px' } }, h('div', { class: 'row' }, h('span', { class: 'ellipsis grow' }, f.name), h('span', { class: 'muted' }, bytes(f.size))), h('div', { class: 'progress' }, bar));
      return { f, bar, line, err: null };
    });
    const m = modal({ title: t('Upload {n} file', { n: list.length }), body: h('div', { class: 'stack' }, bars.map((b) => b.line)) });
    const dest = path;
    for (const b of bars) {
      if (b.f.size > info.maxUpload) { b.line.append(h('span', { class: 'bad' }, t('Melebihi batas upload {size}', { size: bytes(info.maxUpload) }))); continue; }
      let overwrite = false;
      if (dest === path && entries.find((x) => x.name === b.f.name)) {
        overwrite = await confirmDialog({ title: t('Timpa {name}?', { name: b.f.name }), text: t('File dengan nama ini sudah ada di folder.'), ok: t('Timpa'), danger: true });
        if (!overwrite) { b.line.append(h('span', { class: 'muted' }, t('Dilewati'))); continue; }
      }
      try {
        await xhrUpload(b.f, { root: rootId, path: dest, name: b.f.name, overwrite }, (p) => { b.bar.style.width = (p * 100).toFixed(1) + '%'; });
        b.bar.style.width = '100%';
      } catch (e) { b.line.append(h('span', { class: 'bad' }, e.message)); }
    }
    load();
    if (bars.every((b) => b.bar.style.width === '100%')) { setTimeout(() => m.close(), 600); toast(t('Upload selesai.')); }
  }

  function openFile(p) { return openEditor({ rootId, root: root(), path: p, writable: writable() }); }

  start();
  return () => { stopped = true; document.querySelectorAll('.filemenu').forEach((m) => m.remove()); };
}

function xhrUpload(file, params, onProgress) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('POST', '/api/a/files.upload?p=' + encodeURIComponent(JSON.stringify(params)));
    x.setRequestHeader('X-Requested-With', 'vpsdash');
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total); };
    x.onload = () => {
      let msg = t('Upload gagal ({status})', { status: x.status });
      try { msg = tr(JSON.parse(x.responseText).error) || msg; } catch { /* ignore */ }
      x.status >= 200 && x.status < 300 ? resolve() : reject(new Error(msg));
    };
    x.onerror = () => reject(new Error(t('Koneksi terputus')));
    x.send(file);
  });
}

// ----- viewer / editor -----
async function openEditor({ rootId, root, path: p, writable: canWrite }) {
  if (IMAGE.test(p)) return openImage({ rootId, root, path: p });
  const area = h('textarea', { class: 'field code', spellcheck: 'false', style: { width: '100%', height: '100%', minHeight: '300px', resize: 'none' } });
  const info = h('span', { class: 'muted', style: { fontSize: '12.5px' } });
  let mtime = 0, dirty = false, writable = false;
  const saveBtn = btn(t('Simpan'), { kind: 'primary', icon: 'check', onclick: () => save(false) });
  saveBtn.hidden = true;
  const m = modal({
    title: p.split('/').pop(), size: 'wide',
    body: h('div', { style: { display: 'flex', flexDirection: 'column', height: '100%', gap: '10px' } }, h('div', { class: 'row' }, h('span', { class: 'mono muted ellipsis grow' }, root.path + '/' + p), info), area),
    actions: [
      () => btn(t('Unduh'), { icon: 'download', onclick: () => download('files.download', { root: rootId, path: p }) }),
      (close) => btn(t('Tutup'), { onclick: async () => { if (dirty && !(await confirmDialog({ title: t('Buang perubahan?'), text: t('Perubahan belum disimpan.'), ok: t('Buang'), danger: true }))) return; close(); } }),
      () => saveBtn,
    ],
  });
  area.value = t('Memuat…');
  area.disabled = true;
  try {
    const r = await act('files.read', { root: rootId, path: p });
    if (r.tooBig) { area.value = t('File {size} lebih besar dari batas edit ({max}). Unduh untuk melihatnya, atau naikkan batas di Pengaturan → File.', { size: bytes(r.size), max: bytes(r.max) }); return; }
    if (r.binary) { area.value = t('File biner ({size}). Unduh untuk membukanya.', { size: bytes(r.size) }); return; }
    area.value = r.content;
    mtime = r.mtime;
    writable = canWrite;
    area.disabled = false;
    area.readOnly = !writable;
    saveBtn.hidden = !writable;
    info.textContent = writable ? `${bytes(r.size)} · ${r.perm}` : t('{size} · {perm} · baca-saja', { size: bytes(r.size), perm: r.perm });
  } catch (e2) { area.value = e2.message; return; }
  area.addEventListener('input', () => { dirty = true; info.textContent = t('Belum disimpan'); });
  area.addEventListener('keydown', (ev) => {
    if ((ev.ctrlKey || ev.metaKey) && ev.key === 's') { ev.preventDefault(); if (writable) save(false); }
    if (ev.key === 'Tab' && !ev.shiftKey && writable) { ev.preventDefault(); const s = area.selectionStart; area.setRangeText('\t', s, area.selectionEnd, 'end'); dirty = true; }
  });
  area.focus();
  async function save(force) {
    saveBtn.disabled = true;
    try {
      const r = await act('files.write', { root: rootId, path: p, content: area.value, mtime, overwrite: force });
      mtime = r.mtime; dirty = false;
      info.textContent = t('Tersimpan {time} · {size}', { time: new Date().toLocaleTimeString(locale()), size: bytes(r.size) });
      toast(t('Tersimpan.'));
    } catch (e2) {
      if (e2.status === 409 && !force) {
        if (await confirmDialog({ title: t('File berubah'), text: t('{msg}. Timpa dengan versi Anda?', { msg: e2.message }), ok: t('Timpa'), danger: true })) return save(true);
      } else fail(e2);
    } finally { saveBtn.disabled = false; }
  }
  return m;
}

const IMAGE = /\.(png|jpe?g|gif|webp|bmp)$/i;

function openImage({ rootId, root, path: p }) {
  const msg = h('p', { class: 'muted', hidden: true, style: { margin: 0 } });
  const img = h('img', { src: actURL('files.view', { root: rootId, path: p }), alt: p.split('/').pop(),
    onerror: () => { img.hidden = true; msg.hidden = false; msg.textContent = t('Gambar tidak bisa ditampilkan. Unduh untuk membukanya.'); },
    onload: () => { info.textContent = t('{w} × {h} px', { w: img.naturalWidth, h: img.naturalHeight }); } });
  const info = h('span', { class: 'muted', style: { fontSize: '12.5px' } });
  return modal({
    title: p.split('/').pop(), size: 'wide',
    body: h('div', { class: 'stack' }, h('div', { class: 'row' }, h('span', { class: 'mono muted ellipsis grow' }, root.path + '/' + p), info), h('div', { class: 'imgview' }, img, msg)),
    actions: [() => btn(t('Unduh'), { icon: 'download', onclick: () => download('files.download', { root: rootId, path: p }) }), (close) => btn(t('Tutup'), { onclick: close })],
  });
}
