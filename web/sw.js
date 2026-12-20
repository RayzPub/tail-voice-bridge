const version = "tailvoicebridge-0.7.0";
const files = ["/", "/app.js", "/audio-worklet.js", "/style.css", "/logo.svg", "/manifest.webmanifest",
  "/icon-180.png", "/icon-192.png", "/icon-512.png"];
self.addEventListener("install", event => {
  event.waitUntil(caches.open(version).then(cache => cache.addAll(files)));
});
self.addEventListener("activate", event => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if ((key.startsWith("tailvoicebridge-") || key === "voicebridge-0.1.4") && key !== version) await caches.delete(key);
    }
    await self.clients.claim();
  })());
});
self.addEventListener("fetch", event => {
  const url = new URL(event.request.url);
  if (event.request.method !== "GET" || url.origin !== location.origin ||
      url.search || !files.includes(url.pathname)) return;
  event.respondWith((async () => {
    try {
      const response = await fetch(event.request);
      if (response.status < 500) return response;
    } catch {}
    return (await caches.match(url.pathname)) || Response.error();
  })());
});
