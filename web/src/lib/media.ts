import type { Message, ModelList } from '../api/types';
import { picturesOf, readPicture, withoutPictures } from './util';

// What a message asks to have made, and the texts of the answers. The job itself runs in state/chat.ts.

export interface Pic { name: string; src: string }
export interface Job {
  kind: 'image' | 'gif' | 'remix' | 'video';
  prompt: string;
  photo?: Pic; // to change
  examples: Pic[]; // of a look, or the pictures to remix
}
export interface Progress { stage: string; step?: number; steps?: number; picture?: number; pictures?: number; percent: number }
export interface Plan { description: string; content?: string; pictures: { title: string; caption: string }[] }
export interface TextPage { title: string; lines: string[] }
export interface Line {
  error?: string; done?: boolean; progress?: Progress; url?: string; style?: string; plan?: Plan;
  picture?: { index: number; image: string }; text_page?: TextPage; notebook?: boolean;
}

const COMMAND = /^\/(generate-images?|style-images|generate-gifs?|generate-video|remix-images)(?=\s|$)\s*/i;
export const isMediaRequest = (content: string) => COMMAND.test(content.trim());

const rule = (source?: string) => (source ? new RegExp(source, 'i') : null);

/** Reads a message that starts with a picture or video command. Null for any other message. */
export function readJob(content: string, models: ModelList | null, attached = picturesOf(content)): Job | null {
  const text = withoutPictures(content).trim();
  const command = COMMAND.exec(text)?.[1]?.toLowerCase();
  if (!command) return null;
  const prompt = text.replace(COMMAND, '').trim();
  if (command === 'generate-video') return { kind: 'video', prompt, examples: attached };
  if (command === 'remix-images') return { kind: 'remix', prompt, examples: attached };
  if (command.startsWith('generate-gif')) return { kind: 'gif', prompt, examples: attached };
  const style = command === 'style-images' || (!!rule(models?.style_match)?.test(prompt) && !rule(models?.photo_edit?.match)?.test(prompt));
  return style ? { kind: 'image', prompt, examples: attached } : { kind: 'image', prompt, photo: attached[0], examples: [] };
}

/** The photo that a message without a command asks to change: the attached one, or the only picture of the last exchange. */
export function photoToChange(text: string, models: ModelList | null, attached: Pic[], before: Message[]): Pic | null {
  const edit = models?.photo_edit;
  if (!edit || !models.images || !imageModel(models, '', true)) return null;
  if (!rule(edit.match)!.test(text) || rule(edit.except)!.test(text)) return null;
  const found = [attached, ...before.slice(-2).reverse().map((m) => picturesOf(m.content))].find((p) => p.length) ?? [];
  return found.length === 1 ? found[0]! : null;
}

/** The id of a picture that is stored with a saved chat, or nothing. Only those can be posted. */
export const uploadOf = (src: string) => /^\/api\/uploads\/([0-9a-f-]{36})$/i.exec(src)?.[1] ?? '';

/** The chosen picture model. For a photo, one that can change photos. */
export function imageModel(models: ModelList | null, chosen: unknown, edits = false) {
  const list = (models?.image_models ?? []).filter((m) => !edits || m.edits);
  return list.find((m) => m.id === chosen) ?? list[0];
}

const WORDS = ['one', 'two', 'three', 'four', 'five', 'six'];
/** How many pictures a set should have: 4 when the text does not say, 0 when it asks for too many. */
export function remixCount(text: string): number {
  const m = /\b(\d{1,3}|one|two|three|four|five|six)\s+(?:[a-z-]+\s+){0,2}?(?:images?|pictures?|photos?|slides?|posts?|variations?|versions?)\b/i.exec(text);
  const n = m ? WORDS.indexOf(m[1]!.toLowerCase()) + 1 || Number(m[1]) : 4;
  return n >= 1 && n <= 6 ? n : 0;
}
export const linksIn = (text: string) => text.match(/https?:\/\/[^\s<>"]+/g) ?? [];

// ---- Texts ----

/** Model output about a picture must not add links, pictures or formatting of its own. */
const plain = (text = '') => text.replace(/[[\]`<>*]/g, '').replace(/https?:\/\//gi, '').trim();
export const altOf = (text: string) => text.replace(/[[\]\n()]/g, '');
export const pictureText = (p: Pic) => `![${altOf(p.name)}](${p.src})`;

const NAMES = { gif: '/generate-gifs', remix: '/remix-images', video: '/generate-video' };
export function requestText(job: Job): string {
  const command = job.kind === 'image' ? (job.examples.length ? '/style-images' : '/generate-image') : NAMES[job.kind];
  return [`${command} ${job.prompt}`.trim(), (job.photo ? [job.photo] : job.examples).map(pictureText).join('\n')].filter(Boolean).join('\n\n');
}

export function resultText(job: Job, made: Pic[], look: string, failed: string): string {
  if (!made.length) return '';
  return [...made.map(pictureText), look && `Style read from your ${job.examples.length === 1 ? 'example' : 'examples'}: ${plain(look)}`,
    failed && 'Image generation stopped before completion.'].filter(Boolean).join('\n\n');
}

export function remixText(plan: Plan, made: Pic[], failed: string): string {
  if (!made.length) return '';
  const parts = [plain(plan.description)];
  made.forEach((pic, i) => parts.push(`**${i + 1}. ${plain(plan.pictures[i]?.title)}**`, pictureText(pic), plain(plan.pictures[i]?.caption)));
  if (failed) parts.push(`*${made.length} of ${plan.pictures.length} pictures were made. ${plain(failed)}*`);
  if (plan.content) parts.push('**Content of the original**', plain(plan.content).split('\n').map((l) => '> ' + l).join('\n'));
  return parts.filter(Boolean).join('\n\n');
}

export function titleOf(prompt: string): string {
  const text = prompt.replace(/\s+/g, ' ').trim();
  return text.length > 60 ? text.slice(0, 57) + '…' : text || 'Pictures';
}

const STAGES: Record<string, string> = {
  waiting: 'Waiting for the model to be free', styling: 'Reading the style of your examples', planning: 'Reading the pictures and planning the set',
  writing: 'Preparing readable text', loading: 'Loading the model', reading: 'Reading the description', drawing: 'Drawing', finishing: 'Finishing',
};
export const progressText = (p: Progress) => [p.pictures && `Picture ${p.picture} of ${p.pictures}`,
  (STAGES[p.stage] ?? 'Working') + (p.steps ? `, step ${p.step ?? 0} of ${p.steps}` : '')].filter(Boolean).join(' · ');

// ---- Talking to the gateway ----

/** Calls onLine with every line of JSON in a response, in order. */
export async function readLines(resp: Response, onLine: (line: Line) => Promise<void>): Promise<void> {
  const reader = resp.body!.getReader();
  const text = new TextDecoder();
  let parts: string[] = []; // of the line that has not ended yet; one picture arrives in many pieces
  for (;;) {
    const { done, value } = await reader.read();
    const lines = (done ? text.decode() + '\n' : text.decode(value, { stream: true })).split('\n');
    for (const [i, piece] of lines.entries()) {
      parts.push(piece);
      if (i === lines.length - 1) break;
      const line = parts.join('').trim();
      parts = [];
      if (line) await onLine(JSON.parse(line) as Line);
    }
    if (done) return;
  }
}

/** Redraws a photo as a JPEG that the engine can read, turned the right way up, with a result size of the same shape. */
export async function photoForEngine(src: string, longest = 1024): Promise<{ image: string; width: number; height: number }> {
  const bitmap = await createImageBitmap(await readPicture(src));
  const scale = Math.min(1, longest / Math.max(bitmap.width, bitmap.height));
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(bitmap.width * scale);
  canvas.height = Math.round(bitmap.height * scale);
  const g = canvas.getContext('2d')!;
  g.fillStyle = '#fff';
  g.fillRect(0, 0, canvas.width, canvas.height);
  g.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  const fit = 768 / Math.max(bitmap.width, bitmap.height);
  const side = (n: number) => Math.max(256, Math.round((n * fit) / 16) * 16);
  const data = canvas.toDataURL('image/jpeg', 0.92);
  return { image: data.slice(data.indexOf(',') + 1), width: side(bitmap.width), height: side(bitmap.height) };
}

/** Draws a page of text here, because picture models misspell words. */
export function drawTextPage(page: TextPage, notebook: boolean): string {
  const width = 1080, left = 86, room = width - left - 70, step = 48;
  const canvas = document.createElement('canvas');
  canvas.width = width;
  const g = canvas.getContext('2d')!;
  const family = notebook ? '"Chalkboard SE", "Comic Sans MS", cursive' : 'system-ui, sans-serif';
  const titleFont = `bold 49px ${family}`, bodyFont = `33px ${family}`;
  const wrap = (text: string, font: string) => {
    g.font = font;
    const lines: string[] = [];
    let line = '';
    for (const word of text.trim().split(/\s+/)) {
      const joined = line ? line + ' ' + word : word;
      if (line && g.measureText(joined).width > room) { lines.push(line); line = word; } else line = joined;
    }
    return [...lines, line];
  };
  const title = wrap(page.title, titleFont);
  const paragraphs = page.lines.map((line) => wrap(line, bodyFont));
  const start = 155 + (title.length - 1) * 60;
  canvas.height = Math.max(460, start + paragraphs.reduce((sum, lines) => sum + lines.length * step + 12, 0) + 48);
  g.fillStyle = notebook ? '#fffdf3' : '#f7faff';
  g.fillRect(0, 0, width, canvas.height);
  if (notebook) {
    g.fillStyle = '#d3e1ed';
    for (let y = 102; y < canvas.height; y += step) g.fillRect(0, y, width, 2);
    g.fillStyle = '#e6a3a3';
    g.fillRect(left - 22, 0, 2, canvas.height);
  }
  g.font = titleFont;
  g.fillStyle = '#173b61';
  title.forEach((line, i) => g.fillText(line, left, 88 + i * 60, room));
  g.fillStyle = '#23354a';
  g.font = bodyFont;
  let y = start;
  for (const lines of paragraphs) {
    for (const line of lines) { g.fillText(line, left, y, room); y += step; }
    y += 12;
  }
  return canvas.toDataURL('image/png');
}
