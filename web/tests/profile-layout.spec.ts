import { expect, test, type Locator, type Page } from '@playwright/test';
import { devLoginSkipTour, overflow, settle, useTheme } from './helpers';

// Capture the same real screens before and after; baseline mode omits the new geometry assertions.
const baseline = process.env.PROFILE_LAYOUT_BASELINE === '1';
const shots = process.env.PROFILE_LAYOUT_SHOTS;

/** `tall`: the height of a control from tablet up. Settings is a compact pop-up (36px); phones always get 44px. */
async function check(page: Page, scope: Locator, name: string, theme: string, tall = 40) {
  await expect(scope).toBeVisible();
  // Drawers slide in; measure and shoot once they have stopped moving.
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))));
  if (shots) await page.screenshot({ path: `${shots}/${name}-${page.viewportSize()!.width}-${theme}.png`, fullPage: true });
  if (baseline) return;
  expect(await overflow(page)).toEqual([]);
  const expectedHeight = page.viewportSize()!.width < 768 ? 44 : tall;
  for (const control of await scope.locator('input.input:visible, select.select:visible').all()) {
    const box = await control.boundingBox();
    expect(box!.height).toBe(expectedHeight);
    const gap = await control.evaluate((el) => {
      const label = el.parentElement?.querySelector('label.field-label');
      return label ? el.getBoundingClientRect().top - label.getBoundingClientRect().bottom : null;
    });
    if (gap !== null) expect(gap).toBeCloseTo(4, 0);
  }
}

for (const theme of ['light', 'dark'] as const) {
  test(`profile and officer forms keep compact controls (${theme})`, async ({ page }) => {
    await useTheme(page, theme);
    await devLoginSkipTour(page, 'owner');
    await page.goto('/settings#profile');
    await settle(page);
    const profile = page.locator('[data-profile-form]');
    await check(page, profile, 'settings-profile', theme, 36);
    if (!baseline) {
      const height = (await page.locator('#pf-phone').boundingBox())!.height;
      await profile.locator('[data-team-option]:not(:disabled)').last().click();
      expect((await page.locator('#pf-phone').boundingBox())!.height).toBe(height);
      await expect(profile.locator('#pf-linkedin')).toBeVisible();
      if (page.viewportSize()!.width >= 768) {
        // The pop-up's column is narrow, so its fields sit two to a row, each half of it.
        const [name, pronouns] = await Promise.all(['preferredName', 'pronouns'].map(async (id) => (await profile.locator(`#pf-${id}`).boundingBox())!));
        expect(Math.abs(name!.y - pronouns!.y)).toBeLessThan(2);
        for (const id of ['pronouns', 'gradDate', 'phone']) expect((await profile.locator(`#pf-${id}`).boundingBox())!.width).toBeLessThanOrEqual(330);
      }
    }

    await page.goto('/officers');
    await settle(page);
    const { user } = await (await page.request.get('/api/me')).json();
    await page.locator(`[data-officer="${user.id}"] .person-name`).click();
    await page.getByRole('button', { name: 'Edit my profile', exact: true }).click();
    const own = page.locator('#own-profile');
    if (!(await own.locator('details').evaluate((el) => (el as HTMLDetailsElement).open))) await own.locator('summary').click();
    await check(page, own.locator('[data-profile-form]'), 'my-profile', theme);
    await own.getByRole('button', { name: 'Close', exact: true }).click();
    await page.locator('#profile').getByRole('button', { name: 'Close', exact: true }).click();

    await page.locator('[data-officer="user-director"]').getByRole('button').first().click();
    await page.getByRole('tab', { name: 'Manage', exact: true }).click();
    await check(page, page.locator('[data-officer-manage]'), 'officer-manage', theme);
    if (!baseline) await expect(page.getByRole('button', { name: 'Save changes', exact: true })).toHaveClass(/btn--primary/);
    if (!baseline && page.viewportSize()!.width >= 768) {
      const [t, term] = await Promise.all([page.locator('#pd-title').boundingBox(), page.locator('#pd-term').boundingBox()]);
      expect(Math.abs(t!.y - term!.y)).toBeLessThan(2); // Title | Start term share a row in the drawer
    }
    await page.locator('dialog[open]').getByRole('button', { name: 'Close', exact: true }).click();

    await page.locator('[data-open-invite]').click();
    const invite = page.locator('[data-invite-form]');
    await check(page, invite, 'invite', theme, 36); // a Tidy form
    const id = `9${Date.now()}${Math.floor(Math.random() * 10000).toString().padStart(4, '0')}`;
    await invite.locator('#inv-name').fill('Layout review');
    await invite.locator('#inv-discord').fill(id);
    await invite.locator('[data-invite-school-email]').fill(`layout.${id}@example.org`);
    await invite.locator('#inv-team input:not(:disabled)').first().check();
    await invite.locator('[data-send-invite]').click();
    await page.locator('dialog[open]').getByRole('button', { name: 'Done', exact: true }).click();
    await page.getByRole('tab', { name: /^Invites/ }).click();
    await page.locator(`[data-invite="${id}"]`).getByRole('button', { name: /^More for/ }).click();
    await page.getByRole('menuitem', { name: 'Edit details' }).click();
    await check(page, page.locator('[data-invite-edit-form]'), 'invite-edit', theme);
  });
}
