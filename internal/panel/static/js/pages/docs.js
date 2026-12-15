import { h, icon } from '../ui.js';

// Dokumentasi: daftar isi di kiri, bagian yang bisa dibuka-tutup di kanan.
// Sengaja singkat: setiap bagian hanya berisi langkah dan hal penting.

const code = (t) => h('code', null, t);
const pre = (t) => h('pre', null, t);
const p = (...k) => h('p', null, ...k);
const ul = (...k) => h('ul', null, ...k);
const li = (...k) => h('li', null, ...k);

const table = (heads, rows) => h('table', null,
  h('thead', null, h('tr', null, heads.map((x) => h('th', null, x)))),
  h('tbody', null, rows.map((r) => h('tr', null, r.map((x) => h('td', null, x))))));

const SECTIONS = [
  {
    key: 'mulai', title: 'Mulai & peran', icon: 'user',
    body: [
      p('Buka ', code('http://nama-vps:24817'), ' dari perangkat yang terhubung ke Tailscale. Tidak ada port yang terbuka ke internet.'),
      p('Admin pertama dibuat dengan token setup yang tercetak di ', code('docker logs vpsdash_panel'), ' (atau file ', code('setup-token'), ' di volume panel). Setelah itu tambah pengguna di ', h('b', null, 'Pengaturan → Pengguna'), '.'),
      table(['Peran', 'Bisa'], [
        ['Viewer', 'Melihat Ringkasan, Docker, AI Router, Dokumentasi.'],
        ['Operator', 'File, Cleaning, Database, Backup, switch router, lihat pemakaian AI.'],
        ['Admin', 'Terminal, Aktivitas, kelola pengguna, ubah model Claude Code, pengaturan panel.'],
      ]),
      p('Aktifkan 2FA dan cabut sesi lama di ', h('b', null, 'Pengaturan → Akun'), '.'),
    ],
  },
  {
    key: 'terminal', title: 'Terminal', icon: 'terminal',
    body: [
      p('Shell asli di VPS sebagai user login Anda. Sesi tetap berjalan walau halaman ditutup; buka lagi untuk melanjutkan.'),
      ul(
        li(h('b', null, 'Tab'), ': ', h('b', null, 'Shell'), ' atau ', h('b', null, 'Claude Code'), '. Tarik untuk mengurutkan, klik tengah untuk menutup.'),
        li(h('b', null, 'Ikon kisi'), ': pindahkan tab ke samping (vertikal) atau kembali ke atas.'),
        li(h('b', null, 'Ikon keyboard'), ': tampilkan/sembunyikan baris tombol Esc, Ctrl, panah. Di desktop baris ini disembunyikan otomatis.'),
        li(h('b', null, 'Layar penuh'), ': perbesar terminal.'),
        li('Upload: tarik gambar/file ke terminal atau tempel dari clipboard. Salin/tempel bisa lewat tombol atau Cmd/Ctrl+C/V.'),
      ),
      p('Terminal berjalan dengan hak user login, bukan sandbox. Periksa perintah yang ditempel dari sumber tidak dikenal.'),
    ],
  },
  {
    key: 'model', title: 'Pilih model di Terminal', icon: 'layers',
    body: [
      p('Di toolbar atas terminal ada dua tombol: ', h('b', null, 'Provider'), ' dan ', h('b', null, 'Model'), '. Memilih model langsung menyimpan pilihan dan membuka tab Claude Code baru dengan model itu.'),
      ul(
        li('Klik Provider → pilih Claude, DeepSeek, Gemini, atau Otomatis. Hanya provider yang punya API key yang muncul.'),
        li('Klik Model → pilih model provider itu. Ada petunjuk “terakhir OK / HTTP …” dari request terakhir.'),
        li('Tombol reload di kiri Provider memuat ulang daftar dari OmniRoute tanpa reload halaman.'),
        li('Memilih model otomatis disimpan sebagai default sesi Claude Code baru, ditandai notifikasi kecil. Tidak ada tombol Simpan terpisah.'),
        li('Memilih model langsung membuka tab baru (', code('claude --model'), '). Untuk menambah tab lagi, pakai tombol ', h('b', null, '+ Claude Code'), ' di baris tab.'),
        li(h('b', null, 'Default'), ' mengikuti setelan global. ', h('b', null, 'Otomatis'), ' membiarkan router memilih/beralih sendiri.'),
        li('Sesi yang sedang berjalan tidak berubah (proses Claude tidak bisa ganti model dari luar). Cara pasti: buka tab baru lewat ', h('b', null, '+ Claude Code'), '. Di dalam Claude Code, ', code('/model'), ' kadang juga bisa dipakai.'),
        li('Badge di toolbar = model yang diminta tab aktif. Statusline di bawah = model yang benar-benar dipakai router.'),
      ),
      p('Kalau tombol Model kosong atau error, cek halaman AI Router: router harus aktif dan key di ', code('~/.claude/settings.json'), ' harus cocok.'),
    ],
  },
  {
    key: 'airouter', title: 'AI Router & pemakaian', icon: 'network',
    body: [
      p('OmniRoute berjalan di ', code(':20128'), ' dan hanya terbuka lewat Tailscale. API Key AI native (tanpa router) diatur langsung di kartu ', h('b', null, 'API Key AI'), ' halaman ini; tombol ', h('b', null, 'Nonaktifkan OmniRoute'), ' mematikan router saat tidak dipakai.'),
      ul(
        li(h('b', null, 'Model Claude Code (global)'), ': tombol Provider/Model + ', h('b', null, 'Simpan model'), ' (admin). Berlaku untuk sesi baru.'),
        li(h('b', null, 'Pemakaian AI'), ': 24 jam / 7 hari / 30 hari — permintaan, token masuk/keluar/cache, rata-rata durasi, terakhir dipakai.'),
        li('Hanya provider yang sudah diisi API key di OmniRoute yang muncul. Menambah provider/model tetap di OmniRoute.'),
        li('Petunjuk status (mis. HTTP 429/404) berasal dari provider. Kalau Claude kuota habis atau Gemini bermasalah, pakai ', h('b', null, 'Otomatis'), ' atau provider lain.'),
      ),
      p('Statusline Claude Code (baris bawah) dan badge model di terminal selalu menampilkan model yang benar-benar dipakai router.'),
    ],
  },
  {
    key: 'files', title: 'File, Cleaning & Backup', icon: 'folder',
    body: [
      ul(
        li(h('b', null, 'File'), ': folder Home (diatur di Pengaturan), Docker volumes, dan Sertifikat. Dua yang terakhir hanya-baca.'),
        li('Operasi: buat, upload, unduh, ganti nama, salin, hapus, chmod, kompres/ekstrak, cari. Editor hingga 2 MB.'),
        li(h('b', null, 'Cleaning'), ': Docker (image/cache/container berhenti), cache apt/npm, trash, file sementara, log. Tidak ada yang dihapus tanpa konfirmasi.'),
        li(h('b', null, 'Backup'), ': jadwal harian/mingguan atau manual, untuk Postgres atau folder (tar.gz). Hasil bisa diunduh.'),
      ),
      p('Untuk restore: unduh file backup, lalu pulihkan saat sepi. Uji dulu di database/folder percobaan.'),
    ],
  },
  {
    key: 'db', title: 'Database & Docker', icon: 'db',
    body: [
      ul(
        li(h('b', null, 'Database'), ': daftar Postgres di Docker, lihat tabel, jalankan SQL. Read-only secara default; batas 30 detik dan 1000 baris. Tombol dump menghasilkan ', code('.sql.gz'), '.'),
        li(h('b', null, 'Docker'), ': start/stop/restart/pause, log, inspect, hapus image, bersihkan build cache.'),
      ),
      p('Jangan hentikan container dashboard (panel/agent/sync) dari halaman Docker kecuali sedang memperbaikinya.'),
    ],
  },
  {
    key: 'settings', title: 'Pengaturan & keamanan', icon: 'settings',
    body: [
      ul(
        li(h('b', null, 'Akun'), ': kata sandi, tema, 2FA, daftar dan cabut sesi login.'),
        li(h('b', null, 'Pengguna'), ': tambah pengguna, ubah peran, reset sandi (admin).'),
        li(h('b', null, 'Panel'), ': nama server dan host yang diterima.'),
      ),
      p('Gunakan peran paling kecil: viewer untuk melihat, operator untuk mengelola, admin hanya untuk pemilik/tepercaya. Jangan meneruskan port 24817/20128 ke internet.'),
    ],
  },
  {
    key: 'sync', title: 'Sync & deploy', icon: 'refresh',
    body: [
      p('Folder dashboard disinkronkan otomatis dengan GitHub oleh ', code('vpsdash_sync'), ': perubahan lokal di-commit/push, perubahan GitHub di-rebase, dan dashboard dibangun ulang bila kodenya berubah. Build/test gagal = versi lama tetap jalan.'),
      p('Pantau dengan ', code('docker logs -f vpsdash_sync'), '. Layanan terminal (', code('vpsdash-term'), ') tidak ikut diperbarui oleh sync; jalankan ', code('deploy/term/install.sh'), ' setelah mengubah kode terminal — ini mengakhiri sesi terminal yang terbuka.'),
    ],
  },
  {
    key: 'trouble', title: 'Troubleshooting', icon: 'info',
    body: [
      table(['Gejala', 'Cek'], [
        ['Dashboard tidak terbuka', 'Tailscale aktif; docker ps (vpsdash_forward, vpsdash_panel); port 24817.'],
        ['Terminal: layanan belum berjalan', 'systemctl --user status vpsdash-term; pasang ulang deploy/term/install.sh (sesi berakhir).'],
        ['Daftar model kosong/error', 'Router aktif; panel di network ai-router_default; key di ~/.claude/settings.json cocok.'],
        ['Model error 429/404/5xx', 'Batas/kuota provider atau model usang. Pakai Otomatis atau provider lain; cek petunjuk status di pemilih.'],
        ['Pemakaian AI kosong', 'Belum ada request pada rentang itu, atau OmniRoute sedang mati.'],
        ['Build dashboard gagal', 'docker logs vpsdash_sync; jalankan go test ./... dan docker compose build.'],
      ]),
      pre('docker ps\ndocker logs --tail 100 vpsdash_panel\ndocker logs --tail 100 vpsdash_sync\nsystemctl --user status vpsdash-term\ncd ~/vps-system/ai-router && docker compose up -d'),
    ],
  },
];

export default function docs(el) {
  const quick = (n, title, text) => h('div', { class: 'card flat', style: { margin: 0 } },
    h('div', { class: 'badge accent', style: { marginBottom: '8px' } }, n),
    h('b', null, title), p(text));

  const nav = h('nav', { class: 'docnav', 'aria-label': 'Daftar isi' });
  const main = h('div', { class: 'docmain' });
  const navBtns = new Map();

  const setActive = (key) => {
    for (const [k, b] of navBtns) b.classList.toggle('on', k === key);
  };
  const openSection = (key) => {
    const d = document.getElementById('doc-' + key);
    if (!d) return;
    for (const x of main.querySelectorAll('.docsec')) if (x !== d) x.open = false;
    d.open = true;
    setActive(key);
    d.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  for (const [i, s] of SECTIONS.entries()) {
    const b = h('button', { class: 'docnavbtn', type: 'button', onclick: () => openSection(s.key) }, s.title);
    navBtns.set(s.key, b);
    nav.append(b);
    main.append(h('details', { class: 'docsec', id: 'doc-' + s.key, open: i === 0,
      ontoggle: (e) => { if (e.target.open) setActive(s.key); } },
      h('summary', null, icon(s.icon, 18), h('h2', { class: 'grow' }, s.title), h('span', { class: 'docchev' }, icon('down', 16))),
      h('div', { class: 'docbody' }, s.body)));
  }
  setActive(SECTIONS[0].key);

  el.append(
    h('div', { class: 'head' },
      h('h1', { class: 'display md' }, 'Dokumen', h('em', null, 'tasi.')),
      h('div', { class: 'chips' }, h('span', { class: 'chip' }, icon('file', 15), 'Panduan singkat'))),
    h('p', { class: 'sub' }, 'Klik bagian untuk membuka. Alur yang paling sering dipakai ada di tiga kartu bawah ini.'),
    h('div', { class: 'docquick' },
      quick('1', 'Claude dengan model tertentu', 'Terminal → Provider → Model → Claude Code.'),
      quick('2', 'Ganti model semua sesi baru', 'AI Router atau Terminal → pilih model (Terminal menyimpan otomatis).'),
      quick('3', 'Lihat pemakaian', 'AI Router → Pemakaian AI → pilih 24 jam / 7 / 30 hari.')),
    h('div', { class: 'docwrap' }, nav, main));
}
