import { expect, test } from '@playwright/test';
import { mockAdvanced } from './advanced-fixtures';
import { THEMES, useTheme } from './helpers';
import { openSection } from './settings-helpers';

for (const configured of [false, true]) for (const theme of THEMES) {
  test(`Google setup uses server redirects and copies them (configured=${configured}, ${theme})`, async ({ page }) => {
    await useTheme(page, theme);
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/settings/drive/status': { redirectUri: 'https://backend.example.org/auth/drive-google/callback', configured, connected: false, email: null,
        needsReconnect: false, rootFolderId: '', rootFromEnv: false, rootReachable: false, rootName: null, sharedDrive: false, canWrite: false, storage: '', usage: null, error: null },
      '/api/settings/org-google/status': { redirectUri: 'https://backend.example.org/auth/org-google/callback', configured, connected: false, email: null, needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
    } });
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text: string) => { (window as any).copiedURI = text; } } });
    });
    await page.goto('/settings#drive');
    const setup = page.locator('[data-google-setup]');
    // Closed until asked for: the two accounts are what people come for.
    await expect(setup.locator('.fold-btn')).toHaveAttribute('aria-expanded', 'false');
    await openSection(page, 'Setup details');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    for (const [key, callback, what] of [['drive', 'drive-google', 'Google Drive'], ['org-calendar', 'org-google', 'club calendar']]) {
      const uri = `https://backend.example.org/auth/${callback}/callback`;
      const line = setup.locator('.scode').filter({ has: page.locator(`[data-google-redirect="${key}"]`) });
      await expect(line.locator('code')).toHaveText(uri);
      await line.getByRole('button', { name: `Copy the ${what} redirect address` }).click();
      await expect.poll(() => page.evaluate(() => (window as any).copiedURI)).toBe(uri);
      await expect(line.getByRole('status')).toHaveText('Copied');
    }
    await expect(setup.getByRole('link', { name: 'Google setup guide' })).toHaveAttribute('href', 'https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/google.md');
    await expect(setup).toContainText('GOOGLE_OAUTH_CLIENT_ID');
    await page.evaluate(() => { Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => { throw new Error('denied'); } } }); });
    const drive = setup.locator('.scode').first();
    await drive.getByRole('button').click();
    await expect(drive.getByRole('status')).toContainText('Select it to copy');
    // One row each, with its one action, and nothing of the setup outside the section.
    for (const panel of ['[data-drive-panel]', '[data-org-google-panel]']) {
      await expect(page.locator(panel).locator('.sr')).toHaveCount(1);
      await expect(page.locator(panel).locator('.btn')).toHaveCount(configured ? 1 : 0);
      await expect(page.locator(panel)).not.toContainText(/GOOGLE_OAUTH|callback/);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
}
