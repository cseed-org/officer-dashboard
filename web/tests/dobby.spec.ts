import { readdirSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { fakeDobby } from './fake-dobby';
import { devLoginSkipTour, devSession, devSignIn, isPhone, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';

/**
 * Dobby's page: its site in a frame, signed in through the dashboard. The server and the site are the
 * real ones; only Dobby is a stand-in. Runs with compose.e2e-dobby.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_DOBBY);
test.skip(!port, 'needs the server from compose.e2e-dobby.yaml');

let dobby: Awaited<ReturnType<typeof fakeDobby>>;
test.beforeAll(async ({ browser }) => {
  if (!port) return;
  // The key comes as Dobby's setup gets it: from the API, with Dobby's token.
  const dashboard = process.env.WEB_ORIGIN!;
  const context = await browser.newContext({ baseURL: dashboard });
  const page = await context.newPage();
  await devSession(page, 'owner');
  const made = await page.request.post('/api/admin/tokens', { headers: { origin: dashboard }, data: { name: 'Dobby', scopes: ['dobby:read'], expiresInDays: null } });
  expect(made.ok(), await made.text()).toBe(true);
  const answer = await page.request.get('/api/agent/dobby/sign-in-key', { headers: { authorization: `Bearer ${(await made.json()).plaintext}` } });
  dobby = await fakeDobby(port, dashboard, (await answer.json()).publicKey);
  await context.close();
});
test.afterAll(() => dobby?.close());
test.beforeEach(() => {
  dobby.state.silent = false;
  dobby.state.zone = 'UTC';
  dobby.forget();
});

const inside = (page: Page) => page.frameLocator('iframe[title="Dobby"]');
const link = (page: Page) => page.locator('#sidebar [data-nav="dobby"]');

test('the menu opens Dobby, signed in without a click', async ({ page }) => {
  const errors = watchErrors(page);
  await devLoginSkipTour(page, 'officer');
  if (isPhone(page)) await page.getByRole('button', { name: 'Menu', exact: true }).click();
  await link(page).click();
  await expect(page).toHaveURL(/\/dobby$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Dobby' })).toBeVisible();
  await expect(inside(page).locator('#who')).toHaveText(/^\d{17,20}, officer$/);
  await expect(link(page)).toHaveAttribute('aria-current', 'page');

  // Search finds the page too.
  await page.goto('/events');
  await settle(page);
  await page.keyboard.press('ControlOrMeta+k');
  await page.getByRole('dialog', { name: 'Search' }).locator('[data-href="/dobby"]').click();
  await expect(page).toHaveURL(/\/dobby$/);

  // An owner is an admin there, and a new session is again no click away.
  dobby.forget();
  await devSignIn(page, { as: 'owner' }, '/dobby');
  await expect(inside(page).locator('#who')).toHaveText(/, admin$/);
  expect(errors).toEqual([]);
});

for (const theme of THEMES) {
  test(`${theme}: the frame takes the height left in the window, and Dobby scrolls inside it`, async ({ page }) => {
    await useTheme(page, theme);
    // Playwright's own preference, light, would hide what the frame gets from the dashboard.
    await page.emulateMedia({ colorScheme: null });
    await devSignIn(page, { as: 'officer' }, '/dobby');
    await expect(inside(page).locator('#who')).toBeVisible();
    await settle(page);
    const { width, height } = page.viewportSize()!;
    for (const size of [{ width, height }, { width, height: height - 200 }]) {
      await page.setViewportSize(size);
      const frame = (await page.locator('iframe').boundingBox())!;
      const help = (await page.locator('.dobby-help').boundingBox())!;
      expect(frame.height).toBeGreaterThan(size.height * 0.55);
      expect(help.y).toBeGreaterThanOrEqual(frame.y + frame.height);
      expect(size.height - help.y - help.height).toBeLessThan(24);
      expect(await page.evaluate(() => document.documentElement.scrollHeight - innerHeight)).toBeLessThanOrEqual(0);
      expect(await overflow(page)).toEqual([]);
    }
    await inside(page).locator('#end').scrollIntoViewIfNeeded();
    await expect(inside(page).locator('#end')).toBeInViewport();
    expect(await page.evaluate(() => scrollY)).toBe(0);
    // Dobby has the dashboard's theme, whatever the device prefers.
    const body = inside(page).locator('body');
    expect(await body.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe(theme === 'dark' ? 'rgb(27, 27, 27)' : 'rgb(255, 255, 255)');
  });
}

test('the keyboard goes into the frame and out again, and the link opens a tab', async ({ page, context }) => {
  await devSignIn(page, { as: 'officer' }, '/dobby');
  await expect(inside(page).locator('#who')).toBeVisible();
  const tab = page.getByRole('link', { name: 'Open in a new tab' });
  await expect(tab).toHaveAttribute('href', dobby.origin);
  await tab.focus();
  await page.keyboard.press('Tab');
  await expect(inside(page).getByRole('link', { name: 'Jobs' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(inside(page).getByRole('button', { name: 'Sign out of Dobby' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByRole('button', { name: 'Try again' })).toBeFocused();
  await page.keyboard.press('Shift+Tab');
  await expect(inside(page).getByRole('button', { name: 'Sign out of Dobby' })).toBeFocused();

  const [opened] = await Promise.all([context.waitForEvent('page'), tab.click()]);
  await expect(opened.locator('#who')).toHaveText(/, officer$/);
  expect(await opened.evaluate(() => window.opener)).toBeNull();
});

test('says so when Dobby is not answering, and tries again', async ({ page }) => {
  dobby.state.silent = true;
  await devSignIn(page, { as: 'officer' }, '/dobby');
  await expect(page.getByText('Opening Dobby…')).toBeVisible();
  const late = page.getByRole('alert').filter({ hasText: "Dobby isn't answering." });
  await expect(late).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  dobby.state.silent = false;
  await late.getByRole('button', { name: 'Try again' }).click();
  await expect(inside(page).locator('#who')).toBeVisible();
  await expect(late).toHaveCount(0);
});

test('says what to do when nothing is there', async ({ page }) => {
  await dobby.close();
  try {
    await devSignIn(page, { as: 'officer' }, '/dobby');
    await expect(page.getByText("If Dobby doesn't show up here, it may be offline.")).toBeVisible();
  } finally {
    await dobby.open();
  }
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(inside(page).locator('#who')).toBeVisible();
});

test('without the dashboard, Dobby says why nobody is signed in', async ({ page }) => {
  await page.goto(`${dobby.origin}/`);
  await expect(page.getByText('The dashboard said: signed_out')).toBeVisible();
  expect(new URL(page.url()).origin).toBe(dobby.origin);
});

const tab = (page: Page) => page.locator('.st [data-panel="dobby"]');

test("an admin finds Dobby's own settings in Settings, opened over any page", async ({ page }) => {
  await devLoginSkipTour(page, 'owner');
  await page.goto('/events');
  await settle(page);
  await page.keyboard.press('Control+,');
  if (!isPhone(page)) {
    // Something unsaved is asked about first, as for any other tab.
    await page.locator('.st [data-panel="organization"]').click();
    const name = page.getByLabel('Organization name');
    await name.fill(`${await name.inputValue()} x`);
    await tab(page).click();
    await expect(page.getByText('Save or discard these first')).toBeVisible();
    await expect(page).toHaveURL(/\/events$/);
    await page.getByRole('button', { name: 'Discard' }).click();
  }
  await tab(page).click();
  // The page is loaded anew: the policy of /events would block the frame.
  await expect(page).toHaveURL(/\/settings#dobby$/);
  await expect(inside(page).getByRole('heading', { name: 'Settings' })).toBeVisible();
  await expect(page.locator('.st [data-settings-panel="dobby"]')).toBeVisible();
  const frame = (await page.locator('iframe').boundingBox())!;
  expect(frame.height).toBeGreaterThan(page.viewportSize()!.height * 0.45);
  await inside(page).locator('#end').scrollIntoViewIfNeeded();
  await expect(inside(page).locator('#end')).toBeInViewport();
  await expect(page.locator('.dobby-help')).toBeInViewport();
  await expect(page.getByText('Save in Dobby before you leave this page.')).toBeVisible();
  expect(await overflow(page)).toEqual([]);

  // Over another page Settings doesn't open at it again by itself.
  await page.goto('/events');
  await settle(page);
  await page.keyboard.press('Control+,');
  await expect(page.locator('dialog.st')).toBeVisible();
  await expect(page.locator('iframe')).toHaveCount(0);
  await expect(page).toHaveURL(/\/events$/);
});

/** Saves a setting on Dobby's page in the frame, and waits for the page that says so. */
async function saveZone(page: Page, zone: string) {
  await inside(page).getByLabel('Time zone').fill(zone);
  await inside(page).getByRole('button', { name: 'Save' }).click();
  await expect(inside(page).getByText(`Saved ${zone}`)).toBeVisible();
  expect(dobby.state.zone).toBe(zone);
}

test('in the frame an admin saves a setting, also after Dobby has to ask the dashboard again', async ({ page }) => {
  await devSignIn(page, { as: 'owner' }, '/settings#dobby');
  await saveZone(page, 'Asia/Tokyo');
  // More than 10 minutes later: the page that keeps the form goes on by its Refresh header.
  const before = dobby.state.signIns;
  dobby.lapse();
  await saveZone(page, 'Europe/Paris');
  expect(dobby.state.signIns).toBe(before + 1);
  await expect(page).toHaveURL(/\/settings#dobby$/);
});

test('the frame opens the recorder in a tab, and cannot move the whole window', async ({ page, context }) => {
  await devSignIn(page, { as: 'owner' }, '/settings#dobby');
  const [recorder] = await Promise.all([context.waitForEvent('page'), inside(page).getByRole('link', { name: 'Recorder' }).click()]);
  await expect(recorder.getByRole('heading', { name: 'Recorder' })).toBeVisible();
  // The sandbox stays behind. It has no allow-modals, so a page in it can't ask anything, nor can a tab that
  // inherits it: confirm() is then false without a dialog. Both pages here would get a yes.
  for (const p of [page, recorder]) p.on('dialog', (dialog) => dialog.accept());
  expect(await recorder.evaluate(() => confirm('Record?'))).toBe(true);
  expect(await inside(page).locator('body').evaluate(() => confirm('Record?'))).toBe(false);
  await recorder.close();

  // Had it moved the window, there would be no frame left to save in.
  await inside(page).getByRole('link', { name: 'Take the window' }).click();
  await saveZone(page, 'Asia/Tokyo');
  await expect(page).toHaveURL(/\/settings#dobby$/);
});

test("an officer without Admin has no tab for Dobby's settings", async ({ page }) => {
  await devSignIn(page, { as: 'officer' }, '/settings#dobby');
  await expect(page.locator('dialog.st')).toBeVisible();
  await expect(page.locator('.st [data-panel="profile"]')).toHaveCount(1);
  await expect(tab(page)).toHaveCount(0);
  await expect(page.locator('iframe')).toHaveCount(0);
});

test('only this page and Settings may frame anything, and nothing may frame a refusal', async ({ page }) => {
  await devSignIn(page, { as: 'officer' }, '/dobby');
  const policy = async (path: string) => (await page.request.get(path)).headers()['content-security-policy'];
  const own = await policy('/dobby');
  expect(own).toContain(`; frame-src ${dobby.origin} 'self'`);
  expect(own).toContain("frame-ancestors 'none'");
  expect(await policy('/settings')).toContain(`; frame-src ${dobby.origin} 'self'`);
  // Every page there is, also one added later.
  const pages = readdirSync('src/pages', { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.astro'));
  const paths = pages.map((f) => `/${f.replaceAll('\\', '/').replace(/(^|\/)index\.astro$|\.astro$/, '').replace('[section]', 'users')}`);
  expect(paths).toEqual(expect.arrayContaining(['/', '/events', '/settings', '/dobby']));
  for (const path of paths.filter((p) => p !== '/settings' && p !== '/dobby')) expect(await policy(path), path).not.toContain('frame-src');
  const refused = await page.request.get('/api/dobby/sign-in?state=short', { maxRedirects: 0 });
  expect(refused.status()).toBe(400);
  expect(refused.headers()['x-frame-options']).toBe('DENY');
  const sent = await page.request.get(`/api/dobby/sign-in?state=${'a'.repeat(43)}`, { maxRedirects: 0 });
  expect(sent.status()).toBe(302);
  expect(sent.headers()['location']).toMatch(new RegExp(`^${dobby.origin}/sign-in\\?`));
});
