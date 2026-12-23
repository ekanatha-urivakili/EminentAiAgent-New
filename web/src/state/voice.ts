import { messageOf, readReply } from '../api/client';
import type { Message } from '../api/types';
import { encodeWav, parts, RATE, spoken } from '../lib/speech';
import { app, beforeLeaving, refreshModels, toast } from './app';
import { afterReply, chat } from './chat';
import { createStore } from './store';

// Dictation and reading aloud. Both run on the person's own machines: a recording goes to the gateway only,
// and only voices that work without a network are used.

interface VoiceState { mic: 'idle' | 'waiting' | 'recording' | 'busy'; seconds: number; speaking: string } // speaking: the id of a message
export const voice = createStore<VoiceState>({ mic: 'idle', seconds: 0, speaking: '' });

// ---- Reading aloud ----

export const localVoices = () => ('speechSynthesis' in window ? speechSynthesis.getVoices().filter((v) => v.localService) : []);
export function stopSpeaking(): void {
  voice.set({ speaking: '' });
  if ('speechSynthesis' in window) speechSynthesis.cancel();
}
export function speak(id: string, content: string): void {
  const again = voice.get().speaking === id;
  stopSpeaking();
  if (again) return; // the second press stops it
  const { voice_name, rate } = app.get().voice;
  const voices = localVoices();
  const lang = navigator.language.slice(0, 2);
  const chosen = voices.find((v) => v.name === voice_name) ?? voices.find((v) => v.default && v.lang.startsWith(lang)) ?? voices.find((v) => v.lang.startsWith(lang)) ?? voices[0];
  if (!chosen) { toast('This browser has no voice that works on the device.'); return; }
  const all = parts(spoken(content));
  if (!all.length) return;
  voice.set({ speaking: id });
  const done = () => { if (voice.get().speaking === id) voice.set({ speaking: '' }); };
  all.forEach((text, i) => {
    const u = new SpeechSynthesisUtterance(text);
    u.voice = chosen; u.lang = chosen.lang; u.rate = Number(rate) || 1;
    if (i === all.length - 1) u.onend = done;
    u.onerror = done;
    speechSynthesis.speak(u);
  });
}

let asked = false; // the question was dictated, so its answer may be read aloud
export const askedByVoice = () => { asked = true; };
afterReply((reply: Message) => {
  const wanted = asked && app.get().voice.read_replies;
  asked = false;
  if (wanted && !document.hidden) speak(reply.id, reply.content);
});

// ---- Dictation ----

const MOST_MS = 5 * 60 * 1000 - 2000; // the gateway takes five minutes
let recording: { stop(cancel: boolean): void } | null = null;
let turn = 0; // changes when a recording is given up, so that a late permission or answer is ignored
export function cancelDictation(): void {
  if (voice.get().mic === 'idle') return;
  turn++;
  recording?.stop(true);
  voice.set({ mic: 'idle', seconds: 0 });
}
beforeLeaving(() => { asked = false; stopSpeaking(); cancelDictation(); });

/** Starts to listen, or ends it. take gets the words, unless there are none. */
export async function dictate(take: (words: string) => void): Promise<void> {
  if (voice.get().mic === 'recording') { recording?.stop(false); return; }
  if (voice.get().mic !== 'idle') return;
  const mine = ++turn;
  stopSpeaking();
  voice.set({ mic: 'waiting', seconds: 0 });
  const quit = (text: string) => { if (mine !== turn) return; voice.set({ mic: 'idle' }); toast(text); };
  if (!app.get().models?.voice) await refreshModels(); // it may have been set up since the page opened
  if (!app.get().models?.voice) { quit('Voice input is not set up yet. Run bash host/engines.sh voice, then ./.start.sh.'); return; }
  if (!navigator.mediaDevices) { quit('The microphone needs the https address of this app.'); return; }
  let stream: MediaStream;
  try { stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } }); }
  catch (err) {
    const name = (err as Error).name;
    quit(name === 'NotAllowedError' ? 'The microphone is blocked. Allow it for this address in the browser, and in the settings of this device.' : name === 'NotFoundError' ? 'No microphone was found.' : 'The microphone could not start.');
    return;
  }
  const release = () => stream.getTracks().forEach((track) => track.stop());
  if (mine !== turn) { release(); return; }
  const recorder = new MediaRecorder(stream);
  const chunks: Blob[] = [];
  const since = Date.now();
  const stop = (cancel: boolean) => { if (cancel) chunks.length = 0; if (recorder.state !== 'inactive') recorder.stop(); };
  const timer = setInterval(() => {
    voice.set({ seconds: Math.floor((Date.now() - since) / 1000) });
    if (Date.now() - since > MOST_MS) stop(false);
  }, 250);
  recorder.ondataavailable = (e) => { if (e.data.size) chunks.push(e.data); };
  recorder.onstop = () => {
    clearInterval(timer);
    release();
    recording = null;
    if (mine === turn) void transcribe(new Blob(chunks, { type: recorder.mimeType }), mine, take);
  };
  recording = { stop };
  recorder.start();
  voice.set({ mic: 'recording' });
}

async function transcribe(blob: Blob, mine: number, take: (words: string) => void): Promise<void> {
  voice.set({ mic: 'busy' });
  let words = '';
  let problem = '';
  try {
    const { wav, silent } = await toWav(blob);
    if (silent) problem = 'No sound was recorded. Check the microphone.';
    else {
      words = (await readReply<{ text: string }>(fetch('/api/voice/transcriptions', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'audio/wav' }, body: wav }))).text.trim();
      if (!words) problem = 'No speech was recognized.';
    }
  } catch (err) { problem = messageOf(err); }
  if (mine !== turn) return;
  voice.set({ mic: 'idle', seconds: 0 });
  if (problem) toast(problem); else take(words);
}

async function toWav(blob: Blob): Promise<{ wav: ArrayBuffer; silent: boolean }> {
  const context = new AudioContext();
  let audio: AudioBuffer;
  try { audio = await context.decodeAudioData(await blob.arrayBuffer()); } catch { throw new Error('The recording could not be read.'); } finally { void context.close(); }
  const slow = new OfflineAudioContext(1, Math.max(1, Math.ceil(audio.duration * RATE)), RATE);
  const source = slow.createBufferSource();
  source.buffer = audio;
  source.connect(slow.destination);
  source.start();
  return encodeWav((await slow.startRendering()).getChannelData(0));
}

let open = chat.get().id; // another chat: what is read belongs to the one that was left
chat.subscribe(() => { const { id } = chat.get(); if (id === open) return; const wasNew = !open; open = id; if (wasNew) return; asked = false; if (voice.get().speaking) stopSpeaking(); });
