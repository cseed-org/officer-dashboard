import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { test, expect } from '@playwright/test';
import { mockAdvanced } from './advanced-fixtures';
import { useTheme } from './helpers';
import { openSection } from './settings-helpers';

const out = process.env.GOOGLE_SHOTS;
test.skip(!out, 'set GOOGLE_SHOTS for PR captures');
for (const width of [1440, 390]) for (const theme of ['light', 'dark'] as const) {
  test(`Drive setup ${width} ${theme}`, async ({ page }, info) => {
    test.skip(info.project.name !== 'desktop', 'capture each size once');
    await page.setViewportSize({ width, height: 900 });
    await useTheme(page, theme);
    await mockAdvanced(page, 'owner');
    await page.goto('/settings#drive');
    const panel = page.locator('[data-google-accounts]');
    await openSection(page, 'Setup details');
    await expect(panel.locator('[data-google-redirect="drive"]')).toHaveText('https://officers.cseed.co/auth/drive-google/callback');
    await panel.scrollIntoViewIfNeeded();
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    mkdirSync(resolve(out!), { recursive: true });
    await panel.screenshot({ path: resolve(out!, `drive-${width}-${theme}.png`), animations: 'disabled' });
  });
}
