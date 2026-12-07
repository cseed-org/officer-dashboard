import { expect, test, type Page } from '@playwright/test';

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

test('settings starts collapsed and works with keyboard, fragments and narrow screens', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/settings');
  const teams = page.locator('#teams button');
  await expect(teams).toContainText('1 team');
  await expect(page.locator('.settings-toggle[aria-expanded=true]')).toHaveCount(0);
  await expect(page.locator('#discord button')).toContainText('1 channel message off · 1 of 2 DMs on');
  await teams.focus();
  await teams.press('Enter');
  await expect(page.locator('#teams-panel')).toBeVisible();
  await teams.press('Space');
  await expect(teams).toHaveAttribute('aria-expanded', 'false');
  await expect(teams).toBeFocused();
  await page.goto('/settings#teams');
  await expect(teams).toHaveAttribute('aria-expanded', 'true');
  await page.goto('/setup#drive');
  await expect(page).toHaveURL(/\/settings\/?#drive$/);
  await expect(page.getByRole('heading', { name: 'Google Drive' })).toBeVisible();
  await expect(page.locator('#advanced button')).toContainText('install step');
  await expect(page.locator('#discord-connectors')).toBeVisible();
  for (const button of await page.locator('.settings-toggle').all()) {
    if (await button.getAttribute('aria-expanded') === 'false') await button.click();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  }
});

for (const access of ['manager', 'officer'] as const) {
  test(`legacy Setup redirects and respects ${access} permissions`, async ({ page }) => {
    const requests = await mockSettings(page, access);
    await page.goto('/setup');
    await expect(page).toHaveURL(/\/settings\/?#advanced$/);
    await expect(page.locator('#advanced button')).toHaveAttribute('aria-expanded', 'true');
    if (access === 'manager') await expect(page.locator('#install-steps')).toBeVisible();
    else {
      await expect(page.locator('#install-steps')).toHaveCount(0);
      expect(requests).not.toContain('/api/setup/status');
      expect(requests).not.toContain('/api/settings/backups');
      expect(requests).not.toContain('/api/settings/discord-messages');
      await expect(page.getByRole('region', { name: 'Discord', exact: true })).toHaveCount(0);
      await expect(page.getByLabel('Cloudflare D1 backups')).toHaveCount(0);
    }
    await expect(page.locator('#connections, [data-nav="setup"]')).toHaveCount(0);
    expect(requests).not.toContain('/api/settings/connections');
  });
}

test('an unfinished install can reach the checks and return to its wizard', async ({ page }) => {
  await mockSettings(page, 'owner', true);
  await page.goto('/setup#install-steps');
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished] a')).toHaveAttribute('href', '/org-setup');
  await expect(page.locator('#profile')).toHaveCount(0);
});

test('a connection manager can retry and save backup schedules without changing the configured UTC hour', async ({ page }) => {
  await mockSettings(page, 'manager');
  let saved = { d1Schedule: 'daily', d1UtcHour: 17, driveSchedule: 'monthly' };
  let rejectSave = true;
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
    }
    await route.fulfill({ json: saved });
  });
  await page.goto('/settings#backups');
  const d1 = page.getByLabel('Cloudflare D1 backups');
  const drive = page.getByLabel('Google Drive copies');
  const save = page.getByRole('button', { name: 'Save backup schedule' });
  await expect(d1).toHaveValue('daily');
  await expect(drive).toHaveValue('monthly');
  await expect(save).toBeDisabled();
  await expect(d1).toHaveAccessibleDescription(/24 hours/);
  await expect(page.locator('#backups').locator('xpath=ancestor::section[1]')).toContainText('2026-12-02 03:00 UTC');
  await d1.selectOption('hourly');
  await expect(d1).toHaveAccessibleDescription(/1 hour of changes/);
  await drive.selectOption('off');
  await expect(drive).toHaveAccessibleDescription(/copies are off/);
  await d1.selectOption('6h');
  await expect(d1).toHaveAccessibleDescription(/6 hours/);
  await drive.selectOption('weekly');
  await save.click();
  await expect(save.locator('xpath=ancestor::form').getByRole('alert')).toBeVisible();
  await expect(page.locator('#advanced button')).toContainText('D1 backups daily');
  await save.click();
  await expect(page.getByText('Backup schedule saved.')).toBeVisible();
  await expect(save).toBeDisabled();
  await expect(page.locator('#advanced button')).toContainText('D1 backups every 6 hours');
  await page.reload();
  await expect(d1).toHaveValue('6h');
  await expect(drive).toHaveValue('weekly');
});

test('every section is a named region and sign-out shows without expanding anything', async ({ page }) => {
  await mockSettings(page, 'officer');
  await page.goto('/settings');
  await expect(page.locator('.settings-toggle[aria-expanded=true]')).toHaveCount(0);
  for (const name of ['Your profile', 'Appearance', 'Time zone', 'Organization', 'Teams', 'Club links', 'Calendar', 'Connected agents', 'Advanced']) {
    // Named by the title alone: the summary and any badge stay out of the region's name.
    await expect(page.getByRole('region', { name, exact: true })).toBeVisible();
  }
  for (const section of await page.locator('section.settings-section').all()) {
    const labelledBy = await section.getAttribute('aria-labelledby');
    expect(labelledBy).toBeTruthy();
    await expect(section.locator(`h2 #${labelledBy}`)).toHaveCount(1);
  }
  // A summary that failed to load is flagged like the other sections.
  await expect(page.locator('#calendar .badge--attention')).toHaveText('Calendar settings unavailable');
  const signOut = page.locator('[data-sign-out]');
  await expect(signOut).toBeVisible();
  await expect(signOut).toHaveText('Sign out');
  await expect(signOut.locator('xpath=ancestor::section')).toHaveCount(0);
  await expect(signOut.locator('xpath=ancestor::form')).toHaveAttribute('action', '/auth/logout');
});

test('a section body mounts the first time it opens and keeps deep links working', async ({ page }) => {
  const requests = await mockSettings(page, 'owner');
  await page.goto('/settings');
  const advanced = page.locator('#advanced button');
  // The collapsed summaries come from their own requests: no section body is mounted yet.
  await expect(page.locator('#teams button')).toContainText('1 team');
  await expect(advanced).toContainText('install step');
  await expect(page.locator('#teams-panel > *, #advanced-panel > *')).toHaveCount(0);
  expect(requests).not.toContain('/api/settings/connections');
  expect(requests).not.toContain('/api/settings/drive/status');
  await advanced.click();
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect.poll(() => requests.includes('/api/settings/connections')).toBe(true);
  await expect.poll(() => requests.includes('/api/settings/drive/status')).toBe(true);
  // Closing keeps what was mounted; an in-page link reopens the section at its target.
  await advanced.click();
  await expect(page.locator('#advanced-panel')).toBeHidden();
  await expect(page.locator('#install-steps')).toHaveCount(1);
  await page.evaluate(() => { location.hash = 'install-steps'; });
  await expect(advanced).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('#install-steps')).toBeInViewport();
});

test('the Advanced summary and the backup form use plain words, the daily hour and a Drive warning', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings#backups');
  const advanced = page.locator('#advanced button');
  await expect(advanced).toContainText('Drive not set up');
  await expect(advanced).toContainText('D1 backups daily');
  await expect(advanced).toContainText('Drive copies monthly');
  await expect(advanced).not.toContainText('missing');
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
  const retry = page.locator('#backups').locator('xpath=ancestor::section[1]').getByRole('button', { name: 'try again' });
  await expect(retry).toBeVisible();
  failing = false;
  await retry.click();
  await expect(page.getByLabel('Cloudflare D1 backups')).toHaveValue('hourly');
  await expect(page.getByLabel('Google Drive copies')).toHaveValue('off');
  await expect(page.locator('#advanced button')).toContainText('D1 backups hourly · Drive copies off');
});

test('the club links count reads in the singular for one link', async ({ page }) => {
  await mockSettings(page, 'officer');
  await page.route('**/api/club/settings', (route) =>
    route.fulfill({ json: { orgName: 'Sample club', clubTimezone: 'UTC', location: 'Seattle', websiteUrl: 'https://example.org', notionUrl: '', driveUrl: '' } }));
  await page.goto('/settings');
  await expect(page.locator('#club-links .settings-summary')).toHaveText('1 club link');
});

test('during organization setup the owner keeps Advanced open and is not sent away', async ({ page }) => {
  const requests = await mockSettings(page, 'owner', true);
  await page.goto('/settings#advanced');
  await expect(page.getByRole('region', { name: /^Advanced/ })).toBeVisible();
  // Pinned open: no toggle that could close it and drop the fragment.
  await expect(page.locator('.settings-toggle')).toHaveCount(1);
  await expect(page.locator('#advanced button, #advanced [aria-expanded]')).toHaveCount(0);
  await expect(page.locator('#advanced-panel')).toBeVisible();
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished] a')).toHaveAttribute('href', '/org-setup');
  // The periodic session check runs again and leaves the owner here.
  const meCalls = () => requests.filter((path) => path === '/api/me').length;
  const before = meCalls();
  await page.evaluate(() => window.dispatchEvent(new Event('cseed-permissions')));
  await expect.poll(meCalls).toBeGreaterThan(before);
  await page.waitForTimeout(500);
  await expect(page).toHaveURL(/\/settings\/?#advanced$/);
  await expect(page.locator('#install-steps')).toBeVisible();
  // Any other Settings address shows the same pinned Advanced; other pages go back to the wizard.
  await page.goto('about:blank');
  await page.goto('/settings#teams');
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect(page.locator('#teams')).toHaveCount(0);
  await page.goto('/officers');
  await expect(page).toHaveURL(/\/org-setup/);
});

for (const query of ['drive=connected', 'orgGoogle=connected']) {
  test(`during organization setup the owner stays on Settings after the ${query.split('=')[0]} sign-in returns`, async ({ page }) => {
    const requests = await mockSettings(page, 'owner', true);
    await page.goto('/settings?' + query);
    await expect(page.locator('#install-steps')).toBeVisible();
    // The panel drops the query, leaving plain /settings.
    await expect(page).toHaveURL(/\/settings\/?(#[\w-]*)?$/);
    expect(new URL(page.url()).search).toBe('');
    const meCalls = () => requests.filter((path) => path === '/api/me').length;
    const before = meCalls();
    await page.evaluate(() => window.dispatchEvent(new Event('cseed-permissions')));
    await expect.poll(meCalls).toBeGreaterThan(before);
    await page.waitForTimeout(500);
    await expect(page).toHaveURL(/\/settings/);
    await expect(page.locator('#install-steps')).toBeVisible();
  });
}

test('the unfinished-setup notice is for the owner only', async ({ page }) => {
  await mockSettings(page, 'manager', true);
  await page.goto('/settings#install-steps');
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect(page.locator('[data-org-setup-unfinished]')).toHaveCount(0);
});

test('the five Advanced sections use h3 under its h2', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings#install-steps');
  await expect(page.locator('#install-steps')).toBeVisible();
  for (const id of ['backups', 'discord-connectors', 'google-connectors', 'cloudflare-connectors', 'install-steps']) {
    await expect(page.locator(`h3#${id}`)).toHaveCount(1);
  }
  // Drive and the organization calendar are controls inside Google connectors.
  for (const id of ['drive', 'org-calendar']) await expect(page.locator(`[data-advanced-group="google-connectors"] h4#${id}`)).toHaveCount(1);
  // Dialogs (drawers) start their own outline; nothing else in Advanced is an h2.
  expect(await page.locator('#advanced-panel h2').evaluateAll((hs) => hs.filter((h) => !h.closest('dialog')).length)).toBe(0);
});

test('a link keeps open sections open and a fragment wins over a Google sign-in return', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.goto('/settings?google=connected#advanced');
  const advanced = page.locator('#advanced button');
  const calendar = page.locator('#calendar button');
  const teams = page.locator('#teams button');
  await expect(advanced).toHaveAttribute('aria-expanded', 'true');
  await expect(calendar).toHaveAttribute('aria-expanded', 'false');
  await teams.click();
  await page.locator('[data-backup-drive-missing] a').click();
  await expect(page).toHaveURL(/#drive$/);
  await expect(advanced).toHaveAttribute('aria-expanded', 'true');
  await expect(teams).toHaveAttribute('aria-expanded', 'true');
  await expect(calendar).toHaveAttribute('aria-expanded', 'false');
  await page.goto('/settings?reload=1#discord-webhook');
  await expect(advanced).toHaveAttribute('aria-expanded', 'true');
});

test('a backup schedule save refreshes the install status', async ({ page }) => {
  const requests = await mockSettings(page, 'manager');
  await page.route('**/api/settings/backups', (route) =>
    route.fulfill({ json: { d1Schedule: route.request().method() === 'PUT' ? 'hourly' : 'daily', d1UtcHour: 17, driveSchedule: 'monthly' } }));
  await page.goto('/settings#backups');
  await page.getByLabel('Cloudflare D1 backups').selectOption('hourly');
  const before = requests.filter((path) => path === '/api/setup/status').length;
  await page.getByRole('button', { name: 'Save backup schedule' }).click();
  await expect(page.getByText('Backup schedule saved.')).toBeVisible();
  await expect.poll(() => requests.filter((path) => path === '/api/setup/status').length).toBeGreaterThan(before);
});

test('a Drive that needs attention is not reported as missing', async ({ page }) => {
  await mockSettings(page, 'owner');
  await page.route('**/api/setup/status', (route) => route.fulfill({ json: {
    integrations: [{ key: 'drive', label: 'Google Drive', state: 'error', action: 'connect', detail: 'Reconnect.', docs: 'https://example.org' }], steps: [] } }));
  await page.goto('/settings#backups');
  await expect(page.locator('[data-backup-drive-missing]')).toContainText('Google Drive needs attention');
});

test('an Advanced link tells someone without Manage connections why it shows nothing more', async ({ page }) => {
  await mockSettings(page, 'officer');
  await page.goto('/setup#org-calendar');
  await expect(page.locator('[data-advanced-needs-permission]')).toContainText('require Manage connections');
  await page.goto('/settings?reload=1#advanced');
  await expect(page.locator('[data-advanced-needs-permission]')).toHaveCount(0);
});
