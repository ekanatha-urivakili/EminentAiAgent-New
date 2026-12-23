import { expect, it } from 'vitest';
import type { Message } from '../api/types';
import { forModel } from './temporary';

const said = (role: string, content: string, files?: Message['files']): Message => ({ id: content.slice(0, 9), role, content, files, status: 'complete', created_at: '' });
const pic = (data: string) => `![p](data:image/png;base64,${data})`;

it('sends the documents, and only the newest pictures', () => {
  const chat = [said('user', 'one\n\n' + pic('AAAA')), said('assistant', 'reply'), said('user', 'two\n\n' + pic('BBBB') + '\n' + pic('CCCC'), [{ id: '', name: 'a.txt', text: 'hello' }]), said('assistant', 'reply'), said('user', 'three')];
  expect(forModel(chat, true)).toEqual({ left: 0, messages: [
    { role: 'user', content: 'one\n\n[image: p]' }, { role: 'assistant', content: 'reply' },
    { role: 'user', content: 'two\n\n[image: p]\n[image: p]', images: ['BBBB', 'CCCC'], documents: [{ name: 'a.txt', text: 'hello' }] },
    { role: 'assistant', content: 'reply' }, { role: 'user', content: 'three' },
  ] });
  expect(forModel(chat, false).messages.some((m) => m.images)).toBe(false); // a model without vision would fail
});

it('says how many of the oldest messages do not fit, and always sends the question', () => {
  const long = 'é'.repeat(20 * 1024); // 40 KB
  const chat = [said('user', 'first'), said('assistant', long), said('user', long), said('assistant', long), said('user', 'question')];
  const sent = forModel(chat, true);
  expect([sent.messages.length, sent.left, sent.messages.at(-1)!.content]).toEqual([3, 2, 'question']);
  expect(forModel([said('user', long.repeat(3))], true)).toMatchObject({ left: 0, messages: [{ role: 'user' }] });
});
