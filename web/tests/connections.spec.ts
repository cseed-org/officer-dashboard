import { test, expect, type Page, type Route } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { settingsDialog } from './settings-helpers';
import { devSignIn, ownerLoginAvailable, THEMES, useTheme } from './helpers';
import { shotsDir } from './shots';

/**
 * Settings › Connections: an owner replaces the Discord bot token, the notification webhook
 * and the Google keys. The server saves each as a secret file and never returns one.
 *
 * The first test runs against the real server, which is read-only unless it was started
 * with MANAGED_SECRETS_DIR pointing at a directory it can write; it handles both. The
 * Google OAuth client is used for the real save because its test checks the format only,
 * so nothing is sent to Google or Discord. The other tests answer the API in the page.
 */
// Synthetic values, assembled from pieces so secret scanners do not take them for real keys.
const CLIENT_ID = ['123456789012-', 'e2econnectionsclient00000000', '.apps.google', 'usercontent.com'].join('');
const CLIENT_SECRET = ['GOC', 'SPX-', 'e2eConnectionsSecret0123456'].join('');
const BOT_TOKEN = ['MTIzNDU2Nzg5MDEyMzQ1Njc4', 'GsYn3T', 'e2eRejectedBotTokenSignature0123456789'].join('.');

const row = (page: Page, name: string) => page.locator(`[data-connection="${name}"]`);

async function openConnections(page: Page) {
  await devSignIn(page, { as: 'owner' }, '/setup#connections');
  await openRows(page);
}
/** The keys are closed sections under Discord and Google in Settings › Connections: open each. */
async function openRows(page: Page) {
  await expect(page.getByRole('heading', { name: 'Discord', exact: true })).toBeVisible();
  await expect(page.locator('[data-connection]')).toHaveCount(4);
  for (const name of ['discord-bot', 'discord-webhook', 'google-oauth', 'google-service-account']) {
    const toggle = row(page, name).locator('.fold-btn');
    if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click();
  }
}

test('an owner manages a key on the Connections section; other officers cannot', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  await openConnections(page);
  for (const [name, label] of [['discord-bot', 'Discord bot'], ['discord-webhook', 'Discord notifications'], ['google-oauth', 'Google OAuth client'], ['google-service-account', 'Google service account']] as const) {
    await expect(row(page, name).locator('.fold-title')).toHaveText(label);
    // Status is a dot plus a written word.
    await expect(row(page, name).locator('[data-connection-state]')).toHaveText(/^(Active|Incomplete|Not set)$/);
    await expect(row(page, name).locator('[data-connection-source]')).toHaveText(/^(Saved in dashboard|Server file|None)$/);
  }
  // The bot and the webhook are rows here, no longer status blocks of their own.
  await expect(page.locator('.fold-title').filter({ hasText: 'Discord bot' })).toHaveCount(1);
  await expect(page.locator('[data-managed="discord-login"]')).toBeVisible();
  await expect(page.locator('[data-managed="discord-bot"], [data-managed="discord-webhook"]')).toHaveCount(0);
  // The webhook row says what it does not change, with the host commands.
  await expect(row(page, 'discord-webhook')).toContainText('Backup and update notifications are sent from the host');
  await expect(row(page, 'discord-webhook')).toContainText('scripts/setup discord connect');

  const oauth = row(page, 'google-oauth');
  const writable = (await page.locator('[data-connections]').getAttribute('data-connections')) === 'writable';
  if (!writable) {
    // An install without the writable directory: read-only, with the commands that add it.
    // One line says so; the commands wait in a closed section.
    await expect(page.locator('[data-connections-status]')).toHaveText('Keys can’t be changed here yet.');
    const setup = page.locator('[data-connections-read-only]').getByRole('button', { name: /^Set up on the server/ });
    await expect(setup).toHaveAttribute('aria-expanded', 'false');
    await expect(page.getByRole('button', { name: 'Copy the command' })).toHaveCount(0);
    await setup.click();
    await expect(page.getByRole('button', { name: 'Copy the command' })).toHaveCount(3);
    await expect(page.locator('[data-connections-read-only]')).toContainText('cannot save keys from the dashboard yet');
    await expect(page.locator('[data-connections-read-only] code')).toHaveText([/git pull/, 'scripts/setup host --yes', /compose\.cloudflare\.yml up -d dashboard/]);
    await expect(oauth.locator('[data-connection-replace]')).toBeDisabled();
    await expect(oauth.locator('[data-connection-remove]')).toBeDisabled();
    const refused = await page.request.put('/api/settings/connections/google-oauth', { data: { values: { clientId: CLIENT_ID, clientSecret: CLIENT_SECRET } } });
    expect(refused.status()).toBe(503);
    expect((await refused.json()).error.message).toContain('On the host');
  } else {
    await expect(page.locator('[data-connections-read-only]')).toHaveCount(0);
    await expect(page.locator('[data-connections-status]')).toHaveText('You can change keys here.');
    try {
      await oauth.locator('[data-connection-replace]').click();
      const form = oauth.locator('[data-connection-form]');
      const secret = form.getByLabel('Client secret');
      // A password field, never pre-filled, that the browser is told not to complete.
      await expect(secret).toHaveAttribute('type', 'password');
      await expect(secret).toHaveAttribute('autocomplete', 'off');
      await expect(secret).toHaveValue('');
      await expect(form.locator('[data-connection-save]')).toBeDisabled();
      await form.getByLabel('Client ID').fill('not-a-client-id');
      // Pasting works: the value arrives through the clipboard, as an owner would bring it.
      await secret.focus();
      await page.evaluate((value) => {
        const data = new DataTransfer();
        data.setData('text/plain', value);
        document.activeElement!.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      }, CLIENT_SECRET);
      if ((await secret.inputValue()) === '') await secret.fill(CLIENT_SECRET); // a synthetic paste event does not insert text in every engine
      await form.locator('[data-connection-save]').click();
      await expect(oauth.locator('[data-connection-note]')).toContainText('not a Google OAuth client ID');
      await form.getByLabel('Client ID').fill(CLIENT_ID);
      await form.locator('[data-connection-test-candidate]').click();
      await expect(oauth.locator('[data-connection-note]')).toContainText('Test passed');
      await expect(oauth.locator('[data-connection-note]')).toContainText('reconnect a Google account');
      await form.locator('[data-connection-save]').click();
      await expect(oauth.locator('[data-connection-note]')).toContainText('Saved and in use');
      await expect(form).toHaveCount(0);
      await expect(oauth.locator('[data-connection-state]')).toHaveText('Active');
      await expect(oauth.locator('[data-connection-source]')).toHaveText('Saved in dashboard');
      await expect(oauth.locator('[data-connection-changed]')).toContainText(' by ');
      await expect(oauth.locator('[data-connection-field="clientId"]')).toHaveText(CLIENT_ID);
      await expect(oauth.locator('[data-connection-field="clientSecret"]')).toHaveText('Saved. Not shown.');
      // The secret is nowhere in the page, and no route returns it, now or after a reload.
      expect(await page.content()).not.toContain(CLIENT_SECRET);
      await page.reload();
      await openRows(page);
      await expect(row(page, 'google-oauth').locator('[data-connection-source]')).toHaveText('Saved in dashboard');
      expect(await page.content()).not.toContain(CLIENT_SECRET);
      for (const path of ['/api/settings/connections', '/api/setup/status', '/api/admin/audit?limit=100']) {
        expect(await (await page.request.get(path)).text(), path).not.toContain(CLIENT_SECRET);
      }
      // It took effect without a restart: Google Calendar is now configured.
      expect((await (await page.request.get('/api/me/calendar')).json()).google.configured).toBe(true);
      await row(page, 'google-oauth').locator('[data-connection-test]').click();
      await expect(row(page, 'google-oauth').locator('[data-connection-note]')).toContainText('Test passed');
      // Remove asks first, then falls back.
      await row(page, 'google-oauth').locator('[data-connection-remove]').click();
      await page.locator('[data-confirm-connection-remove]').click();
      await expect(row(page, 'google-oauth').locator('[data-connection-note]')).toContainText('Removed');
      await expect(row(page, 'google-oauth').locator('[data-connection-source]')).not.toHaveText('Saved in dashboard');
    } finally {
      await page.request.delete('/api/settings/connections/google-oauth');
    }
  }

  // Connections shows the editable key rows to owners only.
  await page.goto('/settings#connections');
  await expect(page.locator('[data-connection]')).toHaveCount(4);

  await devSignIn(page, { as: 'coordinator' }, '/settings#connections');
  await expect(settingsDialog(page).locator('[data-settings-missing="connections"]')).toBeVisible();
  await expect(page.locator('[data-connection], [data-connection-replace]')).toHaveCount(0);
  for (const [method, path] of [['GET', '/api/settings/connections'], ['PUT', '/api/settings/connections/discord-bot'], ['DELETE', '/api/settings/connections/discord-bot'], ['POST', '/api/settings/connections/discord-bot/test']] as const) {
    const res = await page.request.fetch(path, { method, data: method === 'GET' || method === 'DELETE' ? undefined : { values: { token: 'x' } } });
    expect(res.status(), `${method} ${path} as a director`).toBe(403);
  }
});

type Conn = {
  name: string; label: string; purpose: string; note: string; testNote: string; state: string; source: string;
  updatedAt: string | null; updatedBy: string | null; fields: { name: string; label: string; secret: boolean; set: boolean; value: string | null }[];
};

const SAMPLE: Conn[] = [
  { name: 'discord-bot', label: 'Discord bot', purpose: 'Sends invitation links to new officers as Discord direct messages.', note: '', testNote: 'The test asks Discord who the token belongs to. Nothing is sent.',
    state: 'active', source: 'dashboard', updatedAt: '2026-11-30T21:14:00.000Z', updatedBy: 'Lee Park', fields: [{ name: 'token', label: 'Bot token', secret: true, set: true, value: null }] },
  { name: 'discord-webhook', label: 'Discord notifications', purpose: 'Posts purchase request notifications and operational alerts to a Discord channel.',
    note: 'Backup and update notifications are sent from the host and keep using the host\'s webhook file. To set it when there is none, run scripts/setup discord connect on the host. To replace it, run scripts/setup host --yes --rotate discord-webhook-url --rotate backup-discord-webhook-url --secret discord-webhook-url=FILE --secret backup-discord-webhook-url=FILE.',
    testNote: 'The test asks Discord whether the webhook exists. Nothing is posted.', state: 'active', source: 'host', updatedAt: null, updatedBy: null, fields: [{ name: 'url', label: 'Webhook URL', secret: true, set: true, value: null }] },
  { name: 'google-oauth', label: 'Google OAuth client', purpose: 'Lets officers connect Google Calendar, and owners connect the organization calendar and Google Drive.',
    note: 'Google accounts that are already connected stay connected when the client secret is replaced. A different client ID requires each connected account to reconnect; the dashboard asks before saving one.',
    testNote: 'Only the format is checked. Google verifies these values when an account connects: reconnect a Google account to confirm them.', state: 'active', source: 'dashboard', updatedAt: '2026-11-28T18:02:00.000Z', updatedBy: 'Lee Park',
    fields: [{ name: 'clientId', label: 'Client ID', secret: false, set: true, value: CLIENT_ID }, { name: 'clientSecret', label: 'Client secret', secret: true, set: true, value: null }] },
  { name: 'google-service-account', label: 'Google service account', purpose: 'Stores uploaded files in Google Drive when no Google account is connected for Drive.',
    note: 'The Drive root folder ID set here also replaces the folder chosen for a connected Google account.', testNote: 'The test requests one access token from Google with the key. No file is read or written.',
    state: 'unset', source: 'none', updatedAt: null, updatedBy: null, fields: [{ name: 'key', label: 'Key file (JSON)', secret: true, set: false, value: null }, { name: 'driveRootFolderId', label: 'Drive root folder ID', secret: false, set: false, value: null }] },
];

/** Answer the connections API in the page, so states that need Discord can be shown. */
async function mockConnections(page: Page, opts: { writable?: boolean; put?: (route: Route, body: { values: Record<string, string>; force?: boolean }) => Promise<void> } = {}) {
  const writable = opts.writable ?? true;
  await page.route('**/api/settings/connections', (route) =>
    route.fulfill({ json: {
      writable, readOnlyReason: writable ? null : 'This install cannot save keys from the dashboard yet. On the host, as root, run the commands shown, then reload this page.',
      enableCommands: writable ? [] : ['cd <install-dir> && git pull --ff-only', 'scripts/setup host --yes', 'cd server/deploy && docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d dashboard'],
      connections: SAMPLE,
    } }));
  await page.route('**/api/settings/connections/*', async (route) => {
    if (route.request().method() === 'PUT' && opts.put) return opts.put(route, route.request().postDataJSON());
    return route.fallback();
  });
}

test('a failed test refuses the save until the owner chooses Save anyway', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  const token = BOT_TOKEN;
  const bodies: { values: Record<string, string>; force?: boolean }[] = [];
  await mockConnections(page, {
    put: async (route, body) => {
      bodies.push(body);
      if (!body.force) {
        return route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'The test failed, so nothing was saved: Discord rejected the bot token. Reset it in the Developer Portal and paste the new one.',
          details: { reason: 'test_failed', test: { ok: false, message: 'Discord rejected the bot token.' } } } } });
      }
      return route.fulfill({ json: { connection: SAMPLE[0], test: { ok: false, message: 'Discord rejected the bot token. Reset it in the Developer Portal and paste the new one.' }, reconnectRequired: 0 } });
    },
  });
  await openConnections(page);
  const bot = row(page, 'discord-bot');
  await expect(bot.locator('[data-connection-changed]')).toContainText('by Lee Park');
  await expect(bot.locator('[data-connection-field="token"]')).toHaveText('Saved. Not shown.');
  await bot.locator('[data-connection-replace]').click();
  const field = bot.getByLabel('Bot token');
  await expect(field).toHaveAttribute('type', 'password');
  await expect(field).toHaveValue('');
  await expect(bot.locator('[data-connection-force]')).toHaveCount(0);
  await field.fill(token);
  await bot.locator('[data-connection-save]').click();
  await expect(bot.locator('[data-connection-note]')).toContainText('The test failed, so nothing was saved');
  await expect(bot.locator('[data-connection-form]')).toBeVisible(); // still open, value kept for the retry
  await bot.locator('[data-connection-force]').click();
  await expect(bot.locator('[data-connection-note]')).toContainText('Saved and in use, although the test failed');
  await expect(bot.locator('[data-connection-form]')).toHaveCount(0);
  expect(bodies).toEqual([{ values: { token } }, { values: { token }, force: true }]);
  expect(await page.content()).not.toContain(token);
  // Remove asks first, on a row with nothing open under it too (the dialog lives beside the buttons).
  await bot.locator('[data-connection-remove]').click();
  await expect(page.locator(`#connection-discord-bot-remove[open]`)).toBeVisible();
  await page.locator('#connection-discord-bot-remove').getByRole('button', { name: 'Keep' }).click();
  await expect(page.locator('#connection-discord-bot-remove[open]')).toHaveCount(0);
  // Host-file values cannot be removed here, only replaced.
  await expect(row(page, 'discord-webhook').locator('[data-connection-remove]')).toBeDisabled();
  await expect(row(page, 'google-service-account').locator('[data-connection-replace]')).toHaveText('Add');
  await expect(row(page, 'google-service-account').locator('[data-connection-test]')).toBeDisabled();
});

test('a new Discord webhook can be tested before it is saved', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  await mockConnections(page);
  await page.route('**/api/settings/connections/*/test', (route) => route.fulfill({ json: { ok: true, message: 'Discord accepted the webhook. Nothing was posted.' } }));
  await openConnections(page);
  const hook = row(page, 'discord-webhook');
  await hook.locator('[data-connection-replace]').click();
  // Assembled from pieces so secret scanners do not take it for a real address.
  await hook.getByLabel('Webhook URL').fill(['https://discord.example.com/api/webhooks/', '000000/', 'xxxxxxxxxxxxxxxx'].join(''));
  await hook.locator('[data-connection-test-candidate]').click();
  await expect(hook.locator('[data-connection-note]')).toContainText('Test passed');
});

test('removing a client that falls back to another client ID asks before connected accounts must reconnect', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  const urls: string[] = [];
  await mockConnections(page);
  await page.route('**/api/settings/connections/google-oauth*', async (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    urls.push(route.request().url());
    if (!route.request().url().includes('reconnect=true')) {
      return route.fulfill({ status: 409, json: { error: { code: 'conflict',
        message: 'Nothing was changed. 3 connected Google accounts (officers\' calendars, the organization calendar or Drive) were connected through a different OAuth client ID.',
        details: { reason: 'reconnect_required', accounts: 3 } } } });
    }
    return route.fulfill({ json: { connection: { ...SAMPLE[2]!, source: 'host', updatedAt: null, updatedBy: null }, reconnectRequired: 3 } });
  });
  await openConnections(page);
  const oauth = row(page, 'google-oauth');
  await oauth.locator('[data-connection-remove]').click();
  await page.locator('[data-confirm-connection-remove]').click();
  // Refused: the dialog stays open, says why, and offers the explicit choice.
  await expect(page.locator('[data-connection-remove-refused]')).toContainText('3 connected Google accounts');
  await expect(oauth.locator('[data-connection-source]')).toHaveText('Saved in dashboard');
  await page.locator('[data-confirm-connection-remove-reconnect]').click();
  await expect(oauth.locator('[data-connection-note]')).toContainText('3 connected Google accounts must be connected again');
  await expect(oauth.locator('[data-connection-source]')).toHaveText('Server file');
  expect(urls.map((u) => new URL(u).search)).toEqual(['', '?reconnect=true']);
});

test('without a token sealing key the Google client cannot be changed and the page names the commands', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev login requires an unkeyed loopback server');
  await mockConnections(page, {
    put: (route) => route.fulfill({ status: 409, json: { error: { code: 'conflict',
      message: 'Nothing was changed. This install has no token sealing key. On the host, as root, run the commands shown, then change the client here.',
      details: { reason: 'sealing_key_missing', enableCommands: ['cd <install-dir> && git pull --ff-only', 'scripts/setup host --yes', 'docker compose up -d dashboard'] } } } }),
  });
  await openConnections(page);
  const oauth = row(page, 'google-oauth');
  await oauth.locator('[data-connection-replace]').click();
  await oauth.getByLabel('Client secret').fill(CLIENT_SECRET);
  await oauth.locator('[data-connection-save]').click();
  await expect(oauth.locator('[data-connection-note]')).toContainText('no token sealing key');
  await expect(oauth.locator('[data-connection-note]')).toContainText('scripts/setup host --yes');
  await expect(oauth.locator('[data-connection-reconnect]')).toHaveCount(0);
  await expect(oauth.locator('[data-connection-force]')).toHaveCount(0);
});

/** PR screenshots: SHOTS=connections writes tmp/shots/connections/<width>-<theme>-<name>.png. */
for (const theme of THEMES) {
  test(`screenshots (${theme})`, async ({ page }, info) => {
    const out = shotsDir('connections');
    test.skip(!out, 'set SHOTS=1 or SHOTS=connections to write the PR screenshots');
    test.skip(info.project.name === 'tablet', '1440 and 390 only');
    const width = info.project.name === 'phone' ? 390 : 1440;
    mkdirSync(out, { recursive: true });
    const shot = async (name: string) => {
      await page.locator('#discord-connectors').scrollIntoViewIfNeeded();
      await settingsDialog(page).screenshot({ path: resolve(out, `${width}-${theme}-${name}.png`) });
    };
    await useTheme(page, theme);
    await mockConnections(page, {
      put: (route) => route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'The test failed, so nothing was saved: Discord rejected the bot token. Reset it in the Developer Portal and paste the new one.', details: { reason: 'test_failed' } } } }),
    });
    await openConnections(page);
    await shot('1-list');
    const bot = row(page, 'discord-bot');
    await bot.locator('[data-connection-replace]').click();
    await bot.getByLabel('Bot token').fill(BOT_TOKEN);
    await bot.locator('[data-connection-save]').click();
    await expect(bot.locator('[data-connection-force]')).toBeVisible();
    await shot('2-replace-test-failed');
    await page.unrouteAll({ behavior: 'wait' });
    await mockConnections(page, { writable: false });
    await page.reload();
    await expect(page.locator('[data-connections-read-only]')).toBeVisible();
    await shot('3-read-only');
  });
}
