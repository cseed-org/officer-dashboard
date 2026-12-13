import { expect, test } from '@playwright/test';
import { openSettings, settingsDialog, settingsPanel } from './settings-helpers';
import { devLogin, devLoginOwner, overflow, ownerLoginAvailable, settle, THEMES, useTheme } from './helpers';

for (const theme of THEMES) {
  test(`Officers tabs, the Admin panels and the owner menu (${theme})`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'owner sign-in needs a local dev server without DEV_AUTH_KEY');
    await useTheme(page, theme);
    await devLoginOwner(page);
    await page.goto('/officers');
    await settle(page);
    await expect(page.getByRole('tab', { name: 'Directory', exact: true })).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#sidebar [data-nav="admin"]')).toHaveCount(0);
    if (process.env.SHOTS) await page.screenshot({ path: `design/shots/v04/officers-directory-${info.project.name}-${theme}.png`, fullPage: true });
    // Accounts, Service tokens and Audit log are in Settings now; Directory and Invites stay.
    await expect(page.getByRole('tab')).toHaveText([/^Directory/, /^Invites/]);
    await page.getByRole('tab', { name: /^Invites/ }).click();
    await settle(page);
    expect(await overflow(page)).toEqual([]);
    if (process.env.SHOTS) await page.screenshot({ path: `design/shots/v04/officers-invites-${info.project.name}-${theme}.png`, fullPage: true });
    for (const id of ['service-tokens', 'audit-log', 'accounts']) {
      await openSettings(page, id);
      await settle(page);
      expect(await overflow(page)).toEqual([]);
      if (process.env.SHOTS) await page.screenshot({ path: `design/shots/v04/officers-${id}-${info.project.name}-${theme}.png` });
    }
    // The only owner can't remove themselves (the server refuses it), so their menu changes nothing.
    await page.locator('li[data-officer="Sam Rivera"] .row-menu-btn').click();
    await expect(page.getByRole('menuitem')).toHaveText(['Copy Discord ID']);
    await page.keyboard.press('Escape');
    const row = page.locator('li[data-officer="Priya Shah"]');
    await expect(row.getByRole('button', { name: 'Make co-owner' })).toHaveCount(0);
    await row.getByRole('button', { name: 'Actions for Priya Shah' }).click();
    await expect(page.getByRole('menuitem', { name: 'Make co-owner' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: 'Transfer ownership' })).toBeVisible();
    const menu = await page.getByRole('menu').boundingBox();
    expect(menu!.x).toBeGreaterThanOrEqual(0);
    expect(menu!.x + menu!.width).toBeLessThanOrEqual(page.viewportSize()!.width);
    expect(await overflow(page)).toEqual([]);
    if (process.env.SHOTS) await page.screenshot({ path: `design/shots/v04/officers-owner-menu-${info.project.name}-${theme}.png`, fullPage: false });
    await page.keyboard.press('Escape');
    await expect(row.getByRole('button', { name: 'Actions for Priya Shah' })).toBeFocused();
    await expect(settingsDialog(page)).toBeVisible();
  });
}

test('Escape closes an open row menu before Settings, also with the focus still on its button', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openSettings(page, 'accounts');
  await settle(page);
  const button = page.locator('li[data-officer="Priya Shah"] .row-menu-btn');
  await button.click();
  await expect(page.getByRole('menuitem', { name: 'Copy Discord ID' })).toBeFocused();
  // As in the moment after the menu opens, before it takes the focus.
  await button.focus();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
  await expect(button).toBeFocused();
  await expect(settingsDialog(page)).toBeVisible();
});

test('legacy Admin links, and the old Officers tabs, open their Settings panel', async ({ page }) => {
  await devLogin(page, 'coordinator');
  for (const [url, panel] of [['/admin', 'accounts'], ['/admin#users', 'accounts'], ['/admin#audit', 'audit-log'], ['/admin?tab=tokens', 'service-tokens'], ['/admin/tokens', 'service-tokens'], ['/admin/audit', 'audit-log'],
    ['/officers?tab=access', 'accounts'], ['/officers?tab=tokens', 'service-tokens'], ['/officers?tab=audit', 'audit-log']]) {
    await page.goto(url!);
    await expect(page).toHaveURL(new RegExp(`/settings/?#${panel}$`));
    await expect(settingsPanel(page, panel!)).toBeVisible();
  }
});

test('a coordinator can deactivate non-owners and cannot manage ownership', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/settings#accounts');
  await settle(page);
  await expect(page.locator('[data-officers]')).toBeVisible();
  await page.locator('li[data-officer="Sam Rivera"] .row-menu-btn').click();
  await expect(page.getByRole('menuitem')).toHaveText(['Copy Discord ID']);
  await page.keyboard.press('Escape');
  await page.locator('li[data-officer="Priya Shah"] .row-menu-btn').click();
  await expect(page.getByRole('menuitem')).toHaveText(['Copy Discord ID', 'Deactivate']);
  await expect(page.getByRole('menuitem', { name: 'Make co-owner' })).toHaveCount(0);
});
