import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { drawDiagram } from './draw';

// A page with frames that answer only when the test says so.
interface Frame { contentWindow: { postMessage(message: { id: number; code: string }): void }; asked: { id: number; code: string }[]; open: boolean }
let frames: Frame[] = [];
let listeners = new Set<(e: unknown) => void>();
const hear = (frame: Frame, data: unknown) => { for (const fn of [...listeners]) fn({ source: frame.contentWindow, data }); };

beforeEach(() => {
  frames = [];
  listeners = new Set();
  vi.useFakeTimers();
  vi.stubGlobal('addEventListener', (_: string, fn: (e: unknown) => void) => listeners.add(fn));
  vi.stubGlobal('removeEventListener', (_: string, fn: (e: unknown) => void) => listeners.delete(fn));
  vi.stubGlobal('document', {
    createElement: () => {
      const frame: Frame & { setAttribute(): void; remove(): void } = {
        asked: [], open: true, contentWindow: { postMessage: (message) => { frame.asked.push(message); } }, setAttribute() {}, remove() { frame.open = false; },
      };
      frames.push(frame);
      return frame;
    },
    body: { append() {} },
  });
});
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });

it('a drawing that is late does not close the frame that replaced its own', async () => {
  const first = drawDiagram('one').catch((err: Error) => err.message);
  hear(frames[0]!, { ready: true });
  await vi.advanceTimersByTimeAsync(5000);
  const second = drawDiagram('two').catch((err: Error) => err.message);
  await vi.advanceTimersByTimeAsync(5000);
  expect(await first).toBe('drawing took too long');
  expect(frames[0]!.open).toBe(false);

  const third = drawDiagram('three');
  expect(frames).toHaveLength(2);
  await vi.advanceTimersByTimeAsync(5000); // now the second one is late, too
  expect(await second).toBe('drawing took too long');
  expect(frames[1]!.open).toBe(true);
  hear(frames[1]!, { ready: true });
  await vi.advanceTimersByTimeAsync(0);
  hear(frames[1]!, { id: frames[1]!.asked[0]!.id, svg: '<svg/>', file: '<mxfile/>' });
  expect(await third).toEqual({ src: 'data:image/svg+xml;base64,' + btoa('<svg/>'), file: '<mxfile/>' });
});

it('waits for the viewer on a slow connection', async () => {
  vi.resetModules();
  const slow = (await import('./draw')).drawDiagram('four');
  await vi.advanceTimersByTimeAsync(45_000);
  hear(frames[0]!, { ready: true });
  await vi.advanceTimersByTimeAsync(0);
  hear(frames[0]!, { id: frames[0]!.asked[0]!.id, svg: '<svg/>', file: '' });
  expect((await slow).src).toContain('data:image/svg+xml');
});
