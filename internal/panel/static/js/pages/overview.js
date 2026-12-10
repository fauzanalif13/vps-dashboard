import { h, clear, icon, btn, act, poll, bytes, bytesParts, duration, pct, unixTime, can, fail, modal, seg, empty } from '../ui.js';

const NS = 'http://www.w3.org/2000/svg';
const COLOR = {
  cpu: 'var(--accent)', mem: 'var(--violet)', load: 'var(--sky)',
  rx: 'var(--accent)', tx: 'var(--orange)', read: 'var(--accent)', write: 'var(--orange)',
};

function svgEl(tag, attrs = {}, text) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null) el.setAttribute(k, v);
  if (text != null) el.textContent = text;
  return el;
}

function rate(n) { return bytes(n) + '/s'; }
function clock(t) { return new Date(t * 1000).toLocaleTimeString('id-ID', { hour: '2-digit', minute: '2-digit', hour12: false }); }
function fullTime(t) { return new Date(t * 1000).toLocaleString('id-ID', { hour12: false, day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }); }
function speed(mbps) { return mbps >= 1000 ? (mbps / 1000).toFixed(mbps % 1000 ? 1 : 0) + ' Gbps' : mbps + ' Mbps'; }
function compact(n) { return n >= 1e6 ? (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + ' jt' : n >= 1e3 ? (n / 1e3).toFixed(1) + ' rb' : String(n || 0); }

function niceMax(v) {
  if (!(v > 0)) return 1;
  const exp = Math.floor(Math.log10(v));
  const base = Math.pow(10, exp);
  const n = v / base;
  return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * base;
}

// Compact sparkline for the summary card.
function spark(samples, cores) {
  const W = 600, H = 150;
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('class', 'spark');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', 'Grafik CPU, memori dan load 24 jam terakhir');
  for (const y of [0.25, 0.5, 0.75]) {
    svg.appendChild(svgEl('line', { x1: 0, x2: W, y1: H * y, y2: H * y, class: 'grid-line' }));
  }
  if (samples.length < 2) return svg;
  const n = samples.length;
  const series = [
    ['mem', 'var(--violet)', (s) => s.mem, null],
    ['cpu', 'var(--accent)', (s) => s.cpu, null],
    ['load', 'var(--sky)', (s) => (s.load / cores) * 100, '5 4'],
  ];
  for (const [key, color, val, dash] of series) {
    let d = '';
    samples.forEach((s, i) => {
      const x = (i / (n - 1)) * W;
      const y = H - 4 - (Math.min(100, Math.max(0, val(s) || 0)) / 100) * (H - 8);
      d += (i ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1);
    });
    const p = svgEl('path', {
      d, fill: 'none', stroke: color, 'stroke-width': '2.5',
      'vector-effect': 'non-scaling-stroke', 'stroke-linejoin': 'round',
      'stroke-linecap': 'round', 'aria-hidden': 'true',
    });
    if (dash) p.setAttribute('stroke-dasharray', dash);
    svg.appendChild(p);
  }
  return svg;
}

// Detailed line chart with axis labels and a hover read-out.
function chart(samples, opts) {
  const W = 900, H = opts.height || 250;
  const pad = { l: 60, r: 14, t: 14, b: 28 };
  const iw = W - pad.l - pad.r, ih = H - pad.t - pad.b;
  const n = samples.length;
  const series = opts.series;
  let max = opts.max;
  if (max == null || max === 'auto') {
    let m = 0;
    for (const s of series) for (const smp of samples) m = Math.max(m, s.val(smp) || 0);
    max = niceMax(m * 1.12);
    if (opts.minMax) max = Math.max(max, opts.minMax);
  }
  const y = (v) => pad.t + ih - Math.min(1, Math.max(0, v / max)) * ih;
  const x = (i) => pad.l + (n <= 1 ? 0 : (i / (n - 1)) * iw);
  const fmtY = opts.fmtY || ((v) => String(Math.round(v)));

  const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, class: 'chart', role: 'img', 'aria-label': opts.label || 'Grafik riwayat' });
  for (let i = 0; i <= 4; i++) {
    const v = (max / 4) * i, yy = y(v);
    svg.appendChild(svgEl('line', { x1: pad.l, x2: W - pad.r, y1: yy, y2: yy, class: 'grid-line' }));
    svg.appendChild(svgEl('text', { x: pad.l - 9, y: yy + 4, 'text-anchor': 'end', class: 'chart-lab' }, fmtY(v)));
  }
  const ticks = Math.min(5, n);
  for (let i = 0; i < ticks; i++) {
    const idx = n <= 1 ? 0 : Math.round((i / Math.max(1, ticks - 1)) * (n - 1));
    const anchor = i === 0 ? 'start' : i === ticks - 1 ? 'end' : 'middle';
    svg.appendChild(svgEl('text', { x: x(idx), y: H - 8, 'text-anchor': anchor, class: 'chart-lab' }, clock(samples[idx].t)));
  }
  for (const s of series) {
    let d = '';
    samples.forEach((smp, i) => { d += (i ? 'L' : 'M') + x(i).toFixed(1) + ' ' + y(s.val(smp) || 0).toFixed(1); });
    const p = svgEl('path', {
      d, fill: 'none', stroke: s.color, 'stroke-width': s.width || 2,
      'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke',
    });
    if (s.dash) p.setAttribute('stroke-dasharray', s.dash);
    svg.appendChild(p);
  }

  const vline = svgEl('line', { y1: pad.t, y2: pad.t + ih, class: 'chart-cursor', visibility: 'hidden' });
  svg.appendChild(vline);
  const dots = series.map((s) => {
    const c = svgEl('circle', { r: 3.5, fill: s.color, class: 'chart-dot', visibility: 'hidden' });
    svg.appendChild(c);
    return [s, c];
  });
  const tip = h('div', { class: 'charttip', hidden: true });
  const wrap = h('div', { class: 'chartwrap' }, svg, tip);

  const hide = () => {
    tip.hidden = true;
    vline.setAttribute('visibility', 'hidden');
    for (const [, c] of dots) c.setAttribute('visibility', 'hidden');
  };
  const move = (e) => {
    const px = e.clientX != null ? e.clientX : e.touches?.[0]?.clientX;
    if (px == null || n < 2) return;
    const rect = svg.getBoundingClientRect();
    if (!rect.width) return;
    const vx = ((px - rect.left) / rect.width) * W;
    const idx = Math.max(0, Math.min(n - 1, Math.round(((vx - pad.l) / iw) * (n - 1))));
    const smp = samples[idx];
    vline.setAttribute('x1', x(idx)); vline.setAttribute('x2', x(idx));
    vline.setAttribute('visibility', 'visible');
    for (const [s, c] of dots) {
      c.setAttribute('cx', x(idx)); c.setAttribute('cy', y(s.val(smp) || 0));
      c.setAttribute('visibility', 'visible');
    }
    tip.hidden = false;
    clear(tip,
      h('b', null, fullTime(smp.t)),
      series.map((s) => h('div', { class: 'row', style: { gap: '8px', marginTop: '5px' } },
        h('i', { class: 'swatch', style: { background: s.color } }),
        h('span', { class: 'grow muted' }, s.label),
        h('span', { class: 'mono' }, s.fmt ? s.fmt(s.val(smp) || 0) : Math.round(s.val(smp) || 0)))));
    const xPx = (x(idx) / W) * rect.width;
    tip.style.left = Math.max(6, Math.min(rect.width - 180, xPx + 12)) + 'px';
  };
  wrap.addEventListener('mousemove', move);
  wrap.addEventListener('mouseleave', hide);
  wrap.addEventListener('touchmove', move, { passive: true });
  wrap.addEventListener('touchend', hide);
  return wrap;
}

function seriesStats(samples, val) {
  let min = Infinity, max = -Infinity, sum = 0, count = 0;
  for (const s of samples) {
    const v = val(s);
    if (!Number.isFinite(v)) continue;
    min = Math.min(min, v); max = Math.max(max, v); sum += v; count++;
  }
  if (!count) return null;
  return { min, max, avg: sum / count, now: val(samples[samples.length - 1]) };
}

// The expanded history: range picker, three charts and a summary table.
function openHistory(hist, o) {
  const host = o.host || {};
  const cores = Math.max(1, host.cpuSpec?.logical || host.cpus || 1);
  const mem = o.mem || {};
  const root = (o.disks || []).find((d) => d.mount === '/') || (o.disks || [])[0];
  let range = 1440;
  const area = h('div', { class: 'stack', style: { gap: '16px' } });
  const statsArea = h('div');
  const specRow = h('div', { class: 'row wrap', style: { gap: '8px' } },
    h('span', { class: 'chip mono' }, `${cores} vCPU`),
    host.cpuSpec?.model && h('span', { class: 'chip', title: host.cpuSpec.model, style: { maxWidth: '100%', overflow: 'hidden' } }, host.cpuSpec.model),
    mem.total && h('span', { class: 'chip' }, `${bytes(mem.total)} RAM`),
    root && h('span', { class: 'chip' }, `${bytes(root.total)} ${root.mount}`),
    host.location && h('span', { class: 'chip' }, host.location));
  const controls = h('div', { class: 'row wrap', style: { gap: '12px', alignItems: 'center' } },
    seg([['60', '1 jam'], ['360', '6 jam'], ['1440', '24 jam']], '1440', (v) => { range = +v; draw(); }),
    h('span', { class: 'spacer' }),
    h('span', { class: 'muted', style: { fontSize: '12.5px' } }, 'Satu titik per menit'));
  const body = h('div', { class: 'stack', style: { gap: '16px' } },
    specRow, controls, area, statsArea,
    h('p', { class: 'hint', style: { margin: 0 } }, 'Riwayat disimpan di memori agent dashboard; setelah agent restart, grafik mulai terkumpul lagi dari nol.'));

  const pctSeries = [
    { key: 'cpu', label: 'CPU', color: COLOR.cpu, val: (s) => s.cpu, fmt: (v) => pct(v) },
    { key: 'mem', label: 'Memori', color: COLOR.mem, val: (s) => s.mem, fmt: (v) => pct(v) },
    { key: 'load', label: 'Load (per core)', color: COLOR.load, val: (s) => (s.load / cores) * 100, fmt: (v) => pct(v) },
  ];
  const netSeries = [
    { key: 'rx', label: 'Masuk', color: COLOR.rx, val: (s) => s.rx, fmt: rate },
    { key: 'tx', label: 'Keluar', color: COLOR.tx, val: (s) => s.tx, fmt: rate },
  ];
  const ioSeries = [
    { key: 'diskR', label: 'Baca', color: COLOR.read, val: (s) => s.diskR, fmt: rate },
    { key: 'diskW', label: 'Tulis', color: COLOR.write, val: (s) => s.diskW, fmt: rate },
  ];

  const table = (data) => {
    const rows = [
      ['CPU total', 'cpu', (v) => pct(v)],
      ['CPU user', 'user', (v) => pct(v)],
      ['CPU system', 'sys', (v) => pct(v)],
      ['I/O wait', 'iowait', (v) => pct(v)],
      ['Steal (hypervisor)', 'steal', (v) => pct(v)],
      ['Memori', 'mem', (v) => pct(v)],
      ['Load 1m', 'load', (v) => v.toFixed(2)],
      ['Jaringan masuk', 'rx', rate],
      ['Jaringan keluar', 'tx', rate],
      ['Disk baca', 'diskR', rate],
      ['Disk tulis', 'diskW', rate],
    ];
    return h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, h('th', null, 'Metrik'), h('th', { class: 'num' }, 'Sekarang'), h('th', { class: 'num' }, 'Rata-rata'), h('th', { class: 'num' }, 'Puncak'), h('th', { class: 'num' }, 'Terendah'))),
      h('tbody', null, rows.map(([label, key, fmt]) => {
        const st = seriesStats(data, (s) => s[key] || 0);
        if (!st) return null;
        return h('tr', null,
          h('td', null, label),
          h('td', { class: 'num' }, fmt(st.now)),
          h('td', { class: 'num muted' }, fmt(st.avg)),
          h('td', { class: 'num' }, fmt(st.max)),
          h('td', { class: 'num muted' }, fmt(st.min)));
      }))));
  };

  const draw = () => {
    const data = hist.slice(-range);
    if (data.length < 2) {
      clear(area, empty('Belum cukup data', 'Grafik muncul setelah beberapa menit pengamatan.'));
      clear(statsArea);
      return;
    }
    clear(area,
      h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
        h('div', { class: 'legend', style: { marginBottom: '4px' } },
          h('span', null, h('i', { style: { background: COLOR.cpu } }), 'CPU'),
          h('span', null, h('i', { style: { background: COLOR.mem } }), 'Memori'),
          h('span', null, h('i', { style: { background: COLOR.load } }), `Load / ${cores} core`)),
        chart(data, { series: pctSeries, max: 100, fmtY: (v) => Math.round(v) + '%', label: 'CPU, memori dan load' })),
      h('div', { class: 'grid g2' },
        h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
          h('div', { class: 'eyebrow muted' }, 'Jaringan'),
          chart(data, { series: netSeries, max: 'auto', minMax: 1024, fmtY: rate, height: 200, label: 'Jaringan masuk dan keluar' })),
        h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
          h('div', { class: 'eyebrow muted' }, 'Disk I/O'),
          chart(data, { series: ioSeries, max: 'auto', minMax: 1024, fmtY: rate, height: 200, label: 'Baca dan tulis disk' }))));
    clear(statsArea, table(data));
  };
  draw();
  return modal({ title: 'Riwayat resource', size: 'wide', body });
}

function specItem(label, value, title) {
  return h('div', { class: 'spec' }, h('dt', null, label), h('dd', { title: title || null }, value));
}

export default function overview(el, ctx) {
  const head = h('div', { class: 'head' });
  const tiles = h('div', { class: 'grid g4' });
  const row2 = h('div', { class: 'grid g3', style: { marginTop: '20px' } });
  const row3 = h('div', { class: 'grid g3', style: { marginTop: '20px' } });
  const disksCard = h('div', { class: 'card', style: { marginTop: '20px' } });
  el.append(head, tiles, row2, row3, disksCard);
  let hist = [];

  const render = (o) => {
    ctx.setServerName(o.serverName);
    const host = o.host || {};
    const cpuSpec = host.cpuSpec || {};
    const cores = cpuSpec.logical || host.cpus || 1;
    const mem = o.mem || {};
    const memPct = mem.total ? (mem.used / mem.total) * 100 : 0;
    const root = (o.disks || []).find((d) => d.mount === '/') || (o.disks || [])[0];
    const diskPct = root && root.total ? (root.used / root.total) * 100 : 0;
    const load = o.load || [0, 0, 0];
    const net = (host.nets || [])[0];
    const procs = o.procs || {};
    const io = o.diskIO || {};
    const br = o.cpuBreakdown || {};
    const healthy = !o.containers.error && !o.containers.problems?.length && memPct < 90 && diskPct < 90 && load[0] < cores * 2;

    clear(head,
      h('h1', { class: 'display' }, healthy ? ['Server kamu ', h('em', null, 'aman.')] : ['Ada yang ', h('em', null, 'perlu dicek.')]),
      h('div', { class: 'chips' },
        h('span', { class: 'chip mono' }, host.hostname || o.serverName),
        h('span', { class: 'chip' }, 'Aktif ' + duration(host.uptime || 0)),
        h('span', { class: 'chip' }, h('span', { class: 'dot ok' }), host.os || 'Linux'),
        host.arch && h('span', { class: 'chip mono' }, host.arch)));

    const [mv, mu] = bytesParts(mem.used || 0);
    clear(tiles,
      h('div', { class: 'tile lime' }, h('div', { class: 'eyebrow' }, 'CPU · Load'),
        h('div', { class: 'big' }, Math.round(o.cpu), h('small', null, '%')),
        h('div', { class: 'foot' },
          h('div', null, `Load ${load.map((x) => x.toFixed(2)).join(' · ')} · ${cores} vCPU`),
          cpuSpec.model && h('div', { class: 'tilesub', title: cpuSpec.model }, cpuSpec.model))),
      h('div', { class: 'tile dark' }, h('div', { class: 'eyebrow' }, 'Memori'),
        h('div', { class: 'big' }, mv, h('small', null, mu)),
        h('div', { class: 'bar' + (memPct > 90 ? ' bad' : memPct > 75 ? ' warn' : '') }, h('i', { style: { width: memPct + '%' } })),
        h('div', { class: 'foot muted' },
          h('div', null, `dari ${bytes(mem.total)} · tersedia ${bytes(mem.avail)}`),
          h('div', { class: 'tilesub' }, `cache ${bytes(mem.cache)} · swap ${bytes(mem.swapUsed)} / ${bytes(mem.swapTotal)}`))),
      h('div', { class: 'tile violet' }, h('div', { class: 'eyebrow' }, 'Disk ' + (root ? root.mount : '')),
        h('div', { class: 'big' }, Math.round(diskPct), h('small', null, '%')),
        h('div', { class: 'bar' }, h('i', { style: { width: diskPct + '%' } })),
        h('div', { class: 'foot' },
          root ? `${bytes(root.used)} dari ${bytes(root.total)} · sisa ${bytes(root.free)}` : '–',
          root && h('div', { class: 'tilesub', title: root.dev }, `${root.fs} · ${root.dev}`))),
      h('div', { class: 'tile sky' }, h('div', { class: 'eyebrow' }, 'Jaringan'),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('down', 18)), h('span', null, rate(o.rx), h('br'), h('small', null, 'masuk'))),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('up', 18)), h('span', null, rate(o.tx), h('br'), h('small', null, 'keluar'))),
        net && h('div', { class: 'foot' },
          h('div', null, `${bytes(net.rx)} masuk · ${bytes(net.tx)} keluar`),
          h('div', { class: 'tilesub' }, net.name + (net.speed > 0 ? ' · ' + speed(net.speed) : '')))));

    const c = o.containers;
    const running = c.states.running || 0;
    const stopped = c.total - running;
    clear(row2,
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Container'), h('a', { class: 'btn sm', href: '#/docker' }, 'Lihat semua')),
        c.error ? h('p', { class: 'bad' }, c.error) :
          h('div', null,
            h('div', { class: 'row', style: { margin: '6px 0 8px' } },
              h('span', { class: 'big', style: { fontSize: '52px', marginTop: 0 } }, running, h('small', null, '/' + c.total)),
              h('span', { class: 'muted' }, 'berjalan')),
            h('p', { class: 'muted', style: { margin: '0 0 8px' } },
              stopped ? `${stopped} berhenti` : 'semua berjalan',
              c.states.paused ? ` · ${c.states.paused} dijeda` : '',
              c.states.restarting ? ` · ${c.states.restarting} restart` : ''),
            c.problems?.length
              ? h('ul', { class: 'list' }, c.problems.slice(0, 5).map((p) => h('li', null, h('span', { class: 'dot ' + (p.state === 'running' ? 'warn' : 'bad') }), h('b', { class: 'grow ellipsis' }, p.name), h('span', { class: 'muted ellipsis', style: { maxWidth: '50%' } }, p.status))))
              : h('p', { class: 'muted', style: { margin: 0 } }, h('span', { class: 'dot ok' }), ' Tidak ada container bermasalah.'))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, '24 jam'),
          h('div', { class: 'legend' },
            h('span', null, h('i', { style: { background: COLOR.cpu } }), 'CPU'),
            h('span', null, h('i', { style: { background: COLOR.mem } }), 'Memori'),
            h('span', null, h('i', { style: { background: COLOR.load } }), 'Load')),
          btn('Rincian', { sm: true, icon: 'arrow', onclick: () => openHistory(hist, o) })),
        hist.length > 1
          ? h('div', {
            class: 'chartlink', role: 'button', tabindex: 0, title: 'Buka rincian riwayat',
            onclick: () => openHistory(hist, o),
            onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openHistory(hist, o); } },
          }, spark(hist, cores))
          : h('p', { class: 'muted' }, 'Riwayat terkumpul tiap menit. Grafik muncul setelah beberapa menit.'),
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

    // Specs: what the machine actually is, next to what it is using.
    const platform = host.platform;
    const platformName = platform ? [platform.vendor, platform.product].filter(Boolean).join(' ') : '';
    const disks = (host.blockDevices || []).map((d) => `${d.name}${d.model ? ' ' + d.model : ''} ${bytes(d.size)}`);
    const nets = (host.nets || []).map((n) => n.name + (n.speed > 0 ? ' ' + speed(n.speed) : ''));
    clear(row3,
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Spesifikasi'), h('span', { class: 'muted', style: { fontSize: '12px' } }, 'dari host')),
        h('dl', { class: 'specs' },
          platformName && specItem('Platform', platformName, platform.bios),
          specItem('CPU', cpuSpec.model || '–'),
          specItem('Inti', `${cores} vCPU${cpuSpec.physical && cpuSpec.physical !== cores ? ` · ${cpuSpec.physical} fisik` : ''}${cpuSpec.cacheKB ? ` · cache ${bytes(cpuSpec.cacheKB * 1024)}` : ''}`),
          specItem('Memori', `${bytes(mem.total)} RAM · swap ${bytes(mem.swapTotal)}`),
          specItem('Disk', disks.length ? disks.join(' · ') : '–'),
          specItem('Jaringan', nets.length ? nets.join(' · ') : '–'),
          specItem('Sistem', [host.os, host.arch].filter(Boolean).join(' · ') || '–'),
          specItem('Kernel', host.kernel || '–'),
          specItem('Zona waktu', host.location || host.zone || '–'),
          specItem('Boot', host.bootedAt ? unixTime(host.bootedAt) : '–'))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Proses & I/O'), h('span', { class: 'muted', style: { fontSize: '12px' } }, 'sekarang')),
        h('div', { class: 'breakdown', title: 'Pembagian waktu CPU' },
          [['User', br.user, 'var(--accent)'], ['System', br.sys, 'var(--violet)'], ['I/O wait', br.iowait, 'var(--orange)'], ['Steal', br.steal, 'var(--warn)'], ['Idle', br.idle, 'var(--line)']]
            .map(([label, v, color]) => h('i', { style: { width: Math.max(0, Math.min(100, v || 0)) + '%', background: color }, title: `${label}: ${pct(v || 0)}` }))),
        h('div', { class: 'legend', style: { margin: '8px 0 14px', flexWrap: 'wrap', gap: '10px' } },
          [['User', br.user, 'var(--accent)'], ['System', br.sys, 'var(--violet)'], ['I/O wait', br.iowait, 'var(--orange)'], ['Steal', br.steal, 'var(--warn)'], ['Idle', br.idle, 'var(--line)']]
            .map(([label, v, color]) => h('span', null, h('i', { style: { background: color } }), `${label} ${pct(v || 0)}`))),
        h('dl', { class: 'specs' },
          specItem('Proses', `${procs.running ?? '–'} berjalan · ${procs.threads ?? '–'} thread · ${procs.blocked ?? 0} blocked`),
          specItem('Sejak boot', `${compact(procs.forks)} fork · ${compact(procs.contextSwitches)} ctx switch`),
          specItem('Disk I/O', `baca ${rate(io.read || 0)} · tulis ${rate(io.write || 0)}`),
          specItem('Jaringan', `masuk ${rate(o.rx)} · keluar ${rate(o.tx)}`),
          specItem('Memori cache', bytes(mem.cache)),
          specItem('Swap terpakai', `${bytes(mem.swapUsed)} / ${bytes(mem.swapTotal)}`))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Konsumsi teratas'), h('a', { class: 'btn sm', href: '#/docker' }, 'Docker')),
        c.top?.length
          ? h('ul', { class: 'list' }, c.top.map((t) => h('li', null,
            h('a', { class: 'grow ellipsis', href: '#/docker', title: t.name }, t.name),
            h('span', { class: 'mono muted', style: { fontSize: '12px' } }, pct(t.cpu)),
            h('span', { class: 'mono', style: { fontSize: '12px', textAlign: 'right' } },
              bytes(t.mem), t.memLimit ? h('span', { class: 'faint' }, ' / ' + bytes(t.memLimit)) : null))))
          : h('p', { class: 'muted', style: { margin: 0 } }, 'Menunggu sampel resource dari Docker. Angka muncul beberapa detik setelah dashboard membaca container.')));

    const totalUsed = (o.disks || []).reduce((s, d) => s + d.used, 0);
    const totalFree = (o.disks || []).reduce((s, d) => s + d.free, 0);
    clear(disksCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, 'Penyimpanan'),
        h('span', { class: 'muted' }, `${(o.disks || []).length} filesystem · ${bytes(totalUsed)} terpakai · ${bytes(totalFree)} sisa`)),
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
  const stopB = poll(async () => { try { const h = await act('system.history', { minutes: 1440 }); hist = Array.isArray(h) ? h : []; } catch { /* ignore */ } }, 60000);
  return () => { stopA(); stopB(); };
}
