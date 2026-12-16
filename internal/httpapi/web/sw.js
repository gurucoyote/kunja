const BUILD_HASH = "__BUILD_HASH__";
const BASE_PATH = "__BASE_PATH__";
const CACHE = "kronach-static-" + BUILD_HASH;
const ASSETS = [
  BASE_PATH + "/static/app.css",
  BASE_PATH + "/static/app.js",
  BASE_PATH + "/manifest.webmanifest",
  BASE_PATH + "/app-icon-192.png",
  BASE_PATH + "/app-icon-512.png",
  BASE_PATH + "/apple-touch-icon.png"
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
    url.pathname.startsWith(BASE_PATH + "/static/") ||
    url.pathname === BASE_PATH + "/manifest.webmanifest" ||
    url.pathname === BASE_PATH + "/app-icon-192.png" ||
    url.pathname === BASE_PATH + "/app-icon-512.png" ||
    url.pathname === BASE_PATH + "/apple-touch-icon.png";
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
