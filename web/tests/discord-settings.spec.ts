import { expect, test } from '@playwright/test';
import { openSection, settingsDialog, settingsPanel } from './settings-helpers';
import { devSignIn, overflow, ownerLoginAvailable } from './helpers';

const settingsPath = '/api/settings/discord-messages';

test('Discord settings save a message switch and confirm sensitive host alerts before muting', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'requires an unkeyed loopback server');
  await devSignIn(page, { as: 'owner' }, '/settings#discord');
  const section = settingsPanel(page, 'discord');
  const channel = section.getByRole('button', { name: 'Channel', exact: true });
  await channel.click();
  await openSection(page, 'Purchases');
  const submitted = page.getByRole('switch', { name: 'Purchase submitted', exact: true });
  const approved = page.getByRole('switch', { name: 'Purchase approved', exact: true });
  const initial = await submitted.isChecked();
  const approvedInitial = await approved.isChecked();
  try {
    await submitted.press('Space');
    await expect(section.getByRole('status').filter({ hasText: 'Saved.' })).toBeVisible();
    await page.reload();
    await channel.click();
    await openSection(page, 'Purchases');
    await expect(submitted).toBeChecked({ checked: !initial });
    await expect(approved).toBeChecked({ checked: approvedInitial });
    await section.getByRole('button', { name: 'Server alerts', exact: true }).click();
    await openSection(page, 'Backups');
    const blocked = page.getByRole('switch', { name: 'Backup blocked', exact: true });
    await expect(blocked).toBeEnabled();
    await expect(blocked).toBeChecked();
    await blocked.press('Space');
    const confirm = page.getByRole('dialog', {name: 'Turn off Backup blocked?'});
    await expect(confirm).toBeVisible();
    await expect(confirm).toContainText('restore backup capacity');
    // The dialog's close event comes a moment after it is gone, and closes one opened before it.
    const closed = await confirm.evaluateHandle((d) => ({ event: new Promise<void>((done) => d.addEventListener('close', () => done(), { once: true })) }));
    await confirm.getByRole('button', {name: 'Keep on'}).click();
    await closed.evaluate((c) => c.event);
    await expect(confirm).not.toBeVisible();
    await expect(blocked).toBeChecked();
    await blocked.press('Space');
    await expect(confirm).toBeVisible();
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
  await expect(settingsDialog(page)).toBeVisible();
  await expect(settingsDialog(page).locator('.st-list [data-panel="profile"]')).toHaveCount(1);
  await expect(settingsDialog(page).locator('.st-list [data-panel="discord"]')).toHaveCount(0);
  expect((await page.request.get(settingsPath)).status()).toBe(403);
});
