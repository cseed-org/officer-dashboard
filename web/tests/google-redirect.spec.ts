import { expect, test } from '@playwright/test';
import { mockAdvanced } from './advanced-fixtures';

for (const configured of [false, true]) {
  test(`Google setup uses server redirects and copies them (configured=${configured})`, async ({ page }) => {
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/settings/drive/status': { redirectUri: 'https://backend.example.org/auth/drive-google/callback', configured, connected: false, email: null,
        needsReconnect: false, rootFolderId: '', rootFromEnv: false, rootReachable: false, rootName: null, sharedDrive: false, canWrite: false, storage: '', usage: null, error: null },
      '/api/settings/org-google/status': { redirectUri: 'https://backend.example.org/auth/org-google/callback', configured, connected: false, email: null, needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
    } });
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text: string) => { (window as any).copiedURI = text; } } });
    });
    await page.goto('/settings#drive');
    for (const [selector, callback] of [['[data-drive-panel]', 'drive-google'], ['[data-org-google-panel]', 'org-google']]) {
      const panel = page.locator(selector!);
      const uri = `https://backend.example.org/auth/${callback}/callback`;
      const setup = panel.locator('[data-google-redirect]');
      await expect(setup.locator('code')).toHaveText(uri);
      await setup.getByRole('button', { name: 'Copy redirect URI' }).click();
      await expect.poll(() => page.evaluate(() => (window as any).copiedURI)).toBe(uri);
      await expect(setup.getByRole('status')).toHaveText('Redirect URI copied.');
      await expect(setup.getByRole('link', { name: 'Google setup guide' })).toHaveAttribute('href', 'https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/google.md');
    }
    await page.evaluate(() => { Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => { throw new Error('denied'); } } }); });
    const drive = page.locator('[data-drive-panel] [data-google-redirect]');
    await drive.getByRole('button', { name: 'Copy redirect URI' }).click();
    await expect(drive.getByRole('status')).toContainText('Could not copy');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
}
