import { expect, test, type Page } from '@playwright/test';
import { PANELS } from '../src/lib/settingsPanels';
import { devLoginSkipTour, ownerLoginAvailable, settle } from './helpers';
import { settingsDialog, settingsPanel } from './settings-helpers';

/**
 * The Settings pop-up's search, word by word: a result goes to its setting and marks it. Words
 * that only name an action (Deactivate, in a row's menu) open the panel and mark nothing.
 */
const plan = { adds: [], removes: [], kept: [], missing: [], byHand: ['a@example.org'], unrecorded: ['b@example.org'], holds: [], drift: false, preview: false, rulesBefore: 2, rulesAfter: 2, nonEmailRules: 0, groupFingerprint: 'g1', fingerprint: 'f1' };
/** States a seeded server doesn't have: Drive connected, the sign-in list held, calendars for officers, Dobby's address. */
async function everySetting(page: Page) {
  const patch = (path: string, over: Record<string, unknown>) =>
    page.route((url) => url.pathname === path, async (route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const real = await (await route.fetch()).json();
      await route.fulfill({ json: { ...real, ...over } });
    });
  await patch('/api/settings/drive/status', { configured: true, connected: true, email: 'files@example.org', rootFolderId: 'f', rootReachable: true, rootName: 'CSEED Dashboard', sharedDrive: true, canWrite: true });
  await patch('/api/me', { dobbyUrl: 'https://dobby.example.org' });
  await patch('/api/me/calendar', { calendarModeAvailable: true });
  await patch('/api/admin/access-sync', {
    configured: true, groupId: 'g', groupName: 'Officers (dashboard)', started: true, canManage: true, plan, plannedAt: '2026-11-28T18:00:00.000Z',
    held: { plan, holds: [], fingerprint: 'f1', approvable: true, heldAt: '2026-11-28T18:00:00.000Z' },
    takeOver: null,
  });
  await page.route('**/api/settings/officer-calendars', (route) => route.fulfill({ json: { officers: [{ userId: 'u1', name: 'Sample officer', email: 'a@example.org', active: true, mode: 'calendar', state: 'ready', googleCalendarId: 'c1', sharedTo: 'a@example.org', offboardedAt: null, deleteAfter: null }] } }));
}

test('every word the search offers leads to the setting it names', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'The same list at every size');
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  test.setTimeout(240_000);
  await devLoginSkipTour(page, 'owner');
  await everySetting(page);
  await page.goto('/settings#profile');
  await settle(page);
  const dialog = settingsDialog(page);
  await expect(dialog.locator('.st-list [data-panel="officer-calendars"]')).toBeVisible();
  const lost: string[] = [];
  for (const panel of PANELS) {
    for (const word of panel.words) {
      const [says, label] = typeof word === 'string' ? [word, word] : word;
      await dialog.getByLabel('Search settings').fill(says);
      const hit = dialog.locator(`.st-list [data-panel="${panel.id}"]`);
      if (!(await hit.count())) {
        lost.push(`${panel.id}: “${says}” isn’t found`);
        continue;
      }
      await hit.click();
      await expect(settingsPanel(page, panel.id)).toBeVisible();
      if (label) {
        const mark = dialog.locator('.st-b [data-found]');
        if (!(await mark.first().waitFor({ timeout: 2500 }).then(() => true, () => false))) lost.push(`${panel.id}: “${says}” marks nothing`);
        else await expect(mark, says).toBeInViewport();
      }
    }
  }
  expect(lost).toEqual([]);
});

test('a permission is found inside its team’s closed section', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLoginSkipTour(page, 'owner');
  await page.goto('/settings');
  const dialog = settingsDialog(page);
  await expect(dialog).toBeVisible();
  const back = dialog.getByRole('button', { name: 'All settings' });
  if (await back.isVisible()) await back.click();
  await dialog.getByLabel('Search settings').fill('approve purchases');
  await dialog.locator('.st-list [data-panel="teams"]').click();
  const found = dialog.locator('[data-found]');
  await expect(found).toContainText('Approve purchases');
  await expect(found).toBeInViewport();
  await expect(found.getByRole('switch')).toBeVisible();
});

test('the search finds Sign out, and Enter doesn’t sign anyone out', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await page.goto('/members');
  await settle(page);
  await page.evaluate(() => (document.querySelector('[data-nav="settings"]') as HTMLElement).click());
  const dialog = settingsDialog(page);
  const box = dialog.getByLabel('Search settings');
  for (const words of ['sign out', 'log out', 'logout']) {
    await box.fill(words);
    await expect(dialog.locator('.st-list').getByRole('button', { name: 'Sign out' }), words).toBeVisible();
    await expect(dialog.getByText(/No setting called/)).toHaveCount(0);
  }
  await box.press('Enter');
  const out = dialog.locator('.st-list').getByRole('button', { name: 'Sign out' });
  await expect(out).toBeFocused();
  await expect(page).toHaveURL(/\/members$/);
  await out.click();
  await expect(page).not.toHaveURL(/\/members$/);
});
