import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import type { Officer, Permission, Team } from '../src/lib/contracts';
import { openDialog, overflow, THEMES, useTheme } from './helpers';

const events: Team = { id: 'events', name: 'Events', members: 1, handlesDesign: false, permissions: [] };
const design: Team = { id: 'design', name: 'Design', members: 1, handlesDesign: true, permissions: ['handles_design'] };
const officer: Officer = {
  id: 'alex', name: 'Alex Nguyen', avatarUrl: null, discordId: '100000000000000001', role: 'officer', isOwner: false,
  active: true, title: null, subteams: [events, design], preferredName: null, pronouns: null, birthday: null,
  personalEmail: null, schoolEmail: null, gradDate: null, startTerm: null, team: null, linkedin: null,
  profileComplete: true, onboarding: 'done',
  access: { email: 'alex@example.org', state: 'removed_by_hand' },
};

async function fixture(page: Page, { owner = false, held = [] as Permission[] } = {}) {
  const teams = structuredClone([events, design]);
  if (owner) teams[0]!.permissions.push('invite_officers');
  let permissions = held;
  let version = 1;
  let sessionReads = 0;
  const dashboardUser = { id: 'viewer', name: 'Jamie Lee', avatarUrl: null, role: 'officer', discordId: '100000000000000002', title: null, isOwner: owner };
  const club = { orgName: 'CSEED', clubTimezone: 'America/Los_Angeles', location: 'Seattle', websiteUrl: '', notionUrl: '', driveUrl: '' };
  const profile = { profile: null, subteams: teams, subteamLocked: true, defaultSubteams: [], emails: { schoolEmail: null, personalEmail: null, signInUses: '', locked: 'school' } };
  const responses: Record<string, unknown> = {
    '/api/subteams': { subteams: teams },
    '/api/officers': { officers: [officer, { ...officer, id: 'owner', name: 'Morgan Hale', isOwner: true }], subteams: teams, canManage: owner || held.includes('edit_officers'), canChangeRoles: false },
    '/api/officers/alex/activity': { stats: { eventsHosted: 0, openDesign: 0, openPurchases: 0 }, items: [] },
    '/api/officers/owner/activity': { stats: { eventsHosted: 0, openDesign: 0, openPurchases: 0 }, items: [] },
    '/api/admin/users': { users: [] },
    '/api/invites': { invites: [], dmConfigured: false },
    '/api/contacts': { items: [] },
    '/api/search': { results: [] },
    '/api/admin/audit': { items: [], nextCursor: null },
    '/api/club/settings': club,
    '/api/me/profile': profile,
    '/api/me/stats': { eventsHosted: 0, attendees: 0, lastEvent: null },
    '/api/me/calendar': { mode: 'ics', hasProfile: false, activeEmail: null, ics: { configured: false }, google: { configured: false, connected: false, accountEmail: null, connectedAt: null, needsReconnect: false } },
    '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: club.clubTimezone, widgetLayout: [] },
  };
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname;
    const headers = { 'X-Perm-Version': String(version) };
    if (path === '/api/me') {
      sessionReads++;
      return route.fulfill({ headers, json: { user: dashboardUser, permissions, onboarding: null, orgSetupRequired: false } });
    }
    if (path === '/api/subteams/events/permissions/handles_design') {
      const team = teams[0]!;
      if (route.request().method() === 'PUT') {
        team.permissions.push('handles_design');
        team.handlesDesign = true;
        return route.fulfill({ headers, json: { permissions: team.permissions } });
      }
      expect(route.request().method()).toBe('DELETE');
      team.permissions = team.permissions.filter((permission) => permission !== 'handles_design');
      team.handlesDesign = false;
      return route.fulfill({ headers, status: 204 });
    }
    if (path in responses) return route.fulfill({ headers, json: responses[path] });
    return route.fulfill({ headers, status: 503, json: { error: { code: 'internal', message: 'Unavailable in this test.' } } });
  });
  return {
    changePermissions(next: Permission[]) { permissions = next; version++; },
    sessionReads: () => sessionReads,
  };
}

for (const theme of THEMES) {
  test(`team permission editor (${theme})`, async ({ page }, info) => {
    await fixture(page, { owner: true });
    await useTheme(page, theme);
    await page.goto('/settings');
    const team = page.locator('[data-team="Events"]');
    await team.getByText('Events permissions', { exact: true }).click();
    await expect(team.getByRole('switch')).toHaveCount(12);
    const designSwitch = team.getByRole('switch', { name: 'Handles design requests' });
    await expect(designSwitch).not.toBeChecked();
    await designSwitch.focus();
    await page.keyboard.press('Space');
    await expect(page.getByRole('status').filter({ hasText: /Granted Handles design requests/ })).toBeVisible();
    await expect(designSwitch).toBeChecked();
    expect(await overflow(page)).toEqual([]);

    const scratch = process.env.PANE_SCRATCH_DIR;
    if (scratch && ['desktop', 'phone'].includes(info.project.name)) {
      const screens = join(scratch, 'screens');
      await mkdir(screens, { recursive: true });
      await page.locator('#teams').evaluate((section) => {
        section.scrollIntoView({ block: 'start' });
        window.scrollBy(0, -60);
      });
      await page.screenshot({ scale: 'css', path: join(screens, `team-permissions-${page.viewportSize()!.width}-${theme}.png`) });
    }

    await expect(designSwitch).toBeEnabled();
    await designSwitch.focus();
    await page.keyboard.press('Space');
    await expect(page.getByRole('status').filter({ hasText: /Revoked Handles design requests/ })).toBeVisible();
    await expect(designSwitch).not.toBeChecked();
  });
}

test('team permission controls require Admin and the permission being changed', async ({ page }) => {
  await fixture(page, { held: ['admin', 'invite_officers'] });
  await page.goto('/settings');
  const events = page.locator('[data-team="Events"]');
  await events.getByText('Events permissions', { exact: true }).click();
  await expect(events.getByRole('switch', { name: 'Invite and add officers' })).toBeEnabled();
  const design = events.getByRole('switch', { name: 'Handles design requests' });
  await expect(design).toBeDisabled();
  await expect(design).toHaveAccessibleDescription(/You must hold this permission/);
  await expect(events.getByRole('button', { name: 'Rename Events' })).toHaveCount(0);
});

test('officer permission sources and disabled team assignments', async ({ page }) => {
  await fixture(page, { held: ['invite_officers', 'edit_officers'] });
  await page.goto('/settings');
  const team = page.locator('[data-team="Events"]');
  await team.getByText('Events permissions', { exact: true }).click();
  const inviteSwitch = team.getByRole('switch', { name: 'Invite and add officers' });
  await expect(inviteSwitch).toBeDisabled();
  await expect(inviteSwitch).toHaveAccessibleDescription(/Requires Admin/);

  await page.goto('/officers');
  await expect(page.getByRole('columnheader', { name: 'Role', exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Alex Nguyen', exact: true }).click();
  await expect(openDialog(page)).toContainText('What this person can do');
  await expect(openDialog(page).getByText('Handles design requests', { exact: true })).toBeVisible();
  await expect(openDialog(page).getByText('Design', { exact: true })).toBeVisible();
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  await expect(openDialog(page).locator('[data-access-drawer-state="removed_by_hand"]')).toBeVisible();
  await expect(openDialog(page).getByRole('button', { name: 'Restore access', exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Morgan Hale', exact: true }).click();
  await expect(openDialog(page)).toContainText('Owner: every permission');
  await expect(openDialog(page).getByRole('tab', { name: 'Manage' })).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'Invite officer', exact: true }).click();
  const checkTeams = async () => {
    const dialog = openDialog(page);
    await expect(dialog.getByRole('checkbox', { name: 'Events', exact: true })).toBeEnabled();
    const restricted = dialog.getByRole('checkbox', { name: 'Design', exact: true });
    await expect(restricted).toBeDisabled();
    await expect(restricted).toHaveAccessibleDescription(/Requires permissions you do not hold \(Handles design requests\)/);
    await expect(dialog.getByLabel('Role', { exact: true })).toHaveCount(0);
  };
  await checkTeams();
  await page.keyboard.press('Escape');
  await page.getByRole('tab', { name: 'Access', exact: true }).click();
  await page.getByRole('button', { name: 'add officer', exact: true }).click();
  await checkTeams();
});

test('an API version change grants and revokes access in the open page', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'Exercises the desktop search shortcut');
  const session = await fixture(page);
  await page.goto('/officers');
  await expect(page.locator('[data-directory]')).toBeVisible();
  const audit = page.getByRole('tab', { name: 'Audit log', exact: true });
  const setup = page.locator('[data-nav="setup"]');
  await expect(audit).toHaveCount(0);
  await expect(setup).toBeHidden();
  const before = session.sessionReads();
  const document = await page.evaluateHandle(() => window.document);

  const search = async (query: string) => {
    await page.keyboard.press('Control+k');
    const input = page.locator('.palette-input');
    const response = page.waitForResponse((result) => new URL(result.url()).pathname === '/api/search');
    await input.fill(query);
    await response;
    await page.keyboard.press('Escape');
  };
  session.changePermissions(['audit_log_and_tokens', 'manage_connections']);
  await search('officers');
  await expect(audit).toBeVisible();
  await expect(setup).toBeVisible();
  await expect(page.locator('[data-permissions-changed]')).toContainText('Your permissions changed');
  expect(session.sessionReads()).toBeGreaterThan(before);

  session.changePermissions([]);
  await search('settings');
  await expect(audit).toHaveCount(0);
  await expect(setup).toBeHidden();
  await expect(page.locator('[data-directory]')).toBeVisible();
  expect(await document.evaluate((initial) => initial === window.document)).toBe(true);
});
