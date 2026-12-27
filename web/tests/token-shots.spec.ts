import { expect, test } from '@playwright/test';
import { devLoginSkipTour, THEMES, useTheme } from './helpers';
import { openSettings, settingsPanel } from './settings-helpers';

// Temporary: the pull request's pictures. A later commit removes this file.
for (const theme of THEMES) {
  test(`token scopes (${theme})`, async ({ page }, info) => {
    test.skip(info.project.name === 'tablet', 'pictures at 390 and 1440 only');
    await useTheme(page, theme);
    await devLoginSkipTour(page, 'owner');
    await openSettings(page, 'service-tokens');
    await settingsPanel(page, 'service-tokens').getByRole('button', { name: 'Create token' }).click();
    const text = page.getByText('own calendar email, for the officer who asks Dobby');
    await expect(text).toBeVisible();
    await text.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await page.waitForTimeout(500);
    await page.screenshot({ path: `test-results/nightly/token-shots/scopes-${page.viewportSize()!.width}-${theme}.png` });
  });
}
