# VPS Dashboard GOzan

Dashboard mandiri untuk mengelola **file, container Docker, database Postgres, backup, terminal, Claude Code, dan notifikasi WhatsApp** di VPS yang sudah berjalan. Arsitekturnya mengikuti [Josjis](https://github.com/mroyyan/josjis): panel web tanpa hak istimewa + agent dengan daftar aksi tertutup.

Satu binary Go, UI HTML/CSS/JS tanpa framework, dan Docker Compose untuk menjalankannya. Tersedia sebagai paket npm sehingga VPS baru bisa disiapkan dengan satu perintah — **pilih komponen yang mau dipasang saat setup**, dan menu yang tidak dipilih otomatis tidak muncul di sidebar. Bisa dipasang sebagai **PWA** di HP (tampilan mobile + bottom tabbar) dan tersedia dalam **Bahasa Indonesia / English**.

> Dibuat oleh **Fauzan Alif Anwar** · watermark tampil di terminal, halaman masuk, dan sidebar dashboard.

> **Remote work lewat chat WhatsApp:** aktifkan menu Notifikasi untuk memantau VPS, menerima peringatan, dan mengirim perintah langsung ke terminal atau sesi Claude Code dari chat WA (`!all`, `!s 2`, `!s 2 "pesan"`, `!"pesan"`, `!c "pesan"`, `!b "perintah"`, `!close 2`; sinkron dengan AI Assistant). Lihat [Notifikasi WhatsApp](#notifikasi-whatsapp-wa-go) dan [share-via-wa.md](share-via-wa.md).

## Pasang cepat (VPS baru)

Kebutuhan:

- Linux dengan **Docker Engine + Compose v2**
- **Node.js 18+** (untuk CLI `vpsdash`)
- User yang bisa mengakses Docker (`sudo usermod -aG docker $USER`, lalu login ulang)
- `git` bila ingin auto-sync, `tar` untuk update

Cara termudah:

```sh
npm install -g github:fauzanalif13/vps-dashboard
vpsdash
```

Perintah `vpsdash` tanpa argumen langsung menampilkan ucapan selamat datang lalu menjalankan wizard pemasangan (`vpsdash setup` juga sama). Tanpa install permanen:

```sh
npx github:fauzanalif13/vps-dashboard
```

Jika `npm install -g` ditolak karena folder global npm (`/usr/local`) milik root, arahkan npm ke folder user **sekali saja** (jangan jalankan `sudo npm`, karena setup akan berjalan sebagai root):

```sh
npm config set --location=user prefix ~/.local
npm install -g github:fauzanalif13/vps-dashboard
vpsdash
```

Pastikan `~/.local/bin` ada di `PATH` (umumnya sudah).

Saat wizard berjalan, Anda diminta **memilih komponen** dengan checkbox interaktif:

```
? Pilih komponen yang ingin dipasang
  ↑/↓ pindah · Spasi centang/lepas · A semua/tidak · Enter lanjut
  Ringkasan & Pengaturan selalu aktif; menu yang tidak dicentang tidak tampil di sidebar.

  ❯ [x] Notifikasi — Notifikasi WhatsApp, kategori, penerima, bot WA
    [x] Source Monitoring — Riwayat resource 1 jam–30 hari, insight, laporan PDF
    [x] Docker — Container, image, volume, network
    [x] Berkas — File manager: buka, edit, upload, unduh, hapus
    ...
```

Komponen yang tersedia: **Notifikasi, Source Monitoring, Docker, Berkas, Pembersihan, Database, Backup, Pulihkan, Terminal, AI Router, Aktivitas, Dokumentasi**. **Ringkasan** dan **Pengaturan** selalu aktif. Komponen yang tidak dicentang tidak ditampilkan di sidebar (dan endpoint-nya ditutup), jadi tampilan dashboard benar-benar sesuai pilihan Anda.

Setelah memilih komponen, wizard menanyakan folder instalasi, port, zona waktu, Tailscale, AI Router, dan auto-sync, lalu:

1. menyalin file dashboard ke `~/vps-dashboard`,
2. membuat `.env` sesuai sistem Anda (termasuk `VD_FEATURES` berisi komponen pilihan),
3. membangun image dan menjalankan container,
4. memasang layanan Terminal bila komponen Terminal dicentang.

Komponen bisa diubah kapan saja: edit `VD_FEATURES` di `.env` lalu jalankan `vpsdash up`.

Ambil token setup dan buat admin pertama:

```sh
vpsdash token
```

Token juga tercetak sekali saat panel pertama kali jalan. Buka dashboard, masukkan token, buat user admin, lalu pindai QR dengan aplikasi autentikator (TOTP wajib).

### Membuka dashboard

Secara bawaan panel hanya mendengar di `127.0.0.1` VPS. Dari komputer Anda:

```sh
ssh -N -L 8443:127.0.0.1:24817 <user>@<IP-VPS>
# lalu buka http://localhost:8443
```

Bila memilih **Akses Tailscale** saat setup, dashboard juga bisa dibuka dari perangkat yang login ke tailnet yang sama:

```
http://<nama-vps-tailscale>:24817
```

Bila memilih **HTTPS Tailscale**, ambil link login sekali dengan:

```sh
docker logs vpsdash_tailscale 2>&1 | grep -i login
```

## Update

Cek dan pasang versi terbaru dari branch `main` repo ini:

```sh
vpsdash update --check
vpsdash update
```

Bila layanan Terminal sedang dipakai dan Anda tidak ingin sesinya terputus, lewati pembaruan binary terminal dengan `vpsdash update --no-term`.

`update` mengunduh rilis terbaru dari GitHub, menyalin file baru ke folder instalasi, **mempertahankan `.env`**, lalu membangun ulang container. Bila layanan Terminal sudah terpasang, binary terminal ikut diperbarui.

Untuk memperbarui CLI `vpsdash` itu sendiri (perintah/perbaikannya), ulangi pemasangan global:

```sh
npm install -g github:fauzanalif13/vps-dashboard
```

## Perintah

| Perintah | Fungsi |
|---|---|
| `vpsdash` | Pasang baru (sama dengan `vpsdash setup`) atau tampilkan info bila sudah terpasang |
| `vpsdash setup [opsi]` | Pasang dashboard baru + pilih komponen |
| `vpsdash install [opsi]` | Alias untuk `vpsdash setup` |
| `vpsdash update [--check]` | Perbarui dari GitHub |
| `vpsdash status` | Ringkasan versi + status container |
| `vpsdash token` | Tampilkan token setup admin pertama |
| `vpsdash logs [panel\|agent\|...]` | Ikuti log container |
| `vpsdash up \| down \| restart \| build` | Kontrol Docker Compose |
| `vpsdash term install\|status\|logs` | Kelola layanan Terminal (systemd user) |
| `vpsdash router on\|off` | Gabung/lepas network AI Router |
| `vpsdash help` | Bantuan |

### Setup non-interaktif

```sh
vpsdash setup --yes                       # pakai deteksi default (semua komponen)
vpsdash setup --features docker,files,backups,terminal
vpsdash setup --minimal                   # hanya Ringkasan & Pengaturan
vpsdash setup --no-notify --no-docs       # semua komponen kecuali yang disebut
vpsdash setup --yes --tailscale --terminal
vpsdash setup --dir ~/dashboard --port 24817 --tz Asia/Jakarta
vpsdash setup --yes --sync-remote git@github.com:you/repo-vps.git --sync-key ~/.ssh
vpsdash setup --dry-run                   # tulis file, jangan jalankan Docker
```

| Opsi | Arti |
|---|---|
| `--dir <path>` | Folder instalasi (default `~/vps-dashboard`) |
| `--port <port>` | Port loopback (default `24817`) |
| `--tz <zona>` | Zona waktu jadwal backup |
| `--features <a,b,...>` | Komponen yang dipasang (mis. `docker,files,terminal`) |
| `--minimal` | Hanya Ringkasan & Pengaturan |
| `--<komponen>` / `--no-<komponen>` | Nyalakan/matikan satu komponen: `notify`, `monitor`, `docker`, `files`, `clean`, `db`, `backups`, `restore`, `terminal`, `airouter`, `activity`, `docs` |
| `--tailscale` / `--no-tailscale` | Akses lewat alamat Tailscale host |
| `--tailscale-https` | Tambah container HTTPS Tailscale |
| `--terminal` / `--no-terminal` | Layanan Terminal (systemd user) |
| `--router` | Gabung network `ai-router_default` |
| `--sync-remote <ssh>` | Aktifkan auto-sync ke repo Anda |
| `--sync-key <dir>` | Folder deploy key + `known_hosts` |
| `--protected <a,b>` | Container yang hanya bisa diubah admin |
| `--yes` | Non-interaktif (pakai default) |
| `--force` | Timpa template (file `.env` tetap disimpan) |

## Fitur

| Menu | Isi |
|---|---|
| Ringkasan | CPU, memori, disk, jaringan, proses, I/O, spesifikasi host, grafik 24 jam, container bermasalah, backup terakhir, tur cepat untuk pengguna baru |
| Notifikasi | Catatan kegiatan VPS (container, backup, progres, sumber daya, terminal, Claude Code), notifikasi WhatsApp via wa-go, kategori & template pesan, penerima, jam tenang, bot asisten WA, serta forward pesan WA langsung ke terminal/Claude Code dengan awalan `!` (**remote work via chat WA**) |
| Source Monitoring | Riwayat resource VPS 1 jam–30 hari (CPU, memori, disk, jaringan, pemakaian per container, konsumen storage terbesar), insight otomatis, dan ekspor laporan PDF |
| Docker | Container per proyek compose; start/stop/restart/jeda; log; detail; image, volume, network |
| Berkas | Folder yang diizinkan; buka/edit, upload drag & drop, unduh (folder jadi zip), buat, ganti nama, pindah, salin, hapus, chmod, kompres/ekstrak, cari |
| Pembersihan | Analisis disk: cache APT/npm, log lama, `/tmp`, Trash, upload lama, image/container/volume/cache Docker; hapus dengan konfirmasi |
| Database | Postgres ditemukan otomatis; daftar database/tabel; telusuri baris; query SQL (baca-saja bawaan); dump `.sql.gz` |
| Backup | Jadwal harian/mingguan/manual untuk database, folder, atau semua data sekaligus (semua database + semua folder dalam satu arsip); tombol **Backup sekarang** untuk backup manual sekali jalan dengan progres (jeda/lanjutkan) dan unduh otomatis ke perangkat tanpa disimpan di VPS; retensi; unduh/hapus |
| Pulihkan | Admin: pulihkan backup dari VPS ini — database (.sql.gz), folder (.tar.gz), atau arsip lengkap (database + folder), termasuk upload file backup dari perangkat; hanya file bertanda tangan HMAC kunci VPS ini yang diterima; konfirmasi ketik ulang |
| Terminal | Shell asli sebagai user Anda + sesi Claude Code satu klik; beberapa tab; sesi tetap jalan saat browser ditutup; upload gambar |
| AI Router | Kelola `~/ai-router` (OmniRoute), pilih provider/model Claude Code, lihat pemakaian AI (opsional) |
| Aktivitas | Audit log berantai SHA-256 dengan verifikasi |
| Dokumentasi | Panduan singkat di dalam aplikasi |
| Pengaturan | Nama server, sesi & kunci login, folder & batas file, container dilindungi, DB, backup, pengguna & peran, 2FA |

Tampilan juga mendukung **mode gelap/terang**, pilihan bahasa **ID/EN**, dan **PWA** (install ke home screen HP; tombol Menu & tab cepat Ringkasan / Monitoring / Docker / Terminal di bagian bawah).

**Komponen opsional saat pemasangan:** setiap menu di atas (kecuali Ringkasan & Pengaturan) bisa dilepas saat `vpsdash setup`. Menu yang tidak dipilih tidak muncul di sidebar, dan akses API-nya ditolak. Daftar pilihan disimpan di variabel `VD_FEATURES` pada `.env`.

**Sapaan & watermark:** CLI menampilkan ucapan selamat datang saat pemasangan, sedangkan dashboard menampilkan sapaan selamat datang saat masuk serta watermark **by Fauzan Alif Anwar** di halaman login dan bagian bawah sidebar.

**Peran:** Viewer (Ringkasan, Notifikasi ringkasan & kegiatan, Docker, AI Router, Dokumentasi) · Operator (+ File, Cleaning, Database, Backup) · Admin (+ Terminal, Pulihkan, Aktivitas, pengguna, pengaturan, konfigurasi Notifikasi & Bot WA).

## Konfigurasi `.env`

`.env` dibuat otomatis oleh `vpsdash setup` dan tidak boleh di-commit. Untuk pemasangan manual, salin dari `.env.example`.

| Variabel | Bawaan | Keterangan |
|---|---|---|
| `VD_PORT` | `24817` | Port loopback panel |
| `VD_TZ` | zona sistem | Dipakai jadwal backup |
| `VD_HOME_DIR` | `$HOME` | Folder Home di File Manager (path host) |
| `VD_BACKUP_DIR` | `$HOME/backups/vpsdash` | Folder hasil backup |
| `VD_PROTECTED` | kosong | Container yang hanya admin boleh stop/restart |
| `VD_HOSTS` | `vpsdash,vpsdash.*.ts.net` | Nama host tambahan yang diterima panel |
| `COMPOSE_PROFILES` | kosong | `tailscale`, `tailscale-https`, `sync` |
| `COMPOSE_FILE` | — | Diisi `vpsdash router on` untuk network AI Router |
| `VD_TERM_DIR` | `~/.local/state/vpsdash-term` | Socket layanan Terminal |
| `VD_FEATURES` | kosong = semua | Komponen yang dipasang, pisahkan koma (`notify,monitor,docker,files,clean,db,backups,restore,terminal,airouter,activity,docs`). `core` = hanya Ringkasan & Pengaturan. Ditulis otomatis oleh `vpsdash setup`. |
| `VD_WA_URL` | `http://wa-go:3000` | URL gateway wa-go (mode Notifikasi) |
| `VD_WA_KEY` | kosong | API key wa-go (`X-Api-Key`) |
| `VD_WA_SESSION` | `default` | Nama sesi WhatsApp di wa-go |
| `VD_WA_WEBHOOK_SECRET` | `VD_WA_KEY` | Rahasia HMAC webhook pesan masuk ke panel |
| `VD_BOT_ALLOW` | kosong | Nomor WA awal yang diizinkan memakai bot (pisahkan koma) |
| `VD_HOSTWATCH_SOCKET` | `/run/vpsdash-term/notify.sock` | Socket hostwatch di dalam panel |
| `VD_UID` / `VD_GID` | user saat setup | Dipakai container sync |
| `DOCKER_GID` | GID docker.sock | Akses Docker untuk container sync |

Pengaturan aplikasi (folder, user, backup, container dilindungi, dll.) disimpan di volume `vpsdash_agent-data` dan diubah dari menu **Pengaturan**.

## Keamanan

- **Dua proses.** `vpsdash_panel` berjalan sebagai uid 65532, root filesystem baca-saja, tanpa capability, dan tidak menyentuh host. `vpsdash_agent` tidak punya jaringan, hanya menerima aksi bernama lewat unix socket yang dicek dengan `SO_PEERCRED`.
- **Akses file dikurung** dengan `os.Root` (Go 1.25); ekstrak arsip aman dari zip-slip.
- **Login:** Argon2id + TOTP wajib, kode tidak bisa dipakai ulang, akun dikunci setelah beberapa kegagalan, cookie `HttpOnly` + `SameSite=Strict`.
- **Web:** CSP ketat tanpa skrip inline, cek Host (anti DNS rebinding), cek Origin + header khusus (anti CSRF), rate limit.
- **Audit:** perubahan dicatat sebelum dijalankan, dalam log berantai SHA-256.
- Agent memegang Docker socket dan `/` host, jadi **setara root**. Karena itu panel sengaja hanya terbuka lewat SSH tunnel atau Tailscale — jangan pernah membuka port panel ke internet publik.

## Komponen opsional

### Memilih/mengubah komponen

Saat pemasangan, wizard menanyakan komponen mana yang ingin dipasang. Untuk mengubahnya setelah terpasang, edit `VD_FEATURES` di `~/vps-dashboard/.env` (pisahkan koma, atau `core` untuk hanya Ringkasan & Pengaturan), lalu jalankan:

```sh
vpsdash up
```

Contoh: `VD_FEATURES=notify,docker,files,db,backups,terminal,activity,docs` — menu Monitoring, Pembersihan, Pulihkan, dan AI Router tidak akan tampil di sidebar.

### Terminal

Halaman Terminal memakai layanan systemd **user** (bukan root):

```sh
vpsdash term install
vpsdash term status
vpsdash term logs
```

Agar tetap jalan setelah reboot tanpa login SSH, aktifkan linger (mungkin butuh sudo sekali): `sudo loginctl enable-linger $USER`. Auto-sync/update tidak memperbarui layanan Terminal; jalankan `vpsdash term install` setelah kode `internal/term` berubah (`vpsdash update` melakukannya otomatis bila unit sudah ada).

### Notifikasi WhatsApp (wa-go)

Menu **Notifikasi** mencatat kegiatan VPS dan mengirimkannya ke WhatsApp lewat gateway `wa-go` (repo terpisah, API bergaya WAHA). Fitur: kategori & template pesan yang bisa diatur, penerima nomor/grup, jam tenang, peringatan disk/memori, progres backup, sesi terminal, ringkasan Claude Code (hook Stop/Notification), bot asisten WA (status, monitoring, docker, backup, terminal), serta forward pesan WA ke terminal/Claude Code dengan awalan `!` (`!all` daftar sesi, `!s 2` pilih sesi nomor 2, `!s 2 "pesan"` pilih sesi lalu kirim, `!"pesan"` kirim ke sesi aktif, `!c "pesan"` / `!b "perintah"` buat sesi Claude/bash baru lalu langsung jalan, `!c` / `!b` sesi baru tanpa pesan, `!close 2` tutup sesi nomor 2; isi pesan wajib dalam tanda kutip ganda). Aturan dan terminal aktif yang sama dipakai AI Assistant.

```sh
# 1. Build image wa-go dari repo wa-go Anda
cd ~/wa-go && docker build -t wa-go:local .

# 2. Di folder dashboard: aktifkan overlay + isi variabel
#    .env:
#    COMPOSE_FILE=docker-compose.yml:deploy/router/docker-compose.router.yml:deploy/notify/docker-compose.notify.yml
#    VD_WA_KEY=<openssl rand -hex 24>
#    VD_WA_WEBHOOK_SECRET=<openssl rand -hex 24>
#    VD_BOT_ALLOW=62812xxxx
#    (VD_HOSTS otomatis ditambah "panel" oleh overlay)
docker compose up -d

# 3. Pasang hostwatch + hook Claude Code (tidak memutus sesi terminal)
./deploy/notify/install.sh
```

Lalu buka **Notifikasi → WhatsApp**, pindai QR atau minta kode pairing untuk menautkan nomor bot. Sesi WhatsApp disimpan di volume `vpsdash_wa-data` — jangan hapus volume itu. Bot hanya melayani nomor di tab **Bot → Nomor yang diizinkan**. Tanpa hostwatch, halaman tetap jalan tetapi progres terminal/Claude Code tidak tampil dan forward `!` ke terminal tidak tersedia.

### Tailscale

- **Forward** (`tailscale`): memakai login Tailscale yang sudah ada di host dan hanya mendengar di antarmuka `tailscale0`.
- **HTTPS** (`tailscale-https`): container Tailscale userspace untuk `https://vpsdash.<tailnet>.ts.net`. Nyalakan **MagicDNS** dan **HTTPS Certificates** di admin Tailscale.

### PWA & akses dari HP

UI sudah responsif untuk layar HP (bottom tabbar, bottom-sheet, pilihan ID/EN). Untuk memasang sebagai aplikasi (PWA), buka lewat **HTTPS** yang valid — misalnya `https://vpsdash.<tailnet>.ts.net` dari container HTTPS Tailscale atau hasil `tailscale serve` — lalu pilih **Add to Home Screen / Install app**. Lewat HTTP biasa, browser hanya menawarkan shortcut.

### AI Router

Halaman AI Router dirancang untuk instalasi `~/ai-router` (compose project `ai-router`) dengan OmniRoute di `127.0.0.1:20128`. Panel perlu bergabung ke network `ai-router_default`:

```sh
vpsdash router on    # hanya jika network sudah ada
vpsdash router off
```

Tanpa itu, halaman AI Router tidak bisa membaca katalog model router.

### Auto-sync GitHub

Container `vpsdash_sync` membuat folder instalasi dan repo GitHub Anda tetap sama, lalu membangun ulang dashboard saat kode berubah. **Gunakan repo milik Anda sendiri** — jangan mengarahkan sync ke repo `vpsdash` publik ini, karena perubahan lokal akan di-push ke sana.

Kebutuhan: repo SSH + deploy key dengan izin tulis, folder berisi `id_ed25519` dan `known_hosts`. Setup bisa melakukannya:

```sh
vpsdash setup --yes --sync-remote git@github.com:you/repo-vps.git --sync-key ~/.ssh
```

Atau isi bagian auto-sync di `.env`. File yang tampak berisi rahasia (`.env`, private key, token) ditahan dan tidak di-push. Pantau dengan `docker logs -f vpsdash_sync`.

## Operasional

```sh
cd ~/vps-dashboard
vpsdash logs              # = docker compose logs -f
vpsdash status
vpsdash down              # matikan (data tetap)
vpsdash up
docker compose up -d --build
```

Data tersimpan di volume Docker:

- `vpsdash_agent-data` — pengaturan, audit log, status backup
- `vpsdash_panel-data` — pengguna, sesi, kunci login

Lupa password/2FA semua admin:

```sh
vpsdash down
docker volume rm vpsdash_panel-data
vpsdash up
vpsdash token
```

Pengaturan dan audit log tetap aman di volume agent. Gunakan menu **Pulihkan** di dashboard (admin) untuk memulihkan file backup dari folder backup. Restore database memakai database sementara lalu mengganti nama setelah berhasil, sehingga dump yang rusak tidak mengosongkan database lama. Alternatif manual:

```sh
gunzip -c ~/backups/vpsdash/FILE.sql.gz | docker exec -i <db-container> psql -U <user> -d <database>
```

## Pemasangan manual (tanpa npm)

```sh
git clone https://github.com/fauzanalif13/vps-dashboard.git
cd vps-dashboard
cp .env.example .env      # sesuaikan
docker compose up -d --build
docker logs vpsdash_panel 2>&1 | grep token
```

Untuk Tailscale/Terminal/AI Router/sync, aktifkan profil dan variabel di `.env` seperti pada `.env.example`.

## Pengembangan

```sh
npm test                  # test CLI (tanpa dependensi)
docker run --rm -v "$PWD":/src -w /src golang:1.25-alpine sh -c 'go vet ./... && go test ./...'
```

UI memakai HTML/CSS/JS biasa yang di-embed ke binary — tanpa framework dan tanpa build step. Font: Bricolage Grotesque, DM Sans, DM Mono (SIL OFL 1.1).

## Lisensi

MIT. Dibuat oleh **Fauzan Alif Anwar** untuk kebutuhan pribadi, terinspirasi [Josjis](https://github.com/mroyyan/josjis).
