import { expect, test, type Page } from '@playwright/test';
import type { Team } from '../src/lib/contracts';
import { openSection, settingsDialog } from './settings-helpers';
import { devSignIn, openDialog, ownerLoginAvailable, settle } from './helpers';

test('team permission grants and revocations reach an open tab', async ({ browser, baseURL }, info) => {
  test.skip(info.project.name !== 'desktop' || !ownerLoginAvailable, 'Requires local owner sign-in');
  const ownerCtx = await browser.newContext({ baseURL });
  const officerCtx = await browser.newContext({ baseURL });
  const owner = await ownerCtx.newPage();
  const officer = await officerCtx.newPage();
  const path = '/api/subteams/team-events/permissions/audit_log_and_tokens';
  let initial: boolean | undefined;
  const setPermission = async (who: Page, grant: boolean) => {
    const response = await who.request.fetch(path, {
      method: grant ? 'PUT' : 'DELETE',
      headers: { origin: new URL(who.url()).origin },
    });
    expect(response.status()).toBe(grant ? 200 : 204);
  };
  try {
    await devSignIn(owner, { as: 'owner' }, '/settings#teams');
    const list = await owner.request.get('/api/subteams');
    expect(list.ok()).toBe(true);
    const { subteams } = await list.json() as { subteams: Team[] };
    const events = subteams.find((team) => team.id === 'team-events');
    expect(events).toBeDefined();
    initial = events!.permissions.includes('audit_log_and_tokens');
    if (!initial) {
      await setPermission(owner, true);
      await owner.reload();
    }
    await devSignIn(officer, { user: 'user-priya' }, '/settings#audit-log');
    await settle(officer);
    const audit = settingsDialog(officer).locator('.st-list [data-panel="audit-log"]');
    await expect(audit).toBeVisible();

    const row = owner.locator('[data-team="Events"]');
    await openSection(owner, 'Events');
    const permission = row.getByRole('switch', { name: 'Events: Audit log and tokens', exact: true });
    const change = async (grant: boolean) => {
      const response = owner.waitForResponse((r) => new URL(r.url()).pathname === path && r.request().method() === (grant ? 'PUT' : 'DELETE'));
      await permission.focus();
      await owner.keyboard.press('Space');
      expect((await response).status()).toBe(grant ? 200 : 204);
      await expect(permission).toBeEnabled();
    };
    const refresh = () => officer.evaluate(() => window.dispatchEvent(new Event('focus')));
    await change(false);
    await expect(async () => {
      await refresh();
      await expect(audit).toHaveCount(0, { timeout: 1_000 });
    }).toPass({ timeout: 20_000 });
    // The panel they were reading is gone with it; Settings stays open on one they have.
    await expect(officer.locator('[data-audit]')).toHaveCount(0);
    await expect(officer.locator('[data-settings-panel="profile"]')).toBeVisible();
    await expect(settingsDialog(officer).locator('[data-permissions-changed]')).toContainText('Your permissions changed');

    await change(true);
    await expect(async () => {
      await refresh();
      await expect(audit).toBeVisible({ timeout: 1_000 });
    }).toPass({ timeout: 20_000 });
  } finally {
    if (initial !== undefined) await setPermission(owner, initial);
    await ownerCtx.close();
    await officerCtx.close();
  }
});

test('a permission granted to a team, not the account’s old rank, opens officer and Launchpad management', async ({ browser, baseURL }, info) => {
  test.skip(info.project.name !== 'desktop' || !ownerLoginAvailable, 'Requires local owner sign-in');
  const ownerCtx = await browser.newContext({ baseURL });
  const officerCtx = await browser.newContext({ baseURL });
  const owner = await ownerCtx.newPage();
  const officer = await officerCtx.newPage();
  // Priya's account still carries the inert rank "officer"; she is on Events only.
  const granted = ['edit_officers', 'deactivate_accounts', 'manage_launchpad'] as const;
  const initial = new Map<string, boolean>();
  const set = (permission: string, grant: boolean) =>
    owner.request.fetch(`/api/subteams/team-events/permissions/${permission}`, { method: grant ? 'PUT' : 'DELETE', headers: { origin: new URL(owner.url()).origin } });
  try {
    await devSignIn(owner, { as: 'owner' }, '/settings#teams');
    const { subteams } = await (await owner.request.get('/api/subteams')).json() as { subteams: Team[] };
    const events = subteams.find((team) => team.id === 'team-events');
    expect(events).toBeDefined();
    for (const permission of granted) initial.set(permission, events!.permissions.includes(permission));
    for (const permission of granted) if (initial.get(permission)) expect((await set(permission, false)).status()).toBe(204);

    await devSignIn(officer, { user: 'user-priya' }, '/buildspace-launchpad');
    await settle(officer);
    await expect(officer.locator('[data-cohort-select]')).toBeVisible();
    await expect(officer.locator('[data-new-cohort]')).toHaveCount(0);
    const { officers } = await (await officer.request.get('/api/officers')).json() as { officers: { id: string; active: boolean; isOwner: boolean; profileComplete: boolean }[] };
    const target = officers.find((o) => o.active && !o.isOwner && o.profileComplete && o.id !== 'user-priya');
    expect(target).toBeDefined();
    await officer.goto(`/officers?person=${target!.id}`);
    await settle(officer);
    await expect(openDialog(officer).getByRole('tab', { name: 'Manage', exact: true })).toHaveCount(0);

    for (const permission of granted) expect((await set(permission, true)).status()).toBe(200);
    await officer.goto('/buildspace-launchpad');
    await settle(officer);
    await expect(officer.locator('[data-new-cohort]')).toBeVisible();
    await officer.goto(`/officers?person=${target!.id}`);
    await settle(officer);
    const drawer = openDialog(officer);
    await drawer.getByRole('tab', { name: 'Manage', exact: true }).click();
    await expect(drawer.getByRole('button', { name: 'Deactivate officer', exact: true })).toBeVisible();
    await expect(drawer.locator('[data-access-email]')).toBeVisible();
  } finally {
    for (const [permission, was] of initial) await set(permission, was);
    await ownerCtx.close();
    await officerCtx.close();
  }
});
