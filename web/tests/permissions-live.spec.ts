import { expect, test, type Page } from '@playwright/test';
import type { Team } from '../src/lib/contracts';
import { devSignIn, ownerLoginAvailable, settle } from './helpers';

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
    await devSignIn(owner, { as: 'owner' }, '/settings');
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
    await devSignIn(officer, { user: 'user-priya' }, '/officers?tab=audit');
    await settle(officer);
    const audit = officer.getByRole('tab', { name: 'Audit log', exact: true });
    await expect(audit).toBeVisible();

    const row = owner.locator('[data-team="Events"]');
    await row.locator('summary').click();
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
    await expect(officer.locator('[data-directory]')).toBeVisible();
    await expect(officer.locator('[data-permissions-changed]')).toContainText('Your permissions changed');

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
