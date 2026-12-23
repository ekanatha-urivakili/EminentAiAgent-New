import type { Fit } from './types';

export interface Reply { text: string; thinking: string; error: string; fit: Fit | null; savedId: string; running: boolean }
export type Outcome = 'done' | 'cancelled' | 'error' | 'lost';
export interface StreamHandlers { change(reply: Reply): void; end(outcome: Outcome, reply: Reply): void }

/** Follows a reply. The browser reconnects by itself and names the last event it got. */
export function followStream(url: string, on: StreamHandlers, open: (url: string) => EventSource = (u) => new EventSource(u)): () => void {
  const reply: Reply = { text: '', thinking: '', error: '', fit: null, savedId: '', running: false };
  const source = open(url);
  let live = true;
  const close = () => { live = false; source.close(); };
  const end = (outcome: Outcome) => { if (!live) return; close(); on.end(outcome, reply); };
  const listen = (name: string, fn: (data: Record<string, unknown>) => void) =>
    source.addEventListener(name, (e) => { if (live) fn(JSON.parse((e as MessageEvent<string>).data)); });
  const text = (v: unknown) => (typeof v === 'string' ? v : '');
  const inner = (e: Record<string, unknown>) => (e.data ?? {}) as Record<string, unknown>;
  const saved = (d: Record<string, unknown>) => { reply.savedId = text((d.saved as Record<string, unknown> | undefined)?.message_id); };

  // A snapshot replaces what came before. It has its fields at the top, unlike the other events.
  listen('snapshot', (e) => {
    reply.text = text(e.content); reply.thinking = text(e.thinking); reply.running = e.status === 'running';
    on.change(reply);
  });
  listen('progress', () => { reply.running = true; on.change(reply); });
  listen('context', (e) => { reply.fit = inner(e) as Fit; });
  listen('thinking', (e) => { reply.thinking += text(inner(e).delta); on.change(reply); });
  listen('token', (e) => { reply.text += text(inner(e).delta); on.change(reply); });
  listen('done', (e) => { saved(inner(e)); end('done'); });
  listen('cancelled', (e) => { saved(inner(e)); end('cancelled'); });
  // The gateway sends "error" events with data. The browser uses the same name, without data, for the connection.
  source.addEventListener('error', (e) => {
    const data = (e as MessageEvent<string>).data;
    if (data) { const d = inner(JSON.parse(data)); reply.error = text(d.error) || 'The reply failed.'; saved(d); end('error'); }
    else if (source.readyState === 2) end('lost');
  });
  return close;
}

function pageRanges(pages: number[]): string {
  const runs: [number, number][] = [];
  for (const p of pages) {
    const last = runs.at(-1);
    if (last && p === last[1] + 1) last[1] = p; else runs.push([p, p]);
  }
  return runs.map(([a, b]) => (a === b ? a : `${a}–${b}`)).join(', ');
}

export function describeFit(fit: Fit): string {
  const parts = (fit.excerpts ?? []).map((x) => `${x.name} was excerpted to fit context${x.pages ? ` (pages ${pageRanges(x.pages)})` : ''}.`);
  if (fit.unread_files) parts.push(`${fit.unread_files.join(', ')} did not fit.`);
  if (fit.dropped_messages) parts.push(`${fit.dropped_messages} oldest message(s) did not fit${fit.recalled_messages ? `; parts of ${fit.recalled_messages} earlier message(s) were looked up for this answer` : ''}.`);
  if (fit.shortened_messages) parts.push(`A long earlier message was shortened${fit.recalled_messages && !fit.dropped_messages ? ', and the parts that match were looked up for this answer' : ''}.`);
  return parts.join(' ');
}
