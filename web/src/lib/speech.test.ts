import { expect, it } from 'vitest';
import { encodeWav, insertAt, parts, spoken } from './speech';

it('makes a WAV file that the gateway accepts', () => {
  const { wav, silent } = encodeWav(new Float32Array([0, 1, -1, 2, 0.5]));
  const view = new DataView(wav);
  const text = (at: number, n: number) => String.fromCharCode(...new Uint8Array(wav, at, n));
  expect([text(0, 4), text(8, 8), text(36, 4)]).toEqual(['RIFF', 'WAVEfmt ', 'data']);
  expect([view.getUint32(4, true), view.getUint16(22, true), view.getUint32(24, true), view.getUint16(34, true), view.getUint32(40, true)]).toEqual([46, 1, 16000, 16, 10]);
  expect([0, 1, 2, 3].map((i) => view.getInt16(44 + i * 2, true))).toEqual([0, 32767, -32767, 32767]); // too loud is cut, and does not wrap
  expect(silent).toBe(false);
  expect(encodeWav(new Float32Array(100).fill(0.002)).silent).toBe(true);
});

it('puts dictated words at the cursor', () => {
  expect(insertAt('', 0, 'hello')).toEqual({ text: 'hello', at: 5 });
  expect(insertAt('Say it', 3, 'please')).toEqual({ text: 'Say please it', at: 10 });
  expect(insertAt('Say .', 4, 'please')).toEqual({ text: 'Say please.', at: 10 });
});

it('reads words, not markup, code or pictures', () => {
  expect(spoken('# Title\n\nSome **bold** and *thin* `code` with a [link](https://x.example/a).\n\n- one\n- two')).toBe('Title\nSome bold and thin code with a link.\none\ntwo');
  expect(spoken('Run this:\n\n```sh\nrm -rf /\n```\n\nDone.')).toBe('Run this:\nCode block.\nDone.');
  expect(spoken('Not closed:\n```js\nlet a = 1;')).toBe('Not closed:\nCode block.');
  expect(spoken('| A | B |\n|---|---|\n| 1 | 2 |')).toBe('A, B.\n1, 2.');
  expect(spoken('![A cat](/api/uploads/0b1c)')).toBe('Picture.');
  expect(spoken('2 * 3 * 4 and snake_case_name')).toBe('2 * 3 * 4 and snake_case_name');
});

it('speaks long text in parts, and loses nothing', () => {
  const text = 'One is here. Two is here! Three?\nA new line ' + 'word '.repeat(80);
  const all = parts(text, 30);
  expect(all.slice(0, 3)).toEqual(['One is here. Two is here!', 'Three?', expect.stringMatching(/^A new line word/)]);
  expect(all.join(' ').replace(/\s+/g, ' ')).toBe(text.replace(/\s+/g, ' ').trim());
});
