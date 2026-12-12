import { expect, test } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { THEMES, useTheme } from './helpers';
import { openSettings } from './settings-helpers';
import { ACCESS_SYNC, INTEGRATIONS, mockAdvanced, STEPS } from './advanced-fixtures';

/**
 * PR screenshots of Settings' server panels: ADVANCED_SHOTS=<directory> writes
 * <width>-<theme>-<panel>.png for each, at 1440 and 390 px, light and dark,
 * with the API answered in the page (advanced-fixtures.ts). Behaviour is tested in
 * settings-sections.spec.ts; this file only takes pictures.
 */
const OUT = process.env.ADVANCED_SHOTS;
test.skip(!OUT, 'set ADVANCED_SHOTS=<directory> to write the PR screenshots');

for (const width of [1440, 390]) {
  for (const theme of THEMES) {
    test(`server panels at ${width} px, ${theme}`, async ({ page }, info) => {
      test.skip(info.project.name !== 'desktop', 'one project takes every picture');
      mkdirSync(resolve(OUT!), { recursive: true });
      await useTheme(page, theme);
      await page.setViewportSize({ width, height: 900 });
      await mockAdvanced(page, 'owner');
      await page.goto('/settings#connections');
      await expect(page.locator('[data-connection]').first()).toBeVisible();
      for (const id of ['connections', 'google-accounts', 'backups', 'install-steps', 'sign-in-list']) {
        await openSettings(page, id);
        await page.waitForTimeout(500);
        await page.screenshot({ path: resolve(OUT!, `${width}-${theme}-${id}.png`), animations: 'disabled' });
      }
    });
  }
}

/** What needs attention: a broken Drive, overdue backups, a paused sync whose token expires soon. */
for (const width of [1440, 390]) for (const theme of THEMES) {
  test(`Connections needing attention at ${width} px, ${theme}`, async ({ page }, info) => {
    test.skip(info.project.name !== 'desktop', 'one project takes every picture');
    mkdirSync(resolve(OUT!), { recursive: true });
    await useTheme(page, theme);
    await page.setViewportSize({ width, height: 900 });
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/setup/status': {
        integrations: INTEGRATIONS.map((i) => (i.key === 'drive' ? { ...i, state: 'error', detail: 'Google Drive access expired or was revoked. Reconnect below.' } : i)),
        steps: STEPS.map((s) => (s.key === 'backups' ? { ...s, state: 'todo', detail: 'No backup has succeeded yet.' } : s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused after repeated failures.' } : s)),
      },
      '/api/admin/access-sync': { ...ACCESS_SYNC, configured: true, started: true, paused: true, pausedReason: 'owner', canManage: true, groupId: 'g1', groupName: 'Officers (dashboard)',
        token: { status: 'active', expiresOn: '2026-12-15T00:00:00.000Z', expiringSoon: true, error: null } },
    } });
    await page.goto('/settings#connections');
    await expect(page.locator('[data-needs-attention]')).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: resolve(OUT!, `${width}-${theme}-attention.png`), animations: 'disabled' });
    await openSettings(page, 'sign-in-list');
    await page.waitForTimeout(500);
    await page.screenshot({ path: resolve(OUT!, `${width}-${theme}-cloudflare.png`), animations: 'disabled' });
    // Officers: the one red line that links here.
    await page.route('**/api/officers', (r) => r.fulfill({ json: { officers: [], subteams: [], canManage: true, canChangeRoles: true } }));
    await page.route('**/api/invites', (r) => r.fulfill({ json: { invites: [], dmConfigured: false, accessSync: true } }));
    await page.route('**/api/contacts*', (r) => r.fulfill({ json: { items: [] } }));
    await page.goto('/officers');
    await expect(page.locator('[data-access-sync-attention]')).toBeVisible();
    await page.waitForTimeout(400);
    await page.screenshot({ path: resolve(OUT!, `${width}-${theme}-officers.png`), animations: 'disabled' });
  });
}
