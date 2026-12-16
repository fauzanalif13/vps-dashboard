import { h, clear, icon, btn, act, poll, bytes, unixTime, tzName, tzOffset, duration, empty, loading, fail, seg, toast } from '../ui.js';
import { t, tr, getLang, locale, titleParts } from '../i18n.js';

// Source Monitoring: what the VPS spent over 1 h … 30 days (CPU, memory,
// disk, network, per-container use, storage consumers) with insights and a
// PDF export of the same report. Data comes from the agent's monitor.report.

const NS = 'http://www.w3.org/2000/svg';
const RANGES = [['1h', '1 jam'], ['6h', '6 jam'], ['1d', '1 hari'], ['7d', '7 hari'], ['30d', '30 hari']];
const COLOR = { cpu: 'var(--accent)', mem: 'var(--violet)', load: 'var(--sky)', a: 'var(--accent)', b: 'var(--orange)' };

const pct = (n) => (n == null ? '–' : (n < 10 ? n.toFixed(1) : Math.round(n)) + '%');
const rate = (n) => bytes(n) + '/s';
const fmtGrowth = (n) => (n > 0 ? '+' : '') + bytes(n);

function svgEl(tag, attrs = {}, text) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null) el.setAttribute(k, v);
  if (text != null) el.textContent = text;
  return el;
}

function niceMax(v) {
  if (!(v > 0)) return 1;
  const base = Math.pow(10, Math.floor(Math.log10(v)));
  const n = v / base;
  return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * base;
}

function stamp(ts, long, spanDays) {
  const d = new Date(ts * 1000);
  if (long) return d.toLocaleString(locale(), { hour12: false, day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' });
  if (spanDays > 2) return d.toLocaleDateString(locale(), { day: 'numeric', month: 'short' });
  return d.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit', hour12: false });
}

// A line chart over time with a y axis, a few time labels and a hover read-out.
function chart(points, series, o) {
  const W = 900, H = o.height || 210;
  const pad = { l: 62, r: 14, t: 12, b: 26 };
  const iw = W - pad.l - pad.r, ih = H - pad.t - pad.b;
  const n = points.length;
  const spanDays = n > 1 ? (points[n - 1].t - points[0].t) / 86400 : 0;
  let max = o.max;
  if (!max) {
    let m = 0;
    for (const s of series) for (const p of points) m = Math.max(m, s.val(p) || 0);
    max = niceMax(m * 1.12) || 1;
    if (o.minMax) max = Math.max(max, o.minMax);
  }
  const x = (i) => pad.l + (n <= 1 ? 0 : (i / (n - 1)) * iw);
  const y = (v) => pad.t + ih - Math.min(1, Math.max(0, v / max)) * ih;
  const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, class: 'chart', role: 'img', 'aria-label': o.label });
  for (let i = 0; i <= 4; i++) {
    const v = (max / 4) * i;
    svg.appendChild(svgEl('line', { x1: pad.l, x2: W - pad.r, y1: y(v), y2: y(v), class: 'grid-line' }));
    svg.appendChild(svgEl('text', { x: pad.l - 9, y: y(v) + 4, 'text-anchor': 'end', class: 'chart-lab' }, o.fmtY(v)));
  }
  const ticks = Math.min(5, n);
  for (let i = 0; i < ticks; i++) {
    const idx = n <= 1 ? 0 : Math.round((i / Math.max(1, ticks - 1)) * (n - 1));
    svg.appendChild(svgEl('text', { x: x(idx), y: H - 7, 'text-anchor': i === 0 ? 'start' : i === ticks - 1 ? 'end' : 'middle', class: 'chart-lab' }, stamp(points[idx].t, false, spanDays)));
  }
  for (const s of series) {
    let d = '';
    points.forEach((p, i) => { d += (i ? 'L' : 'M') + x(i).toFixed(1) + ' ' + y(s.val(p) || 0).toFixed(1); });
    svg.appendChild(svgEl('path', { d, fill: 'none', stroke: s.color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke' }));
  }
  const vline = svgEl('line', { y1: pad.t, y2: pad.t + ih, class: 'chart-cursor', visibility: 'hidden' });
  svg.appendChild(vline);
  const tip = h('div', { class: 'charttip', hidden: true });
  const wrap = h('div', { class: 'chartwrap' }, svg, tip);
  const hide = () => { tip.hidden = true; vline.setAttribute('visibility', 'hidden'); };
  const move = (e) => {
    const px = e.clientX != null ? e.clientX : e.touches?.[0]?.clientX;
    if (px == null || n < 2) return;
    const rect = svg.getBoundingClientRect();
    if (!rect.width) return;
    const vx = ((px - rect.left) / rect.width) * W;
    const idx = Math.max(0, Math.min(n - 1, Math.round(((vx - pad.l) / iw) * (n - 1))));
    const p = points[idx];
    vline.setAttribute('x1', x(idx)); vline.setAttribute('x2', x(idx)); vline.setAttribute('visibility', 'visible');
    tip.hidden = false;
    clear(tip, h('b', null, stamp(p.t, true)),
      series.map((s) => h('div', { class: 'row', style: { gap: '8px', marginTop: '5px' } },
        h('i', { class: 'swatch', style: { background: s.color } }), h('span', { class: 'grow muted' }, s.label), h('span', { class: 'mono' }, s.fmt(s.val(p) || 0)))));
    tip.style.left = Math.max(6, Math.min(rect.width - 190, (x(idx) / W) * rect.width + 12)) + 'px';
  };
  wrap.addEventListener('mousemove', move);
  wrap.addEventListener('mouseleave', hide);
  wrap.addEventListener('touchmove', move, { passive: true });
  wrap.addEventListener('touchend', hide);
  return wrap;
}

function legend(series) {
  return h('div', { class: 'legend' }, series.map((s) => h('span', null, h('i', { style: { background: s.color } }), s.label)));
}

function usageBar(p, warnAt = 75, badAt = 90) {
  return h('div', { class: 'bar' + (p >= badAt ? ' bad' : p >= warnAt ? ' warn' : ''), style: { margin: 0, minWidth: '70px' } }, h('i', { style: { width: Math.min(100, p) + '%' } }));
}

function tile(kind, label, value, unit, lines) {
  return h('div', { class: 'tile ' + kind, style: { minHeight: 0 } },
    h('div', { class: 'eyebrow' }, label),
    h('div', { class: 'big', style: { fontSize: 'clamp(34px, 4vw, 52px)' } }, value, unit ? h('small', null, unit) : null),
    h('div', { class: 'foot', style: { marginTop: '10px' } }, lines.map((x) => h('div', null, x))));
}

const EVENT_LABEL = {
  new: 'container baru', gone: 'container hilang', recreated: 'dibuat ulang', started: 'dijalankan',
  stopped: 'berhenti', unhealthy: 'tidak sehat', restarting: 'restart berulang',
};

export default function monitor(el, ctx) {
  let range = '1d';
  let rep = null, seq = 0, busy = false, sortBy = 'mem';
  const head = h('div', { class: 'head' });
  const controls = h('div', { class: 'row wrap', style: { gap: '12px', alignItems: 'center', margin: '4px 0 18px' }, dataset: { tour: 'monitor-controls' } });
  const body = h('div', { class: 'stack', style: { gap: '20px' } });
  const [a, b] = titleParts(t('Source |Monitoring.'));
  clear(head, h('h1', { class: 'display md' }, a, h('em', null, b)), h('div', { class: 'chips', id: 'monchips' }));
  el.append(head,
    h('p', { class: 'sub' }, t('Menangkap aktivitas resource VPS dari waktu ke waktu: CPU, memori, disk, jaringan, pemakaian tiap container, dan apa yang paling banyak memakai storage. Ekspor sebagai PDF untuk laporan rinci beserta insight.')),
    controls, body);

  const pdfBtn = btn(t('Ekspor PDF'), { kind: 'primary', icon: 'download', onclick: () => exportPDF() });
  // The server renders report/PDF times in the viewer's own timezone (WITA here).
  const tzParams = () => ({ tzName: tzName(), tzOff: tzOffset() });
  const drawControls = () => clear(controls,
    seg(RANGES.map(([k, l]) => [k, t(l)]), range, (v) => { range = v; rep = null; renderBody(); load(); }),
    h('span', { class: 'spacer' }),
    h('button', { class: 'chip', type: 'button', onclick: () => { rep = null; renderBody(); load(); } }, icon('refresh', 15), t('Muat ulang')),
    pdfBtn);

  async function exportPDF() {
    if (busy) return;
    busy = true;
    pdfBtn.disabled = true;
    toast(t('Menyusun PDF… ini bisa memakan waktu hingga setengah menit.'));
    try {
      const params = { range, lang: getLang(), ...tzParams() };
      const res = await fetch('/api/a/monitor.pdf?p=' + encodeURIComponent(JSON.stringify(params)), { credentials: 'same-origin', headers: { 'X-Requested-With': 'vpsdash' } });
      if (!res.ok) {
        const j = await res.json().catch(() => null);
        throw new Error(j && j.error ? tr(j.error) : t('Galat {n}', { n: res.status }));
      }
      const blob = await res.blob();
      const m = /filename="?([^";]+)"?/.exec(res.headers.get('Content-Disposition') || '');
      const link = h('a', { href: URL.createObjectURL(blob), download: m ? m[1] : `source-monitoring-${range}.pdf` });
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(link.href), 10000);
      toast(t('PDF siap diunduh.'));
    } catch (e) { fail(e); } finally { busy = false; pdfBtn.disabled = false; }
  }

  function renderChips() {
    const c = document.getElementById('monchips');
    if (!c) return;
    if (!rep) return clear(c);
    const cov = rep.coverage;
    clear(c,
      h('span', { class: 'chip mono' }, rep.host.name || rep.server),
      h('span', { class: 'chip' }, h('span', { class: 'dot ' + (cov.percent >= 90 ? 'ok' : 'warn') }), t('Data {p} dari rentang', { p: pct(cov.percent) })),
      cov.points ? h('span', { class: 'chip' }, t('{n} titik data', { n: cov.points.toLocaleString(locale()) })) : null,
      tzName() ? h('span', { class: 'chip', title: t('Semua jam memakai zona waktu akses ini') }, t('Jam: {tz}', { tz: tzName() })) : null);
  }

  function renderBody() {
    renderChips();
    if (!rep) return clear(body, loading());
    const r = rep;
    if (!r.coverage.points) {
      return clear(body, h('div', { class: 'card' }, empty(t('Belum ada data pemantauan'), t('Pencatatan dimulai saat agent berjalan. Coba lagi dalam beberapa menit.'))));
    }
    const st = r.stats;
    const cores = r.host.cpus || 1;
    const root = r.disks.find((d) => d.mount === '/') || r.disks[0];
    clear(body,
      h('div', { class: 'grid g4' },
        tile('lime', t('CPU'), Math.round(st.cpu.avg), '%', [t('rata-rata · puncak {p}', { p: pct(st.cpu.max) }), t('{n} vCPU · I/O wait {p}', { n: cores, p: pct(st.iowait.avg) })]),
        tile('dark', t('Memori'), Math.round(st.mem.avg), '%', [t('rata-rata · puncak {p}', { p: pct(st.mem.max) }), t('dari {size} RAM', { size: bytes(r.host.memTotal) })]),
        tile('violet', t('Disk {mount}', { mount: root ? root.mount : '' }), root ? Math.round(root.usedPct) : '–', root ? '%' : '', root
          ? [t('{used} dari {total}', { used: bytes(root.used), total: bytes(root.total) }),
            root.perDay ? t('{g} per hari', { g: fmtGrowth(root.perDay) }) + (root.daysToFull ? ' · ' + t('penuh ±{d} hari', { d: Math.round(root.daysToFull) }) : '') : t('sisa {free}', { free: bytes(root.free) })]
          : []),
        tile('sky', t('Jaringan'), bytes(r.netIn + r.netOut).split(' ')[0], bytes(r.netIn + r.netOut).split(' ')[1], [t('masuk {a} · keluar {b}', { a: bytes(r.netIn), b: bytes(r.netOut) }), t('total perkiraan dalam rentang')])),
      insightsCard(r),
      h('div', { class: 'card' }, h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('CPU, memori & load')),
        legend([{ label: t('CPU'), color: COLOR.cpu }, { label: t('Memori'), color: COLOR.mem }, { label: t('Load per core'), color: COLOR.load }])),
        chart(r.series, [
          { label: t('CPU'), color: COLOR.cpu, val: (p) => p.cpu, fmt: pct },
          { label: t('Memori'), color: COLOR.mem, val: (p) => p.mem, fmt: pct },
          { label: t('Load per core'), color: COLOR.load, val: (p) => p.load, fmt: pct },
        ], { max: 100, fmtY: (v) => Math.round(v) + '%', label: t('Grafik CPU, memori dan load') })),
      h('div', { class: 'grid g2' },
        h('div', { class: 'card' }, h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Jaringan')), legend([{ label: t('Masuk¦in'), color: COLOR.a }, { label: t('Keluar¦out'), color: COLOR.b }])),
          chart(r.series, [
            { label: t('Masuk¦in'), color: COLOR.a, val: (p) => p.rx, fmt: rate },
            { label: t('Keluar¦out'), color: COLOR.b, val: (p) => p.tx, fmt: rate },
          ], { fmtY: rate, minMax: 1024, height: 190, label: t('Grafik jaringan masuk dan keluar') })),
        h('div', { class: 'card' }, h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Disk I/O')), legend([{ label: t('Baca'), color: COLOR.a }, { label: t('Tulis'), color: COLOR.b }])),
          chart(r.series, [
            { label: t('Baca'), color: COLOR.a, val: (p) => p.diskR, fmt: rate },
            { label: t('Tulis'), color: COLOR.b, val: (p) => p.diskW, fmt: rate },
          ], { fmtY: rate, minMax: 1024, height: 190, label: t('Grafik baca dan tulis disk') }))),
      statsCard(r),
      containersCard(r),
      storageCard(r),
      eventsCard(r),
      procsCard(r));
  }

  const LEVEL = { crit: 'Kritis', warn: 'Perhatian', ok: 'Baik', info: 'Info' };
  function insightsCard(r) {
    return h('div', { class: 'card' },
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Insight')), h('span', { class: 'muted', style: { fontSize: '12px' } }, t('diperbarui {time}', { time: unixTime(r.generated) + (tzName() ? ' ' + tzName() : '') }))),
      h('div', { class: 'stack', style: { gap: '10px' } }, r.insights.map((i) => h('div', { class: 'ins ' + i.level },
        h('div', { class: 'row', style: { gap: '10px', flexWrap: 'wrap' } }, h('span', { class: 'badge ' + (i.level === 'crit' ? 'bad' : i.level === 'warn' ? 'warn' : i.level === 'ok' ? 'ok' : '') }, t(LEVEL[i.level] || 'Info')), h('b', null, i.title)),
        h('p', { style: { margin: '6px 0 0' } }, i.text)))));
  }

  function statsCard(r) {
    const f = { pct, rate, num: (v) => v.toFixed(2) };
    const rows = [['CPU total', 'cpu', 'pct'], ['Memori terpakai', 'mem', 'pct'], ['Load 1 menit', 'load', 'num'], ['I/O wait', 'iowait', 'pct'], ['Steal (hypervisor)', 'steal', 'pct'],
      ['Jaringan masuk', 'rx', 'rate'], ['Jaringan keluar', 'tx', 'rate'], ['Disk baca', 'diskR', 'rate'], ['Disk tulis', 'diskW', 'rate']];
    return h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Statistik host'))),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Metrik')), h('th', { class: 'num' }, t('Rata-rata')), h('th', { class: 'num' }, 'P95'), h('th', { class: 'num' }, t('Puncak')), h('th', { class: 'num hide-sm' }, t('Waktu puncak')))),
        h('tbody', null, rows.filter(([, k]) => r.stats[k]).map(([label, k, fmt]) => {
          const s = r.stats[k];
          return h('tr', null, h('td', null, t(label)), h('td', { class: 'num' }, f[fmt](s.avg)), h('td', { class: 'num muted' }, f[fmt](s.p95)), h('td', { class: 'num' }, f[fmt](s.max)), h('td', { class: 'num muted hide-sm' }, unixTime(s.maxAt)));
        })))),
      r.host.swapTotal ? h('p', { class: 'hint', style: { margin: '10px 4px 0' } }, t('Swap: rata-rata {avg}, tertinggi {max} dari {total}.', { avg: bytes(r.swapAvg), max: bytes(r.swapMax), total: bytes(r.host.swapTotal) })) : null);
  }

  function containersCard(r) {
    const list = [...r.containers];
    list.sort((x, y) => (sortBy === 'mem' ? (y.memAvg || 0) - (x.memAvg || 0) : (y.cpuAvg || 0) - (x.cpuAvg || 0)));
    const maxMem = Math.max(1, ...list.map((c) => c.memAvg || 0));
    return h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Container: siapa yang memakai resource')),
        seg([['mem', t('Memori')], ['cpu', t('CPU')]], sortBy, (v) => { sortBy = v; renderBody(); })),
      list.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Container¦col')), h('th', null, t('Memori rata-rata')), h('th', { class: 'num hide-sm' }, t('Memori puncak')), h('th', { class: 'num hide-sm' }, t('% RAM')), h('th', { class: 'num hide-sm' }, t('Batas')), h('th', { class: 'num' }, t('CPU rata-rata')), h('th', { class: 'num hide-sm' }, t('CPU puncak')), h('th', { class: 'num hide-sm' }, t('Terlihat')))),
        h('tbody', null, list.map((c) => {
          const nearLimit = c.memLimit && c.memMax / c.memLimit >= 0.9;
          return h('tr', null,
            h('td', null, h('div', { class: 'row', style: { gap: '8px' } }, h('span', { class: 'dot ' + (c.running ? 'ok' : 'bad') }), h('b', { class: 'ellipsis', title: c.state || '' }, c.name))),
            h('td', { style: { minWidth: '150px' } }, c.memAvg ? h('div', { class: 'row' }, h('div', { class: 'bar grow', style: { margin: 0 } }, h('i', { style: { width: (c.memAvg / maxMem) * 100 + '%', background: 'var(--violet)' } })), h('span', { class: 'mono' }, bytes(c.memAvg))) : h('span', { class: 'muted' }, c.running ? '–' : (c.state || t('berhenti')))),
            h('td', { class: 'num hide-sm' + (nearLimit ? ' bad' : '') }, c.memMax ? bytes(c.memMax) : '–'),
            h('td', { class: 'num hide-sm' }, c.memAvg ? pct(c.memShare) : '–'),
            h('td', { class: 'num muted hide-sm' }, c.memLimit ? bytes(c.memLimit) : '–'),
            h('td', { class: 'num' }, c.memAvg ? pct(c.cpuAvg) : '–'),
            h('td', { class: 'num hide-sm' }, c.memAvg ? pct(c.cpuMax) : '–'),
            h('td', { class: 'num muted hide-sm' }, c.memAvg ? pct(c.presence) : '–'));
        })))) : empty(t('Tidak ada data container pada rentang ini.')),
      r.outsideMem ? h('p', { class: 'hint', style: { margin: '10px 4px 0' } }, t('Di luar container (sistem, proses host, cache): rata-rata {size}.', { size: bytes(r.outsideMem) })) : null);
  }

  function storageCard(r) {
    const s = r.storage;
    const disks = h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, h('th', null, 'Mount'), h('th', null, t('Pemakaian')), h('th', { class: 'num hide-sm' }, t('Sisa')), h('th', { class: 'num hide-sm' }, 'Total'), h('th', { class: 'num' }, t('Perubahan')), h('th', { class: 'num hide-sm' }, t('Penuh dalam')))),
      h('tbody', null, r.disks.map((d) => h('tr', null,
        h('td', { class: 'mono' }, d.mount),
        h('td', { style: { minWidth: '170px' } }, h('div', { class: 'row' }, h('div', { class: 'grow' }, usageBar(d.usedPct, 80, 90)), h('span', { class: 'mono' }, pct(d.usedPct)))),
        h('td', { class: 'num hide-sm' }, bytes(d.free)), h('td', { class: 'num hide-sm' }, bytes(d.total)),
        h('td', { class: 'num' }, d.perDay || d.delta ? fmtGrowth(d.delta) : '–'),
        h('td', { class: 'num hide-sm' }, d.daysToFull ? (d.daysToFull > 365 ? t('> 1 tahun') : t('{d} hari', { d: Math.round(d.daysToFull) })) : '–'))))));
    const kids = [h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Penyimpanan: apa yang paling banyak memakai'))), disks];
    if (!s) {
      kids.push(h('div', { class: 'row muted', style: { gap: '10px', marginTop: '14px' } }, h('div', { class: 'spinner', style: { width: '18px', height: '18px' } }), t('Memindai penyimpanan… (bisa sampai setengah menit)')));
      return h('div', { class: 'card flat' }, kids);
    }
    const dockerRows = [['Image', s.images], ['Lapisan tulis container', s.containers], ['Volume', s.volumes], ['Cache build', s.buildCache]];
    const list = (rows, cols) => h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, cols.map((c, i) => h('th', { class: i === 1 ? 'num' : '' }, c)))), h('tbody', null, rows)));
    if (!s.dockerErr) {
      kids.push(h('h3', { class: 'subhead' }, t('Pemakaian Docker')),
        list(dockerRows.map(([label, v]) => h('tr', null, h('td', null, t(label)), h('td', { class: 'num' }, v.count), h('td', { class: 'num' }, bytes(v.size)), h('td', { class: 'num' }, v.reclaimable ? bytes(v.reclaimable) : '–'))), [t('Jenis'), t('Jumlah'), t('Ukuran'), t('Bisa dibersihkan')].map((x) => x)));
      if (s.topVolumes?.length) kids.push(h('h3', { class: 'subhead' }, t('Volume terbesar')), list(s.topVolumes.map((v) => h('tr', null, h('td', { class: 'mono' }, v.name), h('td', { class: 'num' }, bytes(v.size)), h('td', { class: 'muted' }, v.unused ? t('tidak dipakai') : (v.users || []).join(', ')))), [t('Nama'), t('Ukuran'), t('Dipakai oleh')]));
      if (s.topImages?.length) kids.push(h('h3', { class: 'subhead' }, t('Image terbesar')), list(s.topImages.map((v) => h('tr', null, h('td', { class: 'mono' }, v.name), h('td', { class: 'num' }, bytes(v.size)), h('td', { class: 'muted' }, v.unused ? t('tidak dipakai') : ''))), [t('Nama'), t('Ukuran'), t('Status')]));
    } else kids.push(h('p', { class: 'bad' }, tr(s.dockerErr)));
    if (s.dirs?.length) kids.push(h('h3', { class: 'subhead' }, t('Folder terbesar di host')), list(s.dirs.map((d) => h('tr', null, h('td', { class: 'mono', style: { overflowWrap: 'anywhere' } }, d.path), h('td', { class: 'num' }, bytes(d.size) + (d.truncated ? '+' : '')))), [t('Lokasi'), t('Ukuran')]));
    if (s.largest?.length) kids.push(h('h3', { class: 'subhead' }, t('Berkas terbesar di home')), list(s.largest.slice(0, 10).map((d) => h('tr', null, h('td', { class: 'mono', style: { overflowWrap: 'anywhere' } }, d.path), h('td', { class: 'num' }, bytes(d.size)))), [t('Lokasi'), t('Ukuran')]));
    kids.push(h('p', { class: 'hint', style: { margin: '12px 4px 0' } }, t('Ukuran image Docker menghitung layer bersama berkali-kali, sehingga total bisa lebih besar dari pemakaian disk nyata. Pemindaian adalah kondisi saat ini (di-cache hingga 10 menit).') + (s.truncated ? ' ' + t('Pemindaian dibatasi waktu; angka folder bisa lebih kecil dari kenyataan.') : '')));
    return h('div', { class: 'card flat' }, kids);
  }

  function eventsCard(r) {
    return h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Aktivitas container')), h('span', { class: 'muted', style: { fontSize: '12px' } }, t('{n} kejadian', { n: r.events.length }))),
      r.events.length ? h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Waktu')), h('th', null, t('Container¦col')), h('th', null, t('Kejadian')), h('th', { class: 'hide-sm' }, t('Detail')))),
        h('tbody', null, r.events.slice(0, 50).map((e) => h('tr', null, h('td', { class: 'nowrap muted' }, unixTime(e.t)), h('td', { class: 'mono' }, e.name),
          h('td', null, h('span', { class: 'badge ' + (e.kind === 'stopped' || e.kind === 'unhealthy' || e.kind === 'restarting' ? 'warn' : '') }, t(EVENT_LABEL[e.kind] || e.kind))), h('td', { class: 'muted hide-sm' }, e.detail || '')))))) : empty(t('Tidak ada perubahan status container pada rentang ini.')));
  }

  function procsCard(r) {
    if (!r.procs?.length) return null;
    return h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Proses terbesar saat ini')), h('span', { class: 'muted', style: { fontSize: '12px' } }, t('menurut memori (RSS)'))),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, 'PID'), h('th', null, t('Proses')), h('th', { class: 'hide-sm' }, t('Pengguna¦user')), h('th', { class: 'num' }, t('Memori')), h('th', null, t('Container¦col')))),
        h('tbody', null, r.procs.map((p) => h('tr', null, h('td', { class: 'mono muted' }, p.pid), h('td', { class: 'mono' }, p.name), h('td', { class: 'hide-sm' }, p.user), h('td', { class: 'num' }, bytes(p.rss)), h('td', { class: 'mono muted' }, p.container || '–')))))));
  }

  async function load() {
    const my = ++seq;
    try {
      if (!rep) {
        const quick = await act('monitor.report', { range, lang: getLang(), storage: false, ...tzParams() });
        if (my !== seq) return;
        rep = quick;
        renderBody();
      }
      const full = await act('monitor.report', { range, lang: getLang(), storage: true, ...tzParams() });
      if (my !== seq) return;
      rep = full;
      renderBody();
    } catch (e) { if (my === seq) { if (!rep) clear(body, h('div', { class: 'card' }, h('p', { class: 'bad' }, e.message))); else fail(e); } }
  }

  drawControls();
  renderBody();
  const stop = poll(load, 60000);
  return () => { seq++; stop(); };
}
