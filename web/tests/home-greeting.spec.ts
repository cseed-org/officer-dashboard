import { expect, test } from '@playwright/test';
import { devLogin, keepDesignDraft, markTourSeen, settle } from './helpers';
import { openSignOut } from './settings-helpers';

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-11-11T10:00:00-08:00'));
  await page.addInitScript(() => { Math.random = () => 0.5; });
  await page.request.post('/auth/dev', { form: { as: 'coordinator', ...(process.env.E2E_DEV_AUTH_KEY ? { key: process.env.E2E_DEV_AUTH_KEY } : {}) }, maxRedirects: 0 });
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

test('reduced motion has no heading fade and long names do not move the grid', async ({ page }, info) => {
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
  // On phones the greeting fits in the header's least height, so nothing moves at all.
  if (info.project.name === 'phone') expect(before!.height).toBe(after!.height);
  else expect(before!.height).toBeGreaterThan(after!.height);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('greeting glides to its height and normal visits match the main header', async ({ page }, info) => {
  let release!: () => void;
  const ready = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/me', async route => { await ready; await route.continue(); }, { times: 1 });
  await devLogin(page, 'coordinator');
  const heading = page.locator('.home-heading');
  await expect(heading).toHaveText('Home');
  const headerBefore = (await page.locator('.page-header').boundingBox())!;
  const baseSize = await heading.evaluate(el => parseFloat(getComputedStyle(el).fontSize));
  release();
  await settle(page);
  const greeting = page.locator('.home-heading-new');
  await expect(greeting).toContainText('Good morning,');
  const largerSize = await greeting.evaluate(el => parseFloat(getComputedStyle(el).fontSize));
  expect(largerSize / baseSize).toBeCloseTo(info.project.name === 'phone' ? 1.3 : 1.6, 2);
  await expect.poll(() => page.locator('.page-header').evaluate(el => el.getAnimations().length)).toBe(0);
  const headerAfter = (await page.locator('.page-header').boundingBox())!;
  if (info.project.name === 'phone') expect(headerAfter.height).toBe(headerBefore.height);
  else expect(headerAfter.height).toBeGreaterThan(headerBefore.height);
  await page.reload();
  await settle(page);
  await expect(heading).toHaveText('Home');
  await expect(greeting).toHaveCount(0);
  const styles = await heading.evaluate(el => {
    const reference = document.createElement('h1');
    reference.textContent = 'Home';
    // main's AppLayout uses this exact header/h1 markup, with no Home-specific styles.
    const referenceHeader = document.createElement('header');
    referenceHeader.className = 'page-header';
    referenceHeader.append(reference);
    document.querySelector('main')!.append(referenceHeader);
    const typography = (node: Element) => {
      const css = getComputedStyle(node);
      return [css.fontSize, css.fontFamily, css.fontWeight, css.lineHeight, css.letterSpacing, css.color];
    };
    const result = { actual: typography(el), original: typography(reference), height: el.parentElement!.getBoundingClientRect().height, mainHeight: referenceHeader.getBoundingClientRect().height };
    referenceHeader.remove();
    return result;
  });
  expect(styles.actual).toEqual(styles.original);
  expect(styles.height).toBe(styles.mainHeight);
  expect(styles.height).toBe(headerBefore.height);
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
