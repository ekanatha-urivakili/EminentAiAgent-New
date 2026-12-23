// The service worker. It keeps the files of one build, so that the app opens when the Mac cannot be reached.
//
// It must never answer or store anything else: /api/ holds private chats, pictures and files. Requests
// that are not in the list below are not touched at all, which leaves them to the browser.
export {};

declare const __FILES__: string[]; // filled in by vite.config.ts
declare const __VERSION__: string;

interface WorkerEvent extends Event { waitUntil(work: Promise<unknown>): void }
interface FetchEvent extends WorkerEvent { request: Request; respondWith(answer: Promise<Response>): void }
interface Worker {
  skipWaiting(): Promise<void>;
  clients: { claim(): Promise<void> };
  location: Location;
  addEventListener(type: 'install' | 'activate', fn: (e: WorkerEvent) => void): void;
  addEventListener(type: 'fetch', fn: (e: FetchEvent) => void): void;
  addEventListener(type: 'message', fn: (e: MessageEvent) => void): void;
}
const worker = globalThis as unknown as Worker;

const PREFIX = 'eai-app-';
const CACHE = PREFIX + __VERSION__;
const SHELL = '/app/';
const list = __FILES__;
const files = new Set(list);

worker.addEventListener('install', (e) => {
  // no-cache asks the server again, so a stale copy in the browser cannot become part of a new version.
  e.waitUntil(caches.open(CACHE).then((cache) => cache.addAll(list.map((url) => new Request(url, { cache: 'no-cache' })))));
});

worker.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const name of await caches.keys()) if (name.startsWith(PREFIX) && name !== CACHE) await caches.delete(name);
    await worker.clients.claim();
  })());
});

worker.addEventListener('message', (e) => { if (e.data === 'activate') void worker.skipWaiting(); });

worker.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== worker.location.origin) return;
  if (e.request.mode === 'navigate') {
    if (url.pathname.startsWith(SHELL)) e.respondWith(page(e.request));
    return;
  }
  if (files.has(url.pathname) && url.pathname !== SHELL) e.respondWith(kept(url.pathname, e.request));
});

// The network comes first, so that a sign-in page in front of the app (Cloudflare Access) can still appear.
// A tunnel answers with a 5xx page of its own while the Mac sleeps; the app explains that better.
async function page(request: Request): Promise<Response> {
  try {
    const answer = await fetch(request);
    if (answer.status < 500) return answer;
  } catch { /* offline */ }
  return (await (await caches.open(CACHE)).match(SHELL)) ?? Response.error();
}

async function kept(path: string, request: Request): Promise<Response> {
  return (await (await caches.open(CACHE)).match(path)) ?? fetch(request);
}
