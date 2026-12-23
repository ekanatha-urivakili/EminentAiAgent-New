import { ApiError, api, messageOf, whenSignedOut } from '../api/client';
import type { Conversation, ModelList, Plugin, Project, SearchHit, Skill, User } from '../api/types';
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

export interface Instructions { enabled: boolean; about: string; style: string }
export interface Voice { voice_name: string; rate: number; auto_send: boolean; read_replies: boolean }
export interface Alerts { agent_approvals: boolean; completion_toasts: boolean }
/** The settings besides the preferences. Each is one document at the gateway, and is saved as a whole. */
interface Docs { instructions: Instructions; voice: Voice; notifications: Alerts }
const DEFAULT_DOCS: Docs = {
  instructions: { enabled: false, about: '', style: '' }, voice: { voice_name: '', rate: 1, auto_send: false, read_replies: false },
  notifications: { agent_approvals: true, completion_toasts: true },
};

export interface Ask { title: string; text: string; ok: string; danger?: boolean; input?: string; run(value: string): Promise<void> | void }
export interface Picture { src: string; alt: string }
export interface AgentPreset { agent: string; goal: string; folder?: string }
/** Without a project, the form makes a new one. */
export interface ProjectForm { project?: Project; done?(saved: Project): void }
export interface ModelGroup { provider: string; models: string[] }

interface AppState extends Docs {
  phase: 'starting' | 'signed-out' | 'ready' | 'unreachable' | 'no-accounts';
  user: User | null; name: string; prefs: Prefs;
  settings: 'loading' | 'ready' | 'failed'; // the name, the preferences and the documents of the account
  models: ModelList | null; skills: Skill[];
  convs: Conversation[] | null; unread: number;
  projects: Project[] | null;
  canPost: boolean; // Buffer is connected and may be used
  path: string; updateReady: boolean;
  toast: string; ask: Ask | null; picture: Picture | null; shareId: string;
  posting: Picture | null; moving: Conversation | null; projectForm: ProjectForm | null;
  agentPreset: AgentPreset | null;
  jobs: number; // pictures and videos being made, in any chat; a reload would end them
}

export const app = createStore<AppState>({
  phase: 'starting', user: null, name: '', prefs: { ...DEFAULT_PREFS, ...readStored<Partial<Prefs>>('eai.prefs', {}) },
  settings: 'loading', ...DEFAULT_DOCS, models: null, skills: [], convs: null, unread: 0, projects: null, canPost: false,
  path: location.pathname, updateReady: false, toast: '', ask: null, picture: null, shareId: '', posting: null, moving: null, projectForm: null,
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

const MORE = ['guide', 'dot', 'plugins', 'logs', 'settings', 'security', 'data', 'inbox', 'jobs'] as const; // pages behind More
export type Route = { tab: Tab; chat?: string; project?: string; page?: 'archive' | (typeof MORE)[number] }; // chat: an id, 'new' or 'temporary'
const ID = /^[0-9A-Za-z-]{1,64}$/;
export function routeOf(path: string): Route {
  const [first = '', second = '', third = ''] = path.replace(/^\/app\/?/, '').split('/');
  if (first === 'new' || first === 'temporary') return { tab: 'chats', chat: first };
  if (first === 'c' && ID.test(second)) return { tab: 'chats', chat: second };
  if (first === 'p' && ID.test(second)) return third === 'new' ? { tab: 'chats', chat: 'new', project: second } : { tab: 'chats', project: second };
  if (first === 'archive') return { tab: 'chats', page: first };
  const page = MORE.find((name) => name === first);
  if (page) return { tab: 'more', page };
  return { tab: (TABS as readonly string[]).includes(first) ? first as Tab : 'chats' };
}

/** The secret of a shared chat. It is after the #, so that it is never sent with a request for the page. */
export const sharedToken = () => (location.pathname === '/app/shared' ? location.hash.slice(1) : '');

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

/**
 * Reads what the account holds. Saving writes a whole document, so before this has arrived it would erase what the
 * page does not know yet: the settings page waits for it, and a preference chosen earlier is kept in `early`.
 */
let early: Partial<Prefs> = {};
export async function loadSettings(): Promise<boolean> {
  const user = app.get().user?.id;
  app.set({ settings: 'loading' });
  const got = await api<{ settings?: { preferences?: Partial<Prefs>; profile?: { display_name?: string } } & Partial<{ [K in keyof Docs]: Partial<Docs[K]> }> }>('/api/settings').catch(() => null);
  if (app.get().user?.id !== user) return false; // signed out meanwhile
  if (!got) { app.set({ settings: 'failed' }); return false; }
  const saved = got.settings;
  app.set({
    settings: 'ready', prefs: { ...DEFAULT_PREFS, ...saved?.preferences, ...early } as Prefs, name: saved?.profile?.display_name ?? '',
    instructions: { ...DEFAULT_DOCS.instructions, ...saved?.instructions },
    voice: { ...DEFAULT_DOCS.voice, ...saved?.voice },
    notifications: { ...DEFAULT_DOCS.notifications, ...saved?.notifications },
  });
  applyPrefs();
  keep('eai.prefs', app.get().prefs);
  if (Object.keys(early).length) { early = {}; savePrefs(); }
  return true;
}

let saveTimer = 0;
export function setPrefs(patch: Partial<Prefs>): void {
  app.set((s) => ({ prefs: { ...s.prefs, ...patch } as Prefs }));
  applyPrefs();
  keep('eai.prefs', app.get().prefs);
  if (app.get().settings === 'ready') { savePrefs(); return; }
  early = { ...early, ...patch };
  if (app.get().settings === 'failed') void loadSettings().then((ok) => { if (!ok) toast('Could not save this in your account.'); });
}
function savePrefs(): void {
  clearTimeout(saveTimer);
  saveTimer = window.setTimeout(() => {
    api('/api/settings', 'PUT', { preferences: app.get().prefs }).catch((err) => toast('Could not save: ' + messageOf(err)));
  }, 300);
}

export async function saveDoc<K extends keyof Docs>(name: K, value: Docs[K]): Promise<void> {
  await api('/api/settings', 'PUT', { [name]: value });
  app.set({ [name]: value });
}
export async function saveName(name: string): Promise<void> {
  await api('/api/settings', 'PUT', { profile: { display_name: name } });
  app.set({ name });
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

export async function loadConvs(archived: boolean): Promise<Conversation[]> {
  const size = 200;
  const all = new Map<string, Conversation>();
  for (let offset = 0; ; offset += size) {
    const page = (await api<{ conversations: Conversation[] | null }>(`/api/conversations?archived=${archived}&limit=${size}&offset=${offset}`)).conversations ?? [];
    for (const c of page) all.set(c.id, c);
    if (page.length < size) return [...all.values()];
  }
}
export async function refreshConvs(): Promise<void> {
  const writing = new Set(app.get().convs?.filter((c) => c.generating).map((c) => c.id));
  try {
    const convs = await loadConvs(false);
    app.set({ convs });
    const open = routeOf(app.get().path).chat;
    const done = convs.filter((c) => writing.has(c.id) && !c.generating && c.id !== open);
    if (done.length && app.get().notifications.completion_toasts) toast(done.length > 1 ? `${done.length} replies are ready` : `The reply in “${done[0]!.title || 'New chat'}” is ready`);
  }
  catch (err) { if (app.get().phase === 'ready') toast('Could not load chats: ' + messageOf(err)); }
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

const changed = new Set<(conv: Conversation) => void>();
/** Tells another store about a change. An archived chat is not in the list, so only its page knows it. */
export const afterChange = (fn: (conv: Conversation) => void) => { changed.add(fn); };
/** project_id: empty takes the chat out of its project. */
export async function changeConv(conv: Conversation, body: { title?: string; pinned?: boolean; archived?: boolean; project_id?: string }): Promise<boolean> {
  try {
    const { conversation } = await api<{ conversation: Conversation }>(`/api/conversations/${conv.id}`, 'PATCH', body);
    for (const fn of changed) fn(conversation);
    await refreshConvs();
    return true;
  } catch (err) { toast('Could not change the chat: ' + messageOf(err)); return false; }
}
const deleted = new Set<(id: string) => void>();
/** Lets another store stop what it does for a chat that is gone. */
export const afterDelete = (fn: (id: string) => void) => { deleted.add(fn); };
export function deleteConv(conv: Conversation, done?: () => void): void {
  ask({ title: 'Delete chat?', text: `“${conv.title || 'New chat'}” and its messages are removed for good.`, ok: 'Delete', danger: true, run: async () => {
    await api(`/api/conversations/${conv.id}`, 'DELETE');
    for (const fn of deleted) fn(conv.id);
    if (routeOf(app.get().path).chat === conv.id) navigate('/app/', true);
    if (lastPath.get('chats') === '/app/c/' + conv.id) lastPath.delete('chats');
    done?.();
    await refreshConvs();
  } });
}
export const searchMessages = async (q: string) => (await api<{ results: SearchHit[] | null }>('/api/search?q=' + encodeURIComponent(q))).results ?? [];

// ---- Projects ----

export async function refreshProjects(): Promise<void> {
  try { app.set({ projects: (await api<{ projects: Project[] | null }>('/api/projects')).projects ?? [] }); }
  catch (err) { if (app.get().phase === 'ready') toast('Could not load projects: ' + messageOf(err)); }
}
export async function saveProject(values: Omit<Project, 'id'>, project?: Project): Promise<Project> {
  const saved = (await api<{ project: Project }>('/api/projects' + (project ? '/' + project.id : ''), project ? 'PATCH' : 'POST', values)).project;
  await refreshProjects();
  return saved;
}
export function deleteProject(project: Project): void {
  ask({ title: 'Delete project?', text: `“${project.name}” and its instructions are removed. Its chats and documents stay.`, ok: 'Delete', danger: true, run: async () => {
    await api('/api/projects/' + project.id, 'DELETE');
    if (routeOf(app.get().path).project === project.id) navigate('/app/', true);
    if (lastPath.get('chats')?.startsWith('/app/p/' + project.id)) lastPath.delete('chats');
    await Promise.all([refreshProjects(), refreshConvs()]);
  } });
}

// ---- Plugins ----

/** Posting needs Buffer to be connected, switched on, and set to ask. The gateway checks it again. */
export async function refreshPlugins(): Promise<void> {
  const list = (await api<{ plugins: Plugin[] | null }>('/api/plugins').catch(() => null))?.plugins;
  if (list) app.set({ canPost: list.some((p) => p.config.slug === 'buffer' && p.connected && p.enabled && p.policy_profile === 'ask') });
}

// ---- Session ----

export async function enter(user: User): Promise<void> {
  app.set({ user, phase: 'ready' });
  const quiet = () => null; // each part of the screen works without the others
  const [models, skills, notes] = await Promise.all([
    api<ModelList>('/api/models').catch(quiet),
    api<{ skills: Skill[] | null }>('/api/skills').catch(quiet),
    api<{ unread: number }>('/api/notifications').catch(quiet),
    loadSettings(), refreshConvs(), refreshProjects(), refreshPlugins(),
  ]);
  if (app.get().user?.id !== user.id) return; // signed out meanwhile
  app.set({ models, skills: skills?.skills ?? [], unread: notes?.unread ?? 0 });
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
  early = {};
  for (const fn of leaving) fn();
  app.set({ phase: 'signed-out', user: null, name: '', settings: 'loading', ...DEFAULT_DOCS, convs: null, models: null, skills: [], unread: 0, projects: null, canPost: false, ask: null, picture: null, shareId: '', posting: null, moving: null, projectForm: null, agentPreset: null });
}
whenSignedOut(leave);

export async function signOut(): Promise<void> {
  try { await api('/api/auth/logout', 'POST'); } catch (err) { toast(messageOf(err)); return; }
  // Only files of the app are in there, never chats. Deleting them still leaves nothing behind.
  if ('caches' in window) for (const name of await caches.keys()) if (name.startsWith('eai-app-')) await caches.delete(name);
  leave();
  navigate('/app/', true);
}
