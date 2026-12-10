import { h, clear, icon, btn, iconBtn, act, bytes, pct, can, toast, fail, confirmDialog, loading, empty } from '../ui.js';

// Cleaning: what is taking up space, and a short list of safe cleanups. The
// scan only reads sizes; deletions hit fixed, whitelisted targets in the agent
// (never a path typed in the page) and always ask first.

const catLabel = { docker: 'Docker', cache: 'Cache', files: 'Berkas' };

function summaryTile(label, value, unit, foot, kind) {
  return h('div', { class: 'tile ' + (kind || 'dark'), style: { minHeight: 0 } },
    h('div', { class: 'eyebrow' }, label),
    h('div', { class: 'big', style: { fontSize: 'clamp(34px, 4vw, 54px)' } }, value, unit ? h('small', null, unit) : null),
    foot && h('div', { class: 'foot', style: { marginTop: '10px' } }, foot));
}

function pathCell(paths) {
  if (!paths || !paths.length) return h('span', { class: 'muted' }, '–');
  return h('span', { class: 'mono', style: { fontSize: '12px', overflowWrap: 'anywhere' } },
    paths[0], paths.length > 1 ? h('span', { class: 'faint' }, ' +' + (paths.length - 1)) : null);
}

export default function clean(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const summary = h('div', { class: 'grid g3', style: { marginBottom: '20px' } });
  const dockerCard = h('div', { class: 'card flat', style: { marginBottom: '20px' } });
  const filesCard = h('div', { class: 'card flat', style: { marginBottom: '20px' } });
  const bigCard = h('div', { class: 'card flat' });

  const scanBtn = h('button', { class: 'chip', type: 'button', title: 'Pindai ulang', onclick: () => load() }, icon('refresh', 15), 'Pindai ulang');

  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'Bersih', h('em', null, 'kan.')),
      h('div', { class: 'chips' }, scanBtn)),
    h('p', { class: 'sub' }, 'Telusuri berkas dan data Docker yang bisa dihapus agar penyimpanan tetap lega. Pemindaian hanya membaca ukuran; penghapusan memakai daftar pembersihan yang aman, menjalankan di server, dan selalu meminta konfirmasi.'),
    summary, dockerCard, filesCard, bigCard);

  let data = null;

  async function prune(it) {
    const text = (it.desc || '') + (it.size ? ` Perkiraan ruang: ${bytes(it.size)}.` : '');
    const ok = await confirmDialog({
      title: 'Bersihkan ' + it.label + '?',
      text,
      ok: 'Bersihkan', danger: true,
      typeToConfirm: it.dangerous ? it.id : null,
    });
    if (!ok) return;
    try {
      toast('Membersihkan ' + it.label + '…');
      const r = await act('clean.prune', { target: it.id });
      toast(`${it.label}: ${bytes(r.reclaimed)} dibebaskan.`);
      load();
    } catch (e) { fail(e); }
  }

  function itemRow(it, withCat) {
    return h('tr', null,
      h('td', null, h('div', { class: 'row', style: { gap: '9px' } }, icon(it.category === 'docker' ? 'box' : 'folder', 17),
        h('span', { class: 'ellipsis', style: { fontWeight: 700 } }, it.label))),
      withCat && h('td', { class: 'hide-sm' }, h('span', { class: 'badge' }, catLabel[it.category] || it.category)),
      h('td', { class: 'hide-sm' }, pathCell(it.paths)),
      h('td', { class: 'num' }, bytes(it.size), it.truncated ? h('span', { class: 'faint', title: 'Sebagian tidak dihitung (terlalu banyak berkas)' }, ' *') : null),
      h('td', { class: 'num hide-sm' }, it.count ? it.count : '–'),
      h('td', { class: 'act' },
        it.dangerous ? h('span', { class: 'badge warn', title: it.desc }, 'hati-hati') : null,
        admin ? iconBtn('trash', 'Bersihkan ' + it.label, () => prune(it), { sm: true }) : h('span', { class: 'faint' }, 'admin')));
  }

  function dockerRow(it) {
    const action = admin ? iconBtn('trash', 'Bersihkan ' + it.label, () => prune(it), { sm: true }) : h('span', { class: 'faint' }, 'admin');
    return h('tr', null,
      h('td', null, h('div', { class: 'row', style: { gap: '9px' } }, icon('box', 17), h('span', { style: { fontWeight: 700 } }, it.label))),
      h('td', { class: 'muted hide-sm', style: { fontSize: '12.5px', maxWidth: '360px' } }, it.desc),
      h('td', { class: 'num' }, bytes(it.size)),
      h('td', { class: 'num' }, it.count || 0),
      h('td', { class: 'act' },
        it.dangerous ? h('span', { class: 'badge warn', title: it.desc }, 'hati-hati') : null,
        action));
  }

  function bigRow(f) {
    return h('tr', null,
      h('td', { class: 'mono', style: { fontSize: '12.5px', overflowWrap: 'anywhere' } }, f.path),
      h('td', { class: 'num' }, bytes(f.size)));
  }

  function render() {
    const d = data;
    const root = (d.disks || []).find((x) => x.mount === '/') || (d.disks || [])[0];
    const usedPct = root && root.total ? (root.used / root.total) * 100 : 0;
    const items = d.items || [];
    const reclaim = items.filter((i) => i.deletable).reduce((s, i) => s + (i.size || 0), 0);

    clear(summary,
      summaryTile('Bisa dibebaskan', bytes(reclaim), '', 'perkiraan dari item di bawah', 'lime'),
      summaryTile('Sisa disk ' + (root ? root.mount : ''), root ? bytes(root.free) : '–', '',
        root ? `dari ${bytes(root.total)}` : '–', 'dark'),
      summaryTile('Disk terpakai', Math.round(usedPct), '%',
        root ? `${bytes(root.used)} terpakai` : '–', 'sky'));

    const docker = items.filter((i) => i.category === 'docker');
    clear(dockerCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Docker'),
        h('span', { class: 'muted' }, `bisa dibebaskan ${bytes(docker.reduce((s, i) => s + (i.size || 0), 0))}`)),
      d.dockerError
        ? h('p', { class: 'bad', style: { padding: '0 24px 18px', margin: 0 } }, 'Docker tidak bisa dibaca: ' + d.dockerError)
        : docker.length
          ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
            h('thead', null, h('tr', null, h('th', null, 'Kategori'), h('th', { class: 'hide-sm' }, 'Keterangan'), h('th', { class: 'num' }, 'Ukuran'), h('th', { class: 'num' }, 'Jumlah'), h('th', { class: 'act' }, ''))),
            h('tbody', null, docker.map(dockerRow))))
          : h('p', { class: 'muted', style: { padding: '0 24px 18px', margin: 0 } }, 'Tidak ada yang bisa dibersihkan.'),
      h('p', { class: 'hint', style: { padding: '12px 24px 16px', margin: 0, borderTop: '1.5px solid var(--line-soft)' } },
        'Image dan cache build bisa ditarik ulang. Volume tak terpakai bisa berisi data: periksa dulu sebelum menghapus.'));

    const files = items.filter((i) => i.category !== 'docker');
    clear(filesCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Cache & berkas'),
        h('span', { class: 'muted' }, `bisa dibebaskan ${bytes(files.reduce((s, i) => s + (i.size || 0), 0))}`)),
      files.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, 'Jenis'), h('th', { class: 'hide-sm' }, 'Lokasi'), h('th', { class: 'num' }, 'Ukuran'), h('th', { class: 'num hide-sm' }, 'Berkas'), h('th', { class: 'act' }, ''))),
          h('tbody', null, files.map((it) => itemRow(it, false)))))
        : empty('Tidak ada berkas', 'Tidak ada cache atau berkas yang bisa dibersihkan.'));

    const big = d.largest || [];
    clear(bigCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Berkas terbesar'),
        h('span', { class: 'muted' }, 'hanya informasi — tidak dihapus otomatis')),
      big.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, 'Berkas'), h('th', { class: 'num' }, 'Ukuran'))),
          h('tbody', null, big.map(bigRow))))
        : h('p', { class: 'muted', style: { padding: '0 24px 18px', margin: 0 } }, 'Tidak ada berkas di atas 20 MB di folder home.'),
      d.largestTruncated && h('p', { class: 'hint', style: { padding: '0 24px 16px', margin: 0 } }, 'Daftar ini mungkin belum lengkap: folder terlalu besar untuk dipindai semuanya.'));
  }

  async function load() {
    scanBtn.disabled = true;
    clear(summary, loading());
    clear(dockerCard); clear(filesCard); clear(bigCard);
    try { data = await act('clean.scan'); render(); }
    catch (e) { clear(summary, h('div', { class: 'card' }, h('p', { class: 'bad', style: { margin: 0 } }, e.message))); }
    finally { scanBtn.disabled = false; }
  }

  load();
  return () => { /* nothing to stop: no polling */ };
}
