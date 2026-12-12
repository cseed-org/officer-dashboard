import { expect, test, type Page } from '@playwright/test';
import { openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/**
 * What Settings shows for someone who may or may not manage the server, with the API answered in
 * the page: which panels they have, what is asked of the server, and the Backups panel.
 */

type Access = 'owner' | 'manager' | 'officer';

async function mockSettings(page: Page, access: Access, unfinished = false) {
  const requests: string[] = [];
  const fixtures: Record<string, unknown> = {
    '/api/me': {
      user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: access === 'owner', avatarUrl: null, discordId: '100000000000000001', title: null },
      permissions: access === 'manager' ? ['manage_connections'] : [], onboarding: null, orgSetupRequired: unfinished,
    },
    '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: 'UTC', widgetLayout: [] },
    '/api/club/settings': { orgName: 'Sample club', clubTimezone: 'UTC', location: 'Seattle' },
    '/api/subteams': { subteams: [{ id: 'events', name: 'Events', members: 2, handlesDesign: false, permissions: [] }] },
    '/api/settings/backups': { d1Schedule: 'daily', d1UtcHour: 17, driveSchedule: 'monthly' },
    '/api/settings/discord-messages': {
      messages: [
        { id: 'request.submitted', label: 'Purchase submitted', description: 'A purchase request is submitted.', destination: 'channel', enabled: false, sensitive: false, warning: '' },
        { id: 'access-sync-removed', label: 'Manual sign-in removals', description: 'Removed by hand.', destination: 'channel', enabled: true, sensitive: true, warning: 'This is a tampering signal.' },
        { id: 'request.approved.dm', label: 'Your purchase approved', description: 'Tells the requester.', destination: 'dm', enabled: true, sensitive: false, warning: '' },
        { id: 'team.added.dm', label: 'Added to a team', description: 'Tells the officer.', destination: 'dm', enabled: false, sensitive: false, warning: '' },
      ],
    },
    '/api/setup/status': {
      integrations: [{ key: 'drive', label: 'Google Drive', state: 'missing', action: 'connect', detail: 'A'.repeat(200), docs: 'https://example.org' },
        { key: 'org-calendar', label: 'Org Google Calendar', state: 'connected', action: 'none', detail: 'Connected.', docs: 'https://example.org' }],
      steps: [{ key: 'owner', label: 'Owner', state: 'todo', detail: 'Review the install', command: 'scripts/setup verify' },
        { key: 'backups', label: 'Backups', state: 'done', detail: 'The last backup succeeded 2026-12-02 03:00 UTC.', command: 'scripts/setup verify' }],
    },
  };
  // Only the API: a `**/api/**` glob would also catch the dev server's /src/lib/api/ modules.
  await page.route((url) => url.pathname.startsWith('/api/'), async (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push(path);
    await route.fulfill(path in fixtures ? { json: fixtures[path] } : { status: 503, json: { error: 'unavailable' } });
  });
  return requests;
}

const listed = (page: Page, id: string) => settingsDialog(page).locator(`.st-list [data-panel="${id}"]`);
const bar = (page: Page) => settingsDialog(page).locator('[data-settings-bar]');
const signedInChecks = (requests: string[]) => requests.filter((path) => path === '/api/me').length;

test('on a phone Settings starts at the list and works with the keyboard, addresses and a narrow screen', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/settings');
  const teams = listed(page, 'teams');
  await expect(teams).toBeVisible();
  await expect(settingsDialog(page)).toHaveAttribute('data-at', 'list');
  await teams.focus();
  await teams.press('Enter');
  await expect(settingsPanel(page, 'teams')).toBeVisible();
  await expect(settingsPanel(page, 'teams')).toContainText('2 people');
  await page.keyboard.press('Escape');
  await expect(settingsPanel(page, 'teams')).toBeHidden();
  await expect(teams).toBeFocused();
  // How many messages are on is said beside each topic.
  const discord = await openSettings(page, 'discord');
  await expect(discord.locator('[data-discord-topic="Purchases"] .fold-summary')).toHaveText('0 of 1 on');
  await discord.getByRole('button', { name: 'Direct messages' }).click();
  await expect(discord.locator('[data-discord-topic] .fold-summary')).toHaveText('1 of 2 on');

  await page.goto('about:blank');
  await page.goto('/settings#teams');
  await expect(settingsPanel(page, 'teams')).toBeVisible();
  await page.goto('/setup#drive');
  await expect(page).toHaveURL(/\/settings\/?#drive$/);
  await expect(page.getByRole('heading', { name: 'Google Drive' })).toBeVisible();
  await settingsDialog(page).getByRole('button', { name: 'All settings' }).click();
  await expect(listed(page, 'install-steps')).toContainText('install step');
  for (const id of await settingsDialog(page).locator('.st-list [data-panel]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.panel!))) {
    const panel = await openSettings(page, id);
    for (const fold of await panel.locator('.fold-btn').all()) if ((await fold.getAttribute('aria-expanded')) === 'false') await fold.click();
    expect(await panel.locator('.st-b').evaluate((el) => el.scrollWidth <= el.clientWidth), id).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  }
});

for (const access of ['manager', 'officer'] as const) {
  test(`legacy Setup redirects and respects ${access} permissions`, async ({ page }) => {
    const requests = await mockSettings(page, access);
    await page.goto('/setup');
    await expect(page).toHaveURL(/\/settings\/?#advanced$/);
    if (access === 'manager') {
      await expect(settingsPanel(page, 'connections').locator('#discord-connectors')).toBeVisible();
      await openSettings(page, 'install-steps');
      await expect(page.locator('[data-install-steps]')).toBeVisible();
    } else {
      // Nothing of the server's is theirs; the old page left them the tour and the intro.
      await expect(settingsPanel(page, 'tour')).toBeVisible();
      for (const id of ['connections', 'google-accounts', 'backups', 'install-steps', 'discord', 'luma', 'teams']) await expect(listed(page, id)).toHaveCount(0);
      expect(requests).not.toContain('/api/setup/status');
      expect(requests).not.toContain('/api/settings/backups');
      expect(requests).not.toContain('/api/settings/discord-messages');
    }
    await expect(page.locator('[data-nav="setup"]')).toHaveCount(0);
    expect(requests).not.toContain('/api/settings/connections');
  });
}

test('an unfinished install can reach the checks and return to its wizard', async ({ page }) => {
  await mockSettings(page, 'owner', true);
  await page.goto('/setup#install-steps');
  await expect(page.locator('[data-install-steps]')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished] a')).toHaveAttribute('href', '/org-setup');
  await expect(listed(page, 'profile')).toHaveCount(0);
});

test('a connection manager can retry and save backup schedules without changing the configured UTC hour', async ({ page }) => {
  await mockSettings(page, 'manager');
  let saved = { d1Schedule: 'daily', d1UtcHour: 17, driveSchedule: 'monthly' };
  let rejectSave = true;
  let reads = 0;
  await page.route('**/api/settings/backups', async route => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON();
      expect(body).toEqual({ d1Schedule: '6h', driveSchedule: 'weekly' });
      if (rejectSave) {
        rejectSave = false;
        await route.fulfill({ status: 503, json: { error: 'unavailable' } });
        return;
      }
      saved = { ...saved, ...body };
    } else reads++;
    await route.fulfill({ json: saved });
  });
  await page.goto('/settings#backups');
  const d1 = page.getByLabel('Cloudflare D1 backups');
  const drive = page.getByLabel('Google Drive copies');
  const save = bar(page).getByRole('button', { name: 'Save' });
  await expect(d1).toHaveValue('daily');
  await expect(drive).toHaveValue('monthly');
  // Nothing changed, nothing to save.
  await expect(bar(page)).toHaveCount(0);
  await expect(d1).toHaveAccessibleDescription(/24 hours/);
  await expect(page.locator('[data-last-backup]')).toContainText('2026-12-02 03:00 UTC');
  await d1.selectOption('hourly');
  await expect(d1).toHaveAccessibleDescription(/1 hour of changes/);
  await drive.selectOption('off');
  await expect(drive).toHaveAccessibleDescription(/copies are off/);
  await d1.selectOption('6h');
  await expect(d1).toHaveAccessibleDescription(/6 hours/);
  await drive.selectOption('weekly');
  await save.click();
  await expect(page.locator('[data-backups]').getByRole('alert')).toBeVisible();
  await expect(bar(page)).toBeVisible();
  expect(saved.d1Schedule).toBe('daily');
  await save.click();
  await expect(settingsDialog(page).locator('[data-settings-saved]')).toHaveText('Saved');
  await expect(bar(page)).toHaveCount(0);
  expect(saved).toEqual({ d1Schedule: '6h', d1UtcHour: 17, driveSchedule: 'weekly' });
  await page.reload();
  await expect(d1).toHaveValue('6h');
  await expect(drive).toHaveValue('weekly');
  expect(reads).toBe(2);
});

test('the pop-up, its groups and its panel are named, and sign-out is always in the list', async ({ page }) => {
  await mockSettings(page, 'officer');
  await page.goto('/settings');
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible();
  const list = settingsDialog(page).getByRole('navigation', { name: 'Settings', exact: true });
  if ((await settingsDialog(page).getAttribute('data-at')) === 'panel' && page.viewportSize()!.width < 768) await settingsDialog(page).getByRole('button', { name: 'All settings' }).click();
  for (const name of ['My account', 'Appearance', 'Notifications']) await expect(list.getByRole('list', { name, exact: true })).toBeVisible();
  for (const name of ['Organization', 'Admin']) await expect(list.getByRole('list', { name, exact: true })).toHaveCount(0);
  const named: [string, string][] = [['Profile', 'profile'], ['Time zone', 'time-zone'], ['Connected agents', 'agents'], ['Tour and intro', 'tour'], ['Theme and spacing', 'appearance'], ['Calendar invitations', 'calendar']];
  for (const [name] of named) await expect(list.getByRole('button', { name, exact: true })).toBeVisible();
  for (const [name, id] of named) {
    // Named by the title alone: any count stays out of the region's name.
    const panel = await openSettings(page, id);
    await expect(page.getByRole('region', { name, exact: true })).toBeVisible();
    await expect(panel.getByRole('heading', { name, exact: true, level: 2 })).toBeVisible();
  }
  // A panel that failed to load says so, with a way to try again.
  const calendar = settingsPanel(page, 'calendar');
  await expect(calendar.locator('.st-b').getByRole('button', { name: /try again/i })).toBeVisible();
  if (page.viewportSize()!.width < 768) await settingsDialog(page).getByRole('button', { name: 'All settings' }).click();
  const signOut = page.locator('[data-sign-out]');
  await expect(signOut).toBeVisible();
  await expect(signOut).toHaveText('Sign out');
  await expect(signOut.locator('xpath=ancestor::form')).toHaveAttribute('action', '/auth/logout');
});

test('a panel asks the server only once it is opened, and an address in the page opens another', async ({ page }) => {
  const requests = await mockSettings(page, 'owner');
  await page.goto('/settings#profile');
  await expect(settingsPanel(page, 'profile')).toBeVisible();
  await expect(listed(page, 'install-steps')).toContainText('install step');
  expect(requests).not.toContain('/api/settings/connections');
  expect(requests).not.toContain('/api/settings/drive/status');
  expect(requests).not.toContain('/api/settings/backups');
  await openSettings(page, 'connections');
  await expect.poll(() => requests.includes('/api/settings/connections')).toBe(true);
  await openSettings(page, 'google-accounts');
  await expect.poll(() => requests.includes('/api/settings/drive/status')).toBe(true);
  await page.evaluate(() => { location.hash = 'install-steps'; });
  await expect(settingsPanel(page, 'install-steps').locator('[data-install-steps]')).toBeInViewport();
});

test('the backup form uses plain words, the daily hour and a Drive warning', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings#backups');
  const panel = settingsPanel(page, 'backups');
  await expect(page.getByLabel('Google Drive copies')).toHaveValue('monthly');
  await expect(panel).not.toContainText('missing');
  const d1 = page.getByLabel('Cloudflare D1 backups');
  await expect(d1.locator('option[value=daily]')).toHaveText('Daily at 17:00 UTC');
  await expect(d1).toHaveAccessibleDescription(/daily backup runs at 17:00 UTC/);
  const warning = page.locator('[data-backup-drive-missing]');
  await expect(warning).toContainText('Google Drive is not set up');
  await expect(warning.getByRole('link', { name: 'Set up Google Drive' })).toHaveAttribute('href', '#drive');
  await page.getByLabel('Google Drive copies').selectOption('off');
  await expect(warning).toHaveCount(0);
  await d1.selectOption('hourly');
  await expect(d1).not.toHaveAccessibleDescription(/17:00/);
});

test('a backup schedule that fails to load offers a retry', async ({ page }) => {
  await mockSettings(page, 'manager');
  let failing = true;
  await page.route('**/api/settings/backups', async (route) => {
    if (failing) await route.fulfill({ status: 503, json: { error: 'unavailable' } });
    else await route.fulfill({ json: { d1Schedule: 'hourly', d1UtcHour: 3, driveSchedule: 'off' } });
  });
  await page.goto('/settings#backups');
  await expect(page.getByLabel('Cloudflare D1 backups')).toHaveCount(0);
  const retry = page.locator('[data-backups]').getByRole('button', { name: 'try again' });
  await expect(retry).toBeVisible();
  failing = false;
  await retry.click();
  await expect(page.getByLabel('Cloudflare D1 backups')).toHaveValue('hourly');
  await expect(page.getByLabel('Google Drive copies')).toHaveValue('off');
});

test('during organization setup the owner keeps the server panels and is not sent away', async ({ page }) => {
  const requests = await mockSettings(page, 'owner', true);
  await page.goto('/settings#install-steps');
  await expect(page.locator('[data-install-steps]')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished] a')).toHaveAttribute('href', '/org-setup');
  const ids = () => settingsDialog(page).locator('.st-list [data-panel]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.panel));
  expect(await ids()).toEqual(['sign-in-list', 'connections', 'google-accounts', 'backups', 'install-steps']);
  // The periodic session check runs again and leaves the owner here.
  const before = signedInChecks(requests);
  await page.evaluate(() => window.dispatchEvent(new Event('cseed-permissions')));
  await expect.poll(() => signedInChecks(requests)).toBeGreaterThan(before);
  await page.waitForTimeout(500);
  await expect(page).toHaveURL(/\/settings\/?#install-steps$/);
  await expect(page.locator('[data-install-steps]')).toBeVisible();
  // Any other Settings address opens one of the same panels; other pages go back to the wizard.
  await page.goto('about:blank');
  await page.goto('/settings#teams');
  await expect(page.locator('[data-org-setup-unfinished]')).toBeVisible();
  expect(await ids()).toEqual(['sign-in-list', 'connections', 'google-accounts', 'backups', 'install-steps']);
  await expect(settingsPanel(page, 'teams')).toHaveCount(0);
  await page.goto('/officers');
  await expect(page).toHaveURL(/\/org-setup/);
});

for (const query of ['drive=connected', 'orgGoogle=connected']) {
  test(`during organization setup the owner stays on Settings after the ${query.split('=')[0]} sign-in returns`, async ({ page }) => {
    const requests = await mockSettings(page, 'owner', true);
    await page.goto('/settings?' + query);
    await expect(settingsPanel(page, 'google-accounts')).toBeVisible();
    // The panel drops the query, leaving plain /settings.
    await expect(page).toHaveURL(/\/settings\/?(#[\w-]*)?$/);
    expect(new URL(page.url()).search).toBe('');
    const before = signedInChecks(requests);
    await page.evaluate(() => window.dispatchEvent(new Event('cseed-permissions')));
    await expect.poll(() => signedInChecks(requests)).toBeGreaterThan(before);
    await page.waitForTimeout(500);
    await expect(page).toHaveURL(/\/settings/);
    await expect(settingsPanel(page, 'google-accounts')).toBeVisible();
  });
}

test('the unfinished-setup notice is for the owner only', async ({ page }) => {
  await mockSettings(page, 'manager', true);
  await page.goto('/settings#install-steps');
  await expect(page.locator('[data-install-steps]')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished]')).toHaveCount(0);
});

test('headings go down one level at a time in every server panel', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings#connections');
  for (const id of ['discord-connectors', 'google-connectors', 'cloudflare-connectors']) await expect(page.locator(`h3#${id}`)).toHaveCount(1);
  for (const id of ['connections', 'google-accounts', 'backups', 'install-steps']) {
    const panel = await openSettings(page, id);
    await expect(panel.locator('[aria-busy="true"]')).toHaveCount(0);
    if (id === 'google-accounts') for (const part of ['drive', 'org-calendar']) await expect(panel.locator(`h3#${part}`)).toHaveCount(1);
    // Dialogs (drawers) start their own outline; the panel's title is its only h2.
    const levels = await panel.evaluate((el) =>
      [...el.querySelectorAll('h2, h3, h4, h5, h6')].filter((h) => h.closest('dialog') === el.closest('dialog')).map((h) => Number(h.tagName[1])));
    expect(levels[0]).toBe(2);
    expect(levels.filter((n) => n === 2)).toHaveLength(1);
    for (let i = 1; i < levels.length; i++) expect(levels[i]! - levels[i - 1]!, `${id}: ${levels.join(',')}`).toBeLessThanOrEqual(1);
  }
});

test('a link in a panel opens the panel it names, and a fragment wins over a Google sign-in return', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings?google=connected#backups');
  await expect(settingsPanel(page, 'backups')).toBeVisible();
  await expect(settingsPanel(page, 'calendar')).toHaveCount(0);
  await page.locator('[data-backup-drive-missing] a').click();
  await expect(page).toHaveURL(/#drive$/);
  await expect(settingsPanel(page, 'google-accounts').locator('#drive')).toBeInViewport();
  await page.goto('/settings?reload=1#discord-webhook');
  await expect(settingsPanel(page, 'connections')).toBeVisible();
});

test('a backup schedule save refreshes the install status', async ({ page }) => {
  const requests = await mockSettings(page, 'manager');
  await page.route('**/api/settings/backups', (route) =>
    route.fulfill({ json: { d1Schedule: route.request().method() === 'PUT' ? 'hourly' : 'daily', d1UtcHour: 17, driveSchedule: 'monthly' } }));
  await page.goto('/settings#backups');
  await page.getByLabel('Cloudflare D1 backups').selectOption('hourly');
  const before = requests.filter((path) => path === '/api/setup/status').length;
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(settingsDialog(page).locator('[data-settings-saved]')).toBeVisible();
  await expect.poll(() => requests.filter((path) => path === '/api/setup/status').length).toBeGreaterThan(before);
});

test('a Drive that needs attention is not reported as missing', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.route('**/api/setup/status', (route) => route.fulfill({ json: {
    integrations: [{ key: 'drive', label: 'Google Drive', state: 'error', action: 'connect', detail: 'Reconnect.', docs: 'https://example.org' }], steps: [] } }));
  await page.goto('/settings#backups');
  await expect(page.locator('[data-backup-drive-missing]')).toContainText('Google Drive needs attention');
});

test('a link to a server panel tells someone without Manage connections why it isn’t there', async ({ page }) => {
  await mockSettings(page, 'officer');
  await page.goto('/setup#org-calendar');
  await expect(page.locator('[data-settings-missing]')).toContainText('needs the Manage connections permission');
  await page.goto('/settings?reload=1#advanced');
  await expect(settingsPanel(page, 'tour')).toBeVisible();
  await expect(page.locator('[data-settings-missing]')).toHaveCount(0);
});
