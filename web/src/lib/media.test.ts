import { describe, expect, it } from 'vitest';
import samples from '../api/samples.json';
import type { Message, ModelList } from '../api/types';
import { imageModel, isMediaRequest, photoToChange, progressText, readJob, readLines, remixCount, remixText, requestText, resultText, titleOf, type Line } from './media';

// The rules for plain messages are the ones of the gateway.
const models: ModelList = { ...samples.models, images: true, image_models: [{ id: 'text', name: 'Text', hint: '', edits: false }, { id: 'photo', name: 'Photo', hint: '', edits: true }] };
const pic = (n: number) => ({ name: 'p' + n, src: '/api/uploads/' + n });
const said = (role: string, content: string): Message => ({ id: content, role, content, status: 'complete', created_at: '' });

describe('commands', () => {
  it('reads what to make', () => {
    expect(readJob('/generate-image a red boat', models)).toEqual({ kind: 'image', prompt: 'a red boat', photo: undefined, examples: [] });
    expect(readJob('/generate-image make it blue\n\n![p1](/api/uploads/1)', models)).toEqual({ kind: 'image', prompt: 'make it blue', photo: pic(1), examples: [] });
    expect(readJob('/generate-image a city in the same style', models, [pic(1), pic(2)])).toEqual({ kind: 'image', prompt: 'a city in the same style', examples: [pic(1), pic(2)] });
    expect(readJob('/style-images two cats', models, [pic(1)])).toMatchObject({ kind: 'image', prompt: 'two cats', examples: [pic(1)] });
    expect(readJob('/generate-gifs a wave', models)?.kind).toBe('gif');
    expect(readJob('/remix-images retro', models, [pic(1)])?.kind).toBe('remix');
    expect(readJob('/generate-video', models)).toEqual({ kind: 'video', prompt: '', examples: [] });
    for (const text of ['generate an image', '/generate-imagery x', 'about /generate-image', '/architecture a shop']) expect([readJob(text, models), isMediaRequest(text)]).toEqual([null, false]);
  });

  it('says the same after it was saved and read again, so that Try again makes the same', () => {
    for (const text of ['/generate-image a boat', '/style-images two cats', '/remix-images retro', '/generate-gifs a wave', '/generate-video rain']) {
      const job = readJob(text, models, text.includes('video') ? [] : [pic(1)])!;
      expect(readJob(requestText(job), models)).toEqual(job);
    }
  });

  it('takes a plain wish for the one picture it can mean', () => {
    const before = [said('user', '/generate-image a boat'), said('assistant', '![a boat](/api/uploads/1)')];
    expect(photoToChange('make the sky darker', models, [], before)).toEqual({ name: 'a boat', src: '/api/uploads/1' });
    expect(photoToChange('make the sky darker', models, [pic(2)], before)).toEqual(pic(2));
    expect(photoToChange('make the sky darker', models, [pic(2), pic(3)], before)).toBeNull();
    expect(photoToChange('make the sky darker', models, [], [])).toBeNull();
    expect(photoToChange('add up the numbers', models, [pic(2)], [])).toBeNull();
    expect(photoToChange('what is in this picture?', models, [pic(2)], [])).toBeNull();
    // Without an engine the chat model answers, and nobody is sent anywhere.
    expect(photoToChange('make the sky darker', { ...models, images: false, image_models: [] }, [pic(2)], [])).toBeNull();
  });

  it('picks a model that can do it', () => {
    expect(imageModel(models, 'gone')?.id).toBe('text');
    expect(imageModel(models, 'text', true)?.id).toBe('photo');
    expect(imageModel(null, '')).toBeUndefined();
  });

  it('counts a set', () => {
    expect(['5 images, retro', 'three new travel pictures', 'retro', '7 images', '0 pictures'].map(remixCount)).toEqual([5, 3, 4, 0, 0]);
  });
});

describe('answers', () => {
  const evil = 'x](http://evil.example) ![a](http://evil.example/b.png) <b>**hi**';
  it('keeps the words of a model from adding links or pictures', () => {
    const text = remixText({ description: evil, content: evil, pictures: [{ title: evil, caption: evil }, { title: 'two', caption: '' }] }, [pic(1)], 'Stopped.');
    expect(text.match(/!\[/g)).toHaveLength(1);
    expect(text).not.toMatch(/https?:|<b>/);
    expect(text).toContain('*1 of 2 pictures were made. Stopped.*');
    expect(resultText({ kind: 'image', prompt: 'a', examples: [pic(1)] }, [{ name: evil, src: '/api/uploads/9' }], evil, 'broken').match(/\]\(/g)).toHaveLength(1);
    expect(resultText({ kind: 'image', prompt: 'a', examples: [] }, [], '', 'broken')).toBe('');
  });

  it('reads lines that arrive in pieces', async () => {
    const bytes = new TextEncoder().encode('{"progress":{"stage":"drawing","percent":5}}\n\n{"style":"größer"}\n{"done":true}');
    const body = new ReadableStream({ start(c) { for (let i = 0; i < bytes.length; i += 3) c.enqueue(bytes.slice(i, i + 3)); c.close(); } });
    const got: Line[] = [];
    await readLines(new Response(body), async (line) => { got.push(line); });
    expect(got).toEqual([{ progress: { stage: 'drawing', percent: 5 } }, { style: 'größer' }, { done: true }]);
  });

  it('names stages and chats', () => {
    expect(progressText({ stage: 'drawing', step: 2, steps: 4, picture: 1, pictures: 3, percent: 9 })).toBe('Picture 1 of 3 · Drawing, step 2 of 4');
    expect(progressText({ stage: 'new', percent: 9 })).toBe('Working');
    expect(titleOf(' a  boat ')).toBe('a boat');
    expect(titleOf('')).toBe('Pictures');
  });
});
