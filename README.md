# VPS Dashboard

Dashboard pribadi untuk mengelola **file, container Docker, database Postgres, dan backup** di VPS ini. Gaya dan arsitekturnya mengikuti [Josjis](https://github.com/mroyyan/josjis) (panel tanpa hak akses + agent dengan daftar aksi tertutup), tetapi dibuat untuk VPS yang **sudah berjalan**: container dan folder yang ada langsung terlihat, tanpa harus dibuat ulang lewat panel.

## Cara membuka

Dashboard hanya mendengar di `127.0.0.1:24817` milik VPS dan tidak terlihat dari internet. Dari komputer Anda:

```sh
ssh -N -L 8443:127.0.0.1:24817 tamalanrea@IP-VPS
# lalu buka http://localhost:8443
```

### Lewat Tailscale (tanpa SSH, bisa dari HP)

VPS ini sudah tergabung di Tailscale sebagai mesin **`tamalanrea`**. Container `vpsdash_forward` memasang dashboard di alamat Tailscale VPS itu, jadi dari laptop/HP yang login ke akun Tailscale yang sama cukup buka:

- **http://tamalanrea:24817** (MagicDNS), atau
- **http://100.126.65.30:24817** (IP Tailscale VPS).

Tidak perlu login Tailscale lagi, dan alamat ini tidak terlihat dari internet umum (port hanya dibuka di antarmuka `tailscale0`; lalu lintasnya sudah terenkripsi WireGuard).

**Opsional, alamat HTTPS sendiri:** container `vpsdash_tailscale` bisa memasang dashboard sebagai **https://vpsdash.NAMA-TAILNET.ts.net**. Sekali saja: buka link dari `docker logs vpsdash_tailscale 2>&1 | grep -A2 Login` dan masuk dengan akun Tailscale Anda (link tetap berlaku sampai dipakai). Untuk HTTPS, nyalakan **MagicDNS** dan **HTTPS Certificates** di [admin Tailscale](https://login.tailscale.com/admin/dns); bila mesin lama bernama `vpsdash` yang offline masih ada di halaman Machines, hapus dulu agar nama ini tidak menjadi `vpsdash-1`.

**Pertama kali:** ambil token setup, buat admin, lalu pindai QR dengan aplikasi autentikator (Google Authenticator, Aegis, 1Password, dll.).

```sh
docker logs vpsdash_panel 2>&1 | grep token
```

## Fitur

| Menu | Isi |
|---|---|
| Ringkasan | CPU, memori, cache & swap, disk, jaringan, proses, I/O disk, spesifikasi asli host (CPU/RAM/disk/NIC/platform), konsumsi container teratas, grafik 24 jam yang bisa diperbesar (CPU/memori/load/jaringan/disk dengan statistik), container bermasalah, backup terakhir |
| Docker | Semua container per proyek compose; start/stop/restart/jeda; log (ikuti, saring); detail (env, mount, jaringan); image (hapus, bersihkan); volume; network |
| File | Folder yang diizinkan; buka/edit, pratinjau gambar (deteksi bentrok), upload (drag & drop, progres), unduh (folder jadi zip), buat, ganti nama, pindah, salin, hapus, chmod, kompres zip/tar.gz, ekstrak, cari |
| Database | Postgres ditemukan otomatis; daftar database & tabel; telusuri baris; query SQL (baca-saja secara bawaan); dump `.sql.gz` |
| Backup | Jadwal harian/mingguan/manual untuk database atau folder; retensi; unduh/hapus |
| Cleaning | Analisis pemakaian disk: item yang bisa dihapus (cache APT/npm, log lama, `/tmp`, Trash, unggahan lama, image/container/volume/cache build Docker) beserta ukurannya; penghapusan memakai daftar pembersihan aman di agent, dengan konfirmasi (volume & cache user minta ketik nama) |
| Terminal | Shell asli di VPS (sebagai user Anda, sama seperti SSH) dan sesi **Claude Code** satu klik (pilih provider/model dari toolbar — langsung membuka tab baru); beberapa tab sesi; sesi tetap jalan walau browser ditutup dan layar diputar ulang saat dibuka lagi; salin/tempel via Cmd/Ctrl+C/V atau tombol Salin/Tempel; tombol Esc/Tab/⇧Tab/Ctrl+C/panah untuk HP; layar penuh. **Upload gambar**: tempel (Ctrl+V), tarik ke terminal, atau tombol upload: file disimpan di `~/vpsdash-uploads/TANGGAL/` dan path-nya langsung diketik ke terminal, jadi Claude Code langsung membaca gambarnya |
| AI Router | Kelola `~/ai-router` (compose project `ai-router`, repo terpisah): pindah **9router** ↔ **OmniRoute** (satu alamat `:20128`, hanya satu yang berjalan), pilih **provider/model Claude Code** global (admin, ditulis ke `~/.claude/settings.json` → `ANTHROPIC_MODEL`, berlaku untuk sesi baru), **pemakaian AI** per provider/model (24 jam / 7 / 30 hari: permintaan, token masuk/keluar/cache, durasi rata-rata, terakhir), status & log container router, salin Base URL API |
| Aktivitas | Audit log berantai hash, dengan verifikasi |
| Dokumentasi | Panduan singkat dalam aplikasi: daftar isi di kiri, bagian yang bisa dibuka-tutup di kanan (peran, terminal, model, AI Router, file/cleaning/backup, database/Docker, pengaturan, sync/deploy, troubleshooting) |
| Pengaturan | Nama server, sesi & kunci login, folder & batas file, container dilindungi, server DB & izin query tulis, folder backup & sisa disk minimum, pengguna & peran, akun sendiri (password, 2FA, sesi) |

Semua bisa diatur dari menu **Pengaturan**, kecuali cara akses (port, publik/privat). Itu sengaja hanya bisa diubah lewat SSH di `docker-compose.yml`/`.env`.

## Peran

- **Viewer**: Ringkasan, Docker, AI Router, Dokumentasi.
- **Operator**: + File, Cleaning, Database, Backup, pindah router, lihat pemakaian AI.
- **Admin**: + Terminal, Aktivitas, kelola pengguna, ubah model Claude Code, pengaturan panel.

## Keamanan (diadopsi dari Josjis)

- **Dua proses.** `vpsdash_panel` (UI/API) berjalan sebagai uid 65532, root filesystem baca-saja, tanpa capability, dan tidak pernah menyentuh host. `vpsdash_agent` **tidak punya jaringan sama sekali** dan hanya menerima aksi bernama (51 aksi) lewat unix socket. Socket itu dicek dengan `SO_PEERCRED`, jadi hanya user panel yang boleh terhubung.
- **Agent tidak menjalankan perintah bebas.** Semua parameter divalidasi. Database diakses dengan `psql`/`pg_dump` di dalam container DB itu sendiri (argumen, tanpa shell), jadi dashboard tidak menyimpan password database.
- **Akses file dikurung** dengan `os.Root` (Go 1.25): `..` dan symlink tidak bisa keluar dari folder yang diizinkan. Ekstrak arsip aman dari zip-slip. File baru ikut pemilik folder induknya (bukan root).
- **Login**: Argon2id + TOTP wajib untuk semua akun, kode tidak bisa dipakai ulang, akun dikunci setelah beberapa kali gagal, cookie `HttpOnly` + `SameSite=Strict`.
- **Web**: CSP ketat tanpa skrip inline, cek Host (anti DNS rebinding), cek Origin + header khusus (anti CSRF), rate limit.
- **Audit**: setiap perubahan dicatat sebelum dijalankan, setiap pembacaan data sensitif juga dicatat, dalam log berantai SHA-256.
- **Terminal hanya untuk admin**, dan dijalankan oleh layanan terpisah `vpsdash-term` di host sebagai user biasa (bukan root, bukan di agent). Socket-nya hanya menerima uid panel (`SO_PEERCRED`); halaman harus dari origin panel sendiri. Membuka, menyambung, menutup sesi, dan upload dicatat di audit log; isi ketikan tidak dicatat (sama seperti SSH).
- Container yang **dilindungi** (bawaan: `gateway_proxy`, `tamalanrea_db`, `pelayanan_db`) hanya bisa di-stop/restart oleh admin, dengan mengetik namanya. Dashboard tidak bisa menghentikan dirinya sendiri.

> Agent memegang Docker socket dan `/` host, jadi setara root. Karena itu panel dibuat sekecil mungkin dan hanya bisa dibuka lewat SSH tunnel atau Tailscale (jaringan pribadi Anda).

## Operasional

```sh
cd ~/vps-dashboard
docker compose up -d --build      # pasang / perbarui
docker compose logs -f            # log
docker compose down               # matikan (data tetap)
```

### Layanan terminal

Halaman Terminal butuh layanan `vpsdash-term` (systemd *user service*, tanpa root):

```sh
~/vps-dashboard/deploy/term/install.sh     # pasang / perbarui (menutup sesi yang terbuka)
systemctl --user status vpsdash-term       # status
journalctl --user -u vpsdash-term -f       # log
```

`.env` harus berisi `VD_TERM_DIR=/home/tamalanrea/.local/state/vpsdash-term` (folder socket yang dipasang ke panel). Auto-sync membangun ulang container, tapi **tidak** memperbarui layanan terminal: jalankan `install.sh` lagi bila `internal/term` berubah.

### Auto-sync GitHub

Container `vpsdash_sync` menjaga folder ini dan repo GitHub tetap sama:

- Perubahan di VPS di-commit dan di-push beberapa detik setelah file berhenti diubah.
- Perubahan di GitHub diambil setiap 30 detik.
- Bila kode dashboard berubah (dari mana pun), dashboard dibangun ulang dan dijalankan ulang otomatis. Build menjalankan test lebih dulu; kalau gagal, versi lama tetap jalan.
- File yang tampak berisi rahasia (`.env`, kunci privat, token) **ditahan dan tidak di-push**.

Pantau dengan `docker logs -f vpsdash_sync`, atau lewat menu Docker di dashboard. Push memakai *deploy key* yang hanya berlaku untuk repo ini (`~/.config/vpsdash-sync`). Pengaturannya ada di `.env` (`VD_REPO`, `VD_SYNC_REMOTE`, `VD_SYNC_KEYS`, `COMPOSE_PROFILES=sync`).

### AI Router

Menu **AI Router** mengelola `~/ai-router` (compose project `ai-router`, repo terpisah): **9router** (JavaScript, ±150 MB RAM) dan **OmniRoute** (fork TypeScript, lebih banyak provider + cache/kompresi token, ±500 MB RAM) berbagi alamat yang sama (`:20128`), jadi hanya satu yang berjalan. Pindah lewat kartu *Router aktif* di dashboard atau `cd ~/ai-router && ./switch.sh`. Pilihan model Claude Code (admin) ditulis ke `~/.claude/settings.json` (`ANTHROPIC_MODEL`) dan berlaku untuk sesi Claude Code baru; menambah provider/model baru tetap lewat OmniRoute.

Ubah lewat file `.env` (opsional): `VD_PORT` (bawaan 24817), `VD_TZ` (bawaan `Asia/Makassar`, dipakai untuk jadwal backup), `VD_HOSTS` (nama host tambahan selain localhost).

Data tersimpan di volume Docker `vpsdash_agent-data` (pengaturan, audit log, status backup) dan `vpsdash_panel-data` (pengguna & sesi). Lupa password/2FA semua admin? `docker compose down && docker volume rm vpsdash_panel-data && docker compose up -d`, lalu ambil token setup baru. Pengaturan dan audit log tetap aman.

Memulihkan backup Postgres:

```sh
gunzip -c ~/backups/vpsdash/FILE.sql.gz | docker exec -i pelayanan_db psql -U pelayanan -d pelayanan
```

## Pengembangan

Satu binary Go (stdlib + `x/crypto` untuk Argon2id + `rsc.io/qr`), UI HTML/CSS/JS biasa yang di-embed (tanpa framework, tanpa build step). Test berjalan otomatis saat `docker compose build`.

```sh
docker run --rm -v "$PWD":/src -w /src golang:1.25-alpine sh -c 'go vet ./... && go test ./...'
```

Font: Bricolage Grotesque, DM Sans, DM Mono (SIL OFL 1.1).
