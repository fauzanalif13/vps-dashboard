// Komponen/menu dashboard yang bisa dipilih saat pemasangan.
// ID harus sama dengan yang dipakai panel (internal/panel/features.go) dan
// menu sidebar di frontend (internal/panel/static/js/app.js).
export const SELECTABLE_FEATURES = [
  { id: 'notify', label: 'Notifikasi', desc: 'Notifikasi WhatsApp, kategori, penerima, bot WA' },
  { id: 'monitor', label: 'Source Monitoring', desc: 'Riwayat resource 1 jam–30 hari, insight, laporan PDF' },
  { id: 'docker', label: 'Docker', desc: 'Container, image, volume, network' },
  { id: 'files', label: 'Berkas', desc: 'File manager: buka, edit, upload, unduh, hapus' },
  { id: 'clean', label: 'Pembersihan', desc: 'Analisis disk dan pembersihan cache/log' },
  { id: 'db', label: 'Database', desc: 'Postgres: database, tabel, query, dump' },
  { id: 'backups', label: 'Backup', desc: 'Jadwal & backup manual database/folder' },
  { id: 'restore', label: 'Pulihkan', desc: 'Pulihkan backup database/folder/arsip lengkap' },
  { id: 'terminal', label: 'Terminal', desc: 'Shell + sesi Claude Code (systemd user service)' },
  { id: 'airouter', label: 'AI Router', desc: 'Kelola OmniRoute, pilih model Claude Code' },
  { id: 'activity', label: 'Aktivitas', desc: 'Audit log berantai SHA-256' },
  { id: 'docs', label: 'Dokumentasi', desc: 'Panduan singkat di dalam aplikasi' },
];

// Menu inti yang tidak bisa dilepas.
export const CORE_FEATURES = [
  { id: 'overview', label: 'Ringkasan' },
  { id: 'settings', label: 'Pengaturan' },
];

const IDS = SELECTABLE_FEATURES.map((f) => f.id);

export function defaultFeatures({ terminalAvailable = true } = {}) {
  return IDS.filter((id) => id !== 'terminal' || terminalAvailable);
}

// Menerima string dipisah koma atau array. "all"/kosong tidak dipakai di sini:
// string kosong berarti tidak ada komponen opsional; "core"/"none"/"minimal"
// juga berarti hanya menu inti.
export function normalizeFeatureList(input) {
  let parts;
  if (Array.isArray(input)) parts = input;
  else parts = String(input || '').split(',');
  const wanted = new Set();
  for (const raw of parts) {
    const id = String(raw).trim().toLowerCase();
    if (!id) continue;
    if (id === 'all') return [...IDS];
    if (id === 'core' || id === 'none' || id === 'minimal') continue;
    if (IDS.includes(id)) wanted.add(id);
  }
  return IDS.filter((id) => wanted.has(id));
}

// Nilai yang ditulis ke .env (VD_FEATURES). Daftar kosong ditulis "core" agar
// tidak tertukar dengan nilai kosong = semua komponen pada instalasi lama.
export function formatFeatureList(list) {
  const norm = normalizeFeatureList(list);
  return norm.length ? norm.join(',') : 'core';
}

export function featureLabel(id) {
  return SELECTABLE_FEATURES.find((f) => f.id === id)?.label || id;
}
