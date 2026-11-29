import { expect, test, type Page, type Route } from '@playwright/test';
import { AccessSyncStatus, type AccessSyncPlan } from '../src/lib/contracts';
import { devLogin, openDialog, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';

/**
 * The Cloudflare access sync on the Officers page. The dev stack runs without the sync's
 * settings, so the first test checks the real "off" state; the others replace the sync's
 * own responses (status, approve, restore) with fixtures that are validated against the
 * contract, and leave every other call to the real server. The worker itself, and every
 * guard, is tested in Go against a fake Cloudflare.
 */

const emptyPlan = (over: Partial<AccessSyncPlan> = {}): AccessSyncPlan => ({
  adds: [], removes: [], kept: [], missing: [], byHand: [], unrecorded: [], holds: [],
  drift: false, preview: false, rulesBefore: 4, rulesAfter: 4, groupFingerprint: 'g'.repeat(64), fingerprint: 'f'.repeat(32), ...over,
});

const previewPlan = emptyPlan({
  preview: true,
  rulesBefore: 1,
  rulesAfter: 4,
  fingerprint: 'a1b2c3d4e5f60718293a4b5c6d7e8f90',
  adds: [
    { email: 'priya.access@example.org', name: 'Priya Shah', source: 'account' },
    { email: 'sam.lee+club@example.org', name: 'Sam Lee', source: 'invite', inviteId: 'inv-1', invitedBy: 'Jordan Lee', aliasOf: ['samlee@example.org'] },
    { email: 'samlee@example.org', name: 'Sam Lee (old)', source: 'expired_invite', aliasOf: ['sam.lee+club@example.org'] },
  ],
  byHand: ['owner@example.org'],
  unrecorded: ['stranger@example.org'],
  holds: [{ guard: 'G7', scope: 'all', approvable: true, reason: 'The sync hasn’t been started for this group yet. Review who it would add, then press Start syncing.' }],
});

const base = (over: Partial<AccessSyncStatus>): AccessSyncStatus =>
  AccessSyncStatus.parse({
    configured: true, groupId: '3f2c1a9e-0000-4000-8000-00000000abcd', groupName: 'Officers (dashboard)', started: true,
    paused: false, pausedReason: null, lastSuccessAt: '2026-11-28T18:00:00.000Z', lastError: null, failures: 0, failingSince: null,
    failing: false, drift: false, plan: emptyPlan(), plannedAt: '2026-11-28T18:00:00.000Z', held: null, revocations: [],
    revokeRefusedAt: null, token: { status: 'active', expiresOn: '2027-11-01T00:00:00Z', expiringSoon: false, error: null },
    noAccessEmail: 2, inviteGrants: [], canManage: false, ...over,
  });

const preview = (canManage: boolean) =>
  base({ started: false, plan: previewPlan, held: { plan: previewPlan, holds: previewPlan.holds, fingerprint: previewPlan.fingerprint, approvable: true, heldAt: '2026-11-28T18:00:00.000Z' }, canManage });

/** Passes a request to the real server and edits its JSON. A request the page dropped
 *  (a reload superseded it) is let go quietly: that's not what these tests check. */
async function patchJson(r: Route, edit: (json: any) => unknown) {
  try {
    const res = await r.fetch();
    await r.fulfill({ response: res, json: edit(await res.json()) });
  } catch (e) {
    if (!/disposed|closed|Target page|Test ended/i.test(String(e))) throw e;
  }
}

/** Serves the sync's endpoints from `state()`, records what the page sent, and marks officers. */
async function mockSync(page: Page, state: () => AccessSyncStatus, marks: Record<string, { email: string; state: string; detail?: string }> = {}) {
  const sent: { path: string; body: unknown }[] = [];
  await page.route('**/api/admin/access-sync', (r) => r.fulfill({ json: state() }));
  await page.route('**/api/admin/access-sync/*', async (r: Route) => {
    sent.push({ path: new URL(r.request().url()).pathname, body: r.request().postDataJSON() });
    await r.fulfill({ json: { ok: true } });
  });
  await page.route('**/api/officers', (r) =>
    patchJson(r, (json) => {
      for (const o of json.officers) {
        const m = marks[o.id];
        o.access = m ? { email: m.email, state: m.state, ...(m.detail ? { detail: m.detail } : {}) } : { email: o.accessEmail ?? null, state: o.accessEmail ? 'has_access' : 'no_email' };
        if (m) o.accessEmail = m.email;
      }
      return json;
    }),
  );
  await page.route('**/api/invites', (r) => (r.request().method() === 'GET' ? patchJson(r, (json) => ({ ...json, accessSync: true })) : r.continue()));
  return sent;
}

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('with the sync not configured, directors see it off and nothing claims to change Cloudflare', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'director');
  const status = page.waitForResponse((r) => r.url().endsWith('/api/admin/access-sync'));
  await page.goto('/officers');
  const body = AccessSyncStatus.parse(await (await status).json());
  expect(body.configured).toBe(false);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await expect(panel.locator('[data-access-sync-summary]')).toHaveText('Off');
  await expect(page.locator('[data-access-sync-banner]')).toHaveCount(0);
  await panel.locator('summary').click();
  await expect(panel).toContainText('isn’t configured on this server');
  await expect(page.locator('[data-access-state]')).toHaveCount(0);
  expect(errors).toEqual([]);

  await page.context().clearCookies();
  await devLogin(page, 'officer');
  const calls: string[] = [];
  page.on('request', (r) => calls.push(new URL(r.url()).pathname));
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-access-sync]')).toHaveCount(0);
  expect(calls).not.toContain('/api/admin/access-sync');
});

test('an owner reviews the switch-on preview, sees invite grants and aliases, and starts syncing', async ({ page }) => {
  const errors = watchErrors(page);
  let current = preview(true);
  const sent = await mockSync(page, () => current);
  await devLogin(page, 'leadership'); // the buttons follow canManage in the (mocked) status; owner dev sign-in needs no DEV_AUTH_KEY
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-access-sync-banner]')).toContainText('ready to start');
  const panel = page.locator('[data-access-sync]');
  await expect(panel).toHaveAttribute('open', '');
  await expect(panel.locator('[data-access-hold="G7"]')).toBeVisible();
  const invite = panel.locator('[data-access-item="sam.lee+club@example.org"]');
  await expect(invite.locator('[data-access-source="invite"]')).toHaveText('Invite from Jordan Lee');
  await expect(invite.locator('[data-access-alias]')).toHaveText('Alias of samlee@example.org');
  await expect(panel.locator('[data-access-item="samlee@example.org"] [data-access-source="expired_invite"]')).toBeVisible();
  await expect(panel.locator('[data-access-by-hand]')).toContainText('owner@example.org');
  await expect(panel.locator('[data-access-unrecorded]')).toContainText('stranger@example.org');
  await expect(panel.locator('[data-access-officers-note]')).toContainText('never reads or changes that group');

  current = base({ canManage: true });
  await panel.locator('[data-access-approve]').click();
  await expect(panel.locator('[data-access-sync-summary]')).toHaveText('On');
  expect(sent).toEqual([{ path: '/api/admin/access-sync/approve', body: { fingerprint: previewPlan.fingerprint } }]);
  await expect(page.locator('[data-access-sync-banner]')).toHaveCount(0);

  // Pause and resume are owner actions too.
  await panel.locator('summary').click();
  current = base({ canManage: true, paused: true, pausedReason: 'owner' });
  await panel.locator('[data-access-pause]').click();
  await expect(page.locator('[data-access-sync-banner]')).toContainText('paused');
  expect(sent.at(-1)?.path).toBe('/api/admin/access-sync/pause');
  current = base({ canManage: true });
  await panel.locator('[data-access-resume]').click();
  await expect(page.locator('[data-access-sync-banner]')).toHaveCount(0);
  expect(sent.at(-1)?.path).toBe('/api/admin/access-sync/resume');
  expect(errors).toEqual([]);
});

test('a director sees held changes and warnings but can’t approve or pause', async ({ page }) => {
  const held = emptyPlan({
    removes: [
      { email: 'a@example.org', source: 'account' },
      { email: 'b@example.org', source: 'account' },
    ],
    holds: [{ guard: 'G3', scope: 'all', approvable: true, reason: 'This pass would add 0 and remove 2 emails, more than the sync makes on its own.' }],
  });
  await mockSync(page, () =>
    base({ plan: held, held: { plan: held, holds: held.holds, fingerprint: held.fingerprint, approvable: true, heldAt: '2026-11-28T18:00:00.000Z' }, failing: true, failingSince: '2026-11-28T17:00:00.000Z', failures: 4, lastError: 'Cloudflare Access group read: HTTP 503', revokeRefusedAt: '2026-11-28T17:30:00.000Z' }),
  );
  await devLogin(page, 'director');
  await page.goto('/officers');
  await settle(page);
  const banner = page.locator('[data-access-sync-banner]');
  await expect(banner).toContainText('held for an owner');
  await expect(banner).toContainText('failing since');
  await expect(banner).toContainText('can’t revoke sessions');
  const panel = page.locator('[data-access-sync]');
  await expect(panel.locator('[data-access-held-removes]')).toContainText('a@example.org');
  await expect(panel).toContainText('Only an owner can approve held changes.');
  await expect(panel.locator('[data-access-approve], [data-access-pause], [data-access-resume]')).toHaveCount(0);
  await expect(panel.locator('[data-access-revoke-warning]')).toBeVisible();
});

test('while the sync is on: state chips, Restore access, and an invite needs the email', async ({ page }) => {
  const errors = watchErrors(page);
  const sent = await mockSync(page, () => base({}), {
    'user-priya': { email: 'priya.access@example.org', state: 'removed_by_hand', detail: 'Someone removed this email from the dashboard’s Access group in Cloudflare.' },
    'user-ava': { email: 'ava.access@example.org', state: 'held' },
  });
  await devLogin(page, 'director');
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-officer="user-ava"] [data-access-state="held"]')).toHaveText('Held for owner review');
  await expect(page.locator('[data-officer="user-priya"] [data-access-state="removed_by_hand"]')).toBeVisible();

  await page.goto('/officers?person=user-priya');
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2 })).toBeVisible();
  await d.getByRole('tab', { name: 'Manage', exact: true }).click();
  const section = d.locator('[data-access-drawer-state="removed_by_hand"]');
  await expect(section).toContainText('Removed in Cloudflare by hand');
  await expect(d.locator('#pd-access-hint')).toContainText('The dashboard adds this address');
  await expect(d.locator('#pd-access-hint')).not.toContainText('isn’t switched on yet');
  await section.locator('[data-access-restore]').click();
  // Someone removed it on purpose: the director confirms first (review F-4).
  const ask = page.getByRole('dialog').filter({ hasText: 'on purpose' });
  await expect(ask).toContainText('priya.access@example.org');
  expect(sent).toEqual([]);
  await ask.locator('[data-confirm-go]').click();
  await expect(d.locator('[data-access-email]').getByRole('status')).toContainText('Restoring');
  expect(sent).toEqual([{ path: '/api/admin/access-sync/restore', body: { accessEmail: 'priya.access@example.org' } }]);
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const inv = openDialog(page);
  await expect(inv.locator('label[for="inv-access"]')).toContainText('(required)');
  await expect(inv.locator('#inv-access-hint')).toContainText('The dashboard adds this address');
  await inv.getByLabel('Name').fill('Needs Email');
  await inv.getByLabel('Discord ID').fill('900000000000000123');
  await inv.locator('[data-send-invite]').click();
  await expect(inv.locator('#inv-accessEmail-error')).toContainText('Required while the Cloudflare access sync is on');
  expect(errors).toEqual([]);
});

test('after switch-on, emails the dashboard can’t remove stay visible, and invite grants show their age', async ({ page }) => {
  const errors = watchErrors(page);
  const plan = emptyPlan({ unrecorded: ['marcus@example.org', 'stranger@example.org'], byHand: ['riley.old@example.org'] });
  await mockSync(page, () =>
    base({
      plan,
      inviteGrants: [{ email: 'sam@example.org', name: 'Sam Lee', inviteId: 'inv-1', invitedBy: 'Jordan Lee', firstSentAt: '2026-11-01T18:00:00.000Z', expiresAt: '2026-12-05T18:00:00.000Z', reissues: 3, longLived: true }],
    }),
    { 'user-marcus': { email: 'marcus@example.org', state: 'unmanaged_in_group', detail: 'Still in the dashboard’s Cloudflare Access group.' } },
  );
  await devLogin(page, 'director');
  await page.goto('/officers');
  await settle(page);
  // The turned-off person never reads "No access" while their email is still in the group (review F-1).
  await expect(page.locator('[data-officer="user-marcus"] [data-access-state="unmanaged_in_group"]')).toHaveText('Still in Cloudflare: remove by hand');
  const panel = page.locator('[data-access-sync]');
  await panel.locator('summary').click();
  const unmanaged = panel.locator('[data-access-unmanaged]');
  await expect(unmanaged).toContainText('marcus@example.org');
  await expect(unmanaged).toContainText('the dashboard doesn’t manage these. Remove them by hand.');
  await expect(panel.locator('[data-access-unmanaged-wanted]')).toContainText('not recorded by the dashboard (for example after a restore)');
  const grant = panel.locator('[data-access-grant="sam@example.org"]');
  await expect(grant).toContainText('reissued 3 times');
  await expect(grant.locator('[data-access-long-lived]')).toBeVisible();
  expect(errors).toEqual([]);
});

for (const theme of THEMES) {
  test(`the Cloudflare access panel fits and reads clearly (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    await mockSync(page, () => preview(true));
    await devLogin(page, 'leadership'); // the buttons follow canManage in the (mocked) status; owner dev sign-in needs no DEV_AUTH_KEY
    await page.goto('/officers');
    await settle(page);
    await expect(page.locator('[data-access-held]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    if (process.env.SHOTS) await page.screenshot({ path: `test-results/shots/access-sync/panel-${info.project.name}-${theme}.png`, fullPage: true });
  });
}
