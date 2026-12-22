import { expect, test, type Page, type Route } from '@playwright/test';
import { AccessSyncStatus, AccessTakeOverPreview, AccessTakeOverRefusal, ApiError, InvitesResponse, type AccessSyncPlan, type AccessTakeOver } from '../src/lib/contracts';
import { devLogin, devSignIn, openDialog, overflow, ownerLoginAvailable, settle, THEMES, useTheme, watchErrors } from './helpers';
import { openSection, settingsDialog, settingsPanel } from './settings-helpers';
import { shotsDir } from './shots';

const shots = shotsDir('access-sync');

/**
 * The Cloudflare access sync. Its panel is Settings › Sign-in list,
 * beside the sign-in list (PANEL); the Officers page keeps each officer's chip and Restore, and
 * one red line linking to the panel when the sync needs someone. The dev stack runs without the sync's
 * settings, so the first test checks the real "off" state; the others replace the sync's
 * own responses (status, approve, restore) with fixtures that are validated against the
 * contract, and leave every other call to the real server. The worker itself, and every
 * guard, is tested in Go against a fake Cloudflare.
 */

const emptyPlan = (over: Partial<AccessSyncPlan> = {}): AccessSyncPlan => ({
  adds: [], removes: [], kept: [], missing: [], byHand: [], unrecorded: [], holds: [],
  drift: false, preview: false, rulesBefore: 4, rulesAfter: 4, groupFingerprint: 'g'.repeat(64), fingerprint: 'f'.repeat(32), nonEmailRules: 0, ...over,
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
    token: { status: 'active', expiresOn: '2027-11-01T00:00:00Z', expiringSoon: false, error: null },
    noAccessEmail: 2, inviteGrants: [], canManage: false, takeOver: null, ...over,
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

/** A refused take-over or release, as the server sends it: a published ApiError code, the reason in details. */
class Refusal {
  readonly body: unknown;
  constructor(readonly status: number, reason: string, message: string) {
    this.body = ApiError.parse({ error: { code: status === 400 ? 'bad_request' : 'conflict', message, details: AccessTakeOverRefusal.parse({ reason }) } });
  }
}

/** Serves the sync's endpoints from `state()`, records what the page sent, and marks officers.
 *  `replies` answers a sync action path with its own JSON instead of { ok: true }. */
async function mockSync(
  page: Page,
  state: () => AccessSyncStatus,
  marks: Record<string, { email: string; state: string; detail?: string }> = {},
  replies: Record<string, () => unknown> = {},
) {
  const sent: { path: string; body: unknown }[] = [];
  await page.route('**/api/admin/access-sync', (r) => r.fulfill({ json: state() }));
  const action = async (r: Route) => {
    const path = new URL(r.request().url()).pathname;
    sent.push({ path, body: r.request().postDataJSON() });
    const reply = replies[path]?.() ?? { ok: true };
    if (reply instanceof Refusal) await r.fulfill({ status: reply.status, json: reply.body });
    else await r.fulfill({ json: reply });
  };
  await page.route('**/api/admin/access-sync/*', action);
  await page.route('**/api/admin/access-sync/take-over/*', action);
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

/** Where the Cloudflare access panel lives. */
const PANEL = '/settings#sign-in-list';
/** Its closed sections: people invited but not signed in, and what the dashboard doesn't manage. */
const openOthers = (page: Page) => openSection(page, 'In the group, not managed here');
/** The red count beside Sign-in list in the pop-up's list. */
const waiting = (page: Page) => settingsDialog(page).locator('.st-list [data-panel="sign-in-list"] [data-count-badge="alert"]');
const line = (page: Page) => page.locator('[data-access-sync-attention]');

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('with the sync not configured, a coordinator sees it off and nothing claims to change Cloudflare', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('about:blank'); // Home asks for the same address, and its answer goes when the page does
  // Read at once: the browser drops a response's text when the page moves on.
  const status = page.waitForResponse((r) => r.url().endsWith('/api/admin/access-sync')).then((r) => r.json());
  await page.goto('/officers');
  const body = AccessSyncStatus.parse(await status);
  expect(body.configured).toBe(false);
  await settle(page);
  // Officers keeps no panel, and nothing needs anyone.
  await expect(page.locator('[data-access-sync]')).toHaveCount(0);
  await expect(line(page)).toHaveCount(0);
  await expect(page.locator('[data-access-state]')).toHaveCount(0);
  // Settings says the dashboard isn't managing the list, with no panel claiming to change Cloudflare.
  await page.goto(PANEL);
  await settle(page);
  await expect(page.locator('[data-sign-in-list="off"]')).toContainText('isn’t managing the Cloudflare sign-in list');
  await expect(page.locator('[data-access-sync]')).toHaveCount(0);
  expect(errors).toEqual([]);

  await page.goto('about:blank'); // leave first: a late 401 would send the next page to sign-in
  await page.context().clearCookies();
  await devLogin(page, 'officer');
  const calls: string[] = [];
  page.on('request', (r) => calls.push(new URL(r.url()).pathname));
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-access-sync], [data-access-sync-attention]')).toHaveCount(0);
  expect(calls).not.toContain('/api/admin/access-sync');
});

test('an owner reviews the switch-on preview, sees invite grants and aliases, and starts syncing', async ({ page }) => {
  const errors = watchErrors(page);
  let current = preview(true);
  const sent = await mockSync(page, () => current);
  await devLogin(page, 'coordinator'); // The buttons follow canManage in the mocked status.
  await page.goto('/officers');
  await settle(page);
  // Officers: one red line, linking to the panel in Settings.
  await expect(line(page)).toContainText('ready to start');
  await expect(line(page).getByRole('link')).toHaveAttribute('href', PANEL);
  await expect(page.locator('[data-access-sync]')).toHaveCount(0);
  await line(page).getByRole('link').click();
  await settle(page);
  // The link opened Settings over Officers.
  await expect(page).toHaveURL(/\/officers$/);
  const panel = settingsPanel(page, 'sign-in-list').locator('[data-access-sync]');
  const word = panel.locator('[data-access-sync-summary]');
  await expect(word).toHaveText('Waiting for approval');
  await expect(waiting(page)).toHaveText('11 needs attention');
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
  await expect(word).toHaveText('On');
  expect(sent).toEqual([{ path: '/api/admin/access-sync/approve', body: { fingerprint: previewPlan.fingerprint } }]);
  await expect(waiting(page)).toHaveCount(0);

  // Pause and resume are owner actions too.
  current = base({ canManage: true, paused: true, pausedReason: 'owner' });
  await panel.locator('[data-access-pause]').click();
  await expect(word).toHaveText('Paused');
  await expect(waiting(page)).toHaveCount(1);
  expect(sent.at(-1)?.path).toBe('/api/admin/access-sync/pause');
  current = base({ canManage: true });
  await panel.locator('[data-access-resume]').click();
  await expect(word).toHaveText('On');
  await expect(waiting(page)).toHaveCount(0);
  expect(sent.at(-1)?.path).toBe('/api/admin/access-sync/resume');
  expect(errors).toEqual([]);
});

test('a sync that paused itself on an internal error says so', async ({ page }) => {
  await mockSync(page, () => base({ canManage: true, paused: true, pausedReason: 'internal_error' }));
  await devLogin(page, 'coordinator');
  await page.goto(PANEL);
  await settle(page);
  await expect(page.locator('[data-access-sync]')).toContainText('Paused. It stopped on an internal error. Check the server log, then resume.');
});

test('after an approval the panel waits for the sync instead of offering the same button', async ({ page }) => {
  let current = preview(true);
  const sent = await mockSync(page, () => current);
  await devLogin(page, 'coordinator');
  await page.goto(PANEL);
  await settle(page);
  const panel = settingsPanel(page, 'sign-in-list').locator('[data-access-sync]');
  const reloaded = page.waitForResponse((r) => r.url().endsWith('/api/admin/access-sync'));
  await panel.locator('[data-access-approve]').click();
  await reloaded; // still the held preview: the sync has not run yet
  await expect(panel.locator('[data-access-syncing]')).toHaveText('Approved, syncing…');
  await expect(panel.locator('[data-access-approve]')).toHaveCount(0);
  current = base({ canManage: true, lastSuccessAt: '2026-11-28T18:01:00.000Z' });
  await expect(panel.locator('[data-access-sync-summary]')).toHaveText('On');
  await expect(panel.locator('[data-access-syncing]')).toHaveCount(0);
  expect(sent).toHaveLength(1);
});

test('the old Setup address says the sign-in list is waiting for approval, and the owner approves it from there', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');
  const errors = watchErrors(page);
  let current = preview(true);
  const sent = await mockSync(page, () => current);
  await devSignIn(page, { as: 'owner' }, '/setup');
  await settle(page);
  await page.locator('[data-attention-item="access-sync"]').getByRole('link').click();
  const section = page.locator('[data-sign-in-list]');
  await expect(section).toHaveAttribute('data-sign-in-list', 'waiting');
  await expect(section.locator('[data-sign-in-list-waiting]')).toContainText('waiting for approval');
  await expect(section.locator('[data-sign-in-list-waiting]')).toContainText('get no one-time code until the first sync is approved');
  // The preview of who it would add is right there, with the action.
  await expect(section.locator('[data-access-item="priya.access@example.org"]')).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  current = base({ canManage: true });
  await section.locator('[data-access-approve]').click();
  await expect(section).toHaveAttribute('data-sign-in-list', 'on');
  await expect(section).toContainText('can get a one-time code within seconds');
  expect(sent).toEqual([{ path: '/api/admin/access-sync/approve', body: { fingerprint: previewPlan.fingerprint } }]);
  expect(errors).toEqual([]);
});

test('until the first sync is approved an invite still saves, and the dialog says no code is sent yet', async ({ page }) => {
  await mockSync(page, () => preview(false));
  // The real server saves the invite; its reply is marked as this (mocked) sync would mark it.
  await page.route('**/api/invites', (r) =>
    r.request().method() === 'POST' ? patchJson(r, (json) => ({ ...json, invite: { ...json.invite, access: { email: json.invite.accessEmail, state: 'not_started' } } })) : r.fallback(),
  );
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  const id = `9${String(Date.now()).padStart(13, '0')}${Math.floor(Math.random() * 1e4).toString().padStart(4, '0')}`;
  await d.getByLabel('Name').fill('Waiting Invitee');
  await d.getByLabel('Discord user ID').fill(id);
  await d.locator('#inv-team input[type=checkbox]').first().check();
  await d.locator('[data-invite-school-email]').fill(`waiting.${id}@example.org`);
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('[data-invite-link] code')).toContainText('/login?invite=');
  await expect(d.locator('[data-invite-no-code="not_started"]')).toContainText('They get no sign-in code until someone with Approve sign-in changes approves the first sync');
});

test('the officers table says in words where each sign-in email stands; approval permissions govern who receives the attention list', async ({ page }) => {
  const marks = {
    'user-priya': { email: 'priya.access@example.org', state: 'has_access' },
    'user-marcus': { email: 'marcus@example.org', state: 'not_started' },
    'user-ava': { email: 'ava@example.org', state: 'removed_by_hand' },
  };
  await mockSync(page, () => base({}), marks);
  await page.route('**/api/officers', (r) =>
    patchJson(r, (json) => {
      // This handler replaces mockSync's for /api/officers, so it marks everyone itself.
      for (const o of json.officers) {
        const m = (marks as Record<string, { email: string; state: string }>)[o.id];
        if (m) {
          o.accessEmail = m.email;
          o.schoolEmail = m.email;
          o.signInUses = 'school';
          o.access = { email: m.email, state: m.state };
        } else if (o.access) {
          delete o.accessEmail;
          delete o.signInUses;
          o.schoolEmail = null;
          o.access = { email: null, state: 'no_email' };
        }
      }
      if (json.signInAttention)
        json.signInAttention = [
          { userId: 'user-riley', name: 'Riley Park', kind: 'missing', email: null, heldBy: null, heldByName: null, source: null },
          { userId: 'user-director', name: 'Jordan Lee', kind: 'conflict', email: 'shared@example.org', heldBy: 'user', heldByName: 'Priya Shah', source: 'cloudflare_access' },
        ];
      return json;
    }),
  );
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const view = async (id: string) => {
    await page.locator('[data-officer="user-' + id + '"] .person-name').click();
    return openDialog(page).getByRole('tabpanel');
  };
  let overview = await view('priya');
  await expect(overview.locator('[data-school-email]')).toHaveText('priya.access@example.org');
  await expect(overview.locator('[data-sign-in-uses="school"]')).toHaveText('Signs in with their school email');
  await expect(overview.locator('[data-sign-in-status]')).toHaveText('On the sign-in list');
  await page.keyboard.press('Escape');
  overview = await view('marcus');
  await expect(overview.locator('[data-sign-in-status]')).toHaveText('Waiting for sync: the first sync has not been approved yet (someone with Approve sign-in changes approves it)');
  await page.keyboard.press('Escape');
  overview = await view('ava');
  await expect(overview.locator('[data-sign-in-status]')).toHaveText('Not on the list: removed in Cloudflare by hand');
  await page.keyboard.press('Escape');
  overview = await view('riley');
  await expect(overview.locator('[data-school-email]')).toContainText('none');
  await expect(overview.locator('[data-sign-in-uses=""]')).toHaveText('No sign-in email yet');
  await expect(overview.locator('[data-sign-in-status]')).toHaveText('Not on the list: no sign-in email');
  await page.keyboard.press('Escape');
  const list = page.locator('[data-sign-in-attention]');
  await expect(list).toContainText("2 officers can't get a sign-in code.");
  // They signed in to Cloudflare, so a conflict never says they can't.
  await expect(list).toContainText("1 officer's sign-in email needs a look. Email conflict: Jordan Lee.");
  await expect(list.locator('[data-sign-in-attention-item="missing"]')).toContainText('No sign-in email: Riley Park');
  await expect(list.getByRole('button', { name: 'Jordan Lee' })).toHaveAttribute('title', /Signed in to Cloudflare as shared@example.org, already the sign-in email of Priya Shah/);
  await expect(list.locator('[data-sign-in-attention-item="removed"]')).toContainText('Removed in Cloudflare: Ava Romero');
  expect(await overflow(page)).toEqual([]);
  await list.getByRole('button', { name: 'Riley Park' }).click();
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Riley Park' })).toBeVisible();

  // A second account without Approve sign-in changes (user-priya, on Events only): the server
  // sends her no attention list, so the patch above, which only rewrites a list the server
  // sent, has nothing to show.
  await page.goto('about:blank'); // leave first: a late 401 would send the next page to sign-in
  await page.context().clearCookies();
  await devSignIn(page, { user: 'user-priya' });
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-sign-in-attention]')).toHaveCount(0);
  // Without Edit officers she gets no sign-in details either (unpatched server response).
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.reload();
  await settle(page);
  await expect(page.locator('[data-cell="sign-in"]')).toHaveCount(0);
  await expect(page.locator('[data-sign-in-attention]')).toHaveCount(0);
});

test('a coordinator sees held changes and warnings but can’t approve or pause', async ({ page }) => {
  const held = emptyPlan({
    removes: [
      { email: 'a@example.org', source: 'account' },
      { email: 'b@example.org', source: 'account' },
    ],
    // The 24-hour hold's scope: base() parses the status with the contract, which once lacked it (#135 review F-7).
    holds: [{ guard: 'G3', scope: 'account_removals', approvable: true, reason: '2 removals are waiting for approval: 4 in 24 hours would pass the limit (3, or a quarter of the dashboard’s emails). Someone with Approve sign-in changes can approve them, or they go through once earlier removals are 24 hours old.' }],
  });
  await mockSync(page, () =>
    base({ plan: held, held: { plan: held, holds: held.holds, fingerprint: held.fingerprint, approvable: true, heldAt: '2026-11-28T18:00:00.000Z' }, failing: true, failingSince: '2026-11-28T17:00:00.000Z', failures: 4, lastError: 'Cloudflare Access group read: HTTP 503' }),
  );
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await expect(line(page)).toContainText('changes waiting for approval');
  await expect(line(page)).toContainText('failing since');
  // A 403 on revoke_user is expected of the narrow sync token: it is no notice (only real failures are).
  await expect(line(page)).not.toContainText('session');
  await page.goto(PANEL);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await expect(panel.locator('[data-access-held-removes]')).toContainText('a@example.org');
  await expect(panel).toContainText('Only someone with Approve sign-in changes can approve held changes.');
  await expect(panel.locator('[data-access-approve], [data-access-pause], [data-access-resume]')).toHaveCount(0);
  await expect(panel.locator('[data-access-revoke-warning]')).toHaveCount(0);
  await expect(panel).not.toContainText('revoke_user');
});

test('while the sync is on: state chips, Restore access, and an invite needs the email', async ({ page }) => {
  const errors = watchErrors(page);
  const sent = await mockSync(page, () => base({}), {
    'user-priya': { email: 'priya.access@example.org', state: 'removed_by_hand', detail: 'Someone removed this email from the dashboard’s Access group in Cloudflare.' },
    'user-ava': { email: 'ava.access@example.org', state: 'held' },
  });
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await expect(page.locator('[data-officer="user-ava"] [data-access-state="held"]')).toHaveText('Held for review');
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
  // Someone removed it on purpose: the coordinator confirms first (review F-4).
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
  await expect(inv.locator('#inv-school')).toHaveAttribute('required', '');
  await expect(inv.locator('#inv-school-hint')).toHaveText('They will receive a one-time code at this address each time they sign in.');
  await inv.getByLabel('Name').fill('Needs Email');
  await inv.getByLabel('Discord user ID').fill('900000000000000123');
  await inv.locator('#inv-team input[type=checkbox]').first().check();
  await inv.locator('[data-send-invite]').click();
  await expect(inv.locator('#inv-schoolEmail-error')).toContainText('Enter their school email');
  expect(errors).toEqual([]);
});

test('an invite’s email removed in Cloudflare by hand is restored from the invite, after a confirmation', async ({ page }) => {
  const errors = watchErrors(page);
  let state = 'removed_by_hand';
  const sent = await mockSync(page, () => base({}));
  await page.route('**/api/invites', (r) => r.fulfill({ json: InvitesResponse.parse({
    dmConfigured: false, accessSync: true,
    invites: [{
      id: 'inv-sam', name: 'Sam Lee', discordId: '900000000000000777', subteams: [], invitedBy: null, method: 'link', status: 'pending',
      dmSentAt: null, dmError: null, createdAt: new Date().toISOString(), expiresAt: null, acceptedAt: null, onboardedAt: null, userId: null,
      schoolEmail: 'sam@example.org', personalEmail: null, usePersonalEmail: false, accessEmail: 'sam@example.org',
      access: { email: 'sam@example.org', state },
    }],
  }) }));
  await devLogin(page, 'coordinator');
  await page.goto('/officers?tab=invites');
  await settle(page);
  await page.locator('[data-invites]').getByText('Sam Lee').first().click();
  const d = openDialog(page);
  await expect(d.locator('[data-invite-access-state="removed_by_hand"]')).toBeVisible();
  await d.locator('[data-invite-restore]').click();
  const ask = page.getByRole('dialog').filter({ hasText: 'on purpose' });
  await expect(ask).toContainText('sam@example.org');
  expect(sent).toEqual([]);
  state = 'adding';
  await ask.locator('[data-confirm-go]').click();
  await expect(d.locator('[data-invite-access-state="adding"]')).toBeVisible();
  await expect(d.locator('[data-invite-restore]')).toHaveCount(0);
  expect(sent).toEqual([{ path: '/api/admin/access-sync/restore', body: { accessEmail: 'sam@example.org' } }]);
  expect(errors).toEqual([]);
});

test('a group changed by hand needs attention until someone with Approve sign-in changes has checked it', async ({ page }) => {
  const errors = watchErrors(page);
  const seen = 'd'.repeat(64);
  // Someone also added an everyone rule: no list names it.
  const changed = (canManage: boolean) => base({ drift: true, canManage, plan: emptyPlan({ drift: true, groupFingerprint: seen, unrecorded: ['stranger@example.org'], nonEmailRules: 1 }) });
  let current = changed(false);
  const sent = await mockSync(page, () => current);
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await expect(line(page)).toContainText('changed in Cloudflare by hand');
  await page.goto(PANEL);
  await settle(page);
  const panel = settingsPanel(page, 'sign-in-list').locator('[data-access-sync]');
  await expect(panel.locator('[data-access-drift]')).toBeVisible();
  await expect(panel.locator('[data-access-drift-checked]')).toHaveCount(0);

  current = changed(true);
  await page.reload();
  await settle(page);
  await expect(panel.locator('[data-access-sync-summary]')).toHaveText('Changed by hand');
  const unlisted = panel.locator('[data-access-drift-unlisted]');
  await expect(unlisted.locator('strong')).toHaveText('1');
  await expect(unlisted).toContainText('exclude rules, require rules and the group’s name aren’t listed here: check them in Cloudflare');
  expect(await overflow(page)).toEqual([]);
  current = base({ canManage: true });
  await panel.getByRole('button', { name: 'I have checked it' }).click();
  await expect(panel.locator('[data-access-sync-summary]')).toHaveText('On');
  await expect(panel.locator('[data-access-drift]')).toHaveCount(0);
  expect(sent).toEqual([{ path: '/api/admin/access-sync/drift-checked', body: { fingerprint: seen } }]);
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
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  // The turned-off person never reads "No access" while their email is still in the group (review F-1).
  await expect(page.locator('[data-officer="user-marcus"] [data-access-state="unmanaged_in_group"]')).toHaveText('Still in Cloudflare: remove by hand');
  await page.goto(PANEL);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await openOthers(page);
  const unmanaged = panel.locator('[data-access-unmanaged]');
  await expect(unmanaged).toContainText('marcus@example.org');
  await expect(unmanaged).toContainText('the dashboard doesn’t manage these. Remove them by hand; only an owner can take them over.');
  await expect(panel.locator('[data-access-unmanaged-wanted]')).toContainText('not recorded by the dashboard (for example after a restore)');
  await openSection(page, 'Invited, not signed in yet');
  const grant = panel.locator('[data-access-grant="sam@example.org"]');
  await expect(grant).toContainText('reissued 3 times');
  await expect(grant.locator('[data-access-long-lived]')).toBeVisible();
  expect(errors).toEqual([]);
});

const takeOver = (over: Partial<AccessTakeOver> = {}): AccessTakeOver => ({
  allowed: true, refused: null, reason: null, readAt: '2026-11-28T18:00:00.000Z', fingerprint: 'c0ffee'.repeat(5) + 'ab', max: 10,
  candidates: [
    { email: 'marcus@example.org', name: 'Marcus Chen', match: 'turned_off', outcome: 'removed' },
    { email: 'owner@example.org', name: 'Sam Rivera', match: 'active', owner: true, outcome: 'kept' },
    { email: 'riley.hand@example.org', name: 'Riley Park', match: 'active', outcome: 'stays' },
    { email: 'stranger@example.org', match: 'nobody', outcome: 'removed' },
  ],
  takenOver: [], removed: [], ...over,
});
const driftReason = 'The Access group changed outside the dashboard (a hand edit or a restored database). Removals wait for someone with Approve sign-in changes.';

test('an owner takes over emails one by one, sees what each leads to, confirms by typing, and can release', async ({ page }) => {
  const errors = watchErrors(page);
  const plan = emptyPlan({ unrecorded: ['marcus@example.org', 'stranger@example.org'], byHand: ['owner@example.org', 'riley.hand@example.org'] });
  let current = base({ canManage: true, plan, takeOver: takeOver() });
  const preview = AccessTakeOverPreview.parse({
    stays: [], kept: [{ email: 'owner@example.org', name: 'Sam Rivera', match: 'active', owner: true, outcome: 'kept' }],
    removed: [{ email: 'marcus@example.org', name: 'Marcus Chen', match: 'turned_off', outcome: 'removed' }],
    held: true, holds: [{ guard: 'G5', scope: 'removals', approvable: true, reason: driftReason }], confirmPhrase: 'take over 2', previewFingerprint: 'd1'.repeat(16),
  });
  const sent = await mockSync(page, () => current, {}, {
    '/api/admin/access-sync/take-over/preview': () => preview,
    '/api/admin/access-sync/take-over': () => ({ ok: true, result: preview }),
  });
  test.skip(!ownerLoginAvailable, 'the take-over is owner-only; owner dev sign-in needs a local server without DEV_AUTH_KEY');
  await devLogin(page, 'owner');
  await page.goto(PANEL);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await openOthers(page);
  const section = panel.locator('[data-access-takeover]');
  await expect(section).toContainText('Don’t take over anyone you added here by hand on purpose');
  // One checkbox per email and nothing that picks them all.
  await expect(section.locator('input[type="checkbox"]')).toHaveCount(4);
  await expect(section.locator('[data-takeover-pick]')).toHaveCount(4);
  await expect(section.getByText(/select all|take over everything/i)).toHaveCount(0);
  await expect(section.locator('[data-takeover-candidate="stranger@example.org"] [data-takeover-outcome="removed"]')).toBeVisible();
  // An active owner's own email: kept, never removed by the sync (review F-4).
  await expect(section.locator('[data-takeover-candidate="owner@example.org"]')).toContainText('an active account’s sign-in email');
  await expect(section.locator('[data-takeover-candidate="owner@example.org"] [data-takeover-outcome="kept"]')).toHaveText('If taken over: kept while they are an owner');
  const reviewBtn = section.locator('[data-takeover-review]');
  await expect(reviewBtn).toBeDisabled();
  await section.locator('[data-takeover-pick="marcus@example.org"]').check();
  await section.locator('[data-takeover-pick="owner@example.org"]').check();
  await reviewBtn.click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent).toEqual([{ path: '/api/admin/access-sync/take-over/preview', body: { emails: ['marcus@example.org', 'owner@example.org'], fingerprint: takeOver().fingerprint } }]);

  // Every consequence is spelled out before confirming.
  const d = page.locator('[data-takeover-confirm]');
  await expect(d.locator('[data-takeover-consequence="removed"]')).toContainText('This one will be removed from Cloudflare at the next pass because it matches no active officer');
  await expect(d.locator('[data-takeover-confirm-item="marcus@example.org"]')).toBeVisible();
  // A hold waits while its reason applies; a 24-hour hold lets go on its own (review 2, R2-2).
  await expect(d.locator('[data-takeover-held]')).toContainText('or until the hold lapses (within 24 hours for the removal limit)');
  await expect(d.locator('[data-takeover-held]')).not.toContainText('Nothing is removed until');
  await expect(d.locator('[data-takeover-hold="G5"]')).toContainText('changed outside the dashboard');
  await expect(d.locator('[data-takeover-consequence="kept"]')).toContainText('the sync never removes an owner’s email while they are an owner');
  await expect(d.locator('[data-takeover-confirm-item="owner@example.org"]')).toBeVisible();
  await expect(d.locator('[data-takeover-undo]')).toContainText('release it');
  await expect(d.locator('[data-takeover-undo]')).toContainText('turning them back on if needed');
  await expect(d.locator('[data-takeover-warning]')).toContainText('on purpose');
  const go = d.locator('[data-takeover-go]');
  await expect(go).toBeDisabled();
  await d.locator('#takeover-typed').fill('yes');
  await expect(go).toBeDisabled();
  expect(sent).toHaveLength(1);
  await d.locator('#takeover-typed').fill('take over 2');
  current = base({
    canManage: true, plan: emptyPlan({ byHand: ['riley.hand@example.org'], unrecorded: ['stranger@example.org'] }),
    takeOver: takeOver({
      candidates: takeOver().candidates.filter((c) => c.email === 'riley.hand@example.org' || c.email === 'stranger@example.org'),
      takenOver: [
        { email: 'marcus@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'removed', match: 'turned_off', held: true, addedSince: false, releasable: true },
        { email: 'owner@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'kept', match: 'active', held: false, addedSince: false, releasable: true },
        { email: 'ava.back@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'stays', match: 'active', held: false, addedSince: true, releasable: false },
      ],
      removed: [{ email: 'jo@example.org', removedAt: '2026-11-27T18:00:00.000Z' }],
    }),
  });
  await go.click();
  await expect(d).toHaveCount(0);
  // Exactly what was reviewed: the emails, the list's fingerprint and the preview's.
  expect(sent.at(-1)).toEqual({ path: '/api/admin/access-sync/take-over', body: { emails: ['marcus@example.org', 'owner@example.org'], fingerprint: takeOver().fingerprint, previewFingerprint: preview.previewFingerprint, confirm: 'take over 2' } });

  // Shown as taken over afterwards, with which undo applies.
  const taken = section.locator('[data-takeover-taken-item="marcus@example.org"]');
  await expect(taken.locator('[data-access-source="taken_over"]')).toHaveText('Taken over by Sam Rivera');
  await expect(taken).toContainText('Its removal is held');
  await expect(section.locator('[data-takeover-removed]')).toContainText('set their school or personal email');
  await expect(section.locator('[data-takeover-removed]')).toContainText('turning them back on if needed');
  // Added by the dashboard itself since: its own, nothing to release (review F-5).
  const since = section.locator('[data-takeover-taken-item="ava.back@example.org"]');
  await expect(since).toContainText('has since added or confirmed it in the group');
  await expect(since.locator('[data-takeover-release]')).toHaveCount(0);
  await expect(section.locator('[data-takeover-removed]')).toContainText('jo@example.org');
  await taken.locator('[data-takeover-release="marcus@example.org"]').click();
  await expect.poll(() => sent.at(-1)).toEqual({ path: '/api/admin/access-sync/release', body: { accessEmail: 'marcus@example.org' } });
  expect(errors).toEqual([]);
});

test('Approve sign-in changes without being an owner approves and pauses, but is not offered the take-over', async ({ page }) => {
  // The take-over, its preview and release are owner-only on the server; canManage is Approve sign-in changes (#164 review F-1).
  const errors = watchErrors(page);
  const plan = emptyPlan({ unrecorded: ['marcus@example.org', 'stranger@example.org'], byHand: ['riley.hand@example.org'] });
  const held = emptyPlan({ removes: [{ email: 'a@example.org', source: 'account' }] });
  const sent = await mockSync(page, () =>
    base({
      canManage: true, plan,
      held: { plan: held, holds: [], fingerprint: held.fingerprint, approvable: true, heldAt: '2026-11-28T18:00:00.000Z' },
      takeOver: takeOver({ takenOver: [{ email: 'jo@example.org', by: 'Sam Rivera', at: '2026-11-28T18:00:00.000Z', state: 'added', outcome: 'removed', match: 'nobody', held: false, addedSince: false, releasable: true }] }),
    }),
  );
  await devLogin(page, 'coordinator'); // the seeded coordinator holds Approve sign-in changes and is not an owner
  await page.goto(PANEL);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await expect(panel.locator('[data-access-approve]')).toBeVisible();
  await expect(panel.locator('[data-access-pause]')).toBeVisible();
  await expect(panel.locator('[data-access-takeover], [data-takeover-pick], [data-takeover-review], [data-takeover-release]')).toHaveCount(0);
  await expect(panel.locator('[data-access-unmanaged]')).toContainText('Remove them by hand; only an owner can take them over.');
  await expect(panel.locator('[data-access-unmanaged-wanted]')).toContainText('Remove them by hand; only an owner can take them over.');
  await expect(panel).not.toContainText('take them over below');
  expect(sent.filter((x) => x.path.includes('take-over'))).toEqual([]);
  expect(errors).toEqual([]);
});

test('a take-over whose consequences changed since the review is refused, and the owner is asked to look again', async ({ page }) => {
  const errors = watchErrors(page);
  const plan = emptyPlan({ unrecorded: ['stranger@example.org'] });
  const preview = AccessTakeOverPreview.parse({
    stays: [], kept: [], removed: [{ email: 'stranger@example.org', match: 'nobody', outcome: 'removed' }],
    held: true, holds: [{ guard: 'G3', scope: 'account_removals', approvable: true, reason: '1 removal is waiting for approval: 4 in 24 hours would pass the limit (3, or a quarter of the dashboard’s emails).' }],
    confirmPhrase: 'take over 1', previewFingerprint: 'f3'.repeat(16),
  });
  const sent = await mockSync(page, () => base({ canManage: true, plan, takeOver: takeOver() }), {}, {
    '/api/admin/access-sync/take-over/preview': () => preview,
    '/api/admin/access-sync/take-over': () => new Refusal(409, 'preview_changed', 'What this take-over would do has changed since you reviewed it. Look at it again before confirming.'),
  });
  test.skip(!ownerLoginAvailable, 'the take-over is owner-only; owner dev sign-in needs a local server without DEV_AUTH_KEY');
  await devLogin(page, 'owner');
  await page.goto(PANEL);
  await settle(page);
  await openOthers(page);
  await page.locator('[data-takeover-pick="stranger@example.org"]').check();
  await page.locator('[data-takeover-review]').click();
  const d = page.locator('[data-takeover-confirm]');
  await expect(d.locator('[data-takeover-held]')).toBeVisible();
  await d.locator('#takeover-typed').fill('take over 1');
  await d.locator('[data-takeover-go]').click();
  await expect(d.locator('[data-takeover-error]')).toContainText('Look at it again');
  await expect(d.locator('[data-takeover-go]')).toBeDisabled();
  expect(sent.at(-1)?.body).toMatchObject({ previewFingerprint: preview.previewFingerprint });
  await d.locator('[data-takeover-look-again]').click();
  await expect(d).toHaveCount(0);
  // The one refusal this test asks for is the only error.
  expect(errors).toEqual(['http: /api/admin/access-sync/take-over → 409']);
});

test('while the sync is paused, an email someone holds waits for a resume before it can be released', async ({ page }) => {
  const takenOver: AccessTakeOver['takenOver'] = [
    { email: 'riley.hand@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'stays', match: 'active', held: false, addedSince: false, releasable: true },
    { email: 'stranger@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'removed', match: 'nobody', held: false, addedSince: false, releasable: true },
  ];
  await mockSync(page, () => base({ canManage: true, paused: true, pausedReason: 'owner', plan: emptyPlan(), takeOver: takeOver({ candidates: [], takenOver }) }));
  test.skip(!ownerLoginAvailable, 'the take-over is owner-only; owner dev sign-in needs a local server without DEV_AUTH_KEY');
  await devLogin(page, 'owner');
  await page.goto(PANEL);
  await settle(page);
  await openOthers(page);
  const held = page.locator('[data-takeover-taken-item="riley.hand@example.org"]');
  await expect(held).toContainText('Resume it to release this email');
  await expect(held.locator('[data-takeover-release]')).toHaveCount(0);
  // Nobody holds this one: it can be released while paused, with no read.
  await expect(page.locator('[data-takeover-taken-item="stranger@example.org"] [data-takeover-release]')).toBeVisible();
});

test('a coordinator is told only an owner can take emails over, and an owner sees why a stale list is refused', async ({ page }) => {
  const plan = emptyPlan({ unrecorded: ['marcus@example.org', 'stranger@example.org'] });
  let current = base({ plan, takeOver: takeOver() });
  const sent = await mockSync(page, () => current);
  await devLogin(page, 'coordinator');
  await page.goto(PANEL);
  await settle(page);
  const panel = page.locator('[data-access-sync]');
  await openOthers(page);
  await expect(panel.locator('[data-access-unmanaged]')).toContainText('only an owner can take them over');
  await expect(panel.locator('[data-access-takeover]')).toHaveCount(0);
  expect(sent).toEqual([]);

  current = base({
    canManage: true, plan,
    takeOver: takeOver({ allowed: false, refused: 'stale', reason: 'This list is over 15 minutes old. Look again in a minute, once the dashboard has read the group again.' }),
  });
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in'); // the take-over is owner-only
  await devLogin(page, 'owner');
  await page.goto(PANEL);
  await settle(page);
  await openOthers(page);
  await expect(page.locator('[data-takeover-refused="stale"]')).toContainText('over 15 minutes old');
});

for (const theme of THEMES) {
  test(`the Cloudflare access panel fits and reads clearly (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    await mockSync(page, () => preview(true));
    await devLogin(page, 'coordinator'); // The buttons follow canManage in the mocked status.
    await page.goto(PANEL);
    await settle(page);
    await expect(page.locator('[data-access-held]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    if (shots) await page.screenshot({ path: `${shots}/panel-${info.project.name}-${theme}.png`, fullPage: true });
  });

  test(`the take-over section and its confirmation fit and read clearly (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    const preview = AccessTakeOverPreview.parse({
      stays: [{ email: 'riley.hand@example.org', name: 'Riley Park', match: 'active', outcome: 'stays' }], kept: [],
      removed: [
        { email: 'marcus@example.org', name: 'Marcus Chen', match: 'turned_off', outcome: 'removed' },
        { email: 'stranger@example.org', match: 'nobody', outcome: 'removed' },
      ],
      held: true, holds: [{ guard: 'G5', scope: 'removals', approvable: true, reason: driftReason }], confirmPhrase: 'take over 3', previewFingerprint: 'e2'.repeat(16),
    });
    const status = base({
      canManage: true, plan: emptyPlan({ unrecorded: ['marcus@example.org', 'stranger@example.org'] }),
      takeOver: takeOver({ takenOver: [{ email: 'jo@example.org', by: 'Sam Rivera', at: '2026-11-28T18:05:00.000Z', state: 'added', outcome: 'removed', match: 'nobody', held: false, addedSince: false, releasable: true }] }),
    });
    await mockSync(page, () => status, {}, { '/api/admin/access-sync/take-over/preview': () => preview });
    test.skip(!ownerLoginAvailable, 'the take-over is owner-only; owner dev sign-in needs a local server without DEV_AUTH_KEY');
    await devLogin(page, 'owner');
    await page.goto(PANEL);
    await settle(page);
    await openOthers(page);
    await expect(page.locator('[data-access-takeover]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    if (shots) await page.screenshot({ path: `${shots}/takeover-${info.project.name}-${theme}.png`, fullPage: true });
    for (const e of ['marcus@example.org', 'stranger@example.org', 'riley.hand@example.org']) await page.locator(`[data-takeover-pick="${e}"]`).check();
    await page.locator('[data-takeover-review]').click();
    await expect(page.locator('[data-takeover-confirm]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    await page.waitForFunction(() => document.getAnimations().every((x) => x.playState !== 'running')); // the dialog has finished opening
    if (shots) await page.screenshot({ path: `${shots}/takeover-confirm-${info.project.name}-${theme}.png` });
  });
}
