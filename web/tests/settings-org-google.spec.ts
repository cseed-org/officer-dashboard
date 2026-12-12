import { mkdirSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { devLogin, overflow, settle, useTheme, watchErrors, ownerLoginAvailable } from './helpers';

/**
 * Settings › org Google Calendar (V0.15, plan decision 1): the owner connects the dedicated org
 * Gmail once. Each state is driven by mocking GET /api/settings/org-google/status, because a dev
 * server has no real org account. Officers never see the card, and /calendar points each role at
 * the right next step. EVIDENCE=1 saves the card in each state to docs/evidence/org-calendar/.
 */
type Status = { redirectUri: string; configured: boolean; connected: boolean; email: string | null; needsReconnect: boolean; lastSyncError: string | null; push: { enabled: boolean; reason: string | null; channels: unknown[] }; inbox: { lastImportAt: number | null }; quotaLimitedUntil: number | null };
const STATES: Record<string, Status> = {
  'not-configured': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: false, connected: false, email: null, needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
  'not-connected': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: true, connected: false, email: null, needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
  connected: { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: true, connected: true, email: 'calendar@cseed.example.org', needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
  'needs-reconnect': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: true, connected: true, email: 'calendar@cseed.example.org', needsReconnect: true, lastSyncError: 'oauth2: "invalid_grant" "Token has been expired or revoked."', push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
  'not-configured-connected': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: false, connected: true, email: 'calendar@cseed.example.org', needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
  'sync-error': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: true, connected: true, email: 'calendar@cseed.example.org', needsReconnect: false, lastSyncError: 'googleapi: Error 403: Rate Limit Exceeded', push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
};

async function mockStatus(page: Page, status: Status) {
  await page.route('**/api/settings/org-google/status', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(status) }));
}
const card = (page: Page) => page.locator('[data-org-google-panel]');

async function evidence(page: Page, name: string, project: string) {
  if (!process.env.EVIDENCE || project === 'tablet') return;
  const dir = '../docs/evidence/org-calendar';
  mkdirSync(dir, { recursive: true });
  // A viewport shot centred on the card, so the phone's sticky top bar never covers its heading.
  await page.locator('h2#org-google').evaluate((h) => h.closest('section')!.scrollIntoView({ block: 'center' }));
  await page.screenshot({ path: `${dir}/settings-org-google-${name}-${project === 'phone' ? 390 : 1440}-light.png` });
}

test('org Google card: every state, as the owner', async ({ page }, info) => {
  const errors = watchErrors(page);
  await useTheme(page, 'light');
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');

  // Not configured: names what an owner must set, and offers no Connect.
  await mockStatus(page, STATES['not-configured']!);
  await page.goto('/settings#org-google');
  await settle(page);
  await expect(page.getByRole('heading', { name: 'org Google Calendar' })).toBeVisible();
  await expect(card(page).locator('[data-org-google="not-configured"]')).toContainText('GOOGLE_OAUTH_CLIENT_ID');
  await expect(card(page)).toContainText('GOOGLE_OAUTH_CLIENT_SECRET');
  await expect(card(page)).toContainText('/auth/org-google/callback');
  await expect(card(page).locator('[data-org-google-connect]')).toHaveCount(0);
  expect(await overflow(page)).toEqual([]);
  await evidence(page, 'not-configured', info.project.name);

  // Not connected: Connect is a navigation to the server's consent redirect, not a fetch.
  await page.unroute('**/api/settings/org-google/status');
  await mockStatus(page, STATES['not-connected']!);
  await page.reload();
  await settle(page);
  const connect = card(page).locator('[data-org-google-connect]');
  await expect(connect).toHaveText('Connect org Google account');
  await expect(connect).toHaveAttribute('href', '/api/settings/org-google/connect');
  await expect(card(page).locator('[data-org-google-disconnect]')).toHaveCount(0);
  await evidence(page, 'not-connected', info.project.name);

  // Connected: the account, and Disconnect behind a confirmation.
  await page.unroute('**/api/settings/org-google/status');
  await mockStatus(page, STATES.connected!);
  await page.reload();
  await settle(page);
  await expect(card(page).locator('[data-org-google="connected"]')).toBeVisible();
  await expect(card(page).locator('[data-org-google-email]')).toHaveText('calendar@cseed.example.org');
  await expect(card(page).locator('[data-org-google-connect]')).toHaveCount(0);
  await evidence(page, 'connected', info.project.name);
  let deletes = 0;
  await page.route('**/api/settings/org-google', (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    deletes++;
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(STATES['not-connected']) });
  });
  await card(page).locator('[data-org-google-disconnect]').click();
  const confirm = page.locator('dialog#org-google-disconnect');
  await expect(confirm).toBeVisible();
  await expect(confirm).toContainText('calendar@cseed.example.org');
  await confirm.getByRole('button', { name: 'Keep connected' }).click();
  await expect(confirm).toBeHidden();
  expect(deletes).toBe(0);
  await card(page).locator('[data-org-google-disconnect]').click();
  await confirm.locator('[data-confirm-org-disconnect]').click();
  await expect(confirm).toBeHidden();
  expect(deletes).toBe(1);
  await expect(card(page).locator('[data-org-google="not-connected"]')).toBeVisible();
  await expect(card(page).locator('[data-org-google-note]')).toContainText('disconnected');

  // Revoked access or a failing sync: a warning and Reconnect.
  for (const name of ['needs-reconnect', 'sync-error'] as const) {
    await page.unroute('**/api/settings/org-google/status');
    await mockStatus(page, STATES[name]!);
    await page.reload();
    await settle(page);
    const warning = card(page).locator('[data-org-google-warning]');
    await expect(warning).toContainText(name === 'needs-reconnect' ? 'revoked' : 'The last sync with Google failed.');
    await expect(warning).toContainText(STATES[name]!.lastSyncError!);
    await expect(card(page).locator('[data-org-google-connect]')).toHaveText('Reconnect Google');
    await expect(card(page).locator('[data-org-google-connect]')).toHaveAttribute('href', '/api/settings/org-google/connect');
    await expect(card(page).locator('[data-org-google-disconnect]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    await evidence(page, name, info.project.name);
  }

  // OAuth settings removed after connecting: the account and Disconnect stay reachable.
  await page.unroute('**/api/settings/org-google/status');
  await mockStatus(page, STATES['not-configured-connected']!);
  await page.reload();
  await settle(page);
  await expect(card(page).locator('[data-org-google="not-configured"]')).toContainText('no longer configured');
  await expect(card(page).locator('[data-org-google-email]')).toHaveText('calendar@cseed.example.org');
  await expect(card(page).locator('[data-org-google-disconnect]')).toBeVisible();
  await expect(card(page).locator('[data-org-google-connect]')).toHaveCount(0);

  // The result Google consent returns with is shown once: the parameter leaves the URL.
  await page.goto('/settings?orgGoogle=scope_required#org-google');
  await settle(page);
  await expect(card(page).locator('[data-org-google-note]')).toContainText('didn’t grant calendar access');
  await expect(page).toHaveURL(/\/settings#org-google$/);
  await page.reload();
  await settle(page);
  await expect(card(page).locator('[data-org-google]')).toBeVisible();
  await expect(card(page).locator('[data-org-google-note]')).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('org Google card: Escape can’t close the dialog while it disconnects', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');
  await mockStatus(page, STATES.connected!);
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route('**/api/settings/org-google', async (route) => {
    await held;
    return route.fulfill({ status: 502, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'Google did not answer.' } }) });
  });
  await page.goto('/settings#org-google');
  await settle(page);
  await card(page).locator('[data-org-google-disconnect]').click();
  const confirm = page.locator('dialog#org-google-disconnect');
  await confirm.locator('[data-confirm-org-disconnect]').click();
  await expect(confirm.locator('[data-confirm-org-disconnect]')).toBeDisabled();
  for (let n = 0; n < 4; n++) await page.keyboard.press('Escape');
  await page.waitForTimeout(500); // a closing dialog still shows while it fades
  expect(await confirm.evaluate((d: HTMLDialogElement) => d.open)).toBe(true);
  release();
  await expect(card(page).locator('[data-org-google-note]')).toContainText('Google did not answer.');
});

test('org Google card: the real status loads without errors', async ({ page }) => {
  const errors = watchErrors(page);
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');
  await page.goto('/settings#advanced');
  await settle(page);
  // A dev server usually has no Google OAuth client (not configured); any real state is fine.
  await expect(card(page).locator('[data-org-google]')).toBeVisible();
  await expect(card(page).locator('[data-org-google="error"]')).toHaveCount(0);
  expect(errors).toEqual([]);
});

/** Serve the real /api/orgcal/calendars with the sync flags overridden. */
async function mockSync(page: Page, googleConnected: boolean, syncProblem: boolean) {
  await page.unroute('**/api/orgcal/calendars');
  await page.route('**/api/orgcal/calendars', async (route) => {
    const real = await (await route.fetch()).json();
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ...real, googleConnected, syncProblem }) });
  });
}

test('org Google card: officers do not see it; /calendar tells every role when sync is off', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await page.goto('/settings#advanced');
  await settle(page);
  await expect(page.locator('h2#org-google')).toHaveCount(0);
  await expect(card(page)).toHaveCount(0);

  // A dev server has no org account: the real flags say not connected, for officers too.
  await page.goto('/calendar');
  await settle(page);
  const notice = page.locator('.orgcal-google');
  await expect(notice).toHaveAttribute('data-google', 'not-connected');
  await expect(notice).toContainText('no invites go out');
  await expect(notice).toContainText('Ask someone with Manage connections to connect Google Calendar.');
  await expect(page.locator('[data-google-settings]')).toHaveCount(0);

  // The owner disconnected after a first connect (calendar IDs still set): still not connected.
  await mockSync(page, false, false);
  await page.reload();
  await settle(page);
  await expect(notice).toHaveAttribute('data-google', 'not-connected');
  // Access revoked.
  await mockSync(page, false, true);
  await page.reload();
  await settle(page);
  await expect(notice).toHaveAttribute('data-google', 'revoked');
  await expect(notice).toContainText('reconnect the org account');
  // Connected, but the last pass failed.
  await mockSync(page, true, true);
  await page.reload();
  await settle(page);
  await expect(notice).toHaveAttribute('data-google', 'sync-problem');
  await expect(notice).toContainText('tell someone with Manage connections');
  // Healthy: no notice.
  await mockSync(page, true, false);
  await page.reload();
  await settle(page);
  await expect(notice).toHaveCount(0);

  // Manage connections (the owner here) gets a link to the Setup card instead. Drop the mocks (and any fetch still in
  // flight) first: on keyed runs the skip below ends the test here.
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');
  await mockStatus(page, STATES['not-connected']!);
  await mockSync(page, false, false);
  await page.goto('/calendar');
  await settle(page);
  const link = page.locator('[data-google-settings]');
  await expect(link).toHaveText('Connect it in Advanced settings →');
  await expect(link).toHaveAttribute('href', '/settings#org-calendar');
  await link.click();
  await expect(page).toHaveURL(/\/settings#org-calendar$/);
  await settle(page);
  await expect(card(page).locator('[data-org-google="not-connected"]')).toBeVisible();
  await mockSync(page, true, true);
  await page.goto('/calendar');
  await settle(page);
  await expect(notice).toHaveAttribute('data-google', 'sync-problem');
  await expect(link).toHaveText('Check it in Advanced settings →');
  expect(errors).toEqual([]);
});
