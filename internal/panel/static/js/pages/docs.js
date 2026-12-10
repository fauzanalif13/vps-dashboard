import { h, icon, btn } from '../ui.js';

// Dokumentasi: satu halaman statis berisi tutorial lengkap VPS Dashboard.
// Bagian-bagian memakai id agar tombol daftar isi bisa scroll ke sana.

const code = (t) => h('code', null, t);
const pre = (t) => h('pre', null, t);
const p = (...kids) => h('p', null, ...kids);
const li = (...kids) => h('li', null, ...kids);
const ul = (...kids) => h('ul', null, ...kids);

const sec = (id, title, ...kids) => h('section', { class: 'card flat doc', id: 'doc-' + id, style: { marginTop: '16px', scrollMarginTop: '16px' } },
  h('h2', null, title), ...kids);

const h3 = (t) => h('h3', null, t);

const table = (heads, rows) => h('table', null,
  h('thead', null, h('tr', null, heads.map((x) => h('th', null, x)))),
  h('tbody', null, rows.map((r) => h('tr', null, r.map((x) => h('td', null, x))))));

export default function docs(el, ctx) {
  const SECTIONS = [
    ['mulai', 'Mulai & peran'],
    ['ringkasan', 'Ringkasan'],
    ['terminal', 'Terminal'],
    ['terminal-model', 'Memilih model di Terminal'],
    ['airouter', 'AI Router & model'],
    ['usage', 'Pemakaian AI'],
    ['files', 'File'],
    ['clean', 'Cleaning'],
    ['db', 'Database'],
    ['backup', 'Backup'],
    ['docker', 'Docker'],
    ['activity', 'Aktivitas'],
    ['settings', 'Pengaturan'],
    ['sync', 'Sync & deploy'],
    ['trouble', 'Troubleshooting'],
    ['security', 'Keamanan'],
  ];

  const jump = (id) => () => document.getElementById('doc-' + id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });

  el.append(
    h('div', { class: 'head' },
      h('h1', { class: 'display md' }, 'Dokumen', h('em', null, 'tasi.')),
      h('div', { class: 'chips' }, h('span', { class: 'chip' }, icon('file', 15), 'Panduan lengkap'))),
    h('p', { class: 'sub' }, 'Semua yang bisa dilakukan VPS Dashboard ini, dari terminal dan model AI sampai file, database, backup, dan pemecahan masalah.'),
    h('div', { class: 'card flat' },
      h('div', { class: 'cardhead' }, h('h2', null, 'Daftar isi')),
      h('div', { style: { display: 'flex', flexWrap: 'wrap', gap: '8px' } },
        SECTIONS.map(([id, label]) => btn(label, { sm: true, onclick: jump(id) })))),

    sec('mulai', 'Mulai & peran',
      p('Dashboard ini hanya terbuka lewat Tailscale. Alamatnya ', code('http://tamalanrea:24817'), ' (atau ', code('https://vpsdash.<tailnet>.ts.net'), ' bila nama tailscale diaktifkan). Tidak ada port yang terbuka ke internet.'),
      h3('Pertama kali'),
      ul(
        li('Saat panel baru dipasang dan belum ada admin, token setup dicetak di ', code('docker logs vpsdash_panel'), ' dan disimpan di volume panel (', code('/var/lib/vpsdash-panel/setup-token'), ').'),
        li('Buka dashboard, masukkan token itu, lalu buat akun admin pertama.'),
        li('Tambahkan pengguna lain di ', h('b', null, 'Pengaturan → Pengguna'), '.'),
      ),
      h3('Peran'),
      table(['Peran', 'Bisa apa'], [
        ['Viewer', 'Melihat ringkasan, Docker, AI Router, dan Dokumentasi.'],
        ['Operator', 'Semua viewer, ditambah File, Cleaning, Database, Backup, switch AI router, dan melihat pemakaian AI.'],
        ['Admin', 'Semua operator, ditambah Terminal, Aktivitas, kelola pengguna, mengubah model Claude Code, dan pengaturan panel.'],
      ]),
      h3('Keamanan akun'),
      p('Ganti kata sandi, aktifkan 2FA, dan cabut sesi login lama di ', h('b', null, 'Pengaturan → Akun'), '. Sesi login disimpan sebagai cookie httpOnly; login berulang yang salah akan diperlambat otomatis.')),

    sec('ringkasan', 'Ringkasan',
      p('Halaman ', h('b', null, 'Ringkasan'), ' memberi gambaran cepat kondisi VPS:'),
      ul(
        li(h('b', null, 'Kesehatan server'), ': status container dan layanan penting.'),
        li(h('b', null, '24 jam'), ': grafik CPU, RAM, load, jaringan, dan disk.'),
        li(h('b', null, 'Spesifikasi'), ': CPU, RAM, kernel, dan sistem operasi.'),
        li(h('b', null, 'Proses & I/O'), ': proses yang paling banyak memakai CPU/memori, ditambah laju baca/tulis disk.'),
        li(h('b', null, 'Penyimpanan'), ': kapasitas tiap mount dan sisa ruang.'),
      ),
      p('Semua angka diambil dari agent yang membaca host, bukan dari container panel, jadi tidak mengganggu layanan yang berjalan.')),

    sec('terminal', 'Terminal',
      p('Halaman Terminal menjalankan shell asli di VPS sebagai user login Anda — sama seperti SSH, termasuk akses ke ', code('~/'), ', Docker, dan Claude Code.'),
      h3('Tab'),
      ul(
        li(h('b', null, 'Shell'), ' membuka shell baru; ', h('b', null, 'Claude Code'), ' membuka Claude Code (dan kembali ke shell setelah keluar).'),
        li('Tab bisa ditarik untuk diurutkan, klik tengah untuk menutup, dan tombol × untuk menghentikan sesi beserta prosesnya.'),
        li('Tombol kisi di kanan bawah memindahkan tab ke samping (vertikal) atau kembali ke atas (horizontal).'),
        li('Tombol layar penuh memperbesar terminal.'),
        li('Sesi tetap berjalan walau halaman ditutup; buka lagi untuk melanjutkan (layar diputar ulang dari buffer).'),
        li('Maksimal 16 sesi aktif; sesi yang sudah selesai tetap terlihat sebentar supaya bisa dibaca.'),
      ),
      h3('Menyalin, menempel, dan upload'),
      ul(
        li('Pilih teks lalu tekan ', code('Cmd/Ctrl+C'), ', atau tombol ', h('b', null, 'Salin'), '.'),
        li('Tempel dengan ', code('Cmd/Ctrl+V'), ' atau tombol ', h('b', null, 'Tempel'), '.'),
        li('Tarik gambar/file ke terminal (atau tempel gambar) untuk mengunggahnya; path file otomatis diketik ke sesi.'),
        li('Di ponsel, baris tombol Esc, Tab, Ctrl+C, dan panah tersedia di bawah terminal.'),
      ),
      h3('Hal yang perlu diingat'),
      ul(
        li('Terminal berjalan dengan hak user login, bukan sandbox. Perintah yang ditempel dari sumber tidak dikenal bisa mengubah server — periksa dulu.'),
        li('Menutup tab yang masih hidup meminta konfirmasi karena proses di dalamnya akan dihentikan.'),
        li('Kalau layanan terminal diperbarui (', code('deploy/term/install.sh'), '), semua sesi berakhir.'),
      )),

    sec('terminal-model', 'Memilih model di Terminal',
      p('Di kanan bawah terminal ada dua tombol: ', h('b', null, 'Provider'), ' dan ', h('b', null, 'Model'), '. Ini setara memilih model di aplikasi Claude: pilihan berlaku untuk ', h('b', null, 'tab Claude Code berikutnya'), ', bukan mengubah semua sesi.'),
      ul(
        li('Klik tombol Provider untuk memilih Claude, DeepSeek, Gemini, atau Otomatis. Hanya provider yang sudah diisi API key-nya di OmniRoute yang muncul.'),
        li('Klik tombol Model di sebelahnya untuk memilih model dari provider itu.'),
        li('Klik ', h('b', null, 'Claude Code'), ' — tab baru dijalankan sebagai ', code('claude --model <model>'), '. Tab itu memakai model tersebut selama hidupnya.'),
        li('Pilihan ', h('b', null, 'default'), ' mengikuti setelan global di halaman AI Router / ', code('~/.claude/settings.json'), '.'),
        li('Sesi yang sedang berjalan tidak berubah. Untuk berganti di tengah sesi, buka tab Claude Code baru dengan model yang diinginkan, atau ketik ', code('/model'), ' di dalam Claude Code.'),
        li('Pilihan terakhir diingat di browser ini, jadi tab berikutnya memakai model yang sama sampai diganti.'),
      ),
      p('Model yang benar-benar dipakai juga tampil di statusline Claude Code (baris paling bawah) dan badge model di terminal — keduanya membaca catatan router, jadi tetap akurat saat memakai ', code('auto'), '.'),

      h3('Menambah model/provider'),
      p('Kalau model yang dicari belum ada, buka dashboard OmniRoute di ', code('http://tamalanrea:20128'), ', tambahkan provider/akun/model di sana, lalu muat ulang halaman Terminal atau AI Router. Menambah model adalah satu-satunya hal yang masih perlu dilakukan di OmniRoute.')),

    sec('airouter', 'AI Router & model',
      p('Halaman ', h('b', null, 'AI Router'), ' mengelola router AI di ', code(':20128'), '. 9router dan OmniRoute memakai alamat yang sama, jadi hanya satu yang berjalan.'),
      h3('Router aktif'),
      ul(
        li('Kartu router menunjukkan mana yang berjalan dan tombol pindah (operator).'),
        li('Saat pindah, permintaan AI yang sedang berjalan terputus. Aplikasi yang memakai router perlu API key dari router yang aktif.'),
        li('Tombol ', h('b', null, 'Buka dashboard router'), ' membuka UI OmniRoute/9router untuk mengelola provider, akun, dan model.'),
      ),
      h3('Model Claude Code (global)'),
      ul(
        li('Klik tombol Provider lalu tombol Model, kemudian ', h('b', null, 'Simpan model'), ' (admin). Hanya provider yang sudah diisi API key-nya yang muncul. Ini menulis ', code('ANTHROPIC_MODEL'), ' di ', code('~/.claude/settings.json'), '.'),
        li('Berlaku untuk sesi Claude Code baru; sesi berjalan tidak berubah.'),
        li('Untuk memilih model khusus satu tab tanpa mengubah global, gunakan tombol Provider/Model di halaman Terminal.'),
        li('Pilihan ', h('b', null, 'Otomatis'), ' membiarkan router memilih model per permintaan (memakai kombinasi model di OmniRoute).'),
      ),
      h3('Kalau pindah ke 9router'),
      p('Daftar model dan pemakaian di halaman ini membaca OmniRoute. Saat 9router aktif, API key Claude Code harus diganti ke key 9router; kalau tidak, permintaan AI dan daftar model akan gagal.')),

    sec('usage', 'Pemakaian AI',
      p('Kartu ', h('b', null, 'Pemakaian AI'), ' merangkum trafik router untuk 24 jam, 7 hari, atau 30 hari:'),
      ul(
        li('Jumlah permintaan dan error per provider dan model.'),
        li('Token masuk, keluar, dan cache.'),
        li('Rata-rata durasi dan waktu terakhir dipakai.'),
      ),
      p('Angka diambil dari catatan request OmniRoute (', code('~/ai-router/omniroute-data/call_logs'), '). Trafik 9router tidak dihitung di sini. Hanya operator dan admin yang bisa melihatnya.')),

    sec('files', 'File',
      p('File manager membuka folder host yang sudah ditentukan: ', h('b', null, 'Home'), ' (', code('/home/tamalanrea'), '), ', h('b', null, 'Docker volumes'), ', dan ', h('b', null, 'Sertifikat'), '. Dua yang terakhir hanya-baca.'),
      ul(
        li('Buat folder/file, unggah, unduh, ganti nama, salin, pindahkan, hapus, ubah izin (chmod), kompres (tar.gz/zip), dan ekstrak.'),
        li('Editor teks untuk file hingga 2 MB; file yang lebih besar harus diunduh.'),
        li('Pencarian nama file di dalam folder; tampilkan file tersembunyi lewat tombol di kepala halaman.'),
        li('Perubahan file dan operasi sensitif dicatat di Aktivitas.'),
      ),
      p('Jangan menyimpan rahasia di tempat yang bisa dibaca semua pengguna dashboard. File ', code('.env'), ' dan kunci privat sebaiknya tetap di folder dengan izin ketat.')),

    sec('clean', 'Cleaning',
      p('Halaman Cleaning mencari hal yang bisa dibuang dan menampilkan besarannya sebelum Anda memutuskan. Tidak ada yang dihapus tanpa konfirmasi.'),
      table(['Kategori', 'Isi'], [
        ['Docker', 'Image menggantung, build cache, container berhenti, volume tak terpakai.'],
        ['Cache & berkas', 'apt cache/lists, cache npm, cache user, trash, file sementara, upload lama, log.'],
        ['Berkas terbesar', 'Daftar file paling besar supaya mudah ditelusuri.'],
      ]),
      p('Periksa daftar dengan teliti. Penghapusan bersifat permanen. Untuk Docker, hentikan layanan yang tidak dipakai dulu agar tidak ada container aktif yang ikut terpengaruh.')),

    sec('db', 'Database',
      p('Halaman Database menemukan container Postgres di Docker dan membuka isinya:'),
      ul(
        li('Daftar database dan tabel, lihat struktur, serta jalankan query SQL.'),
        li('Query berjalan ', h('b', null, 'read-only'), ' secara default; penulisan hanya aktif bila diizinkan di Pengaturan (admin).'),
        li('Batas aman: timeout 30 detik dan maksimal 1000 baris per query.'),
        li('Tombol dump menghasilkan ', code('.sql.gz'), ' untuk diunduh.'),
      ),
      p('Database produksi sebaiknya diperiksa dengan query sederhana. Untuk perubahan besar, buat backup dulu.')),

    sec('backup', 'Backup',
      p('Backup bisa berupa database Postgres atau folder (tar.gz).'),
      ul(
        li('Buat jadwal: ', h('b', null, 'off'), ', harian, atau mingguan, dengan jam dan jumlah salinan yang disimpan (retention).'),
        li('Jalankan manual kapan saja; hasilnya muncul di daftar file backup dan bisa diunduh.'),
        li('File backup disimpan di folder backup yang dikonfigurasi (default ', code('/home/tamalanrea/backups/vpsdash'), ').'),
      ),
      h3('Restore'),
      p('Unduh file backup, lalu pulihkan saat lalu lintas sedang sepi. Untuk Postgres, ekstrak ', code('.sql.gz'), ' lalu jalankan isinya dengan ', code('psql'), ' ke database tujuan; untuk folder, ekstrak arsipnya ke lokasi semula. Uji restore di database/folder percobaan lebih dulu.')),

    sec('docker', 'Docker',
      p('Halaman Docker menampilkan container, image, volume, dan network.'),
      ul(
        li('Aksi container: start, stop, restart, pause/unpause.'),
        li('Lihat log terakhir dan detail (inspect) lewat drawer.'),
        li('Image: hapus image, hapus image menggantung, bersihkan build cache.'),
      ),
      p('Container panel/agent/sync milik dashboard ini sebaiknya tidak dihentikan dari sini kecuali Anda sedang memperbaikinya — dashboard bisa ikut mati.')),

    sec('activity', 'Aktivitas',
      p('Setiap aksi yang mengubah atau membuka data sensitif dicatat: siapa, dari IP mana, aksi apa, target, dan hasilnya. Catatan disusun berantai (hash) supaya perubahan riwayat bisa dideteksi.'),
      p('Gunakan halaman ini untuk menjawab “siapa yang menghapus file/container ini?” atau memeriksa percobaan akses yang ditolak.')),

    sec('settings', 'Pengaturan',
      ul(
        li(h('b', null, 'Akun'), ': ganti kata sandi, tema terang/gelap, aktifkan 2FA, lihat dan cabut sesi login.'),
        li(h('b', null, 'Pengguna'), ': tambah pengguna, ubah peran, reset kata sandi, nonaktifkan akun (admin).'),
        li(h('b', null, 'Peran'), ': viewer, operator, admin — lihat bagian Mulai & peran.'),
        li(h('b', null, 'Panel'), ': nama server, host yang diterima, dan opsi tampilan. Perubahan sensitif meminta konfirmasi.'),
      ),
      p('Terapkan prinsip hak paling kecil: beri viewer untuk yang hanya perlu melihat, operator untuk yang mengelola file/backup, admin hanya untuk yang benar-benar perlu.')),

    sec('sync', 'Sync & deploy',
      p('Folder proyek dashboard ini disinkronkan otomatis dengan GitHub oleh container ', code('vpsdash_sync'), ':'),
      ul(
        li('Perubahan lokal di-commit dan di-push setelah tidak ada tulisan selama beberapa detik.'),
        li('Perubahan dari GitHub di-fetch dan di-rebase otomatis.'),
        li('Kalau kode dashboard berubah, image dibangun ulang dan container diganti; bila build/test gagal, versi lama tetap berjalan.'),
        li('File rahasia (', code('.env'), ', kunci privat, token) tidak ikut di-push.'),
      ),
      p('Pantau dengan ', code('docker logs -f vpsdash_sync'), '. Log akan menyebut commit dan hasil build.'),
      h3('Layanan terminal'),
      p('Binary terminal berjalan sebagai systemd user service dan tidak ikut diganti oleh sync container. Setelah kode terminal berubah, jalankan ', code('~/vps-dashboard/deploy/term/install.sh'), ' — ini akan ', h('b', null, 'mengakhiri semua sesi terminal'), ' yang sedang terbuka.')),

    sec('trouble', 'Troubleshooting',
      table(['Gejala', 'Yang dicek'], [
        ['Dashboard tidak bisa dibuka', 'Pastikan perangkat ada di tailnet yang sama; cek ' + 'docker ps' + ' (vpsdash_forward, vpsdash_panel) dan port 24817.'],
        ['Halaman Terminal: layanan belum berjalan', 'Jalankan systemctl --user status vpsdash-term; pasang ulang dengan deploy/term/install.sh (mengakhiri sesi).'],
        ['Daftar model AI kosong / error', 'Pastikan router aktif (Ai Router), panel ikut network ai-router_default, dan API key di ~/.claude/settings.json cocok dengan router. Cek docker logs vpsdash_panel.'],
        ['Pemakaian AI kosong', 'Belum ada request pada rentang itu, atau router yang aktif adalah 9router (log berbeda).'],
        ['Statusline Claude tidak muncul', 'Pastikan statusLine ada di ~/.claude/settings.json dan python3 tersedia; mulai sesi Claude Code baru.'],
        ['Build dashboard gagal', 'Lihat docker logs vpsdash_sync; jalankan go test ./... dan docker compose build untuk melihat error. Versi lama tetap jalan.'],
        ['Lupa kata sandi / 2FA hilang', 'Pulihkan dari backup panel-data atau buat pengguna admin baru lewat prosedur pemulihan panel; jangan menghapus volume panel-data.'],
        ['Router tidak merespons', 'cd ~/ai-router && ./switch.sh untuk melihat status; docker logs omniroute (atau 9router).'],
      ]),
      h3('Perintah yang sering dipakai'),
      pre('docker ps\ndocker logs --tail 100 vpsdash_panel\ndocker logs --tail 100 vpsdash_agent\ndocker logs --tail 100 vpsdash_sync\nsystemctl --user status vpsdash-term\ncd ~/ai-router && ./switch.sh\ncd ~/vps-dashboard && go test ./...  # di container build')),

    sec('security', 'Keamanan',
      ul(
        li('Dashboard hanya untuk tailnet. Jangan meneruskan port 24817 atau 20128 ke internet.'),
        li('Gunakan peran paling kecil; admin hanya untuk pemilik/operator tepercaya.'),
        li('Aktifkan 2FA pada akun admin.'),
        li('Simpan rahasia di file dengan izin ketat (600) dan jangan menaruhnya di folder yang bisa diunduh viewer.'),
        li('Periksa halaman Aktivitas secara berkala untuk aksi yang tidak Anda kenali.'),
        li('Backup rutin, dan uji restore sebelum benar-benar dibutuhkan.'),
      ),
      p('Kalau ada akses yang mencurigakan, cabut sesi login di Pengaturan, ganti kata sandi, lalu periksa Aktivitas dan log container.')),
  );
}
