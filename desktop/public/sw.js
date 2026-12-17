// Minimal Service Worker for Sift Mobile PWA installability.
// Never intercepts /api/* RPC, SSE streams, or Range media requests.
self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (url.origin !== self.location.origin || url.pathname.startsWith('/api/')) {
    return;
  }
  // Network-first passthrough keeps deployed frontend fresh while satisfying PWA criteria.
  if (event.request.mode === 'navigate') {
    event.respondWith(fetch(event.request));
  }
});
