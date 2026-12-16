// Service worker: makes the dashboard installable and lets the shell open
// instantly (and show a clear offline state) on a phone. It never caches /api
// or anything authenticated: live server data always comes from the network.
const VERSION = 'v3';
const SHELL = `vd-shell-${VERSION}`;
const ASSETS = `vd-assets-${VERSION}`;

const PRECACHE = [
  '/',
  '/assets/app.css',
  '/assets/js/app.js',
  '/assets/js/ui.js',
  '/assets/logo.svg',
  '/assets/icons/icon-192.png',
  '/assets/fonts/BricolageGrotesque-500-normal.woff2',
  '/assets/fonts/DMSans-400-normal.woff2',
];

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(SHELL).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()).catch(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const k of await caches.keys()) if (k !== SHELL && k !== ASSETS) await caches.delete(k);
    await self.clients.claim();
  })());
});

const offlinePage = () => new Response(
  '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">' +
  '<title>Offline</title><body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#0e0e10;color:#f4f2ec;font:16px system-ui;text-align:center;padding:24px">' +
  '<div><h1 style="margin:0 0 8px">Tidak tersambung</h1><p style="color:#a8a8ae">Pastikan Tailscale di HP aktif, lalu coba lagi.</p>' +
  '<button onclick="location.reload()" style="margin-top:12px;height:44px;padding:0 24px;border-radius:99px;border:0;background:#cfff4a;color:#0e0e10;font:700 16px system-ui">Coba lagi</button></div>',
  { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } });

self.addEventListener('fetch', (e) => {
  const req = e.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  if (url.pathname.startsWith('/api/') || url.pathname === '/healthz') return; // live data, never cached

  // Page loads: network first, cached shell when offline.
  if (req.mode === 'navigate') {
    e.respondWith((async () => {
      try {
        const res = await fetch(req);
        if (res.ok) (await caches.open(SHELL)).put('/', res.clone());
        return res;
      } catch {
        return (await caches.match('/')) || offlinePage();
      }
    })());
    return;
  }

  // Static assets: fonts/vendor are immutable; app code revalidates in background.
  if (url.pathname.startsWith('/assets/')) {
    const immutable = url.pathname.startsWith('/assets/fonts/') || url.pathname.startsWith('/assets/vendor/') || url.pathname.startsWith('/assets/icons/');
    e.respondWith((async () => {
      const cache = await caches.open(ASSETS);
      const hit = await cache.match(req);
      if (hit && immutable) return hit;
      const net = fetch(req).then((res) => { if (res.ok) cache.put(req, res.clone()); return res; });
      if (hit) { net.catch(() => {}); return hit; }
      try { return await net; } catch { return (await caches.match(req)) || Response.error(); }
    })());
  }
});
