import { createHmac } from 'node:crypto';
import { expect, test, type Locator, type Page } from '@playwright/test';
import { ask, box, narrow, reply, signUp, watch } from './kit';

watch();

// The pages behind More.

const open = async (page: Page, name: string, heading = name) => {
  await page.goto('/app/more');
  await page.getByRole('button', { name: new RegExp('^' + name) }).click();
  await expect(page.getByRole('heading', { name: heading, level: 1 })).toBeVisible();
};
const choose = (page: Page, label: string) => page.locator('.segments label').filter({ hasText: label }).click();
const fits = async (page: Page) => expect(await page.evaluate(() => [...document.querySelectorAll('.page *')].filter((el) => el.getBoundingClientRect().right > innerWidth + 1 && !el.closest('.chips, .code-mini, .sr-only')).map((el) => el.outerHTML.slice(0, 120)))).toEqual([]);

test('settings are kept in the account, and reach the model', async ({ page }) => {
  await signUp(page);
  await open(page, 'Settings');
  await fits(page);
  await page.getByLabel('Display name').fill('Robin');
  await page.getByLabel('How should EminentAI answer?').fill('Always answer in verse');
  await page.getByRole('switch', { name: 'Use these instructions' }).check();
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
  const saved = page.waitForResponse((r) => r.url().endsWith('/api/settings') && r.request().method() === 'PUT' && r.request().postData()!.includes('sepia'));
  await page.getByLabel('Theme', { exact: true }).selectOption('sepia');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'sepia');
  await saved;

  await page.reload();
  await expect(page.getByLabel('Display name')).toHaveValue('Robin');
  await expect(page.getByRole('switch', { name: 'Use these instructions' })).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'sepia');
  await choose(page, 'Dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
});

test.describe('settings that arrive late', () => {
  test.use({ serviceWorkers: 'block' }); // WebKit cannot fake a reply while one is active

  // Saving writes whole documents, so a page that does not know them yet would erase them.
  test('cannot be edited before they are known, and a choice made earlier erases nothing', async ({ page }) => {
    await signUp(page);
    await open(page, 'Settings');
    await page.getByLabel('Display name').fill('Robin');
    await page.getByLabel('How should EminentAI answer?').fill('Always answer in verse');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    const sepia = page.waitForResponse((r) => r.request().method() === 'PUT' && r.request().postData()!.includes('sepia'));
    await page.getByLabel('Theme', { exact: true }).selectOption('sepia');
    await sepia;

    let release = () => {};
    const held = new Promise<void>((done) => { release = done; });
    let reads = 0;
    await page.route('**/api/settings', async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      if (++reads > 1) return route.continue();
      await held;
      return route.fulfill({ status: 500, json: { error: 'no' } });
    });
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();
    await expect(page.locator('.page > [aria-busy]')).toHaveText('Loading…');
    await expect(page.getByLabel('Display name')).toHaveCount(0);
    release();
    await expect(page.getByText('Your settings could not be loaded.')).toBeVisible();
    await expect(page.getByLabel('Display name')).toHaveCount(0);

    await page.getByRole('button', { name: 'More' }).first().click();
    const saved = page.waitForRequest((r) => r.url().endsWith('/api/settings') && r.method() === 'PUT');
    await page.getByRole('switch', { name: 'Show thinking' }).click();
    expect((await saved).postDataJSON()).toMatchObject({ preferences: { theme: 'sepia', expand_thinking: true } });
    await open(page, 'Settings');
    await expect(page.getByLabel('Display name')).toHaveValue('Robin');
    await expect(page.getByLabel('How should EminentAI answer?')).toHaveValue('Always answer in verse');
  });
});

/** The code that an authenticator app shows for a key. */
function totp(key: string): string {
  const bits = [...key.replace(/\s/g, '')].map((c) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('');
  const secret = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)));
  const hash = createHmac('sha1', secret).update(counter).digest();
  return String((hash.readUInt32BE(hash[19]! & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0');
}

test.describe('with replies that the test makes up', () => {
  test.use({ serviceWorkers: 'block' }); // WebKit cannot fake a reply while one is active

  test('two-step verification: set up, sign in with a recovery code, and remove', async ({ page }) => {
    const email = await signUp(page);
    await open(page, 'Security');
    await fits(page);
    // An old session has to confirm the password first.
    let asked = 0;
    await page.route('**/api/auth/mfa/totp/setup', (route) => (asked++ ? route.continue() : route.fulfill({ status: 403, json: { error: 'enter your password again', code: 'reauth' } })));
    await page.getByRole('button', { name: 'Set up an authenticator app' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Password').fill('password1');
    await dialog.getByRole('button', { name: 'Continue' }).click();
    await expect(dialog.getByRole('img', { name: 'QR code for the authenticator app' })).toBeVisible();
    await dialog.getByLabel('The code that the app shows').fill('000');
    await dialog.getByRole('button', { name: 'Turn on' }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await dialog.getByLabel('The code that the app shows').fill(totp((await dialog.locator('.code-mini').textContent())!));
    await dialog.getByRole('button', { name: 'Turn on' }).click();
    await expect(dialog.getByRole('heading', { name: 'Recovery codes' })).toBeVisible();
    const code = (await dialog.locator('.codes li').first().textContent())!;
    await dialog.getByRole('button', { name: 'I have them' }).click();
    await expect(page.getByText('Your password alone no longer signs you in.')).toBeVisible();

    await page.goto('/app/more');
    await page.getByRole('button', { name: 'Sign out' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Sign out' }).click();
    await page.getByLabel('Email').fill(email);
    await page.getByLabel('Password').fill('password1');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await page.getByLabel(/code/i).first().fill(code);
    await page.getByRole('button', { name: /^(Sign in|Continue|Verify)$/ }).click();
    await expect(page.getByRole('heading', { name: 'Chats' }).filter({ visible: true })).toBeVisible();
    await open(page, 'Security');
    await expect(page.getByText('9 of 10 left')).toBeVisible();
    await page.getByRole('button', { name: 'Remove the authenticator app' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
    await expect(page.getByText('Add one of these')).toBeVisible();
  });
});

test('changes the password', async ({ page }) => {
  await signUp(page);
  await open(page, 'Security');
  await page.getByLabel('Current password').fill('password1');
  await page.getByLabel('New password', { exact: true }).fill('password2');
  await page.getByLabel('Repeat the new password').fill('other');
  await page.getByRole('button', { name: 'Change password' }).click();
  await expect(page.getByText('The new passwords do not match.')).toBeVisible();
  await page.getByLabel('Repeat the new password').fill('password2');
  await page.getByRole('button', { name: 'Change password' }).click();
  await expect(page.getByText('The password is changed.')).toBeVisible();
});

test('your data: counts, export and delete', async ({ page }) => {
  await signUp(page);
  await ask(page, 'keep this');
  await expect(reply(page)).toContainText('Reply from');
  await expect(page.getByRole('button', { name: 'Send' })).toBeVisible();
  await open(page, 'Your data');
  await expect(page.locator('.numbers div').filter({ hasText: 'Messages' })).toContainText('2');
  await fits(page);
  if (!narrow(page)) {
    const file = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export all chats' }).click();
    const text = await (await (await file).createReadStream()).toArray().then((all) => Buffer.concat(all).toString());
    expect(JSON.parse(text).conversations[0].messages.map((m: { role: string }) => m.role)).toEqual(['user', 'assistant']);
  }
  await page.getByRole('button', { name: 'Delete all chats' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete all' }).click();
  await expect(page.locator('.numbers div').filter({ hasText: 'Messages' })).toContainText('0');
});

test('logs show the state and the own activity', async ({ page }) => {
  await signUp(page);
  await open(page, 'Logs');
  await expect(page.getByRole('region', { name: 'State' })).toContainText('Database');
  await choose(page, 'activity');
  await expect(page.getByRole('region', { name: 'Entries' }).getByRole('listitem').first()).toBeVisible();
  await fits(page);
});

test('plugins: Buffer has its place, and an entry can be added and removed', async ({ page }) => {
  await signUp(page);
  await open(page, 'Plugins');
  await expect(page.getByRole('region', { name: 'Buffer' })).toContainText('Not connected');
  await page.getByRole('button', { name: 'Add', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Name').fill('My notes server');
  await dialog.getByRole('button', { name: 'Add' }).click();
  const others = page.getByRole('region', { name: 'Other plugins' });
  await expect(others).toContainText('My notes server');
  await others.getByLabel('Policy of My notes server').selectOption('blocked');
  await page.reload();
  await expect(others.getByLabel('Policy of My notes server')).toHaveValue('blocked');
  await fits(page);
  await others.getByRole('button', { name: 'Remove My notes server' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(others).not.toContainText('My notes server');
});

test('a shared chat opens without an account, and is gone when sharing ends', async ({ page, browser }) => {
  await signUp(page);
  await ask(page, 'share this');
  await expect(page.getByRole('button', { name: 'Send' })).toBeVisible();
  await expect(reply(page)).toContainText('Reply from');
  const id = page.url().split('/').at(-1)!;
  const { path } = await page.evaluate(async (id) => (await fetch(`/api/conversations/${id}/share`, { method: 'POST' })).json(), id);
  const visitor = await (await browser.newContext()).newPage();
  const calls: string[] = [];
  visitor.on('request', (r) => { if (r.url().includes('/api/')) calls.push(new URL(r.url()).pathname.split('/')[2]!); });
  await visitor.goto(path);
  await expect(visitor.getByRole('article', { name: 'EminentAI' })).toContainText('Reply from');
  await expect(visitor.getByRole('navigation')).toHaveCount(0);
  expect(calls.filter((c) => !['shared', 'auth', 'health'].includes(c))).toEqual([]); // nothing else is asked for without an account
  await page.evaluate((id) => fetch(`/api/conversations/${id}/share`, { method: 'DELETE' }), id);
  await visitor.reload();
  await expect(visitor.getByRole('heading', { name: 'This link is not available' })).toBeVisible();
  await visitor.context().close();
});

test('jobs: imports, sorts by the rules, and keeps what was marked', async ({ page }) => {
  await signUp(page);
  await open(page, 'Jobs');
  await page.getByRole('button', { name: 'Search now' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Reed key' })).toBeVisible();
  await page.getByLabel('Job titles, with commas between').fill('Go engineer, Platform engineer');
  await page.getByLabel('Skills').fill('Go, Kubernetes');
  await page.getByLabel('Words that rule a job out').fill('gambling');
  await page.getByRole('checkbox', { name: 'Remote' }).check();
  await page.getByRole('switch', { name: 'Search every day' }).check();
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText(/^The next search is on/)).toBeVisible();
  await fits(page);
  const jobs = [
    { title: 'Senior Go engineer', company: 'Acme', location: 'Leeds', workMode: 'Remote', salaryMin: 70000, salaryMax: 80000, description: 'Go and Kubernetes <img src=x onerror=alert(1)>', url: 'https://example.com/1' },
    { title: 'Platform engineer', company: 'Betco', description: 'Online gambling' }, { title: 'Go engineer', company: 'Office Ltd', workMode: 'On-site' },
    { title: 'Go engineer', company: 'Link Ltd', url: 'javascript:alert(1)' },
  ];
  await page.getByLabel('File with jobs').setInputFiles({ name: 'jobs.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({ jobs })) });
  await expect(page.getByText(/^4 imported/)).toBeVisible();
  await page.getByLabel('CV file').setInputFiles({ name: 'cv.txt', mimeType: 'text/plain', buffer: Buffer.from('Kubernetes engineer') });
  await expect(page.getByText('Your CV: cv.txt')).toBeVisible();
  await page.getByRole('button', { name: 'Search now' }).click();

  const list = page.locator('.jobs > li');
  await expect(list).toHaveCount(2);
  await expect(list.first()).toContainText('£70,000 to £80,000 a year');
  await expect(list.first()).toContainText('Recommended');
  await expect(list.first().getByRole('link', { name: 'Senior Go engineer' })).toHaveAttribute('href', 'https://example.com/1');
  await expect(list.nth(1).getByRole('link')).toHaveCount(0); // its address was not one
  await expect(page.getByText('Left out: 2')).toBeVisible();
  const left = (of: Locator) => of.evaluate((el) => Math.round(el.getBoundingClientRect().left));
  expect(await left(list.first())).toBe(await left(page.getByRole('heading', { name: 'Jobs' })));
  await fits(page);
  await list.first().getByRole('button', { name: 'Save' }).click();
  await expect(list.first().getByRole('button', { name: 'Saved' })).toBeVisible();
  await list.nth(1).getByRole('button', { name: 'Hide' }).click();
  await expect(list).toHaveCount(1);
  await page.reload();
  await expect(list).toHaveCount(1);
  await expect(list.first().getByRole('button', { name: 'Saved' })).toBeVisible();

  await choose(page, 'Your search');
  await page.getByLabel('Reed key').fill('a-key');
  await page.getByRole('button', { name: 'Add', exact: true }).click();
  await expect(page.getByText('Your key is stored, encrypted.')).toBeVisible();
  await page.getByRole('button', { name: 'Remove' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(page.getByLabel('Reed key')).toBeVisible();
});

test('mail for the own address is read in the app', async ({ page }) => {
  const email = await signUp(page);
  await page.evaluate((email) => fetch('/api/auth/forgot-password', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email }) }), email);
  await open(page, 'Mail');
  const mail = page.getByRole('button', { name: /Password Reset/ });
  await expect(async () => { await page.getByRole('button', { name: 'Check' }).click(); await expect(mail).toBeVisible({ timeout: 1000 }); }).toPass();
  await expect(page.locator('.page')).not.toContainText('#reset=');
  await mail.click();
  await expect(page.getByRole('region', { name: 'Text of the mail' })).toContainText('#reset=');
  await page.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('No mail yet.')).toBeVisible();
});

test.describe('voice', () => {
  test.use({ serviceWorkers: 'block' }); // so that the answers below reach the page

  test('dictates into the message box', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'WebKit for Linux cannot record');
    await page.route('**/api/models', async (route) => { const answer = await route.fetch(); await route.fulfill({ response: answer, json: { ...await answer.json(), voice: true } }); });
    let sent = Buffer.alloc(0);
    await page.route('**/api/voice/transcriptions', (route) => { sent = route.request().postDataBuffer()!; return route.fulfill({ json: { text: ' from the microphone ' } }); });
    await page.addInitScript(() => {
      navigator.mediaDevices.getUserMedia = async () => {
        const context = new AudioContext();
        const tone = context.createOscillator();
        const out = context.createMediaStreamDestination();
        tone.connect(out);
        tone.start();
        return out.stream;
      };
    });
    await signUp(page);
    if (narrow(page)) await page.getByRole('button', { name: 'New chat' }).filter({ visible: true }).first().click();
    await box(page).fill('Words');
    const mic = page.locator('.mic').filter({ visible: true });
    await mic.click();
    await expect(mic).toHaveClass(/recording/);
    await page.waitForTimeout(700); // something to hear
    await mic.click();
    await expect(box(page)).toHaveValue('Words from the microphone');
    expect(sent.subarray(0, 4).toString()).toBe('RIFF');
    expect(sent.readUInt32LE(24)).toBe(16000);
    await box(page).press('Escape');
  });
});
