import { expect, test } from '@playwright/test';
import { settingsDialog, settingsPanel } from './settings-helpers';
import { devLoginSkipTour, settle } from './helpers';

test("an officer can't see Admin", async ({ page }, info) => {
  await devLoginSkipTour(page, 'coordinator');
  await settle(page);
  if (info.project.name === 'phone') await page.locator('[data-nav-toggle]').click();
  await expect(page.locator('#sidebar [data-nav="admin"]')).toHaveCount(0);

  await devLoginSkipTour(page, 'officer');
  await settle(page);
  if (info.project.name === 'phone') await page.locator('[data-nav-toggle]').click();
  await expect(page.locator('#sidebar [data-nav="events"]')).toBeVisible();
  await expect(page.locator('#sidebar [data-nav="admin"]')).toBeHidden();

  await page.goto('/admin');
  await settle(page);
  await expect(page).toHaveURL(/\/settings#accounts$/);
  // Settings says why, on a panel they have; none of Admin is in their list.
  await expect(settingsPanel(page, 'profile').locator('[data-settings-missing="accounts"]')).toBeVisible();
  for (const id of ['accounts', 'sign-in-list', 'service-tokens', 'audit-log']) await expect(settingsDialog(page).locator(`.st-list [data-panel="${id}"]`)).toHaveCount(0);

  // The finance views that need Approve purchases are absent too.
  await page.goto('/finance');
  await settle(page);
  await expect(page.getByRole('tab', { name: 'fiscal periods' })).toHaveCount(0);
  await page.getByRole('tab', { name: 'reports' }).click();
  for (const role of ['button', 'option'] as const) await expect(page.getByRole(role, { name: 'trial balance' })).toHaveCount(0); // a phone picks the report from a list
  await expect(page.getByRole('region', { name: 'Budget vs actual' })).toBeVisible();
});
