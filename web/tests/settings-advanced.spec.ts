import { expect, test, type Page } from '@playwright/test';
import { ACCESS_SYNC, INTEGRATIONS, mockAdvanced, STEPS } from './advanced-fixtures';
import { openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/**
 * The panels about the server: Connections (Discord, Google, Cloudflare and email, each one a
 * closed section with its state beside its name), Google accounts, Backups, Install steps and the
 * Sign-in list. What needs attention is counted once and shown on the gear, beside each panel in
 * the list, and in a list at the top of Connections. The API is answered in the page
 * (advanced-fixtures.ts).
 */
const group = (page: Page, id: string) => page.locator(`[data-connector-group="${id}"]`);
const listed = (page: Page, id: string) => settingsDialog(page).locator(`.st-list [data-panel="${id}"]`);
const red = (page: Page, id: string) => listed(page, id).locator('[data-count-badge="alert"] [aria-hidden]');
/** On a phone the list is a screen of its own. */
async function toList(page: Page) {
  const back = settingsDialog(page).getByRole('button', { name: 'All settings' });
  if (await back.isVisible()) await back.click();
}
const toggle = (page: Page, row: string) => page.locator(row).locator('.fold-btn').first();

test('the server has four panels in order, and Connections its groups, with headings that stand out', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#connections');
  await expect(page.locator('#discord-connectors')).toBeVisible();
  const ids = await settingsDialog(page).locator('.st-list [data-panel]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.panel));
  expect(ids.slice(-4)).toEqual(['connections', 'google-accounts', 'backups', 'install-steps']);
  const headings = settingsPanel(page, 'connections').locator('h3');
  await expect(headings).toHaveText(['Discord', 'Google', 'Cloudflare', 'Email', 'Agents officers connected']);
  // Heavier than the line under each row's name.
  const weight = (selector: string) => page.locator(selector).first().evaluate((el) => Number(getComputedStyle(el).fontWeight));
  expect(await weight('#discord-connectors')).toBeGreaterThan(await weight('[data-connector-group="discord"] .fold-sub'));
  // The old part names are gone.
  for (const name of ['Discord connectors', 'Managed on the server']) await expect(page.getByRole('heading', { name, exact: true })).toHaveCount(0);
});

test('each group and Install steps has its own rows, each saying its state without being opened', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#connections');
  await expect(page.locator('[data-connection]')).toHaveCount(4);
  const rows: Record<string, string[]> = {
    discord: ['Discord bot', 'Discord notifications', 'Discord login', 'Bootstrap owner'],
    google: ['Google OAuth client', 'Google service account', 'Token sealing key'],
    cloudflare: ['Cloudflare API token', 'D1 backups', 'Access sign-in sync', 'Access verification', 'Cloudflare service tokens'],
    // SMTP, which no other group claims.
    email: ['SMTP email'],
  };
  for (const [id, names] of Object.entries(rows)) {
    await expect(group(page, id).locator('.fold-title')).toHaveText(names);
    await expect(group(page, id).locator('.fold-btn .badge')).toHaveCount(names.length);
    for (const status of await group(page, id).locator('.fold-btn .badge').all()) await expect(status).toHaveText(/\S/);
  }
  await expect(group(page, 'email').locator('[data-managed="smtp"]')).toContainText('SMTP_HOST');
  // Every server row is still marked as before, and nothing appears twice.
  await expect(page.locator('[data-managed]')).toHaveCount(6);
  for (const id of ['discord-login', 'smtp', 'cloudflare', 'd1-backups', 'bootstrap-owner', 'sealing-key', 'cloudflare-access-sync']) {
    await expect(page.locator(`[id="${id}"]`)).toHaveCount(1);
  }
  // Drive and the club calendar have a panel of their own, with the server's note on each.
  const google = await openSettings(page, 'google-accounts');
  await expect(google.locator('h3#drive')).toHaveText('Google Drive');
  await expect(google.locator('h3#org-calendar')).toHaveText('Club calendar');
  await expect(google).toContainText('Last export: no export yet');
  await expect(google).toContainText('Connected as club@example.org');
  await openSettings(page, 'install-steps');
  const steps = page.locator('[data-install-steps]');
  await expect(steps.locator('[data-install-step]')).toHaveCount(STEPS.length);
  for (const step of STEPS) {
    const row = steps.locator(`[data-install-step="${step.key}"]`);
    await expect(row).toContainText(step.detail);
    await expect(row.locator('[data-server-command]')).toHaveText(step.command);
  }
  await expect(page.locator('[id="step-access-sync"]')).toHaveCount(1);
});

test('a row says whether it is changed here or on the server, naming the setting, and only dashboard rows have buttons', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#connections');
  const bot = page.locator('[data-connection="discord-bot"]');
  await expect(bot.locator('[data-connection-replace]')).toBeHidden();
  await toggle(page, '[data-connection="discord-bot"]').click();
  await expect(bot.locator('[data-managed-where]')).toHaveText('Here, by an owner');
  await expect(bot.locator('[data-connection-replace]')).toBeVisible();
  await expect(bot.locator('[data-connection-source]')).toHaveText('Server file');
  const login = page.locator('[data-connector="discord-login"]');
  await toggle(page, '[data-connector="discord-login"]').click();
  await expect(login.locator('[data-managed-where]')).toHaveText(/^On the server/);
  await expect(login.locator('[data-server-setting]')).toContainText('DISCORD_CLIENT_ID');
  await expect(login.locator('[data-server-command]')).toHaveText('scripts/setup discord --yes');
  // Copying the command is all there is to do here.
  await expect(login.locator('.fold-content :is(button, a)')).toHaveCount(1);
  await expect(login.locator('.fold-content button')).toHaveAccessibleName('Copy the command');
  const verification = page.locator('[data-connector="access-verification"]');
  await expect(verification.locator('[data-server-setting]')).toContainText('CLOUDFLARE_ACCESS_MODE');
  await expect(verification.locator('.badge').first()).toHaveText('Not known here');
  // Replace opens its form inside the row.
  await bot.locator('[data-connection-replace]').click();
  await expect(bot.locator('[data-connection-form]')).toBeVisible();
  await expect(bot.locator('[data-connection-form] h5')).toHaveText('Replace: Bot token');
  await bot.getByRole('button', { name: 'Cancel' }).click();
  // Drive and the club calendar are a link away.
  await settingsPanel(page, 'connections').getByRole('link', { name: 'Google accounts' }).click();
  await expect(page).toHaveURL(/#google-accounts$/);
  await expect(page.locator('h3#drive')).toBeInViewport();
});

test('the sign-in list has a panel for someone who approves sign-in changes, and its connection links to it', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#sign-in-list');
  const list = settingsPanel(page, 'sign-in-list').locator('[data-sign-in-list]');
  await expect(list).toHaveAttribute('data-sign-in-list', 'off');
  await expect(list).toBeInViewport();
  await openSettings(page, 'connections');
  await toggle(page, '[data-connector="access-sync"]').click();
  await page.locator('[data-connector="access-sync"] [data-connector-control]').click();
  await expect(page).toHaveURL(/#sign-in-list$/);
  await expect(list).toBeVisible();
});

const OLD_ADDRESSES = [
  ['connections', 'connections', '#discord-connectors'], ['managed-on-server', 'connections', '#discord-connectors'], ['discord-bot', 'connections', '#connection-discord-bot'],
  ['discord-webhook', 'connections', '#connection-discord-webhook'], ['smtp', 'connections', '#smtp'], ['org-calendar', 'google-accounts', '#org-calendar'], ['drive', 'google-accounts', '#drive'],
  ['install-steps', 'install-steps', '[data-install-steps]'], ['backups', 'backups', '[data-last-backup]'], ['cloudflare', 'connections', '#cloudflare'],
  ['discord-connectors', 'connections', '#discord-connectors'], ['google-connectors', 'connections', '#google-connectors'], ['cloudflare-connectors', 'connections', '#cloudflare-connectors'],
  ['step-owner', 'install-steps', '#step-owner'],
] as const;
test('every old address lands on its row', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  for (const [hash, panel, target] of OLD_ADDRESSES) {
    await page.goto('about:blank'); // a new hash alone does not load the page again
    await page.goto(`/settings#${hash}`);
    await expect.soft(settingsPanel(page, panel), `#${hash}`).toBeVisible();
    await expect.soft(page.locator(target), `#${hash}`).toBeInViewport();
    // One row: it is opened too.
    if (await page.locator(`${target}.fold`).count()) await expect.soft(toggle(page, target), `#${hash}`).toHaveAttribute('aria-expanded', 'true');
  }
});

test('the legacy /setup#connections address still lands in Connections', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/setup#connections');
  await expect(page).toHaveURL(/\/settings\/?#connections$/);
  await expect(page.locator('#discord-connectors')).toBeInViewport();
});

test('an owner whose saved keys fail to load sees them as unavailable, with a retry', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/connections': undefined } });
  await page.goto('/settings#connections');
  await expect(page.locator('[data-connections="error"]')).toContainText('could not be loaded');
  await expect(page.locator('#connection-google-oauth .badge')).toHaveText('Unavailable');
  await expect(page.locator('#connection-discord-bot .badge')).toHaveText('Configured');
});

test('Refresh status reloads the sign-in sync too, so the counts follow what was done', async ({ page }) => {
  const requests = await mockAdvanced(page, 'owner');
  await page.goto('/settings#advanced');
  await expect(page.locator('#discord-connectors')).toBeVisible();
  const syncReads = () => requests.filter((p) => p === '/api/admin/access-sync').length;
  const before = syncReads();
  await page.getByRole('button', { name: 'Refresh status' }).click();
  await expect.poll(syncReads).toBeGreaterThan(before);
});

test('an expiring sync token is counted once, not again as the sync step it makes "to do"', async ({ page }) => {
  const soon = new Date(Date.now() + 10 * 86400_000).toISOString();
  await mockAdvanced(page, 'owner', { overrides: {
    '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS.map((s) => (s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Its token expires soon.' } : s)) },
    '/api/admin/access-sync': { ...ACCESS_SYNC, configured: true, started: true, token: { status: 'active', expiresOn: soon, expiringSoon: true, error: null } },
  } });
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-needs-attention] li')).toHaveCount(1);
  await expect(page.locator('[data-attention-item="access-sync-token"]')).toContainText('Expires');
  await toList(page);
  await expect(settingsDialog(page).locator('.st-list [data-count-badge="alert"] [aria-hidden]')).toHaveText(['1']);
  await expect(red(page, 'sign-in-list')).toHaveText('1');
});

test('a connection manager who is not an owner sees status only, and the Google keys as owner only', async ({ page }) => {
  const requests = await mockAdvanced(page, 'manager');
  await page.goto('/settings#advanced');
  await expect(page.locator('#discord-connectors')).toBeVisible();
  expect(requests).not.toContain('/api/settings/connections');
  expect(requests).not.toContain('/api/admin/access-sync');
  await expect(page.locator('[data-connection-replace]')).toHaveCount(0);
  await expect(page.locator('#connection-discord-bot .badge')).toHaveText('Configured');
  await expect(page.locator('#connection-google-oauth .badge')).toHaveText('Owner only');
  await expect(listed(page, 'sign-in-list')).toHaveCount(0);
});

test('an officer without Manage connections sees no server panels and no attention count', async ({ page }) => {
  const requests = await mockAdvanced(page, 'officer');
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-replay-tour]')).toBeVisible();
  for (const id of ['connections', 'google-accounts', 'backups', 'install-steps', 'sign-in-list']) await expect(listed(page, id)).toHaveCount(0);
  await expect(page.locator('[data-count-badge]')).toHaveCount(0);
  await expect(page.locator('[data-nav-attention]')).toHaveCount(0);
  expect(requests).not.toContain('/api/setup/status');
});

test('on a 390 px phone every row keeps its state and nothing scrolls sideways', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/settings#connections');
  await expect(page.locator('[data-connection]')).toHaveCount(4);
  for (const id of ['connections', 'install-steps']) {
    const panel = await openSettings(page, id);
    await expect(panel.locator('.fold-btn').first()).toBeVisible();
    for (const fold of await panel.locator('.fold-btn').all()) {
      const box = (await fold.locator('.fold-summary').boundingBox())!;
      expect(box.x + box.width).toBeLessThanOrEqual(390);
      await fold.click();
    }
    expect(await panel.locator('.st-b').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
});

test('with nothing broken there is no red badge anywhere, only the grey install-step count', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings');
  await expect(settingsDialog(page)).toBeVisible();
  // Two steps to do, and the sign-in sync, which is not configured.
  const steps = listed(page, 'install-steps');
  await expect(steps.locator('[data-count-badge="quiet"]')).toHaveText('33 install steps to do');
  await expect(steps.locator('[data-count-badge="quiet"] [aria-hidden]')).toHaveText('3');
  await expect(page.locator('[data-count-badge="alert"]')).toHaveCount(0);
  // The gear keeps its plain name and has no dot.
  await expect(page.locator('[data-nav="settings"]')).toHaveAttribute('aria-label', 'Settings');
  await expect(page.locator('[data-nav-attention]')).toHaveCount(0);
  await openSettings(page, 'connections');
  await expect(page.locator('#cloudflare-access-sync .badge').first()).toHaveText('To do');
  await expect(page.locator('#cloudflare-access-sync .badge').first()).toHaveClass(/badge--neutral/);
  await expect(page.locator('[data-needs-attention]')).toHaveCount(0);
  // Undone install steps are grey, not red.
  await openSettings(page, 'install-steps');
  await expect(page.locator('#step-owner .badge')).toHaveClass(/badge--neutral/);
});

test('what needs attention shows on the nav item, the header, each section and a list linking to it', async ({ page }) => {
  const soon = new Date(Date.now() + 10 * 86400_000).toISOString();
  await mockAdvanced(page, 'owner', {
    overrides: {
      '/api/setup/status': {
        integrations: INTEGRATIONS.map((i) => (i.key === 'drive' ? { ...i, state: 'error', detail: 'Google Drive access expired or was revoked. Reconnect it in Settings > Google accounts.' } : i)),
        steps: STEPS.map((s) =>
          s.key === 'backups' ? { ...s, state: 'todo', detail: 'No backup has succeeded yet.' } : s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused after repeated failures.' } : s),
      },
      '/api/admin/access-sync': { ...ACCESS_SYNC, configured: true, started: true, paused: true, groupId: 'g1', groupName: 'Sign-in',
        token: { status: 'active', expiresOn: soon, expiringSoon: true, error: null } },
    },
  });
  await page.goto('/members');
  // The gear: a red dot, read as words. On a phone it is in the menu sheet.
  const nav = page.locator('[data-nav="settings"]');
  if (await page.locator('[data-nav-toggle]').isVisible()) await page.locator('[data-nav-toggle]').click();
  await expect(nav.locator('[data-nav-attention="4"]')).toBeVisible();
  await expect(nav).toHaveAccessibleName('Settings, 4 need attention');
  await nav.click();
  await expect(settingsDialog(page)).toBeVisible();
  // Each panel: its own red count, and the grey install count apart from it.
  for (const [id, n] of [['backups', 1], ['google-accounts', 1], ['sign-in-list', 2]] as const) {
    await expect(listed(page, id).locator('[data-count-badge="alert"]')).toHaveText(`${n}${n} ${n === 1 ? 'needs' : 'need'} attention`);
  }
  await expect(settingsDialog(page).locator('.st-list [data-count-badge="alert"]')).toHaveCount(3);
  await expect(listed(page, 'install-steps').locator('[data-count-badge="quiet"]')).toHaveText('22 install steps to do');
  await openSettings(page, 'connections');
  // The region is still named by its title alone.
  await expect(page.getByRole('region', { name: 'Connections', exact: true })).toBeVisible();
  const list = page.locator('[data-needs-attention]');
  await expect(list.getByRole('heading', { name: /Needs attention/ })).toBeVisible();
  await expect(list.locator('li')).toHaveCount(4);
  await expect(list.locator('[data-attention-item="access-sync"]')).toContainText('Paused');
  await expect(list.locator('[data-attention-item="access-sync-token"]')).toContainText('Expires');
  // Each item goes to its own place, where a broken thing is red and says so in words.
  await list.getByRole('link', { name: 'Access sign-in sync' }).click();
  await expect(settingsPanel(page, 'sign-in-list').locator('[data-access-sync-summary]')).toHaveText('Paused');
  await openSettings(page, 'connections');
  await list.getByRole('link', { name: 'Backups' }).click();
  await expect(settingsPanel(page, 'backups').locator('[data-last-backup] .badge')).toHaveClass(/badge--negative/);
  await openSettings(page, 'connections');
  await list.getByRole('link', { name: 'Google Drive' }).click();
  await expect(page.locator('h3#drive')).toBeInViewport();
  await expect(settingsPanel(page, 'google-accounts').locator('.sh .badge').first()).toHaveText('Needs attention');
  await openSettings(page, 'install-steps');
  await expect(page.locator('#step-backups .badge')).toHaveClass(/badge--negative/);
  await expect(page.locator('#step-backups')).toContainText('D1 backups');
});

/** A configured sync, started, with what is passed in on top. */
const syncOn = (over: Record<string, unknown> = {}) => ({ ...ACCESS_SYNC, configured: true, started: true, groupId: 'g1', groupName: 'Officers (dashboard)', canManage: true, ...over });
const heldPlan = { adds: [], removes: [{ email: 'a@example.org', source: 'account' }], kept: [], missing: [], byHand: [], unrecorded: [], holds: [], drift: false, preview: false, rulesBefore: 4, rulesAfter: 3, nonEmailRules: 0, groupFingerprint: 'g'.repeat(64), fingerprint: 'f'.repeat(32) };

test('the whole Cloudflare access panel is in Sign-in list, with headings in order', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: {
    '/api/admin/access-sync': syncOn({ held: { plan: heldPlan, holds: [], fingerprint: heldPlan.fingerprint, approvable: true, heldAt: '2026-12-01T00:00:00.000Z' }, plan: heldPlan }),
  } });
  await page.goto('/settings#sign-in-list');
  const region = settingsPanel(page, 'sign-in-list');
  await expect(region.locator('h2')).toHaveText('Sign-in list');
  const panel = region.locator('[data-access-sync]');
  // What waits on someone is in view without opening anything.
  await expect(panel.getByRole('heading', { name: 'Held for review', level: 3 })).toBeVisible();
  await expect(panel.locator('[data-access-held-removes] h4')).toContainText('Remove');
  await expect(panel.locator('[data-access-approve]')).toBeVisible();
  await expect(panel.locator('[data-access-pause]')).toBeVisible();
  // No heading skips a level.
  const levels = await region.evaluate((el) =>
    [...el.querySelectorAll('h2, h3, h4, h5, h6')].filter((h) => h.closest('dialog') === el.closest('dialog')).map((h) => Number(h.tagName[1])));
  for (let i = 1; i < levels.length; i++) expect(levels[i]! - levels[i - 1]!, `heading ${i}: ${levels.join(',')}`).toBeLessThanOrEqual(1);
  // The held changes count as red in the list and in Connections.
  await toList(page);
  await expect(red(page, 'sign-in-list')).toHaveText('1');
  await openSettings(page, 'connections');
  await expect(page.locator('[data-attention-item="access-sync"]')).toContainText('Waiting for approval');
});

test('an approval in the panel reloads the sync and the install status, so the counts follow', async ({ page }) => {
  let approved = false;
  const requests = await mockAdvanced(page, 'owner');
  await page.route('**/api/admin/access-sync', (r) => r.fulfill({ json: approved ? syncOn() : syncOn({ held: { plan: heldPlan, holds: [], fingerprint: heldPlan.fingerprint, approvable: true, heldAt: null }, plan: heldPlan }) }));
  await page.route('**/api/admin/access-sync/approve', (r) => { approved = true; return r.fulfill({ json: { ok: true } }); });
  await page.goto('/settings#sign-in-list');
  await expect(listed(page, 'sign-in-list').locator('[data-count-badge="alert"]')).toHaveCount(1);
  const statusReads = () => requests.filter((p) => p === '/api/setup/status').length;
  const before = statusReads();
  await page.locator('[data-access-approve]').click();
  await expect(settingsDialog(page).locator('[data-count-badge="alert"]')).toHaveCount(0);
  await expect.poll(statusReads).toBeGreaterThan(before);
  await expect(page.locator('[data-nav-attention]')).toHaveCount(0);
  await openSettings(page, 'connections');
  await expect(page.locator('#discord-connectors')).toBeVisible();
  await expect(page.locator('[data-needs-attention]')).toHaveCount(0);
});

test('Approve sign-in changes without Manage connections still reaches the panel, and its red count', async ({ page }) => {
  const requests = await mockAdvanced(page, 'manager', { overrides: {
    '/api/me': {
      user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: false, avatarUrl: null, discordId: '100000000000000001', title: null },
      permissions: ['approve_sign_in_changes'], onboarding: null, orgSetupRequired: false, dobbyUrl: null,
    },
    '/api/admin/access-sync': syncOn({ paused: true, pausedReason: 'owner' }),
  } });
  await page.goto('/settings');
  await expect(listed(page, 'sign-in-list').locator('[data-count-badge="alert"]')).toHaveText('11 needs attention');
  for (const id of ['connections', 'google-accounts', 'backups', 'install-steps']) await expect(listed(page, id)).toHaveCount(0);
  // The old addresses of the Cloudflare section lead them to it too.
  for (const address of ['/settings?x=1#sign-in-list', '/settings?x=2#advanced', '/settings?x=3#cloudflare-access-sync']) {
    await page.goto(address);
    await expect(settingsPanel(page, 'sign-in-list').locator('[data-access-sync] [data-access-resume]')).toBeVisible();
    await expect(page.locator('[data-access-sync-summary]')).toHaveText('Paused');
    await expect(page.locator('[data-settings-missing]')).toHaveCount(0);
  }
  expect(requests).not.toContain('/api/setup/status');
  expect(requests).not.toContain('/api/settings/backups');
});

test('a hand edit of the group is a red item for Approve sign-in changes alone, without the install status', async ({ page }) => {
  const requests = await mockAdvanced(page, 'manager', { overrides: {
    '/api/me': {
      user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: false, avatarUrl: null, discordId: '100000000000000001', title: null },
      permissions: ['approve_sign_in_changes'], onboarding: null, orgSetupRequired: false, dobbyUrl: null,
    },
    '/api/admin/access-sync': syncOn({ drift: true }),
  } });
  await page.goto('/settings');
  await expect(listed(page, 'sign-in-list').locator('[data-count-badge="alert"]')).toHaveText('11 needs attention');
  expect(requests).not.toContain('/api/setup/status');
});

/** An Officers page with no officers: enough for the page to render its directory. */
const OFFICERS = { '/api/officers': { officers: [], subteams: [], canManage: true }, '/api/invites': { invites: [], dmConfigured: false, accessSync: true }, '/api/contacts': { items: [] } };

test('Officers keeps no sync panel: one red line links to Sign-in list when the sync needs someone, and nothing otherwise', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: {
    ...OFFICERS,
    '/api/admin/access-sync': syncOn({ failing: true, failingSince: '2026-12-01T10:00:00.000Z', token: { status: 'active', expiresOn: '2026-12-20T00:00:00.000Z', expiringSoon: true, error: null } }),
  } });
  await page.goto('/officers');
  const line = page.locator('[data-access-sync-attention]');
  await expect(line).toHaveCount(1);
  await expect(line).toContainText('The Cloudflare access sync needs attention');
  await expect(line).toContainText('failing since');
  await expect(line).toContainText('token expires within 30 days');
  await expect(line).toHaveClass(/notice--negative/);
  await expect(line.getByRole('link', { name: 'Review it in Settings › Sign-in list' })).toHaveAttribute('href', '/settings#sign-in-list');
  await expect(page.locator('[data-access-sync], [data-access-sync-banner]')).toHaveCount(0);

  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await mockAdvanced(page, 'owner', { overrides: { ...OFFICERS, '/api/admin/access-sync': syncOn() } });
  await page.goto('/officers?healthy=1');
  await expect(page.locator('[data-officers]')).toBeVisible();
  await expect(page.locator('[data-access-sync-attention], [data-access-sync]')).toHaveCount(0);
});

/** The sync's state, the way the server would report it in the install step too. */
const SYNC_STATES = [
  { name: 'paused', sync: { paused: true, pausedReason: 'owner' }, step: 'todo', word: 'Paused', tone: 'negative' },
  { name: 'waiting for approval', sync: { started: false }, step: 'todo', word: 'Waiting for approval', tone: 'negative' },
  { name: 'failing', sync: { failing: true, failingSince: '2026-12-01T10:00:00.000Z', failures: 3 }, step: 'todo', word: 'Failing', tone: 'negative' },
  { name: 'token expiring', sync: { token: { status: 'active', expiresOn: '2026-12-20T00:00:00.000Z', expiringSoon: true, error: null } }, step: 'todo', word: 'Token expiring', tone: 'negative' },
  { name: 'on', sync: {}, step: 'done', word: 'On', tone: 'positive' },
] as const;

test('the Access sign-in sync row, its install step and the panel agree in every state of the sync', async ({ page }) => {
  for (const state of SYNC_STATES) {
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS.map((s) => (s.key === 'access-sync' ? { ...s, state: state.step, detail: 'From the server.' } : s)) },
      '/api/admin/access-sync': syncOn(state.sync),
    } });
    await page.goto('about:blank');
    await page.goto('/settings#cloudflare-access-sync');
    const agrees = async (status: ReturnType<Page['locator']>) => {
      await expect(status, state.name).toHaveText(state.word);
      await expect(status, state.name).toHaveClass(new RegExp(`badge--${state.tone}`));
    };
    const row = page.locator('#cloudflare-access-sync .badge').first();
    await agrees(row);
    // Red in the row exactly when the attention list names the sync.
    const items = page.locator('[data-attention-item="access-sync"], [data-attention-item="access-sync-token"]');
    await expect(items, state.name).toHaveCount(state.tone === 'negative' ? 1 : 0);
    if (state.tone === 'negative') await expect(row, state.name).toHaveAttribute('data-connector-status', 'attention');
    else await expect(row, state.name).not.toHaveAttribute('data-connector-status');
    await openSettings(page, 'install-steps');
    await expect(page.locator('#step-access-sync')).toContainText('Access sign-in sync');
    await agrees(page.locator('#step-access-sync .badge').first());
    await openSettings(page, 'sign-in-list');
    await agrees(page.locator('[data-access-sync-summary]'));
  }
});

test('without the sync’s own status (Manage connections only), the row follows the install step and never says To do while it runs or waits', async ({ page }) => {
  await mockAdvanced(page, 'manager', { overrides: {
    '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS.map((s) => (s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused.' } : s)) },
  } });
  await page.goto('/settings#cloudflare-access-sync');
  await expect(page.locator('#cloudflare-access-sync .badge').first()).toHaveText('Needs attention');
  await expect(page.locator('#cloudflare-access-sync .badge').first()).toHaveClass(/badge--negative/);
  await expect(page.locator('[data-attention-item="access-sync"]')).toHaveCount(1);
});

test('every red row status has its item in the attention list, and every item has a red row', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: {
    '/api/setup/status': {
      integrations: INTEGRATIONS.map((i) => (i.key === 'drive' || i.key === 'cloudflare' ? { ...i, state: 'error' } : i)),
      steps: STEPS.map((s) => (s.key === 'backups' ? { ...s, state: 'todo' } : s.key === 'access-sync' ? { ...s, state: 'todo' } : s)),
    },
    '/api/admin/access-sync': syncOn({ paused: true, pausedReason: 'owner' }),
  } });
  await page.goto('/settings#connections');
  await expect(page.locator('[data-needs-attention] li')).toHaveCount(4);
  await expect(page.locator('[data-attention-item]')).toHaveCount(4);
  // Cloudflare and the sync are rows here; Drive and the backups are in their own panels.
  await expect(page.locator('[data-connector-group] .badge--negative')).toHaveCount(2);
  await openSettings(page, 'google-accounts');
  await expect(page.locator('[data-google-accounts] .badge--negative')).toHaveCount(1);
  await openSettings(page, 'backups');
  await expect(page.locator('[data-backups] .badge--negative')).toHaveCount(1);
  await openSettings(page, 'install-steps');
  await expect(page.locator('#step-backups .badge').first()).toHaveText('Needs attention');
  await expect(page.locator('#step-backups .badge').first()).toHaveClass(/badge--negative/);
});
