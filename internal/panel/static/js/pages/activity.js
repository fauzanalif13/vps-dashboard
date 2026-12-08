import { h, clear, icon, iconBtn, act, unixTime, empty, loading } from '../ui.js';

export default function activity(el) {
  let offset = 0, q = '';
  const limit = 100;
  const chain = h('div', { class: 'chips' });
  const tbody = h('tbody');
  const pager = h('div', { class: 'row' });
  const search = h('input', { class: 'field sm', placeholder: 'Saring: pengguna, aksi, target…', style: { maxWidth: '320px' } });
  let t = null;
  search.addEventListener('input', () => { clearTimeout(t); t = setTimeout(() => { q = search.value; offset = 0; load(); }, 300); });
  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, 'Akti', h('em', null, 'vitas.')), chain),
    h('p', { class: 'sub' }, 'Setiap perubahan dan setiap pembacaan data sensitif dicatat oleh agent sebelum dijalankan. Tiap baris membawa hash baris sebelumnya, jadi baris yang dihapus atau diubah akan ketahuan.'),
    h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, search, h('span', { class: 'spacer' }), pager),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Waktu'), h('th', null, 'Pengguna'), h('th', null, 'Aksi'), h('th', null, 'Target'), h('th', null, 'Hasil'))),
        tbody))));

  const badge = (r) => {
    if (r === 'ok') return h('span', { class: 'badge ok' }, 'ok');
    if (r === 'failed' || r === 'denied') return h('span', { class: 'badge bad' }, r === 'denied' ? 'ditolak' : 'gagal');
    if (r === 'begin') return h('span', { class: 'badge' }, 'mulai');
    return h('span', { class: 'badge warn' }, r);
  };

  async function verify() {
    try {
      const v = await act('audit.verify');
      clear(chain, h('span', { class: 'chip' }, h('span', { class: 'dot ' + (v.ok ? 'ok' : 'bad') }), v.ok ? `Rantai utuh · ${v.entries.toLocaleString('id-ID')} catatan` : 'Rantai rusak: ' + v.error),
        v.reset && h('span', { class: 'chip', title: v.reset }, icon('shield', 14), 'Pernah direset'));
    } catch (e) { clear(chain, h('span', { class: 'chip bad' }, e.message)); }
  }

  async function load() {
    clear(tbody, h('tr', null, h('td', { colspan: 5 }, loading())));
    try {
      const r = await act('audit.list', { q, offset, limit });
      clear(pager, h('span', { class: 'muted' }, r.total ? `${offset + 1}–${Math.min(offset + limit, r.total)} dari ${r.total.toLocaleString('id-ID')}` : ''),
        iconBtn('up', 'Lebih baru', () => { offset = Math.max(0, offset - limit); load(); }, { sm: true, disabled: offset === 0 }),
        iconBtn('down', 'Lebih lama', () => { offset += limit; load(); }, { sm: true, disabled: offset + limit >= r.total }),
        iconBtn('refresh', 'Muat ulang', () => { load(); verify(); }, { sm: true }));
      clear(tbody, r.entries.length ? r.entries.map((e) => h('tr', null,
        h('td', { class: 'nowrap muted' }, unixTime(e.ts)),
        h('td', null, h('b', null, e.actor), e.ip && h('div', { class: 'mono faint', style: { fontSize: '11.5px' } }, e.ip)),
        h('td', { class: 'mono' }, e.action),
        h('td', { class: 'mono', style: { maxWidth: '420px', overflowWrap: 'anywhere', fontSize: '12.5px' } }, e.target, e.detail && h('div', { class: 'muted', style: { fontFamily: 'var(--sans)' } }, e.detail.length > 300 ? e.detail.slice(0, 300) + '…' : e.detail)),
        h('td', null, badge(e.result)))) : h('tr', null, h('td', { colspan: 5 }, empty('Tidak ada catatan'))));
    } catch (e) { clear(tbody, h('tr', null, h('td', { colspan: 5 }, h('p', { class: 'bad' }, e.message)))); }
  }
  verify();
  load();
}
