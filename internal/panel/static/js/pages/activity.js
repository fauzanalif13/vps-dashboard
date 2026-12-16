import { h, clear, icon, iconBtn, act, unixTime, empty, loading } from '../ui.js';
import { t, locale, titleParts } from '../i18n.js';

export default function activity(el) {
  let offset = 0, q = '';
  const limit = 100;
  const chain = h('div', { class: 'chips' });
  const tbody = h('tbody');
  const pager = h('div', { class: 'row' });
  const search = h('input', { class: 'field sm', placeholder: t('Saring: pengguna, aksi, target…'), style: { maxWidth: '320px' } });
  let timer = null;
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => { q = search.value; offset = 0; load(); }, 300); });
  const [tA, tB] = titleParts(t('Akti|vitas.'));
  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, tA, h('em', null, tB)), chain),
    h('p', { class: 'sub' }, t('Setiap perubahan dan setiap pembacaan data sensitif dicatat oleh agent sebelum dijalankan. Tiap baris membawa hash baris sebelumnya, jadi baris yang dihapus atau diubah akan ketahuan.')),
    h('div', { class: 'card flat', dataset: { tour: 'activity-card' } },
      h('div', { class: 'cardhead' }, search, h('span', { class: 'spacer' }), pager),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Waktu')), h('th', null, t('Pengguna¦user')), h('th', null, t('Aksi')), h('th', null, t('Target')), h('th', null, t('Hasil')))),
        tbody))));

  const badge = (r) => {
    if (r === 'ok') return h('span', { class: 'badge ok' }, 'ok');
    if (r === 'failed' || r === 'denied') return h('span', { class: 'badge bad' }, r === 'denied' ? t('ditolak') : t('gagal'));
    if (r === 'begin') return h('span', { class: 'badge' }, t('mulai'));
    return h('span', { class: 'badge warn' }, r);
  };

  async function verify() {
    try {
      const v = await act('audit.verify');
      clear(chain, h('span', { class: 'chip' }, h('span', { class: 'dot ' + (v.ok ? 'ok' : 'bad') }), v.ok ? t('Rantai utuh · {n} catatan', { n: v.entries.toLocaleString(locale()) }) : t('Rantai rusak: {error}', { error: v.error })),
        v.reset && h('span', { class: 'chip', title: v.reset }, icon('shield', 14), t('Pernah direset')));
    } catch (e) { clear(chain, h('span', { class: 'chip bad' }, e.message)); }
  }

  async function load() {
    clear(tbody, h('tr', null, h('td', { colspan: 5 }, loading())));
    try {
      const r = await act('audit.list', { q, offset, limit });
      clear(pager, h('span', { class: 'muted' }, r.total ? t('{from}–{to} dari {total}', { from: offset + 1, to: Math.min(offset + limit, r.total), total: r.total.toLocaleString(locale()) }) : ''),
        iconBtn('up', t('Lebih baru'), () => { offset = Math.max(0, offset - limit); load(); }, { sm: true, disabled: offset === 0 }),
        iconBtn('down', t('Lebih lama'), () => { offset += limit; load(); }, { sm: true, disabled: offset + limit >= r.total }),
        iconBtn('refresh', t('Muat ulang'), () => { load(); verify(); }, { sm: true }));
      clear(tbody, r.entries.length ? r.entries.map((e) => h('tr', null,
        h('td', { class: 'nowrap muted' }, unixTime(e.ts)),
        h('td', null, h('b', null, e.actor), e.ip && h('div', { class: 'mono faint', style: { fontSize: '11.5px' } }, e.ip)),
        h('td', { class: 'mono' }, e.action),
        h('td', { class: 'mono', style: { maxWidth: '420px', overflowWrap: 'anywhere', fontSize: '12.5px' } }, e.target, e.detail && h('div', { class: 'muted', style: { fontFamily: 'var(--sans)' } }, e.detail.length > 300 ? e.detail.slice(0, 300) + '…' : e.detail)),
        h('td', null, badge(e.result)))) : h('tr', null, h('td', { colspan: 5 }, empty(t('Tidak ada catatan')))));
    } catch (e) { clear(tbody, h('tr', null, h('td', { colspan: 5 }, h('p', { class: 'bad' }, e.message)))); }
  }
  verify();
  load();
}
