import { expect, test } from '@playwright/test';
import { ask, box, narrow, reply, signUp, watch } from './kit';

const problems = watch();

test('signs up, chats, and finds the chat again', async ({ page }) => {
  const email = await signUp(page);
  await ask(page, 'hello there');
  await expect(reply(page).locator('strong')).toHaveText('fake:1b');
  await expect(page).toHaveURL(/\/app\/c\/[0-9a-f-]{36}$/);
  await expect(page.getByRole('button', { name: 'Send' })).toBeVisible();

  await page.reload();
  await expect(reply(page)).toContainText('Reply from fake:1b');
  if (narrow(page)) await page.getByRole('button', { name: 'Back to chats' }).click();
  await expect(page.getByRole('link', { name: /hello there/ }).filter({ visible: true })).toBeVisible();

  await page.getByRole('link', { name: 'More' }).filter({ visible: true }).click();
  await page.getByRole('button', { name: 'Sign out' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Sign out' }).click();
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill('wrong password');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByText('That email and password do not match.')).toBeVisible();
  await page.getByLabel('Password').fill('password1');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('link', { name: /hello there/ }).filter({ visible: true })).toBeVisible();
});

test('answers again, switches versions, edits and deletes', async ({ page }) => {
  await signUp(page);
  await ask(page, 'first');
  await expect(reply(page)).toContainText('fake:1b');
  await page.getByRole('button', { name: 'Answer again' }).click();
  await page.getByRole('button', { name: 'Use other:1b' }).click();
  await expect(reply(page)).toContainText('other:1b');
  await expect(page.getByText('2/2')).toBeVisible();
  await page.getByRole('button', { name: 'Previous version' }).click();
  await expect(reply(page)).toContainText('fake:1b');

  await page.getByRole('button', { name: 'Edit' }).click();
  await page.getByRole('textbox', { name: 'Edit message' }).fill('second');
  await page.locator('.editing').getByRole('button', { name: 'Send' }).click();
  await expect(page.getByRole('article', { name: 'You' })).toContainText('second');
  await expect(reply(page)).toBeVisible();

  await reply(page).getByRole('button', { name: 'Delete message' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await expect(reply(page)).toHaveCount(0);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(reply(page)).toContainText('Reply from');
});

test('a reply goes on after a reload, and can be stopped', async ({ page }) => {
  await signUp(page);
  await ask(page, 'slow please');
  await expect(page.getByText('Line 2 of the reply.')).toBeVisible();
  await page.reload();
  await expect(page.getByText('Line 4 of the reply.')).toBeVisible();
  await page.getByRole('button', { name: 'Stop' }).click();
  await expect(page.getByText('Stopped before finishing.')).toBeVisible();
  await expect(page.getByText('Line 60 of the reply.')).toHaveCount(0);
});

test('markup from the model stays text', async ({ page }) => {
  await signUp(page);
  await ask(page, 'markup');
  await expect(reply(page)).toContainText('<img src=x onerror=');
  await expect(reply(page).locator('img, .md a')).toHaveCount(0);
  await expect(page).toHaveTitle('EminentAI');
});

// In both pages: the picture, its text, the file for draw.io, and a diagram that cannot be drawn.
for (const [name, open] of [
  ['the app', async (page: Page) => { await signUp(page); await ask(page, 'drawing'); }],
  ['the classic page', async (page: Page) => { await signUp(page); await page.goto('/?from=app'); await page.locator('#prompt').fill('drawing'); await page.locator('#sendBtn').click(); }],
] as const) {
  test(`draws diagrams in ${name}`, async ({ page }) => {
    const elsewhere: string[] = [];
    page.on('request', (r) => { if (/^https?:/.test(r.url()) && new URL(r.url()).host !== 'localhost:8080') elsewhere.push(r.url()); });
    await open(page);
    const picture = page.getByRole('img', { name: 'Diagram' });
    await expect(picture).toHaveCount(1);
    await expect.poll(() => picture.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBeGreaterThan(100);
    const src = (await picture.getAttribute('src'))!;
    const svg = Buffer.from(src.slice(src.indexOf(',') + 1), 'base64').toString();
    expect(svg).toContain('API (v2)');
    expect(svg).toContain('#82b366'); // storage has its color
    expect(svg).not.toMatch(/onerror|light-dark|<script/);
    await expect(page.getByText('This diagram could not be drawn: this kind of diagram is not known.')).toBeVisible();
    await expect(page.getByText('Done.', { exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'Show text' }).click();
    await expect(page.getByText('subgraph data["Data"]')).toBeVisible();
    await page.getByRole('button', { name: 'Show diagram' }).click();
    await page.evaluate(() => { Object.defineProperty(navigator, 'canShare', { value: () => false, configurable: true }); });
    const file = page.waitForEvent('download');
    await page.getByRole('button', { name: 'draw.io' }).click();
    const saved = await (await file).createReadStream();
    let xml = '';
    for await (const part of saved) xml += part;
    expect((await file).suggestedFilename()).toBe('diagram.drawio');
    expect(xml).toMatch(/^<mxfile.*<mxGraphModel.*shape=cylinder3/s);

    // The label with an <img> must have been stopped by the policy of the frame, and nothing else may go wrong.
    expect(problems.filter((p) => !(p.includes('/diagrams/x') && /Content Security Policy/.test(p)))).toEqual([]);
    problems.length = 0;
    // A frame that could reach the app would have its session.
    expect(await page.frames()[1]!.evaluate(() => window.origin)).toBe('null');
    expect(elsewhere).toEqual([]);

    // Mermaid's own layout puts Clients inside Services here, and the boxes of Clients could not be seen.
    const crowded = 'flowchart TB\n subgraph clients [Clients]\n web[Web]\n mobile[Mobile]\n merchant[Merchant]\n end\n subgraph services [Services]\n auth[Auth]\n acq[Acquisition]\n core[Core]\n risk[Risk]\n queue{{Queue}}\n end\n'
      + ' subgraph data [Data]\n users[(Users)]\n events[(Events)]\n end\n web --> auth\n web --> risk\n mobile --> auth\n merchant --> core\n auth --> core\n acq --> queue\n queue --> core\n core --> users\n acq --> events\n acq --> core\n risk --> core';
    const groups = await page.frames()[1]!.evaluate(async (code) => {
      const { file } = await (window as unknown as { draw(code: string): Promise<{ file: string }> }).draw(code);
      return [...new DOMParser().parseFromString(file, 'text/xml').querySelectorAll('mxCell[parent="1"][vertex="1"] > mxGeometry')]
        .map((g) => ['x', 'y', 'width', 'height'].map((k) => Number(g.getAttribute(k) ?? 0)));
    }, crowded);
    expect(groups).toHaveLength(3);
    for (const [i, a] of groups.entries()) {
      for (const b of groups.slice(i + 1)) expect(a[0]! < b[0]! + b[2]! && b[0]! < a[0]! + a[2]! && a[1]! < b[1]! + b[3]! && b[1]! < a[1]! + a[3]!, `groups ${JSON.stringify([a, b])}`).toBe(false);
    }
  });
}

// Buffer sends the browser back to an address that only the classic page reads.
test('the return from Buffer ends on the page with the plugins', async ({ page }) => {
  await signUp(page);
  const finished = page.waitForRequest((r) => r.url().endsWith('/api/buffer/complete'));
  await page.goto('/connect/buffer?code=a-code&state=a-state');
  expect((await finished).postDataJSON()).toEqual({ code: 'a-code', state: 'a-state' });
  await expect(page.getByText(/^Buffer was not connected/)).toBeVisible(); // nobody asked Buffer for this code
  await expect(page).toHaveURL('/app/plugins');
  await expect(page.getByRole('heading', { name: 'Buffer' })).toBeVisible();
});

// The person opens another chat before the job has started. The new chat has to be in the list, or nobody could find it.
test('a picture that starts while another chat opens is in the list', async ({ page }) => {
  await signUp(page);
  await ask(page, 'hello there');
  await expect(reply(page)).toContainText('Reply from');
  await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await page.route(/\/api\/branches\/[^/]+\/messages$/, async (route) => { if (route.request().method() === 'POST') await held; await route.continue(); });
  const asked = page.waitForRequest((r) => r.method() === 'POST' && /\/api\/branches\/[^/]+\/messages$/.test(r.url()));
  await ask(page, '/generate-image a slow lighthouse');
  await asked;
  if (narrow(page)) await page.getByRole('button', { name: 'Back to chats' }).click();
  await page.getByRole('link', { name: /hello there/ }).filter({ visible: true }).click();
  await expect(reply(page)).toContainText('Reply from');
  if (narrow(page)) await page.getByRole('button', { name: 'Back to chats' }).click();
  go();
  // Sooner than the picture is ready, because the list is read again then.
  await expect(page.getByRole('link', { name: /a slow lighthouse/ }).filter({ visible: true })).toBeVisible({ timeout: 2000 });
});

test.describe('before the picture engine is known', () => {
  test.use({ serviceWorkers: 'block' }); // or WebKit does not let the test hold the requests of the page
  // The page opened before the picture engine was set up, so it asks for the models again before a job starts.
  for (const [name, meanwhile, jobs] of [
    ['starts once when it is sent twice', async (page: Page) => {
      await box(page).fill('/generate-image a harbour');
      await box(page).press('Enter');
      await expect(box(page)).toHaveValue(/^\/generate-image a harbour/); // not taken, and not lost; on a phone, Enter starts a new line
    }, 1],
    ['is not made in a chat that was opened meanwhile', async (page: Page) => {
      if (narrow(page)) await page.getByRole('button', { name: 'Back to chats' }).click();
      await page.getByRole('link', { name: /second chat/ }).filter({ visible: true }).click();
      await expect(page.getByRole('article').filter({ hasText: 'second chat' }).first()).toBeVisible();
    }, 0],
  ] as const) {
    test(`a picture that waits for the engine ${name}`, async ({ page }) => {
      await signUp(page);
      await ask(page, 'second chat');
      await expect(reply(page)).toContainText('Reply from');
      let held: Promise<void> | null = null;
      await page.route('**/api/models', async (route) => {
        if (held) { await held; return route.continue(); }
        const answer = await route.fetch();
        return route.fulfill({ response: answer, json: { ...await answer.json(), images: false, image_models: [] } });
      });
      await page.goto('/app/new');
      await ask(page, 'first chat');
      await expect(reply(page)).toContainText('Reply from');
      let go = () => {};
      held = new Promise<void>((resolve) => { go = resolve; });
      let started = 0;
      page.on('request', (r) => { if (r.url().endsWith('/api/images/generations')) started++; });
      const again = page.waitForRequest('**/api/models');
      await ask(page, '/generate-image a harbour');
      await again;
      await meanwhile(page);
      const listed = page.waitForResponse('**/api/models');
      go();
      await listed;
      if (jobs) await expect(page.getByRole('img', { name: /harbour/ }).first()).toBeVisible();
      await page.waitForTimeout(1000); // nothing more may happen
      expect(started).toBe(jobs);
      await expect(page.getByRole('article').filter({ hasText: 'a harbour' })).toHaveCount(jobs);
    });
  }
});

test('deleting a chat stops the picture that is made for it', async ({ page }) => {
  await signUp(page);
  await ask(page, '/generate-image an endless windmill');
  await expect(page.getByRole('progressbar', { name: 'Making pictures' })).toBeVisible();
  // The picture never finishes by itself, so the wait covers slow clicks too: only stopping it fails the request.
  const stopped = page.waitForEvent('requestfailed', { predicate: (r) => r.url().endsWith('/api/images/generations'), timeout: 15000 });
  await page.getByRole('button', { name: 'Chat options' }).click();
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await stopped;
  await expect(page.getByRole('progressbar')).toHaveCount(0);
});

test('sends a picture and a document', async ({ page }) => {
  await signUp(page);
  if (narrow(page)) await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');
  await page.locator('input[type=file]').setInputFiles([{ name: 'dot.png', mimeType: 'image/png', buffer: png }, { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('some notes') }]);
  await box(page).fill('look at these');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByRole('link', { name: 'notes.txt' })).toBeVisible();
  await page.getByRole('button', { name: 'Open picture: dot.png' }).click();
  await expect(page.getByRole('dialog', { name: 'dot.png' })).toBeVisible();
  await page.getByRole('button', { name: 'Close' }).click();
  await expect(reply(page)).toContainText('Reply from');
});

test('makes and changes pictures without leaving the app', async ({ page }) => {
  await signUp(page);
  await ask(page, '/generate-image a red boat');
  await expect(reply(page).getByRole('img', { name: 'a red boat' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: 'a red boat' }).filter({ visible: true })).toBeVisible();
  // Plain words that mean the picture just made. This is where the app used to ask to open the classic page.
  await ask(page, 'make the sky darker');
  await expect(reply(page)).toHaveCount(2);
  await expect(reply(page).last().getByRole('img', { name: 'make the sky darker' })).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/c\//);
  // From the viewer into the message box.
  await reply(page).last().getByRole('button', { name: /^Open picture/ }).click();
  await page.getByRole('button', { name: 'Change this picture' }).click();
  await expect(box(page)).toHaveValue('/generate-image ');
  await expect(page.getByRole('button', { name: /^Remove / })).toBeVisible();
  // The pictures are saved with the chat.
  await page.reload();
  await expect(reply(page).last().getByRole('img', { name: 'make the sky darker' })).toBeVisible();
  // What the engine cannot do is said, and the text stays in the box.
  await box(page).fill('/generate-video rain');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByText('Videos and GIFs are not set up yet')).toBeVisible();
  await expect(box(page)).toHaveValue('/generate-video rain');
});

test('a picture goes on while another chat is open, and can be stopped', async ({ page }) => {
  await signUp(page);
  await page.getByRole('navigation', { name: 'Main' }).filter({ visible: true }).getByRole('link', { name: 'Create' }).click();
  await page.getByRole('button', { name: 'Picture Describe it' }).click();
  await expect(box(page)).toHaveValue('/generate-image ');
  await box(page).fill('/generate-image a slow boat');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByRole('progressbar', { name: 'Making pictures' })).toBeVisible();
  await expect(page).toHaveURL(/\/app\/c\//);
  const url = page.url();
  await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  await expect(page.getByRole('progressbar')).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(url);
  await expect(page.getByRole('progressbar', { name: 'Making pictures' })).toBeVisible();
  await expect(reply(page).getByRole('img', { name: 'a slow boat' })).toBeVisible({ timeout: 15000 });
  await expect(reply(page)).toHaveCount(1);

  await ask(page, '/generate-image a second slow boat');
  await expect(page.getByRole('progressbar', { name: 'Making pictures' })).toBeVisible();
  await page.getByRole('button', { name: 'Stop' }).click();
  await expect(page.getByText('Stopped.')).toBeVisible();
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(reply(page)).toHaveCount(2, { timeout: 15000 });
});

test('old addresses lead to the app, and the links that need the classic page still open there', async ({ page }) => {
  await page.goto('/');
  await expect(page).toHaveURL('/app/'); // signed out
  await signUp(page);
  await ask(page, 'hello');
  await expect(reply(page)).toBeVisible();
  const chat = page.url();
  await page.goto('/');
  await expect(page).toHaveURL('/app/');
  await page.goto(chat.replace('/app/c/', '/c/'));
  await expect(page).toHaveURL(chat);
  await expect(reply(page)).toBeVisible();
  // Links with a secret after the # were given out with the old address. A shared chat opens in the app.
  const { path } = await page.evaluate(async (id) => (await fetch(`/api/conversations/${id}/share`, { method: 'POST' })).json(), chat.split('/').at(-1)!);
  await page.goto('about:blank');
  await page.goto(path);
  await expect(page).toHaveURL(/\/app\/shared#/);
  await expect(reply(page)).toContainText('Reply from');
  await page.goto('about:blank');
  await page.goto(path.replace('/#', '/?from=app#'));
  await expect(page.locator('#sharedThread')).toContainText('Reply from');
  await page.goto('about:blank');
  await page.goto('/#reset=abc');
  await expect(page.locator('#authScreen')).toBeVisible();
  // From More: what is not built yet, and back.
  await page.goto('/?from=app&view=space');
  await expect(page.locator('#spaceView')).toBeVisible();
  if (!narrow(page)) { await page.getByRole('link', { name: 'Back to the app' }).filter({ visible: true }).first().click(); await expect(page).toHaveURL('/app/'); }
});

test('tabs remember their place, and the current tab goes to its first screen', async ({ page }) => {
  test.skip(!narrow(page), 'phones only');
  await signUp(page);
  await ask(page, 'hello');
  await expect(reply(page)).toBeVisible();
  const url = page.url();
  const bar = page.getByRole('navigation', { name: 'Main' }).filter({ visible: true });
  await bar.getByRole('link', { name: 'More' }).click();
  await expect(bar.getByRole('link', { name: 'More' })).toHaveAttribute('aria-current', 'page');
  await bar.getByRole('link', { name: 'Chats' }).click();
  await expect(page).toHaveURL(url);
  await bar.getByRole('link', { name: 'Chats' }).click();
  await expect(page).toHaveURL('/app/');
  await page.goBack();
  await expect(reply(page)).toBeVisible();
});

test('fits a phone: nothing covers the message box, targets are large, nothing scrolls sideways', async ({ page }) => {
  test.skip(!narrow(page), 'phones only');
  await signUp(page);
  await ask(page, 'long');
  await expect(page.getByText('Line 60 of the reply.')).toBeInViewport(); // followed to the end
  const bar = (await page.locator('.tabbar').boundingBox())!;
  const composer = (await page.locator('.composer').boundingBox())!;
  expect(composer.y + composer.height).toBeLessThanOrEqual(bar.y);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  for (const target of await page.locator('.tabbar a, .send, .chat-head button').filter({ visible: true }).all()) {
    const size = (await target.boundingBox())!;
    expect(Math.min(size.width, size.height)).toBeGreaterThanOrEqual(43.9);
  }
  expect(await box(page).evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThanOrEqual(16); // or iOS zooms
});

test('opens without the Mac, keeps no private data, and comes back', async ({ page, context, browserName }) => {
  test.skip(browserName === 'webkit', 'Playwright cannot take WebKit offline for service workers');
  await signUp(page);
  await ask(page, 'my secret plan');
  await expect(reply(page)).toBeVisible();
  await page.evaluate(() => navigator.serviceWorker.ready);
  await expect.poll(() => page.evaluate(() => !!navigator.serviceWorker.controller)).toBe(true);
  const kept = await page.evaluate(async () => {
    const all: string[] = [];
    for (const name of await caches.keys()) for (const r of await (await caches.open(name)).keys()) all.push(new URL(r.url).pathname);
    return all;
  });
  expect(kept.length).toBeGreaterThan(5);
  expect(kept.filter((path) => !/^\/app\/($|assets\/|icons\/|manifest\.webmanifest$)/.test(path))).toEqual([]);

  await context.setOffline(true);
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Your Mac cannot be reached' })).toBeVisible();
  await expect(page.getByText('my secret plan')).toHaveCount(0);
  await context.setOffline(false);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(reply(page)).toBeVisible();
});

test('two people on one device do not see each other', async ({ page }) => {
  await signUp(page);
  await ask(page, 'private to the first');
  await expect(reply(page)).toBeVisible();
  await page.getByRole('link', { name: 'More' }).filter({ visible: true }).click();
  await page.getByRole('button', { name: 'Sign out' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible();
  await signUp(page);
  await expect(page.getByText('No chats yet.').filter({ visible: true })).toBeVisible();
  await expect(page.getByText('private to the first')).toHaveCount(0);
});

test('nothing is cut off on More and in the message box', async ({ page }) => {
  await signUp(page);
  const cut = (selector: string) => page.locator(selector).evaluateAll((all) => all.filter((el) => el.scrollHeight > el.clientHeight + 1).map((el) => el.textContent));
  await page.getByRole('link', { name: 'More' }).filter({ visible: true }).click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeAttached();
  expect(await cut('.page .group')).toEqual([]);
  const [group, main] = await Promise.all([page.locator('.page .group').first().boundingBox(), page.locator('#main').boundingBox()]);
  expect(group!.width).toBeGreaterThan(Math.min(main!.width, 640) - 60);

  await page.getByRole('link', { name: 'Chats', exact: true }).filter({ visible: true }).click();
  if (narrow(page)) await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  expect((await box(page).boundingBox())!.height).toBeGreaterThan(36);
  await box(page).fill('one\ntwo\nthree');
  if (narrow(page)) { // a draft has to have its height again after the chat was hidden
    await page.getByRole('button', { name: 'Back to chats' }).click();
    await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  }
  await expect.poll(async () => (await box(page).inputValue()) === '' || (await cut('.composer textarea')).length === 0).toBe(true);
});

test('opens the Guide & FAQs, switches vertical sidebar tabs, expands/collapses, and loads an example into chat and agents', async ({ page }) => {
  await signUp(page);
  await page.getByRole('link', { name: 'More' }).filter({ visible: true }).click();
  await page.getByRole('button', { name: /Guide & FAQs/ }).click();
  await expect(page).toHaveURL('/app/guide');
  await expect(page.getByRole('heading', { name: 'Guide & FAQs' })).toBeVisible();
  await expect(page.getByRole('tablist', { name: 'Guide categories' })).toHaveAttribute('aria-orientation', 'vertical');

  // Switch category in the vertical second sidebar, then expand/collapse items on the right.
  await page.getByRole('tab', { name: /Slash Skills/ }).click();
  const firstBtn = page.getByRole('button', { name: /Architecture designs and diagrams/ }); // a category opens with its first entry open
  const codeSkillsBtn = page.getByRole('button', { name: /Code slash commands/ });
  const writingSkillsBtn = page.getByRole('button', { name: /Writing, planning & learning slash commands/ });
  await expect(firstBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(codeSkillsBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'false');
  await writingSkillsBtn.click();
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'true');
  await page.getByRole('button', { name: 'Collapse all' }).click();
  await expect(firstBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(codeSkillsBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'false');
  await page.getByRole('button', { name: 'Expand all' }).click();
  await expect(codeSkillsBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'true');

  // Search across all sections, then open a prompt example in Chat.
  await page.getByRole('tab', { name: /^All/ }).click();
  await page.getByRole('searchbox', { name: 'Search guide and FAQs' }).fill('claude');
  await expect(page.getByText(/OpenAI, Claude \(Anthropic\)/)).toBeVisible();
  await page.getByRole('searchbox', { name: 'Search guide and FAQs' }).fill('/code-review');
  await page.getByRole('button', { name: 'Try in Chat' }).first().click();
  await expect(page).toHaveURL('/app/new');
  await expect(box(page)).toHaveValue(/^\/code-review /);

  await page.getByRole('link', { name: 'Agents' }).filter({ visible: true }).click();
  await expect(page).toHaveURL('/app/agents');
  await expect(page.getByRole('heading', { name: 'Agents' })).toBeVisible();
  await expect(page.getByLabel('Agent role')).toBeVisible();
  await expect(page.getByLabel('Agent model')).toBeVisible();
  await page.getByRole('button', { name: 'Use example' }).click();
  await expect(page.getByLabel('Goal')).not.toHaveValue('');
});

test('the Guide has every step for the tunnel', async ({ page }) => {
  await signUp(page);
  await page.goto('/app/guide');
  await page.getByRole('searchbox', { name: 'Search guide and FAQs' }).fill('zero trust');
  await page.getByText('How do I reach the app from my iPhone anywhere').click();
  await expect(page.getByText(/http:\/\/gateway:8080\. Add nothing else/)).toBeVisible();
  await expect(page.getByText(/bash host\/tunnel\.sh https:/).filter({ visible: true }).first()).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

const list = (page: Page) => page.getByRole('region', { name: 'Chats', exact: true }).filter({ visible: true });
const toList = async (page: Page) => { if (narrow(page)) await page.goto('/app/'); };

test('projects: chats in them follow their instructions, move, and stay when the project goes', async ({ page }) => {
  await signUp(page);
  await ask(page, 'what do you know');
  await expect(reply(page)).toContainText('All I got');
  await expect(reply(page)).not.toContainText('pirate');
  await toList(page);
  await list(page).getByRole('button', { name: 'New project' }).click();
  await page.getByLabel('Name').fill('Treasure');
  await page.getByLabel('Instructions').fill('Answer as a pirate');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page).toHaveURL(/\/app\/p\/[0-9a-f-]{36}$/);
  const project = page.url();
  await expect(page.getByRole('heading', { level: 1, name: 'Treasure' })).toBeVisible();
  await expect(page.getByText('No chats yet. Start one here')).toBeVisible();

  const inside = page.getByRole('region', { name: 'Chats of the project' });
  await inside.getByRole('button', { name: 'New chat' }).click();
  await expect(page.getByRole('heading', { name: 'New chat in Treasure' })).toBeVisible();
  await page.reload(); // the address says where the chat will be
  await box(page).fill('what do you know now');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(reply(page)).toContainText('Answer as a pirate');
  await page.getByRole('button', { name: 'Open the project Treasure' }).click();
  await expect(page).toHaveURL(project);
  await expect(inside.getByRole('link')).toHaveCount(1);

  // The older chat moves in, and from then on follows the instructions too.
  await toList(page);
  await list(page).getByRole('button', { name: 'Options for what do you know', exact: true }).click();
  await page.getByRole('button', { name: 'Move to project' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Treasure' }).click();
  await expect(page.getByText('Moved to Treasure')).toBeVisible();
  await page.goto(project);
  await expect(inside.getByRole('link')).toHaveCount(2);
  await inside.getByRole('link', { name: /^what do you know(?! now)/ }).click();
  await ask(page, 'what do you know');
  await expect(reply(page).last()).toContainText('Answer as a pirate');

  // Its documents are apart from the others.
  await page.goto(project);
  await page.locator('input[type=file][aria-label="Choose documents"]').setInputFiles({ name: 'map.txt', mimeType: 'text/plain', buffer: Buffer.from('dig here') });
  await expect(page.getByRole('link', { name: 'map.txt' })).toBeVisible();
  await page.getByRole('button', { name: 'Use in chat: map.txt' }).click();
  await expect(page.getByRole('heading', { name: 'New chat in Treasure' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Remove map.txt' })).toBeVisible();
  await tab(page, 'Space');
  await expect(page.getByText(/· Treasure$/)).toBeVisible();

  await page.goto(project);
  await page.locator('#main').getByRole('button', { name: 'Options for Treasure' }).click();
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await expect(page).toHaveURL('/app/');
  await expect(list(page).getByRole('link', { name: /what do you know/ })).toHaveCount(2);
  await expect(list(page).getByRole('link', { name: /Treasure/ })).toHaveCount(0);
  await page.goto(project);
  await expect(page.getByText('This project no longer exists.')).toBeVisible();
});

test('archives a chat, finds it, and brings it back', async ({ page }) => {
  await signUp(page);
  await ask(page, 'old times');
  await expect(reply(page)).toContainText('Reply from');
  await page.getByRole('button', { name: 'Chat options' }).click();
  await page.getByRole('button', { name: 'Archive', exact: true }).click();
  await expect(list(page).getByText('No chats yet.')).toBeVisible();
  await list(page).getByRole('link', { name: 'Archived chats' }).click();
  await expect(page).toHaveURL('/app/archive');
  await page.locator('#main').getByRole('link', { name: 'old times' }).click();
  await expect(reply(page)).toContainText('Reply from');
  // Its title is not in the list, and still changes at the top.
  await page.getByRole('button', { name: 'Chat options' }).click();
  await page.getByRole('button', { name: 'Rename' }).click();
  await page.getByRole('dialog').getByRole('textbox').fill('good times');
  await page.getByRole('dialog').getByRole('button', { name: 'Rename' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'good times' })).toBeVisible();
  await page.goBack();
  await page.getByRole('button', { name: 'Restore good times' }).click();
  await expect(page.getByText('No archived chats.')).toBeVisible();
  await toList(page);
  await expect(list(page).getByRole('link', { name: /good times/ })).toBeVisible();
});

test('a temporary chat remembers while it is open, and leaves nothing behind', async ({ page }) => {
  await signUp(page);
  const saves: string[] = [];
  page.on('request', (r) => { if (r.method() === 'POST' && /\/api\/(conversations|branches|uploads)/.test(r.url())) saves.push(r.url()); });
  if (narrow(page)) await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  await page.getByRole('button', { name: 'Temporary chat' }).click();
  await expect(page.getByText('It is not saved')).toBeVisible();
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');
  await page.locator('input[type=file]').setInputFiles([{ name: 'dot.png', mimeType: 'image/png', buffer: png }, { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('the word is heron') }]);
  await expect(page.getByRole('button', { name: 'Remove notes.txt' })).toBeVisible();
  await box(page).fill('my secret');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(reply(page)).toContainText('Reply from');
  await expect(page.getByRole('button', { name: 'Open picture: dot.png' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Good response' })).toHaveCount(0);

  await ask(page, 'what do you know');
  await expect(reply(page).last()).toContainText('my secret');
  await expect(reply(page).last()).toContainText('the word is heron');
  await expect(reply(page).last()).toContainText('(1 picture)');
  await reply(page).last().getByRole('button', { name: 'Answer again' }).click();
  await page.getByRole('button', { name: 'Use other:1b' }).click();
  await expect(reply(page).last()).toContainText('my secret');
  await expect(reply(page).last()).not.toContainText('(1 picture)'); // that model cannot see
  await expect(reply(page)).toHaveCount(2);

  // It is still there after a look at another tab, and it does not make pictures, which are saved.
  await tab(page, 'More');
  await tab(page, 'Chats');
  await expect(reply(page)).toHaveCount(2);
  await ask(page, '/generate-image a boat');
  await expect(page.getByText('they are made in a normal chat')).toBeVisible();
  await expect(box(page)).toHaveValue('/generate-image a boat');

  // Leaving it stops the reply that nobody can read any more.
  await box(page).fill('slow please');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByText('Line 2 of the reply.')).toBeVisible();
  const stopped = page.waitForRequest((r) => /\/api\/generations\/[^/]+\/cancel$/.test(r.url()));
  await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  expect((await (await stopped).response())!.ok()).toBe(true);
  await expect(page.getByText('my secret')).toHaveCount(0);
  expect(saves).toEqual([]);
  expect(await page.evaluate(async () => (await (await fetch('/api/conversations')).json()).conversations)).toEqual([]);
  expect(await page.evaluate(async () => (await (await fetch('/api/files')).json()).files)).toEqual([]);
});

test('keeps notes in Dot, and counts the unread ones', async ({ page }) => {
  await signUp(page);
  await tab(page, 'More');
  await page.getByRole('button', { name: /^Dot/ }).click();
  await expect(page.getByText('No notes yet.')).toBeVisible();
  for (const title of ['Book the train', 'Call Ana']) {
    await page.getByRole('button', { name: 'New note' }).click();
    await page.getByLabel('Title').fill(title);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText(title, { exact: true })).toBeVisible();
  }
  const badge = page.getByRole('navigation', { name: 'Main' }).filter({ visible: true }).locator('.badge');
  await expect(badge).toHaveText('2');
  await page.getByRole('button', { name: 'Mark as read: Call Ana' }).click();
  await expect(badge).toHaveText('1');
  await page.getByRole('button', { name: 'Mark as unread: Call Ana' }).click();
  await expect(badge).toHaveText('2');
  await page.getByRole('button', { name: 'Mark all as read' }).click();
  await expect(badge).toHaveCount(0);
  await page.getByRole('button', { name: 'Delete Call Ana' }).click();
  await expect(page.getByText('Call Ana', { exact: true })).toHaveCount(0);
  await expect(page.getByText('Book the train', { exact: true })).toBeVisible();
});

test.describe(() => {
  test.use({ serviceWorkers: 'block' }); // WebKit cannot fake a reply while one is active
  // Buffer itself is never asked: these replies are made up.
  test('posts a picture with Buffer only after the button is pressed', async ({ page }) => {
    let connected = false;
    await page.route('**/api/plugins', (route) => route.fulfill({ json: { plugins: [{ id: 'b', name: 'Buffer', config: { slug: 'buffer' }, enabled: true, policy_profile: 'ask', connected }] } }));
    await page.route('**/api/buffer/channels', (route) => route.fulfill({ json: { channels: [{ id: 'yt', name: 'Clips', service: 'youtube', usable: false }, { id: 'ig', name: 'Boats', service: 'instagram', usable: true }] } }));
    const posts: unknown[] = [];
    await page.route('**/api/buffer/posts', (route) => {
      posts.push(route.request().postDataJSON());
      return posts.length === 1 ? route.fulfill({ status: 502, json: { error: 'Buffer said: the caption is missing' } }) : route.fulfill({ status: 201, json: { status: 'draft' } });
    });
    await signUp(page);
    await ask(page, '/generate-image a red boat');
    const picture = reply(page).getByRole('button', { name: 'Open picture: a red boat' });
    await picture.click();
    await expect(page.getByRole('button', { name: 'Share or save' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Post with Buffer' })).toHaveCount(0); // not connected
    connected = true;
    await page.reload();
    await picture.click();
    await page.getByRole('button', { name: 'Post with Buffer' }).click();
    const dialog = page.getByRole('dialog', { name: 'Post with Buffer' });
    await expect(dialog.getByLabel('Channel')).toHaveValue('ig');
    expect(posts).toEqual([]);
    await dialog.getByRole('button', { name: 'Save draft in Buffer' }).click();
    await expect(dialog.getByRole('alert')).toHaveText('Buffer said: the caption is missing');
    await dialog.getByLabel('Text').fill('Ahoy');
    await dialog.getByRole('button', { name: 'Save draft in Buffer' }).click();
    await expect(page.getByText('The draft is in Buffer')).toBeVisible();
    await expect(dialog).toHaveCount(0);
    expect(posts[1]).toEqual({ channel_id: 'ig', text: 'Ahoy', mode: 'draft', ai_made: true, pictures: [{ id: expect.stringMatching(/^[0-9a-f-]{36}$/), alt: 'a red boat' }] });
  });
});

async function signInAdmin(page: Page, browser: string) { // made by run.sh
  await page.goto('/app/');
  await page.getByLabel('Email').fill(`admin-${browser}@example.com`);
  await page.getByLabel('Password').fill('password1');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Chats' }).filter({ visible: true })).toBeVisible();
}
const tab = (page: Page, name: string) => page.getByRole('link', { name, exact: true }).filter({ visible: true }).click();
const run = async (page: Page, role: string, folder: string, goal: string) => {
  await page.getByLabel('Agent role').selectOption(role);
  await page.getByLabel('Project folder').selectOption({ label: folder });
  await page.getByLabel('Goal').fill(goal);
  await page.getByRole('button', { name: 'Run agent' }).click();
};

test('allows a folder, reviews it, and changes it only with permission', async ({ page }, info) => {
  const folder = 'demo-' + info.project.name; // every browser has its own
  await signInAdmin(page, info.project.name);
  await tab(page, 'Space');
  await page.getByRole('button', { name: 'Add folder' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('/Users/me/Projects', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: folder, exact: true }).click();
  await expect(dialog.getByRole('button', { name: 'src' })).toBeVisible();
  await dialog.getByRole('button', { name: `Allow “${folder}”` }).click();
  await expect(page.getByLabel(`What agents may do in ${folder}`, { exact: true })).toHaveValue('read');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

  await tab(page, 'Agents');
  const active = page.getByRole('region', { name: 'Active agent run' });
  await run(page, 'code-reviewer', folder + ' (read only)', 'read notes.txt');
  await expect(active.locator('.agent-answer')).toContainText('The demo code is 4711.');

  // A role that writes asks for the folder first, and then for every change.
  await run(page, 'engineer', folder + ' (read only)', 'write out.txt: made by the agent');
  await page.getByRole('dialog').getByRole('button', { name: 'Allow and run' }).click();
  await expect(active.getByText('Approval required')).toBeVisible();
  await expect(active.locator('.callout')).toContainText('made by the agent');
  await active.getByRole('button', { name: 'Reject' }).click();
  await expect(active.locator('.pill').first()).not.toHaveText(/approval/i);
  await run(page, 'code-reviewer', folder, 'read out.txt');
  await expect(active).toContainText(/not found|no such file|does not exist/i);

  await run(page, 'engineer', folder, 'write out.txt: made by the agent');
  await active.getByRole('button', { name: 'Approve' }).click();
  await expect(active.locator('.agent-answer')).toBeVisible();
  await run(page, 'code-reviewer', folder, 'read out.txt');
  await expect(active.locator('.agent-answer')).toContainText('second line');

  await tab(page, 'Space');
  await page.getByRole('button', { name: `Remove ${folder}`, exact: true }).click();
  await page.getByRole('dialog').getByRole('button').last().click();
  await expect(page.getByLabel(`What agents may do in ${folder}`, { exact: true })).toHaveCount(0);
});

test('the classic page runs agents in an allowed folder', async ({ page }, info) => {
  const folder = 'classic-' + info.project.name;
  await signInAdmin(page, info.project.name);
  const made = await page.evaluate((path) => fetch('/api/workspace/folders', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path, access: 'read' }) }).then((r) => r.status), folder);
  expect(made).toBe(201);
  await page.goto('/?from=app&view=agents');
  await page.locator('#agentFolderSelect').selectOption({ label: folder + ' (read only)' });
  await page.locator('#agentSelect').selectOption('code-reviewer');
  await page.locator('#goal').fill('read notes.txt');
  await page.locator('#runBtn').click();
  await expect(page.locator('#agentView')).toContainText('The demo code is 4711.');
  await page.locator('#agentSelect').selectOption('engineer');
  await page.locator('#goal').fill('write out.txt: no');
  await page.locator('#runBtn').click();
  await expect(page.getByText(/is read only/)).toBeVisible();
});

test.describe(() => {
  test.use({ serviceWorkers: 'block' }); // WebKit cannot fake a reply while one is active
  test('says why agents have no files: another account, or the folder service is off', async ({ page }) => {
    await signUp(page);
    await tab(page, 'Agents');
    await expect(page.getByText('Agents have no folder here')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Run agent' })).toBeDisabled();
    await page.route('**/api/workspace', (route) => route.fulfill({ json: { status: 'offline', detail: 'the folder service is not running', root: '/Users/me/Projects', can_manage: true, folders: [] } }));
    await tab(page, 'Space');
    await expect(page.getByText('Agents cannot reach your project folders')).toBeVisible();
    await expect(page.getByText('bash host/workspace.sh')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add folder' })).toHaveCount(0);
  });
});

test('keeps documents in Space and uses one in a chat', async ({ page }) => {
  await signUp(page);
  await tab(page, 'Space');
  await expect(page.getByText('No documents yet.')).toBeVisible();
  await page.locator('input[type=file][aria-label="Choose documents"]').setInputFiles({ name: 'style.txt', mimeType: 'text/plain', buffer: Buffer.from('be brief') });
  await page.getByRole('button', { name: 'Use in chat: style.txt' }).click();
  await expect(page).toHaveURL('/app/new');
  await box(page).fill('what does it say?');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(reply(page)).toContainText('Reply from');
  await expect(page.getByRole('link', { name: 'style.txt' })).toBeVisible();
  await tab(page, 'Space');
  await page.getByRole('button', { name: 'Delete style.txt' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('No documents yet.')).toBeVisible();
});
