import { expect, type Page } from '@playwright/test';

/** The Settings pop-up (ui/settings/SettingsDialog.tsx). */
export const settingsDialog = (page: Page) => page.locator('dialog[data-settings]');
/** One of its panels, once it is the open one. */
export const settingsPanel = (page: Page, id: string) => settingsDialog(page).locator(`[data-settings-panel="${id}"]`);

/**
 * Open a panel, over whatever page is showing: from the pop-up's list when it is open already,
 * else with a link, the way the rest of the dashboard does. Returns the panel.
 */
export async function openSettings(page: Page, id: string) {
  const dialog = settingsDialog(page);
  if (await dialog.count()) {
    const back = dialog.getByRole('button', { name: 'All settings' });
    if ((await dialog.getAttribute('data-at')) === 'panel' && (await back.isVisible())) await back.click();
    await dialog.locator(`.st-list [data-panel="${id}"]`).click();
  } else {
    await page.waitForFunction(() => !document.querySelector('astro-island[ssr][component-url*="SettingsHost"]'));
    await page.evaluate((target) => {
      const a = document.createElement('a');
      a.href = `/settings#${target}`;
      document.body.append(a);
      a.click();
      a.remove();
    }, id);
  }
  await expect(settingsPanel(page, id)).toBeVisible();
  return settingsPanel(page, id);
}

/** Two frames: whatever the last press or answer led to has been drawn. */
export const drawn = (page: Page) => page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));

/** Focus `selector` in the first frame it can take it, before what opened moves the focus itself. */
export const focusAtOnce = (page: Page, selector: string) => page.evaluate((sel) => {
  const attempt = () => {
    const el = document.querySelector<HTMLElement>(sel);
    el?.focus();
    if (!el || document.activeElement !== el) requestAnimationFrame(attempt);
  };
  requestAnimationFrame(attempt);
}, selector);

/** Open a closed section of the open panel by its name. */
export async function openSection(page: Page, name: string | RegExp) {
  const button = settingsDialog(page).locator('.fold-btn').filter({ has: page.locator('.fold-title', { hasText: name }) }).first();
  if ((await button.getAttribute('aria-expanded')) === 'false') await button.click();
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  // It slides open: a press on what is in it could land beside it.
  await button.evaluate((el) => Promise.all(el.closest('.fold')!.querySelector('.fold-wrap')!.getAnimations().map((a) => a.finished)));
  return button;
}

/** Sign out is at the foot of the list, which on a phone is a screen of its own. */
export async function openSignOut(page: Page) {
  await expect(settingsDialog(page)).toBeVisible();
  const back = settingsDialog(page).getByRole('button', { name: 'All settings' });
  if (await back.isVisible()) await back.click();
  await expect(page.locator('[data-sign-out]')).toBeVisible();
}
