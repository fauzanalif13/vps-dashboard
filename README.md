# VPS Dashboard

Dashboard pribadi untuk mengelola **file, container Docker, database Postgres, dan backup** di VPS ini. Gaya dan arsitekturnya mengikuti [Josjis](https://github.com/mroyyan/josjis) (panel tanpa hak akses + agent dengan daftar aksi tertutup), tetapi dibuat untuk VPS yang **sudah berjalan**: container dan folder yang ada langsung terlihat, tanpa harus dibuat ulang lewat panel.

## Cara membuka

Dashboard hanya mendengar di `127.0.0.1:24817` milik VPS dan tidak terlihat dari internet. Dari komputer Anda:

```sh
ssh -N -L 8443:127.0.0.1:24817 tamalanrea@IP-VPS
# lalu buka http://localhost:8443
```

### Lewat Tailscale (tanpa SSH, bisa dari HP)

Container `vpsdash_tailscale` memasang dashboard di jaringan pribadi Tailscale Anda sebagai **https://vpsdash.NAMA-TAILNET.ts.net**. Alamat ini hanya bisa dibuka dari perangkat yang login ke akun Tailscale yang sama, bukan dari internet umum.

1. Sekali saja: buka link login dari `docker logs vpsdash_tailscale 2>&1 | grep login.tailscale`, lalu masuk dengan akun Tailscale Anda.
2. Di [admin Tailscale](https://login.tailscale.com/admin/dns), nyalakan **MagicDNS** dan **HTTPS Certificates**.
3. Pasang aplikasi Tailscale di laptop/HP, login dengan akun yang sama, lalu buka alamat di atas.

Disarankan juga mematikan *key expiry* untuk mesin `vpsdash` di halaman Machines, supaya tidak perlu login ulang tiap 180 hari.

**Pertama kali:** ambil token setup, buat admin, lalu pindai QR dengan aplikasi autentikator (Google Authenticator, Aegis, 1Password, dll.).

```sh
docker logs vpsdash_panel 2>&1 | grep token
```

## Fitur

| Menu | Isi |
|---|---|
| Ringkasan | CPU, memori, swap, disk, jaringan, grafik 24 jam, container bermasalah, backup terakhir |
| Docker | Semua container per proyek compose; start/stop/restart/jeda; log (ikuti, saring); detail (env, mount, jaringan); image (hapus, bersihkan); volume; network |
| File | Folder yang diizinkan; buka/edit (deteksi bentrok), upload (drag & drop, progres), unduh (folder jadi zip), buat, ganti nama, pindah, salin, hapus, chmod, kompres zip/tar.gz, ekstrak, cari |
| Database | Postgres ditemukan otomatis; daftar database & tabel; telusuri baris; query SQL (baca-saja secara bawaan); dump `.sql.gz` |
| Backup | Jadwal harian/mingguan/manual untuk database atau folder; retensi; unduh/hapus |
| Aktivitas | Audit log berantai hash, dengan verifikasi |
| Pengaturan | Nama server, sesi & kunci login, folder & batas file, container dilindungi, server DB & izin query tulis, folder backup & sisa disk minimum, pengguna & peran, akun sendiri (password, 2FA, sesi) |

Semua bisa diatur dari menu **Pengaturan**, kecuali cara akses (port, publik/privat). Itu sengaja hanya bisa diubah lewat SSH di `docker-compose.yml`/`.env`.

## Peran

- **Viewer**: ringkasan, daftar container/image/volume.
- **Operator**: + log & detail container, start/stop/restart (kecuali yang dilindungi), baca & unduh file, telusuri DB dengan query baca-saja, jalankan backup.
- **Admin**: semuanya.

## Keamanan (diadopsi dari Josjis)

- **Dua proses.** `vpsdash_panel` (UI/API) berjalan sebagai uid 65532, root filesystem baca-saja, tanpa capability, dan tidak pernah menyentuh host. `vpsdash_agent` **tidak punya jaringan sama sekali** dan hanya menerima aksi bernama (43 aksi) lewat unix socket. Socket itu dicek dengan `SO_PEERCRED`, jadi hanya user panel yang boleh terhubung.
- **Tidak ada "jalankan perintah".** Semua parameter divalidasi. Database diakses dengan `psql`/`pg_dump` di dalam container DB itu sendiri (argumen, tanpa shell), jadi dashboard tidak menyimpan password database.
- **Akses file dikurung** dengan `os.Root` (Go 1.25): `..` dan symlink tidak bisa keluar dari folder yang diizinkan. Ekstrak arsip aman dari zip-slip. File baru ikut pemilik folder induknya (bukan root).
- **Login**: Argon2id + TOTP wajib untuk semua akun, kode tidak bisa dipakai ulang, akun dikunci setelah beberapa kali gagal, cookie `HttpOnly` + `SameSite=Strict`.
- **Web**: CSP ketat tanpa skrip inline, cek Host (anti DNS rebinding), cek Origin + header khusus (anti CSRF), rate limit.
- **Audit**: setiap perubahan dicatat sebelum dijalankan, setiap pembacaan data sensitif juga dicatat, dalam log berantai SHA-256.
- Container yang **dilindungi** (bawaan: `gateway_proxy`, `tamalanrea_db`, `pelayanan_db`) hanya bisa di-stop/restart oleh admin, dengan mengetik namanya. Dashboard tidak bisa menghentikan dirinya sendiri.

> Agent memegang Docker socket dan `/` host, jadi setara root. Karena itu panel dibuat sekecil mungkin dan hanya bisa dibuka lewat SSH tunnel.

## Operasional

```sh
cd ~/vps-dashboard
docker compose up -d --build      # pasang / perbarui
docker compose logs -f            # log
docker compose down               # matikan (data tetap)
```

### Auto-sync GitHub

Container `vpsdash_sync` menjaga folder ini dan repo GitHub tetap sama:

- Perubahan di VPS di-commit dan di-push beberapa detik setelah file berhenti diubah.
- Perubahan di GitHub diambil setiap 30 detik.
- Bila kode dashboard berubah (dari mana pun), dashboard dibangun ulang dan dijalankan ulang otomatis. Build menjalankan test lebih dulu; kalau gagal, versi lama tetap jalan.
- File yang tampak berisi rahasia (`.env`, kunci privat, token) **ditahan dan tidak di-push**.

Pantau dengan `docker logs -f vpsdash_sync`, atau lewat menu Docker di dashboard. Push memakai *deploy key* yang hanya berlaku untuk repo ini (`~/.config/vpsdash-sync`). Pengaturannya ada di `.env` (`VD_REPO`, `VD_SYNC_REMOTE`, `VD_SYNC_KEYS`, `COMPOSE_PROFILES=sync`).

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
