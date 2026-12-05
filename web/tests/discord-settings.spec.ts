import { expect, test } from '@playwright/test';
import { devSignIn, overflow, ownerLoginAvailable } from './helpers';

const settingsPath = '/api/settings/discord-messages';

test('Discord settings save a message switch and explain which host alerts are locked', async ({ page }) => {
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
    await expect(blocked).toBeDisabled();
    await expect(blocked).toBeChecked();
    await expect(blocked).toHaveAccessibleDescription(/Always on.*restore backup capacity/);
    expect(await overflow(page)).toEqual([]);
  } finally {
    expect((await page.request.put(settingsPath, { data: { messages: { 'request.submitted': initial } } })).ok()).toBe(true);
  }
});

test('an officer without Manage connections does not see Discord settings', async ({ page }) => {
  await devSignIn(page, { as: 'officer' }, '/settings');
  await expect(page.getByRole('region', { name: 'Your profile', exact: true })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Discord', exact: true })).toHaveCount(0);
  expect((await page.request.get(settingsPath)).status()).toBe(403);
});
