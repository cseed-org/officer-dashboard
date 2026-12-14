import { mkdirSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { openSection, settingsDialog, settingsPanel } from './settings-helpers';
import { devLogin, overflow, settle, useTheme, watchErrors, ownerLoginAvailable } from './helpers';

/**
 * Settings › Google accounts › Club calendar (V0.15, plan decision 1): the owner connects the dedicated org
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
  await card(page).evaluate((el) => el.scrollIntoView({ block: 'center' }));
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
  await expect(settingsPanel(page, 'google-accounts').getByRole('heading', { name: 'Club calendar' })).toBeVisible();
  const missing = card(page).locator('[data-org-google="not-configured"]');
  await expect(missing).toContainText('Add the Google OAuth client in Connections first');
  // The server's names for it and the redirect address are a step away, in Setup details.
  await expect(missing).not.toContainText('GOOGLE_OAUTH');
  await openSection(page, 'Setup details');
  const setup = page.locator('[data-google-setup]');
  for (const text of ['GOOGLE_OAUTH_CLIENT_ID', 'GOOGLE_OAUTH_CLIENT_SECRET', '/auth/org-google/callback']) await expect(setup).toContainText(text);
  await expect(card(page).locator('[data-org-google-connect]')).toHaveCount(0);
  expect(await overflow(page)).toEqual([]);
  await evidence(page, 'not-configured', info.project.name);

  // Not connected: Connect is a navigation to the server's consent redirect, not a fetch.
  await page.unroute('**/api/settings/org-google/status');
  await mockStatus(page, STATES['not-connected']!);
  await page.reload();
  await settle(page);
  const connect = card(page).locator('[data-org-google-connect]');
  await expect(connect).toHaveText('Connect');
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
  await expect(card(page).locator('[data-org-google-note]')).not.toContainText('myaccount.google.com');

  // A grant left at Google (another connection uses the account): where to remove it.
  await page.unroute('**/api/settings/org-google/status');
  await mockStatus(page, STATES.connected!);
  await page.reload();
  await settle(page);
  await page.unroute('**/api/settings/org-google');
  await page.route('**/api/settings/org-google', (route) =>
    route.request().method() === 'DELETE'
      ? route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ...STATES['not-connected'], grantKept: true }) })
      : route.fallback(),
  );
  await card(page).locator('[data-org-google-disconnect]').click();
  await confirm.locator('[data-confirm-org-disconnect]').click();
  await expect(card(page).locator('[data-org-google-note]')).toContainText('myaccount.google.com/connections');

  // Revoked access or a failing sync: a warning and Reconnect.
  for (const name of ['needs-reconnect', 'sync-error'] as const) {
    await page.unroute('**/api/settings/org-google/status');
    await mockStatus(page, STATES[name]!);
    await page.reload();
    await settle(page);
    const warning = card(page).locator('[data-org-google-warning]');
    await expect(warning).toContainText(name === 'needs-reconnect' ? 'revoked' : 'Some changes may not have reached Google.');
    await expect(warning).toContainText(STATES[name]!.lastSyncError!);
    await expect(card(page).locator('[data-org-google-connect]')).toHaveText('Reconnect');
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
  await expect(card(page).locator('[data-org-google="not-configured"]')).toContainText('isn’t configured any more');
  await expect(card(page).locator('[data-org-google-email]')).toHaveText('calendar@cseed.example.org');
  await expect(card(page).locator('[data-org-google-disconnect]')).toBeVisible();
  await expect(card(page).locator('[data-org-google-connect]')).toHaveCount(0);

  // The result Google consent returns with is shown once: the parameter leaves the URL.
  await page.goto('about:blank');
  await page.goto('/settings?orgGoogle=scope_required');
  await settle(page);
  await expect(card(page).locator('[data-org-google-note]')).toContainText('didn’t grant calendar access');
  await expect(page).toHaveURL(/\/settings#org-calendar$/);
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
  await expect(settingsDialog(page)).toBeVisible();
  release();
  await expect(card(page).locator('[data-org-google-note]')).toContainText('Google did not answer.');
});

test('org Google card: the real status loads without errors', async ({ page }) => {
  const errors = watchErrors(page);
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');
  await page.goto('/settings#google-accounts');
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
  await page.goto('/settings#org-calendar');
  await settle(page);
  await expect(settingsDialog(page).locator('[data-settings-missing="google-accounts"]')).toBeVisible();
  await expect(settingsDialog(page).locator('.st-list [data-panel="google-accounts"]')).toHaveCount(0);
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

  // Manage connections (the owner here) gets a link to the card in Settings instead. Drop the mocks (and any fetch still in
  // flight) first: on keyed runs the skip below ends the test here.
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLogin(page, 'owner');
  await mockStatus(page, STATES['not-connected']!);
  await mockSync(page, false, false);
  await page.goto('/calendar');
  await settle(page);
  const link = page.locator('[data-google-settings]');
  await expect(link).toHaveText('Connect it in Google accounts →');
  await expect(link).toHaveAttribute('href', '/settings#org-calendar');
  // It opens Settings at the card, over the calendar. On small screens the notice is in the Calendars panel, which starts closed.
  if (!(await link.isVisible())) await page.locator('.oc-sheet-btn, .oc-rail [data-panel-toggle]').filter({ visible: true }).click();
  await link.click();
  await expect(card(page).locator('[data-org-google="not-connected"]')).toBeVisible();
  await expect(page).toHaveURL(/\/calendar$/);
  await mockSync(page, true, true);
  await page.goto('/calendar');
  await settle(page);
  await expect(notice).toHaveAttribute('data-google', 'sync-problem');
  await expect(link).toHaveText('Check it in Google accounts →');
  expect(errors).toEqual([]);
});
