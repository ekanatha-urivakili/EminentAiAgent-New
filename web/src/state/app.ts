import { ApiError, api, messageOf, whenSignedOut } from '../api/client';
import type { Conversation, ModelList, SearchHit, Skill, User } from '../api/types';
import { readStored, store as keep } from '../lib/util';
import { createStore } from './store';

export interface Prefs {
  color_mode: string; theme: string; high_contrast: string; accent: string; bg_color: string; fg_color: string;
  font_size: string; font_family: string; default_model: string; send_on_enter: boolean; expand_thinking: boolean;
  [other: string]: unknown; // settings that only the classic page knows are kept when this app saves
}
const DEFAULT_PREFS: Prefs = {
  color_mode: 'system', theme: 'default', high_contrast: 'system', accent: 'default', bg_color: '', fg_color: '',
  font_size: 'medium', font_family: 'system', default_model: '', send_on_enter: true, expand_thinking: false,
};

export interface Ask { title: string; text: string; ok: string; danger?: boolean; input?: string; run(value: string): Promise<void> | void }
export interface Picture { src: string; alt: string }
export interface AgentPreset { agent: string; goal: string; folder?: string }
export interface ModelGroup { provider: string; models: string[] }

interface AppState {
  phase: 'starting' | 'signed-out' | 'ready' | 'unreachable' | 'no-accounts';
  user: User | null; name: string; prefs: Prefs;
  models: ModelList | null; skills: Skill[];
  convs: Conversation[] | null; unread: number;
  path: string; updateReady: boolean;
  toast: string; ask: Ask | null; picture: Picture | null; shareId: string;
  agentPreset: AgentPreset | null;
  jobs: number; // pictures and videos being made, in any chat; a reload would end them
}

export const app = createStore<AppState>({
  phase: 'starting', user: null, name: '', prefs: { ...DEFAULT_PREFS, ...readStored<Partial<Prefs>>('eai.prefs', {}) },
  models: null, skills: [], convs: null, unread: 0,
  path: location.pathname, updateReady: false, toast: '', ask: null, picture: null, shareId: '',
  agentPreset: null, jobs: 0,
});

// ---- Messages to the person ----

let toastTimer = 0;
export function toast(text: string): void {
  clearTimeout(toastTimer);
  app.set({ toast: text });
  toastTimer = window.setTimeout(() => app.set({ toast: '' }), 3600);
}
export const ask = (question: Ask) => app.set({ ask: question });
export const openPicture = (picture: Picture) => app.set({ picture });

// ---- Addresses ----

export const TABS = ['chats', 'create', 'agents', 'space', 'more'] as const;
export type Tab = (typeof TABS)[number];
export const tabRoot = (tab: Tab) => (tab === 'chats' ? '/app/' : `/app/${tab}`);

export type Route = { tab: Tab; chat?: string; page?: 'guide' }; // chat: an id, or 'new'
export function routeOf(path: string): Route {
  const [first = '', second = ''] = path.replace(/^\/app\/?/, '').split('/');
  if (first === 'new') return { tab: 'chats', chat: 'new' };
  if (first === 'c' && /^[0-9A-Za-z-]{1,64}$/.test(second)) return { tab: 'chats', chat: second };
  if (first === 'guide') return { tab: 'more', page: 'guide' };
  return { tab: (TABS as readonly string[]).includes(first) ? first as Tab : 'chats' };
}

const lastPath = new Map<Tab, string>();
export function navigate(path: string, replace = false): void {
  if (path !== location.pathname) history[replace ? 'replaceState' : 'pushState'](null, '', path);
  lastPath.set(routeOf(path).tab, path);
  app.set({ path });
}
/** A tab opens where it was left. A tap on the current tab goes to its first screen. */
export function openTab(tab: Tab): void {
  const current = routeOf(app.get().path).tab;
  navigate(tab === current ? tabRoot(tab) : lastPath.get(tab) ?? tabRoot(tab));
}
window.addEventListener('popstate', () => { lastPath.set(routeOf(location.pathname).tab, location.pathname); app.set({ path: location.pathname }); });

// ---- Appearance ----

const dark = matchMedia('(prefers-color-scheme: dark)');
const contrast = matchMedia('(prefers-contrast: more)');
const oneOf = (value: string, allowed: string[], fallback: string) => (allowed.includes(value) ? value : fallback);
export function applyPrefs(): void {
  const p = app.get().prefs;
  const root = document.documentElement;
  const mode = oneOf(p.color_mode, ['light', 'dark'], dark.matches ? 'dark' : 'light');
  root.dataset.theme = oneOf(p.theme, ['midnight', 'sepia'], mode);
  root.dataset.contrast = oneOf(p.high_contrast, ['on', 'off'], contrast.matches ? 'on' : 'off');
  root.dataset.accent = p.accent;
  root.dataset.font = p.font_size;
  root.dataset.family = p.font_family;
  for (const [name, value] of [['--bg', p.bg_color], ['--text', p.fg_color]] as const) {
    if (/^#[0-9a-f]{6}$/i.test(value)) root.style.setProperty(name, value); else root.style.removeProperty(name);
  }
  const bar = getComputedStyle(root).getPropertyValue('--bg').trim();
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) meta.setAttribute('content', bar);
}
for (const query of [dark, contrast]) query.addEventListener('change', applyPrefs);

let saveTimer = 0;
export function setPrefs(patch: Partial<Prefs>): void {
  app.set((s) => ({ prefs: { ...s.prefs, ...patch } as Prefs }));
  applyPrefs();
  keep('eai.prefs', app.get().prefs);
  clearTimeout(saveTimer);
  saveTimer = window.setTimeout(() => {
    api('/api/settings', 'PUT', { preferences: app.get().prefs }).catch((err) => toast('Could not save: ' + messageOf(err)));
  }, 300);
}

// ---- Models ----

export function currentModel(): string {
  const { models, prefs } = app.get();
  if (models?.models.includes(prefs.default_model)) return prefs.default_model;
  return models?.default || models?.models[0] || '';
}
const installed = (model: string) => app.get().models?.installed.find((m) => m.name === model);
/** The company that gets the messages. Empty for a model on this machine. */
export const providerOf = (model: string) => installed(model)?.provider ?? '';
export const labelOf = (model: string) => (providerOf(model) ? model.slice(model.indexOf('/') + 1) : model);
export function groupModels(models: ModelList | null): ModelGroup[] {
  const list = models?.models ?? [];
  const providers = new Map((models?.installed ?? []).map((m) => [m.name, m.provider ?? '']));
  const groups = new Map<string, string[]>();
  for (const name of list) {
    const provider = providers.get(name) || 'Local (Ollama)';
    const bucket = groups.get(provider);
    if (bucket) bucket.push(name);
    else groups.set(provider, [name]);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => Number(a !== 'Local (Ollama)') - Number(b !== 'Local (Ollama)') || a.localeCompare(b))
    .map(([provider, names]) => ({ provider, models: names }));
}
export function modelCan(model: string, what: string): boolean {
  const caps = installed(model)?.capabilities;
  return !caps?.length || caps.includes(what);
}

export async function refreshModels(): Promise<void> {
  const models = await api<ModelList>('/api/models').catch(() => null);
  if (models) app.set({ models });
}

// ---- Chats ----

export async function refreshConvs(): Promise<void> {
  const size = 200;
  const all = new Map<string, Conversation>();
  try {
    for (let offset = 0; ; offset += size) {
      const page = (await api<{ conversations: Conversation[] | null }>(`/api/conversations?archived=false&limit=${size}&offset=${offset}`)).conversations ?? [];
      for (const c of page) all.set(c.id, c);
      if (page.length < size) break;
    }
    app.set({ convs: [...all.values()] });
  } catch (err) { if (app.get().phase === 'ready') toast('Could not load chats: ' + messageOf(err)); }
  watchReplies();
}
let watchTimer = 0;
/** Replies go on without this page, so the dot in the list has to be asked for. */
function watchReplies(): void {
  clearTimeout(watchTimer);
  const { phase, convs } = app.get();
  if (phase === 'ready' && !document.hidden && convs?.some((c) => c.generating)) watchTimer = window.setTimeout(refreshConvs, 3000);
}
export const patchConv = (id: string, patch: Partial<Conversation>) =>
  app.set((s) => ({ convs: s.convs?.map((c) => (c.id === id ? { ...c, ...patch } : c)) ?? null }));

export async function changeConv(conv: Conversation, body: { title?: string; pinned?: boolean; archived?: boolean }): Promise<void> {
  try { await api(`/api/conversations/${conv.id}`, 'PATCH', body); await refreshConvs(); }
  catch (err) { toast('Could not change the chat: ' + messageOf(err)); }
}
const deleted = new Set<(id: string) => void>();
/** Lets another store stop what it does for a chat that is gone. */
export const afterDelete = (fn: (id: string) => void) => { deleted.add(fn); };
export function deleteConv(conv: Conversation): void {
  ask({ title: 'Delete chat?', text: `“${conv.title || 'New chat'}” and its messages are removed for good.`, ok: 'Delete', danger: true, run: async () => {
    await api(`/api/conversations/${conv.id}`, 'DELETE');
    for (const fn of deleted) fn(conv.id);
    if (routeOf(app.get().path).chat === conv.id) navigate('/app/', true);
    if (lastPath.get('chats') === '/app/c/' + conv.id) lastPath.delete('chats');
    await refreshConvs();
  } });
}
export const searchMessages = async (q: string) => (await api<{ results: SearchHit[] | null }>('/api/search?q=' + encodeURIComponent(q))).results ?? [];

// ---- Session ----

export async function enter(user: User): Promise<void> {
  app.set({ user, phase: 'ready' });
  const quiet = () => null; // each part of the screen works without the others
  const [settings, models, skills, notes] = await Promise.all([
    api<{ settings?: { preferences?: Partial<Prefs>; profile?: { display_name?: string } } }>('/api/settings').catch(quiet),
    api<ModelList>('/api/models').catch(quiet),
    api<{ skills: Skill[] | null }>('/api/skills').catch(quiet),
    api<{ unread: number }>('/api/notifications').catch(quiet),
    refreshConvs(),
  ]);
  if (app.get().user?.id !== user.id) return; // signed out meanwhile
  app.set((s) => ({
    prefs: { ...DEFAULT_PREFS, ...(settings ? settings.settings?.preferences : s.prefs) } as Prefs,
    name: settings?.settings?.profile?.display_name ?? '',
    models, skills: skills?.skills ?? [], unread: notes?.unread ?? 0,
  }));
  applyPrefs();
  keep('eai.prefs', app.get().prefs);
}

export async function start(): Promise<void> {
  applyPrefs();
  try { await enter(await api<User>('/api/auth/me')); }
  catch (err) {
    const e = err instanceof ApiError ? err : null;
    if (e?.status === 401) app.set({ phase: 'signed-out' });
    else if (e?.mode === 'local') app.set({ phase: 'no-accounts' });
    else app.set({ phase: 'unreachable' });
  }
}

const leaving = new Set<() => void>();
/** Lets another store forget what belongs to the person who signs out. */
export const beforeLeaving = (fn: () => void) => { leaving.add(fn); };
export function leave(): void {
  clearTimeout(watchTimer);
  clearTimeout(saveTimer);
  lastPath.clear();
  for (const fn of leaving) fn();
  app.set({ phase: 'signed-out', user: null, name: '', convs: null, models: null, skills: [], unread: 0, ask: null, picture: null, shareId: '', agentPreset: null });
}
whenSignedOut(leave);

export async function signOut(): Promise<void> {
  try { await api('/api/auth/logout', 'POST'); } catch (err) { toast(messageOf(err)); return; }
  // Only files of the app are in there, never chats. Deleting them still leaves nothing behind.
  if ('caches' in window) for (const name of await caches.keys()) if (name.startsWith('eai-app-')) await caches.delete(name);
  leave();
  navigate('/app/', true);
}
