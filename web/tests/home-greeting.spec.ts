import { expect, test, type Locator } from '@playwright/test';
import { devLogin, devSession, keepDesignDraft, markTourSeen, settle } from './helpers';
import { openSignOut } from './settings-helpers';

type Box = Awaited<ReturnType<Locator['boundingBox']>>;
/** Within a tenth of a pixel: a box read twice can differ in its last digits. */
function expectSameBox(actual: Box, expected: Box) {
  for (const side of ['x', 'y', 'width', 'height'] as const) expect(Math.abs(actual![side] - expected![side]), side).toBeLessThan(0.1);
}

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-11-11T10:00:00-08:00'));
  await page.addInitScript(() => { Math.random = () => 0.5; });
  await devSession(page, 'coordinator');
  await markTourSeen(page);
});

test('first visit greets once, reload shows Home, next local day greets again', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Good morning,');
  await expect(page).toHaveTitle('Home · CSEED officers');
  await expect(page.locator('[data-home-greeting-announcement]')).toContainText('Good morning,');
  await page.reload();
  await settle(page);
  await expect(page.locator('h1')).toHaveText('Home');
  await page.clock.setFixedTime(new Date('2026-11-12T10:00:00-08:00'));
  await page.reload();
  await expect(page.locator('h1')).toContainText('Good morning,');
});

test('sign out and sign back in welcomes the officer back', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Good morning,');
  await page.goto('/settings');
  await settle(page);
  await openSignOut(page);
  await page.locator('[data-sign-out]').click();
  await expect(page).toHaveURL(/\/login/);
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Welcome back,');
});

test('invite-page sign out also records a new sign-in and forgets drafts', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Good morning,');
  const draft = await keepDesignDraft(page);
  await page.goto('/login?invite=greeting-test');
  await page.locator('[data-invite-sign-out]').click();
  await expect(page).toHaveURL(/\/login\?invite=/);
  await expect(page.locator('[data-invite-signed-in]')).toBeHidden();
  expect(await draft()).toBeNull();
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Welcome back,');
});

test('02:00 overrides the rare greeting', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-11-11T02:00:00-08:00'));
  await page.addInitScript(() => { Math.random = () => 0; });
  await devLogin(page, 'coordinator');
  await expect(page.locator('h1')).toContainText('Go sleep, bro');
});

for (const both of [false, true]) {
  test(`blocked ${both ? 'both stores' : 'localStorage'} keeps Home working`, async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.addInitScript((blockBoth) => {
      Object.defineProperty(window, 'localStorage', { get() { throw new Error('blocked'); } });
      if (blockBoth) Object.defineProperty(window, 'sessionStorage', { get() { throw new Error('blocked'); } });
    }, both);
    await devLogin(page, 'coordinator');
    await settle(page);
    await expect(page.locator('h1')).toContainText(both ? 'Home' : 'Good morning,');
    await page.clock.setFixedTime(new Date('2026-11-12T10:00:00-08:00'));
    await page.reload();
    await settle(page);
    await expect(page.locator('h1')).toHaveText('Home');
    await page.goto('/settings');
    await settle(page);
    await openSignOut(page);
    await page.locator('[data-sign-out]').click();
    await expect(page).toHaveURL(/\/login/);
    expect(errors).toEqual([]);
  });
}

test('reduced motion has no heading fade and long names do not move the grid', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.route('**/api/me', async route => {
    const response = await route.fetch();
    const body = await response.json();
    body.user.name = 'Alexandertheverylongfirstname Officer';
    await route.fulfill({ response, json: body });
  });
  await devLogin(page, 'coordinator');
  await settle(page);
  await expect(page.locator('.home-heading-new')).toContainText('Alexandertheverylongfirstname');
  expect(await page.locator('.home-heading-new').evaluate(el => getComputedStyle(el).animationName)).toBe('none');
  const line = await page.locator('.home-heading-new').evaluate(el => {
    const css = getComputedStyle(el);
    return { overflow: css.textOverflow, height: el.getBoundingClientRect().height, lineHeight: parseFloat(css.lineHeight) };
  });
  expect(line.overflow).toBe('ellipsis');
  expect(line.height).toBeCloseTo(line.lineHeight, 1);
  const before = await page.locator('.page-header').boundingBox();
  await page.reload();
  await settle(page);
  const after = await page.locator('.page-header').boundingBox();
  expectSameBox(after, before);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

for (const reducedMotion of ['no-preference', 'reduce'] as const) {
  test(`the greeting takes the title's place on one line at every width, motion: ${reducedMotion}`, async ({ page }, info) => {
    await page.emulateMedia({ reducedMotion });
    let release!: () => void;
    const ready = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/api/me', async route => {
      await ready;
      const response = await route.fetch();
      const body = await response.json();
      body.user.name = 'Christopher Officer';
      await route.fulfill({ response, json: body });
    }, { times: 1 });
    await devLogin(page, 'coordinator');
    const heading = page.locator('.home-heading');
    await expect(heading).toHaveText('Home');
    const header = page.locator('.page-header');
    const before = (await header.boundingBox())!;
    const size = await heading.evaluate(el => parseFloat(getComputedStyle(el).fontSize));
    release();
    const greeting = page.locator('.home-heading-new');
    await expect(greeting).toHaveText('Good morning, Christopher');
    expectSameBox(await header.boundingBox(), before);
    await settle(page);
    await expect(page.locator('.home-heading-old:visible')).toHaveCount(0);
    expectSameBox(await header.boundingBox(), before);
    if (info.project.name !== 'phone') expect(await greeting.evaluate(el => parseFloat(getComputedStyle(el).fontSize))).toBe(size);
    for (const width of { phone: [390, 360], tablet: [820, 768], desktop: [1440, 1100] }[info.project.name]!) {
      await page.setViewportSize({ width, height: 844 });
      const line = await greeting.evaluate(el => ({
        cut: el.scrollWidth - el.clientWidth,
        lines: el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight),
        size: parseFloat(getComputedStyle(el).fontSize),
      }));
      expect(line.cut, `${width}px`).toBeLessThanOrEqual(0);
      expect(line.lines, `${width}px`).toBeCloseTo(1, 1);
      expect(line.size, `${width}px`).toBeGreaterThanOrEqual(20);
    }
    await page.setViewportSize(info.project.use.viewport!);
    await page.reload();
    await settle(page);
    await expect(heading).toHaveText('Home');
    await expect(greeting).toHaveCount(0);
    expectSameBox(await header.boundingBox(), before);
  });
}

test('the greeting still fits when the window crosses to the other title style', async ({ page }) => {
  await page.route('**/api/me', async route => {
    const response = await route.fetch();
    const body = await response.json();
    body.user.name = 'Wolfeschlegelsteinhausenbergerdorff Officer';
    await route.fulfill({ response, json: body });
  });
  // It greets once a day: forget that it did.
  await page.addInitScript(() => localStorage.clear());
  const greeting = page.locator('.home-heading-new');
  for (const [from, widths] of [[1000, [767, 740, 700, 660, 600]], [600, [768, 800, 900, 1000]]] as const) {
    await page.setViewportSize({ width: from, height: 844 });
    await page.goto('/');
    await settle(page);
    await expect(greeting).toContainText('Wolfeschlegelsteinhausenbergerdorff');
    for (const width of widths) {
      await page.setViewportSize({ width, height: 844 });
      expect(await greeting.evaluate(el => el.scrollWidth - el.clientWidth), `${from}px to ${width}px`).toBeLessThanOrEqual(0);
    }
  }
});

test('invite sign-in tolerates a missing user', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/api/me', route => route.fulfill({ json: { user: null, onboarding: null } }));
  await page.goto('/login?invite=greeting-test');
  await expect(page.locator('[data-invite-signed-in]')).toBeVisible();
  await expect(page.locator('[data-invite-signed-in-name]')).toHaveText('someone else');
  await expect(page.locator('[data-invite-signed-in] form')).toHaveAttribute('data-greeting-user-id', '');
  expect(errors).toEqual([]);
});
