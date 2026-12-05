import { test, expect } from '@playwright/test';
import { devSignIn, ownerLoginAvailable } from './helpers';

test('an owner can inspect integrations and an officer without Manage connections cannot', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  await devSignIn(page, { as: 'owner' }, '/setup');
  await expect(page.getByRole('heading', { name: 'Google Drive', exact: true })).toBeVisible();
  // Services set on the server are rows of their connector section's table, each with its state in words.
  await expect(page.getByRole('heading', { name: 'Discord connectors', exact: true })).toBeVisible();
  await expect(page.locator('[data-managed="discord-login"] [data-managed-where]')).toHaveText('On the server');
  await expect(page.locator('[data-managed="discord-login"]').getByRole('rowheader')).toContainText('Discord login');
  await expect(page.locator('[data-managed="discord-login"] .cmd')).toHaveText('scripts/setup discord --yes');
  await expect(page.locator('[data-managed]')).toHaveCount(6);
  await expect(page.locator('html')).toHaveAttribute('data-owner', 'true');
  await expect(page).toHaveURL(/\/settings#advanced$/);
  await expect(page.locator('[data-nav="setup"]')).toHaveCount(0);
  const response = await page.request.get('/api/setup/status');
  expect(response.status()).toBe(200);
  expect((await response.json()).integrations).toHaveLength(10);
  // The install steps, each with its state and the host command that does it (PR 9).
  await expect(page.getByRole('heading', { name: 'Install steps', exact: true })).toBeVisible();
  const steps = page.locator('[data-install-steps] tbody tr');
  await expect(steps).toHaveCount(6);
  await expect(page.locator('#step-owner')).toContainText('Looks done');
  await expect(page.locator('#step-owner .mono')).toHaveText('scripts/setup discord connect');
  await expect(page.locator('#step-tokens')).toContainText('Not known here');
  await expect(page.locator('#step-tokens .mono')).toHaveText('scripts/setup verify');
  // Not configured: To do, the same word as the Access sign-in sync row under Cloudflare connectors.
  await expect(page.locator('#step-access-sync [role=status]')).toHaveText('To do');
  await expect(page.locator('#cloudflare-access-sync [role=status]')).toHaveText('To do');
  await expect(page.locator('#step-access-sync')).toContainText('not managing the Cloudflare sign-in list');
  await expect(page.locator('#step-access-sync .mono')).toContainText('scripts/setup apply');
  // The same thing, said where an owner looks first.
  await expect(page.locator('[data-sign-in-list="off"]')).toContainText('isn’t managing the Cloudflare sign-in list');
  await devSignIn(page, { as: 'officer' }, '/setup');
  await expect(page.locator('#advanced button')).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('#discord-connectors, #install-steps')).toHaveCount(0);
  await expect(page.locator('[data-nav="setup"]')).toBeHidden();
  expect((await page.request.get('/api/setup/status')).status()).toBe(403);
});
