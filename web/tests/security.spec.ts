import { expect, test } from '@playwright/test';
import { devLoginSkipTour, openDialog, settle } from './helpers';
import { openSignOut } from './settings-helpers';

test('P2-1: a 401 from any API call during a session goes to /login', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/events?q=hack+night');
  await settle(page);
  // The session "expires": the next data call answers 401, and so does /api/me (as it would
  // for a real expired session), so /login doesn't bounce straight back to `next`.
  const expired = (r: import('@playwright/test').Route) =>
    r.fulfill({ status: 401, contentType: 'application/json', body: JSON.stringify({ error: { code: 'unauthenticated', message: 'Sign in first' } }) });
  await page.route(/\/api\/events\/[^/?]+$/, expired);
  await page.route(/\/api\/me$/, expired);
  await page.locator('[data-event-link]').first().click();
  await expect(page).toHaveURL(/\/login\?next=%2Fevents%3Fq%3Dhack%2Bnight%26id%3D/);
  await expect(page.getByRole('link', { name: 'Sign in with Discord' })).toBeVisible();
  expect(new URL(page.url()).pathname).toBe('/login');
});

/** The API as one officer sees it, without a server: signed in or out. */
async function mockSession(page: import('@playwright/test').Page, session: { signedIn: boolean }) {
  const me = { user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: true, avatarUrl: null, discordId: '100000000000000001', title: null }, permissions: [], onboarding: null, orgSetupRequired: false, dobbyUrl: null };
  await page.route((url) => url.pathname.startsWith('/api/'), (r) => {
    if (!session.signedIn) return r.fulfill({ status: 401, json: { error: { code: 'unauthenticated', message: 'Sign in first' } } });
    return new URL(r.request().url()).pathname === '/api/me' ? r.fulfill({ json: me }) : r.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Not mocked' } } });
  });
}

test('signing in again returns to the same Settings panel', async ({ page }) => {
  const session = { signedIn: false };
  await mockSession(page, session);
  await page.goto('/settings#club-links');
  await expect(page).toHaveURL(/\/login\/?\?next=%2Fsettings%23club-links$/);
  session.signedIn = true;
  await page.reload();
  await expect(page).toHaveURL(/\/settings\/?#club-links$/);
});

// The setup page has a sign-out of its own and does not load the session as the others do.
for (const path of ['/settings#club-links', '/onboarding']) {
  test(`${path} restored by Back after sign-out shows nothing and goes to /login`, async ({ page }) => {
    const session = { signedIn: true };
    await mockSession(page, session);
    // A call still under way would get the 401 and leave the page first.
    await page.goto(path, { waitUntil: 'networkidle' });
    session.signedIn = false;
    // Playwright turns the browser's back/forward cache off, so the restore is simulated.
    const hidden = await page.evaluate(() => {
      dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }));
      return getComputedStyle(document.documentElement).display;
    });
    expect(hidden).toBe('none');
    await expect(page).toHaveURL(/\/login\/?\?next=/);
  });
}

test('P2-2: /login?next= never leaves the site', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  for (const next of ['/.//evil.example', '/%252e//evil.example', '/x/..//evil.example', '/%5Cevil.example', '//evil.example', '%5C%5Cevil.example', 'https://evil.example/']) {
    await page.goto(`/login?next=${next}`);
    // Whatever the origin under test (WEB_ORIGIN), we stay on it and land on home.
    await expect.poll(() => new URL(page.url()).pathname).toBe('/');
    expect(new URL(page.url()).origin).toBe(new URL(test.info().project.use.baseURL!).origin);
  }
  await page.goto('/login?next=%2Fsettings');
  await expect(page).toHaveURL(/\/settings(#[\w-]+)?$/);
});

test('P2-3: search results with off-site or script hrefs are dropped', async ({ page }, info) => {
  await devLoginSkipTour(page, 'coordinator');
  await settle(page);
  const result = (title: string, href: string) => ({ kind: 'user', id: title, title, subtitle: 'x', href });
  await page.route(/\/api\/search\?/, (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        results: [
          result('Script', 'javascript:alert(document.cookie)'),
          result('Protocol relative', '//evil.example/x'),
          result('Backslash', '/\\evil.example'),
          result('External', 'https://evil.example/'),
          { kind: 'request', id: 'req-0005', title: 'Demo night banner printing', subtitle: '#2027-0005', href: '/requests/req-0005' },
        ],
      }),
    }),
  );
  await (info.project.name === 'phone' ? page.locator('.topbar [data-open-search]') : page.locator('#sidebar [data-open-search]')).click();
  const box = page.getByRole('combobox', { name: /Search/ });
  await box.fill('zz-anything');
  await expect(page.getByRole('option', { name: /Demo night banner printing/ })).toBeVisible();
  for (const t of ['Script', 'Protocol relative', 'Backslash', 'External']) await expect(page.getByRole('option', { name: new RegExp(`^${t}`) })).toHaveCount(0);
  await expect(page.locator('.palette [data-group="user"]')).toHaveCount(0);
  await box.press('Enter');
  await expect(page).toHaveURL(/\/finance\?id=req-0005$/);
});

test('P2-4: finance shows the lookups error with a retry instead of loading forever', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.route(/\/api\/lookups$/, (r) => r.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'Lookups are down.' } }) }));
  await page.goto('/finance?tab=reports');
  await expect(page.getByText("Couldn't load the fiscal year")).toBeVisible();
  await expect(page.getByText('Lookups are down.')).toBeVisible();
  await page.unroute(/\/api\/lookups$/);
  await page.getByRole('button', { name: 'try again' }).click();
  await settle(page);
  await expect(page.getByRole('region', { name: 'Budget vs actual' })).toBeVisible();
});

test('P3-2: no role is kept in the browser, and one an earlier version kept is removed', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.evaluate(() => localStorage.setItem('cseed-role', 'director'));
  await page.goto('/settings');
  await settle(page);
  expect(await page.evaluate(() => localStorage.getItem('cseed-role'))).toBeNull();
  await openSignOut(page);
  await page.locator('[data-sign-out]').click();
  await page.waitForURL((u) => !u.pathname.startsWith('/settings'));
  expect(await page.evaluate(() => localStorage.getItem('cseed-role'))).toBeNull();
});

test('P3-3: the phone menu sheet traps focus and Escape returns it to the menu button', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'the sheet exists on phones only');
  await devLoginSkipTour(page, 'coordinator');
  await settle(page);
  const toggle = page.locator('[data-nav-toggle]');
  await toggle.click();
  const sheet = page.locator('#sidebar[role="dialog"][aria-modal="true"]');
  await expect(sheet).toBeVisible();
  for (let i = 0; i < 15; i++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !!document.activeElement?.closest('#sidebar'))).toBe(true);
  }
  await page.keyboard.press('Shift+Tab');
  expect(await page.evaluate(() => !!document.activeElement?.closest('#sidebar'))).toBe(true);
  await page.keyboard.press('Escape');
  await expect(toggle).toBeFocused();
  await expect(page.locator('#sidebar')).not.toHaveAttribute('role', 'dialog');
  await expect(openDialog(page)).toHaveCount(0);
});
