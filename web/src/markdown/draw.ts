// Diagrams are drawn by the page at /diagrams/, in a hidden frame that has no origin, no session and no network.
// What comes back is only ever used as the source of an <img>, where nothing in it can run.

export interface Drawing { src: string; file: string } // file: for draw.io
interface Answer { id?: number; ready?: boolean; svg?: string; file?: string; error?: string }

const WAIT = 10_000;
const KEEP = 60;
const drawn = new Map<string, Drawing>();
const waiting = new Map<number, (answer: Answer) => void>();
let frame: Promise<Window> | null = null;
let last = 0;

export const isDiagram = (lang: string, code: string) =>
  /^mermaid$/i.test(lang) || (/^(drawio|xml)$/i.test(lang) && /^\s*<(mxfile|mxGraphModel)[\s>]/.test(code));

const late = (what: string) => new Promise<never>((_, reject) => setTimeout(() => reject(new Error(what)), WAIT));

function openFrame(): Promise<Window> {
  const el = document.createElement('iframe');
  el.setAttribute('sandbox', 'allow-scripts');
  el.setAttribute('aria-hidden', 'true');
  el.tabIndex = -1;
  el.title = 'Draws diagrams';
  el.className = 'diagram-frame';
  el.src = '/diagrams/';
  const ready = new Promise<Window>((resolve, reject) => {
    const hear = (e: MessageEvent<Answer>) => {
      if (e.source !== el.contentWindow) return;
      if (e.data.ready === true) resolve(el.contentWindow!);
      else if (e.data.ready === false) reject(new Error('the diagram viewer is not part of this build'));
      else if (e.data.id !== undefined) waiting.get(e.data.id)?.(e.data);
    };
    addEventListener('message', hear);
    // A frame that does not answer is given up, and the next diagram tries again.
    const giveUp = () => { removeEventListener('message', hear); el.remove(); frame = null; };
    closeFrame = giveUp;
  });
  document.body.append(el);
  return Promise.race([ready, late('the diagram viewer did not load')]).catch((err) => { closeFrame(); throw err; });
}
let closeFrame = () => {};

/** The picture of a diagram that was drawn before. */
export const drawnBefore = (code: string) => drawn.get(code);

export async function drawDiagram(code: string): Promise<Drawing> {
  const known = drawn.get(code);
  if (known) return known;
  const to = await (frame ??= openFrame());
  const id = ++last;
  const answer = await Promise.race([
    new Promise<Answer>((resolve) => { waiting.set(id, resolve); to.postMessage({ id, code }, '*'); }), // a page without an origin cannot be named
    late('drawing took too long'),
  ]).catch((err) => { closeFrame(); throw err; }).finally(() => waiting.delete(id));
  if (!answer.svg) throw new Error(answer.error || 'the diagram could not be read');
  const bytes = new TextEncoder().encode(answer.svg);
  const drawing = { src: 'data:image/svg+xml;base64,' + btoa(Array.from(bytes, (b) => String.fromCharCode(b)).join('')), file: answer.file ?? '' };
  drawn.set(code, drawing);
  if (drawn.size > KEEP) drawn.delete(drawn.keys().next().value!);
  return drawing;
}
