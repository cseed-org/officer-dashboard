import { expect, test, type Page } from '@playwright/test';
import { devSignIn, ownerLoginAvailable, settle } from './helpers';

test('team permission grants and revocations reach an open tab', async ({ browser, baseURL }, info) => {
  test.skip(info.project.name !== 'desktop' || !ownerLoginAvailable, 'Requires local owner sign-in');
  const ownerCtx = await browser.newContext({ baseURL });
  const officerCtx = await browser.newContext({ baseURL });
  const owner = await ownerCtx.newPage();
  const officer = await officerCtx.newPage();
  const path = '/api/subteams/team-events/permissions/audit_log_and_tokens';
  const setPermission = async (who: Page, grant: boolean) => {
    const response = await who.request.fetch(path, {
      method: grant ? 'PUT' : 'DELETE',
      headers: { origin: new URL(who.url()).origin },
    });
    expect(response.status()).toBe(grant ? 200 : 204);
  };
  try {
    await devSignIn(owner, { as: 'owner' });
    await setPermission(owner, true);
    await devSignIn(officer, { user: 'user-priya' }, '/officers?tab=audit');
    await settle(officer);
    const audit = officer.getByRole('tab', { name: 'Audit log', exact: true });
    await expect(audit).toBeVisible();

    const refresh = () => officer.evaluate(() => window.dispatchEvent(new Event('focus')));
    await setPermission(owner, false);
    await expect(async () => {
      await refresh();
      await expect(audit).toHaveCount(0, { timeout: 1_000 });
    }).toPass({ timeout: 20_000 });
    await expect(officer.locator('[data-directory]')).toBeVisible();
    await expect(officer.locator('[data-permissions-changed]')).toContainText('Your permissions changed');

    await setPermission(owner, true);
    await expect(async () => {
      await refresh();
      await expect(audit).toBeVisible({ timeout: 1_000 });
    }).toPass({ timeout: 20_000 });
  } finally {
    await setPermission(owner, false).catch(() => {});
    await ownerCtx.close();
    await officerCtx.close();
  }
});
