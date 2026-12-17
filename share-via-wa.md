# VPS Dashboard — kelola VPS dari browser & chat WhatsApp

Repo: https://github.com/fauzanalif13/vps-dashboard
Lisensi: MIT · Go + Docker Compose · install lewat npm (`vpsdash`)

VPS Dashboard adalah panel mandiri untuk mengelola VPS pribadi: **file, Docker, database Postgres, backup & restore, terminal, Claude Code, monitoring, dan notifikasi WhatsApp** — semuanya dari satu halaman web, tanpa framework berat, dan sengaja **tidak membuka port ke internet publik** (hanya lewat SSH tunnel atau Tailscale).

---

## ⭐ Fitur utama

### 📱 Remote work melalui chat WhatsApp
Bot asisten WA jadi remote control VPS Anda:
- **Notifikasi otomatis** ke WA: container mati/berhenti, backup selesai, progres backup, alert disk/memori penuh, sesi terminal, dan **ringkasan jawaban Claude Code** setelah selesai bekerja (hook Stop/Notification).
- **Perintah bot**: `status`, `monitoring`, `docker [nama]`, `backup`, `terminal`, `claude`, `notifikasi`, `menu`.
- **Forward pesan ke terminal / Claude Code** langsung dari chat (sinkron dengan AI Assistant; isi pesan selalu dalam tanda kutip ganda):
  - `!all` → lihat semua sesi terminal beserta nomornya
  - `!s 2` → pilih sesi nomor 2 sebagai terminal aktif (melanjutkan sesi lama)
  - `!s 2 "pesan"` → pilih sesi nomor 2 lalu langsung kirim pesan
  - `!"pesan"` → kirim pesan + Enter ke terminal aktif. Jika belum ada terminal terbuka, bot membalas *Belum ada sesi terminal terbuka.*
  - `!c "pesan"` → buat sesi Claude Code baru, pilih, lalu langsung jalankan pesan
  - `!b "perintah"` → buat sesi bash baru, pilih, lalu langsung jalankan perintah
  - `!c` / `!b` → buat sesi Claude/bash baru tanpa pesan
  - `!close 2` → tutup/hentikan sesi terminal nomor 2
- Kategori & template pesan bisa diubah, penerima nomor/grup, jam tenang, dan daftar nomor yang diizinkan memakai bot.

### 🖥️ Terminal web + Claude Code
- Shell asli sebagai user login VPS, **sesi tetap jalan walau browser ditutup**.
- Beberapa tab, tombol **Claude Code**, pilih provider/model, upload gambar.
- Riwayat output bisa dibaca ulang; cocok dipadukan dengan bot WA di atas.

### 📊 Source Monitoring + laporan PDF
- Riwayat pemakaian CPU, memori, disk, load, dan jaringan untuk rentang **1 jam / 6 jam / 1 hari / 7 hari / 30 hari**.
- Pemakaian per container dan **konsumen storage terbesar**.
- **Insight otomatis** dan **ekspor laporan PDF** siap dibagikan.

### 🐳 Docker & database
- Container dikelompokkan per proyek compose: start/stop/restart/jeda, log, detail, image, volume, network.
- **Container dilindungi** hanya bisa diubah admin.
- Database Postgres ditemukan otomatis: daftar database/tabel, telusuri baris, query SQL (baca-saja bawaan), dump `.sql.gz`.

### 📁 Berkas & pembersihan disk
- File manager dengan folder yang diizinkan: buka/edit, upload drag & drop, unduh folder jadi zip, pindah, salin, chmod, kompres/ekstrak, cari.
- **Pembersihan**: analisis pemakai disk (cache APT/npm, log lama, `/tmp`, Trash, upload lama, image/container/volume/cache Docker) dan hapus dengan konfirmasi.

### 💾 Backup & restore
- Backup terjadwal harian/mingguan/manual: database, folder, atau **semua data dalam satu arsip**.
- Tombol **Backup sekarang** dengan progres (bisa dijeda/lanjutkan) dan unduh otomatis ke perangkat tanpa disimpan di VPS.
- **Pulihkan** hanya menerima file backup bertanda tangan **HMAC kunci VPS ini**, dengan konfirmasi ketik ulang — database dipulihkan lewat database sementara agar dump rusak tidak mengosongkan data lama.

### 🤖 AI Router (opsional)
- Halaman pengelola `ai-router` (OmniRoute): pilih provider/model untuk Claude Code, lihat pemakaian AI, kelola API key.

### 🔒 Keamanan
- Login **Argon2id + 2FA (TOTP) wajib**, cookie `HttpOnly` + `SameSite=Strict`, cek Origin + header khusus (anti-CSRF), cek Host (anti DNS rebinding), rate limit.
- **Dua proses terpisah**: panel tanpa hak istimewa (uid 65532, rootfs baca-saja) dan agent tanpa jaringan yang hanya menerima aksi bernama lewat unix socket.
- Akses file dikurung `os.Root`; ekstrak arsip aman dari zip-slip.
- **Audit log berantai SHA-256** dengan verifikasi.
- Panel hanya mendengar di `127.0.0.1` — akses lewat SSH tunnel atau Tailscale (HTTP/HTTPS `.ts.net`).

### 📲 PWA, mobile, dwibahasa
- Tampilan HP dengan bottom tabbar & bottom-sheet; bisa di-install sebagai aplikasi di home screen.
- Mode gelap/terang, Bahasa Indonesia / English, **tur cepat** untuk pengguna baru.
- Peran **Viewer / Operator / Admin**.

---

## 🚀 Pasang cepat

Kebutuhan: Linux + Docker Engine & Compose v2, Node.js 18+, akses Docker.

```sh
npm install -g github:fauzanalif13/vps-dashboard
vpsdash setup
vpsdash token   # token setup admin pertama
```

Atau tanpa install permanen:

```sh
npx github:fauzanalif13/vps-dashboard setup
```

Update: `vpsdash update`. Semua perintah ada di README repo.

> Catatan: fitur WhatsApp memakai gateway `wa-go` terpisah (opsional); fitur Terminal memakai layanan systemd user; AI Router opsional bila Anda memakai OmniRoute. Detail lengkap ada di README.
