const assets = self.shellAssets || [];
const CACHE_NAME = 'wzyrm-shell-' + (assets.find((path) => path.startsWith('/assets/index-') && path.endsWith('.js')) || 'v1');
const SHELL_URLS = ['/', '/manifest.webmanifest', '/icon.svg', ...assets];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE_NAME).then((cache) => cache.addAll(SHELL_URLS))
  );
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(keys.filter((k) => k.startsWith('wzyrm-shell-') && k !== CACHE_NAME).map((k) => caches.delete(k)))
    )
  );
  self.clients.claim();
});

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (event.request.method !== 'GET') return;
  if (url.pathname.startsWith('/api/')) return;

  // Network-first for HTML, cache-first for hashed static assets
  if (url.pathname.startsWith('/assets/')) {
    event.respondWith(
      caches.match(event.request).then((cached) =>
        cached ||
        fetch(event.request).then((resp) => {
          if (resp.ok) {
            const copy = resp.clone();
            caches.open(CACHE_NAME).then((c) => c.put(event.request, copy));
          }
          return resp;
        })
      )
    );
    return;
  }

  event.respondWith(
    fetch(event.request)
      .then((resp) => {
        if (resp.ok && (url.pathname === '/' || url.pathname === '/index.html')) {
          const copy = resp.clone();
          caches.open(CACHE_NAME).then((c) => c.put('/', copy));
        }
        return resp;
      })
      .catch(() => caches.match('/'))
  );
});
