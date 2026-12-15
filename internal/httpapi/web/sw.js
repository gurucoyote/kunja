const BUILD_HASH = "__BUILD_HASH__";
const CACHE = "kronach-static-" + BUILD_HASH;
const ASSETS = [
  "/static/app.css",
  "/static/app.js",
  "/manifest.webmanifest",
  "/app-icon-192.png",
  "/app-icon-512.png",
  "/apple-touch-icon.png"
];

self.addEventListener("install", (event) => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    await cache.addAll(ASSETS);
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", (event) => {
  event.waitUntil((async () => {
    const keys = await caches.keys();
    await Promise.all(keys.map((key) => {
      if (key === CACHE || !key.startsWith("kronach-static-")) {
        return Promise.resolve();
      }
      return caches.delete(key);
    }));
    await self.clients.claim();
  })());
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") {
    return;
  }
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) {
    return;
  }
  const isAsset =
    url.pathname.startsWith("/static/") ||
    url.pathname === "/manifest.webmanifest" ||
    url.pathname === "/app-icon-192.png" ||
    url.pathname === "/app-icon-512.png" ||
    url.pathname === "/apple-touch-icon.png";
  if (!isAsset) {
    return;
  }
  event.respondWith((async () => {
    const cache = await caches.open(CACHE);
    const cached = await cache.match(req);
    if (cached) {
      return cached;
    }
    const resp = await fetch(req);
    if (resp && resp.ok) {
      await cache.put(req, resp.clone());
    }
    return resp;
  })());
});
