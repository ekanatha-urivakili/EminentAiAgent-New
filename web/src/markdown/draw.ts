// Diagrams are drawn by the page at /diagrams/, in a hidden frame that has no origin, no session and no network.
// What comes back is only ever used as the source of an <img>, where nothing in it can run.

export interface Drawing { src: string; file: string } // file: for draw.io
interface Frame { to: Window; close(): void }
interface Answer { id?: number; ready?: boolean; svg?: string; file?: string; error?: string }

const WAIT = 10_000;
const LOAD = 60_000; // the viewer has 1.8 MB, and a phone may be on a slow connection
const KEEP = 60;
const drawn = new Map<string, Drawing>();
const waiting = new Map<number, (answer: Answer) => void>();
let frame: Promise<Frame> | null = null;
let last = 0;

export const isDiagram = (lang: string, code: string) =>
  /^mermaid$/i.test(lang) || (/^(drawio|xml)$/i.test(lang) && /^\s*<(mxfile|mxGraphModel)[\s>]/.test(code));

const late = (what: string, wait = WAIT) => new Promise<never>((_, reject) => setTimeout(() => reject(new Error(what)), wait));

function openFrame(): Promise<Frame> {
  const el = document.createElement('iframe');
  el.setAttribute('sandbox', 'allow-scripts');
  el.setAttribute('aria-hidden', 'true');
  el.tabIndex = -1;
  el.title = 'Draws diagrams';
  el.className = 'diagram-frame';
  el.src = '/diagrams/';
  let hear: (e: MessageEvent<Answer>) => void;
  // A frame that does not answer is given up, and the next diagram tries again. This closes only this one: a drawing
  // that is late must not close the frame that replaced it.
  const close = () => { removeEventListener('message', hear); el.remove(); if (frame === opened) frame = null; };
  const ready = new Promise<Frame>((resolve, reject) => {
    hear = (e) => {
      if (e.source !== el.contentWindow) return;
      if (e.data.ready === true) resolve({ to: el.contentWindow!, close });
      else if (e.data.ready === false) reject(new Error('the diagram viewer is not part of this build'));
      else if (e.data.id !== undefined) waiting.get(e.data.id)?.(e.data);
    };
    addEventListener('message', hear);
  });
  document.body.append(el);
  const opened = Promise.race([ready, late('the diagram viewer did not load', LOAD)]).catch((err) => { close(); throw err; });
  return opened;
}

/** The picture of a diagram that was drawn before. */
export const drawnBefore = (code: string) => drawn.get(code);

export async function drawDiagram(code: string): Promise<Drawing> {
  const known = drawn.get(code);
  if (known) return known;
  const { to, close } = await (frame ??= openFrame());
  const id = ++last;
  const answer = await Promise.race([
    new Promise<Answer>((resolve) => { waiting.set(id, resolve); to.postMessage({ id, code }, '*'); }), // a page without an origin cannot be named
    late('drawing took too long'),
  ]).catch((err) => { close(); throw err; }).finally(() => waiting.delete(id));
  if (!answer.svg) throw new Error(answer.error || 'the diagram could not be read');
  const bytes = new TextEncoder().encode(answer.svg);
  const drawing = { src: 'data:image/svg+xml;base64,' + btoa(Array.from(bytes, (b) => String.fromCharCode(b)).join('')), file: answer.file ?? '' };
  drawn.set(code, drawing);
  if (drawn.size > KEEP) drawn.delete(drawn.keys().next().value!);
  return drawing;
}
