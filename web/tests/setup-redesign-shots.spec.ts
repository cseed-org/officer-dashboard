import { expect, test, type Page } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { devLogin, devSignIn, openDialog, ownerLoginAvailable, settle, THEMES, useTheme } from './helpers';
import { ORG, OWNER_EMAIL, restoreInstall, type ClubBefore } from './org-setup-helpers';

/**
 * PR screenshots of the setup redesign: SETUP_SHOTS=1 writes
 * docs/evidence/setup-redesign/<width>-<theme>-<name>.png for every step of organization
 * setup, every step of officer onboarding, the invite form and Connections, at 1440 and
 * 390 px, light and dark. The behaviour is tested in org-setup.spec.ts, onboarding-v09.spec.ts,
 * officers.spec.ts and connections.spec.ts; this file only takes pictures.
 */
test.skip(!process.env.SETUP_SHOTS, 'set SETUP_SHOTS=1 to write the PR screenshots');
test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');

const OUT = resolve(dirname(fileURLToPath(import.meta.url)), '../../docs/evidence/setup-redesign');
const TEAM = 'Outreach';

/** The setup screens scroll inside a fixed shell: let the page grow for the picture, then put it back. */
async function fullShot(page: Page, path: string) {
  const dialog = await openDialog(page).count();
  const style = dialog ? null : await page.addStyleTag({ content: '.onb{position:static !important;overflow:visible !important;min-height:100vh;width:100vw}.bare-main{display:block !important;padding:0 !important}.onb-main{overflow:visible !important}.onb *{animation:none !important}' });
  await page.waitForTimeout(350);
  await page.screenshot({ path, fullPage: !dialog });
  await style?.evaluate((el) => (el as Element).remove());
}

// Synthetic values, assembled from pieces so secret scanners do not take them for real keys.
const CLIENT_ID = ['123456789012-', 'shotsconnectionsclient000000', '.apps.google', 'usercontent.com'].join('');
const CONNECTIONS = [
  { name: 'discord-bot', label: 'Discord bot', purpose: 'Sends invitation links to new officers as Discord direct messages.', note: '', testNote: 'The test asks Discord who the token belongs to. Nothing is sent.',
    state: 'active', source: 'dashboard', updatedAt: '2026-11-30T21:14:00.000Z', updatedBy: 'Lee Park', fields: [{ name: 'token', label: 'Bot token', secret: true, set: true, value: null }] },
  { name: 'discord-webhook', label: 'Discord notifications', purpose: 'Posts purchase request notifications and operational alerts to a Discord channel.', note: '',
    testNote: 'The test asks Discord whether the webhook exists. Nothing is posted.', state: 'active', source: 'host', updatedAt: null, updatedBy: null, fields: [{ name: 'url', label: 'Webhook URL', secret: true, set: true, value: null }] },
  { name: 'google-oauth', label: 'Google OAuth client', purpose: 'Lets officers connect Google Calendar, and owners connect the organization calendar and Google Drive.', note: '',
    testNote: 'Only the format is checked. Google verifies these values when an account connects.', state: 'active', source: 'dashboard', updatedAt: '2026-11-28T18:02:00.000Z', updatedBy: 'Lee Park',
    fields: [{ name: 'clientId', label: 'Client ID', secret: false, set: true, value: CLIENT_ID }, { name: 'clientSecret', label: 'Client secret', secret: true, set: true, value: null }] },
  { name: 'google-service-account', label: 'Google service account', purpose: 'Stores uploaded files in Google Drive when no Google account is connected for Drive.', note: '',
    testNote: 'The test requests one access token from Google with the key. No file is read or written.', state: 'unset', source: 'none', updatedAt: null, updatedBy: null,
    fields: [{ name: 'key', label: 'Key file (JSON)', secret: true, set: false, value: null }, { name: 'driveRootFolderId', label: 'Drive root folder ID', secret: false, set: false, value: null }] },
];
async function mockConnections(page: Page) {
  await page.route('**/api/settings/connections', (route) => route.fulfill({ json: { writable: true, readOnlyReason: null, enableCommands: [], connections: CONNECTIONS } }));
  await page.route('**/api/settings/connections/*/test', (route) => route.fulfill({ json: { ok: true, message: 'Discord accepted the webhook. Nothing was posted.' } }));
}

for (const theme of THEMES) {
  test(`screenshots (${theme})`, async ({ page }, info) => {
    test.skip(info.project.name === 'tablet', '1440 and 390 only');
    test.setTimeout(300_000);
    const width = info.project.name === 'phone' ? 390 : 1440;
    mkdirSync(OUT, { recursive: true });
    const shot = (name: string) => fullShot(page, resolve(OUT, `${width}-${theme}-${name}.png`));
    const next = page.locator('[data-onb-next]');
    const n = `${width === 390 ? 1 : 2}${theme === 'light' ? 1 : 2}`;
    const invitee = `10000000000000088${n.slice(-1)}${width === 390 ? 1 : 2}`.slice(0, 18).padEnd(18, '0');
    const officer = `9${String(Date.now()).padStart(13, '0')}${n}00`.slice(0, 18);
    await useTheme(page, theme);
    await page.emulateMedia({ colorScheme: theme });

    await devSignIn(page, { as: 'owner' });
    const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
    try {
      // ── Organization setup ──
      await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
      await mockConnections(page);
      await settle(page);
      await expect(page.locator('#step-title')).toHaveText('Organization');
      await page.locator('#org-orgName').fill(ORG);
      await page.locator('#org-location').fill('Austin, TX');
      await page.locator('#org-clubTimezone').fill('America/Chicago');
      await page.locator('#org-signInEmail').fill(OWNER_EMAIL);
      await shot('wizard-1-organization');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Teams');
      await page.locator('#team-new').fill(TEAM);
      await page.locator('[data-team-add]').click();
      await expect(page.locator(`[data-team="${TEAM}"]`)).toBeVisible();
      await shot('wizard-2-teams');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Connections');
      await expect(page.locator('[data-connection]')).toHaveCount(4);
      await expect(page.locator('[data-managed-on-server]')).toBeVisible();
      await shot('wizard-3-connections');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Review');
      await expect(page.locator('[data-install-steps]')).toBeVisible();
      await expect(page.locator('[data-org-summary-connections]')).toBeVisible();
      await shot('wizard-4-review');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Invite officers');
      await shot('wizard-5-invite');
      await page.locator('[data-org-invite]').click();
      const dialog = openDialog(page);
      await dialog.locator('#inv-name').fill('Jordan Okafor');
      await dialog.locator('#inv-discord').fill(invitee);
      await dialog.locator('[data-invite-school-email]').fill(`jordan.okafor.${n}@example.org`);
      await dialog.locator('#inv-team').getByLabel('Events', { exact: true }).check();
      await dialog.locator('#inv-team').getByLabel(TEAM, { exact: true }).check();
      await shot('invite-form');
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.locator('[data-invite-link] code')).toBeVisible();
      await shot('invite-form-sent');
      await dialog.getByRole('button', { name: 'Done' }).click();
      await expect(page.locator('[data-org-invites] tbody tr')).toHaveCount(1);
      await shot('wizard-5-invite-sent');
      await page.locator('[data-onb-back]').click();
      await expect(page.locator('#step-title')).toHaveText('Review');
      await shot('wizard-4-review-after-finish');

      // ── Connections on the Setup page ──
      await page.unrouteAll({ behavior: 'wait' });
      await restoreInstall(page.request, before, { discordIds: [invitee], teams: [TEAM] });
      await mockConnections(page);
      await devSignIn(page, { as: 'owner' }, '/setup#connections');
      await expect(page.locator('[data-connection]')).toHaveCount(4);
      await expect(page.locator('[data-install-steps]')).toBeVisible();
      const section = page.locator('section[aria-labelledby="connections"]');
      await section.scrollIntoViewIfNeeded();
      await section.screenshot({ path: resolve(OUT, `${width}-${theme}-connections-1-list.png`) });
      const hook = page.locator('[data-connection="discord-webhook"]');
      await hook.locator('[data-connection-replace]').click();
      await hook.getByLabel('Webhook URL').fill(['https://discord.example.com/api/webhooks/', '000000/', 'xxxxxxxxxxxxxxxx'].join(''));
      await hook.locator('[data-connection-test-candidate]').click();
      await expect(hook.locator('[data-connection-note]')).toContainText('Test passed');
      await section.screenshot({ path: resolve(OUT, `${width}-${theme}-connections-2-replace.png`) });
      await page.screenshot({ path: resolve(OUT, `${width}-${theme}-setup-page.png`), fullPage: true });
      await page.unrouteAll({ behavior: 'wait' });

      // ── The invite form on the Officers page, with its validation ──
      await devLogin(page, 'coordinator');
      await page.goto('/officers');
      await settle(page);
      await page.locator('[data-open-invite]').click();
      await openDialog(page).locator('[data-send-invite]').click();
      await expect(openDialog(page).locator('#inv-name-error')).toBeVisible();
      await shot('invite-form-officers-required');
      await openDialog(page).getByRole('button', { name: 'Cancel' }).click();

      // ── Officer onboarding ──
      const made = await page.request.post('/api/invites', { data: { name: 'Robin Park', discordId: officer, schoolEmail: `robin.park.${officer}@example.org`, subteamIds: ['team-events'], method: 'link' } });
      expect(made.ok()).toBe(true);
      await page.goto('about:blank');
      await page.context().clearCookies();
      await devSignIn(page, { discord: officer });
      await expect(page.locator('.wi')).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(page.locator('.wi')).toHaveCount(0, { timeout: 5000 });
      await expect(page.locator('#step-title')).toHaveText('Your details');
      await shot('onboarding-1-required');
      await page.fill('#pf-phone', '+1 512 555 0142');
      await page.selectOption('#pf-month', '04');
      await page.selectOption('#pf-day', '21');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('About you');
      await page.fill('#pf-pronouns', 'they/them');
      await shot('onboarding-2-about');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Your role');
      await page.fill('#pf-title', 'Outreach lead');
      await shot('onboarding-3-role');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Calendar');
      await settle(page);
      await shot('onboarding-4-calendar');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Home widgets');
      await shot('onboarding-5-widgets');
      await next.click();
      await expect(page.locator('#step-title')).toHaveText('Review');
      await shot('onboarding-6-review');
    } finally {
      await page.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {});
      await devSignIn(page, { as: 'owner' }).catch(() => {});
      await restoreInstall(page.request, before, { discordIds: [invitee], teams: [TEAM] });
    }
  });
}
