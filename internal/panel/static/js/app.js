import { h, clear, icon, btn, api, toast, fail, setUnauthorized, ROLE_LABEL, can, closeOverlays } from './ui.js';
import { t, getLang, setLang, titleParts } from './i18n.js';
import monitor from './pages/monitor.js';
import overview from './pages/overview.js';
import docker from './pages/docker.js';
import files from './pages/files.js';
import databases from './pages/db.js';
import backups from './pages/backups.js';
import restore from './pages/restore.js';
import activity from './pages/activity.js';
import settings from './pages/settings.js';
import terminal from './pages/terminal.js';
import airouter from './pages/airouter.js';
import clean from './pages/clean.js';
import docs from './pages/docs.js';
import notifyPage from './pages/notify.js';
import assistantPage from './pages/assistant.js';

const root = document.getElementById('root');
const AUTHOR = 'Fauzan Alif Anwar';
const state = { user: null, features: null, cleanup: null, collapsed: localStorage.getItem('vd.collapsed') === '1' };

// Komponen yang dipilih saat pemasangan (VD_FEATURES). Menu yang tidak
// dipilih tidak muncul di sidebar dan rutenya dialihkan ke Ringkasan.
const featureOn = (id) => {
  if (id === 'overview' || id === 'settings') return true;
  if (!Array.isArray(state.features)) return true;
  return state.features.includes(id);
};

const NAV = [
  ['Platform', [
    ['overview', 'Ringkasan', 'grid', 'viewer', overview],
    ['notify', 'Notifikasi', 'bell', 'viewer', notifyPage],
    ['assistant', 'AI Assistant', 'sparkles', 'admin', assistantPage],
    ['monitor', 'Source Monitoring', 'monitor', 'viewer', monitor],
    ['docker', 'Docker', 'box', 'viewer', docker],
    ['files', 'Berkas', 'folder', 'operator', files],
    ['clean', 'Pembersihan', 'broom', 'operator', clean],
    ['db', 'Database', 'db', 'operator', databases],
    ['terminal', 'Terminal', 'terminal', 'admin', terminal],
    ['airouter', 'AI Router', 'network', 'viewer', airouter],
  ]],
  ['Data', [
    ['backups', 'Backup¦menu', 'archive', 'operator', backups],
    ['restore', 'Pulihkan¦menu', 'restore', 'admin', restore],
  ]],
  ['Admin', [
    ['activity', 'Aktivitas', 'activity', 'admin', activity],
    ['docs', 'Dokumentasi', 'file', 'viewer', docs],
    ['settings', 'Pengaturan', 'settings', 'viewer', settings],
  ]],
];

function setTheme(t) {
  document.documentElement.dataset.theme = t === 'light' ? 'light' : 'dark';
  const m = document.getElementById('themecolor');
  if (m) m.setAttribute('content', t === 'light' ? '#e9e6dd' : '#0e0e10');
}

// ---------- PWA ----------

if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => { navigator.serviceWorker.register('/sw.js').catch(() => {}); });
}

// Offline/online banner: on a phone the tailnet drops often (sleep, wifi<->LTE).
const netBar = h('div', { class: 'netbar', role: 'status', hidden: true }, t('Tidak ada koneksi. Menunggu jaringan/Tailscale…'));
document.body.appendChild(netBar);
const syncNet = () => { netBar.hidden = navigator.onLine; };
window.addEventListener('online', () => { syncNet(); if (state.user) route(); });
window.addEventListener('offline', syncNet);
syncNet();

// Install prompt (Android/Chrome). iOS has no prompt: Share > Add to Home Screen.
let installEvt = null;
window.addEventListener('beforeinstallprompt', (e) => { e.preventDefault(); installEvt = e; });
window.addEventListener('appinstalled', () => { installEvt = null; });

// Route: #/page/rest?query
function parseRoute() {
  const raw = location.hash.replace(/^#\/?/, '');
  const [pathPart, qs] = raw.split('?');
  const parts = pathPart.split('/').filter(Boolean).map(decodeURIComponent);
  return { page: parts[0] || 'overview', rest: parts.slice(1), query: new URLSearchParams(qs || '') };
}

export function go(hash) { location.hash = hash; }

// ---------- Sign in, setup, enrolment ----------

function authShell(...kids) {
  return h('div', { class: 'auth' }, h('div', { class: 'card authcard' },
    h('div', { class: 'authtop' }, h('div', { class: 'brand', style: { padding: 0 } }, h('img', { src: '/assets/logo.svg', alt: '' }), h('div', null, h('b', null, 'VPS Dashboard'), h('small', null, t('Panel server pribadi')))), langSwitch()),
    ...kids,
    h('div', { class: 'authfoot' }, t('Selamat datang di VPS Dashboard'), ' · by ', h('b', null, AUTHOR))));
}

function errorLine() { return h('p', { class: 'bad', role: 'alert', hidden: true, style: { margin: 0, fontWeight: 700 } }); }
function showErr(el, msg) { el.textContent = msg; el.hidden = !msg; }

function renderLogin() {
  rerenderAuth = renderLogin;
  setTheme(localStorage.getItem('vd.theme') || 'dark');
  const user = h('input', { class: 'field', name: 'username', autocomplete: 'username', required: true, autocapitalize: 'off', spellcheck: 'false' });
  const pass = h('input', { class: 'field', name: 'password', type: 'password', autocomplete: 'current-password', required: true });
  const code = h('input', { class: 'field codein', name: 'code', inputmode: 'numeric', autocomplete: 'one-time-code', maxlength: 6, pattern: '[0-9 ]*', placeholder: '••••••' });
  const err = errorLine();
  const submit = btn(t('Masuk'), { kind: 'primary', icon: 'arrow', type: 'submit' });
  const form = h('form', { class: 'form', onsubmit: async (e) => {
    e.preventDefault();
    submit.disabled = true;
    showErr(err, '');
    try {
      const r = await api('/api/login', { method: 'POST', body: { username: user.value.trim(), password: pass.value, code: code.value } });
      if (r.enroll) return renderEnroll(r.enroll, t('Akun ini belum punya aplikasi autentikator.'));
      if (r.needCode) { showErr(err, t('Masukkan kode 6 angka dari aplikasi autentikator.')); code.focus(); return; }
      state.user = r.user;
      start();
    } catch (ex) { showErr(err, ex.message); code.value = ''; } finally { submit.disabled = false; }
  } },
  h('label', { class: 'lbl' }, t('Nama pengguna'), user),
  h('label', { class: 'lbl' }, t('Password'), pass),
  h('label', { class: 'lbl' }, t('Kode autentikator'), code, h('span', { class: 'hint' }, t('Dari Google Authenticator, Aegis, 1Password, dsb.'))),
  err, submit);
  const [t1, t2] = titleParts(t('Masuk |dulu.'));
  clear(root, authShell(h('h1', { class: 'display' }, t1, h('em', null, t2)), form));
  user.focus();
}

function renderSetup() {
  rerenderAuth = renderSetup;
  setTheme('dark');
  const token = h('input', { class: 'field mono', autocomplete: 'off', spellcheck: 'false', required: true });
  const user = h('input', { class: 'field', autocomplete: 'username', required: true, autocapitalize: 'off', spellcheck: 'false', value: 'admin' });
  const pass = h('input', { class: 'field', type: 'password', autocomplete: 'new-password', required: true, minlength: 10 });
  const pass2 = h('input', { class: 'field', type: 'password', autocomplete: 'new-password', required: true });
  const err = errorLine();
  const submit = btn(t('Buat admin'), { kind: 'primary', icon: 'arrow', type: 'submit' });
  const form = h('form', { class: 'form', onsubmit: async (e) => {
    e.preventDefault();
    if (pass.value !== pass2.value) return showErr(err, t('Kedua password tidak sama.'));
    submit.disabled = true;
    try {
      const r = await api('/api/setup', { method: 'POST', body: { token: token.value.trim(), username: user.value.trim(), password: pass.value } });
      renderEnroll(r.enroll, t('Admin dibuat. Langkah terakhir: pasang autentikator.'));
    } catch (ex) { showErr(err, ex.message); } finally { submit.disabled = false; }
  } },
  h('p', { class: 'muted', style: { margin: 0 } }, t('Belum ada admin. Token setup ada di log container: '), h('code', null, 'docker logs vpsdash_panel')),
  h('label', { class: 'lbl' }, t('Token setup'), token),
  h('label', { class: 'lbl' }, t('Nama pengguna admin'), user),
  h('label', { class: 'lbl' }, t('Password'), pass, h('span', { class: 'hint' }, t('Minimal 10 karakter.'))),
  h('label', { class: 'lbl' }, t('Ulangi password'), pass2),
  err, submit);
  const [t1, t2] = titleParts(t('Mulai |di sini.'));
  clear(root, authShell(h('h1', { class: 'display' }, t1, h('em', null, t2)), form));
  token.focus();
}

function renderEnroll(en, lead) {
  rerenderAuth = () => renderEnroll(en, lead);
  const code = h('input', { class: 'field codein', inputmode: 'numeric', autocomplete: 'one-time-code', maxlength: 6, required: true, placeholder: '••••••' });
  const err = errorLine();
  const submit = btn(t('Aktifkan & masuk'), { kind: 'primary', icon: 'check', type: 'submit' });
  const form = h('form', { class: 'form', onsubmit: async (e) => {
    e.preventDefault();
    submit.disabled = true;
    try {
      const r = await api('/api/enroll', { method: 'POST', body: { ticket: en.ticket, code: code.value } });
      state.user = r.user;
      toast(t('Autentikator aktif.'));
      start();
    } catch (ex) { showErr(err, ex.message); if (ex.status === 410) setTimeout(boot, 1500); } finally { submit.disabled = false; }
  } },
  h('p', { class: 'muted', style: { margin: 0 } }, lead, ' ', t('Pindai QR ini dengan aplikasi autentikator, lalu masukkan kodenya.')),
  en.qr ? h('img', { class: 'qr', src: en.qr, alt: t('Kode QR autentikator') }) : null,
  h('details', null, h('summary', { class: 'muted', style: { cursor: 'pointer' } }, t('Tidak bisa memindai? Masukkan kunci manual')), h('p', { class: 'secret' }, en.secret)),
  h('label', { class: 'lbl' }, t('Kode 6 angka'), code),
  err, submit);
  const [t1, t2] = titleParts(t('Pasang |2FA.'));
  clear(root, authShell(h('h1', { class: 'display' }, t1, h('em', null, t2)), form));
  code.focus();
}

// ---------- Shell ----------

let shell = null;
let rerenderAuth = null;

// EN/ID switch. The whole interface is built from t() at render time, so a
// switch only has to rebuild the current screen.
function langSwitch() {
  const mk = (code) => h('button', { type: 'button', class: getLang() === code ? 'on' : '', 'aria-pressed': String(getLang() === code), title: code === 'id' ? 'Bahasa Indonesia' : 'English', onclick: () => {
    if (getLang() === code) return;
    setLang(code);
    netBar.textContent = t('Tidak ada koneksi. Menunggu jaringan/Tailscale…');
    if (state.user) { shell = null; route(); } else if (rerenderAuth) rerenderAuth(); else boot();
  } }, code.toUpperCase());
  return h('div', { class: 'langsw', role: 'group', 'aria-label': t('Bahasa') }, mk('id'), mk('en'));
}

function buildShell() {
  const u = state.user;
  const pageEl = h('div', { class: 'page', id: 'page' });
  const navEls = {};
  const side = h('nav', { class: 'side', 'aria-label': t('Menu utama') },
    h('a', { class: 'brand', href: '#/overview' }, h('img', { src: '/assets/logo.svg', alt: '' }), h('div', null, h('b', null, 'VPS Dashboard'), h('small', { id: 'srvname' }, t('Panel server')))),
    NAV.map(([label, items]) => {
      const vis = items.filter((it) => can(u, it[3]) && featureOn(it[0]));
      if (!vis.length) return null;
      return [h('div', { class: 'navlabel' }, t(label)), vis.map(([id, name, ic]) => (navEls[id] = h('a', { class: 'nav', href: '#/' + id, title: t(name) }, icon(ic, 19), h('span', null, t(name)))))];
    }),
    h('div', { class: 'sidefoot', title: 'by ' + AUTHOR },
      h('span', { class: 'wm' }, '◆ by ', h('b', null, AUTHOR)),
      h('span', { class: 'wmsub' }, t('Pembuat dashboard'))));
  const menuWrap = h('div', { class: 'rel' });
  let menuOpen = false;
  const closeMenu = () => { menuOpen = false; menuWrap.querySelector('.menu')?.remove(); document.removeEventListener('click', outside); };
  const outside = (e) => { if (!menuWrap.contains(e.target)) closeMenu(); };
  const theme = document.documentElement.dataset.theme;
  const pill = h('button', { class: 'userpill', type: 'button', 'aria-haspopup': 'menu', onclick: () => {
    if (menuOpen) return closeMenu();
    menuOpen = true;
    const dark = document.documentElement.dataset.theme !== 'light';
    menuWrap.appendChild(h('div', { class: 'menu', role: 'menu' },
      h('div', { class: 'info' }, t('Masuk sebagai '), h('b', null, u.username), ' · ', ROLE_LABEL[u.role]),
      h('button', { role: 'menuitem', onclick: async () => {
        const t = dark ? 'light' : 'dark';
        setTheme(t); localStorage.setItem('vd.theme', t); closeMenu();
        try { await api('/api/account/theme', { method: 'POST', body: { theme: t } }); state.user.theme = t; } catch (e) { fail(e); }
      } }, icon(dark ? 'sun' : 'moon', 18), dark ? t('Mode terang') : t('Mode gelap')),
      installEvt && h('button', { role: 'menuitem', onclick: async () => {
        closeMenu();
        const ev = installEvt; installEvt = null;
        try { await ev.prompt(); } catch { /* ignore */ }
      } }, icon('download', 18), t('Pasang aplikasi')),
      h('a', { role: 'menuitem', href: '#/settings/account', onclick: closeMenu }, icon('user', 18), t('Akun saya')),
      h('div', { class: 'sep' }),
      h('button', { role: 'menuitem', onclick: logout }, icon('logout', 18), t('Keluar'))));
    setTimeout(() => document.addEventListener('click', outside));
  } }, h('span', { class: 'dot ok' }), h('span', { class: 'uname' }, u.username), h('span', { class: 'avatar' }, u.username.slice(0, 1)));
  menuWrap.appendChild(pill);
  void theme;

  const app = h('div', { class: 'app' + (state.collapsed ? ' collapsed' : '') });
  const scrim = h('div', { class: 'scrim', hidden: true, onclick: () => { app.classList.remove('open'); scrim.hidden = true; } });
  const toggle = h('button', { class: 'iconbtn', type: 'button', title: t('Buka/tutup menu'), 'aria-label': t('Buka/tutup menu'), onclick: () => {
    if (window.matchMedia('(max-width: 900px)').matches) { app.classList.add('open'); scrim.hidden = false; return; }
    state.collapsed = !state.collapsed;
    localStorage.setItem('vd.collapsed', state.collapsed ? '1' : '0');
    app.classList.toggle('collapsed', state.collapsed);
  } }, icon('sidebar', 20));
  const main = h('main', { class: 'main' }, h('header', { class: 'top' }, toggle, h('div', { class: 'spacer' }), langSwitch(), menuWrap), pageEl);
  // Bottom tab bar for phones: the five pages used most, plus "Lainnya"
  // which opens the full menu drawer.
  const TABS = [['overview', 'Ringkasan', 'grid'], ['monitor', 'Source Monitoring', 'monitor'], ['docker', 'Docker', 'box'], ['terminal', 'Terminal', 'terminal']];
  const tabEls = {};
  const tabbar = h('nav', { class: 'tabbar', 'aria-label': t('Navigasi cepat') },
    TABS.filter(([id]) => navEls[id] && featureOn(id)).map(([id, name, ic]) => (tabEls[id] = h('a', { class: 'tab', href: '#/' + id }, icon(ic, 22), h('span', null, id === 'monitor' ? t('Monitoring') : t(name))))),
    h('button', { class: 'tab', type: 'button', onclick: () => { app.classList.add('open'); scrim.hidden = false; } }, icon('menu', 22), h('span', null, t('Menu'))));
  app.append(side, scrim, main, tabbar);
  side.addEventListener('click', (e) => { if (e.target.closest('a')) { app.classList.remove('open'); scrim.hidden = true; } });
  clear(root, app);
  return { pageEl, navEls, tabEls };
}

async function logout() {
  try { await api('/api/logout', { method: 'POST', body: {} }); } catch { /* ignore */ }
  state.user = null;
  shell = null;
  renderLogin();
}

function route() {
  if (!state.user) return;
  if (!shell) shell = buildShell();
  const r = parseRoute();
  let found = null;
  for (const [, items] of NAV) for (const it of items) if (it[0] === r.page) found = it;
  if (!found || !can(state.user, found[3]) || !featureOn(found[0])) { if (r.page !== 'overview') return go('#/overview'); found = NAV[0][1][0]; }
  for (const [id, el] of Object.entries(shell.navEls)) el.classList.toggle('on', id === found[0]);
  for (const [id, el] of Object.entries(shell.tabEls)) el.classList.toggle('on', id === found[0]);
  document.getElementById('root').dataset.page = found[0];
  if (state.cleanup) { try { state.cleanup(); } catch { /* ignore */ } state.cleanup = null; }
  closeOverlays();
  clear(shell.pageEl);
  document.title = t(found[1]) + ' · VPS Dashboard';
  const ctx = { user: state.user, route: r, go, setServerName: (n) => { const el = document.getElementById('srvname'); if (el) el.textContent = n; } };
  try {
    state.cleanup = found[4](shell.pageEl, ctx) || null;
  } catch (e) { fail(e); }
  shell.pageEl.parentElement.scrollTo?.(0, 0);
  window.scrollTo(0, 0);
}

function start() {
  setTheme(state.user.theme || 'dark');
  localStorage.setItem('vd.theme', state.user.theme || 'dark');
  shell = null;
  if (!location.hash) location.hash = '#/overview';
  route();
  try {
    if (!sessionStorage.getItem('vd.welcome')) {
      sessionStorage.setItem('vd.welcome', '1');
      setTimeout(() => toast(t('Selamat datang, {name}!', { name: state.user.username })), 350);
    }
  } catch { /* storage blocked */ }
}

async function boot() {
  try {
    const s = await api('/api/state');
    state.features = Array.isArray(s.features) ? s.features : null;
    if (s.setup) return renderSetup();
    if (!s.user) return renderLogin();
    state.user = s.user;
    start();
  } catch (e) {
    rerenderAuth = null;
    const [t1, t2] = titleParts(t('Tidak |tersambung.'));
    clear(root, authShell(h('h1', { class: 'display' }, t1, h('em', null, t2)), h('p', { class: 'muted' }, e.message), btn(t('Coba lagi'), { kind: 'primary', icon: 'refresh', onclick: boot })));
  }
}

setUnauthorized(() => {
  if (!state.user) return;
  state.user = null;
  shell = null;
  if (state.cleanup) { try { state.cleanup(); } catch { /* ignore */ } state.cleanup = null; }
  closeOverlays();
  toast(t('Sesi berakhir. Silakan masuk lagi.'), true);
  renderLogin();
});

window.addEventListener('hashchange', route);
boot();
