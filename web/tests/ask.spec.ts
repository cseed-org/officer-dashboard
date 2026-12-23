import { expect, test, type Page } from '@playwright/test';

// The question itself, without a server. Each caller's own words and writes are in its feature's spec.
type Props = Record<string, unknown>;
const load = (page: Page, name: 'mount' | 'unmount', props: Props = {}) =>
  page.evaluate(async ({ name, props }) => {
    const path = '/tests/ask.fixture.tsx';
    (await import(/* @vite-ignore */ path))[name](props);
  }, { name, props });
const open = async (page: Page, props: Props = {}) => {
  await page.goto('/__ask');
  await load(page, 'mount', props);
};
const log = (page: Page) => page.evaluate(() => (window as any).log);
const question = (page: Page) => page.locator('dialog[data-ask][open]');
const ask = (page: Page) => page.getByRole('button', { name: 'Ask', exact: true });

test.beforeEach(async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop' && !info.tags.includes('@size'), 'one viewport is enough');
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'No server here' } } }));
  await page.route('**/__ask*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width"></head><body><div id="fixture"></div></body></html>' }));
});

test('it says what will happen, starts on the safe button and answers once @size', async ({ page }) => {
  await open(page);
  await ask(page).click();
  const q = page.getByRole('alertdialog', { name: 'Delete it?' });
  await expect(q).toHaveAccessibleDescription(/First line\s+Second line\s+Another paragraph/);
  await expect(q.locator('.ask-text p')).toHaveCount(2);
  await expect(q.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
  await q.getByRole('button', { name: 'Delete', exact: true }).evaluate((b: HTMLButtonElement) => { b.click(); b.click(); });
  await expect(question(page)).toHaveCount(0);
  await expect(page.locator('html')).not.toHaveCSS('overflow', 'hidden');
  await expect(ask(page)).toBeFocused();
  expect(await log(page)).toEqual({ answers: [true], runs: 0 });
});

test('Cancel, Close, Escape, a press outside and Back all decline', async ({ page }) => {
  await open(page);
  const here = page.url();
  const ways = [
    () => question(page).getByRole('button', { name: 'Cancel', exact: true }).click(),
    () => question(page).getByRole('button', { name: 'Close', exact: true }).click(),
    () => page.keyboard.press('Escape'),
    () => page.mouse.click(4, 4),
    () => page.evaluate(() => history.back()),
  ];
  await page.evaluate(() => history.pushState(null, '', location.href));
  for (const [i, way] of ways.entries()) {
    await ask(page).click();
    await expect(question(page)).toBeVisible();
    await way();
    await expect(question(page)).toHaveCount(0);
    await expect(ask(page)).toBeFocused();
    expect((await log(page)).answers).toEqual(Array(i + 1).fill(false));
  }
  expect(page.url()).toBe(here);
});

for (const over of ['popup', 'form'] as const)
  test(`over a ${over}, keys and presses reach only the question`, async ({ page }) => {
    await open(page, { over });
    const host = page.locator('#host');
    await ask(page).click();
    await expect(question(page)).toBeVisible();
    await page.keyboard.press('Control+Enter');
    await page.keyboard.press('Control+k');
    await expect(question(page)).toBeVisible();
    await expect(page.locator('.palette[open]')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(question(page)).toHaveCount(0);
    await expect(host).toHaveAttribute('open', '');
    await expect(page.locator('.leave-question')).toHaveCount(0);
    await expect(ask(page)).toBeFocused();
    await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
    await ask(page).click();
    await page.mouse.click(4, 4);
    await expect(question(page)).toHaveCount(0);
    await expect(host).toHaveAttribute('open', '');
    expect((await log(page)).answers).toEqual([false, false]);
  });

test('a key still held after it answered does nothing more', async ({ page }) => {
  await open(page, { over: 'popup' });
  await ask(page).focus();
  for (let i = 0; i < 4; i++) await page.keyboard.down('Enter');
  await expect(question(page)).toBeVisible();
  await page.keyboard.up('Enter');
  for (let i = 0; i < 4; i++) await page.keyboard.down('Escape');
  await page.keyboard.up('Escape');
  await expect(question(page)).toHaveCount(0);
  await expect(page.locator('#host')).toHaveAttribute('open', '');
  expect((await log(page)).answers).toEqual([false]);
});

test('the double click that opens it does not answer it', async ({ page }) => {
  await open(page);
  await ask(page).dblclick();
  await expect(question(page)).toBeVisible();
  expect((await log(page)).answers).toEqual([]);
});

test('while it runs nothing closes it, and a failure can be tried again', async ({ page }) => {
  await open(page, { slow: true, over: 'popup' });
  await ask(page).click();
  const go = question(page).getByRole('button', { name: 'Delete', exact: true });
  await page.evaluate(() => { (window as any).fail = true; });
  await go.click();
  await expect(go).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await page.mouse.click(4, 4);
  await expect(question(page)).toBeVisible();
  await page.evaluate(() => (window as any).finish());
  await expect(question(page).getByRole('alert')).toHaveText('The server said no.');
  await expect(question(page).getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await page.evaluate(() => { (window as any).fail = false; });
  await go.click();
  await page.evaluate(() => (window as any).finish());
  await expect(question(page)).toHaveCount(0);
  expect(await log(page)).toEqual({ answers: [true], runs: 2 });
});

test('when what it is about changes, yes is no longer an answer', async ({ page }) => {
  await open(page, { about: 'submitted, $20' });
  await ask(page).click();
  await load(page, 'mount', { about: 'submitted, $90' });
  await expect(question(page)).toContainText('This changed while you were deciding.');
  await expect(question(page).getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);
  await page.keyboard.press('Enter');
  await expect(question(page)).toHaveCount(0);
  expect((await log(page)).answers).toEqual([false]);
});

test('it is declined when its component leaves the page', async ({ page }) => {
  await open(page);
  await ask(page).click();
  await load(page, 'unmount');
  await expect(page.locator('dialog[data-ask]')).toHaveCount(0);
  await expect(page.locator('html')).not.toHaveCSS('overflow', 'hidden');
  expect((await log(page)).answers).toEqual([false]);
});

test('when its component leaves while it runs, it closes for good', async ({ page }) => {
  await open(page, { slow: true });
  await ask(page).click();
  await question(page).getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(question(page).getByRole('button', { name: 'Delete', exact: true })).toBeDisabled();
  await load(page, 'unmount');
  // Looked at before the closed box is taken out.
  const open_ = await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(document.querySelectorAll('dialog[data-ask][open]').length)))));
  expect(open_).toBe(0);
  await expect(page.locator('dialog[data-ask]')).toHaveCount(0);
  await expect(page.locator('html')).not.toHaveCSS('overflow', 'hidden');
  expect((await log(page)).answers).toEqual([false]);
});

test('a long name wraps, and every button stays on the screen @size', async ({ page }) => {
  await open(page, { question: { title: `Discard ${'a_very_long_file_name_'.repeat(9)}.csv?`, confirm: `Link to ${'Longname'.repeat(12)}` } });
  await ask(page).click();
  const q = question(page);
  const width = page.viewportSize()!.width;
  expect(await q.evaluate((d) => d.scrollWidth - d.clientWidth)).toBeLessThanOrEqual(0);
  for (const button of await q.getByRole('button').all()) {
    const box = (await button.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    await expect(button).toBeInViewport({ ratio: 1 });
  }
});

test('the focus goes back to a menu’s button, or into the pop-up when that is gone', async ({ page }) => {
  await open(page, { over: 'popup', removes: true });
  await page.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Ask from the menu' }).click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'More', exact: true })).toBeFocused();
  await ask(page).click();
  await ask(page).evaluate((b: HTMLButtonElement) => { b.disabled = true; });
  await question(page).getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page.locator('#host-title')).toBeFocused();
});
