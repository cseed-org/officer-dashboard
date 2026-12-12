import { test, expect } from '@playwright/test';
import { openSettings, settingsDialog } from './settings-helpers';
import { devSignIn, ownerLoginAvailable } from './helpers';

test('an owner can inspect integrations and an officer without Manage connections cannot', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  await devSignIn(page, { as: 'owner' }, '/setup');
  // Services set on the server are rows of their group, each with its state in words.
  await expect(page.getByRole('heading', { name: 'Discord', exact: true })).toBeVisible();
  const login = page.locator('[data-managed="discord-login"]');
  await expect(login.locator('.fold-title')).toHaveText('Discord login');
  await login.locator('.fold-btn').click();
  await expect(login.locator('[data-managed-where]')).toHaveText(/^On the server/);
  await expect(login.locator('[data-server-command]')).toHaveText('scripts/setup discord --yes');
  await expect(page.locator('[data-managed]')).toHaveCount(6);
  await expect(page.locator('html')).toHaveAttribute('data-manage-connections', 'true');
  await expect(page).toHaveURL(/\/settings#advanced$/);
  await expect(page.locator('[data-nav="setup"]')).toHaveCount(0);
  const response = await page.request.get('/api/setup/status');
  expect(response.status()).toBe(200);
  expect((await response.json()).integrations).toHaveLength(10);
  // Not configured: To do, the same word as the Access sync step below.
  await expect(page.locator('#cloudflare-access-sync [role=status]').first()).toHaveText('To do');
  await openSettings(page, 'google-accounts');
  await expect(page.getByRole('heading', { name: 'Google Drive', exact: true })).toBeVisible();
  // The install steps, each with its state and the host command that does it (PR 9).
  await openSettings(page, 'install-steps');
  await expect(page.getByRole('heading', { name: 'Install steps', exact: true })).toBeVisible();
  const steps = page.locator('[data-install-steps] [data-install-step]');
  await expect(steps).toHaveCount(6);
  await expect(page.locator('#step-owner')).toContainText('Looks done');
  await expect(page.locator('#step-owner [data-server-command]')).toHaveText('scripts/setup discord connect');
  await expect(page.locator('#step-tokens')).toContainText('Not known here');
  await expect(page.locator('#step-tokens [data-server-command]')).toHaveText('scripts/setup verify');
  await expect(page.locator('#step-access-sync [role=status]').first()).toHaveText('To do');
  await expect(page.locator('#step-access-sync')).toContainText('Not set up. Add new people to the Officers group in Cloudflare by hand');
  await expect(page.locator('#step-access-sync [data-server-command]')).toContainText('scripts/setup apply');
  // The same thing, said where an owner looks first.
  await openSettings(page, 'sign-in-list');
  await expect(page.locator('[data-sign-in-list="off"]')).toContainText('isn’t managing the Cloudflare sign-in list');
  await devSignIn(page, { as: 'officer' }, '/setup');
  await expect(settingsDialog(page)).toBeVisible();
  for (const id of ['connections', 'google-accounts', 'backups', 'install-steps']) await expect(settingsDialog(page).locator(`.st-list [data-panel="${id}"]`)).toHaveCount(0);
  await expect(page.locator('#discord-connectors, [data-install-steps]')).toHaveCount(0);
  await expect(page.locator('[data-nav="setup"]')).toHaveCount(0);
  expect((await page.request.get('/api/setup/status')).status()).toBe(403);
});
