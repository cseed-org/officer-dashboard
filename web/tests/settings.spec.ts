import { expect, test, type Page } from '@playwright/test';
import { devLogin, settle, devSignIn } from './helpers';
import { openSettings, settingsPanel } from './settings-helpers';

test('the theme setting persists across a reload with no flash', async ({ page }) => {
  await devLogin(page, 'coordinator');
  // Light is the default.
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.goto('/settings#appearance');
  await settle(page);
  // A picture of each theme, with its name under it: press the name.
  const choose = (name: string) => page.locator('[data-setting="theme"]').getByText(name, { exact: true }).click();
  await choose('Dark');
  await expect(page.getByLabel('Dark')).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

  // Reload with every module script blocked: only the inline pre-paint script can set the
  // theme, so a dark first paint proves there is no light flash before hydration.
  await page.route(/\.(m?js|tsx?|css)(\?.*)?$|\/@vite\/|\/@id\/|\/node_modules\//, (r) => (r.request().resourceType() === 'document' ? r.continue() : r.abort()));
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme-pref', 'dark');
  await page.unrouteAll({ behavior: 'ignoreErrors' });

  await page.reload();
  await settle(page);
  await expect(page.getByLabel('Dark')).toBeChecked();
  const bg = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  const [r, g, b] = bg.match(/\d+/g)!.map(Number) as [number, number, number];
  expect(r + g + b, `dark body background, got ${bg}`).toBeLessThan(200);

  // System follows the device.
  await page.emulateMedia({ colorScheme: 'light' });
  await choose('Same as this device');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

  // Density persists too.
  await page.getByLabel('Compact').check();
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-density', 'compact');
  await page.getByLabel('Comfortable').check();
  await choose('Light');
});

test('signed-out visitors are sent to /login, which links to Discord and back to where they were', async ({ page }) => {
  await page.goto('/finance?id=req-0005');
  await expect(page).toHaveURL(/\/login\?next=/);
  await expect(page.getByRole('link', { name: 'Sign in with Discord' })).toHaveAttribute('href', /^\/auth\/login\?next=%2Ffinance/);
  // In developer mode the login page may show the skip-Discord panel carrying the same next=;
  // otherwise (production, or a keyed test build without the key) sign in through /auth/dev.
  const devLink = page.locator('[data-dev-login="officer"]');
  if (await devLink.count()) {
    await expect(devLink).toHaveAttribute('href', /next=%2Ffinance%3Fid%3Dreq-0005/);
    await devLink.click();
    // The link opens the confirmation page; its button posts the sign-in form.
    await page.getByRole('button', { name: 'Continue' }).click();
  } else {
    await devSignIn(page, { as: 'officer' }, '/finance?id=req-0005');
  }
  await expect(page).toHaveURL(/\/finance\?id=req-0005/);
});

/**
 * What the signed-in user's hosting figures should show right now: their published or completed
 * events that have already started (the product's rule), worked out from the events list so
 * the spec holds on any date as seeded events slip into the past.
 */
async function expectedHosting(page: Page) {
  const meId = ((await (await page.request.get('/api/me')).json()) as { user: { id: string } }).user.id;
  const res = await page.request.get('/api/events?limit=200');
  expect(res.ok()).toBe(true);
  const { items } = (await res.json()) as { items: { id: string; name: string; startsAt: string; status: string; host: { id: string } | null; metrics: { checkedIn: number } }[] };
  const hosted = items
    .filter((e) => e.host?.id === meId && (e.status === 'published' || e.status === 'completed') && Date.parse(e.startsAt) <= Date.now())
    .sort((a, b) => Date.parse(b.startsAt) - Date.parse(a.startsAt));
  return { count: hosted.length, checkIns: hosted.reduce((n, e) => n + e.metrics.checkedIn, 0), last: hosted[0] };
}

test('settings shows the signed-in officer\'s own hosting stats, a Discord placeholder and the tour entry', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/settings');
  await settle(page);
  const want = await expectedHosting(page);
  expect(want.last, 'the seed gives this officer at least one started event').toBeTruthy();
  const profile = await openSettings(page, 'profile');
  const stats = profile.locator('[data-hosting-stats]');
  await expect(stats).toContainText(`${want.count} ${want.count === 1 ? 'event' : 'events'} hosted`);
  await expect(stats).toContainText(`${want.checkIns} ${want.checkIns === 1 ? 'check-in' : 'check-ins'}`);
  const discord = stats.getByText('Discord messages');
  await expect(discord).toHaveText('Discord messages: coming soon');
  await expect(stats.getByRole('link', { name: want.last!.name })).toHaveAttribute('href', `/events?id=${want.last!.id}`);
  await expect(profile.getByRole('heading', { name: 'Profile', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  const tour = await openSettings(page, 'tour');
  await tour.getByRole('button', { name: 'Replay dashboard tour' }).click();
  await expect(page).toHaveURL(/\/\?tutorial=1$|\/$/);
  await expect(page.locator('[data-tour-step]')).toBeVisible();
});

test('a director who has hosted nothing sees zeros and the empty state', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/settings#profile');
  const stats = settingsPanel(page, 'profile').locator('[data-hosting-stats]');
  await expect(stats).toContainText('0 events hosted');
  await expect(stats).toContainText('0 check-ins');
  await expect(stats).toContainText('not hosted');
});

test('a failed stats request shows a retry, not zeros', async ({ page }) => {
  await devLogin(page, 'officer');
  const want = await expectedHosting(page);
  await page.route('**/api/me/stats', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"x"}' }));
  await page.goto('/settings#profile');
  const stats = settingsPanel(page, 'profile').locator('[data-hosting-stats]');
  await expect(stats).toContainText('Could not load');
  await expect(stats).not.toContainText(/\d/);
  await page.unroute('**/api/me/stats');
  await stats.getByRole('button', { name: 'Retry' }).click();
  await expect(stats).toContainText(`${want.count} ${want.count === 1 ? 'event' : 'events'} hosted`);
});
