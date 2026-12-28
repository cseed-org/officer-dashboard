import { expect, test, type Page } from '@playwright/test';
import { checkLines, keyHints, stopsBotsText } from '../src/lib/bots';
import type { BotKey, BotView } from '../src/lib/contracts';
import { devSignIn, markTourSeen, overflow, ownerLoginAvailable } from './helpers';
import { openSection, settingsDialog, settingsPanel } from './settings-helpers';
import { shotsDir } from './shots';

/** Settings > Bots: what it says about each bot and its keys. The server's side is in bot_status_test.go. */
const shots = shotsDir('bots');
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const DAY = 24 * 60;

const key = (over: Partial<BotKey> = {}): BotKey => ({
  id: 'k1', name: 'Dobby', prefix: 'cseed_ab12', scopes: ['dobby:read', 'dobby:write'], createdBy: 'Sample Owner', creatorActive: true, creatorAllowed: true,
  createdAt: ago(40 * DAY), lastUsedAt: ago(1), expiresAt: null, revokedAt: null, ...over,
});
const bot = (over: Partial<BotView> = {}): BotView => ({
  bot: 'dobby', state: 'ok', lastSeenAt: ago(1), version: '1.4.0', startedAt: ago(3 * DAY), practiceMode: false,
  checks: ['discord', 'database', 'feed', 'model'].map((name) => ({ name, ok: true })), keyId: 'k1', keys: [key()], ...over,
});
const never = bot({ bot: 'public', state: 'never', lastSeenAt: null, version: null, startedAt: null, practiceMode: null, checks: [], keyId: null, keys: [] });

test.describe('without a browser', () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

  test('a check the bot leaves out is not known yet, never fine', () => {
    const lines = checkLines(bot({ bot: 'public', checks: [{ name: 'discord', ok: true }, { name: 'roles', ok: false }, { name: 'constructor', ok: true }] }));
    expect(lines.map((l) => [l.name, l.ok])).toEqual([
      ['discord', true], ['roles', false], ['constructor', true], ['database', null], ['feed', null], ['officer-channel', null], ['website', null], ['email', null],
    ]);
    expect(lines[2]!.label).toBe('constructor');
    expect(checkLines(bot({ checks: [{ name: 'speech', ok: true }] }))[0]!.label).toBe('Speech to text');
  });

  test('a key says what to do about it, and nothing when it is fine', () => {
    const hints = (over: Partial<BotKey>) => keyHints(bot({ keyId: 'k1', keys: [key(over)] }), key(over)).join(' ');
    const inDays = (n: number) => ago(-n * DAY);
    expect(hints({})).toBe('');
    expect(hints({ expiresAt: inDays(31) })).toBe('');
    expect(hints({ expiresAt: inDays(29) })).toContain('This key ends on');
    expect(hints({ expiresAt: ago(1) })).toMatch(/^This key stopped because it ended on .* Make a new one/);
    expect(hints({ creatorActive: false, creatorAllowed: false })).toContain('stopped because Sample Owner, who made it, is no longer an active officer');
    expect(hints({ revokedAt: ago(1) })).toContain('stopped because it was revoked on');
    expect(hints({ creatorAllowed: false })).toContain('no longer has the permissions');
    expect(hints({ createdAt: ago(364 * DAY) })).toBe('');
    expect(hints({ createdAt: ago(366 * DAY) })).toContain('over a year old');
  });

  test('the question before an account is turned off names the bots that stop', () => {
    expect(stopsBotsText(['dobby'], 'Sam', false)).toBe('Any bot that uses one of their service tokens stops working too.');
    expect(stopsBotsText(undefined, 'Sam', true)).toBe("Couldn't check whether a bot uses a key of theirs.");
    expect(stopsBotsText([], 'Sam', true)).toBe('');
    expect(stopsBotsText(['public'], 'Sam', true)).toMatch(/^The Discord bot stops working at once, because it uses a key that Sam made\./);
    expect(stopsBotsText(['dobby', 'public'], 'Sam', true)).toMatch(/^Dobby and the Discord bot stop working at once, because they use a key/);
  });

  test('the old key is to be revoked only once the bot uses a newer one that can do as much', () => {
    const next = key({ id: 'k2', name: 'Dobby 2027', createdAt: ago(10) });
    const say = (keyId: string, newer: BotKey) => keyHints(bot({ keyId, keys: [newer, key()] }), key()).join(' ');
    expect(say('k2', next)).toBe('The bot uses the newer key “Dobby 2027” now. Revoke this one.');
    expect(say('k1', next)).toBe('');
    expect(say('k2', { ...next, scopes: ['dobby:read'] })).toBe('');
    expect(say('k2', { ...next, creatorAllowed: false })).toBe('');
    expect(say('k2', { ...next, expiresAt: ago(1) })).toBe('');
    // Never the new one.
    expect(keyHints(bot({ keyId: 'k2', keys: [next, key()] }), next)).toEqual([]);
    expect(keyHints(bot({ state: 'offline', keyId: 'k2', keys: [next, key()] }), key())).toEqual([]);
  });
});

async function open(page: Page, bots: BotView[], as = 'coordinator') {
  await page.route('**/api/settings/bots', (r) => r.fulfill({ json: { bots } }));
  await devSignIn(page, { as }, '/settings#bots');
  await markTourSeen(page);
  const panel = settingsPanel(page, 'bots');
  await expect(panel.locator('[data-bot]')).toHaveCount(2);
  return panel;
}

test('a bot that runs, and one that never called', async ({ page }) => {
  const panel = await open(page, [bot({ practiceMode: true }), never]);
  const dobby = panel.locator('[data-bot="dobby"]');
  await expect(dobby.getByRole('heading', { name: 'Dobby' })).toBeVisible();
  await expect(dobby).toContainText('Running');
  await expect(dobby).toContainText('1.4.0');
  await expect(dobby).toContainText('On: it sends no messages');
  await expect(dobby.locator('[data-check="model"]')).toContainText('Works');
  await expect(dobby.locator('[data-bot-key="Dobby"]')).toContainText('In use');
  await expect(dobby.locator('[data-bot-key="Dobby"]')).toContainText('Stops working if Sample Owner leaves.');
  const other = panel.locator('[data-bot="public"]');
  await expect(other).toContainText('Never reported');
  await expect(other.getByRole('link')).toHaveCount(0); // only owners have its settings
  await expect(other).toContainText('No key of its own.');
  await expect(other.locator('[data-check]')).toHaveCount(0);
});

for (const state of ['waiting', 'offline'] as const) {
  test(`${state} shows historical checks and key`, async ({ page }) => {
    const panel = await open(page, [bot({ state }), never]);
    const dobby = panel.locator('[data-bot="dobby"]');
    await expect(dobby).toContainText('When it last reported');
    await expect(dobby.locator('[data-check="discord"] .badge--neutral')).toHaveText('Worked');
    await expect(dobby.locator('[data-bot-key="Dobby"] .badge--neutral')).toHaveText('Last used');
    await expect(dobby.locator('.badge--positive')).toHaveCount(0);
  });
}

test('offline, a failed check, and what to do about keys', async ({ page }) => {
  const theirs: BotKey = { ...key(), scopes: ['bot:launchpad-roles'] };
  const panel = await open(page, [
    bot({ state: 'degraded', checks: [{ name: 'discord', ok: true }, { name: 'database', ok: true }, { name: 'model', ok: false }], keyId: 'k2',
      keys: [key({ id: 'k2', name: 'Dobby 2027', prefix: 'cseed_cd34', createdAt: ago(10) }), key({ lastUsedAt: ago(12) })] }),
    bot({ bot: 'public', state: 'offline', lastSeenAt: ago(42), version: '0.9.2', checks: [{ name: 'discord', ok: true }, { name: 'officer-channel', ok: true }],
      keyId: 'k3', keys: [{ ...theirs, id: 'k3', name: 'Discord bot', lastUsedAt: ago(42), creatorActive: false, creatorAllowed: false, revokedAt: ago(42) }] }),
  ]);
  const dobby = panel.locator('[data-bot="dobby"]');
  await expect(dobby).toContainText('Running, with a problem');
  await expect(dobby.locator('[data-check="model"]')).toContainText('Doesn’t work');
  await expect(dobby.locator('[data-check="feed"]')).toContainText('Not known yet');
  await expect(dobby.locator('[data-bot-key="Dobby"]')).toContainText('Revoke this one.');
  await expect(dobby.locator('[data-bot-key="Dobby 2027"]')).toContainText('In use');
  const other = panel.locator('[data-bot="public"]');
  await expect(other).toContainText('Offline');
  await expect(other.locator('[data-bot-key="Discord bot"]')).toContainText('This key stopped because Sample Owner, who made it, is no longer an active officer.');
  await expect(other.locator('[data-bot-key="Discord bot"]')).toContainText('Stopped');
  await openSection(page, 'Replace a key');
  await expect(panel.locator('.bot-steps > li')).toHaveCount(4);
  expect(await overflow(page)).toEqual([]);
  if (shots) {
    for (const [w, h] of [[1440, 900], [390, 844]] as const) for (const colorScheme of ['light', 'dark'] as const) {
      await page.setViewportSize({ width: w, height: h });
      await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
      await panel.locator('[data-bot="dobby"]').scrollIntoViewIfNeeded();
      await page.screenshot({ path: `${shots}/${w}-${colorScheme}.png` });
      await panel.locator('[data-replace-key]').scrollIntoViewIfNeeded();
      await page.screenshot({ path: `${shots}/${w}-${colorScheme}-end.png` });
    }
  }
});

test('step one leads to a new service token, and one token can’t be for a bot and something else', async ({ page }) => {
  const panel = await open(page, [bot(), never]);
  await openSection(page, 'Replace a key');
  await panel.getByRole('link', { name: 'Service tokens' }).first().click();
  const tokens = settingsPanel(page, 'service-tokens');
  await expect(tokens).toBeVisible();
  const refused = await page.request.post('/api/admin/tokens', { data: { name: 'Mixed', scopes: ['dobby:read', 'ingest:luma'], expiresInDays: 1 } });
  expect(refused.status()).toBe(400);
  expect(await refused.text()).toContain("can't hold other permissions");
});

test('an officer without Audit log and tokens has no Bots panel, and the server refuses', async ({ page }) => {
  await devSignIn(page, { as: 'officer' }, '/settings');
  await expect(settingsDialog(page).locator('.st-list [data-panel="profile"]')).toHaveCount(1);
  await expect(settingsDialog(page).locator('.st-list [data-panel="bots"]')).toHaveCount(0);
  expect((await page.request.get('/api/settings/bots')).status()).toBe(403);
});

test('an owner gets from the Discord bot’s state to its settings', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  const panel = await open(page, [bot(), never], 'owner');
  await panel.locator('[data-bot="public"]').getByRole('link', { name: 'Settings › Discord bot' }).click();
  await expect(settingsPanel(page, 'bot-settings')).toBeVisible();
});
