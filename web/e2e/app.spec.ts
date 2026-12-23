import { expect, test, type Page } from '@playwright/test';

const narrow = (page: Page) => (page.viewportSize()?.width ?? 0) <= 860;
const box = (page: Page) => page.getByRole('combobox', { name: 'Message' });
const reply = (page: Page) => page.getByRole('article', { name: 'EminentAI', exact: true });

async function signUp(page: Page) {
  const email = `t${Date.now()}${Math.random().toString(36).slice(2, 7)}@example.com`;
  await page.goto('/app/');
  await page.getByRole('button', { name: 'Create an account' }).click();
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password', { exact: true }).fill('password1');
  await page.getByLabel('Repeat the password').fill('password1');
  await page.getByRole('button', { name: 'Create account' }).click();
  await expect(page.getByRole('heading', { name: 'Chats' }).filter({ visible: true })).toBeVisible();
  return email;
}
async function ask(page: Page, text: string) {
  if (narrow(page) && !(await box(page).isVisible())) await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
  await box(page).fill(text);
  await page.getByRole('button', { name: 'Send' }).click();
}

// A blocked script or style, or an error in the code, fails any test.
let problems: string[] = [];
test.beforeEach(async ({ page, context }) => {
  problems = [];
  // Every test is another visitor, or the limit of 10 new accounts a minute would stop them.
  await context.setExtraHTTPHeaders({ 'X-Test-IP': '10.' + Array.from({ length: 3 }, () => Math.floor(Math.random() * 256)).join('.') });
  page.on('pageerror', (err) => problems.push(err.message));
  page.on('console', (msg) => { if (msg.type() === 'error' && !/Failed to load resource|ERR_|Fetch API cannot load|access control checks/i.test(msg.text())) problems.push(msg.text()); });
});
test.afterEach(() => expect(problems).toEqual([]));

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

test('a picture command goes on in the classic page, and is not sent by itself', async ({ page }) => {
  await signUp(page);
  await ask(page, '/generate-image a red boat');
  await page.getByRole('dialog').getByRole('button', { name: 'Open' }).click();
  await expect(page.locator('#prompt')).toHaveValue('/generate-image a red boat');
  await expect(page).toHaveURL('/');
  await page.getByRole('link', { name: 'Back to the app' }).click();
  await expect(page).toHaveURL('/app/');
  // A tab that is not built yet leads to the right place in the classic page, too.
  await page.goto('/?from=app&view=space');
  await expect(page.locator('#spaceView')).toBeVisible();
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
  const codeSkillsBtn = page.getByRole('button', { name: /Code slash commands/ });
  const writingSkillsBtn = page.getByRole('button', { name: /Writing & planning slash commands/ });
  await expect(codeSkillsBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'false');
  await writingSkillsBtn.click();
  await expect(writingSkillsBtn).toHaveAttribute('aria-expanded', 'true');
  await page.getByRole('button', { name: 'Collapse all' }).click();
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
