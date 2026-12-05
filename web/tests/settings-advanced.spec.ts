import { expect, test, type Page } from '@playwright/test';
import { ACCESS_SYNC, INTEGRATIONS, mockAdvanced, STEPS } from './advanced-fixtures';

/**
 * Settings › Advanced in five sections (Backup schedule, Discord, Google and Cloudflare
 * connectors, Install steps), each connector section and Install steps with one table:
 * Connection, Source, Status, Managed, Action. What needs attention is counted once and shown
 * on the Settings nav item, the Advanced header, each section heading and a list at the top.
 * The API is answered in the page (advanced-fixtures.ts).
 */
const SECTIONS = ['Backup schedule', 'Discord connectors', 'Google connectors', 'Cloudflare connectors', 'Install steps'];
const group = (page: Page, id: string) => page.locator(`[data-advanced-group="${id}"]`);
const columns = ['Connection', 'Source', 'Status', 'Managed', 'Action'];

test('Advanced has the five sections in order, as h3s that stand out', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#advanced');
  await expect(page.locator('#install-steps')).toBeVisible();
  const headings = page.locator('#advanced-panel .advanced-group-title');
  await expect(headings).toHaveCount(5);
  for (const [i, name] of SECTIONS.entries()) {
    await expect(headings.nth(i)).toHaveText(new RegExp(`^${name}`));
    await expect(page.getByRole('region', { name, exact: true })).toBeVisible();
  }
  // Bigger and bolder than the text of the rows under it.
  const size = (selector: string) => page.locator(selector).first().evaluate((el) => parseFloat(getComputedStyle(el).fontSize));
  expect(await size('#discord-connectors')).toBeGreaterThan(await size('[data-connector-table="discord"] .cell-title'));
  expect(await page.locator('#discord-connectors').evaluate((el) => Number(getComputedStyle(el).fontWeight))).toBeGreaterThanOrEqual(600);
  // The old part names are gone.
  for (const name of ['Connections', 'Managed on the server']) await expect(page.getByRole('heading', { name, exact: true })).toHaveCount(0);
});

test('each connector section and Install steps has the five-column table with its own rows', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-connection]')).toHaveCount(4);
  const rows: Record<string, string[]> = {
    'discord-connectors': ['Discord bot', 'Discord notifications', 'Discord login', 'Bootstrap owner'],
    'google-connectors': ['Google OAuth client', 'Google service account', 'Google Drive', 'Org Google Calendar', 'Token sealing key'],
    'cloudflare-connectors': ['Cloudflare API token', 'D1 backups', 'Access sign-in sync', 'Access verification', 'Service tokens'],
  };
  for (const [id, names] of Object.entries(rows)) {
    const table = group(page, id).locator('table').first();
    await expect(table.locator('thead th')).toHaveText(columns);
    await expect(table.getByRole('rowheader')).toHaveCount(names.length);
    for (const [i, name] of names.entries()) await expect(table.getByRole('rowheader').nth(i)).toContainText(name);
  }
  const steps = page.locator('[data-install-steps]');
  await expect(steps.locator('thead th')).toHaveText(['Step', 'Source', 'Status', 'Managed', 'Action']);
  await expect(steps.locator('tbody tr')).toHaveCount(STEPS.length);
  // SMTP, which no connector section claims, is a server setting under Install steps.
  await expect(group(page, 'install-steps').locator('[data-managed="smtp"]')).toContainText('SMTP_HOST');
  // Every server row is still marked as before, and nothing appears twice.
  await expect(page.locator('[data-managed]')).toHaveCount(6);
  for (const id of ['discord-login', 'smtp', 'cloudflare', 'd1-backups', 'bootstrap-owner', 'sealing-key', 'step-access-sync', 'cloudflare-access-sync']) {
    await expect(page.locator(`[id="${id}"]`)).toHaveCount(1);
  }
});

test('Managed says in the dashboard or on the server, naming the setting, and only dashboard rows have an action', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#advanced');
  const bot = page.locator('[data-connection="discord-bot"]');
  await expect(bot.locator('[data-managed-where]')).toHaveText('In the dashboard');
  await expect(bot.locator('td[data-label="Action"] [data-connection-replace]')).toBeVisible();
  await expect(bot.locator('[data-connection-source]')).toHaveText('Server file');
  const login = page.locator('[data-connector="discord-login"]');
  await expect(login.locator('[data-managed-where]')).toHaveText('On the server');
  await expect(login.locator('[data-server-setting]')).toContainText('DISCORD_CLIENT_ID');
  await expect(login.locator('.cmd')).toHaveText('scripts/setup discord --yes');
  await expect(login.locator('td[data-label="Action"] :is(button, a)')).toHaveCount(0);
  await expect(page.locator('[data-connector="access-verification"] [data-server-setting]')).toContainText('CLOUDFLARE_ACCESS_MODE');
  await expect(page.locator('[data-connector="access-verification"] [role=status]')).toHaveText('Not known here');
  // Drive and the organization calendar link to their controls under the table.
  await page.locator('[data-connector="drive"] [data-connector-control]').click();
  await expect(page).toHaveURL(/#drive$/);
  await expect(page.locator('h4#drive')).toBeInViewport();
  // Replace still opens its form under the row, spanning the whole table.
  await bot.locator('[data-connection-replace]').click();
  await expect(bot.locator('[data-connection-form]')).toBeVisible();
  await expect(bot.locator('td.dt-panel')).toHaveAttribute('colspan', '5');
  await expect(bot.locator('[data-connection-form] h4')).toHaveText('Replace: Bot token');
});

test('the sign-in list sits inside Cloudflare connectors for someone who approves sign-in changes', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings#sign-in-list');
  const list = group(page, 'cloudflare-connectors').locator('[data-sign-in-list]');
  await expect(list).toHaveAttribute('data-sign-in-list', 'off');
  await expect(list).toBeInViewport();
  await page.locator('[data-connector="access-sync"] [data-connector-control]').click();
  await expect(page).toHaveURL(/#sign-in-list$/);
});

for (const [hash, target] of [
  ['connections', '#discord-connectors'], ['managed-on-server', '#discord-connectors'], ['discord-bot', '#connection-discord-bot'],
  ['discord-webhook', '#connection-discord-webhook'], ['smtp', '#smtp'], ['org-calendar', '#org-calendar'], ['drive', '#drive'],
  ['install-steps', '#install-steps'], ['backups', '#backups'], ['cloudflare', '#cloudflare'],
] as const) {
  test(`the old address #${hash} lands on ${target}`, async ({ page }) => {
    await mockAdvanced(page, 'owner');
    await page.goto(`/settings#${hash}`);
    await expect(page.locator('#advanced button')).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator(target)).toBeInViewport();
  });
}

test('the legacy /setup#connections address still lands in Discord connectors', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/setup#connections');
  await expect(page).toHaveURL(/\/settings\/?#discord-connectors$/);
  await expect(page.locator('#discord-connectors')).toBeInViewport();
});

test('an owner whose saved keys fail to load sees them as unavailable, with a retry', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/connections': undefined } });
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-connections="error"]')).toContainText('could not be loaded');
  await expect(page.locator('#connection-google-oauth [role=status]')).toHaveText('Unavailable');
  await expect(page.locator('#connection-discord-bot [role=status]')).toHaveText('Configured');
});

test('Refresh status reloads the sign-in sync too, so the counts follow what was done', async ({ page }) => {
  const requests = await mockAdvanced(page, 'owner');
  await page.goto('/settings#advanced');
  await expect(page.locator('#install-steps')).toBeVisible();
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
  await expect(page.locator('#advanced [data-count-badge="alert"] [aria-hidden]')).toHaveText('1');
});

test('a connection manager who is not an owner sees status only, and the Google keys as owner only', async ({ page }) => {
  const requests = await mockAdvanced(page, 'manager');
  await page.goto('/settings#advanced');
  await expect(page.locator('#install-steps')).toBeVisible();
  expect(requests).not.toContain('/api/settings/connections');
  expect(requests).not.toContain('/api/admin/access-sync');
  await expect(page.locator('[data-connection-replace]')).toHaveCount(0);
  await expect(page.locator('#connection-discord-bot [role=status]')).toHaveText('Configured');
  await expect(page.locator('#connection-google-oauth [role=status]')).toHaveText('Owner only');
  await expect(page.locator('[data-sign-in-list]')).toHaveCount(0);
});

test('an officer without Manage connections sees no Advanced sections and no attention count', async ({ page }) => {
  const requests = await mockAdvanced(page, 'officer');
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-replay-tour]')).toBeVisible();
  await expect(page.locator('.advanced-group')).toHaveCount(0);
  await expect(page.locator('[data-count-badge]')).toHaveCount(0);
  expect(requests).not.toContain('/api/setup/status');
});

test('on a 390 px phone the tables become records and nothing scrolls sideways', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-connection]')).toHaveCount(4);
  await expect(page.locator('#step-access-sync')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  // No empty "Action" line for a row managed on the server.
  await expect(page.locator('[data-connector="discord-login"] td[data-label="Action"]')).toBeHidden();
  await expect(page.locator('[data-connection="discord-bot"] td[data-label="Action"]')).toBeVisible();
});

test('with nothing broken there is no red badge anywhere, only the grey install-step count', async ({ page }) => {
  await mockAdvanced(page, 'owner');
  await page.goto('/settings');
  const header = page.locator('#advanced button');
  // Two steps to do, and the sign-in sync, which is not configured.
  await expect(header.locator('[data-count-badge="quiet"]')).toHaveText('33 install steps to do');
  await expect(header.locator('[data-count-badge="quiet"] [aria-hidden]')).toHaveText('3');
  await header.click();
  await expect(page.locator('#install-steps')).toBeVisible();
  await expect(page.locator('[data-count-badge="alert"]')).toHaveCount(0);
  await expect(page.locator('[data-needs-attention]')).toHaveCount(0);
  // The nav item keeps its plain name.
  await expect(page.locator('[data-nav="settings"]')).not.toHaveAttribute('aria-label', /.+/);
  await expect(page.locator('#install-steps [data-count-badge="quiet"]')).toContainText('3 steps to do');
  await expect(page.locator('#cloudflare-access-sync [role=status]')).toHaveText('To do');
  await expect(page.locator('#cloudflare-access-sync [role=status]')).toHaveClass(/badge--neutral/);
  // Undone install steps are grey, not red.
  await expect(page.locator('#step-owner .badge')).toHaveClass(/badge--neutral/);
});

test('what needs attention shows on the nav item, the header, each section and a list linking to it', async ({ page }) => {
  const soon = new Date(Date.now() + 10 * 86400_000).toISOString();
  await mockAdvanced(page, 'owner', {
    overrides: {
      '/api/setup/status': {
        integrations: INTEGRATIONS.map((i) => (i.key === 'drive' ? { ...i, state: 'error', detail: 'Google Drive access expired or was revoked. Reconnect below.' } : i)),
        steps: STEPS.map((s) =>
          s.key === 'backups' ? { ...s, state: 'todo', detail: 'No backup has succeeded yet.' } : s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused after repeated failures.' } : s),
      },
      '/api/admin/access-sync': { ...ACCESS_SYNC, configured: true, started: true, paused: true, groupId: 'g1', groupName: 'Sign-in',
        token: { status: 'active', expiresOn: soon, expiringSoon: true, error: null } },
    },
  });
  await page.goto('/settings');
  // The nav item: a red count, read as words. On a phone it is in the menu sheet.
  const nav = page.locator('[data-nav="settings"]');
  if (await page.locator('[data-nav-toggle]').isVisible()) await page.locator('[data-nav-toggle]').click();
  await expect(nav.locator('[data-count-badge="alert"] [aria-hidden]')).toHaveText('4');
  await expect(nav).toHaveAccessibleName('Settings, 4 need attention');
  if (await page.locator('[data-nav-close]').isVisible()) await page.locator('[data-nav-close]').click();
  // The Advanced header: red count, and the grey install count apart from it.
  const header = page.locator('#advanced button');
  await expect(header.locator('[data-count-badge="alert"]')).toHaveText('44 need attention');
  await expect(header.locator('[data-count-badge="quiet"]')).toHaveText('22 install steps to do');
  // The region is still named by its title alone.
  await expect(page.getByRole('region', { name: 'Advanced', exact: true })).toBeVisible();
  await header.click();
  const list = page.locator('[data-needs-attention]');
  await expect(list.getByRole('heading', { name: /Needs attention/ })).toBeVisible();
  await expect(list.locator('li')).toHaveCount(4);
  await expect(list.locator('[data-attention-item="access-sync"]')).toContainText('Paused');
  await expect(list.locator('[data-attention-item="access-sync-token"]')).toContainText('Expires');
  for (const [id, n] of [['backups', 1], ['google-connectors', 1], ['cloudflare-connectors', 2]] as const) {
    await expect(group(page, id).locator('h3 [data-count-badge="alert"]')).toHaveText(`${n}${n} ${n === 1 ? 'needs' : 'need'} attention`);
  }
  await expect(group(page, 'discord-connectors').locator('[data-count-badge="alert"]')).toHaveCount(0);
  // A broken step is red; the drive row says so in words too.
  await expect(page.locator('#step-backups .badge')).toHaveClass(/badge--negative/);
  await expect(page.locator('[data-connector="drive"] [role=status]')).toHaveText('Needs attention');
  // Each item links to its row or control.
  await list.getByRole('link', { name: 'Access sign-in sync' }).click();
  await expect(page).toHaveURL(/#cloudflare-access-sync$/);
  await expect(page.locator('#cloudflare-access-sync')).toBeInViewport();
  await list.getByRole('link', { name: 'Google Drive' }).click();
  await expect(page.locator('h4#drive')).toBeInViewport();
});

/** A configured sync, started, with what is passed in on top. */
const syncOn = (over: Record<string, unknown> = {}) => ({ ...ACCESS_SYNC, configured: true, started: true, groupId: 'g1', groupName: 'Officers (dashboard)', canManage: true, ...over });
const heldPlan = { adds: [], removes: [{ email: 'a@example.org', source: 'account' }], kept: [], missing: [], byHand: [], unrecorded: [], holds: [], drift: false, preview: false, rulesBefore: 4, rulesAfter: 3, groupFingerprint: 'g'.repeat(64), fingerprint: 'f'.repeat(32) };

test('the whole Cloudflare access panel sits under the sign-in list in Cloudflare connectors, with headings in order', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: {
    '/api/admin/access-sync': syncOn({ held: { plan: heldPlan, holds: [], fingerprint: heldPlan.fingerprint, approvable: true, heldAt: '2026-12-01T00:00:00.000Z' }, plan: heldPlan }),
  } });
  await page.goto('/settings#sign-in-list');
  const cloudflare = group(page, 'cloudflare-connectors');
  await expect(cloudflare.locator('h4#sign-in-list')).toHaveText('Sign-in list');
  const panel = cloudflare.locator('[data-access-sync]');
  // Open because something waits on someone; its own headings sit one level below the sign-in list.
  await expect(panel).toHaveAttribute('open', '');
  await expect(panel.locator('h5')).toHaveText(['Held for review']);
  await expect(panel.locator('[data-access-held-removes] h6')).toContainText('Remove');
  await expect(panel.locator('[data-access-approve]')).toBeVisible();
  await expect(panel.locator('[data-access-pause]')).toBeVisible();
  // The held changes count as red in Cloudflare connectors and in the list.
  await expect(page.locator('[data-attention-item="access-sync"]')).toContainText('Waiting for approval');
  await expect(cloudflare.locator('h3 [data-count-badge="alert"] [aria-hidden]')).toHaveText('1');
  // No heading in Advanced skips a level.
  const levels = await page.locator('#advanced-panel').evaluate((el) =>
    [...el.querySelectorAll('h2, h3, h4, h5, h6')].filter((h) => !h.closest('dialog') && (h as HTMLElement).offsetParent !== null).map((h) => Number(h.tagName[1])));
  for (let i = 1; i < levels.length; i++) expect(levels[i]! - levels[i - 1]!, `heading ${i}: ${levels.join(',')}`).toBeLessThanOrEqual(1);
});

test('an approval in the panel reloads the sync and the install status, so the counts follow', async ({ page }) => {
  let approved = false;
  const requests = await mockAdvanced(page, 'owner');
  await page.route('**/api/admin/access-sync', (r) => r.fulfill({ json: approved ? syncOn() : syncOn({ held: { plan: heldPlan, holds: [], fingerprint: heldPlan.fingerprint, approvable: true, heldAt: null }, plan: heldPlan }) }));
  await page.route('**/api/admin/access-sync/approve', (r) => { approved = true; return r.fulfill({ json: { ok: true } }); });
  await page.goto('/settings#sign-in-list');
  await expect(page.locator('[data-attention-item="access-sync"]')).toBeVisible();
  const statusReads = () => requests.filter((p) => p === '/api/setup/status').length;
  const before = statusReads();
  await page.locator('[data-access-approve]').click();
  await expect(page.locator('[data-needs-attention]')).toHaveCount(0);
  await expect(page.locator('#advanced [data-count-badge="alert"]')).toHaveCount(0);
  await expect.poll(statusReads).toBeGreaterThan(before);
});

test('Approve sign-in changes without Manage connections still reaches the panel, and its red count', async ({ page }) => {
  const requests = await mockAdvanced(page, 'manager', { overrides: {
    '/api/me': {
      user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: false, avatarUrl: null, discordId: '100000000000000001', title: null },
      permissions: ['approve_sign_in_changes'], onboarding: null, orgSetupRequired: false,
    },
    '/api/admin/access-sync': syncOn({ paused: true, pausedReason: 'owner' }),
  } });
  await page.goto('/settings');
  await expect(page.locator('#advanced button [data-count-badge="alert"]')).toHaveText('11 needs attention');
  await page.goto('/settings?x=1#sign-in-list');
  const advanced = page.locator('#advanced-panel');
  await expect(advanced.locator('.advanced-group-title')).toHaveCount(1);
  await expect(group(page, 'cloudflare-connectors').locator('[data-access-sync] [data-access-resume]')).toBeVisible();
  await expect(page.locator('[data-attention-item="access-sync"]')).toContainText('Paused');
  await expect(page.locator('[data-advanced-needs-permission]')).toHaveCount(0);
  expect(requests).not.toContain('/api/setup/status');
  expect(requests).not.toContain('/api/settings/backups');
});

/** An Officers page with no officers: enough for the page to render its directory. */
const OFFICERS = { '/api/officers': { officers: [], subteams: [], canManage: true, canChangeRoles: true }, '/api/invites': { invites: [], dmConfigured: false, accessSync: true }, '/api/contacts': { items: [] } };

test('Officers keeps no sync panel: one red line links to Advanced when the sync needs someone, and nothing otherwise', async ({ page }) => {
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
  await expect(line.getByRole('link', { name: 'Review it in Settings › Advanced' })).toHaveAttribute('href', '/settings#sign-in-list');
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

for (const state of SYNC_STATES) {
  test(`the Access sign-in sync row, its install step and the panel agree when the sync is ${state.name}`, async ({ page }) => {
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS.map((s) => (s.key === 'access-sync' ? { ...s, state: state.step, detail: 'From the server.' } : s)) },
      '/api/admin/access-sync': syncOn(state.sync),
    } });
    await page.goto('/settings#cloudflare-access-sync');
    const row = page.locator('#cloudflare-access-sync [role=status]');
    const step = page.locator('#step-access-sync [role=status]');
    const panel = page.locator('[data-access-sync-summary]');
    for (const status of [row, step, panel]) {
      await expect(status).toHaveText(state.word);
      await expect(status).toHaveClass(new RegExp(`badge--${state.tone}`));
    }
    // Red in the row exactly when the attention list names the sync.
    const listed = page.locator('[data-attention-item="access-sync"], [data-attention-item="access-sync-token"]');
    await expect(listed).toHaveCount(state.tone === 'negative' ? 1 : 0);
    if (state.tone === 'negative') await expect(row).toHaveAttribute('data-connector-status', 'attention');
    else await expect(row).not.toHaveAttribute('data-connector-status');
  });
}

test('without the sync’s own status (Manage connections only), the row follows the install step and never says To do while it runs or waits', async ({ page }) => {
  await mockAdvanced(page, 'manager', { overrides: {
    '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS.map((s) => (s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused.' } : s)) },
  } });
  await page.goto('/settings#cloudflare-access-sync');
  await expect(page.locator('#cloudflare-access-sync [role=status]')).toHaveText('Needs attention');
  await expect(page.locator('#cloudflare-access-sync [role=status]')).toHaveClass(/badge--negative/);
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
  await page.goto('/settings#advanced');
  await expect(page.locator('[data-needs-attention] li')).toHaveCount(4);
  // Rows in the connector tables (the install steps repeat backups and the sync).
  const red = page.locator('[data-connector-table] [role=status].badge--negative');
  await expect(red).toHaveCount(3);
  await expect(page.locator('#step-backups [role=status]')).toHaveText('Needs attention');
  await expect(page.locator('#step-backups [role=status]')).toHaveClass(/badge--negative/);
});
