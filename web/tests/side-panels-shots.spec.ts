import { expect, test, type Page } from '@playwright/test';
import { devLogin, openDialog, popupsAtSide, settle, THEMES, useTheme, type Theme } from './helpers';

/**
 * PR screenshots for resizable side panels and full-page records (SHOTS=1), at 1440 and 390,
 * light and dark, written to docs/evidence/side-panels/: a panel at its default width, the
 * hover handle and its focus ring, the narrowest and a wide panel, the snap preview, and the
 * event, request and person full pages (with Link copied), plus the person and request panels.
 */
test.beforeEach(({}, info) => test.skip(!process.env.SHOTS || !['desktop', 'phone'].includes(info.project.name), 'SHOTS=1, desktop and phone'));

const DIR = '../docs/evidence/side-panels';
const shot = async (page: Page, name: string, theme: Theme) => {
  await expect.poll(() => openDialog(page).first().evaluate((d) => d.getAnimations().length)).toBe(0);
  await page.waitForTimeout(400);
  await page.screenshot({ path: `${DIR}/${name}-${test.info().project.use.viewport?.width}-${theme}.png` });
};

for (const theme of THEMES) {
  test(`side panel, handle, wide and full page (${theme})`, async ({ page }) => {
    await useTheme(page, theme);
    await popupsAtSide(page);
    await devLogin(page, 'coordinator');
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
    await page.goto('/events?id=event-hack-night');
    await settle(page);
    await shot(page, 'panel-default', theme);

    if (test.info().project.name === 'desktop') {
      const handle = openDialog(page).locator('.drawer-resize');
      await handle.hover();
      await shot(page, 'panel-handle-hover', theme);
      await page.mouse.move(700, 450);
      await handle.focus();
      await page.keyboard.press('Home');
      await page.keyboard.press('Shift+ArrowLeft');
      await page.keyboard.press('Shift+ArrowRight');
      await shot(page, 'panel-narrow-focus', theme);
      await page.keyboard.press('End');
      for (let i = 0; i < 4; i++) await page.keyboard.press('Shift+ArrowRight');
      await page.mouse.move(700, 450);
      await shot(page, 'panel-wide', theme);
      // Mid-drag past 85%: the snap preview.
      const box = (await handle.boundingBox())!;
      await page.mouse.move(box.x + 4, 450);
      await page.mouse.down();
      await page.mouse.move(80, 450, { steps: 6 });
      await page.waitForTimeout(300);
      await page.screenshot({ path: `${DIR}/panel-snap-1440-${theme}.png` });
      await page.keyboard.press('Escape').catch(() => {});
      await page.mouse.up();
      await page.evaluate(() => localStorage.removeItem('cseed-drawer-w:event-panel'));
    } else {
      await openDialog(page).getByRole('button', { name: 'Open as full page' }).click();
    }
    await page.goto('/events/event-hack-night');
    await settle(page);
    await shot(page, 'page-event', theme);
    await page.goto('/requests/req-0005');
    await settle(page);
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await page.locator('[data-drawer-copy-link]').click();
    await shot(page, 'page-request-copied', theme);
    await page.goto('/officers/user-priya');
    await settle(page);
    await shot(page, 'page-person', theme);
    // The panels for the same records.
    await page.goto('/finance?id=req-0005');
    await settle(page);
    await shot(page, 'panel-request', theme);
    await page.goto('/officers?person=user-priya');
    await settle(page);
    await shot(page, 'panel-person', theme);
  });
}
