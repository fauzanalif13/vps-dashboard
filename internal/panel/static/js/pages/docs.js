import { h, icon } from '../ui.js';
import { t, titleParts } from '../i18n.js';

// Dokumentasi: daftar isi di kiri, bagian yang bisa dibuka-tutup di kanan.
// Sengaja singkat: setiap bagian hanya berisi langkah dan hal penting.

const code = (x) => h('code', null, x);
const pre = (x) => h('pre', null, x);
const p = (...k) => h('p', null, ...k);
const ul = (...k) => h('ul', null, ...k);
const li = (...k) => h('li', null, ...k);

const table = (heads, rows) => h('table', null,
  h('thead', null, h('tr', null, heads.map((x) => h('th', null, x)))),
  h('tbody', null, rows.map((r) => h('tr', null, r.map((x) => h('td', null, x))))));

const buildSections = () => [
  {
    key: 'mulai', title: t('Mulai & peran'), icon: 'user',
    body: [
      p(t('Buka '), code('http://nama-vps:24817'), t(' dari perangkat yang terhubung ke Tailscale. Tidak ada port yang terbuka ke internet.')),
      p(t('Baru pertama kali? Di halaman '), h('b', null, t('Ringkasan')), t(' ada tombol '), h('b', null, t('Tur cepat')), t(' yang menjelaskan fitur utama dalam beberapa langkah singkat.')),
      p(t('Admin pertama dibuat dengan token setup yang tercetak di '), code('docker logs vpsdash_panel'), t(' (atau file '), code('setup-token'), t(' di volume panel). Setelah itu tambah pengguna di '), h('b', null, t('Pengaturan → Pengguna')), '.'),
      table([t('Peran'), t('Bisa')], [
        [t('Viewer'), t('Melihat Ringkasan, Notifikasi (ringkasan & kegiatan), Docker, AI Router, Dokumentasi.')],
        [t('Operator'), t('File, Cleaning, Database, Backup, switch router, lihat pemakaian AI.')],
        [t('Admin'), t('Terminal, Aktivitas, Pulihkan backup, kelola pengguna, ubah model Claude Code, pengaturan panel, konfigurasi Notifikasi & Bot WhatsApp.')],
      ]),
      p(t('Aktifkan 2FA dan cabut sesi lama di '), h('b', null, t('Pengaturan → Akun')), '.'),
    ],
  },
  {
    key: 'notif', title: t('Notifikasi & WhatsApp'), icon: 'bell',
    body: [
      p(t('Menu '), h('b', null, t('Notifikasi')), t(' (di bawah Ringkasan) mencatat kegiatan yang berjalan di VPS dan mengirimkannya ke WhatsApp lewat gateway '), code('wa-go'), t('. Tab-tabnya:')),
      ul(
        li(h('b', null, t('Ringkasan')), t(': status WhatsApp, jumlah kategori/penerima, pengiriman hari ini, sesi terminal & Claude Code yang berjalan, progres backup, serta catatan kegiatan terbaru.')),
        li(h('b', null, t('Kegiatan')), t(': log lengkap semua kejadian (container, backup, progres, peringatan disk/memori, terminal, Claude Code) dengan filter kategori/status dan detail pengiriman.')),
        li(h('b', null, t('WhatsApp')), t(': status sesi wa-go, pindai QR atau kode pairing untuk menautkan nomor bot, mulai ulang sesi, putuskan nomor, dan kirim pesan uji.')),
        li(h('b', null, t('Penerima')), t(': nomor pribadi atau grup tujuan, aktif/nonaktif, dan kategori yang diterima (kosongkan semua = semua kategori).')),
        li(h('b', null, t('Kategori & Template')), t(': kategori bawaan bisa diaktifkan/dinonaktifkan dan templatenya diubah dengan pratinjau langsung; kategori kustom bisa ditambah/dihapus.')),
        li(h('b', null, t('Bot')), t(': asisten WhatsApp yang menjawab chat pribadi dari nomor di daftar izin. Perintah: status, monitoring, docker [nama], backup, terminal, claude/ringkasan claude, notifikasi, menu.')),
        li(h('b', null, t('Interaksi terminal via WA & AI Assistant')), t(': semua pesan berawalan '), code('!'), t(' hanya berlaku lewat WhatsApp dan dijalankan pada terminal yang sudah ada; daftar perintah lengkapnya ada di bagian '), h('b', null, t('Terminal lewat WhatsApp')), t('.')),
        li(h('b', null, t('Pengaturan')), t(': saklar utama, zona waktu pesan, jam tenang (pesan ditunda lalu dikirim setelah jam tenang selesai), batas peringatan disk/memori, dan interval ulang peringatan.')),
      ),
      p(t('Gatewainya adalah layanan '), code('wa-go'), t(' (API bergaya WAHA) di '), code('docker-compose.yml'), t(' + '), code('deploy/notify/docker-compose.notify.yml'), t('. Panel memanggilnya memakai '), code('VD_WA_URL'), t(' dan '), code('VD_WA_KEY'), t('; API key tidak pernah dikirim ke browser. Sesi WhatsApp tersimpan di volume '), code('vpsdash_wa-data'), t(' — jangan hapus volume itu agar tidak perlu login ulang.')),
      pre('VD_WA_URL=http://wa-go:3000\nVD_WA_KEY=<api key wa-go>\nVD_WA_WEBHOOK_SECRET=<rahasia HMAC webhook>\nVD_BOT_ALLOW=62812xxxx,62813xxxx\nCOMPOSE_FILE=docker-compose.yml:deploy/router/docker-compose.router.yml:deploy/notify/docker-compose.notify.yml'),
      p(t('Webhook pesan masuk wa-go diarahkan ke panel di '), code('http://panel:8080/api/wa/inbound'), t(' dengan tanda tangan HMAC-SHA512; pastikan nama host '), code('panel'), t(' diterima di '), code('VD_HOSTS'), t('. Bot hanya membalas nomor yang ada di daftar izin.')),
      p(t('Progres terminal & Claude Code dipantau oleh layanan systemd user '), code('vpsdash-hostwatch'), t(' (socket di folder vpsdash-term, terpisah dari layanan terminal sehingga tidak memutus sesi Anda). Hook Claude Code (Stop/Notification) dipasang ke '), code('~/.claude/settings.json'), t(' oleh skrip '), code('deploy/notify/install.sh'), t('; ringkasan Claude Code dikirim sebagai notifikasi WhatsApp saat Claude selesai menjawab.')),
      p(t('Template pesan memakai isian '), code('{server}'), t(', '), code('{waktu}'), t(', '), code('{judul}'), t(', '), code('{detail}'), t(', dan isian khusus per kategori yang ditampilkan sebagai tombol di editor. Baris yang semua isiannya kosong otomatis dihilangkan.')),
      p(t('Pengingat: Telegram/WhatsApp bukan jalur resmi untuk data rahasia. Gunakan hanya untuk pemantauan operasional.')),
    ],
  },
  {
    key: 'waterm', title: t('Terminal lewat WhatsApp'), icon: 'terminal',
    body: [
      p(t('Kirim perintah terminal dari chat WhatsApp dengan awalan '), code('!'), t('. Aturan ini hanya berlaku di WhatsApp; semua pesan '), code('!'), t(' dijalankan pada sesi terminal VPS yang sudah ada dan memakai mesin yang sama dengan AI Assistant. Isi pesan selalu dibungkus tanda kutip ganda.')),
      table([t('Perintah'), t('Fungsi')], [
        [code('!all'), t('Lihat semua sesi terminal beserta nomor, status (⏳ berjalan / ✅ selesai), dan progres atau hasil terakhirnya.')],
        [code('!s 2'), t('Pilih sesi nomor 2 sebagai terminal aktif (untuk melanjutkan sesi lama).')],
        [code('!s 2 "pesan"'), t('Pilih sesi nomor 2 lalu langsung kirim pesan ke sesi itu.')],
        [code('!"pesan"'), t('Kirim pesan ke terminal aktif yang sudah dipilih.')],
        [code('!c "pesan"'), t('Buat sesi Claude Code baru, pilih, lalu langsung jalankan pesan.')],
        [code('!b "perintah"'), t('Buat sesi bash baru, pilih, lalu langsung jalankan perintah.')],
        [code('!c'), t('Buat sesi Claude Code baru tanpa pesan.')],
        [code('!b'), t('Buat sesi bash baru tanpa pesan.')],
        [code('!close 2'), t('Tutup/hentikan sesi terminal nomor 2.')],
      ]),
      p(h('b', null, t('Melanjutkan sesi lama: ')), code('!all'), t(' → '), code('!s 2'), t(' → '), code('!"lanjutkan pekerjaan tadi"'), t(' (atau singkat: '), code('!s 2 "lanjutkan pekerjaan tadi"'), t(').')),
      p(h('b', null, t('Sesi baru langsung jalan: ')), code('!c "kerjakan proyek ini"'), t(' untuk Claude Code, atau '), code('!b "ls -la"'), t(' untuk bash.')),
      p(t('Balasan '), code('!all'), t(' menampilkan tiap sesi dengan status ringkas: '), h('b', null, t('⏳ Sedang berjalan')), t(' beserta progres terakhir, atau '), h('b', null, t('✅ Selesai')), t(' beserta hasil terakhir untuk Claude Code. Tanda 🎯 menandai sesi yang sedang dipilih.')),
      p(t('Jika belum ada sesi terminal terbuka, balasannya "Belum ada sesi terminal terbuka". Bot membalas dengan template konfirmasi yang bisa diubah di tab Bot → Konfirmasi pesan diteruskan ke terminal.')),
    ],
  },
  {
    key: 'terminal', title: t('Terminal'), icon: 'terminal',
    body: [
      p(t('Shell asli di VPS sebagai user login Anda. Sesi tetap berjalan walau halaman ditutup; buka lagi untuk melanjutkan.')),
      ul(
        li(h('b', null, t('Tab')), ': ', h('b', null, t('Shell')), t(' atau '), h('b', null, t('Claude Code')), t('. Tarik untuk mengurutkan, klik tengah untuk menutup.')),
        li(h('b', null, t('Ikon kisi')), t(': pindahkan tab ke samping (vertikal) atau kembali ke atas.')),
        li(h('b', null, t('Ikon keyboard')), t(': tampilkan/sembunyikan baris tombol Esc, Ctrl, panah. Di desktop baris ini disembunyikan otomatis.')),
        li(h('b', null, t('Layar penuh')), t(': perbesar terminal.')),
        li(t('Upload: tarik gambar/file ke terminal atau tempel dari clipboard. Salin/tempel bisa lewat tombol atau Cmd/Ctrl+C/V.')),
      ),
      p(t('Terminal berjalan dengan hak user login, bukan sandbox. Periksa perintah yang ditempel dari sumber tidak dikenal.')),
    ],
  },
  {
    key: 'model', title: t('Pilih model di Terminal'), icon: 'layers',
    body: [
      p(t('Di toolbar atas terminal ada dua tombol: '), h('b', null, t('Provider')), t(' dan '), h('b', null, t('Model')), t('. Memilih model langsung menyimpan pilihan dan membuka tab Claude Code baru dengan model itu.')),
      ul(
        li(t('Klik Provider → pilih Claude, DeepSeek, Gemini, atau Otomatis. Hanya provider yang punya API key yang muncul.')),
        li(t('Klik Model → pilih model provider itu. Ada petunjuk “terakhir OK / HTTP …” dari request terakhir.')),
        li(t('Tombol reload di kiri Provider memuat ulang daftar dari OmniRoute tanpa reload halaman.')),
        li(t('Memilih model otomatis disimpan sebagai default sesi Claude Code baru, ditandai notifikasi kecil. Tidak ada tombol Simpan terpisah.')),
        li(t('Memilih model langsung membuka tab baru ('), code('claude --model'), t('). Untuk menambah tab lagi, pakai tombol '), h('b', null, t('+ Claude Code')), t(' di baris tab.')),
        li(h('b', null, t('Default')), t(' mengikuti setelan global. '), h('b', null, t('Otomatis')), t(' membiarkan router memilih/beralih sendiri.')),
        li(t('Sesi yang sedang berjalan tidak berubah (proses Claude tidak bisa ganti model dari luar). Cara pasti: buka tab baru lewat '), h('b', null, t('+ Claude Code')), t('. Di dalam Claude Code, '), code('/model'), t(' kadang juga bisa dipakai.')),
        li(t('Badge di toolbar = model yang diminta tab aktif. Statusline di bawah = model yang benar-benar dipakai router.')),
      ),
      p(t('Kalau tombol Model kosong atau error, cek halaman AI Router: router harus aktif dan key di '), code('~/.claude/settings.json'), t(' harus cocok.')),
    ],
  },
  {
    key: 'airouter', title: t('AI Router & pemakaian'), icon: 'network',
    body: [
      p(t('OmniRoute berjalan di '), code(':20128'), t(' dan hanya terbuka lewat Tailscale. API Key AI native (tanpa router) diatur langsung di kartu '), h('b', null, t('API Key AI')), t(' halaman ini; tombol '), h('b', null, t('Nonaktifkan OmniRoute')), t(' mematikan router saat tidak dipakai.')),
      ul(
        li(h('b', null, t('Model Claude Code (global)')), t(': tombol Provider/Model + '), h('b', null, t('Simpan model')), t(' (admin). Berlaku untuk sesi baru.')),
        li(h('b', null, t('Pemakaian AI')), t(': 24 jam / 7 hari / 30 hari — permintaan, token masuk/keluar/cache, rata-rata durasi, terakhir dipakai.')),
        li(t('Hanya provider yang sudah diisi API key di OmniRoute yang muncul. Menambah provider/model tetap di OmniRoute.')),
        li(t('Petunjuk status (mis. HTTP 429/404) berasal dari provider. Kalau Claude kuota habis atau Gemini bermasalah, pakai '), h('b', null, t('Otomatis')), t(' atau provider lain.')),
      ),
      p(t('Statusline Claude Code (baris bawah) dan badge model di terminal selalu menampilkan model yang benar-benar dipakai router.')),
    ],
  },
  {
    key: 'files', title: t('File, Cleaning & Backup'), icon: 'folder',
    body: [
      ul(
        li(h('b', null, t('File')), t(': folder Home (diatur di Pengaturan), Docker volumes, dan Sertifikat. Dua yang terakhir hanya-baca.')),
        li(t('Operasi: buat, upload, unduh, ganti nama, salin, hapus, chmod, kompres/ekstrak, cari. Editor hingga 2 MB.')),
        li(h('b', null, t('Cleaning')), t(': Docker (image/cache/container berhenti), cache apt/npm, trash, file sementara, log. Tidak ada yang dihapus tanpa konfirmasi.')),
        li(h('b', null, t('Backup')), t(': jadwal harian/mingguan atau manual, untuk Postgres, folder, atau semua data sekaligus (semua database + semua folder dalam satu .tar.gz). Tombol Backup sekarang menjalankan backup manual, menampilkan progres (bisa dijeda/dilanjutkan), lalu otomatis mengunduh ke perangkat tanpa disimpan di VPS. Backup terjadwal disimpan di folder backup.')),
        li(h('b', null, t('Pulihkan')), t(': menu khusus admin untuk memulihkan file backup dari VPS ini: database .sql.gz, folder .tar.gz, atau arsip lengkap. Bisa juga upload file backup dari perangkat. Setiap backup ditandatangani HMAC dengan kunci VPS ini; file tanpa tanda tangan sah ditolak. Database dipulihkan lewat database sementara; file dengan nama sama ditimpa.')),
      ),
      p(t('Uji dulu pemulihan di database/folder percobaan. Hentikan container yang memakai Docker volume sebelum memulihkan volume.')),
    ],
  },
  {
    key: 'db', title: t('Database & Docker'), icon: 'db',
    body: [
      ul(
        li(h('b', null, t('Database')), t(': daftar Postgres di Docker, lihat tabel, jalankan SQL. Read-only secara default; batas 30 detik dan 1000 baris. Tombol dump menghasilkan '), code('.sql.gz'), '.'),
        li(h('b', null, t('Docker')), t(': start/stop/restart/pause, log, inspect, hapus image, bersihkan build cache.')),
      ),
      p(t('Jangan hentikan container dashboard (panel/agent/sync) dari halaman Docker kecuali sedang memperbaikinya.')),
    ],
  },
  {
    key: 'settings', title: t('Pengaturan & keamanan'), icon: 'settings',
    body: [
      ul(
        li(h('b', null, t('Akun')), t(': kata sandi, tema, 2FA, daftar dan cabut sesi login.')),
        li(h('b', null, t('Pengguna')), t(': tambah pengguna, ubah peran, reset sandi (admin).')),
        li(h('b', null, t('Panel')), t(': nama server dan host yang diterima.')),
      ),
      p(t('Gunakan peran paling kecil: viewer untuk melihat, operator untuk mengelola, admin hanya untuk pemilik/tepercaya. Jangan meneruskan port 24817/20128 ke internet.')),
    ],
  },
  {
    key: 'sync', title: t('Sync & deploy'), icon: 'refresh',
    body: [
      p(t('Folder dashboard disinkronkan otomatis dengan GitHub oleh '), code('vpsdash_sync'), t(': perubahan lokal di-commit/push, perubahan GitHub di-rebase, dan dashboard dibangun ulang bila kodenya berubah. Build/test gagal = versi lama tetap jalan.')),
      p(t('Pantau dengan '), code('docker logs -f vpsdash_sync'), t('. Layanan terminal ('), code('vpsdash-term'), t(') tidak ikut diperbarui oleh sync; jalankan '), code('deploy/term/install.sh'), t(' setelah mengubah kode terminal — ini mengakhiri sesi terminal yang terbuka.')),
    ],
  },
  {
    key: 'trouble', title: t('Troubleshooting'), icon: 'info',
    body: [
      table([t('Gejala'), t('Cek')], [
        [t('Dashboard tidak terbuka'), t('Tailscale aktif; docker ps (vpsdash_forward, vpsdash_panel); port 24817.')],
        [t('Terminal: layanan belum berjalan'), t('systemctl --user status vpsdash-term; pasang ulang deploy/term/install.sh (sesi berakhir).')],
        [t('Daftar model kosong/error'), t('Router aktif; panel di network ai-router_default; key di ~/.claude/settings.json cocok.')],
        [t('Model error 429/404/5xx'), t('Batas/kuota provider atau model usang. Pakai Otomatis atau provider lain; cek petunjuk status di pemilih.')],
        [t('Pemakaian AI kosong'), t('Belum ada request pada rentang itu, atau OmniRoute sedang mati.')],
        [t('Build dashboard gagal'), t('docker logs vpsdash_sync; jalankan go test ./... dan docker compose build.')],
        [t('WhatsApp belum tersambung'), t('docker ps (wa-go), docker logs wa-go; buka Notifikasi → WhatsApp lalu sambungkan ulang / pindai QR terbaru.')],
        [t('Bot tidak membalas'), t('Nomor Anda harus ada di Notifikasi → Bot → Nomor yang diizinkan; pastikan sesi WA tersambung dan webhook aktif.')],
        [t('Hostwatch tidak aktif'), t('systemctl --user status vpsdash-hostwatch; jalankan deploy/notify/install.sh (tidak memutus terminal).')],
      ]),
      pre('docker ps\ndocker logs --tail 100 vpsdash_panel\ndocker logs --tail 100 vpsdash_sync\nsystemctl --user status vpsdash-term\ncd ~/ai-router && docker compose up -d'),
    ],
  },
];

export default function docs(el) {
  const quick = (n, title, text) => h('div', { class: 'card flat', style: { margin: 0 } },
    h('div', { class: 'badge accent', style: { marginBottom: '8px' } }, n),
    h('b', null, title), p(text));

  const [da, db] = titleParts(t('Dokumen|tasi.'));
  const nav = h('nav', { class: 'docnav', 'aria-label': t('Daftar isi') });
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

  const SECTIONS = buildSections();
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
      h('h1', { class: 'display md' }, da, h('em', null, db)),
      h('div', { class: 'chips' }, h('span', { class: 'chip' }, icon('file', 15), t('Panduan singkat')))),
    h('p', { class: 'sub' }, t('Klik bagian untuk membuka. Alur yang paling sering dipakai ada di tiga kartu bawah ini.')),
    h('div', { class: 'docquick' },
      quick('1', t('Claude dengan model tertentu'), t('Terminal → Provider → Model → Claude Code.')),
      quick('2', t('Ganti model semua sesi baru'), t('AI Router atau Terminal → pilih model (Terminal menyimpan otomatis).')),
      quick('3', t('Lihat pemakaian'), t('AI Router → Pemakaian AI → pilih 24 jam / 7 / 30 hari.'))),
    h('div', { class: 'docwrap', dataset: { tour: 'docs-wrap' } }, nav, main));
}
