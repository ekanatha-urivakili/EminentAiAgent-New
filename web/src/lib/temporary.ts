import type { Message } from '../api/types';
import { picturesOf, withoutPictures } from './util';

// A temporary chat lives in this page only. The gateway gets all of it with every question, and saves nothing.

export interface Said { role: string; content: string; images?: string[]; documents?: { name: string; text: string }[] }

const ROOM = 96 * 1024; // the gateway refuses more than 128 KB of text
const sizeOf = (text: string) => new TextEncoder().encode(text).length;

/** The chat as the gateway wants it. The question always goes along; left counts the oldest messages that do not. */
export function forModel(messages: Message[], sees: boolean): { messages: Said[]; left: number } {
  const out: Said[] = [];
  let room = ROOM;
  let looked = !sees; // only the newest pictures are sent; each takes a lot of the context
  for (const m of messages.toReversed()) {
    const said: Said = { role: m.role, content: withoutPictures(m.content, '[image: $1]') };
    room -= sizeOf(said.content);
    if (room < 0 && out.length) break;
    const documents = (m.files ?? []).flatMap((f) => (f.text === undefined ? [] : [{ name: f.name, text: f.text }]));
    if (documents.length) said.documents = documents;
    const pictures = looked || m.role !== 'user' ? [] : picturesOf(m.content).slice(0, 4);
    if (pictures.length) { looked = true; said.images = pictures.map((p) => p.src.slice(p.src.indexOf(',') + 1)); }
    out.push(said);
  }
  return { messages: out.reverse(), left: messages.length - out.length };
}
