import { h, clear, icon, iconBtn, btn, act, bytes, can, toast, fail, confirmDialog, loading, empty, modal } from '../ui.js';
import { t, titleParts } from '../i18n.js';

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
  const extra = paths.length > 1 ? h('span', { class: 'faint' }, ' +' + (paths.length - 1)) : null;
  return h('span', { class: 'mono', style: { fontSize: '12px', overflowWrap: 'anywhere' }, title: paths.join('\n') },
    paths[0], extra);
}

function itemTitle(it, onOpen) {
  return h('button', { class: 'linklike', type: 'button', title: t('Lihat keterangan dan isi'), onclick: (e) => { e.stopPropagation(); onOpen(); } },
    icon(it.category === 'docker' ? 'box' : 'folder', 17),
    h('span', { class: 'ellipsis' }, t(it.label)),
    h('span', { class: 'faint', style: { display: 'inline-flex' } }, icon('arrow', 14)));
}

function itemDesc(it) {
  if (!it.desc) return null;
  return h('div', { class: 'hint', title: t(it.desc), style: { marginTop: '5px', maxWidth: '520px', display: '-webkit-box', webkitLineClamp: '2', webkitBoxOrient: 'vertical', overflow: 'hidden' } }, t(it.desc));
}

export default function clean(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const summary = h('div', { class: 'grid g3', style: { marginBottom: '20px' } });
  const dockerCard = h('div', { class: 'card flat', style: { marginBottom: '20px' } });
  const filesCard = h('div', { class: 'card flat', style: { marginBottom: '20px' } });
  const bigCard = h('div', { class: 'card flat' });

  const scanBtn = h('button', { class: 'chip', type: 'button', title: t('Pindai ulang'), onclick: () => load() }, icon('refresh', 15), t('Pindai ulang'));

  const [cA, cB] = titleParts(t('Bersih|kan.'));
  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, cA, h('em', null, cB)),
      h('div', { class: 'chips' }, scanBtn)),
    h('p', { class: 'sub' }, t('Telusuri berkas dan data Docker yang bisa dihapus agar penyimpanan tetap lega. Pemindaian hanya membaca ukuran; penghapusan memakai daftar pembersihan yang aman, menjalankan di server, dan selalu meminta konfirmasi.')),
    summary, dockerCard, filesCard, bigCard);

  let data = null;

  function openDetails(it) {
    const entries = it.entries || [];
    const total = it.count || 0;
    const paths = it.paths || [];

    const body = h('div', { class: 'stack', style: { gap: '14px' } },
      it.desc && h('p', { class: 'muted', style: { margin: 0 } }, t(it.desc)),
      it.dangerous && h('div', { class: 'notice', style: { display: 'flex', alignItems: 'center', gap: '10px', margin: 0 } },
        icon('shield', 17), t('Item ini ditandai hati-hati: periksa isinya dulu sebelum menghapus.')),
      h('div', { class: 'row wrap', style: { gap: '8px' } },
        h('span', { class: 'badge accent' }, t('Perkiraan ruang: {size}', { size: bytes(it.size) })),
        h('span', { class: 'badge' }, t('{n} item', { n: total })),
        h('span', { class: 'badge' }, catLabel[it.category] ? t(catLabel[it.category]) : it.category),
        it.truncated && h('span', { class: 'badge warn' }, t('sebagian tidak dihitung'))),
      paths.length > 0 && h('div', null,
        h('div', { class: 'eyebrow muted', style: { marginBottom: '6px' } }, t('Lokasi')),
        h('ul', { class: 'list' }, paths.map((p) => h('li', null, h('span', { class: 'mono', style: { fontSize: '12px', overflowWrap: 'anywhere' } }, p))))),
      h('div', null,
        h('div', { class: 'eyebrow muted', style: { marginBottom: '6px' } }, t('Isi')),
        entries.length
          ? [
            h('div', { class: 'tablewrap' }, h('table', { class: 't' },
              h('thead', null, h('tr', null,
                h('th', null, t('Nama')),
                it.category === 'docker' && h('th', { class: 'hide-sm' }, t('Keterangan')),
                h('th', { class: 'num' }, t('Ukuran')))),
              h('tbody', null, entries.map((e) => h('tr', null,
                h('td', { class: 'mono', style: { fontSize: '12px', overflowWrap: 'anywhere' } }, e.name),
                it.category === 'docker' && h('td', { class: 'muted hide-sm', style: { fontSize: '12.5px' } }, e.meta || '–'),
                h('td', { class: 'num nowrap' }, bytes(e.size))))))),
            entries.length < total && h('p', { class: 'hint', style: { margin: '10px 0 0' } },
              t('Menampilkan {shown} terbesar dari {total} item.', { shown: entries.length, total })),
            it.truncated && h('p', { class: 'hint', style: { margin: '6px 0 0' } },
              t('Daftar ini mungkin belum lengkap: pemindaian terlalu banyak berkas.')),
          ]
          : h('p', { class: 'muted', style: { margin: 0 } }, t('Tidak ada isi yang bisa ditampilkan.'))));

    const actions = [(close) => btn(t('Tutup'), { onclick: close })];
    if (admin && it.deletable) {
      actions.push((close) => btn(t('Bersihkan'), { kind: 'danger solid', icon: 'trash', onclick: () => { close(); prune(it); } }));
    }
    modal({ title: t(it.label), size: 'mid', body, actions });
  }

  async function prune(it) {
    const text = (it.desc ? t(it.desc) : '') + (it.size ? ' ' + t('Perkiraan ruang: {size}.', { size: bytes(it.size) }) : '');
    const ok = await confirmDialog({
      title: t('Bersihkan {label}?', { label: t(it.label) }),
      text,
      ok: t('Bersihkan'), danger: true,
      typeToConfirm: it.dangerous ? it.id : null,
    });
    if (!ok) return;
    try {
      toast(t('Membersihkan {label}…', { label: t(it.label) }));
      const r = await act('clean.prune', { target: it.id });
      toast(t('{label}: {size} dibebaskan.', { label: t(it.label), size: bytes(r.reclaimed) }));
      load();
    } catch (e) { fail(e); }
  }

  function actionCell(it) {
    return h('td', { class: 'act' },
      it.dangerous ? h('span', { class: 'badge warn', title: it.desc ? t(it.desc) : it.desc }, t('hati-hati')) : null,
      iconBtn('info', t('Lihat keterangan dan isi'), () => openDetails(it), { sm: true }),
      admin ? iconBtn('trash', t('Bersihkan {label}', { label: t(it.label) }), () => prune(it), { sm: true }) : h('span', { class: 'faint' }, t('admin')));
  }

  function itemRow(it) {
    return h('tr', { style: { cursor: 'pointer' }, onclick: (e) => { if (!e.target.closest('button')) openDetails(it); } },
      h('td', null, itemTitle(it, () => openDetails(it)), itemDesc(it)),
      h('td', { class: 'hide-sm' }, pathCell(it.paths)),
      h('td', { class: 'num nowrap' }, bytes(it.size), it.truncated ? h('span', { class: 'faint', title: t('Sebagian tidak dihitung (terlalu banyak berkas)') }, ' *') : null),
      h('td', { class: 'num hide-sm' }, it.count ? it.count : '–'),
      actionCell(it));
  }

  function dockerRow(it) {
    return h('tr', { style: { cursor: 'pointer' }, onclick: (e) => { if (!e.target.closest('button')) openDetails(it); } },
      h('td', null, itemTitle(it, () => openDetails(it)), itemDesc(it)),
      h('td', { class: 'num nowrap' }, bytes(it.size)),
      h('td', { class: 'num' }, it.count || 0),
      actionCell(it));
  }

  function bigRow(f) {
    return h('tr', null,
      h('td', { class: 'mono', style: { fontSize: '12.5px', overflowWrap: 'anywhere' } }, f.path),
      h('td', { class: 'num nowrap' }, bytes(f.size)));
  }

  function render() {
    const d = data;
    const root = (d.disks || []).find((x) => x.mount === '/') || (d.disks || [])[0];
    const usedPct = root && root.total ? (root.used / root.total) * 100 : 0;
    const items = d.items || [];
    const reclaim = items.filter((i) => i.deletable).reduce((s, i) => s + (i.size || 0), 0);

    clear(summary,
      summaryTile(t('Bisa dibebaskan'), bytes(reclaim), '', t('perkiraan dari item di bawah'), 'lime'),
      summaryTile(t('Sisa disk {mount}', { mount: root ? root.mount : '' }), root ? bytes(root.free) : '–', '',
        root ? t('dari {total}', { total: bytes(root.total) }) : '–', 'dark'),
      summaryTile(t('Disk terpakai'), Math.round(usedPct), '%',
        root ? t('{used} terpakai', { used: bytes(root.used) }) : '–', 'sky'));

    const docker = items.filter((i) => i.category === 'docker');
    clear(dockerCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Docker'),
        h('span', { class: 'muted' }, t('bisa dibebaskan {size}', { size: bytes(docker.reduce((s, i) => s + (i.size || 0), 0)) }))),
      d.dockerError
        ? h('p', { class: 'bad', style: { padding: '0 24px 18px', margin: 0 } }, t('Docker tidak bisa dibaca: {error}', { error: d.dockerError }))
        : docker.length
          ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
            h('thead', null, h('tr', null, h('th', null, t('Item')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'num' }, t('Jumlah')), h('th', { class: 'act' }, ''))),
            h('tbody', null, docker.map(dockerRow))))
          : h('p', { class: 'muted', style: { padding: '0 24px 18px', margin: 0 } }, t('Tidak ada yang bisa dibersihkan.')),
      h('p', { class: 'hint', style: { padding: '12px 24px 16px', margin: 0, borderTop: '1.5px solid var(--line-soft)' } },
        t('Klik item untuk melihat apa saja isinya. Image dan cache build bisa ditarik ulang. Volume tak terpakai bisa berisi data: periksa dulu sebelum menghapus.')));

    const files = items.filter((i) => i.category !== 'docker');
    clear(filesCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Cache & berkas')),
        h('span', { class: 'muted' }, t('bisa dibebaskan {size}', { size: bytes(files.reduce((s, i) => s + (i.size || 0), 0)) }))),
      files.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, t('Jenis')), h('th', { class: 'hide-sm' }, t('Lokasi')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'num hide-sm' }, t('Berkas')), h('th', { class: 'act' }, ''))),
          h('tbody', null, files.map(itemRow))))
        : empty(t('Tidak ada berkas'), t('Tidak ada cache atau berkas yang bisa dibersihkan.')),
      h('p', { class: 'hint', style: { padding: '12px 24px 16px', margin: 0, borderTop: '1.5px solid var(--line-soft)' } },
        t('Klik item untuk melihat apa saja isinya. Ukuran adalah perkiraan berkas yang cocok dengan aturan pembersihan.')));

    const big = d.largest || [];
    clear(bigCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Berkas terbesar')),
        h('span', { class: 'muted' }, t('hanya informasi — tidak dihapus otomatis'))),
      big.length
        ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
          h('thead', null, h('tr', null, h('th', null, t('Berkas')), h('th', { class: 'num' }, t('Ukuran')))),
          h('tbody', null, big.map(bigRow))))
        : h('p', { class: 'muted', style: { padding: '0 24px 18px', margin: 0 } }, t('Tidak ada berkas di atas 20 MB di folder home.')),
      d.largestTruncated && h('p', { class: 'hint', style: { padding: '0 24px 16px', margin: 0 } }, t('Daftar ini mungkin belum lengkap: folder terlalu besar untuk dipindai semuanya.')));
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
