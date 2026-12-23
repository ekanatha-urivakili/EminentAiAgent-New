import { ApiError, api, messageOf, newKey } from '../api/client';
import { describeFit, followStream, type Outcome, type Reply } from '../api/stream';
import type { Conversation, FileRef, Message, Started, Thread } from '../api/types';
import {
  altOf, drawTextPage, imageModel, isMediaRequest, linksIn, photoForEngine, photoToChange, progressText, readJob, readLines, remixCount, remixText, requestText, resultText, titleOf,
  type Job, type Line, type Pic, type Plan,
} from '../lib/media';
import { forModel } from '../lib/temporary';
import { picturesIn, preparePicture, readAsDataURL, readPicture } from '../lib/util';
import { afterChange, afterDelete, app, ask, beforeLeaving, currentModel, modelCan, navigate, patchConv, refreshConvs, refreshModels, refreshPlugins, refreshProjects, toast } from './app';
import { createStore } from './store';

export interface Attachment { key: string; kind: 'image' | 'file'; name: string; src: string; ref: string; text?: string; ready: boolean }

interface ChatState {
  id: string; // of the open chat; empty for a new one
  project: string; // where a new chat will be
  temporary: boolean; // it is only here, and is never saved
  conv: Conversation | null;
  messages: Message[]; revision: number;
  loading: boolean; missing: string;
  busy: boolean; // sending, or a reply is being written
  replyId: string; error: string;
  notices: Record<string, string>; // what did not fit into the context, by message
  draft: string; attachments: Attachment[]; think: boolean;
}
const EMPTY = { id: '', project: '', temporary: false, conv: null, messages: [], revision: 0, loading: false, missing: '', busy: false, replyId: '', error: '' };
export const chat = createStore<ChatState>({ ...EMPTY, notices: {}, draft: '', attachments: [], think: false });

/** The reply that is being written. Apart from the rest, so that a token repaints only one message. */
interface Live { on: boolean; text: string; thinking: string; hint: string; job: JobState | null }
export interface JobState { label: string; percent: number; detail: string; since: number }
const QUIET: Live = { on: false, text: '', thinking: '', hint: '', job: null };
export const live = createStore<Live>(QUIET);

let visit = 0; // changes whenever another chat opens, so that late answers can tell they are late
let closeStream = () => {};
const cancel = (id: string) => void fetch(`/api/generations/${id}/cancel`, { method: 'POST', credentials: 'same-origin' }).catch(() => {});
function letGo(): void {
  const { temporary, replyId } = chat.get();
  if (temporary && replyId) cancel(replyId); // nobody could read the rest of it
  visit++;
  closeStream();
  closeStream = () => {};
  live.set(QUIET);
}
beforeLeaving(() => { for (const job of making.values()) job.stop.abort(); letGo(); chat.set({ ...EMPTY, notices: {}, draft: '', attachments: [], think: false }); });

const branchOf = (conv: Conversation) => conv.active_branch_id ?? conv.id;
const threadOf = (conv: Conversation) => api<Thread>(`/api/branches/${branchOf(conv)}/messages`);
const applyThread = (t: Thread) => chat.set({ messages: t.messages ?? [], revision: t.revision ?? 0 });
const eventsOf = (id: string) => ({ id, events_url: `/api/generations/${id}/events` });

afterChange((conv) => { if (chat.get().conv?.id === conv.id) chat.set({ conv }); });

/** where: for a new chat, the project it will be in, or that it is a temporary one. */
export async function openChat(id: string, where: { project?: string; temporary?: boolean } = {}): Promise<void> {
  const { project = '', temporary = false } = where;
  const now = chat.get();
  if (id === now.id && temporary === now.temporary && !now.missing) { if (!id) chat.set({ project }); void catchUp(); return; }
  letGo();
  const mine = visit;
  chat.set({ ...EMPTY, id, project, temporary, attachments: [] });
  if (now.busy && now.id && !now.temporary) void refreshConvs(); // from here on the list has to be asked when that reply is ready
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
  const job = making.get(conv.id);
  if (job) { chat.set({ busy: true, replyId: MAKING, error: '' }); job.show(); return; }
  if (thread.generation_id && thread.messages?.at(-1)?.role === 'user') follow(conv, eventsOf(thread.generation_id));
}

/** Shows a reply while it is written. ended gets what there is of it, also after another chat was opened. */
function watch(started: { id: string; events_url: string }, ended: (outcome: Outcome, reply: Reply) => Promise<void>): void {
  chat.set({ busy: true, replyId: started.id, error: '' });
  live.set({ ...QUIET, on: true });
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
    end(outcome, reply) {
      cancelAnimationFrame(frame);
      clearTimeout(hintTimer);
      paint(reply);
      void ended(outcome, reply);
    },
  });
  closeStream = () => { stop(); cancelAnimationFrame(frame); clearTimeout(hintTimer); };
}
const pause = (losses: number) => new Promise((done) => setTimeout(done, 400 * (losses + 1)));

function follow(conv: Conversation, started: { id: string; events_url: string }, losses = 0): void {
  const mine = visit;
  patchConv(conv.id, { generating: true });
  watch(started, async (outcome, reply) => {
    if (reply.fit && reply.savedId) { const note = describeFit(reply.fit); chat.set((s) => ({ notices: { ...s.notices, [reply.savedId]: note } })); }
    if (outcome === 'lost') await pause(losses);
    if (mine !== visit) return;
    const thread = await threadOf(conv).catch(() => null);
    if (mine !== visit) return;
    if (thread?.generation_id && thread.messages?.at(-1)?.role === 'user' && losses < 5) { applyThread(thread); follow(conv, eventsOf(thread.generation_id), losses + 1); return; }
    if (thread) applyThread(thread);
    const unanswered = chat.get().messages.at(-1)?.role === 'user';
    chat.set({ busy: false, replyId: '', error: reply.error || (outcome === 'lost' && unanswered ? 'The connection was lost.' : '') });
    live.set(QUIET);
    patchConv(conv.id, { generating: false });
    tellReply(outcome);
    void refreshConvs();
  });
}

// ---- Temporary chats ----

const messageHere = (role: string, content: string, more: Partial<Message> = {}): Message => ({ id: newKey(), role, content, status: 'complete', created_at: new Date().toISOString(), ...more });

/** Asks for the reply to the last of the messages. When that fails, the chat is as before. */
async function askTemporary(messages: Message[], model = currentModel()): Promise<boolean> {
  const mine = visit;
  const before = chat.get().messages;
  const sees = modelCan(model, 'vision');
  if (!sees && picturesIn(messages.at(-1)!.content).length) { toast(`${model} cannot read pictures. Choose a model with vision.`); return false; }
  chat.set({ busy: true, error: '', messages });
  const sent = forModel(messages, sees);
  try {
    const started = await api<{ id: string; events_url: string }>('/api/chat/generations', 'POST', {
      model: model || undefined, messages: sent.messages, think: chat.get().think && modelCan(model, 'thinking'),
    }, { 'Idempotency-Key': newKey() });
    if (mine !== visit) { cancel(started.id); return true; }
    followTemporary(started, model, sent.left);
    return true;
  } catch (err) {
    if (mine !== visit) return true;
    chat.set({ busy: false, messages: before });
    toast('Could not send: ' + messageOf(err));
    return false;
  }
}

function followTemporary(started: { id: string; events_url: string }, model: string, left: number, losses = 0): void {
  const mine = visit;
  watch(started, async (outcome, reply) => {
    if (outcome === 'lost' && losses < 5) { // the gateway has the reply for a while, so it can be read again
      await pause(losses);
      if (mine === visit) followTemporary(started, model, left, losses + 1);
      return;
    }
    if (mine !== visit) return;
    if (reply.text) {
      const status = outcome === 'done' ? 'complete' : outcome === 'cancelled' ? 'interrupted' : 'failed';
      const answer = messageHere('assistant', reply.text, { thinking: reply.thinking || undefined, model, status });
      const fit = { ...reply.fit, dropped_messages: (reply.fit?.dropped_messages ?? 0) + left };
      chat.set((s) => ({ messages: [...s.messages, answer], notices: { ...s.notices, [answer.id]: describeFit(fit) } }));
    }
    chat.set({ busy: false, replyId: '', error: reply.error || (outcome === 'lost' ? 'The connection was lost.' : '') });
    live.set(QUIET);
    tellReply(outcome);
  });
}

/** Tells another store that a reply was written completely while its chat was open. */
export const afterReply = (fn: (reply: Message) => void) => { replied.add(fn); };
const replied = new Set<(reply: Message) => void>();
function tellReply(outcome: Outcome): void {
  const last = chat.get().messages.at(-1);
  if (outcome === 'done' && last?.role === 'assistant') for (const fn of replied) fn(last);
}

export function stopReply(): void {
  const { replyId, id } = chat.get();
  if (replyId === MAKING) { making.get(id)?.stop.abort(); return; }
  if (replyId) api(`/api/generations/${replyId}/cancel`, 'POST').catch((err) => toast(messageOf(err)));
}

// ---- Sending ----

export async function send(): Promise<void> {
  const { draft, attachments, busy, messages } = chat.get();
  const text = draft.trim();
  if (busy || attachments.some((a) => !a.ready) || (!text && !attachments.length)) return;
  const pictures = attachments.filter((a) => a.kind === 'image');
  const attached = pictures.map((a) => ({ name: a.name, src: a.ref }));
  let job = readJob(text, app.get().models, attached);
  if (!job && !chat.get().temporary && pictures.length === attachments.length) {
    const photo = photoToChange(text, app.get().models, attached, messages);
    if (photo) job = { kind: 'image', prompt: text, photo, examples: [] };
  }
  if (job) {
    if (pictures.length < attachments.length) { toast('Picture commands take pictures, and no documents.'); return; }
    if (job.photo && pictures.length > 1) { toast('/generate-image changes one photo. To use pictures as examples of a look, send them with /style-images.'); return; }
    chat.set({ draft: '', attachments: [] });
    if (!await make(job)) chat.set((s) => ({ draft: s.draft || text, attachments: s.attachments.length ? s.attachments : attachments }));
    return;
  }
  const refs = pictures.map((a) => `![${a.name.replace(/[[\]\n()]/g, '')}](${a.ref})`).join('\n');
  const files = attachments.filter((a) => a.kind === 'file').map((a) => ({ id: a.ref, name: a.name, text: a.text }));
  chat.set({ draft: '', attachments: [] });
  // Nothing was sent, so the text goes back into the box, before anything typed since.
  if (!await deliver([text, refs].filter(Boolean).join('\n\n'), files)) {
    chat.set((s) => ({ draft: [text, s.draft].filter(Boolean).join('\n'), attachments: [...attachments, ...s.attachments] }));
  }
}

const newConv = async () => (await api<{ conversation: Conversation }>('/api/conversations', 'POST', { title: '', project_id: chat.get().project || undefined })).conversation;

async function deliver(content: string, files: FileRef[], replace?: Message): Promise<boolean> {
  if (chat.get().temporary) {
    const { messages } = chat.get();
    return askTemporary([...messages.slice(0, replace ? messages.findIndex((m) => m.id === replace.id) : undefined), messageHere('user', content, { files })]);
  }
  let conv = chat.get().conv;
  let created: Conversation | null = null;
  const mine = visit;
  chat.set({ busy: true, error: '' });
  try {
    if (!conv) {
      conv = created = await newConv();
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
  const job = readJob(content, app.get().models);
  if (job) { await make(job); return; }
  await deliver(content, m.files ?? [], m);
}

/** Writes another answer: for a reply, or for a message of the person that has none. */
export async function answerAgain(target: Message, model?: string): Promise<void> {
  const { conv, busy, messages, revision, think, temporary } = chat.get();
  if (temporary && !busy) { await askTemporary(messages.slice(0, messages.findIndex((m) => m.id === target.id) + (target.role === 'user' ? 1 : 0)), model); return; }
  if (busy || !conv) return;
  if (target.role === 'user' && isMediaRequest(target.content)) { await make(readJob(target.content, app.get().models)!, true); return; }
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
  const { conv, temporary } = chat.get();
  if (temporary) { chat.set((s) => ({ messages: s.messages.filter((x) => x.id !== m.id), error: '' })); return; }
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

// ---- Pictures and videos ----

const MAKING = 'making'; // in place of the id of a reply
// Jobs by chat. They go on while another chat is open, and stop when this page closes.
const making = new Map<string, { stop: AbortController; show(): void }>();
afterDelete((id) => making.get(id)?.stop.abort()); // or it would keep the model busy, and nobody could stop it

/** Why a job cannot start, or nothing. */
function objection(job: Job): string {
  const { models } = app.get();
  const many = job.examples.length;
  if (job.kind === 'video' || job.kind === 'gif') {
    if (!models?.video) return 'Videos and GIFs are not set up yet: run bash host/engines.sh video, then ./.start.sh --build.';
  } else if (!models?.images) return 'Pictures are not set up yet: run bash host/engines.sh, then ./.start.sh --build.';
  if (job.kind === 'video' && many) return 'A video is made from text only. Remove the pictures first.';
  if (job.photo && !imageModel(models, '', true)) return 'Changing a photo needs FLUX.2 Klein: run bash host/engines.sh flux.';
  if (many && !modelCan(currentModel(), 'vision')) return `${currentModel()} cannot read pictures. Choose a model with vision.`;
  if (job.kind === 'remix') {
    if (!remixCount(job.prompt)) return 'A set can have 1 to 6 pictures.';
    if (many + linksIn(job.prompt).length > 4) return 'Up to 4 pictures and links to start from.';
    return many + linksIn(job.prompt).length ? '' : 'Attach a picture to start from, or paste a link.';
  }
  return job.prompt ? '' : 'Say what to make after the command.';
}

const upload = async (data: string) => (await api<{ url: string }>('/api/uploads', 'POST', { data })).url;

async function pictureFrom(link: string): Promise<Pic> {
  const resp = await fetch('/api/images/import', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url: link }) });
  if (!resp.ok) throw new Error(((await resp.json().catch(() => null)) as { error?: string } | null)?.error ?? 'The link could not be opened.');
  return { name: new URL(link).hostname, src: await upload(await readAsDataURL(await resp.blob())) };
}

/** Makes pictures or a video and adds them to the chat. again: the request is in the chat already. False when nothing was added. */
async function make(asked: Job, again = false): Promise<boolean> {
  if (chat.get().busy) return false;
  if (chat.get().temporary) { toast('Pictures and videos are saved, so they are made in a normal chat.'); return false; }
  const here = visit;
  if (objection(asked)) { // it may have been set up since the page opened
    chat.set({ busy: true }); // or a second tap would start the job twice
    await refreshModels();
    if (here !== visit) return app.get().phase !== 'ready'; // another chat is open, which did not ask for this; the text is kept, unless the person signed out
    chat.set({ busy: false });
  }
  const problem = objection(asked);
  if (problem) { toast(problem); return false; }
  let job = asked;
  let conv = chat.get().conv;
  let created: Conversation | null = null;
  let { revision } = chat.get();
  let mine = visit;
  chat.set({ busy: true, error: '' });
  const say = async (to: Conversation, role: string, content: string) => {
    const saved = await api<{ message: Message; revision: number }>(`/api/branches/${branchOf(to)}/messages`, 'POST', { role, content, expected_revision: revision || undefined });
    revision = saved.revision;
    if (mine === visit) chat.set((s) => ({ messages: [...s.messages, saved.message], revision }));
  };
  try {
    if (job.kind === 'remix') {
      for (const link of linksIn(job.prompt)) job = { ...job, prompt: job.prompt.replace(link, '').replace(/[ \t]+/g, ' ').trim(), examples: [...job.examples, await pictureFrom(link)] };
    }
    if (!conv) conv = created = await newConv();
    if (!conv.title || /^new chat$/i.test(conv.title)) {
      conv = { ...conv, title: titleOf(job.prompt) };
      await api(`/api/conversations/${conv.id}`, 'PATCH', { title: conv.title });
    }
    if (!again) await say(conv, 'user', requestText(job));
  } catch (err) {
    if (created) void api(`/api/conversations/${created.id}`, 'DELETE').catch(() => {});
    if (mine !== visit) return true;
    chat.set({ busy: false });
    toast('Could not send: ' + messageOf(err));
    if (!created && conv) await catchUp(); // the chat may have changed on another device
    return false;
  }
  const saved = conv;
  if (created) app.set((s) => ({ convs: [saved, ...(s.convs ?? []).filter((c) => c.id !== saved.id)] })); // also when another chat is open, or nobody could find the job
  else patchConv(saved.id, { title: saved.title });
  if (mine === visit) {
    chat.set({ id: saved.id, conv: saved });
    if (created) navigate('/app/c/' + saved.id, true);
  }

  const stop = new AbortController();
  const state: Live = { ...QUIET, on: true, job: { label: labelFor(job), percent: 0, detail: '', since: Date.now() } };
  const show = () => { mine = visit; live.set(state); }; // also when its chat is opened again
  const change = (patch: Partial<Live>) => { Object.assign(state, patch); if (mine === visit) live.set({ ...state }); };
  making.set(saved.id, { stop, show });
  app.set({ jobs: making.size });
  if (mine === visit) { chat.set({ replyId: MAKING }); show(); }
  const made: Pic[] = [];
  let look = '';
  let plan: Plan | null = null;
  let failed = '';
  let clip = '';
  try {
    const { path, body } = await requestFor(job);
    const resp = await fetch(path, { method: 'POST', credentials: 'same-origin', signal: stop.signal, headers: { 'Content-Type': 'application/json', Accept: 'application/x-ndjson' }, body: JSON.stringify(body) });
    if (!resp.ok) throw new Error(((await resp.json().catch(() => null)) as { error?: string } | null)?.error ?? `HTTP ${resp.status}`);
    let ended = false;
    await readLines(resp, async (line: Line) => {
      if (line.error) throw new Error(line.error);
      if (line.progress) change({ job: { ...state.job!, percent: line.progress.percent, detail: progressText(line.progress) } });
      if (line.style) look = line.style;
      if (line.plan) plan = line.plan;
      if (line.url) clip = line.url;
      const data = line.picture?.image ?? (line.text_page && drawTextPage(line.text_page, !!line.notebook));
      if (data) {
        const name = altOf(line.text_page?.title ?? (line.picture && plan?.pictures[line.picture.index]?.title) ?? job.prompt);
        made.push({ name, src: await upload(data) });
        change({ text: made.map((p) => `![${altOf(p.name)}](${p.src})`).join('\n\n') });
      }
      ended ||= !!line.done;
    });
    if (!ended) throw new Error('The connection ended before the result was ready.');
  } catch (err) { failed = stop.signal.aborted ? 'Stopped.' : messageOf(err); stop.abort(); }
  const answer = clip ? `![${altOf(job.prompt)}](${clip}?type=video)` : plan ? remixText(plan, made, failed) : resultText(job, made, look, failed);
  try { if (answer) { await say(saved, 'assistant', answer); failed = ''; } } catch (err) { failed = messageOf(err); }
  making.delete(saved.id);
  app.set({ jobs: making.size });
  if (mine === visit) { live.set(QUIET); chat.set({ busy: false, replyId: '', error: failed }); }
  void refreshConvs();
  return true;
}

const labelFor = (job: Job) => (job.photo ? 'Changing the photo' : { image: 'Making pictures', gif: 'Making GIFs. Keep the app open', remix: 'Making a new set', video: 'Making the video. Keep the app open' }[job.kind]);

async function requestFor(job: Job): Promise<{ path: string; body: Record<string, unknown> }> {
  const { models, prefs } = app.get();
  const model = imageModel(models, prefs.image_model, !!job.photo)?.id;
  if (job.kind === 'video') return { path: '/api/videos/generations', body: { prompt: job.prompt } };
  // All examples share the context of the chat model, so more of them are sent smaller.
  const examples = [];
  for (const p of job.examples.slice(0, 4)) examples.push(await photoForEngine(p.src, job.examples.length > 2 ? 640 : 1024));
  const pictures = examples.map((p) => p.image);
  if (job.kind === 'remix') {
    return { path: '/api/images/remix', body: { prompt: job.prompt, images: pictures, width: examples[0]!.width, height: examples[0]!.height, count: remixCount(job.prompt), model, chat_model: currentModel() } };
  }
  const body = { prompt: job.prompt, chat_model: currentModel(), ...(pictures.length ? { style_images: pictures } : {}) };
  if (job.kind === 'gif') return { path: '/api/gifs/generations', body };
  return { path: '/api/images/generations', body: { ...body, model, render_text: true, ...(job.photo ? await photoForEngine(job.photo.src) : {}) } };
}

/** Starts a new chat with text in the box, which is not sent. */
export async function startWith(draft: string): Promise<void> {
  await openChat('');
  chat.set({ draft, attachments: [] });
  navigate('/app/new');
}

/** Puts a picture that is in the chat into the message box, ready for the next change. */
export async function changePicture(src: string, alt: string): Promise<void> {
  const blob = await readPicture(src);
  chat.set((s) => ({ draft: isMediaRequest(s.draft) ? s.draft : '/generate-image ' + s.draft }));
  await attach([new File([blob], alt || 'picture', { type: blob.type })]);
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
        change(chat.get().temporary ? { ref: src, ready: true } : { ref: (await api<{ url: string }>('/api/uploads', 'POST', { data: src })).url, ready: true });
      } else {
        const data = await readAsDataURL(file);
        const saved = await api<FileRef>('/api/files', 'POST', { name: file.name, data: data.slice(data.indexOf(',') + 1), temporary: chat.get().temporary });
        change({ ref: saved.id ?? '', name: saved.name, text: saved.text, ready: true });
      }
    } catch (err) { toast(`${file.name}: ${messageOf(err)}`); detach(key); }
  }
}
/** Starts a new chat with a document that is already in Space. */
export async function askAbout(file: FileRef, project = ''): Promise<void> {
  await openChat('', { project }); // first, because opening another chat clears the attachments
  chat.set((s) => ({ attachments: [...s.attachments.filter((a) => a.ref !== file.id), { key: newKey(), kind: 'file', name: file.name, src: '', ref: file.id, ready: true }] }));
  navigate(project ? `/app/p/${project}/new` : '/app/new');
}
export const detach = (key: string) => chat.set((s) => ({ attachments: s.attachments.filter((a) => a.key !== key) }));

document.addEventListener('visibilitychange', () => {
  if (document.hidden || app.get().phase !== 'ready') return;
  void refreshConvs();
  void refreshProjects();
  void refreshPlugins(); // Buffer may have been connected in another tab
  void catchUp();
  void refreshModels(); // Ollama may have been started since
});
