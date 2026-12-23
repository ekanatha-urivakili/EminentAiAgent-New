import { beforeEach, expect, it, vi } from 'vitest';

// Runs the real worker against small fakes of the browser. What it must not do matters most.
type Listener = (e: Record<string, unknown>) => void;
const listeners = new Map<string, Listener>();
const stored = new Map<string, Map<string, Response>>();
const network = vi.fn<(r: unknown) => Promise<Response>>();
const pathOf = (r: unknown) => new URL(typeof r === 'string' ? r : (r as Request).url, 'https://mac.local').pathname;

beforeEach(async () => {
  vi.resetModules();
  listeners.clear();
  stored.clear();
  network.mockReset();
  vi.stubGlobal('__FILES__', ['/app/assets/main-1.js', '/app/']);
  vi.stubGlobal('__VERSION__', 'v2');
  vi.stubGlobal('location', new URL('https://mac.local/app/sw.js'));
  vi.stubGlobal('Request', class { url: string; constructor(url: string) { this.url = new URL(url, 'https://mac.local').href; } });
  vi.stubGlobal('fetch', network);
  vi.stubGlobal('clients', { claim: async () => {} });
  vi.stubGlobal('addEventListener', (name: string, fn: Listener) => listeners.set(name, fn));
  vi.stubGlobal('caches', {
    keys: async () => [...stored.keys()], delete: async (n: string) => stored.delete(n),
    open: async (n: string) => {
      const files = stored.get(n) ?? stored.set(n, new Map()).get(n)!;
      return { addAll: async (all: unknown[]) => { for (const r of all) files.set(pathOf(r), await network(r)); }, match: async (r: unknown) => files.get(pathOf(r))?.clone() };
    },
  });
  await import('./sw');
});
async function fire(name: string) { let work: unknown; listeners.get(name)!({ waitUntil: (p: unknown) => { work = p; } }); await work; }
function ask(path: string, mode = 'cors', method = 'GET') {
  let answer: Promise<Response> | undefined;
  listeners.get('fetch')!({ request: { url: new URL(path, 'https://mac.local').href, mode, method }, respondWith: (p: Promise<Response>) => { answer = p; } });
  return answer;
}
async function install() { network.mockImplementation(async (r) => new Response('built ' + pathOf(r))); await fire('install'); network.mockReset(); }

it('leaves chats, files, pictures and shared links alone', async () => {
  await install();
  for (const path of ['/api/conversations', '/api/uploads/1', '/api/files/1', '/api/generations/1/events', '/api/shared/x', '/', '/c/1', '/app/unknown.js', 'https://other.example/app/']) {
    expect(ask(path), path).toBeUndefined();
  }
  expect(ask('/c/1', 'navigate')).toBeUndefined();
  expect(ask('/app/', 'cors', 'POST')).toBeUndefined();
  expect([...stored.get('eai-app-v2')!.keys()].sort()).toEqual(['/app/', '/app/assets/main-1.js']);
});

it('opens from the network first, and from the cache when the Mac is away', async () => {
  await install();
  network.mockResolvedValueOnce(new Response('fresh'));
  expect(await (await ask('/app/c/1', 'navigate'))!.text()).toBe('fresh');
  network.mockRejectedValueOnce(new TypeError('offline'));
  expect(await (await ask('/app/c/1', 'navigate'))!.text()).toBe('built /app/');
  network.mockResolvedValueOnce(new Response('tunnel error page', { status: 530 }));
  expect(await (await ask('/app/', 'navigate'))!.text()).toBe('built /app/');
  expect(await (await ask('/app/assets/main-1.js'))!.text()).toBe('built /app/assets/main-1.js');
});

it('deletes older versions of itself, and nothing else', async () => {
  stored.set('eai-app-v1', new Map()).set('someone-else', new Map());
  await install();
  await fire('activate');
  expect([...stored.keys()].sort()).toEqual(['eai-app-v2', 'someone-else']);
});
