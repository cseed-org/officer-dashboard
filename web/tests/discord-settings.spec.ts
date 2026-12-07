import { expect, test } from '@playwright/test';
import { devSignIn, overflow, ownerLoginAvailable } from './helpers';

const settingsPath = '/api/settings/discord-messages';

test('Discord settings save a message switch and confirm sensitive host alerts before muting', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'requires an unkeyed loopback server');
  await devSignIn(page, { as: 'owner' }, '/settings#discord');
  const section = page.getByRole('region', { name: 'Discord', exact: true });
  await page.getByText('Dashboard channel', { exact: true }).click();
  const submitted = page.getByRole('switch', { name: 'Purchase submitted', exact: true });
  const approved = page.getByRole('switch', { name: 'Purchase approved', exact: true });
  const initial = await submitted.isChecked();
  const approvedInitial = await approved.isChecked();
  try {
    await submitted.press('Space');
    await expect(section.getByRole('status').filter({ hasText: 'Saved.' })).toBeVisible();
    await page.reload();
    await page.getByText('Dashboard channel', { exact: true }).click();
    await expect(submitted).toBeChecked({ checked: !initial });
    await expect(approved).toBeChecked({ checked: approvedInitial });
    await page.getByText('Dashboard channel', { exact: true }).click();
    await page.getByText('Host and backup storage', { exact: true }).click();
    const blocked = page.getByRole('switch', { name: 'Backup blocked', exact: true });
    await expect(blocked).toBeEnabled();
    await expect(blocked).toBeChecked();
    await blocked.press('Space');
    const confirm = page.getByRole('dialog', {name: 'Turn off Backup blocked?'});
    await expect(confirm).toBeVisible();
    await expect(confirm).toContainText('restore backup capacity');
    await confirm.getByRole('button', {name: 'Keep on'}).click();
    await expect(blocked).toBeChecked();
    await blocked.press('Space');
    await confirm.getByRole('button', {name: 'Turn off alert', exact:true}).click();
    await expect(blocked).not.toBeChecked();
    await expect(confirm).not.toBeVisible();
    await expect(section.getByRole('status').filter({hasText:'Saved.'})).toBeVisible();
    await blocked.press('Space');
    await expect(blocked).toBeChecked();
    await expect(confirm).not.toBeVisible();
    expect(await overflow(page)).toEqual([]);
  } finally {
    expect((await page.request.put(settingsPath, { data: { messages: { 'request.submitted': initial, 'host.backup.blocked': true } } })).ok()).toBe(true);
  }
});

test('an officer without Manage connections does not see Discord settings', async ({ page }) => {
  await devSignIn(page, { as: 'officer' }, '/settings');
  await expect(page.getByRole('region', { name: 'Your profile', exact: true })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Discord', exact: true })).toHaveCount(0);
  expect((await page.request.get(settingsPath)).status()).toBe(403);
});
