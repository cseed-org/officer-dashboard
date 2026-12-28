import { expect, test, type Page } from '@playwright/test';
import { devSignIn, discordId, settle, watchErrors, ownerLoginAvailable } from './helpers';
import { openSettings, openSignOut } from './settings-helpers';

/**
 * Content-Security-Policy: every page runs under the server's policy (script hashes, no
 * inline handlers, no eval) without a single violation. Run against the Go server serving
 * the built site, since the Astro dev server sends no CSP:
 *   WEB_ORIGIN=http://127.0.0.1:<port> npx playwright test csp --project=desktop
 */
test.skip(!process.env.WEB_ORIGIN, 'needs the Go server (WEB_ORIGIN); astro dev sends no CSP');

const PAGES = ['/', '/events', '/calendar', '/finance', '/finance?tab=budgets', '/contacts', '/meeting-notes', '/design', '/members', '/analytics', '/officers', '/settings', '/admin', '/onboarding', '/no-such-page'];

/** Collect CSP violations reported to the page (console messages and the DOM event). */
async function watchCSP(page: Page): Promise<string[]> {
  const violations: string[] = [];
  page.on('console', (m) => {
    if (/Content Security Policy|Refused to (load|execute|apply|evaluate|connect|frame)/i.test(m.text())) violations.push(`console: ${m.text()}`);
  });
  await page.exposeFunction('__cspViolation', (v: string) => violations.push(v));
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      (window as unknown as { __cspViolation: (v: string) => void }).__cspViolation(`${e.violatedDirective} blocked ${e.blockedURI || 'inline'} at ${e.sourceFile}:${e.lineNumber}`);
    });
  });
  return violations;
}

test('the login page renders under its CSP', async ({ page }) => {
  const violations = await watchCSP(page);
  const errors = watchErrors(page);
  const res = await page.goto('/login');
  expect(res?.headers()['content-security-policy']).toContain("script-src 'self' 'sha256-");
  await expect(page.getByRole('link', { name: 'Sign in with Discord' })).toBeVisible();
  // The inline script ran (it rewrites the link with next=).
  await page.goto('/login?next=%2Fevents');
  await expect(page.getByRole('link', { name: 'Sign in with Discord' })).toHaveAttribute('href', /next=%2Fevents/);
  expect(violations).toEqual([]);
  expect(errors).toEqual([]);
});

for (const as of ['officer', 'coordinator', 'owner'] as const) {
  test(`every page as ${as} runs without CSP violations`, async ({ page }) => {
    test.skip(as === 'owner' && !ownerLoginAvailable, 'Requires local owner sign-in');
    const violations = await watchCSP(page);
    const errors = watchErrors(page);
    await devSignIn(page, { as });
    for (const path of PAGES) {
      const res = await page.goto(path);
      expect(res?.headers()['content-security-policy'], path).toContain("frame-ancestors 'none'");
      if (path !== '/no-such-page') await settle(page);
      // Theme pre-paint (inline script) applied, so hashed inline scripts execute.
      expect(await page.evaluate(() => document.documentElement.dataset.theme ?? document.documentElement.className), path).toBeTruthy();
    }
    expect(violations).toEqual([]);
    expect(errors.filter((e) => !e.includes('/no-such-page'))).toEqual([]);
  });
}

test('there is no page for Dobby, and no link to one, until its address is set', async ({ page }) => {
  test.skip(!!process.env.E2E_FAKE_DOBBY, 'this server has the address');
  await devSignIn(page, { as: 'officer' }, '/events');
  await settle(page);
  await expect(page.locator('html')).toHaveAttribute('data-dobby', 'false');
  await expect(page.locator('#sidebar [data-nav="dobby"]')).toBeHidden();
  await page.keyboard.press('ControlOrMeta+k');
  const search = page.getByRole('dialog', { name: 'Search' });
  await expect(search.locator('[data-href="/events"]')).toHaveCount(1);
  await expect(search.locator('[data-href="/dobby"]')).toHaveCount(0);
  // An admin has no tab for it in Settings either.
  await page.goto('about:blank');
  await devSignIn(page, { as: 'owner' });
  const settings = await page.goto('/settings#dobby');
  expect(settings?.headers()['content-security-policy']).not.toContain('frame-src');
  await expect(page.locator('.st [data-panel="discord"]')).toHaveCount(1);
  await expect(page.locator('.st [data-panel="dobby"]')).toHaveCount(0);
  await expect(page.locator('iframe')).toHaveCount(0);
  const missing = await page.request.get('/dobby');
  expect(missing.status()).toBe(404);
  expect(missing.headers()['content-security-policy']).not.toContain('frame-src');
});

// L-17: the hello intro (fonts, data: fruit sprites, the inline early-input script, the logo images)
// runs under the page policy too. The seeded officers are sent past /onboarding, so this uses a fresh invitee.
test('an invitee on /onboarding plays the hello intro to the end without violations', async ({ page }) => {
  const violations = await watchCSP(page);
  const errors = watchErrors(page);
  await devSignIn(page, { as: 'coordinator' });
  const id = discordId();
  const r = await page.request.post('/api/invites', { data: { name: 'CSP Intro', discordId: id, subteamIds: ['team-events'], method: 'link', schoolEmail: `invitee.${id}@school.example` } });
  expect(r.ok()).toBe(true);
  await page.goto('about:blank');
  await page.context().clearCookies();
  const res = await devSignIn(page, { discord: id });
  await expect(page).toHaveURL(/\/onboarding$/);
  expect(res?.headers()['content-security-policy']).toContain("script-src 'self' 'sha256-");
  await expect(page.locator('.wi')).toBeVisible();
  // The inline early-input script ran (its hash is in the policy).
  expect(await page.evaluate(() => Array.isArray((window as { __wiEarly?: unknown[] }).__wiEarly))).toBe(true);
  // The intro listens, and the policy has judged the font of every greeting, before a press ends it.
  await page.waitForFunction(() => (window as { __wiReady?: boolean }).__wiReady);
  await page.evaluate(async () => { await document.fonts.ready; });
  await page.keyboard.press('Enter');
  await expect(page.locator('.wi')).toHaveCount(0, { timeout: 15_000 });
  await expect(page.locator('#step-title')).toBeVisible();
  expect(violations).toEqual([]);
  expect(errors).toEqual([]);
});

test('a Discord avatar loads under img-src', async ({ page }) => {
  const violations = await watchCSP(page);
  // No seeded officer has a picture, and the test must not need Discord.
  const avatarUrl = 'https://cdn.discordapp.com/avatars/1/csp.png';
  await page.route(avatarUrl, (r) => r.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28"/>' }));
  await page.route('**/api/me', async (r) => {
    const response = await r.fetch();
    const me = await response.json();
    await r.fulfill({ response, json: { ...me, user: { ...me.user, avatarUrl } } });
  });
  await devSignIn(page, { as: 'officer', user: 'user-priya' }, '/settings');
  await settle(page);
  const avatar = page.locator(`img[src="${avatarUrl}"]`).first();
  await expect.poll(() => avatar.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
  expect(violations).toEqual([]);
});

test('sign-out (form post) and the OAuth links leave without violations', async ({ page }) => {
  const violations = await watchCSP(page);
  await devSignIn(page, { as: 'officer' }, '/settings');
  await settle(page);
  // Google Calendar connect is a link: a top-level navigation to the server, which redirects
  // to Google when configured (otherwise it answers on this origin).
  await openSettings(page, 'calendar');
  await settle(page);
  const connect = page.locator('a[href*="/api/me/calendar/google/connect"]').first();
  if (await connect.count()) {
    const [res] = await Promise.all([page.waitForResponse((r) => r.url().includes('/calendar/google/connect')), connect.click()]);
    expect([302, 303, 503]).toContain(res.status());
    await page.goto('/settings');
    await settle(page);
  }
  await openSignOut(page);
  await page.getByRole('button', { name: /sign out/i }).first().click();
  await expect(page).toHaveURL(/\/login/);
  // Discord sign-in is a link to /auth/login, which redirects to discord.com when configured.
  const [login] = await Promise.all([
    page.waitForResponse((r) => new URL(r.url()).pathname === '/auth/login'),
    page.getByRole('link', { name: 'Sign in with Discord' }).click(),
  ]);
  expect([302, 503]).toContain(login.status());
  expect(violations).toEqual([]);
});
