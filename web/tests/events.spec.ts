import { expect, test } from '@playwright/test';
import { devLogin, fillWhen, openDialog, openFold, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';

/** YYYY-MM-DD n days from today (the browser runs in America/Los_Angeles). */
const day = (n: number) => {
  const d = new Date();
  d.setDate(d.getDate() + n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};
/** Next calendar month as YYYY-MM, its short name, and the Mondays of the weeks holding its 5th and 20th. */
const next = (() => {
  const t = new Date();
  const first = new Date(Date.UTC(t.getFullYear(), t.getMonth() + 1, 1, 12));
  const ym = first.toISOString().slice(0, 7);
  const mondayOf = (dd: number) => {
    const d = new Date(Date.UTC(first.getUTCFullYear(), first.getUTCMonth(), dd, 12));
    d.setUTCDate(d.getUTCDate() - ((d.getUTCDay() + 6) % 7));
    return d.toISOString().slice(0, 10);
  };
  const mon = new Intl.DateTimeFormat('en-US', { month: 'short', timeZone: 'UTC' }).format(first);
  return { ym, mon, week5: mondayOf(5), week20: mondayOf(20) };
})();

/**
 * Events V0.3: draft → Luma handoff kit → paste the Luma URL back → request design link → delete,
 * plus the month and week calendars. Creates its own event and deletes it, so it can run
 * against a shared seeded database.
 */
test('events: draft, handoff kit, Luma link, request design, delete', async ({ page, context }, info) => {
  const errors = watchErrors(page);
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await devLogin(page, 'officer');
  await page.goto('/events');
  await settle(page);
  const name = `E2E founder stories ${info.project.name} ${Date.now().toString(36)}`;

  await page.locator('[data-new-event]').click();
  const editor = openDialog(page);
  await expect(editor.getByRole('heading', { name: 'New event' })).toBeVisible();
  await editor.getByRole('button', { name: 'Save draft' }).click();
  await expect(editor.getByText('Give the event a name.')).toBeVisible();
  await editor.getByLabel('Event name').fill(name);
  await fillWhen(editor, day(7), '18:00', '20:00');
  await editor.getByLabel(/^Location/).fill('The Nest · Room 250');
  await editor.locator('#ev-teams').getByLabel('Events').check();
  await editor.getByLabel(/^Description/).fill('An honest conversation with founders.');
  await openFold(editor, /^Details/);
  await editor.getByLabel(/^Capacity/).fill('100');
  await editor.getByRole('button', { name: 'Save draft' }).click();
  await expect(editor.locator('#ev-saved')).toContainText('Draft saved');
  await expect(page).toHaveURL(/[?&]edit=/);
  const id = new URL(page.url()).searchParams.get('edit')!;
  expect(await overflow(page)).toEqual([]);

  // Handoff kit: copy a field, refuse a Luma page that is not an event, save a real one.
  await editor.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Open handoff kit' }).click();
  const kit = page.locator('dialog#handoff');
  await expect(kit).toBeVisible();
  await expect(kit.locator('[data-copy-field="time"] p')).toHaveText(`${new Intl.DateTimeFormat('en-US', { month: 'long', day: 'numeric', year: 'numeric', timeZone: 'UTC' }).format(new Date(`${day(7)}T12:00:00Z`))} · 6–8 PM · America/Los_Angeles`);
  await kit.getByRole('button', { name: 'Copy name' }).click();
  await expect(kit.getByRole('button', { name: 'Copied name ✓' })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(name);
  await expect(kit.getByRole('link', { name: /Open Luma create/ })).toHaveAttribute('href', 'https://lu.ma/create');
  await expect(kit.getByLabel('Notion page link')).toBeDisabled();
  const url = kit.getByLabel('Paste Luma URL');
  await url.fill('https://lu.ma/discover');
  await kit.getByRole('button', { name: 'Save Luma link' }).click();
  await expect(kit.getByRole('alert')).toContainText('Luma event page');
  await expect(url).toHaveAttribute('aria-invalid', 'true');
  const slug = `e2e-${info.project.name}-${Date.now().toString(36)}`;
  await url.fill(`https://lu.ma/${slug}?utm_source=x`);
  await kit.getByRole('button', { name: 'Save Luma link' }).click();
  await expect(kit.locator('#link-state')).toContainText(`Linked ✓ · https://lu.ma/${slug}`);
  expect(await overflow(page)).toEqual([]);
  await kit.getByRole('button', { name: 'Close' }).click();
  await expect(page.locator('dialog[open]')).toHaveCount(0);

  // The list shows it published and linked.
  const row = page.locator('tr', { has: page.locator(`[data-event-link="${id}"]`) });
  await expect(row.locator('[data-event-status]')).toHaveText('Published');
  // Lists under 1000px wide leave the handoff out: the event itself has the link at every width (below).
  if (info.project.name === 'desktop') await expect(row.getByText('Luma linked')).toBeVisible();

  // Request design opens the Design board's new-request form for this event.
  await page.goto(`/events?id=${id}`);
  await settle(page);
  await expect(openDialog(page).getByRole('link', { name: /Luma page/ }).first()).toHaveAttribute('href', `https://lu.ma/${slug}`);
  // Edit stays in view; the rest is in one menu.
  await expect(openDialog(page).locator('[data-edit-event]')).toBeVisible();
  const more = openDialog(page).getByRole('button', { name: 'More actions' });
  await more.click();
  await expect(page.getByRole('menuitem')).toHaveText(['Open handoff kit', 'Request design', 'New purchase request', 'Import CSV', 'Delete event']);
  await page.getByRole('menuitem', { name: 'Import CSV' }).click();
  await expect(openDialog(page).getByRole('heading', { name: 'Import CSV' })).toBeFocused();
  await expect(openDialog(page).getByRole('heading', { name: 'Import CSV' })).toBeInViewport();
  await more.click();
  await page.getByRole('menuitem', { name: 'Request design' }).click();
  await expect(page).toHaveURL(new RegExp(`/design\\?new=1&eventId=${id}$`));

  // Delete with confirmation; the note repeats the separate Luma step.
  await page.goto(`/events?delete=${id}`);
  await settle(page);
  await expect(page.locator('[data-delete-dialog]')).toContainText('It stays on Luma: remove it there too.');
  await page.locator('[data-confirm-delete]').click();
  await expect(page.locator('#delete-note')).toContainText('It is still on Luma: remove it there too.');
  await expect(page.locator('#period')).toBeFocused();
  await expect(page.locator(`[data-event-link="${id}"]`)).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('events: a new event is led by its creator, who may then rule out design', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const me = await page.request.get('/api/me').then((r) => r.json());
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  const editor = openDialog(page);
  await expect(editor.getByLabel(/^Lead/)).toHaveValue(me.user.id);
  await openFold(editor, /^Design request/);
  await expect(editor.getByLabel('Needs design')).toBeEnabled();
  // Every event needs a lead, and only a director or the lead can rule out design.
  await editor.getByLabel(/^Lead/).selectOption('');
  await expect(editor.getByLabel('Needs design')).toBeDisabled();
  await editor.getByLabel('Event name').fill('Lead check');
  await editor.getByRole('button', { name: 'Save draft' }).click();
  await expect(editor.getByText('Pick the lead.')).toBeVisible();
  expect(errors).toEqual([]);
});

test('events: host teams are required; co-hosts are an optional dropdown with the lead locked', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const me = (await page.request.get('/api/me').then((r) => r.json())).user;
  const others: string[] = (await page.request.get('/api/lookups').then((r) => r.json())).hosts.filter((h: { id: string }) => h.id !== me.id).map((h: { name: string }) => h.name);
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  const editor = openDialog(page);
  await editor.getByLabel('Event name').fill(`Hosts check ${Date.now().toString(36)}`);
  await fillWhen(editor, day(8), '18:00');

  // No team: the save is refused with an inline error on the teams.
  await editor.getByRole('button', { name: 'Save draft' }).click();
  await expect(editor.locator('#ev-teams-error')).toHaveText('Pick at least one host team.');
  await expect(editor.locator('#ev-teams').getByLabel('Events')).toHaveAttribute('aria-invalid', 'true');
  await editor.locator('#ev-teams').getByLabel('Events').check();

  // Closed, the field offers to add officers; open, the lead is listed first, checked and locked.
  await openFold(editor, /^Details/);
  const field = editor.locator('[data-officer-picker-btn]');
  await expect(field).toContainText('Add officers');
  await expect(field).toHaveAttribute('aria-expanded', 'false');
  await field.click();
  await expect(field).toHaveAttribute('aria-expanded', 'true');
  const pop = page.locator('[data-officer-picker-pop]');
  const search = pop.getByRole('combobox', { name: 'Search officers' });
  await expect(search).toBeFocused();
  const list = pop.getByRole('listbox', { name: 'Officers' });
  await expect(list).toHaveAttribute('aria-multiselectable', 'true');
  const lead = list.getByRole('option').first();
  await expect(lead).toContainText(me.name);
  await expect(lead).toContainText('lead');
  await expect(lead).toHaveAttribute('aria-disabled', 'true');
  await expect(lead).toHaveAttribute('aria-selected', 'true');
  await lead.click({ force: true });
  await expect(lead).toHaveAttribute('aria-selected', 'true');

  // Pick two with the mouse and unpick one.
  await pop.locator('[data-show-all-officers]').click();
  const option = (name: string) => list.locator(`[data-host-option="${name}"]`);
  await option(others[0]!).click();
  await option(others[1]!).click();
  await expect(option(others[0]!)).toHaveAttribute('aria-selected', 'true');
  await option(others[0]!).click();
  await expect(option(others[0]!)).toHaveAttribute('aria-selected', 'false');
  await expect(option(others[1]!)).toHaveAttribute('aria-selected', 'true');

  // Keyboard: search and Enter picks; ArrowDown enters the list, Space toggles; Escape closes
  // the dropdown only, not the editor, and returns focus to the field.
  await search.focus();
  await page.keyboard.type(others[2]!);
  await expect(list.getByRole('option')).toHaveCount(1);
  await page.keyboard.press('Enter');
  await expect(option(others[2]!)).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('ArrowDown');
  await expect(list).toBeFocused();
  await page.keyboard.press('Space');
  await expect(option(others[2]!)).toHaveAttribute('aria-selected', 'false');
  await page.keyboard.press('Space');
  await expect(option(others[2]!)).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Escape');
  await expect(pop).toHaveCount(0);
  await expect(field).toBeFocused();
  await expect(editor).toBeVisible();

  // Typing in the list carries on in the search box, first character included; closing with
  // an outside click clears the search.
  await field.click();
  await expect(search).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(list).toBeFocused();
  await page.keyboard.type('zzz');
  await expect(search).toHaveValue('zzz');
  await expect(list.getByText('No officers match.')).toBeVisible();
  // On a phone the list is a sheet over a scrim, so the outside tap lands on the scrim.
  await (info.project.name === 'phone' ? page.locator('.officer-pick-scrim') : editor.getByLabel('Event name')).click({ position: { x: 10, y: 10 } });
  await expect(pop).toHaveCount(0);
  await field.click();
  await expect(search).toHaveValue('');
  await expect(search).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(field).toBeFocused();

  // Closed, it shows the picked officers (not the lead) as avatars and names them to screen readers.
  await expect(field.locator('.officer-pick-faces .avatar')).toHaveCount(2);
  await expect(field).toHaveAccessibleName(`Co-hosts 2 picked: ${others[1]}, ${others[2]}`);
  await page.keyboard.press('ArrowDown');
  await expect(search).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(list).toBeFocused();
  await page.keyboard.press('Space');
  await expect(lead).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Escape');

  await editor.getByRole('button', { name: 'Save draft' }).click();
  await expect(editor.locator('#ev-saved')).toContainText('Draft saved');
  const id = new URL(page.url()).searchParams.get('edit')!;
  const saved = (await page.request.get(`/api/events/${id}`).then((r) => r.json())).event;
  expect(saved.hostTeams.map((t: { id: string }) => t.id)).toEqual(['team-events']);
  expect(saved.hostOfficers.map((u: { name: string }) => u.name)).toEqual([me.name, others[1], others[2]]);
  await page.request.delete(`/api/events/${id}`);
  expect(errors).toEqual([]);
});

test('events: an event made by a Luma ingest with no host team is marked "Needs a host team"', async ({ page, request }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  const stamp = Date.now().toString(36);
  const name = `E2E ingested ${stamp}`;
  const issued = await page.request.post('/api/admin/tokens', { data: { name: `e2e ingest ${stamp}`, scopes: ['ingest:luma'] } }).then((r) => r.json());
  // The ingest is a service call: a separate request context, so no session cookie rides along.
  const ingest = await request.post('/api/ingest/luma', { headers: { authorization: `Bearer ${issued.plaintext}` }, data: { event: { lumaId: `evt-e2e-${stamp}`, name, startsAt: `${day(10)}T18:00:00-08:00` }, guests: [] } });
  expect(ingest.ok(), `ingest → ${ingest.status()}`).toBe(true);
  const id: string = (await page.request.get(`/api/events?q=${encodeURIComponent(name)}`).then((r) => r.json())).items[0].id;
  try {
    await page.goto(`/events?q=${encodeURIComponent(name)}`);
    await settle(page);
    const row = page.locator('tr', { has: page.locator(`[data-event-link="${id}"]`) });
    await expect(row.locator('[data-needs-team]')).toHaveText('Needs a host team');
    await page.goto(`/events?id=${id}`);
    await settle(page);
    await expect(openDialog(page).locator('[data-needs-team]')).toHaveText('Needs a host team');
    // Cancelling alone goes through; picking a team clears the marker.
    expect((await page.request.patch(`/api/events/${id}`, { data: { status: 'cancelled' } })).ok()).toBe(true);
    expect((await page.request.patch(`/api/events/${id}`, { data: { location: 'Hall' } })).status()).toBe(400);
    expect((await page.request.patch(`/api/events/${id}`, { data: { hostUserId: 'user-director', hostTeamIds: ['team-events'] } })).ok()).toBe(true);
    await page.reload();
    await settle(page);
    await expect(openDialog(page).locator('[data-host-row]')).toBeVisible();
    await expect(openDialog(page).locator('[data-needs-team]')).toHaveCount(0);
    await expect(row.locator('[data-needs-team]')).toHaveCount(0);
  } finally {
    await page.request.delete(`/api/events/${id}`);
    await page.request.delete(`/api/admin/tokens/${issued.token.id}`);
  }
  expect(errors).toEqual([]);
});

test('events: month and week calendars place events on the Pacific wall clock', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await page.goto('/events?view=month&m=2026-11');
  await settle(page);
  await expect(page.locator('#period')).toHaveText('November 2026');
  const phone = info.project.name === 'phone';
  const hack = page.locator(phone ? '.cal-agenda [data-cal-event="event-hack-night"]' : '.cal-day[data-date="2026-11-13"] [data-cal-event="event-hack-night"]');
  await expect(hack).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  await page.getByRole('button', { name: /Next month/ }).click();
  await expect(page.locator('#period')).toHaveText('December 2026');

  await page.goto('/events?view=week&w=2026-11-12');
  await settle(page);
  await expect(page.locator('#period')).toHaveText('November 9–15, 2026');
  const block = page.locator(phone ? '.cal-agenda [data-cal-event="event-hack-night"]' : '.cal-col[data-date="2026-11-13"] [data-cal-event="event-hack-night"]');
  await expect(block).toBeVisible();
  if (!phone) await expect(block.locator('.cal-block-time')).toHaveText('6–11 PM');
  expect(await overflow(page)).toEqual([]);
  await block.click();
  await expect(page).toHaveURL(/[?&]id=event-hack-night/);
  await expect(openDialog(page).locator('[data-event-detail]')).toBeVisible();
  expect(errors).toEqual([]);
});

test('events: a tentative date range stands in for the date until it is set', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await page.goto('/events');
  await settle(page);
  const name = `E2E tentative social ${info.project.name} ${Date.now().toString(36)}`;
  try {
    await page.locator('[data-new-event]').click();
    const editor = openDialog(page);
    await editor.getByLabel('Event name').fill(name);
    await editor.getByLabel('No set date yet').check();
    await editor.getByRole('button', { name: 'Save draft' }).click();
    await expect(editor.getByText('Pick the earliest date it could be.')).toBeVisible();
    await editor.getByLabel('Earliest date').fill(`${next.ym}-01`);
    await editor.getByLabel(/^Latest date/).fill(`${next.ym}-12`);
    await editor.locator('#ev-teams').getByLabel('Events').check();
    await editor.getByRole('button', { name: 'Save draft' }).click();
    await expect(editor.locator('#ev-saved')).toContainText('Draft saved');
    const id = new URL(page.url()).searchParams.get('edit')!;
    const created = await page.request.get(`/api/events/${id}`).then((r) => r.json());
    expect(created.event.startsAt).toBe('');
    expect(created.event.tentativeFrom).toBe(`${next.ym}-01`);
    expect(created.event.tentativeTo).toBe(`${next.ym}-12`);

    // The list shows the range with a Tentative badge, not a time.
    await page.goto('/events');
    await settle(page);
    const row = page.locator('tr', { has: page.locator(`[data-event-edit="${id}"]`) });
    await expect(row.locator('[data-tentative-range]')).toContainText(`${next.mon} 1 – ${next.mon} 12`);
    await expect(row.locator('[data-tentative-range]')).toContainText('Tentative');
    expect(await overflow(page)).toEqual([]);

    // The month and week calendars draw it as a dashed "Tentative" entry across its range
    // (day cells on wider screens, the agenda on phones; an all-day span in week view).
    const onGrid = () => page.locator(`[data-cal-event="${id}"]`).filter({ visible: true });
    await page.goto(`/events?view=month&m=${next.ym}`);
    await settle(page);
    await expect(onGrid().first()).toHaveClass(/is-tentative/);
    await expect(onGrid().first()).toHaveClass(/is-draft/);
    if (info.project.name !== 'phone') {
      await expect(page.locator(`.cal-day[data-date="${next.ym}-12"] [data-cal-event="${id}"]`)).toHaveCount(1);
      await expect(page.locator(`.cal-day[data-date="${next.ym}-13"] [data-cal-event="${id}"]`)).toHaveCount(0);
    }
    expect(await overflow(page)).toEqual([]);
    await page.goto(`/events?view=week&w=${next.week5}`);
    await settle(page);
    await expect(onGrid().first()).toHaveClass(/is-tentative/);
    await page.goto(`/events?view=week&w=${next.week20}`);
    await settle(page);
    await expect(onGrid()).toHaveCount(0);
    await page.goto(`/events?view=month&m=${next.ym}`);
    await settle(page);
    await onGrid().first().click();
    await expect(openDialog(page).getByLabel('No set date yet')).toBeChecked();

    // Setting the real date clears the range.
    await page.goto(`/events?edit=${id}`);
    await settle(page);
    const again = openDialog(page);
    await expect(again.getByLabel('No set date yet')).toBeChecked();
    await again.getByLabel('No set date yet').uncheck();
    await fillWhen(again, `${next.ym}-05`, '18:00');
    await again.getByRole('button', { name: 'Save changes' }).click();
    await expect(again.locator('#ev-saved')).toContainText('Changes saved');
    const fixed = await page.request.get(`/api/events/${id}`).then((r) => r.json());
    expect(fixed.event.tentativeFrom).toBeNull();
    expect(fixed.event.tentativeTo).toBeNull();
    expect(fixed.event.startsAt).toContain(`${next.ym}-05`);

    await page.goto(`/events?delete=${id}`);
    await settle(page);
    await page.locator('[data-confirm-delete]').click();
    await expect(page.locator('#delete-note')).toBeVisible();
    expect(errors).toEqual([]);
  } finally {
    // Remove it through the API too, so a failed step never leaves it in the shared database.
    const list = await page.request.get('/api/events?when=all&limit=200').then((r) => r.json());
    for (const e of list.items ?? []) if (e.name === name) await page.request.delete(`/api/events/${e.id}`);
  }
});
test.describe('events review screenshots', () => {
  const dir = shotsDir('events');
  test.skip(!dir, 'set SHOTS=1 or SHOTS=events to capture review screenshots');
  for (const theme of THEMES) {
    test(`events screenshots, ${theme}`, async ({ page }, info) => {
      await useTheme(page, theme);
      await devLogin(page, 'officer');
      for (const [shot, path] of [
        ['list', '/events'],
        ['month', '/events?view=month&m=2026-11'],
        ['week', '/events?view=week&w=2026-11-09'],
        ['editor', '/events?new=1'],
        ['kit', '/events?kit=event-hack-night'],
        ['delete', '/events?delete=event-hack-night'],
      ] as const) {
        await page.goto(path);
        await settle(page);
        await page.waitForTimeout(700);
        const dialog = await page.locator('dialog[open]').count();
        await page.screenshot({ path: `${dir}/events-${info.project.name}-${theme}-${shot}.png`, fullPage: !dialog });
      }
    });
  }
});

test('events: the line under the list names the time zone', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/events');
  await settle(page);
  await expect(page.locator('#view-list .list-foot')).toHaveText(/^\d+ events · \d+ upcoming · Times in America\/Los_Angeles$/);
});

test('events: between a phone and a desktop the list keeps every status whole', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'sets its own widths');
  await devLogin(page, 'coordinator');
  for (const width of [768, 800, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/events');
    await settle(page);
    const badges = page.locator('#view-list tbody .badge:has([data-event-status])');
    expect(await badges.count()).toBeGreaterThan(0);
    expect(await badges.evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth || el.getBoundingClientRect().right > el.closest('td')!.getBoundingClientRect().right).map((el) => el.textContent)), `${width}px`).toEqual([]);
    // A date that doesn't fit is whole in its tooltip.
    await expect(page.locator('#view-list tbody tr').first().locator('td').nth(1)).toHaveAttribute('title', /\w/);
    expect(await overflow(page)).toEqual([]);
  }
});

test('events: deleting an event that was put on Luma and later set to No Luma still says its page stays up', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const stamp = Date.now().toString(36);
  const base = { hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00' };
  const make = async (data: object) => {
    const r = await page.request.post('/api/events', { data: { ...base, ...data } });
    expect(r.ok(), await r.text()).toBe(true);
    return (await r.json()).event.id as string;
  };
  const was = await make({ name: `E2E was on Luma ${stamp}`, lumaUrl: `https://lu.ma/e2e-${stamp}` });
  const never = await make({ name: `E2E never on Luma ${stamp}`, noLuma: true });
  try {
    expect((await page.request.patch(`/api/events/${was}`, { data: { noLuma: true } })).ok()).toBe(true);
    const box = page.locator('dialog#delete');
    await page.goto(`/events?delete=${never}`);
    await expect(box.locator('[data-delete-dialog]')).toContainText('from the dashboard?');
    await expect(box).not.toContainText('Luma:');
    await page.goto(`/events?delete=${was}`);
    await expect(box.locator('[data-delete-dialog]')).toContainText('It stays on Luma: remove it there too.');
    await box.getByRole('button', { name: 'Delete draft' }).click();
    await expect(page.locator('#delete-note')).toContainText('Luma');
  } finally {
    for (const id of [was, never]) await page.request.delete(`/api/events/${id}`);
  }
});

test('events: a draft that is not on Luma is deleted without a word about Luma, in a small box', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  const r = await page.request.post('/api/events', { data: { name: `E2E delete ${Date.now().toString(36)}`, hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00' } });
  const id = (await r.json()).event.id as string;
  try {
    await page.goto(`/events?delete=${id}`);
    await settle(page);
    const box = page.locator('dialog#delete');
    await expect(box.locator('[data-delete-dialog]')).toContainText('from the dashboard?');
    await expect(box).not.toContainText('Luma');
    expect((await box.boundingBox())!.height).toBeLessThan(page.viewportSize()!.height / (info.project.name === 'phone' ? 1.5 : 2));
    await box.getByRole('button', { name: 'Delete draft' }).click();
    await expect(page.locator('#delete-note')).toContainText('deleted.');
    await expect(page.locator('#delete-note')).not.toContainText('Luma');
  } finally {
    await page.request.delete(`/api/events/${id}`);
  }
});
