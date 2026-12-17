import { h, clear, icon, btn, iconBtn, act, poll, bytes, bytesParts, duration, pct, unixTime, can, fail, modal, seg, empty } from '../ui.js';
import { t, locale, titleParts } from '../i18n.js';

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
function clock(t) { return new Date(t * 1000).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit', hour12: false }); }
function fullTime(t) { return new Date(t * 1000).toLocaleString(locale(), { hour12: false, day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }); }
function speed(mbps) { return mbps >= 1000 ? (mbps / 1000).toFixed(mbps % 1000 ? 1 : 0) + ' Gbps' : mbps + ' Mbps'; }
function compact(n) { return n >= 1e6 ? (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + ' ' + t('jt') : n >= 1e3 ? (n / 1e3).toFixed(1) + ' ' + t('rb') : String(n || 0); }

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
  svg.setAttribute('aria-label', t('Grafik CPU, memori dan load 24 jam terakhir'));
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

  const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, class: 'chart', role: 'img', 'aria-label': opts.label || t('Grafik riwayat') });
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
    seg([['60', t('1 jam')], ['360', t('6 jam')], ['1440', t('24 jam')]], '1440', (v) => { range = +v; draw(); }),
    h('span', { class: 'spacer' }),
    h('span', { class: 'muted', style: { fontSize: '12.5px' } }, t('Satu titik per menit')));
  const body = h('div', { class: 'stack', style: { gap: '16px' } },
    specRow, controls, area, statsArea,
    h('p', { class: 'hint', style: { margin: 0 } }, t('Riwayat disimpan di memori agent dashboard; setelah agent restart, grafik mulai terkumpul lagi dari nol.')));

  const pctSeries = [
    { key: 'cpu', label: 'CPU', color: COLOR.cpu, val: (s) => s.cpu, fmt: (v) => pct(v) },
    { key: 'mem', label: t('Memori'), color: COLOR.mem, val: (s) => s.mem, fmt: (v) => pct(v) },
    { key: 'load', label: t('Load (per core)'), color: COLOR.load, val: (s) => (s.load / cores) * 100, fmt: (v) => pct(v) },
  ];
  const netSeries = [
    { key: 'rx', label: t('Masuk¦in'), color: COLOR.rx, val: (s) => s.rx, fmt: rate },
    { key: 'tx', label: t('Keluar¦out'), color: COLOR.tx, val: (s) => s.tx, fmt: rate },
  ];
  const ioSeries = [
    { key: 'diskR', label: t('Baca'), color: COLOR.read, val: (s) => s.diskR, fmt: rate },
    { key: 'diskW', label: t('Tulis'), color: COLOR.write, val: (s) => s.diskW, fmt: rate },
  ];

  const table = (data) => {
    const rows = [
      [t('CPU total'), 'cpu', (v) => pct(v)],
      [t('CPU user'), 'user', (v) => pct(v)],
      [t('CPU system'), 'sys', (v) => pct(v)],
      [t('I/O wait'), 'iowait', (v) => pct(v)],
      [t('Steal (hypervisor)'), 'steal', (v) => pct(v)],
      [t('Memori'), 'mem', (v) => pct(v)],
      [t('Load 1m'), 'load', (v) => v.toFixed(2)],
      [t('Jaringan masuk'), 'rx', rate],
      [t('Jaringan keluar'), 'tx', rate],
      [t('Disk baca'), 'diskR', rate],
      [t('Disk tulis'), 'diskW', rate],
    ];
    return h('div', { class: 'tablewrap' }, h('table', { class: 't' },
      h('thead', null, h('tr', null, h('th', null, t('Metrik')), h('th', { class: 'num' }, t('Sekarang')), h('th', { class: 'num' }, t('Rata-rata')), h('th', { class: 'num' }, t('Puncak')), h('th', { class: 'num' }, t('Terendah')))),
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
      clear(area, empty(t('Belum cukup data'), t('Grafik muncul setelah beberapa menit pengamatan.')));
      clear(statsArea);
      return;
    }
    clear(area,
      h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
        h('div', { class: 'legend', style: { marginBottom: '4px' } },
          h('span', null, h('i', { style: { background: COLOR.cpu } }), 'CPU'),
          h('span', null, h('i', { style: { background: COLOR.mem } }), t('Memori')),
          h('span', null, h('i', { style: { background: COLOR.load } }), t('Load / {cores} core', { cores }))),
        chart(data, { series: pctSeries, max: 100, fmtY: (v) => Math.round(v) + '%', label: t('CPU, memori dan load') })),
      h('div', { class: 'grid g2' },
        h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
          h('div', { class: 'eyebrow muted' }, t('Jaringan')),
          chart(data, { series: netSeries, max: 'auto', minMax: 1024, fmtY: rate, height: 200, label: t('Jaringan masuk dan keluar') })),
        h('div', { class: 'card', style: { margin: 0, padding: '14px 16px' } },
          h('div', { class: 'eyebrow muted' }, t('Disk I/O')),
          chart(data, { series: ioSeries, max: 'auto', minMax: 1024, fmtY: rate, height: 200, label: t('Baca dan tulis disk') }))));
    clear(statsArea, table(data));
  };
  draw();
  return modal({ title: t('Riwayat resource'), size: 'wide', body });
}

function specItem(label, value, title) {
  return h('div', { class: 'spec' }, h('dt', null, label), h('dd', { title: title || null }, value));
}

// ---------- Tur cepat ----------

function tourSteps(ctx) {
  const all = [
    {
      icon: 'grid', title: t('Ringkasan'), where: t('Ringkasan'), page: '#/overview', target: 'overview-tiles',
      body: [
        t('Halaman ini menampilkan detak VPS Anda: CPU, memori, disk, jaringan, load, spesifikasi host, grafik 24 jam, container bermasalah, dan backup terakhir.'),
        t('Di HP, dashboard bisa dipasang seperti aplikasi (PWA) lewat menu pengguna → Pasang aplikasi.'),
      ],
      tips: [
        t('Warna tile: hijau limau = CPU, gelap = memori, ungu = disk, biru = jaringan.'),
      ],
    },
    {
      icon: 'activity', title: t('Grafik 24 jam'), where: t('Ringkasan'), page: '#/overview', target: 'overview-history',
      body: [
        t('Kartu 24 jam merangkum CPU, memori, dan load satu hari terakhir. Klik grafik atau tombol Rincian untuk membuka riwayat per menit beserta tabel statistik.'),
      ],
      tips: [t('Gunakan untuk melihat lonjakan pemakaian sebelum memutuskan menambah resource.')],
    },
    {
      icon: 'box', title: t('Container & backup terakhir'), where: t('Ringkasan'), page: '#/overview', target: 'overview-containers',
      body: [
        t('Kartu Container menunjukkan berapa container yang berjalan dan mana yang bermasalah; klik Lihat semua untuk masuk ke halaman Docker.'),
        t('Di sebelahnya ada pintasan File, Database, dan Log container, serta ringkasan backup terakhir.'),
      ],
    },
    {
      icon: 'bell', title: t('Notifikasi & kegiatan'), where: t('Notifikasi'), page: '#/notify/ringkasan', target: 'notify-stats',
      body: [
        t('Halaman Notifikasi mencatat semua kegiatan di VPS: status gateway WhatsApp, jumlah pesan hari ini, pemantauan terminal, dan log kegiatan terbaru.'),
        t('Kejadian dikirim ke WhatsApp lewat gateway wa-go sesuai kategori, template, penerima, dan jam tenang yang Anda atur.'),
      ],
      tips: [t('Gunakan tab Kegiatan untuk menyaring log berdasarkan kategori dan status pengiriman.')],
    },
    {
      icon: 'link', title: t('Gateway WhatsApp'), where: t('Notifikasi · WhatsApp'), page: '#/notify/whatsapp', target: 'notify-wa', need: 'admin',
      body: [
        t('Tautkan nomor bot dengan memindai QR atau meminta kode pairing. Status koneksi, nomor tertaut, dan pengujian kirim ada di sini.'),
      ],
      tips: [t('Selama QR belum dipindai, notifikasi tetap tercatat di log tetapi tidak dikirim ke WhatsApp.')],
    },
    {
      icon: 'bell', title: t('Bot asisten WhatsApp'), where: t('Notifikasi · Bot'), page: '#/notify/bot', target: 'notify-bot', need: 'admin',
      body: [
        t('Bot membalas chat dari nomor yang diizinkan. Anda bisa menanyakan status, monitoring, docker, backup, terminal, dan ringkasan Claude Code.'),
        t('Kirim perintah terminal dengan awalan !: !all daftar sesi, !s 2 pilih sesi nomor 2, !"pesan" kirim ke sesi aktif, !c "pesan" / !b "perintah" buat sesi baru + langsung jalan.'),
      ],
      tips: [t('Isi daftar nomor yang diizinkan agar hanya Anda yang dilayani bot.')],
    },
    {
      icon: 'monitor', title: t('Source Monitoring'), where: t('Source Monitoring'), page: '#/monitor', target: 'monitor-controls',
      body: [
        t('Laporan pemakaian sumber daya untuk 1 jam sampai 30 hari: tren CPU, memori, disk, jaringan, kontainer teratas, dan rekomendasi.'),
        t('Pilih rentang waktu di sini, lalu unduh PDF untuk arsip atau laporan.'),
      ],
      tips: [t('Gunakan untuk melihat kontainer mana yang paling boros memori/CPU.')],
    },
    {
      icon: 'box', title: t('Docker'), where: t('Docker'), page: '#/docker', target: 'docker-list',
      body: [
        t('Kelola container per proyek compose: start, stop, restart, jeda, lihat log, inspect, serta image, volume, dan network.'),
      ],
      tips: [t('Container bertanda "dilindungi" hanya bisa dihentikan admin dengan konfirmasi.')],
    },
    {
      icon: 'folder', title: t('Berkas'), where: t('Berkas'), page: '#/files', target: 'files-card', need: 'operator',
      body: [
        t('Buka folder Home, Docker volumes, dan sertifikat. Upload drag & drop, edit, kompres/ekstrak, cari, dan ganti izin file.'),
      ],
      tips: [t('Folder Docker volumes dan Sertifikat hanya-baca untuk keamanan.')],
    },
    {
      icon: 'broom', title: t('Pembersihan'), where: t('Pembersihan'), page: '#/clean', target: 'clean-docker', need: 'operator',
      body: [
        t('Analisis ruang disk dari cache, log, image/container Docker, dan file besar, lalu bersihkan dengan konfirmasi.'),
      ],
      tips: [t('Pembersihan Docker bisa menghentikan sementara container yang berjalan — baca konfirmasinya.')],
    },
    {
      icon: 'db', title: t('Database'), where: t('Database'), page: '#/db', target: 'db-body', need: 'operator',
      body: [
        t('Jelajahi tabel database Postgres di Docker dan jalankan query SQL. Mode baca-saja aktif secara bawaan.'),
      ],
      tips: [t('Uji query perubahan di database percobaan sebelum menyentuh data produksi.')],
    },
    {
      icon: 'archive', title: t('Backup'), where: t('Backup'), page: '#/backups', target: 'backups-jobs', need: 'operator',
      body: [
        t('Atur jadwal backup harian/mingguan atau jalankan backup manual. Progres berjalan tampil di atas, dan backup manual bisa diunduh otomatis.'),
      ],
      tips: [t('Periksa daftar backup terakhir secara berkala untuk memastikan jadwal berjalan.')],
    },
    {
      icon: 'restore', title: t('Pulihkan'), where: t('Pulihkan'), page: '#/restore', target: 'restore-files', need: 'admin',
      body: [
        t('Kembalikan database, folder, atau arsip lengkap hanya dari backup bertanda tangan HMAC kunci VPS ini.'),
      ],
      tips: [t('Uji pemulihan di database/folder percobaan sebelum acara penting.')],
    },
    {
      icon: 'terminal', title: t('Terminal & Claude Code'), where: t('Terminal'), page: '#/terminal', target: 'term-card', need: 'admin',
      body: [
        t('Shell asli di VPS sebagai user login Anda. Sesi tetap berjalan walau halaman ditutup; buka lagi untuk melanjutkan.'),
        t('Buka tab Claude Code, pilih Provider dan Model di toolbar (lewat AI Router), lalu bekerja seperti di SSH.'),
      ],
      tips: [
        t('Perubahan di Terminal bisa dipantau dari Notifikasi (progress sesi & ringkasan Claude Code via WA).'),
        t('Tombol Esc, Ctrl, panah tersedia untuk pengguna HP.'),
      ],
    },
    {
      icon: 'network', title: t('AI Router'), where: t('AI Router'), page: '#/airouter', target: 'airouter-main',
      body: [
        t('Kelola OmniRoute: pilih provider/model global Claude Code, lihat pemakaian AI 24 jam/7/30 hari, dan atur API key native.'),
      ],
      tips: [t('Hanya provider yang sudah punya API key yang ditampilkan di pemilih model.')],
    },
    {
      icon: 'file', title: t('Dokumentasi'), where: t('Dokumentasi'), page: '#/docs', target: 'docs-wrap',
      body: [
        t('Panduan singkat tiap fitur: klik bagian di daftar isi untuk membuka penjelasan dan langkah yang sering dipakai.'),
      ],
    },
    {
      icon: 'activity', title: t('Aktivitas'), where: t('Aktivitas'), page: '#/activity', target: 'activity-card', need: 'admin',
      body: [
        t('Semua perubahan dicatat berantai dengan hash SHA-256 sehingga dapat diaudit. Baris yang diubah atau dihapus akan ketahuan.'),
      ],
      tips: [t('Gunakan kotak pencarian untuk menyaring berdasarkan pengguna, aksi, atau target.')],
    },
    {
      icon: 'settings', title: t('Pengaturan'), where: t('Pengaturan'), page: '#/settings', target: 'settings-body',
      body: [
        t('Kelola akun, 2FA, pengguna & peran, folder yang bisa dibuka, batas file, backup, dan container dilindungi.'),
      ],
      tips: [t('Peran: Viewer melihat, Operator mengelola, Admin mengubah pengaturan sensitif.')],
    },
  ];
  return all.filter((s) => !s.need || can(ctx.user, s.need));
}

let activeTour = null;

function openTour(ctx, startAt = 0) {
  if (activeTour) activeTour.close();
  const steps = tourSteps(ctx);
  if (!steps.length) return;
  let idx = Math.max(0, Math.min(steps.length - 1, startAt));
  let closed = false;
  let hlTarget = null;
  let stepSeq = 0;
  let findT = null;
  let moveT = null;

  const finish = () => { try { localStorage.setItem('vd.tour.seen', '1'); } catch { /* ignore */ } };

  const spot = h('div', { class: 'tour-spot', hidden: true, 'aria-hidden': 'true' });
  const body = h('div', { class: 'stack', style: { gap: '10px' } });
  const card = h('div', { class: 'tour-card', role: 'dialog', 'aria-label': t('Tur cepat VPS Dashboard'), tabindex: '-1' }, body);

  const placeSpot = () => {
    if (closed || !hlTarget) return;
    if (!hlTarget.isConnected) { hlTarget = null; spot.hidden = true; return; }
    const r = hlTarget.getBoundingClientRect();
    if (!r.width && !r.height) { spot.hidden = true; return; }
    const pad = 6;
    spot.hidden = false;
    spot.style.left = Math.round(r.left - pad) + 'px';
    spot.style.top = Math.round(r.top - pad) + 'px';
    spot.style.width = Math.round(r.width + pad * 2) + 'px';
    spot.style.height = Math.round(r.height + pad * 2) + 'px';
  };
  const onMove = () => {
    if (moveT) cancelAnimationFrame(moveT);
    moveT = requestAnimationFrame(placeSpot);
  };
  const onHash = () => { hlTarget = null; spot.hidden = true; };
  const onKey = (e) => {
    if (closed) return;
    if (e.key === 'Escape') { e.preventDefault(); close(); return; }
    const active = document.activeElement;
    if (active && active !== document.body && !card.contains(active)) return;
    if (e.key === 'ArrowRight' && idx < steps.length - 1) { e.preventDefault(); idx++; draw(); }
    else if (e.key === 'ArrowLeft' && idx > 0) { e.preventDefault(); idx--; draw(); }
  };

  const highlightFor = (s) => {
    const seq = ++stepSeq;
    hlTarget = null;
    spot.hidden = true;
    clearTimeout(findT);
    if (!s.target) return;
    const started = Date.now();
    let found = false;
    const attempt = () => {
      if (closed || seq !== stepSeq) return;
      const el = document.querySelector('[data-tour="' + s.target + '"]');
      if (el) {
        // Scroll once when the target first appears (or reappears after the
        // page was redrawn); on later ticks just follow its box.
        if (hlTarget !== el) {
          hlTarget = el;
          el.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' });
          found = true;
        }
        placeSpot();
      }
      const elapsed = Date.now() - started;
      if (!found && elapsed < 6000) findT = setTimeout(attempt, 150);
      else if (found && elapsed < 10000) findT = setTimeout(attempt, 350);
    };
    // Let route() mount the destination page before looking for the target.
    findT = setTimeout(attempt, 60);
  };

  function close() {
    if (closed) return;
    closed = true;
    finish();
    clearTimeout(findT);
    if (moveT) cancelAnimationFrame(moveT);
    document.removeEventListener('keydown', onKey);
    window.removeEventListener('hashchange', onHash);
    window.removeEventListener('scroll', onMove, true);
    window.removeEventListener('resize', onMove);
    card.remove();
    spot.remove();
    if (activeTour && activeTour.close === close) activeTour = null;
  }

  const draw = () => {
    const s = steps[idx];
    if (s.page && location.hash !== s.page) ctx.go(s.page);
    clear(body,
      h('div', { class: 'row', style: { gap: '12px', alignItems: 'flex-start' } },
        h('div', { class: 'ficon dir', style: { width: '42px', height: '42px', borderRadius: '14px', flex: 'none' } }, icon(s.icon, 21)),
        h('div', { class: 'grow', style: { minWidth: 0 } },
          h('div', { class: 'eyebrow muted' }, t('Langkah {n} dari {total}', { n: idx + 1, total: steps.length }), s.where ? ' · ' + s.where : ''),
          h('h2', { class: 'h2', style: { marginTop: '2px', fontSize: '21px' } }, s.title)),
        iconBtn('close', t('Tutup tur'), close, { sm: true })),
      ...s.body.map((p) => h('p', { style: { margin: 0, lineHeight: 1.6, fontSize: '14px' } }, p)),
      s.tips && s.tips.length > 0 && h('div', { class: 'tour-tips' },
        h('div', { class: 'eyebrow muted', style: { marginBottom: '4px' } }, t('Tips')),
        h('ul', { style: { margin: 0, paddingLeft: '18px', lineHeight: 1.6, fontSize: '13.5px' } }, s.tips.map((x) => h('li', null, x)))),
      h('div', { class: 'row wrap', style: { gap: '8px', marginTop: '2px', alignItems: 'center' } },
        h('div', { class: 'row', style: { gap: '5px', flex: '1', flexWrap: 'wrap', minWidth: '80px' } }, steps.map((_, i) => h('span', {
          style: { width: i === idx ? '18px' : '7px', height: '7px', borderRadius: '99px', background: i === idx ? 'var(--accent)' : 'var(--line)', transition: 'width .15s' },
        }))),
        idx > 0 && btn(t('Sebelumnya'), { sm: true, onclick: () => { idx--; draw(); } }),
        idx < steps.length - 1
          ? btn(t('Berikutnya'), { kind: 'primary', sm: true, icon: 'arrow', onclick: () => { idx++; draw(); } })
          : btn(t('Selesai'), { kind: 'primary', sm: true, icon: 'check', onclick: () => { finish(); close(); toastTourDone(); } })),
    );
    highlightFor(s);
  };

  document.addEventListener('keydown', onKey);
  window.addEventListener('hashchange', onHash);
  window.addEventListener('scroll', onMove, true);
  window.addEventListener('resize', onMove);
  document.body.append(spot, card);
  activeTour = { close };
  draw();
  setTimeout(() => { if (!closed) card.focus?.(); }, 30);
}

function toastTourDone() {
  // Closing the tour already records that it was seen.
}

export default function overview(el, ctx) {
  const head = h('div', { class: 'head' });
  const tiles = h('div', { class: 'grid g4', dataset: { tour: 'overview-tiles' } });
  const row2 = h('div', { class: 'grid g3', style: { marginTop: '20px' } });
  const row3 = h('div', { class: 'grid g3', style: { marginTop: '20px' } });
  const disksCard = h('div', { class: 'card', style: { marginTop: '20px' }, dataset: { tour: 'overview-disks' } });
  let tourBanner = null;
  try {
    if (localStorage.getItem('vd.tour.seen') !== '1') {
      const dismiss = () => {
        try { localStorage.setItem('vd.tour.seen', '1'); } catch { /* ignore */ }
        tourBanner?.remove();
        tourBanner = null;
      };
      tourBanner = h('div', { class: 'card row wrap', style: { marginBottom: '20px', gap: '12px' } },
        h('span', { class: 'ficon dir', style: { width: '42px', height: '42px', borderRadius: '14px' } }, icon('tour', 22)),
        h('div', { class: 'grow', style: { minWidth: '200px' } },
          h('b', null, t('Baru di dashboard ini?')),
          h('div', { class: 'muted', style: { fontSize: '13px' } }, t('Ikuti tur singkat untuk mengenal fitur utama VPS Dashboard.'))),
        h('div', { class: 'row wrap', style: { gap: '8px' } },
          btn(t('Mulai tur cepat'), { kind: 'primary', sm: true, icon: 'play', onclick: () => openTour(ctx) }),
          btn(t('Nanti saja'), { sm: true, onclick: dismiss })));
    }
  } catch { /* storage blocked */ }
  el.append(head, ...(tourBanner ? [tourBanner] : []), tiles, row2, row3, disksCard);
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

    const [hA, hB] = titleParts(healthy ? t('Server kamu |aman.') : t('Ada yang |perlu dicek.'));
    clear(head,
      h('h1', { class: 'display' }, hA, h('em', null, hB)),
      h('div', { class: 'chips' },
        h('span', { class: 'chip mono' }, host.hostname || o.serverName),
        h('span', { class: 'chip' }, t('Aktif {uptime}', { uptime: duration(host.uptime || 0) })),
        h('span', { class: 'chip' }, h('span', { class: 'dot ok' }), host.os || 'Linux'),
        host.arch && h('span', { class: 'chip mono' }, host.arch),
        h('button', { class: 'chip', type: 'button', onclick: () => openTour(ctx) }, icon('tour', 15), t('Tur cepat'))));

    const [mv, mu] = bytesParts(mem.used || 0);
    clear(tiles,
      h('div', { class: 'tile lime' }, h('div', { class: 'eyebrow' }, t('CPU · Load')),
        h('div', { class: 'big' }, Math.round(o.cpu), h('small', null, '%')),
        h('div', { class: 'foot' },
          h('div', null, t('Load {load} · {cores} vCPU', { load: load.map((x) => x.toFixed(2)).join(' · '), cores })),
          cpuSpec.model && h('div', { class: 'tilesub', title: cpuSpec.model }, cpuSpec.model))),
      h('div', { class: 'tile dark' }, h('div', { class: 'eyebrow' }, t('Memori')),
        h('div', { class: 'big' }, mv, h('small', null, mu)),
        h('div', { class: 'bar' + (memPct > 90 ? ' bad' : memPct > 75 ? ' warn' : '') }, h('i', { style: { width: memPct + '%' } })),
        h('div', { class: 'foot muted' },
          h('div', null, t('dari {total} · tersedia {avail}', { total: bytes(mem.total), avail: bytes(mem.avail) })),
          h('div', { class: 'tilesub' }, t('cache {cache} · swap {used} / {total}', { cache: bytes(mem.cache), used: bytes(mem.swapUsed), total: bytes(mem.swapTotal) })))),
      h('div', { class: 'tile violet' }, h('div', { class: 'eyebrow' }, t('Disk {mount}', { mount: root ? root.mount : '' })),
        h('div', { class: 'big' }, Math.round(diskPct), h('small', null, '%')),
        h('div', { class: 'bar' }, h('i', { style: { width: diskPct + '%' } })),
        h('div', { class: 'foot' },
          root ? t('{used} dari {total} · sisa {free}', { used: bytes(root.used), total: bytes(root.total), free: bytes(root.free) }) : '–',
          root && h('div', { class: 'tilesub', title: root.dev }, `${root.fs} · ${root.dev}`))),
      h('div', { class: 'tile sky' }, h('div', { class: 'eyebrow' }, t('Jaringan')),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('down', 18)), h('span', null, rate(o.rx), h('br'), h('small', null, t('masuk')))),
        h('div', { class: 'netrow' }, h('span', { class: 'ic' }, icon('up', 18)), h('span', null, rate(o.tx), h('br'), h('small', null, t('keluar')))),
        net && h('div', { class: 'foot' },
          h('div', null, t('{rx} masuk · {tx} keluar', { rx: bytes(net.rx), tx: bytes(net.tx) })),
          h('div', { class: 'tilesub' }, net.name + (net.speed > 0 ? ' · ' + speed(net.speed) : '')))));

    const c = o.containers;
    const running = c.states.running || 0;
    const stopped = c.total - running;
    clear(row2,
      h('div', { class: 'card', dataset: { tour: 'overview-containers' } },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Container')), h('a', { class: 'btn sm', href: '#/docker' }, t('Lihat semua'))),
        c.error ? h('p', { class: 'bad' }, c.error) :
          h('div', null,
            h('div', { class: 'row', style: { margin: '6px 0 8px' } },
              h('span', { class: 'big', style: { fontSize: '52px', marginTop: 0 } }, running, h('small', null, '/' + c.total)),
              h('span', { class: 'muted' }, t('berjalan'))),
            h('p', { class: 'muted', style: { margin: '0 0 8px' } },
              stopped ? t('{n} berhenti', { n: stopped }) : t('semua berjalan'),
              c.states.paused ? ' · ' + t('{n} dijeda', { n: c.states.paused }) : '',
              c.states.restarting ? ' · ' + t('{n} restart', { n: c.states.restarting }) : ''),
            c.problems?.length
              ? h('ul', { class: 'list' }, c.problems.slice(0, 5).map((p) => h('li', null, h('span', { class: 'dot ' + (p.state === 'running' ? 'warn' : 'bad') }), h('b', { class: 'grow ellipsis' }, p.name), h('span', { class: 'muted ellipsis', style: { maxWidth: '50%' } }, p.status))))
              : h('p', { class: 'muted', style: { margin: 0 } }, h('span', { class: 'dot ok' }), ' ', t('Tidak ada container bermasalah.')))),
      h('div', { class: 'card', dataset: { tour: 'overview-history' } },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('24 jam')),
          h('div', { class: 'legend' },
            h('span', null, h('i', { style: { background: COLOR.cpu } }), 'CPU'),
            h('span', null, h('i', { style: { background: COLOR.mem } }), t('Memori')),
            h('span', null, h('i', { style: { background: COLOR.load } }), 'Load')),
          btn(t('Rincian'), { sm: true, icon: 'arrow', onclick: () => openHistory(hist, o) })),
        hist.length > 1
          ? h('div', {
            class: 'chartlink', role: 'button', tabindex: 0, title: t('Buka rincian riwayat'),
            onclick: () => openHistory(hist, o),
            onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openHistory(hist, o); } },
          }, spark(hist, cores))
          : h('p', { class: 'muted' }, t('Riwayat terkumpul tiap menit. Grafik muncul setelah beberapa menit.')),
        hist.length > 1 && h('div', { class: 'row muted', style: { fontSize: '12px', marginTop: '6px' } }, h('span', null, unixTime(hist[0].t)), h('span', { class: 'spacer' }), h('span', null, t('Sekarang')))),
      h('div', { class: 'stack', style: { gap: '20px' } },
        h('div', { class: 'tile orange', style: { minHeight: 0 } },
          can(ctx.user, 'operator') && h('a', { class: 'shortcut', href: '#/files' }, t('File'), icon('arrow', 22)),
          can(ctx.user, 'operator') && h('a', { class: 'shortcut', href: '#/db' }, t('Database'), icon('arrow', 22)),
          h('a', { class: 'shortcut', href: '#/docker' }, t('Log container'), icon('arrow', 22))),
        h('div', { class: 'card', style: { flex: 1 }, dataset: { tour: 'overview-backup' } },
          h('div', { class: 'eyebrow muted' }, t('Backup terakhir')),
          o.backup && o.backup.at
            ? h('div', null, h('div', { class: 'h2', style: { marginTop: '14px' } }, o.backup.ok ? t('Berhasil') : t('Gagal')),
              h('p', { class: 'muted', style: { margin: '6px 0 0' } }, `${o.backup.job} · ${unixTime(o.backup.at)}`, o.backup.ok ? ` · ${bytes(o.backup.size)}` : ''),
              !o.backup.ok && h('p', { class: 'bad', style: { margin: '6px 0 0' } }, o.backup.error))
            : h('div', null, h('div', { class: 'h2', style: { marginTop: '14px' } }, t('Belum ada')),
              h('p', { class: 'muted', style: { margin: '6px 0 0' } }, o.backup?.jobs ? t('Jadwal sudah dibuat, menunggu giliran.') : t('Atur jadwal di menu Backup.'))))));

    // Specs: what the machine actually is, next to what it is using.
    const platform = host.platform;
    const platformName = platform ? [platform.vendor, platform.product].filter(Boolean).join(' ') : '';
    const disks = (host.blockDevices || []).map((d) => `${d.name}${d.model ? ' ' + d.model : ''} ${bytes(d.size)}`);
    const nets = (host.nets || []).map((n) => n.name + (n.speed > 0 ? ' ' + speed(n.speed) : ''));
    clear(row3,
      h('div', { class: 'card', dataset: { tour: 'overview-specs' } },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Spesifikasi')), h('span', { class: 'muted', style: { fontSize: '12px' } }, t('dari host'))),
        h('dl', { class: 'specs' },
          platformName && specItem(t('Platform'), platformName, platform.bios),
          specItem('CPU', cpuSpec.model || '–'),
          specItem(t('Inti'), [`${cores} vCPU`, cpuSpec.physical && cpuSpec.physical !== cores && t('{n} fisik', { n: cpuSpec.physical }), cpuSpec.cacheKB && t('cache {size}', { size: bytes(cpuSpec.cacheKB * 1024) })].filter(Boolean).join(' · ')),
          specItem(t('Memori'), t('{total} RAM · swap {swap}', { total: bytes(mem.total), swap: bytes(mem.swapTotal) })),
          specItem(t('Disk'), disks.length ? disks.join(' · ') : '–'),
          specItem(t('Jaringan'), nets.length ? nets.join(' · ') : '–'),
          specItem(t('Sistem'), [host.os, host.arch].filter(Boolean).join(' · ') || '–'),
          specItem('Kernel', host.kernel || '–'),
          specItem(t('Zona waktu'), host.location || host.zone || '–'),
          specItem(t('Boot'), host.bootedAt ? unixTime(host.bootedAt) : '–'))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Proses & I/O')), h('span', { class: 'muted', style: { fontSize: '12px' } }, t('sekarang'))),
        h('div', { class: 'breakdown', title: t('Pembagian waktu CPU') },
          [[t('User'), br.user, 'var(--accent)'], [t('System'), br.sys, 'var(--violet)'], [t('I/O wait'), br.iowait, 'var(--orange)'], [t('Steal'), br.steal, 'var(--warn)'], [t('Idle'), br.idle, 'var(--line)']]
            .map(([label, v, color]) => h('i', { style: { width: Math.max(0, Math.min(100, v || 0)) + '%', background: color }, title: `${label}: ${pct(v || 0)}` }))),
        h('div', { class: 'legend', style: { margin: '8px 0 14px', flexWrap: 'wrap', gap: '10px' } },
          [[t('User'), br.user, 'var(--accent)'], [t('System'), br.sys, 'var(--violet)'], [t('I/O wait'), br.iowait, 'var(--orange)'], [t('Steal'), br.steal, 'var(--warn)'], [t('Idle'), br.idle, 'var(--line)']]
            .map(([label, v, color]) => h('span', null, h('i', { style: { background: color } }), `${label} ${pct(v || 0)}`))),
        h('dl', { class: 'specs' },
          specItem(t('Proses'), t('{running} berjalan · {threads} thread · {blocked} blocked', { running: procs.running ?? '–', threads: procs.threads ?? '–', blocked: procs.blocked ?? 0 })),
          specItem(t('Sejak boot'), t('{forks} fork · {ctx} ctx switch', { forks: compact(procs.forks), ctx: compact(procs.contextSwitches) })),
          specItem(t('Disk I/O'), t('baca {r} · tulis {w}', { r: rate(io.read || 0), w: rate(io.write || 0) })),
          specItem(t('Jaringan'), t('masuk {rx} · keluar {tx}', { rx: rate(o.rx), tx: rate(o.tx) })),
          specItem(t('Memori cache'), bytes(mem.cache)),
          specItem(t('Swap terpakai'), `${bytes(mem.swapUsed)} / ${bytes(mem.swapTotal)}`))),
      h('div', { class: 'card' },
        h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Konsumsi teratas')), h('a', { class: 'btn sm', href: '#/docker' }, 'Docker')),
        c.top?.length
          ? h('ul', { class: 'list' }, c.top.map((t) => h('li', null,
            h('a', { class: 'grow ellipsis', href: '#/docker', title: t.name }, t.name),
            h('span', { class: 'mono muted', style: { fontSize: '12px' } }, pct(t.cpu)),
            h('span', { class: 'mono', style: { fontSize: '12px', textAlign: 'right' } },
              bytes(t.mem), t.memLimit ? h('span', { class: 'faint' }, ' / ' + bytes(t.memLimit)) : null))))
          : h('p', { class: 'muted', style: { margin: 0 } }, t('Menunggu sampel resource dari Docker. Angka muncul beberapa detik setelah dashboard membaca container.'))));

    const totalUsed = (o.disks || []).reduce((s, d) => s + d.used, 0);
    const totalFree = (o.disks || []).reduce((s, d) => s + d.free, 0);
    clear(disksCard,
      h('div', { class: 'cardhead' }, h('h2', { class: 'grow' }, t('Penyimpanan')),
        h('span', { class: 'muted' }, t('{n} filesystem · {used} terpakai · {free} sisa', { n: (o.disks || []).length, used: bytes(totalUsed), free: bytes(totalFree) }))),
      h('div', { class: 'tablewrap' }, h('table', { class: 't' },
        h('thead', null, h('tr', null, h('th', null, t('Mount')), h('th', { class: 'hide-sm' }, t('Perangkat')), h('th', null, t('Pemakaian')), h('th', { class: 'num' }, t('Terpakai')), h('th', { class: 'num' }, t('Sisa')), h('th', { class: 'num' }, t('Total')))),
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
