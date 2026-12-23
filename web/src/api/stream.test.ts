import { describe, expect, it, vi } from 'vitest';
import { describeFit, followStream, type Outcome, type Reply } from './stream';

class FakeSource extends EventTarget {
  readyState = 1;
  close = vi.fn(() => { this.readyState = 2; });
  say(name: string, data?: unknown) { this.dispatchEvent(Object.assign(new Event(name), { data: data === undefined ? undefined : JSON.stringify(data) })); }
}
function follow() {
  const source = new FakeSource();
  const seen: Reply[] = [];
  const ends: [Outcome, Reply][] = [];
  const stop = followStream('/x', { change: (r) => seen.push({ ...r }), end: (o, r) => ends.push([o, { ...r }]) }, () => source as unknown as EventSource);
  return { source, seen, ends, stop };
}

describe('followStream', () => {
  it('collects tokens and thoughts, and ends once', () => {
    const { source, seen, ends } = follow();
    source.say('progress', { data: {} });
    source.say('thinking', { data: { delta: 'hmm' } });
    source.say('token', { data: { delta: 'Hel' } });
    source.say('token', { data: { delta: 'lo' } });
    source.say('done', { data: { saved: { message_id: 'm1' } } });
    source.say('done', { data: {} });
    expect(seen[0]!.running).toBe(true);
    expect(ends).toEqual([['done', expect.objectContaining({ text: 'Hello', thinking: 'hmm', savedId: 'm1' })]]);
    expect(source.close).toHaveBeenCalled();
  });
  it('replaces what it has with a snapshot after a gap', () => {
    const { source, seen } = follow();
    source.say('token', { data: { delta: 'old' } });
    source.say('snapshot', { content: 'whole text', thinking: '', status: 'running' });
    source.say('token', { data: { delta: '!' } });
    expect(seen.at(-1)!.text).toBe('whole text!');
  });
  it('tells a failed reply from a lost connection', () => {
    const failed = follow();
    failed.source.say('error', { data: { error: 'model is gone' } });
    expect(failed.ends).toEqual([['error', expect.objectContaining({ error: 'model is gone' })]]);

    const lost = follow();
    lost.source.readyState = 0; // the browser connects again by itself
    lost.source.say('error');
    expect(lost.ends).toEqual([]);
    lost.source.readyState = 2;
    lost.source.say('error');
    expect(lost.ends[0]![0]).toBe('lost');
  });
  it('is silent after the chat was left', () => {
    const { source, seen, ends, stop } = follow();
    stop();
    source.say('token', { data: { delta: 'x' } });
    source.say('done', { data: {} });
    expect([seen, ends]).toEqual([[], []]);
  });
});

it('describes what did not fit', () => {
  expect(describeFit({ excerpts: [{ name: 'a.pdf', pages: [1, 2, 3, 7] }], unread_files: ['b.txt'], dropped_messages: 2 }))
    .toBe('a.pdf was excerpted to fit context (pages 1–3, 7). b.txt did not fit. 2 oldest message(s) did not fit.');
  expect(describeFit({ dropped_messages: 9, recalled_messages: 3, shortened_messages: 1 }))
    .toBe('9 oldest message(s) did not fit; parts of 3 earlier message(s) were looked up for this answer. A long earlier message was shortened.');
  expect(describeFit({ recalled_messages: 1, shortened_messages: 1 }))
    .toBe('A long earlier message was shortened, and the parts that match were looked up for this answer.');
});
