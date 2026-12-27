import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import { answer, openFilters } from './helpers';
import { mockAdvanced } from './advanced-fixtures';
import { shotsDir } from './shots';
import { openSection, openSettings, settingsDialog, settingsPanel } from './settings-helpers';

const CLUB = { orgName: 'Sample club', clubTimezone: 'UTC', location: 'Seattle', websiteUrl: 'https://old.example/web', notionUrl: 'https://old.example/notion', driveUrl: 'https://old.example/drive', websiteIcon: '', notionIcon: '', driveIcon: '' };

test('saving club links sends only the link that changed', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/club/settings': CLUB } });
  const sent: unknown[] = [];
  await page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    sent.push(route.request().postDataJSON());
    // Someone else has changed the website since this panel opened.
    await route.fulfill({ json: { ...CLUB, websiteUrl: 'https://new.example/web', ...route.request().postDataJSON() } });
  });
  await page.goto('/settings#club-links');
  const panel = settingsPanel(page, 'club-links');
  await panel.getByLabel('Notion', { exact: true }).fill('https://new.example/notion');
  await settingsDialog(page).locator('[data-settings-bar]').getByRole('button', { name: 'Save' }).click();
  await expect(panel.getByLabel('Club website', { exact: true })).toHaveValue('https://new.example/web');
  expect(sent).toEqual([{ notionUrl: 'https://new.example/notion' }]);
});

test('saving club details sends only the field that changed', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/club/settings': CLUB } });
  const sent: unknown[] = [];
  await page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    sent.push(route.request().postDataJSON());
    await route.fulfill({ json: { ...CLUB, ...route.request().postDataJSON() } });
  });
  await page.goto('/settings#organization');
  const location = settingsPanel(page, 'organization').getByLabel('Club location');
  await expect(location).toHaveValue('Seattle');
  await location.fill('Tacoma');
  const bar = settingsDialog(page).locator('[data-settings-bar]');
  await bar.getByRole('button', { name: 'Save' }).click();
  await expect(bar).toHaveCount(0);
  expect(sent).toEqual([{ location: 'Tacoma' }]);
});

test('without a clipboard, copying in Settings says to select the text', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  // As on a plain http address.
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined }));
  await mockAdvanced(page, 'owner', { overrides: { '/api/admin/tokens': { tokens: [] } } });
  await page.goto('/settings#drive');
  await openSection(page, 'Setup details');
  const line = settingsDialog(page).locator('.scode').first();
  await line.getByRole('button').click();
  await expect(line.getByRole('status')).toHaveText('Select it to copy');

  const token = { id: 't1', name: 'Scraper', prefix: 'cseed_abcdef', scopes: ['ingest:luma'], createdBy: { id: 'test', name: 'Sample officer', avatarUrl: null }, createdAt: '2026-12-01T18:00:00.000Z', lastUsedAt: null, expiresAt: null, revokedAt: null };
  await page.route('**/api/admin/tokens', (route) => route.request().method() === 'POST' ? route.fulfill({ json: { token, plaintext: 'cseed_sample-token-for-the-test' } }) : route.fallback());
  const panel = await openSettings(page, 'service-tokens');
  await panel.locator('[data-admin-create]').click();
  const drawer = page.locator('#create-token[open]');
  await drawer.getByLabel('Name', { exact: true }).fill('Scraper');
  await drawer.getByRole('checkbox', { name: /ingest:luma/ }).check();
  await drawer.getByRole('button', { name: 'Create token' }).click();
  await panel.getByRole('button', { name: 'Copy', exact: true }).click();
  await expect(panel.getByText('Select it to copy')).toBeVisible();
  expect(errors).toEqual([]);
});

test('the Luma key: removing asks first, and a failed save keeps what was pasted', async ({ page }) => {
  const settings = { plan: 'plus', effectivePlan: 'plus', planReason: 'chosen', keySaved: true, keySavedAt: 1764612000000, keyFromHost: false, canSaveKey: true, webhookRegistered: false, webhookUrl: 'https://officers.example/api/hooks/luma', updatedAt: null, updatedBy: null };
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/luma': { settings } } });
  const calls: string[] = [];
  await page.route('**/api/settings/luma/key', (route) => {
    calls.push(route.request().method());
    return route.fulfill(route.request().method() === 'PUT' && calls.length === 1
      ? { status: 500, json: { error: { code: 'internal', message: 'Operation failed' } } }
      : { json: { settings } });
  });
  await page.goto('/settings#luma');
  const panel = settingsPanel(page, 'luma');
  const key = panel.getByLabel('Luma API key');
  await key.fill('pasted-key');
  await panel.getByRole('button', { name: 'Replace key' }).click();
  await expect(panel.locator('[data-luma-settings-note]')).toHaveText('Operation failed');
  await expect(key).toHaveValue('pasted-key');
  await panel.getByRole('button', { name: 'Replace key' }).click();
  await expect(key).toHaveValue('');

  await panel.getByRole('button', { name: 'Remove key' }).click();
  await answer(page, false);
  expect(calls).toEqual(['PUT', 'PUT']);
  await panel.getByRole('button', { name: 'Remove key' }).click();
  await answer(page);
  await expect(panel.locator('[data-luma-settings-note]')).toHaveText('Key removed.');
  expect(calls).toEqual(['PUT', 'PUT', 'DELETE']);
});

test('the audit log lists a group of records, and a new "What" clears who and action', async ({ page }) => {
  const entry = (id: string, name: string, action: string, entityType: string) => ({ id, actor: { id: name, name, avatarUrl: null }, actorTokenName: null, actorAgentName: null, action, entityType, entityId: id, before: null, after: null, createdAt: '2026-12-01T18:00:00.000Z' });
  await mockAdvanced(page, 'owner', { overrides: { '/api/admin/audit': { items: [entry('a', 'Priya Shah', 'prefs.updated', 'user_prefs'), entry('b', 'Sam Lee', 'budget.replaced', 'budget')], nextCursor: null } } });
  const asked: (string | null)[] = [];
  await page.route('**/api/admin/audit?*', (route) => {
    const type = new URL(route.request().url()).searchParams.get('entityType');
    asked.push(type);
    return type ? route.fulfill({ json: { items: [entry('c', 'Kim Park', 'connection.saved', 'connection')], nextCursor: null } }) : route.fallback();
  });
  await page.goto('/settings#audit-log');
  const panel = settingsPanel(page, 'audit-log');
  await openFilters(page);
  await panel.getByLabel('Who').selectOption('Priya Shah');
  await panel.getByLabel('Action').selectOption({ index: 1 });
  await panel.getByLabel('What').selectOption('Connections');
  await expect(panel.locator('.audit-row')).toHaveCount(1);
  await expect(panel.locator('.audit-row')).toContainText('Kim Park');
  await expect(panel.getByLabel('Who')).toHaveValue('');
  await expect(panel.getByLabel('Action')).toHaveValue('');
  expect(asked.at(-1)?.split(',')).toContain('drive_google_account');
});

for (const theme of ['light', 'dark'] as const) {
  test(`a change by a token for an officer names both, in the audit log and on Home (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('cseed-theme', t), theme);
    const now = new Date().toISOString();
    const entry = (id: string, action: string, entityType: string, over = {}) => ({ id, actor: { id: 'p', name: 'Priya Shah', avatarUrl: null }, actorTokenName: 'Dobby', actorAgentName: null, action, entityType, entityId: id, before: null, after: { title: 'Poster paper' }, createdAt: now, ...over });
    await mockAdvanced(page, 'owner', { overrides: {
      '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: 'America/Los_Angeles', widgetLayout: [{ id: 'activity', size: '2x1' }] },
      '/api/admin/audit': { items: [entry('a', 'request.submitted', 'purchase_request'), entry('b', 'request.approved', 'purchase_request', { actorTokenName: null }), entry('c', 'design_request.created', 'design_request')], nextCursor: null },
    } });
    await page.goto('/settings#audit-log');
    const rows = settingsPanel(page, 'audit-log').locator('.audit-row');
    const who = rows.locator('.sl-l > b');
    await expect(who).toHaveText(['Priya Shah via token “Dobby”', 'Priya Shah', 'Priya Shah via token “Dobby”']);
    // Read whole, at every width: not cut off, and inside the page.
    for (const name of await who.all()) {
      expect(await name.evaluate((el) => {
        const text = document.createRange();
        text.selectNodeContents(el);
        const row = el.closest('.sl-m')!.getBoundingClientRect();
        return [...text.getClientRects()].every((r) => r.left >= row.left - 1 && r.right <= Math.min(row.right, innerWidth) + 1);
      })).toBe(true);
    }
    const shots = shotsDir('audit-token');
    const width = page.viewportSize()!.width;
    if (shots) await page.screenshot({ path: join(shots, `audit-log-${width}-${theme}.png`), animations: 'disabled' });

    await page.goto('/');
    const card = page.locator('[data-block="activity"]');
    const name = card.locator('.row-title b').first();
    await expect(name).toHaveText('Priya Shah via token “Dobby”');
    // The line may end early, but not before the names do.
    expect(await name.evaluate((el) => el.getBoundingClientRect().right <= el.closest('.row-title')!.getBoundingClientRect().right + 1)).toBe(true);
    if (shots) await card.screenshot({ path: join(shots, `home-${width}-${theme}.png`), animations: 'disabled' });
  });
}

test('the audit log names yesterday on the evening the clocks go back', async ({ page }) => {
  // 23:30 on November 1, a day of 25 hours.
  await page.clock.setFixedTime('2026-11-02T07:30:00.000Z');
  const entry = { id: 'a', actor: { id: 'p', name: 'Priya Shah', avatarUrl: null }, actorTokenName: null, actorAgentName: null, action: 'prefs.updated', entityType: 'user_prefs', entityId: 'p', before: null, after: null, createdAt: '2026-10-31T19:00:00.000Z' };
  await mockAdvanced(page, 'owner', { overrides: {
    '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: 'America/Los_Angeles', widgetLayout: [] },
    '/api/admin/audit': { items: [entry], nextCursor: null },
  } });
  await page.goto('/settings#audit-log');
  await expect(page.locator('[data-audit-day="Oct 31, 2026"] h3')).toHaveText('Yesterday');
});

test('the Discord message about a member removal is under Members', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/discord-messages': { messages: [
    { id: 'member-removal-unfinished', label: 'Member removal not finished', description: 'A member removal isn’t finished.', destination: 'channel', enabled: true, sensitive: true, warning: 'Finish it.' },
  ] } } });
  await page.goto('/settings#discord');
  await expect(page.locator('[data-discord-topic]')).toHaveAttribute('data-discord-topic', 'Members');
});

test('a Luma webhook that could not be replaced says so, and can be registered again', async ({ page }) => {
  const settings = { plan: 'plus', effectivePlan: 'plus', planReason: 'chosen', keySaved: true, keySavedAt: 1764612000000, keyFromHost: false, canSaveKey: true, webhookRegistered: true, webhookUrl: 'https://officers.example/api/hooks/luma', updatedAt: null, updatedBy: null };
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/luma': { settings } } });
  let calls = 0;
  await page.route('**/api/settings/luma/webhook', (route) => {
    settings.webhookRegistered = ++calls > 1;
    return route.fulfill(calls === 1 ? { status: 502, json: { error: { code: 'internal', message: 'Luma refused the webhook' } } } : { json: { settings } });
  });
  await page.goto('/settings#luma');
  const panel = settingsPanel(page, 'luma');
  await panel.getByRole('button', { name: 'Register again' }).click();
  await expect(panel.locator('[data-luma-settings-note]')).toHaveText('Luma refused the webhook');
  await expect(panel.locator('[data-luma-webhook-state]')).toContainText('Not registered');
  await panel.getByRole('button', { name: 'Register webhook' }).click();
  await expect(panel.locator('[data-luma-webhook-state]')).toContainText('Registered: ');
});

test('the Luma key is an owner’s to change; Manage connections still tests it', async ({ page }) => {
  const settings = { plan: 'plus', effectivePlan: 'plus', planReason: 'chosen', keySaved: true, keySavedAt: 1764612000000, keyFromHost: false, canSaveKey: true, webhookRegistered: false, webhookUrl: 'https://officers.example/api/hooks/luma', updatedAt: null, updatedBy: null };
  await mockAdvanced(page, 'manager', { overrides: { '/api/settings/luma': { settings } } });
  await page.goto('/settings#luma');
  const panel = settingsPanel(page, 'luma');
  await expect(panel.getByRole('button', { name: 'Test', exact: true })).toBeEnabled();
  await expect(panel.getByText('Only an owner can change the key.')).toBeVisible();
  await expect(panel.getByLabel('Luma API key')).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Remove key' })).toHaveCount(0);
});
