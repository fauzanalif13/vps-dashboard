import { h, clear, icon, btn, iconBtn, act, poll, bytes, pct, unixTime, seg, empty, loading, toast, fail, confirmDialog, can, trackOverlay } from '../ui.js';
import { t, locale, titleParts } from '../i18n.js';

function stateDot(c) {
  if (c.state === 'running') return /unhealthy/.test(c.status) ? 'warn' : 'ok';
  if (c.state === 'paused' || c.state === 'restarting') return 'warn';
  return 'bad';
}

export default function docker(el, ctx) {
  const tab = ctx.route.rest[0] || 'containers';
  const body = h('div');
  const [ta, tb] = titleParts(t('Docker |container.'));
  el.append(
    h('div', { class: 'head' }, h('h1', { class: 'display md' }, ta, h('em', null, tb)),
      h('div', { class: 'chips', dataset: { tour: 'docker-tabs' } }, seg([['containers', t('Container')], ['images', t('Image')], ['volumes', t('Volume')], ['networks', t('Network')]], tab, (k) => ctx.go('#/docker/' + k)))),
    body);
  if (tab === 'images') return images(body, ctx);
  if (tab === 'volumes') return volumes(body);
  if (tab === 'networks') return networks(body);
  return containers(body, ctx);
}

function containers(el, ctx) {
  const canOp = can(ctx.user, 'operator');
  const canAdmin = can(ctx.user, 'admin');
  let filter = '';
  let list = null;
  const search = h('input', { class: 'field sm', placeholder: t('Cari container…'), style: { maxWidth: '260px' }, oninput: () => { filter = search.value.toLowerCase(); draw(); } });
  const summary = h('span', { class: 'muted' });
  const tbody = h('tbody');
  const card = h('div', { class: 'card flat', dataset: { tour: 'docker-list' } },
    h('div', { class: 'cardhead' }, h('h2', null, t('Container')), summary, h('span', { class: 'spacer' }), search),
    h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', { class: 'hide-sm' }, t('Image')), h('th', null, t('Status')), h('th', { class: 'num' }, t('CPU')), h('th', { class: 'num' }, t('Memori')), h('th', { class: 'hide-sm' }, t('Port')), h('th', { class: 'act' }, ''))),
      tbody)));
  el.append(card);

  const power = async (c, op) => {
    const labels = { start: t('Jalankan¦start'), stop: t('Hentikan'), restart: t('Restart'), pause: t('Jeda'), unpause: t('Lanjutkan¦resume') };
    const doneMsg = { start: '{name}: jalankan selesai.', stop: '{name}: hentikan selesai.', restart: '{name}: restart selesai.', pause: '{name}: jeda selesai.', unpause: '{name}: lanjutkan selesai.' };
    const willMsg = { stop: 'Container {name} akan di-stop.', restart: 'Container {name} akan di-restart.', pause: 'Container {name} akan di-pause.', unpause: 'Container {name} akan di-unpause.' };
    if (op !== 'start') {
      const ok = await confirmDialog({
        title: t('{action} {name}?', { action: labels[op], name: c.name }),
        text: c.protected ? t('{name} ditandai "dilindungi" (misalnya gateway atau database). Situs yang bergantung padanya bisa ikut terganggu.', { name: c.name }) : t(willMsg[op], { name: c.name }),
        ok: labels[op], danger: op === 'stop', typeToConfirm: c.protected ? c.name : null,
      });
      if (!ok) return;
    }
    try {
      toast(t('{action} {name}…', { action: labels[op], name: c.name }));
      await act('docker.power', { name: c.name, op });
      toast(t(doneMsg[op], { name: c.name }));
      load();
    } catch (e) { fail(e); }
  };

  const draw = () => {
    if (!list) return clear(tbody, h('tr', null, h('td', { colspan: 7 }, loading())));
    const shown = list.filter((c) => !filter || (c.name + ' ' + c.image + ' ' + c.project).toLowerCase().includes(filter));
    const running = list.filter((c) => c.state === 'running').length;
    summary.textContent = t('{running} berjalan dari {total}', { running, total: list.length });
    const rows = [];
    let group = null;
    for (const c of shown) {
      const g = c.project || t('tanpa compose');
      if (g !== group) { group = g; rows.push(h('tr', { class: 'group' }, h('td', { colspan: 7 }, g))); }
      const isUp = c.state === 'running';
      const lock = c.protected && !canAdmin;
      rows.push(h('tr', null,
        h('td', null, h('button', { class: 'linklike', onclick: () => canOp && openDrawer(c, 'logs', ctx), title: canOp ? t('Lihat log & detail') : '' },
          h('span', { class: 'dot ' + stateDot(c) }), h('span', { class: 'ellipsis' }, c.name)),
          c.protected && h('span', { class: 'badge', style: { marginLeft: '8px' }, title: t('Dilindungi: stop/restart hanya admin, dengan konfirmasi') }, icon('shield', 12), t('dilindungi')),
          c.self && h('span', { class: 'badge accent', style: { marginLeft: '8px' } }, t('dashboard'))),
        h('td', { class: 'mono muted hide-sm ellipsis', style: { maxWidth: '200px' }, title: c.image }, c.image),
        h('td', { class: 'nowrap' }, c.status),
        h('td', { class: 'num' }, isUp && c.cpu != null
          ? [pct(c.cpu), c.cpuLimit ? h('div', { class: 'tilesub', title: t('Batas CPU dari konfigurasi container') }, t('maks {n} CPU', { n: c.cpuLimit })) : null]
          : '–'),
        h('td', { class: 'num' }, isUp && c.mem != null
          ? [bytes(c.mem), c.limits
            ? h('div', { class: 'tilesub', title: t('Batas memori dari konfigurasi container') }, c.memLimit ? t('dari {size}', { size: bytes(c.memLimit) }) : t('tanpa batas'))
            : null]
          : '–'),
        h('td', { class: 'mono muted hide-sm nowrap', style: { fontSize: '12px' }, title: c.ports.join('\n') },
          [...new Set(c.ports.filter((p) => p.includes('→')).map((p) => { const [pub] = p.split('→'); const ip = pub.slice(0, pub.lastIndexOf(':')); return (ip === '127.0.0.1' ? t('lokal:') : ':') + pub.split(':').pop(); }))].join(' ') || (c.ports.length ? t('{n} internal', { n: c.ports.length }) : '')),
        h('td', { class: 'act' },
          canOp && !c.self && (isUp
            ? [iconBtn('restart', t('Restart'), () => power(c, 'restart'), { sm: true, disabled: lock }), iconBtn('stop', t('Hentikan'), () => power(c, 'stop'), { sm: true, disabled: lock })]
            : c.state === 'paused' ? iconBtn('play', t('Lanjutkan¦resume'), () => power(c, 'unpause'), { sm: true, disabled: lock })
              : iconBtn('play', t('Jalankan¦start'), () => power(c, 'start'), { sm: true })),
          canOp && iconBtn('logs', t('Log'), () => openDrawer(c, 'logs', ctx), { sm: true }),
          canOp && iconBtn('info', t('Detail'), () => openDrawer(c, 'info', ctx), { sm: true }))));
    }
    if (!rows.length) rows.push(h('tr', null, h('td', { colspan: 7 }, empty(t('Tidak ada container'), filter ? t('Tidak ada yang cocok dengan pencarian.') : ''))));
    clear(tbody, rows);
  };
  const load = async () => {
    try { list = await act('docker.list'); draw(); } catch (e) { fail(e); }
  };
  draw();
  return poll(load, 8000);
}

export function openDrawer(c, tab, ctx) {
  let stopLogs = null;
  let untrack = () => {};
  const close = () => { untrack(); stopLogs && stopLogs(); back.remove(); drawer.remove(); document.removeEventListener('keydown', esc); };
  const esc = (e) => { if (e.key === 'Escape') close(); };
  const content = h('div', { class: 'body', style: { display: 'flex', flexDirection: 'column', gap: '12px', padding: '0 26px 22px', flex: 1, minHeight: 0, overflow: 'auto' } });
  const show = (k) => {
    stopLogs && stopLogs(); stopLogs = null;
    clear(content);
    if (k === 'logs') stopLogs = logsView(content, c);
    else infoView(content, c, ctx);
  };
  const drawer = h('aside', { class: 'drawer', role: 'dialog', 'aria-label': t('Container {name}', { name: c.name }) },
    h('header', { class: 'row wrap', style: { padding: '22px 26px 14px' } },
      h('span', { class: 'dot ' + stateDot(c) }), h('h2', { class: 'h2 grow ellipsis' }, c.name),
      seg([['logs', t('Log')], ['info', t('Detail')]], tab, show), iconBtn('close', t('Tutup'), close)),
    content);
  const back = h('div', { class: 'scrim', style: { zIndex: 49 }, onclick: close });
  document.body.append(back, drawer);
  document.addEventListener('keydown', esc);
  untrack = trackOverlay(close);
  show(tab);
}

function logsView(el, c) {
  let tail = 300, follow = true, find = '', text = '';
  const pre = h('pre', { class: 'logs', tabindex: 0 });
  const info = h('span', { class: 'muted', style: { fontSize: '12.5px' } });
  const tailSel = h('select', { class: 'field sm', style: { width: '130px' }, onchange: () => { tail = +tailSel.value; load(); } },
    [100, 300, 1000, 3000, 10000].map((n) => h('option', { value: n, selected: n === tail }, t('{n} baris¦log', { n }))));
  const findIn = h('input', { class: 'field sm', placeholder: t('Saring baris…'), style: { maxWidth: '220px' }, oninput: () => { find = findIn.value.toLowerCase(); draw(); } });
  const followBox = h('label', { class: 'check' }, h('input', { type: 'checkbox', checked: true, onchange: (e) => { follow = e.target.checked; } }), t('Ikuti'));
  el.append(h('div', { class: 'row wrap' }, tailSel, findIn, followBox, h('span', { class: 'spacer' }), info, iconBtn('refresh', t('Muat ulang'), () => load(), { sm: true })), pre);
  const draw = () => {
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    const lines = text.split('\n').filter((l) => l && (!find || l.toLowerCase().includes(find)));
    clear(pre, lines.slice(-tail).map((l) => {
      const m = /^(\d{4}-\d\d-\d\dT[\d:.]+Z) (.*)$/.exec(l);
      const ts = m ? new Date(m[1]).toLocaleString(locale(), { hour12: false, month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '';
      return [m ? h('span', { class: 'ts' }, ts + '  ') : null, m ? m[2] : l, '\n'];
    }));
    if (!lines.length) pre.textContent = text ? t('Tidak ada baris yang cocok.') : t('Belum ada log.');
    if (follow && (atBottom || !pre.dataset.init)) { pre.scrollTop = pre.scrollHeight; pre.dataset.init = '1'; }
  };
  const load = async () => {
    try {
      const r = await act('docker.logs', { name: c.name, tail });
      text = r.text;
      const at = new Date(r.at * 1000).toLocaleTimeString(locale());
      info.textContent = r.truncated ? t('Diperbarui {time} · terpotong 4 MB', { time: at }) : t('Diperbarui {time}', { time: at });
      draw();
    } catch (e) { pre.textContent = e.message; }
  };
  return poll(() => (follow ? load() : null), 4000);
}

async function infoView(el, c, ctx) {
  el.append(loading());
  let x;
  try { x = await act('docker.inspect', { name: c.name }); } catch (e) { clear(el, h('p', { class: 'bad' }, e.message)); return; }
  const dl = (pairs) => h('dl', { class: 'kv' }, pairs.filter(Boolean).map(([k, v]) => [h('dt', null, k), h('dd', null, v)]));
  const sec = (title, ...kids) => h('section', { class: 'stack', style: { gap: '10px' } }, h('div', { class: 'eyebrow muted' }, title), ...kids);
  clear(el,
    sec(t('Umum'), dl([
      [t('ID'), h('span', { class: 'mono' }, x.id)], [t('Image'), h('span', { class: 'mono' }, x.image)],
      [t('Status'), [x.state, x.health ? ` · ${x.health}` : '', x.oomKilled ? ' · OOM killed' : '', x.state !== 'running' ? ` · exit ${x.exitCode}` : '']],
      [t('Mulai'), x.startedAt && x.startedAt[0] !== '0' ? new Date(x.startedAt).toLocaleString(locale()) : '–'],
      [t('Restart'), t('{policy} · {n} kali', { policy: x.restartPolicy || 'no', n: x.restartCount })],
      [t('Batas'), t('{mem} · {cpu}', { mem: x.memoryLimit ? bytes(x.memoryLimit) : t('memori tanpa batas'), cpu: x.cpuLimit ? t('{n} CPU', { n: x.cpuLimit }) : t('CPU tanpa batas') })],
      x.project && [t('Compose'), h('span', null, x.project + ' / ' + x.service)],
      x.configFile && [t('File compose'), h('span', { class: 'mono' }, x.configFile)],
      x.cmd && x.cmd.length && [t('Perintah'), h('span', { class: 'mono' }, x.cmd.join(' '))],
      x.user && [t('User'), x.user],
    ])),
    sec(t('Jaringan'), dl(x.networks.map((n) => [n.name, h('span', { class: 'mono' }, n.ip || '–')]))),
    sec(t('Mount'), x.mounts.length ? h('ul', { class: 'list' }, x.mounts.map((m) => h('li', null,
      h('span', { class: 'badge' }, m.Type), h('span', { class: 'mono grow', style: { overflowWrap: 'anywhere' } }, (m.Name || m.Source) + ' → ' + m.Destination), !m.RW && h('span', { class: 'badge' }, 'ro')))) : h('p', { class: 'muted' }, t('Tidak ada.'))),
    sec(t('Environment'), can(ctx.user, 'admin') ? null : h('p', { class: 'hint', style: { margin: 0 } }, t('Nilai rahasia disembunyikan untuk peran selain admin.')),
      envTable(x.env)));
}

function envTable(env) {
  const rows = env.map((e) => {
    const val = h('span', { class: 'mono', style: { overflowWrap: 'anywhere' } }, e.secret ? '••••••' : e.value);
    let shown = !e.secret;
    return h('tr', null, h('td', { class: 'mono', style: { whiteSpace: 'nowrap' } }, e.key), h('td', null, val),
      h('td', { class: 'act' }, e.secret && e.value !== '••••••' && iconBtn('eye', t('Tampilkan'), () => { shown = !shown; val.textContent = shown ? e.value : '••••••'; }, { sm: true })));
  });
  return h('div', { class: 'tablewrap' }, h('table', { class: 't' }, h('tbody', null, rows)));
}

function images(el, ctx) {
  const admin = can(ctx.user, 'admin');
  const card = h('div', { class: 'card flat' });
  el.append(card);
  const load = async () => {
    clear(card, loading());
    let list;
    try { list = await act('docker.images'); } catch (e) { clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)); return; }
    const total = list.reduce((s, i) => s + i.size, 0);
    const unused = list.filter((i) => !i.usedBy.length);
    clear(card,
      h('div', { class: 'cardhead' }, h('h2', null, t('Image')), h('span', { class: 'muted' }, t('{n} image · {size} · {unused} tidak dipakai', { n: list.length, size: bytes(total), unused: unused.length })), h('span', { class: 'spacer' }),
        admin && btn(t('Hapus image menggantung'), { sm: true, icon: 'trash', onclick: () => prune('images') }),
        admin && btn(t('Bersihkan build cache'), { sm: true, icon: 'trash', onclick: () => prune('build') })),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Tag')), h('th', null, t('ID')), h('th', null, t('Dipakai oleh')), h('th', { class: 'num' }, t('Ukuran')), h('th', { class: 'hide-sm' }, t('Dibuat')), h('th', { class: 'act' }, ''))),
        h('tbody', null, list.map((i) => h('tr', null,
          h('td', { class: 'mono' }, i.tags.length ? i.tags.join(', ') : h('span', { class: 'faint' }, t('<tanpa tag>'))),
          h('td', { class: 'mono muted' }, i.id),
          h('td', null, i.usedBy.length ? i.usedBy.join(', ') : h('span', { class: 'badge warn' }, t('tidak dipakai'))),
          h('td', { class: 'num' }, bytes(i.size)),
          h('td', { class: 'muted hide-sm nowrap' }, unixTime(i.created)),
          h('td', { class: 'act' }, admin && !i.usedBy.length && iconBtn('trash', t('Hapus image'), async () => {
            if (!(await confirmDialog({ title: t('Hapus image?'), text: t('Image {name} akan dihapus. Container yang memakainya nanti harus menarik/membangun ulang.', { name: i.tags[0] || i.id }), ok: t('Hapus'), danger: true }))) return;
            try { await act('docker.image.remove', { id: i.id }); toast(t('Image dihapus.')); load(); } catch (e) { fail(e); }
          }, { sm: true }))))))));
  };
  const prune = async (what) => {
    const text = what === 'images' ? t('Image tanpa tag yang tidak dipakai container mana pun akan dihapus.') : t('Cache build Docker akan dihapus. Build berikutnya jadi lebih lama.');
    if (!(await confirmDialog({ title: t('Bersihkan?'), text, ok: t('Bersihkan'), danger: true }))) return;
    try { const r = await act('docker.prune', { what }); toast(t('Ruang yang dibebaskan: {size}', { size: bytes(r.reclaimed) })); load(); } catch (e) { fail(e); }
  };
  load();
}

function volumes(el) {
  const card = h('div', { class: 'card flat' }, loading());
  el.append(card);
  act('docker.volumes').then((list) => {
    clear(card,
      h('div', { class: 'cardhead' }, h('h2', null, t('Volume')), h('span', { class: 'muted' }, t('{n} volume · {size}', { n: list.length, size: bytes(list.reduce((s, v) => s + Math.max(0, v.size), 0)) }))),
      h('p', { class: 'hint', style: { padding: '0 24px' } }, t('Isi volume bisa dibuka di menu File → "Docker volumes" (baca-saja secara bawaan).')),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Proyek')), h('th', null, t('Dipakai')), h('th', { class: 'num' }, t('Ukuran')))),
        h('tbody', null, list.map((v) => h('tr', null,
          h('td', null, h('a', { class: 'mono', href: `#/files?root=volumes&path=${encodeURIComponent(v.name + '/_data')}` }, v.name)),
          h('td', { class: 'muted' }, v.project || '–'),
          h('td', null, v.refs > 0 ? h('span', { class: 'badge ok' }, t('{n} container', { n: v.refs })) : h('span', { class: 'badge warn' }, t('tidak dipakai'))),
          h('td', { class: 'num' }, v.size >= 0 ? bytes(v.size) : '–')))))));
  }).catch((e) => clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)));
}

function networks(el) {
  const card = h('div', { class: 'card flat' }, loading());
  el.append(card);
  act('docker.networks').then((list) => {
    clear(card, h('div', { class: 'cardhead' }, h('h2', null, t('Network'))),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Nama')), h('th', null, t('Driver')), h('th', null, t('Subnet')))),
        h('tbody', null, list.map((n) => h('tr', null, h('td', { class: 'mono' }, n.name), h('td', null, n.driver), h('td', { class: 'mono muted' }, n.subnet || '–')))))));
  }).catch((e) => clear(card, h('p', { class: 'bad', style: { padding: '20px' } }, e.message)));
}
