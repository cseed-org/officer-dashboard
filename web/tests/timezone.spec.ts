import { expect, test, type Page } from '@playwright/test';
import { devSignIn, fillWhen, overflow, settle } from './helpers';
import { openSettings, settingsDialog } from './settings-helpers';

const save = (page: Page) => page.locator('[data-settings-bar]').getByRole('button', { name: 'Save', exact: true }).click();
/** Settings stays on a panel until its save is done. */
const saved = (page: Page) => expect(page.locator('[data-settings-bar]')).toHaveCount(0);
/** The radio sits under its picture, so press the name as a person does. */
const pickTheme = (page: Page, theme: 'light' | 'dark') => page.locator('label', { has: page.locator(`input[name=theme][value=${theme}]`) }).click();

/** Other specs share these two people and the club: put their zones back, also after a failure. */
test.afterEach(async ({ page, request }) => {
  await page.close(); // in Automatic, an open page saves its zone again
  for (const as of ['officer', 'coordinator']) {
    const key = process.env.E2E_DEV_AUTH_KEY;
    expect((await request.post('/auth/dev', { form: { as, ...(key ? { key } : {}) }, maxRedirects: 0 })).status()).toBe(303);
    expect((await request.put('/api/me/prefs', { data: { timezoneMode: 'club', timezone: '' } })).ok()).toBe(true);
  }
  // Officers may not change the club's zone, so the coordinator goes last.
  const settings = await (await request.get('/api/club/settings')).json();
  expect((await request.put('/api/club/settings', { data: { ...settings, clubTimezone: 'America/Los_Angeles' } })).ok()).toBe(true);
});

// Exercise the real preference API and browser detection; no mocked API responses.
test('automatic follows device on focus; manual and club persist independently of widgets', async ({ page }) => {
  await devSignIn(page, { as: 'officer' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'club', timezone: '' } });
  await page.goto('/settings#time-zone');
  await settle(page);
  await page.getByRole('radio', { name: 'Automatic' }).check();
  await save(page);
  await expect.poll(async () => (await (await page.request.get('/api/me/prefs')).json()).timezone).toBe('America/Los_Angeles');
  await page.evaluate(() => {
    const original = Intl.DateTimeFormat.prototype.resolvedOptions;
    Intl.DateTimeFormat.prototype.resolvedOptions = function () { return { ...original.call(this), timeZone: 'Asia/Tokyo' }; };
    window.dispatchEvent(new Event('focus'));
  });
  await expect.poll(async () => (await (await page.request.get('/api/me/prefs')).json()).effectiveTimezone).toBe('Asia/Tokyo');
  await expect(page.locator('[data-timezone-preview]')).toContainText('Japan Standard Time');
  await page.getByRole('radio', { name: 'Choose one' }).check();
  const manual = page.getByRole('combobox', { name: 'Time zone', exact: true });
  await manual.fill('Mars/Base');
  await save(page);
  await expect(manual).toHaveAttribute('aria-invalid', 'true');
  await expect(page.locator('#manual-timezone-error')).toHaveText('Choose an IANA time zone');
  await manual.fill('Europe/London');
  await save(page);
  await expect(page.locator('[data-settings-saved]')).toBeVisible();
  await page.reload();
  await settle(page);
  await expect(page.getByRole('radio', { name: 'Choose one' })).toBeChecked();
  await expect(page.locator('[data-timezone-preview]')).toContainText('United Kingdom Time');
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  const before = await (await page.request.get('/api/me/prefs')).json();
  expect(before.timezone).toBe('Europe/London');
  await page.request.put('/api/me/prefs', { data: { widgetLayout: before.widgetLayout } });
  expect((await (await page.request.get('/api/me/prefs')).json()).effectiveTimezone).toBe('Europe/London');
  // No Organization settings permission, no Club details: not in the list, not by its address.
  await expect(settingsDialog(page).locator('.st-list [data-panel="organization"]')).toHaveCount(0);
  await expect(page.locator('#club-location-label')).toHaveCount(0);
  expect((await page.request.put('/api/club/settings', { data: { location: 'X', clubTimezone: 'UTC' } })).status()).toBe(403);
  await page.getByRole('radio', { name: 'Club default' }).check();
  await save(page);
  await expect(page.locator('[data-timezone-preview]')).toContainText('Pacific Time');
});

test('an officer with Organization settings manages club location; settings fit light and dark screens', async ({ page }, info) => {
  await devSignIn(page, { as: 'coordinator' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'club', timezone: '' } });
  await page.goto('/settings#organization');
  await settle(page);
  await page.getByRole('textbox', { name: 'Club location', exact: true }).fill('University of Washington, Seattle');
  await page.getByLabel('Club time zone', { exact: true }).fill('Asia/Tokyo');
  await save(page);
  await saved(page);
  await openSettings(page, 'time-zone');
  await expect(page.locator('[data-timezone-preview]')).toContainText('Japan Standard Time');
  await openSettings(page, 'organization');
  await page.getByLabel('Club time zone', { exact: true }).fill('America/Los_Angeles');
  await save(page);
  await saved(page);
  await openSettings(page, 'time-zone');
  await expect(page.locator('[data-timezone-preview]')).toContainText('Pacific Time');
  if (info.project.name === 'tablet') return;
  await openSettings(page, 'appearance');
  for (const theme of ['light', 'dark'] as const) {
    await pickTheme(page, theme);
    expect(await overflow(page)).toEqual([]);
  }
  await pickTheme(page, 'light');
});

test('event wall time conversion handles selected zone, DST gaps, and date-only values', async ({ page }) => {
  await devSignIn(page, { as: 'officer' });
  // A non-app document avoids hydration/focus refresh changing the test clock. (Not an API
  // response: those carry `default-src 'none'`, which rightly refuses the module import.)
  await page.goto('/favicon.svg');
  const result = await page.evaluate(async () => {
    const moduleAt = (name: string) => import(`/src/lib/${name}.ts`);
    const tz = await moduleAt('timezone');
    const cal = await moduleAt('calendar');
    const fmt = await moduleAt('format');
    const base = (await (await fetch('/api/me/prefs')).json());
    tz.applyTimezone({ ...base, effectiveTimezone: 'America/New_York' });
    const winter = cal.fromLocalInput('2026-01-15T18:00');
    const summer = cal.fromLocalInput('2026-07-15T18:00');
    const gap = cal.fromLocalInput('2026-03-08T02:30');
    tz.applyTimezone({ ...base, effectiveTimezone: 'Pacific/Kiritimati' });
    const date = fmt.fmtDate('2026-01-15');
    const instant = cal.toLocalInput('2026-01-15T18:00:00Z');
    return { winter, summer, gap, date, instant };
  });
  expect(result).toEqual({ winter: '2026-01-15T18:00:00-05:00', summer: '2026-07-15T18:00:00-04:00', gap: null, date: 'Jan 15, 2026', instant: '2026-01-16T08:00' });
});

test('every id of UTC reads UTC, and a zone with a name keeps it', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'names run once');
  await devSignIn(page, { as: 'officer' });
  await page.goto('/favicon.svg');
  const names = await page.evaluate(async () => {
    const timezoneModule = '/src/lib/timezone.ts';
    const { zoneName } = await import(timezoneModule);
    return ['UTC', 'Etc/UTC', 'Etc/UCT', 'Zulu', 'Etc/GMT', 'Europe/London', 'America/Los_Angeles', 'Etc/GMT+1'].map(zoneName);
  });
  expect(names).toEqual(['UTC', 'UTC', 'UTC', 'UTC', 'UTC', 'United Kingdom Time', 'Pacific Time', 'GMT-01:00']);
});

test('M-138: todayPacific follows zone changes and reuses its formatter', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'formatter instrumentation runs once');
  await devSignIn(page, { as: 'officer' });
  await page.goto('/favicon.svg');
  const result = await page.evaluate(async () => {
    const timezoneModule = '/src/lib/timezone.ts';
    const formatModule = '/src/lib/format.ts';
    const tz = await import(timezoneModule);
    const fmt = await import(formatModule);
    const base = await (await fetch('/api/me/prefs')).json();
    const instant = new Date('2026-01-15T18:00:00Z');
    tz.applyTimezone({ ...base, effectiveTimezone: 'Pacific/Kiritimati' });
    const kiritimati = fmt.todayPacific(instant);
    tz.applyTimezone({ ...base, effectiveTimezone: 'America/New_York' });
    const newYork = fmt.todayPacific(instant);
    tz.applyTimezone({ ...base, effectiveTimezone: 'Europe/London' });
    const Original = Intl.DateTimeFormat;
    let formatterBuilds = 0;
    (Intl as any).DateTimeFormat = new Proxy(Original, {
      construct(target, args) { formatterBuilds++; return Reflect.construct(target, args); },
    });
    try { for (let i = 0; i < 25; i++) fmt.todayPacific(instant); }
    finally { (Intl as any).DateTimeFormat = Original; }
    return { kiritimati, newYork, formatterBuilds };
  });
  expect(result).toEqual({ kiritimati: '2026-01-16', newYork: '2026-01-15', formatterBuilds: 1 });
});

test('automatic zone changes preserve an unsaved event and apply after saving', async ({ page }) => {
  await devSignIn(page, { as: 'officer' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'auto', timezone: 'America/Los_Angeles', dashboardTutorialSeen: true } }); // the tour would cover Events
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  const editor = page.locator('dialog#editor');
  const name = `Zone change draft ${Date.now()}`;
  await editor.getByLabel('Event name').fill(name);
  await editor.locator('#ev-teams').getByLabel('Events').check();
  await fillWhen(editor, '2026-11-20', '18:00');
  await page.evaluate(() => {
    const original = Intl.DateTimeFormat.prototype.resolvedOptions;
    Intl.DateTimeFormat.prototype.resolvedOptions = function () { return { ...original.call(this), timeZone: 'America/New_York' }; };
    window.dispatchEvent(new Event('focus'));
  });
  await expect.poll(async () => (await (await page.request.get('/api/me/prefs')).json()).effectiveTimezone).toBe('America/New_York');
  // The modal drawer hides the page, so the notice must also show inside it.
  await expect(editor.getByRole('status').filter({ hasText: 'Your time zone changed' })).toBeVisible();
  await expect(editor.getByRole('status').filter({ hasText: 'Your time zone changed' })).toContainText('Eastern Time');
  await expect(editor.getByLabel('Event name')).toHaveValue(name);
  await expect(editor.getByLabel('Date', { exact: true })).toHaveValue('2026-11-20');
  await expect(editor.getByLabel('Starts', { exact: true })).toHaveValue('18:00');
  await editor.getByRole('button', { name: 'Save draft', exact: true }).click();
  await expect(page).toHaveURL(/[?&]edit=/);
  const id = new URL(page.url()).searchParams.get('edit')!;
  await expect(page.getByText('Your time zone changed', { exact: false })).toHaveCount(0);
  await expect(editor.getByLabel('Event name')).toHaveValue(name);
  await expect(editor.getByLabel('Date', { exact: true })).toHaveValue('2026-11-20');
  await expect(editor.getByLabel('Starts', { exact: true })).toHaveValue('21:00');
  const saved = await (await page.request.get(`/api/events/${id}`)).json();
  expect(new Date(saved.event.startsAt).toISOString()).toBe('2026-11-21T02:00:00.000Z');
  await page.request.delete(`/api/events/${id}`);
});

test('a failed save retains edits and the pending zone applies when the drawer closes', async ({ page }) => {
  await devSignIn(page, { as: 'officer' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'auto', timezone: 'America/Los_Angeles', dashboardTutorialSeen: true } }); // the tour would cover Events
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  const editor = page.locator('dialog#editor');
  await editor.getByLabel('Event name').fill('Keep this failed draft');
  await editor.locator('#ev-teams').getByLabel('Events').check();
  await fillWhen(editor, '2026-11-20', '18:00');
  await page.evaluate(() => {
    const original = Intl.DateTimeFormat.prototype.resolvedOptions;
    Intl.DateTimeFormat.prototype.resolvedOptions = function () { return { ...original.call(this), timeZone: 'America/New_York' }; };
    window.dispatchEvent(new Event('focus'));
  });
  const notice = editor.getByRole('status').filter({ hasText: 'Your time zone changed' });
  await expect(notice).toBeVisible();
  await page.route('**/api/events', (route) => route.request().method() === 'POST'
    ? route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'Try again' } }) })
    : route.continue());
  await editor.getByRole('button', { name: 'Save draft', exact: true }).click();
  await expect(editor.getByText('Try again', { exact: true })).toBeVisible();
  await expect(editor.getByLabel('Event name')).toHaveValue('Keep this failed draft');
  await expect(notice).toBeVisible();
  await editor.getByRole('button', { name: 'Close', exact: true }).click();
  // The draft was not saved, so closing asks first.
  await page.getByRole('alertdialog', { name: 'Leave without saving?' }).getByRole('button', { name: 'Discard changes' }).click();
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await expect(page.getByText('Your time zone changed', { exact: false })).toHaveCount(0);
  const zone = await page.evaluate(async () => { const path = '/src/lib/timezone.ts'; return (await import(path)).effectiveTimezone(); });
  expect(zone).toBe('America/New_York');
});

test('a time zone change keeps a dirty profile form intact until it is saved', async ({ page }) => {
  await devSignIn(page, { as: 'officer' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'club', timezone: '' } });
  await page.goto('/settings#profile');
  await settle(page);
  const phone = page.locator('#pf-phone');
  const before = await phone.inputValue();
  await phone.fill('2065550199');
  // Settings holds one panel with unsaved changes at a time, so the zone changes in another tab
  // and this one notices on focus.
  expect((await page.request.put('/api/me/prefs', { data: { timezoneMode: 'manual', timezone: 'America/New_York' } })).ok()).toBe(true);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  const notice = page.getByRole('status').filter({ hasText: 'Your time zone changed' });
  await expect(notice).toContainText('Eastern Time');
  await expect(phone).toHaveValue('2065550199');
  await save(page);
  await expect(notice).toHaveCount(0);
  await expect(phone).toHaveValue('2065550199');
  await openSettings(page, 'time-zone');
  await expect(page.locator('[data-timezone-preview]')).toContainText('Eastern Time');
  await openSettings(page, 'profile');
  await phone.fill(before);
  await save(page);
  await expect(page.locator('[data-settings-saved]')).toBeVisible();
});

test('a dirty budget editor (not a native form) keeps edits until discarded', async ({ page }) => {
  await devSignIn(page, { as: 'coordinator' });
  await page.request.put('/api/me/prefs', { data: { timezoneMode: 'auto', timezone: 'America/Los_Angeles' } });
  await page.goto('/finance?tab=budgets&edit=budget');
  await settle(page);
  const notes = page.locator('#bl-n-0');
  const before = await notes.inputValue();
  await notes.fill('Keep this budget note');
  await page.evaluate(() => {
    const original = Intl.DateTimeFormat.prototype.resolvedOptions;
    Intl.DateTimeFormat.prototype.resolvedOptions = function () { return { ...original.call(this), timeZone: 'America/New_York' }; };
    window.dispatchEvent(new Event('focus'));
  });
  const notice = page.locator('#budget-form').getByRole('status').filter({ hasText: 'Your time zone changed' });
  await expect(notice).toContainText('Eastern Time');
  await expect(notes).toHaveValue('Keep this budget note');
  await page.getByRole('button', { name: 'Undo changes', exact: true }).click();
  await expect(notice).toHaveCount(0);
  await expect(page.locator('#bl-n-0')).toHaveValue(before);
});
