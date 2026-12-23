import { ApiError, api, messageOf, newKey } from '../api/client';
import { describeFit, followStream, type Reply } from '../api/stream';
import type { Conversation, FileRef, Message, Started, Thread } from '../api/types';
import { picturesIn, preparePicture, readAsDataURL, withoutPictures } from '../lib/util';
import { app, ask, beforeLeaving, currentModel, modelCan, navigate, patchConv, refreshConvs, refreshModels, toast } from './app';
import { createStore } from './store';

export interface Attachment { key: string; kind: 'image' | 'file'; name: string; src: string; ref: string; ready: boolean }

interface ChatState {
  id: string; // of the open chat; empty for a new one
  conv: Conversation | null;
  messages: Message[]; revision: number;
  loading: boolean; missing: string;
  busy: boolean; // sending, or a reply is being written
  replyId: string; error: string;
  notices: Record<string, string>; // what did not fit into the context, by message
  draft: string; attachments: Attachment[]; think: boolean;
}
const EMPTY = { id: '', conv: null, messages: [], revision: 0, loading: false, missing: '', busy: false, replyId: '', error: '' };
export const chat = createStore<ChatState>({ ...EMPTY, notices: {}, draft: '', attachments: [], think: false });

/** The reply that is being written. Apart from the rest, so that a token repaints only one message. */
export const live = createStore<{ on: boolean; text: string; thinking: string; hint: string }>({ on: false, text: '', thinking: '', hint: '' });

let visit = 0; // changes whenever another chat opens, so that late answers can tell they are late
let closeStream = () => {};
function letGo(): void {
  visit++;
  closeStream();
  closeStream = () => {};
  live.set({ on: false, text: '', thinking: '', hint: '' });
}
beforeLeaving(() => { letGo(); chat.set({ ...EMPTY, notices: {}, draft: '', attachments: [], think: false }); });

const branchOf = (conv: Conversation) => conv.active_branch_id ?? conv.id;
const threadOf = (conv: Conversation) => api<Thread>(`/api/branches/${branchOf(conv)}/messages`);
const applyThread = (t: Thread) => chat.set({ messages: t.messages ?? [], revision: t.revision ?? 0 });
const eventsOf = (id: string) => ({ id, events_url: `/api/generations/${id}/events` });

export async function openChat(id: string): Promise<void> {
  if (id === chat.get().id && !chat.get().missing) { void catchUp(); return; }
  letGo();
  const mine = visit;
  chat.set({ ...EMPTY, id, attachments: [] });
  if (!id) return;
  chat.set({ loading: true });
  try {
    const conv = app.get().convs?.find((c) => c.id === id) ?? (await api<{ conversation: Conversation }>(`/api/conversations/${id}`)).conversation;
    const thread = await threadOf(conv);
    if (mine !== visit) return;
    applyThread(thread);
    chat.set({ conv, loading: false });
    rejoin(conv, thread);
  } catch (err) {
    if (mine !== visit) return;
    const gone = err instanceof ApiError && (err.status === 404 || err.status === 400);
    chat.set({ loading: false, missing: gone ? 'This chat no longer exists.' : messageOf(err) });
  }
}

/** Reads the chat again. A phone stops the page in the background, and a reply may have ended since. */
export async function catchUp(): Promise<void> {
  const { conv, busy, id, missing } = chat.get();
  if (missing && id) { chat.set({ id: '' }); await openChat(id); return; }
  if (!conv || busy) return;
  const mine = visit;
  const thread = await threadOf(conv).catch(() => null);
  if (!thread || mine !== visit || chat.get().busy) return;
  applyThread(thread);
  rejoin(conv, thread);
}

function rejoin(conv: Conversation, thread: Thread): void {
  if (thread.generation_id && thread.messages?.at(-1)?.role === 'user') follow(conv, eventsOf(thread.generation_id));
}

function follow(conv: Conversation, started: { id: string; events_url: string }, losses = 0): void {
  const mine = visit;
  chat.set({ busy: true, replyId: started.id, error: '' });
  live.set({ on: true, text: '', thinking: '', hint: '' });
  patchConv(conv.id, { generating: true });
  let frame = 0;
  let hintTimer = 0;
  let running = false;
  const wait = (reply?: Reply) => {
    clearTimeout(hintTimer);
    if (reply?.text || reply?.thinking) return;
    hintTimer = window.setTimeout(() => live.set({ hint: running ? 'Preparing the model…' : 'Waiting for another reply to finish…' }), running ? 5000 : 800);
  };
  wait();
  const paint = (reply: Reply) => { frame = 0; live.set({ text: reply.text, thinking: reply.thinking, ...(reply.text || reply.thinking ? { hint: '' } : {}) }); };
  const stop = followStream(started.events_url, {
    change(reply) {
      if (reply.running !== running || reply.text || reply.thinking) { running = reply.running; wait(reply); }
      if (!frame) frame = requestAnimationFrame(() => paint(reply)); // once per frame, however fast the tokens come
    },
    async end(outcome, reply) {
      cancelAnimationFrame(frame);
      clearTimeout(hintTimer);
      paint(reply);
      if (reply.fit && reply.savedId) { const note = describeFit(reply.fit); chat.set((s) => ({ notices: { ...s.notices, [reply.savedId]: note } })); }
      if (outcome === 'lost') await new Promise((done) => setTimeout(done, 400 * (losses + 1)));
      if (mine !== visit) return;
      const thread = await threadOf(conv).catch(() => null);
      if (mine !== visit) return;
      if (thread?.generation_id && thread.messages?.at(-1)?.role === 'user' && losses < 5) { applyThread(thread); follow(conv, eventsOf(thread.generation_id), losses + 1); return; }
      if (thread) applyThread(thread);
      const unanswered = chat.get().messages.at(-1)?.role === 'user';
      chat.set({ busy: false, replyId: '', error: reply.error || (outcome === 'lost' && unanswered ? 'The connection was lost.' : '') });
      live.set({ on: false, text: '', thinking: '', hint: '' });
      patchConv(conv.id, { generating: false });
      void refreshConvs();
    },
  });
  closeStream = () => { stop(); cancelAnimationFrame(frame); clearTimeout(hintTimer); };
}

export function stopReply(): void {
  const { replyId } = chat.get();
  if (replyId) api(`/api/generations/${replyId}/cancel`, 'POST').catch((err) => toast(messageOf(err)));
}

// ---- Sending ----

const MEDIA = /^\/(generate-images?|style-images|generate-gifs?|generate-video|remix-images)(?=\s|$)/i;
export const isMediaRequest = (content: string) => MEDIA.test(content.trim());

/** Pictures and videos are still made by the classic page, which goes on in the same chat. */
export function handOver(text: string, why: string): void {
  const id = chat.get().conv?.id;
  ask({ title: 'Open the classic page?', text: why, ok: 'Open', run: () => {
    location.assign(`${id ? '/c/' + id : '/'}?from=app&prompt=${encodeURIComponent(text)}`);
  } });
}

// The same rule as in the classic page: a request to change the attached photo, or the one of the last exchange.
function changesPhoto(text: string, attached: number, before: Message[]): boolean {
  const rule = app.get().models?.photo_edit;
  if (!rule || !new RegExp(rule.match, 'i').test(text) || new RegExp(rule.except, 'i').test(text)) return false;
  const counts = [attached, ...before.slice(-2).reverse().map((m) => picturesIn(m.content).length)];
  return counts.find((n) => n > 0) === 1;
}

export async function send(): Promise<void> {
  const { draft, attachments, busy, messages } = chat.get();
  const text = draft.trim();
  if (busy || attachments.some((a) => !a.ready) || (!text && !attachments.length)) return;
  if (isMediaRequest(text)) { handOver(text, 'Pictures and videos are made there for now.' + (attachments.length ? ' Attach your files there again.' : '')); return; }
  const pictures = attachments.filter((a) => a.kind === 'image');
  if (pictures.length === attachments.length && changesPhoto(text, pictures.length, messages)) {
    handOver(text, 'Photos are changed there for now.' + (pictures.length ? ' Attach the photo there again.' : ''));
    return;
  }
  const refs = pictures.map((a) => `![${a.name.replace(/[[\]\n()]/g, '')}](${a.ref})`).join('\n');
  const files = attachments.filter((a) => a.kind === 'file').map((a) => ({ id: a.ref, name: a.name }));
  chat.set({ draft: '', attachments: [] });
  // Nothing was sent, so the text goes back into the box, before anything typed since.
  if (!await deliver([text, refs].filter(Boolean).join('\n\n'), files)) {
    chat.set((s) => ({ draft: [text, s.draft].filter(Boolean).join('\n'), attachments: [...attachments, ...s.attachments] }));
  }
}

async function deliver(content: string, files: FileRef[], replace?: Message): Promise<boolean> {
  let conv = chat.get().conv;
  let created: Conversation | null = null;
  const mine = visit;
  chat.set({ busy: true, error: '' });
  try {
    if (!conv) {
      conv = created = (await api<{ conversation: Conversation }>('/api/conversations', 'POST', { title: '' })).conversation;
      if (mine !== visit) { void api(`/api/conversations/${conv.id}`, 'DELETE').catch(() => {}); return true; }
    }
    const { messages, revision, think } = chat.get();
    const started = await api<Started>(`/api/branches/${branchOf(conv)}/generations`, 'POST', {
      content, file_ids: files.map((f) => f.id), replace_message_id: replace?.id,
      expected_revision: revision || undefined, model: currentModel() || undefined, think: think && modelCan(currentModel(), 'thinking'),
    }, { 'Idempotency-Key': newKey() });
    if (started.title) conv = { ...conv, title: started.title };
    if (mine !== visit) { void refreshConvs(); return true; } // another chat is open; the reply goes on without this page
    const at = replace ? messages.findIndex((m) => m.id === replace.id) : messages.length;
    const mineNow: Message = { id: started.user_message_id, role: 'user', content, files, status: 'complete', created_at: new Date().toISOString() };
    chat.set({ id: conv.id, conv, revision: started.revision, messages: [...messages.slice(0, at), mineNow] });
    const saved = conv;
    if (created) { app.set((s) => ({ convs: [saved, ...(s.convs ?? [])] })); navigate('/app/c/' + conv.id, true); }
    else patchConv(conv.id, { title: conv.title });
    follow(conv, started);
    return true;
  } catch (err) {
    if (created) void api(`/api/conversations/${created.id}`, 'DELETE').catch(() => {});
    if (mine !== visit) return true;
    chat.set({ busy: false });
    toast('Could not send: ' + messageOf(err));
    if (!created && conv && err instanceof ApiError && err.code) await catchUp(); // the chat changed on another device
    return false;
  }
}

export async function editMessage(m: Message, text: string): Promise<void> {
  const content = [text.trim(), picturesIn(m.content).join('\n')].filter(Boolean).join('\n\n');
  if (!content && !m.files?.length) return;
  if (isMediaRequest(text)) { handOver(text, 'Pictures and videos are made there for now.'); return; }
  await deliver(content, m.files ?? [], m);
}

/** Writes another answer: for a reply, or for a message of the person that has none. */
export async function answerAgain(target: Message, model?: string): Promise<void> {
  const { conv, busy, messages, revision, think } = chat.get();
  if (busy || !conv) return;
  if (target.role === 'user' && isMediaRequest(target.content)) { handOver(withoutPictures(target.content).trim(), 'Pictures and videos are made there for now.'); return; }
  const mine = visit;
  const use = model ?? currentModel();
  chat.set({ busy: true, error: '' });
  try {
    const started = await api<Started>(`/api/messages/${target.id}/regenerate`, 'POST', {
      branch_id: branchOf(conv), expected_revision: revision || undefined, model: use || undefined, think: think && modelCan(use, 'thinking'),
    }, { 'Idempotency-Key': newKey() });
    if (mine !== visit) return;
    const at = messages.findIndex((m) => m.id === target.id) + (target.role === 'user' ? 1 : 0);
    chat.set({ revision: started.revision, messages: messages.slice(0, at) });
    follow(conv, started);
  } catch (err) {
    if (mine !== visit) return;
    chat.set({ busy: false });
    toast(messageOf(err));
    if (err instanceof ApiError && err.code) await catchUp();
  }
}

export async function showVersion(messageId: string): Promise<void> {
  const { conv, busy } = chat.get();
  if (busy || !conv) return;
  const mine = visit;
  chat.set({ busy: true });
  try {
    const thread = await api<Thread>(`/api/branches/${branchOf(conv)}/select`, 'POST', { message_id: messageId });
    if (mine === visit) applyThread(thread);
  } catch (err) { toast('Could not switch version: ' + messageOf(err)); }
  if (mine === visit) chat.set({ busy: false });
}

export async function rate(m: Message, value: number): Promise<void> {
  const next = m.feedback === value ? 0 : value;
  try {
    await api(`/api/messages/${m.id}/feedback`, 'PUT', { value: next });
    chat.set((s) => ({ messages: s.messages.map((x) => (x.id === m.id ? { ...x, feedback: next || undefined } : x)) }));
  } catch (err) { toast('Could not save feedback: ' + messageOf(err)); }
}

export function deleteMessage(m: Message): void {
  const { conv } = chat.get();
  if (!conv) return;
  ask({
    title: 'Delete message?', ok: 'Delete', danger: true,
    text: `This removes ${m.role === 'user' ? 'your message' : 'this reply'} for good. The rest of the chat stays. A share link you already made keeps its copy until you stop sharing.`,
    run: async () => {
      const mine = visit;
      await api(`/api/messages/${m.id}`, 'DELETE');
      const thread = await threadOf(conv); // the server picks what shows next, such as another version
      if (mine === visit) { applyThread(thread); chat.set({ error: '' }); }
    },
  });
}

// ---- Attachments ----

export async function attach(files: File[]): Promise<void> {
  for (const file of files) {
    const image = file.type.startsWith('image/') && file.type !== 'image/svg+xml';
    const kind = image ? 'image' : 'file';
    const most = image ? 4 : 5;
    const maxMB = image ? 20 : /\.(pdf|docx?)$/i.test(file.name) ? 10 : 1;
    if (chat.get().attachments.filter((a) => a.kind === kind).length >= most) { toast(`Up to ${most} ${image ? 'images' : 'documents'} per message.`); continue; }
    if (file.size > maxMB * 1024 * 1024) { toast(`${file.name} exceeds ${maxMB} MB.`); continue; }
    const key = newKey();
    const change = (patch: Partial<Attachment>) => chat.set((s) => ({ attachments: s.attachments.map((a) => (a.key === key ? { ...a, ...patch } : a)) }));
    chat.set((s) => ({ attachments: [...s.attachments, { key, kind, name: file.name, src: '', ref: '', ready: false }] }));
    try {
      if (image) {
        const src = await preparePicture(file);
        change({ src });
        change({ ref: (await api<{ url: string }>('/api/uploads', 'POST', { data: src })).url, ready: true });
      } else {
        const data = await readAsDataURL(file);
        const saved = await api<FileRef>('/api/files', 'POST', { name: file.name, data: data.slice(data.indexOf(',') + 1), temporary: false });
        change({ ref: saved.id, name: saved.name, ready: true });
      }
    } catch (err) { toast(`${file.name}: ${messageOf(err)}`); detach(key); }
  }
}
/** Starts a new chat with a document that is already in Space. */
export async function askAbout(file: FileRef): Promise<void> {
  await openChat(''); // first, because opening another chat clears the attachments
  chat.set((s) => ({ attachments: [...s.attachments.filter((a) => a.ref !== file.id), { key: newKey(), kind: 'file', name: file.name, src: '', ref: file.id, ready: true }] }));
  navigate('/app/new');
}
export const detach = (key: string) => chat.set((s) => ({ attachments: s.attachments.filter((a) => a.key !== key) }));

document.addEventListener('visibilitychange', () => {
  if (document.hidden || app.get().phase !== 'ready') return;
  void refreshConvs();
  void catchUp();
  void refreshModels(); // Ollama may have been started since
});
