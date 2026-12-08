import { h, clear, icon, act, poll, bytes, bytesParts, duration, pct, unixTime, can, fail } from '../ui.js';

function spark(samples, keys) {
  const ns = 'http://www.w3.org/2000/svg';
  const W = 600, H = 150;
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('class', 'spark');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', 'Grafik CPU dan memori 24 jam terakhir');
  for (const y of [0.25, 0.5, 0.75]) {
    const l = document.createElementNS(ns, 'line');
    l.setAttribute('x1', 0); l.setAttribute('x2', W); l.setAttribute('y1', H * y); l.setAttribute('y2', H * y);
    l.setAttribute('class', 'grid-line');
    svg.appendChild(l);
  }
  if (samples.length < 2) return svg;
  const n = samples.length;
  for (const [k, color] of keys) {
    let d = '';
    samples.forEach((s, i) => {
      const x = (i / (n - 1)) * W;
      const y = H - 4 - (Math.min(100, Math.max(0, s[k])) / 100) * (H - 8);
      d += (i ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1);
    });
    const p = document.createElementNS(ns, 'path');
    p.setAttribute('d', d);
    p.setAttribute('fill', 'none');
    p.setAttribute('stroke', color);
    p.setAttribute('stroke-width', '2.5');
    p.setAttribute('vector-effect', 'non-scaling-stroke');
    p.setAttribute('stroke-linejoin', 'round');
    svg.appendChild(p);
  }
  return svg;
}

function rate(n) { return bytes(n) + '/s'; }

export default function overview(el, ctx) {
  const head = h('div', { class: 'head' });
  const tiles = h('div', { class: 'grid g4' });
  const row2 = h('div', { class: 'grid g3', style: { marginTop: '20px' } });
  const disksCard = h('div', { class: 'card', style: { marginTop: '20px' } });
  el.append(head, tiles, row2, disksCard);
  let hist = [];

  const render = (o) => {
    ctx.setServerName(o.serverName);
    const memPct = o.mem.total ? (o.mem.used / o.mem.total) * 100 : 0;
    const root = (o.disks || []).find((d) => d.mount === '/') || (o.disks || [])[0];
    const diskPct = root ? (root.used / root.total) * 100 : 0;
    const healthy = !o.containers.problems?.length && memPct < 90 && diskPct < 90;
    clear(head,
      h('h1', { class: 'display' }, healthy ? ['Server kamu ', h('em', null, 'aman.')] : ['Ada yang ', h('em', null, 'perlu dicek.')]),
      h('div', { class: 'chips' },
        h('span', { class: 'chip mono' }, o.host.hostname || o.serverName),
        h('span', { class: 'chip' }, 'Aktif ' + duration(o.host.uptime)),
        h('span', { class: 'chip' }, h('span', { class: 'dot ok' }), o.host.os || 'Linux')));

    const [mv, mu] = bytesParts(o.mem.used);
    clear(tiles,
      h('div', { class: 'tile lime' }, h('div', { class: 'eyebrow' }, 'CPU · Load'),
        h('div', { class: 'big' }, Math.round(o.cpu), h('small', null, '%')),
        h('div', { class: 'foot' }, `Load ${o.load.map((x) => x.toFixed(2)).join(' · ')} pada ${o.host.cpus} core`)),
      h('div', { class: 'tile dark' }, h('div', { class: 'eyebrow' }, 'Memori'),
        h('div', { class: 'big' }, mv, h('small', null, mu)),
        h('div', { class: 'bar' + (memPct > 90 ? ' bad' : memPct > 75 ? ' warn' : '') }, h('i', { style: { width: memPct + '%' } })),
        h('div', { class: 'foot muted' }, `dari ${bytes(o.mem.total)} · swap ${bytes(o.mem.swapUsed)} / ${bytes(o.mem.swapTotal)}`)),
      h('div', { class: 'tile violet' }, h('div', { class: 'eyebrow' }, 'Disk ' + (root ? root.mount : '')),
        h('div', { class: 'big' }, Math.round(diskPct), h('small', null, '%')),
        h('div', { class: 'bar' }, h('i', { style: { width: diskPct + '%' } })),
        h('div', { class: 'foot' }, root ? `${bytes(root.used)} dari ${bytes(root.total)} · sisa ${bytes(root.free)}` : '–')),
      h('div', { class: 'tile sky' }, h('div', { class: 'eyebrow' }, 'Jaringan'),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('down', 18)), h('span', null, rate(o.rx), h('br'), h('small', null, 'masuk'))),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('up', 18)), h('span', null, rate(o.tx), h('br'), h('small', null, 'keluar')))));

    const c = o.containers;
    const running = c.states.running || 0;
    clear(row2,
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Container'), h('a', { class: 'btn sm', href: '#/docker' }, 'Lihat semua')),
        c.error ? h('p', { class: 'bad' }, c.error) :
          h('div', null,
            h('div', { class: 'row', style: { margin: '6px 0 12px' } },
              h('span', { class: 'big', style: { fontSize: '52px', marginTop: 0 } }, running, h('small', null, '/' + c.total)),
              h('span', { class: 'muted' }, 'berjalan')),
            c.problems?.length
              ? h('ul', { class: 'list' }, c.problems.slice(0, 5).map((p) => h('li', null, h('span', { class: 'dot ' + (p.state === 'running' ? 'warn' : 'bad') }), h('b', { class: 'grow ellipsis' }, p.name), h('span', { class: 'muted ellipsis', style: { maxWidth: '50%' } }, p.status))))
              : h('p', { class: 'muted', style: { margin: 0 } }, h('span', { class: 'dot ok' }), ' Semua container sehat.'))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, '24 jam'),
          h('div', { class: 'legend' }, h('span', null, h('i', { style: { background: 'var(--accent)' } }), 'CPU'), h('span', null, h('i', { style: { background: 'var(--violet)' } }), 'Memori'))),
        hist.length > 1 ? spark(hist, [['mem', 'var(--violet)'], ['cpu', 'var(--accent)']]) : h('p', { class: 'muted' }, 'Riwayat terkumpul tiap menit. Grafik muncul setelah beberapa menit.'),
        hist.length > 1 && h('div', { class: 'row muted', style: { fontSize: '12px', marginTop: '6px' } }, h('span', null, unixTime(hist[0].t)), h('span', { class: 'spacer' }), h('span', null, 'Sekarang'))),
      h('div', { class: 'stack', style: { gap: '20px' } },
        h('div', { class: 'tile orange', style: { minHeight: 0 } },
          can(ctx.user, 'operator') && h('a', { class: 'shortcut', href: '#/files' }, 'File', icon('arrow', 22)),
          can(ctx.user, 'operator') && h('a', { class: 'shortcut', href: '#/db' }, 'Database', icon('arrow', 22)),
          h('a', { class: 'shortcut', href: '#/docker' }, 'Log container', icon('arrow', 22))),
        h('div', { class: 'card', style: { flex: 1 } },
          h('div', { class: 'eyebrow muted' }, 'Backup terakhir'),
          o.backup && o.backup.at
            ? h('div', null, h('div', { class: 'h2', style: { marginTop: '14px' } }, o.backup.ok ? 'Berhasil' : 'Gagal'),
              h('p', { class: 'muted', style: { margin: '6px 0 0' } }, `${o.backup.job} · ${unixTime(o.backup.at)}`, o.backup.ok ? ` · ${bytes(o.backup.size)}` : ''),
              !o.backup.ok && h('p', { class: 'bad', style: { margin: '6px 0 0' } }, o.backup.error))
            : h('div', null, h('div', { class: 'h2', style: { marginTop: '14px' } }, 'Belum ada'),
              h('p', { class: 'muted', style: { margin: '6px 0 0' } }, o.backup?.jobs ? 'Jadwal sudah dibuat, menunggu giliran.' : 'Atur jadwal di menu Backup.')))));

    clear(disksCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Penyimpanan'), h('span', { class: 'muted' }, `Kernel ${o.host.kernel} · ${o.host.zone}`)),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'Mount'), h('th', { class: 'hide-sm' }, 'Perangkat'), h('th', null, 'Pemakaian'), h('th', { class: 'num' }, 'Terpakai'), h('th', { class: 'num' }, 'Sisa'), h('th', { class: 'num' }, 'Total'))),
        h('tbody', null, (o.disks || []).map((d) => {
          const p = (d.used / d.total) * 100;
          return h('tr', null, h('td', { class: 'mono' }, d.mount), h('td', { class: 'mono muted hide-sm' }, d.dev + ' · ' + d.fs),
            h('td', { style: { minWidth: '160px' } }, h('div', { class: 'row' }, h('div', { class: 'bar grow' + (p > 90 ? ' bad' : p > 75 ? ' warn' : ''), style: { margin: 0 } }, h('i', { style: { width: p + '%' } })), h('span', { class: 'mono' }, pct(p)))),
            h('td', { class: 'num' }, bytes(d.used)), h('td', { class: 'num' }, bytes(d.free)), h('td', { class: 'num' }, bytes(d.total)));
        })))));
  };

  let first = true;
  const stopA = poll(async () => {
    try { render(await act('system.overview')); } catch (e) { if (first) fail(e); }
    first = false;
  }, 5000);
  const stopB = poll(async () => { try { hist = await act('system.history', { minutes: 1440 }); } catch { /* ignore */ } }, 60000);
  return () => { stopA(); stopB(); };
}
