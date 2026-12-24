import { mkdirSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { devLogin, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';
import { drawn, focusAtOnce } from './settings-helpers';
import { shotsDir } from './shots';

/**
 * Organization calendar (/calendar, "Ink and Paper"): week, month and the phone agenda, creating,
 * editing and deleting an Internal meeting with invitees, tentative ranges, locked Events items,
 * the calendar/overlay toggles, the folding panel, the remembered view, the event popover, drag
 * to create, the overlap cascade and the phone sheets. Every test works in its own week in 2027
 * and removes what it creates, so it can run against a shared seeded database.
 *
 * SHOTS=org-calendar and SHOTS=calendar-redesign also save light and dark screenshots at 1440 and 390 (shots.ts).
 */
const WEEK = '2027-03-08';
const stamp = () => Date.now().toString(36);
const phone = (name: string) => name === 'phone';
/** The view that lists a week's items by title: the week grid, or the agenda phones open on. */
const listView = (name: string) => (phone(name) ? 'agenda' : 'week');

type Created = { id: string; title: string };
async function meeting(page: Page, body: Record<string, unknown>): Promise<Created> {
  const r = await page.request.post('/api/orgcal/events', { data: { calendarKey: 'internal', ...body } });
  expect(r.ok(), `create meeting → ${r.status()} ${await r.text()}`).toBe(true);
  const { event } = await r.json();
  return { id: event.id, title: event.title };
}
async function removeMeeting(page: Page, id: string) {
  await page.request.delete(`/api/orgcal/events/${id}`);
}
async function eventsIn(page: Page, from: string, to: string) {
  const r = await page.request.get(`/api/orgcal/events?from=${from}&to=${to}`);
  expect(r.ok()).toBe(true);
  return (await r.json()).events as { id: string; title: string; rrule: string | null; startsAt: string | null; invitees: { kind: string; ref: string }[]; calendarKey: string; sourceHref: string | null }[];
}
async function freshToggles(page: Page) {
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('orgcal-e2e')) {
      for (const k of ['cseed-orgcal-toggles', 'cseed-orgcal-view', 'cseed-orgcal-rail']) localStorage.removeItem(k);
      sessionStorage.setItem('orgcal-e2e', '1');
    }
  });
}
/** Show the calendar toggles: the phone's sheet, or the panel when it is folded to its rail. */
async function openPanel(page: Page) {
  const sheet = page.getByRole('button', { name: 'Calendars', exact: true });
  if (await sheet.isVisible()) {
    if ((await sheet.getAttribute('aria-expanded')) !== 'true') await sheet.click();
  } else if (await page.locator('.orgcal[data-folded]').count()) {
    await page.getByRole('button', { name: 'Show the calendar panel' }).click();
  }
  await expect(page.locator('[data-cal="internal"] input')).toBeVisible();
}
/** Close the phone's panel sheet (a no-op elsewhere). */
async function closePanel(page: Page) {
  if (await page.locator('.oc-panel[data-sheet]').count()) await page.locator('.oc-panel-close').click();
}
/**
 * Scroll the week with the mouse wheel, as a person would, to `top` (clamped). It tries again
 * when the all-day row arrives mid-way and scroll anchoring moves the pane.
 */
async function scrollWeek(page: Page, top: number) {
  const scroller = page.locator('.oc-wk-scroll');
  const b = (await scroller.boundingBox())!;
  await page.mouse.move(b.x + b.width / 2, b.y + b.height - 20);
  await expect(async () => {
    const [now, goal] = await scroller.evaluate((el, t) => [el.scrollTop, Math.max(0, Math.min(t, el.scrollHeight - el.clientHeight))], top);
    if (Math.abs(now - goal) >= 2) await page.mouse.wheel(0, goal - now);
    await expect.poll(() => scroller.evaluate((el, g) => Math.abs(el.scrollTop - g), goal), { timeout: 2000 }).toBeLessThan(2);
  }).toPass({ timeout: 15_000 });
}
/**
 * The page y of an hour in a week column (0–24, the grid covers the whole day). It scrolls the
 * week so the hour before it sits just under the sticky headers.
 */
async function hourY(page: Page, date: string, hour: number) {
  const col = page.locator(`.oc-col[data-date="${date}"]`);
  await scrollWeek(page, await col.evaluate((el, h) => ((el as HTMLElement).offsetHeight / 24) * Math.max(0, h - 1), hour));
  const box = (await col.boundingBox())!;
  return box.y + (box.height / 24) * hour;
}
/** A timed item on the desktop or tablet week, or the phone agenda. */
const weekItem = (page: Page, isPhone: boolean, date: string, text: string | RegExp) =>
  isPhone ? page.locator('.oc-ag-list .oc-ag-i', { hasText: text }) : page.locator(`.oc-col[data-date="${date}"] .oc-ev`, { hasText: text });

test.beforeEach(async ({ page }) => {
  // Outside every week used below. A linked item is looked up half a year either way.
  await page.clock.setFixedTime(new Date('2026-12-14T10:00:00-08:00'));
  await freshToggles(page);
  await devLogin(page, 'officer');
});

test('calendar: month, week and agenda show meetings; toggles hide calendars and persist', async ({ page }, info) => {
  const errors = watchErrors(page);
  const m = await meeting(page, { title: `E2E standup ${stamp()}`, startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T11:00:00-08:00' });
  try {
    await page.goto(`/calendar?view=${phone(info.project.name) ? 'agenda' : 'month'}&m=2027-03&w=${WEEK}`);
    await settle(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Calendar');
    await expect(page.locator('#orgcal-period')).toContainText('March 2027');
    const toggles = page.locator('.orgcal-toggle:not([data-mine]) input');
    if (phone(info.project.name)) {
      // The calendar list waits in a sheet on phones.
      await expect(page.locator('.oc-panel-body')).toBeHidden();
      await expect(page.locator('.oc-ag-list')).toBeVisible();
      await expect(page.locator('.oc-ag-list').getByRole('button', { name: m.title })).toBeVisible();
    } else {
      await expect(page.locator(`.oc-md[data-date="2027-03-10"] [data-cal-event^="${m.id}"]`)).toBeVisible();
    }
    // Everything is on by default, overlays included.
    await expect(toggles).toHaveCount(7);
    for (const box of await toggles.all()) await expect(box).toBeChecked();
    // "My meetings only" starts off (#188).
    await expect(page.locator('[data-mine] input')).not.toBeChecked();

    // Month → week (the view tabs), then ‹ › and Today keep the URL in step.
    if (!phone(info.project.name)) {
      await page.getByRole('group', { name: 'Calendar view' }).getByRole('button', { name: 'Week' }).click();
      await expect(page).toHaveURL(/view=week/);
    }
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    await settle(page);
    await expect(page.locator('#orgcal-period')).toContainText('March 8–14, 2027');
    const item = weekItem(page, phone(info.project.name), '2027-03-10', m.title);
    await expect(item).toBeVisible();
    await page.getByRole('button', { name: 'Next week' }).click();
    await expect(page).toHaveURL(/w=2027-03-15/);
    await page.getByRole('button', { name: 'Previous week' }).click();
    await expect(page).toHaveURL(/w=2027-03-08/);

    // Hide Internal Meetings: the meeting goes, and stays hidden after a reload.
    await openPanel(page);
    await page.locator('[data-cal="internal"] input').uncheck();
    await expect(item).toHaveCount(0);
    await page.reload();
    await settle(page);
    await expect(page.locator('[data-cal="internal"] input')).not.toBeChecked();
    await expect(item).toHaveCount(0);
    await openPanel(page);
    await page.locator('[data-cal="internal"] input').check();
    await closePanel(page);
    await expect(item).toBeVisible();
    expect(await overflow(page)).toEqual([]);
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: create, edit and delete an internal meeting with invitees', async ({ page }, info) => {
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  const errors = watchErrors(page);
  const title = `E2E planning ${info.project.name} ${stamp()}`;
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
  await settle(page);
  const editor = page.locator('dialog#orgcal-editor');
  if (phone(info.project.name)) {
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await page.getByRole('menuitem', { name: /^Meeting/ }).click();
    await expect(editor).toBeVisible();
    await editor.getByLabel('Date', { exact: true }).fill('2027-03-10');
    await editor.getByLabel(/^Starts/).fill('14:00');
    await editor.getByLabel('Ends').fill('15:00');
  } else {
    // Click an empty slot on Wednesday: the draft card opens on that day and half hour.
    const y = await hourY(page, '2027-03-10', 14);
    const box = (await page.locator('.oc-col[data-date="2027-03-10"]').boundingBox())!;
    await page.mouse.click(box.x + box.width / 2, y + 3);
    await expect(editor).toBeVisible();
    await expect(page).toHaveURL(/new=2027-03-10T14%3A00|new=2027-03-10T14:00/);
    await expect(editor.getByLabel('Date', { exact: true })).toHaveValue('2027-03-10');
    await expect(editor.getByLabel(/^Starts/)).toHaveValue('14:00');
  }
  await expect(editor.getByLabel('Calendar')).toHaveValue('internal');
  // Invitations go out by default on both calendars (#188).
  await expect(editor.getByLabel(/^Email invitations/)).toBeChecked();
  // Required title.
  await editor.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(editor.getByText('Give the meeting a title.')).toBeVisible();
  await editor.getByLabel('Title').fill(title);
  // The draft card keeps the uncommon controls under More options.
  await expect(editor.getByRole('button', { name: 'No set date yet' })).toHaveCount(0);
  await editor.getByRole('button', { name: 'More options' }).click();
  await expect(editor.getByRole('button', { name: 'No set date yet' })).toBeVisible();
  await expect(editor.getByRole('button', { name: 'Add reminder' })).toBeVisible();
  // Invitees: a subteam, an officer and a typed email, behind "Add guests or a subteam".
  await editor.getByRole('button', { name: 'Add guests or a subteam' }).click();
  await editor.getByLabel('Add a subteam').selectOption({ index: 1 });
  await editor.getByLabel('Add an officer').selectOption({ index: 1 });
  await editor.getByLabel('Add an email address').fill('not-an-email');
  await editor.getByRole('button', { name: 'Add', exact: true }).click();
  await expect(editor.getByText('Enter an email address like name@example.org.')).toBeVisible();
  await expect(editor.locator('.orgcal-invitee')).toHaveCount(2);
  // An address typed but never added with Add is still invited on save.
  await editor.getByLabel('Add an email address').fill('guest@example.org');
  await editor.getByLabel('Location').fill('Room 250');
  // Every two weeks until the end of April.
  await editor.getByLabel('Repeat').selectOption({ label: 'Every 2 weeks' });
  await editor.getByLabel(/^Until/).fill('2027-04-30');
  await editor.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(editor).toBeHidden();
  await expect(page.getByText(`“${title}” added to Internal Meetings.`)).toBeVisible();

  const saved = (await eventsIn(page, '2027-03-08', '2027-03-15')).find((e) => e.title === title)!;
  expect(saved, 'meeting saved').toBeTruthy();
  expect(saved.calendarKey).toBe('internal');
  expect(saved.invitees.map((i) => i.kind).sort()).toEqual(['email', 'subteam', 'user']);
  expect(saved.rrule).toMatch(/^RRULE:FREQ=WEEKLY;INTERVAL=2;UNTIL=20270501T065959Z$/);
  // The next occurrence is two weeks later, not one.
  expect((await eventsIn(page, '2027-03-15', '2027-03-22')).some((e) => e.id === saved.id)).toBe(false);
  expect((await eventsIn(page, '2027-03-22', '2027-03-29')).find((e) => e.id === saved.id)?.startsAt).toMatch(/^2027-03-24T14:00/);
  try {
    // Open the third occurrence (Mar 24) → Edit → rename: the series keeps its Mar 10 start.
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=2027-03-22`);
    await settle(page);
    const later = weekItem(page, phone(info.project.name), '2027-03-24', title);
    await later.click();
    const card = page.locator('dialog#orgcal-item');
    await expect(card.getByRole('heading', { name: title })).toBeVisible();
    await expect(card).toContainText('guest@example.org');
    await card.getByRole('button', { name: 'Edit' }).click();
    await expect(editor.getByLabel('Title')).toHaveValue(title);
    await expect(editor.getByLabel('Calendar')).toBeEnabled(); // a meeting can move to External (#188)
    await expect(editor).toContainText('Changes apply to every occurrence (series starts March 10, 2027).');
    // The card edits the series' date and time, never this occurrence's.
    await expect(editor.getByLabel('Date', { exact: true })).toHaveValue('2027-03-10');
    await expect(editor.getByLabel('Repeat')).toHaveValue('biweekly');
    await editor.getByLabel('Title').fill(`${title} v2`);
    await editor.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(editor).toBeHidden();
    await expect(page.getByText(`“${title} v2” saved.`)).toBeVisible();
    expect((await eventsIn(page, '2027-03-22', '2027-03-29')).find((e) => e.id === saved.id)?.title).toBe(`${title} v2`);
    expect((await eventsIn(page, '2027-03-08', '2027-03-15')).find((e) => e.id === saved.id)?.startsAt).toMatch(/^2027-03-10T14:00/);

    // From the same later occurrence, move the time to 3 PM: every occurrence moves, none is dropped.
    const renamedLater = weekItem(page, phone(info.project.name), '2027-03-24', `${title} v2`);
    await renamedLater.click();
    await card.getByRole('button', { name: 'Edit' }).click();
    await editor.getByLabel(/^Starts/).fill('15:00');
    await editor.getByLabel('Ends').fill('16:00');
    await editor.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(editor).toBeHidden();
    expect((await eventsIn(page, '2027-03-08', '2027-03-15')).find((e) => e.id === saved.id)?.startsAt).toMatch(/^2027-03-10T15:00/);
    expect((await eventsIn(page, '2027-03-22', '2027-03-29')).find((e) => e.id === saved.id)?.startsAt).toMatch(/^2027-03-24T15:00/);

    // The series' first date is locked; moving it takes the explicit Move series start action.
    await renamedLater.click();
    await card.getByRole('button', { name: 'Edit' }).click();
    await expect(editor.getByLabel('Date', { exact: true })).toBeDisabled();
    await editor.getByRole('button', { name: 'Move series start' }).click();
    await expect(editor).toContainText('occurrences before it are removed');
    await editor.getByLabel('Date', { exact: true }).fill('2027-03-17');
    await editor.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(editor).toBeHidden();
    expect((await eventsIn(page, '2027-03-08', '2027-03-15')).some((e) => e.id === saved.id)).toBe(false);
    expect((await eventsIn(page, '2027-03-15', '2027-03-22')).find((e) => e.id === saved.id)?.startsAt).toMatch(/^2027-03-17T15:00/);
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=2027-03-15`);
    await settle(page);

    // Open → Delete → confirm.
    const renamed = weekItem(page, phone(info.project.name), '2027-03-17', `${title} v2`);
    await renamed.click();
    await card.getByRole('button', { name: 'Delete' }).click();
    const confirm = page.locator('dialog#orgcal-delete');
    await expect(confirm).toContainText(`${title} v2`);
    await expect(confirm).toContainText('every occurrence included');
    await confirm.getByRole('button', { name: 'Delete meeting' }).click();
    await expect(confirm).toBeHidden();
    await expect(renamed).toHaveCount(0);
    expect((await eventsIn(page, '2027-03-08', '2027-04-05')).some((e) => e.id === saved.id)).toBe(false);
  } finally {
    await removeMeeting(page, saved.id);
  }
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('calendar: the empty state counts only the days on screen', async ({ page }) => {
  const errors = watchErrors(page);
  // The page reads a day of margin on each side; an item there must not hide "Nothing on the calendar".
  const m = await meeting(page, { title: `E2E margin ${stamp()}`, startsAt: '2027-05-17T09:30:00-07:00', endsAt: '2027-05-17T10:00:00-07:00' });
  try {
    await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ design: false, purchase: false, buildspace: false })));
    await page.goto('/calendar?view=week&w=2027-05-10');
    await settle(page);
    expect((await eventsIn(page, '2027-05-09', '2027-05-18')).some((e) => e.id === m.id)).toBe(true);
    await expect(page.locator('[data-state="empty"]')).toContainText('Nothing on the calendar');
    await expect(page.locator('[data-cal-event]')).toHaveCount(0);
    // Its own week shows it, without the empty state.
    await page.goto('/calendar?view=week&w=2027-05-17');
    await settle(page);
    await expect(page.locator('[data-state="empty"]')).toHaveCount(0);
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: a tentative range spans days in the all-day band', async ({ page }, info) => {
  const errors = watchErrors(page);
  const m = await meeting(page, { title: `E2E retreat ${stamp()}`, tentativeFrom: '2027-03-09', tentativeTo: '2027-03-12' });
  try {
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    await settle(page);
    if (phone(info.project.name)) {
      const row = page.locator('.oc-ag-list .oc-ag-i', { hasText: m.title });
      await expect(row).toHaveCount(1);
      await expect(row).toContainText('Tentative');
      await expect(row).toHaveClass(/is-tentative/);
    } else {
      const span = page.locator('.oc-wk-ad .oc-ad', { hasText: m.title });
      await expect(span).toHaveCount(1);
      await expect(span).toHaveClass(/is-tentative/);
      await expect(span).toContainText('Tentative');
      // Tuesday to Friday: four columns from the second.
      expect(await span.evaluate((el) => (el as HTMLElement).style.gridColumn)).toMatch(/^2 \/ span 4$/);
      // Month view: one dashed bar across the four days, not a chip a day.
      await page.goto('/calendar?view=month&m=2027-03');
      await settle(page);
      const bar = page.locator('.oc-mo .oc-mbar.is-tentative', { hasText: m.title });
      await expect(bar).toHaveCount(1);
      expect(await bar.evaluate((el) => (el as HTMLElement).style.gridColumn)).toMatch(/^2 \/ span 4$/);
      await expect(page.locator('.oc-md .oc-mi', { hasText: m.title })).toHaveCount(0);
      // Only the days the bar crosses make room for it: the Saturday after it has no gap.
      const lanes = (d: string) => page.locator(`.oc-md[data-date="${d}"]`).evaluate((el) => (el as HTMLElement).style.getPropertyValue('--lanes'));
      expect(await lanes('2027-03-10')).toBe('1');
      expect(await lanes('2027-03-13')).toBe('0');
    }
    // The card says it has no set date yet.
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}&id=${m.id}`);
    await settle(page);
    await expect(page.locator('dialog#orgcal-item')).toContainText('Tentative · no set date yet');
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: Events items are locked and link to their event', async ({ page }, info) => {
  const errors = watchErrors(page);
  const name = `E2E locked social ${stamp()}`;
  const r = await page.request.post('/api/events', { data: { name, hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00' } });
  expect(r.ok(), `create event → ${r.status()}`).toBe(true);
  const { event } = await r.json();
  try {
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    await settle(page);
    const item = weekItem(page, phone(info.project.name), '2027-03-11', name);
    await expect(item).toHaveAttribute('data-locked', 'true');
    await item.click();
    const card = page.locator('dialog#orgcal-item');
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('aria-labelledby', 'orgcal-item-title');
    await expect(card.locator('[data-item-kind="locked"]')).toBeVisible();
    await expect(card.getByRole('button', { name: 'Edit' })).toHaveCount(0);
    await expect(card.getByRole('button', { name: 'Delete' })).toHaveCount(0);
    const link = card.getByRole('link', { name: 'Open event' });
    await expect(link).toHaveAttribute('href', `/events?id=${event.id}`);
    // The message promises no email: nobody was added.
    await card.locator('[data-edit-audience]').click();
    await card.getByRole('button', { name: 'Save invitees' }).click();
    await expect(page.locator('.oc-toast')).toHaveText(`“Draft: ${name}” saved.`);
    // With its emails off, the card says so until they are on again.
    const silent = card.locator('[data-emails-off]');
    await expect(silent).toHaveCount(0);
    for (const on of [false, true]) {
      await card.locator('[data-edit-audience]').click();
      await card.locator('[data-send-invites]').setChecked(on);
      await card.getByRole('button', { name: 'Save invitees' }).click();
      await expect(silent).toHaveCount(on ? 0 : 1);
    }
    // A locked item can't be opened in the editor through the URL either.
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}&edit=event-${event.id}`);
    await settle(page);
    await expect(page.getByText('Weekly Programs and Events items are read-only here.')).toBeVisible();
    await expect(page.locator('dialog#orgcal-editor')).toBeHidden();
  } finally {
    await page.request.delete(`/api/events/${event.id}`);
  }
  // Weekly Programs sessions are locked too, and link to the Buildspace Programs tab.
  const pr = await page.request.post('/api/programs', { data: { trackId: 'buildspace', name: `E2E locked program ${stamp()}`, weekday: 2, startTime: '12:00', durationMin: 60, startsOn: '2027-03-01', endsOn: '2027-03-31' } });
  expect(pr.ok(), `create program → ${pr.status()}`).toBe(true);
  const { program } = await pr.json();
  try {
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    await settle(page);
    const session = weekItem(page, phone(info.project.name), '2027-03-09', program.name);
    await session.click();
    const card = page.locator('dialog#orgcal-item');
    await expect(card.getByRole('button', { name: 'Edit' })).toHaveCount(0);
    await expect(card.getByRole('link', { name: 'Open program' })).toHaveAttribute('href', `/buildspace-launchpad?tab=programs&program=${program.id}`);
  } finally {
    await page.request.delete(`/api/programs/${program.id}`);
  }
  expect(errors).toEqual([]);
});

test('calendar: overlays toggle off and on', async ({ page }, info) => {
  const errors = watchErrors(page);
  // Seeded Buildspace check-ins fall on Sundays; read the feed for a month that has them.
  const feed = await page.request.get('/api/calendar/feed?start=2026-11-01&end=2026-12-01&sources=buildspace-weekly');
  const items = (await feed.json()).items as { date: string }[];
  test.skip(items.length === 0, 'no seeded check-ins in this database');
  const day = items[0]!.date;
  const monday = (() => {
    const d = new Date(`${day}T12:00:00Z`);
    d.setUTCDate(d.getUTCDate() - ((d.getUTCDay() + 6) % 7));
    return d.toISOString().slice(0, 10);
  })();
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=${monday}`);
  await settle(page);
  const overlay = phone(info.project.name) ? page.locator('.oc-ag-list .oc-ag-i', { hasText: 'Weekly check-in due' }) : page.locator('.oc-wk-ad .oc-ad', { hasText: 'Weekly check-in due' });
  await expect(overlay.first()).toBeVisible();
  await openPanel(page);
  await page.locator('[data-overlay="buildspace"] input').uncheck();
  await expect(overlay).toHaveCount(0);
  await page.locator('[data-overlay="buildspace"] input').check();
  await closePanel(page);
  await expect(overlay.first()).toBeVisible();
  // Grouped: one entry per day, its card lists every check-in with a link.
  await overlay.first().click();
  const card = page.locator('dialog#orgcal-item');
  await expect(card.locator('[data-item-kind="overlay"]')).toBeVisible();
  await expect(card.locator('a[href^="/buildspace-launchpad"]').first()).toBeVisible();
  expect(errors).toEqual([]);
});

test('calendar: screenshots (SHOTS=org-calendar)', async ({ page }, info) => {
  const dir = shotsDir('org-calendar');
  test.skip(!dir || info.project.name === 'tablet', 'screenshots run only on request, at 1440 and 390');
  mkdirSync(dir, { recursive: true });
  const made: string[] = [];
  const add = async (body: Record<string, unknown>) => made.push((await meeting(page, body)).id);
  await add({ title: 'Officer sync', startsAt: '2027-03-09T18:00:00-08:00', endsAt: '2027-03-09T19:00:00-08:00', rrule: 'RRULE:FREQ=WEEKLY;UNTIL=20270401T065959Z', location: 'Zoom' });
  await add({ title: 'Budget review', startsAt: '2027-03-09T18:30:00-08:00', endsAt: '2027-03-09T20:00:00-08:00' });
  await add({ calendarKey: 'external', title: 'Sponsor call: Acme', startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T10:45:00-08:00', invitees: [{ kind: 'email', ref: 'partner@example.org' }] });
  await add({ title: 'Spring retreat planning', tentativeFrom: '2027-03-09', tentativeTo: '2027-03-12' });
  await add({ calendarKey: 'external', title: 'Career fair', startsAt: '2027-03-12', endsAt: '2027-03-13', allDay: true });
  const prog = await (await page.request.post('/api/programs', { data: { trackId: 'buildspace', name: 'buildspace build night', weekday: 1, startTime: '17:00', durationMin: 90, location: 'Room 101', startsOn: '2027-03-01', endsOn: '2027-04-30' } })).json();
  const ev = await (await page.request.post('/api/events', { data: { name: 'Spring Social', hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00' } })).json();
  try {
    for (const theme of THEMES) {
      await useTheme(page, theme);
      await page.evaluate((t) => localStorage.setItem('cseed-theme', t), theme);
      for (const [view, q] of [
        ['month', '?view=month&m=2027-03'],
        ['week', `?view=week&w=${WEEK}`],
      ] as const) {
        await page.goto(`/calendar${q}`);
        await settle(page);
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        await page.screenshot({ path: `${dir}/calendar-${view}-${info.project.name === 'phone' ? 390 : 1440}-${theme}.png`, fullPage: true });
      }
      await page.goto(`/calendar?view=week&w=${WEEK}&new=2027-03-10T14:00`);
      await settle(page);
      await expect(page.locator('dialog#orgcal-editor')).toBeVisible();
      await page.locator('dialog#orgcal-editor').getByLabel('Title').fill('Design sync');
      await page.screenshot({ path: `${dir}/calendar-create-${info.project.name === 'phone' ? 390 : 1440}-${theme}.png` });
    }
  } finally {
    for (const id of made) await removeMeeting(page, id);
    await page.request.delete(`/api/events/${ev.event.id}`);
    if (prog.program) await page.request.delete(`/api/programs/${prog.program.id}`);
  }
});

test('calendar: the panel folds to its rail and stays folded after a reload', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'phones open the panel as a sheet (covered below)');
  const errors = watchErrors(page);
  await page.goto(`/calendar?w=${WEEK}`);
  await settle(page);
  const cal = page.locator('.orgcal');
  if (info.project.name === 'tablet') {
    // Narrow screens start folded.
    await expect(cal).toHaveAttribute('data-folded', 'true');
    await page.getByRole('button', { name: 'Show the calendar panel' }).click();
  }
  await expect(cal).not.toHaveAttribute('data-folded', 'true');
  const fold = page.getByRole('button', { name: 'Collapse the calendar panel' });
  await expect(fold).toHaveAttribute('aria-expanded', 'true');
  await fold.click();
  await expect(cal).toHaveAttribute('data-folded', 'true');
  const rail = page.locator('.oc-rail');
  await expect(page.locator('.oc-panel-body')).toBeHidden();
  // The rail runs to the bottom of the window, without making the page scroll.
  const box = (await rail.boundingBox())!;
  expect(Math.round(box.y + box.height)).toBe(page.viewportSize()!.height);
  expect(await page.evaluate(() => document.documentElement.scrollHeight - innerHeight)).toBeLessThanOrEqual(0);
  // The rail keeps one swatch per calendar, so what shows can still change.
  await expect(rail.locator('[data-rail-cal]')).toHaveCount(4);
  await expect(rail.locator('[data-rail-cal="internal"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Show the calendar panel' })).toBeFocused();
  await page.reload();
  await settle(page);
  await expect(cal).toHaveAttribute('data-folded', 'true');
  await rail.locator('[data-rail-cal="internal"]').click();
  await expect(rail.locator('[data-rail-cal="internal"]')).toHaveAttribute('aria-pressed', 'false');
  await rail.locator('[data-rail-cal="internal"]').click();
  // Keyboard: the rail's toggle opens it again, and that is remembered too (at desktop width).
  await page.getByRole('button', { name: 'Show the calendar panel' }).focus();
  await page.keyboard.press('Enter');
  await expect(cal).not.toHaveAttribute('data-folded', 'true');
  if (info.project.name === 'desktop') {
    await page.reload();
    await settle(page);
    await expect(cal).not.toHaveAttribute('data-folded', 'true');
  }
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('calendar: Week by default, and the last view is remembered', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'phones open on the agenda (covered below)');
  const errors = watchErrors(page);
  await page.goto('/calendar');
  await settle(page);
  const tabs = page.getByRole('group', { name: 'Calendar view' });
  await expect(tabs.getByRole('button', { name: 'Week' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.oc-wk')).toBeVisible();
  await tabs.getByRole('button', { name: 'Month' }).click();
  await expect(page).toHaveURL(/view=month/);
  await expect(page.locator('.oc-mo')).toBeVisible();
  await page.goto('/calendar');
  await settle(page);
  await expect(tabs.getByRole('button', { name: 'Month' })).toHaveAttribute('aria-pressed', 'true');
  await tabs.getByRole('button', { name: 'Agenda' }).click();
  await expect(page.locator('.oc-ag .oc-ag-list')).toBeVisible();
  await page.reload();
  await settle(page);
  await expect(tabs.getByRole('button', { name: 'Agenda' })).toHaveAttribute('aria-pressed', 'true');
  // A link with its own view still wins.
  await page.goto('/calendar?view=week');
  await settle(page);
  await expect(page.locator('.oc-wk')).toBeVisible();
  expect(errors).toEqual([]);
});

test('calendar: the event popover opens beside its item and closes on Close, Esc and an outside click', async ({ page }, info) => {
  const errors = watchErrors(page);
  const m = await meeting(page, { title: `E2E popover ${stamp()}`, startsAt: '2027-04-07T11:00:00-07:00', endsAt: '2027-04-07T12:00:00-07:00', location: 'Room 12', description: 'Bring the poster drafts.' });
  try {
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=2027-04-05`);
    await settle(page);
    const item = weekItem(page, phone(info.project.name), '2027-04-07', m.title);
    const card = page.locator('dialog#orgcal-item');
    await item.click();
    await expect(card).toBeVisible();
    await expect(card.getByRole('heading', { name: m.title })).toBeFocused();
    await expect(card).toContainText('Room 12');
    await expect(card).toContainText('Bring the poster drafts.');
    for (const name of ['Edit', 'Delete', 'Copy link', 'Close']) await expect(card.getByRole('button', { name, exact: true })).toBeVisible();
    // No side drawer: a card beside the item, or a bottom sheet on a phone. It slides in first.
    await card.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
    const c = (await card.boundingBox())!;
    const vp = page.viewportSize()!;
    if (phone(info.project.name)) {
      expect(Math.round(c.y + c.height)).toBe(vp.height);
      expect(Math.round(c.width)).toBe(vp.width);
    } else {
      const b = (await item.boundingBox())!;
      // Beside it when there is room, else above or below; never on top of it.
      const apart = c.x >= b.x + b.width || c.x + c.width <= b.x || c.y >= b.y + b.height || c.y + c.height <= b.y;
      expect(apart, 'card sits next to the item without covering it').toBe(true);
      expect(c.width).toBeLessThan(480);
    }
    // Esc closes it and focus goes back to the item.
    await page.keyboard.press('Escape');
    await expect(card).toHaveCount(0);
    await expect(page).not.toHaveURL(/[?&]id=/);
    await expect(item).toBeFocused();
    // Close button.
    await item.click();
    await card.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(card).toHaveCount(0);
    // A click outside it.
    await item.click();
    await expect(card).toBeVisible();
    if (phone(info.project.name)) await page.mouse.click(vp.width / 2, 120);
    else await page.locator('.oc-tb-title').click();
    await expect(card).toHaveCount(0);
    // Edit turns it into the editor in place.
    await item.click();
    await card.getByRole('button', { name: 'Edit', exact: true }).click();
    const editor = page.locator('dialog#orgcal-editor');
    await expect(editor.getByLabel('Title')).toHaveValue(m.title);
    await expect(page.locator('dialog.drawer')).toHaveCount(0);
    // Esc and outside clicks never discard typed input: only Close or Cancel leave the editor.
    await page.keyboard.press('Escape');
    // A tap on the page title (on a phone, the scrim over it).
    const head = (await page.locator('#orgcal-period').boundingBox())!;
    await page.mouse.click(head.x + 10, head.y + head.height / 2);
    await expect(editor).toBeVisible();
    await editor.getByRole('button', { name: 'Close' }).click();
    await expect(editor).toHaveCount(0);
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: a link to one item opens its card on the item’s own week', async ({ page }) => {
  // Google event descriptions link to /calendar?id=<id> with no period.
  const m = await meeting(page, { title: `E2E deep link ${stamp()}`, startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T11:00:00-08:00' });
  try {
    await page.goto(`/calendar?id=${m.id}`);
    await settle(page);
    const card = page.locator('dialog#orgcal-item');
    await expect(card.getByRole('heading', { name: m.title })).toBeVisible();
    await expect(page).toHaveURL(/[?&]w=2027-03-08/);
    // "My meetings only" hides a meeting the viewer isn't invited to; its link still opens it.
    await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ mine: true })));
    await page.goto(`/calendar?id=${m.id}`);
    await settle(page);
    await expect(card.getByRole('heading', { name: m.title })).toBeVisible();
  } finally {
    await page.evaluate(() => localStorage.removeItem('cseed-orgcal-toggles'));
    await removeMeeting(page, m.id);
  }
});

test('calendar: "n more" opens that week without changing the remembered view', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'the phone month lists the picked day instead');
  const made: Created[] = [];
  for (const h of [10, 11, 12, 13]) made.push(await meeting(page, { title: `E2E busy ${h} ${stamp()}`, startsAt: `2027-07-14T${h}:00:00-07:00`, endsAt: `2027-07-14T${h}:30:00-07:00` }));
  try {
    await page.goto('/calendar?view=month&m=2027-07');
    await settle(page);
    await page.getByRole('group', { name: 'Calendar view' }).getByRole('button', { name: 'Month' }).click();
    await page.locator('.oc-md[data-date="2027-07-14"] .oc-more').click();
    await expect(page.locator('.oc-wk')).toBeVisible();
    await expect(page).toHaveURL(/w=2027-07-12/);
    await page.goto('/calendar');
    await settle(page);
    await expect(page.locator('.oc-mo')).toBeVisible();
  } finally {
    for (const m of made) await removeMeeting(page, m.id);
  }
});

test('calendar: drag down a day to draft a meeting of that length', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'mouse drag on the desktop week');
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  const errors = watchErrors(page);
  await page.goto('/calendar?view=week&w=2027-04-05');
  await settle(page);
  const col = page.locator('.oc-col[data-date="2027-04-08"]');
  const top = await hourY(page, '2027-04-08', 13);
  const box = (await col.boundingBox())!;
  const y = (hour: number) => top + (box.height / 24) * (hour - 13) + 4;
  const x = box.x + box.width / 2;
  await page.mouse.move(x, y(13));
  await page.mouse.down();
  await page.mouse.move(x, y(14), { steps: 5 });
  // The draft grows with the pointer before release.
  await expect(page.locator('[data-draft]')).toContainText('1–2:30 PM');
  await page.mouse.move(x, y(14.5) - 6, { steps: 3 });
  await page.mouse.up();
  await expect(page).toHaveURL(/new=2027-04-08T13(%3A|:)00-14(%3A|:)30/);
  const editor = page.locator('dialog#orgcal-editor');
  await expect(editor).toBeVisible();
  await expect(editor.getByRole('heading', { name: 'New meeting' })).toBeVisible();
  await expect(editor.getByLabel('Date', { exact: true })).toHaveValue('2027-04-08');
  await expect(editor.getByLabel(/^Starts/)).toHaveValue('13:00');
  await expect(editor.getByLabel('Ends')).toHaveValue('14:30');
  // The small draft card: guests and reminders wait behind a disclosure.
  await expect(editor.getByLabel('Add a subteam')).toBeHidden();
  await expect(page.locator('[data-draft]')).toBeVisible();
  // Create → Meeting opens the same card.
  await editor.getByRole('button', { name: 'Cancel' }).click();
  await expect(editor).toHaveCount(0);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Meeting/ }).click();
  await expect(editor.getByRole('heading', { name: 'New meeting' })).toBeVisible();
  expect(errors).toEqual([]);
});

test('calendar: a field used as soon as the editor or the panel sheet opens keeps the focus', async ({ page }, info) => {
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=2027-04-05`);
  await settle(page);
  const editor = page.locator('dialog#orgcal-editor');
  const create = async () => {
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await page.getByRole('menuitem', { name: /^Meeting/ }).click();
  };
  await create();
  await expect(editor.locator('#orgcal-editor-title')).toBeFocused();
  await editor.getByRole('button', { name: 'Cancel' }).click();
  await expect(editor).toHaveCount(0);

  await focusAtOnce(page, '#mt-title');
  await create();
  await expect(editor).toBeVisible();
  await drawn(page);
  await page.keyboard.type('Weekly sync');
  await expect(editor.getByLabel('Title')).toHaveValue('Weekly sync');
  if (!phone(info.project.name)) return;

  await editor.getByRole('button', { name: 'Cancel' }).click();
  await focusAtOnce(page, '.oc-panel[data-sheet] .oc-panel-close');
  await page.getByRole('button', { name: 'Calendars', exact: true }).click();
  await expect(page.locator('.oc-panel-close')).toBeFocused();
  await drawn(page);
  await expect(page.locator('.oc-panel-close')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.locator('.oc-sheet-btn')).toBeFocused();
});

test('calendar: Create Meeting in the current week starts at the next hour', async ({ page }, info) => {
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  await page.clock.setFixedTime(new Date('2027-03-10T14:40:00-08:00'));
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
  await settle(page);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Meeting/ }).click();
  await expect(page.locator('dialog#orgcal-editor').getByLabel(/^Starts/)).toHaveValue('15:00');
});

test('calendar: Create Deadline late on Sunday keeps Sunday', async ({ page }, info) => {
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  await page.clock.setFixedTime(new Date('2027-03-14T23:30:00-07:00'));
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
  await settle(page);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Deadline/ }).click();
  await expect(page.locator('dialog#orgcal-editor').getByLabel('Due', { exact: true })).toHaveValue('2027-03-14');
});

test('calendar: edit another officer’s deadline from its link with My meetings only', async ({ page }) => {
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  const saved = await meeting(page, {
    kind: 'deadline', title: `Report ${stamp()}`, startsAt: WEEK, endsAt: '2027-03-09', allDay: true,
    invitees: [{ kind: 'user', ref: 'user-marcus' }], sendInvites: false,
  });
  try {
    await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ mine: true })));
    await page.goto(`/calendar?id=${saved.id}&m=2027-03`);
    const card = page.locator('#orgcal-item');
    await expect(card).toContainText(saved.title);
    await card.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(page.locator('dialog#orgcal-editor').getByRole('heading', { name: 'Edit deadline' })).toBeVisible();
    const editor = page.locator('dialog#orgcal-editor');
    await editor.getByPlaceholder('What is due?').fill(`${saved.title} new`);
    await editor.getByRole('button', { name: 'Save' }).click();
    await expect(editor).toHaveCount(0);
    await page.goBack();
    await expect(page.locator('#orgcal-item')).toContainText(`${saved.title} new`);
  } finally {
    await removeMeeting(page, saved.id);
  }
});

test('calendar: mark a deadline as done and undo from Home', async ({ page }, info) => {
  await page.clock.setFixedTime(new Date('2027-03-09T12:00:00-08:00'));
  const { widgetLayout } = await (await page.request.get('/api/me/prefs')).json();
  const saved = await meeting(page, {
    kind: 'deadline', title: `Grant report ${stamp()}`, startsAt: WEEK, endsAt: '2027-03-09', allDay: true,
    invitees: [{ kind: 'user', ref: 'user-marcus' }], sendInvites: false,
  });
  try {
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: [{ id: 'calendar', size: '2x2' }] } });
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    const item = page.locator(`[data-cal-event^="${saved.id}"]`).first();
    await item.click();
    const card = page.locator('#orgcal-item');
    const heading = card.getByRole('heading', { level: 2 });
    await expect(heading).toHaveText(saved.title);
    const done = `Done · ${saved.title}`;
    let release!: () => void;
    const hold = new Promise<void>((resolve) => { release = resolve; });
    const list = '**/api/orgcal/events?*';
    await page.route(list, async (route) => {
      await hold;
      await route.continue();
    }, { times: 1 });
    try {
      const reload = page.waitForRequest(list);
      await card.getByRole('button', { name: 'Mark as done' }).click();
      await reload;
      await expect(heading).toHaveText(done);
      await expect(card.getByRole('button', { name: 'Mark as not done' })).toBeEnabled();
      await expect(item).toContainText(done);
    } finally {
      release();
    }
    await card.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(item).toContainText(done);
    if (phone(info.project.name)) {
      await page.goto(`/calendar?view=week&w=${WEEK}`);
      await expect(item).toContainText(done);
    }
    await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ mine: true })));
    await page.goto('/');
    const chip = page.locator('.cal-chip', { hasText: saved.title });
    await expect(chip).toContainText(done);
    await chip.click();
    await expect(heading).toHaveText(done);
    await card.getByRole('button', { name: 'Mark as not done' }).click();
    await expect(heading).toHaveText(saved.title);
    await page.goto('/');
    await expect(chip.locator('span')).toHaveText(saved.title);
  } finally {
    await page.request.put('/api/me/prefs', { data: { widgetLayout } });
    await removeMeeting(page, saved.id);
  }
});

test('calendar: save a deadline in another week with My meetings only and open it from Home', async ({ page }, info) => {
  const title = `Report ${stamp()}`;
  await page.clock.setFixedTime(new Date('2027-03-02T12:00:00-08:00'));
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ mine: true })));
  await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
  await settle(page);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Deadline/ }).click();
  const editor = page.locator('dialog#orgcal-editor');
  await expect(editor.getByLabel('Due', { exact: true })).toHaveValue(WEEK);
  await editor.getByPlaceholder('What is due?').fill(title);
  await editor.getByRole('button', { name: 'Save' }).click();
  await expect(editor).toHaveCount(0);
  const saved = (await eventsIn(page, WEEK, '2027-03-15')).find((e) => e.title === title)!;
  const { widgetLayout } = await (await page.request.get('/api/me/prefs')).json();
  try {
    await expect(page.locator(`[data-cal-event^="${saved.id}"]`)).toHaveCount(1);
    await page.request.put('/api/me/prefs', { data: { widgetLayout: [{ id: 'calendar', size: '2x2' }] } });
    await page.clock.setFixedTime(new Date('2027-03-09T12:00:00-08:00'));
    await page.goto('/');
    const chip = page.locator('.cal-chip', { hasText: title });
    await expect(chip).toHaveAttribute('href', `/calendar?id=${saved.id}&m=2027-03`);
    await chip.click();
    const card = page.locator('#orgcal-item');
    await expect(card).toContainText(title);
    await card.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(editor.getByRole('button', { name: /^Add someone/ })).toBeVisible();
  } finally {
    await page.request.put('/api/me/prefs', { data: { widgetLayout } });
    await removeMeeting(page, saved.id);
  }
});

test('calendar: Create offers a meeting or a deadline; a deadline is a flagged day item', async ({ page }, info) => {
  const errors = watchErrors(page);
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  await page.evaluate(() => localStorage.setItem('cseed-orgcal-toggles', JSON.stringify({ mine: true })));
  const title = `E2E deadline ${info.project.name} ${stamp()}`;
  await page.goto(`/calendar?view=${phone(info.project.name) ? 'agenda' : 'month'}&w=${WEEK}&m=2027-03`);
  await settle(page);
  const create = page.getByRole('button', { name: 'Create', exact: true });
  await expect(create).toHaveAttribute('aria-haspopup', 'menu');
  await create.click();
  const menu = page.getByRole('menu', { name: 'Create' });
  await expect(menu.getByRole('menuitem')).toHaveText([/^Meeting/, /^Deadline \/ task/]);
  // Escape closes the menu and returns to the button. The menu hears it once it has the focus.
  await expect(menu.getByRole('menuitem').first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(create).toBeFocused();
  await create.click();
  await menu.getByRole('menuitem', { name: /^Deadline/ }).click();
  await expect(page).toHaveURL(/kind=deadline/);
  const editor = page.locator('dialog#orgcal-editor');
  await expect(editor.getByRole('heading', { name: 'New deadline' })).toBeVisible();
  // One due date: no times, no place, no repeat.
  await expect(editor.getByLabel(/^Starts/)).toHaveCount(0);
  await expect(editor.getByLabel('Location')).toHaveCount(0);
  await expect(editor.getByLabel('Repeat')).toHaveCount(0);
  await expect(editor.locator('[data-send-invites]')).toHaveCount(0);
  await editor.getByRole('button', { name: /^Add someone/ }).click();
  await editor.getByLabel('Add a subteam').selectOption({ index: 1 });
  await editor.getByLabel('Add an officer').selectOption('user-priya');
  await expect(editor.locator('[data-send-invites]')).toBeChecked();
  await editor.getByPlaceholder('What is due?').fill(title);
  await editor.getByLabel('Due', { exact: true }).fill('2027-03-11');
  await editor.getByRole('button', { name: 'Save' }).click();
  await expect(editor).toHaveCount(0);
  const saved = (await eventsIn(page, '2027-03-08', '2027-03-15')).find((e) => e.title === title) as { id: string; kind?: string; startsAt: string | null; invitees: { kind: string }[]; sendInvites: boolean } | undefined;
  expect(saved?.kind).toBe('deadline');
  expect(saved?.invitees.map((i) => i.kind).sort()).toEqual(['subteam', 'user']);
  expect(saved?.sendInvites).toBe(true);
  expect(saved?.startsAt).toBe('2027-03-11');
  try {
    const item = page.locator(`[data-cal-event^="${saved!.id}"]`).first();
    await expect(item).toBeVisible();
    await expect(item.locator('.oc-flag')).toBeVisible();
    await item.click();
    const card = page.locator('#orgcal-item');
    await expect(card.locator('[data-item-kind="deadline"]')).toBeVisible();
    await expect(card).toContainText('Due March 11, 2027');
    await expect(card.locator('[data-rsvp-buttons]')).toHaveCount(0);
    // Google isn't connected here, so deleting doesn't claim to touch it.
    await card.getByRole('button', { name: 'Delete' }).click();
    const confirm = page.locator('dialog#orgcal-delete');
    await expect(confirm).toContainText(`“${title}” will be removed from the dashboard.`);
    await expect(confirm).not.toContainText('Google');
    await confirm.getByRole('button', { name: 'Delete deadline' }).click();
    await expect(page.locator(`[data-cal-event^="${saved!.id}"]`)).toHaveCount(0);
  } finally {
    await removeMeeting(page, saved!.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: the grid shows an arrow over empty time and a pointer over items; the view pill slides', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'phones have no pointer; their view pill is covered below');
  const made = await meeting(page, { title: `E2E cursor ${stamp()}`, startsAt: '2027-03-09T10:00:00-08:00', endsAt: '2027-03-09T11:00:00-08:00', sendInvites: false });
  try {
    await page.goto(`/calendar?view=week&w=${WEEK}`);
    await settle(page);
    const cursor = (sel: string) => page.locator(sel).first().evaluate((el) => getComputedStyle(el).cursor);
    expect(await cursor('.oc-col')).toBe('auto');
    expect(await cursor(`[data-cal-event^="${made.id}"]`)).toBe('pointer');
    const tabs = page.getByRole('group', { name: 'Calendar view' });
    const ind = tabs.locator('.oc-tabs-ind');
    const left = async () => (await ind.boundingBox())!.x;
    const week = await left();
    await tabs.getByRole('button', { name: 'Month' }).click();
    expect(await cursor('.oc-md')).toBe('auto');
    await expect.poll(left).toBeGreaterThan(week + 20);
    const month = (await tabs.getByRole('button', { name: 'Month' }).boundingBox())!;
    await expect.poll(async () => Math.abs((await left()) - month.x)).toBeLessThan(2);
  } finally {
    await removeMeeting(page, made.id);
  }
});

test('calendar: the view pill slides, and stops sliding under reduced motion', async ({ page }) => {
  await page.goto(`/calendar?view=agenda&w=${WEEK}`);
  await settle(page);
  const tabs = page.getByRole('group', { name: 'Calendar view' });
  const ind = tabs.locator('.oc-tabs-ind');
  await expect(tabs).toHaveAttribute('data-ready', 'true');
  const slides = () => ind.evaluate((el) => getComputedStyle(el).transitionDuration.split(',').some((d) => parseFloat(d) > 0));
  expect(await slides()).toBe(true);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect(await slides()).toBe(false);
  // It still lands under the chosen view, in one step.
  await tabs.getByRole('button', { name: 'Month' }).click();
  const month = (await tabs.getByRole('button', { name: 'Month' }).boundingBox())!;
  await expect.poll(async () => Math.abs((await ind.boundingBox())!.x - month.x)).toBeLessThan(2);
  expect(await ind.evaluate((el) => el.getAnimations().length)).toBe(0);
});

test('calendar: the phone title stays clear of the controls in the longest month', async ({ page }, info) => {
  test.skip(!phone(info.project.name), 'phone layout');
  for (const width of [360, 375, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto('/calendar?w=2026-09-14&m=2026-09');
    await settle(page);
    const title = page.locator('#orgcal-period');
    await expect(title).toContainText('September 2026');
    // The text itself, not its box: nowrap text can spill out of a box that looks fine.
    const t = await title.evaluate((el) => {
      const r = document.createRange();
      r.setStart(el, 0);
      r.setEndAfter(el.querySelector('.oc-tb-y')!);
      const b = r.getBoundingClientRect();
      return { left: b.left, right: b.right, top: b.top, bottom: b.bottom, size: parseFloat(getComputedStyle(el).fontSize) };
    });
    // Still a headline.
    expect(t.size).toBeGreaterThanOrEqual(28);
    const controls = page.locator('.oc-tb :is(button):visible');
    expect(await controls.count()).toBe(8); // Today, ‹, ›, three views, Calendars, Create
    for (const b of await controls.all()) {
      const c = (await b.boundingBox())!;
      const name = `${await b.getAttribute('aria-label')} ${await b.textContent()} at ${width}px`;
      const apart = t.right <= c.x || t.left >= c.x + c.width || t.bottom <= c.y || t.top >= c.y + c.height;
      expect(apart, `the title is clear of ${name}`).toBe(true);
      expect(c.x + c.width, `${name} is on screen`).toBeLessThanOrEqual(width);
    }
    const filter = page.getByRole('button', { name: 'Calendars', exact: true });
    await expect(filter).toHaveAttribute('title', 'Calendars');
    expect(await overflow(page)).toEqual([]);
  }
});

test('calendar: phones switch between agenda, a three-day week and a month of dots', async ({ page }, info) => {
  test.skip(!phone(info.project.name), 'phone layout');
  const errors = watchErrors(page);
  // Friday 12 March 2027: the week opens on today, past the first three days.
  await page.clock.setFixedTime(new Date('2027-03-12T10:00:00-08:00'));
  const m = await meeting(page, { title: `E2E phone ${stamp()}`, startsAt: '2027-03-17T10:00:00-07:00', endsAt: '2027-03-17T11:00:00-07:00', sendInvites: false });
  try {
    await page.goto('/calendar');
    await settle(page);
    const tabs = page.getByRole('group', { name: 'Calendar view' });
    await expect(tabs.getByRole('button', { name: 'Agenda' })).toHaveAttribute('aria-pressed', 'true');

    // Month: pick a day, its items are listed under the dots; ‹ › step months.
    await tabs.getByRole('button', { name: 'Month' }).click();
    const month = page.locator('.oc-mp');
    await expect(month.locator('[data-date="2027-03-12"]')).toHaveAttribute('aria-pressed', 'true');
    const seventeenth = month.locator('[data-date="2027-03-17"]');
    await expect(seventeenth.locator('.oc-sd-dots i')).not.toHaveCount(0);
    await seventeenth.click();
    const listed = month.locator('.oc-ag-i', { hasText: m.title });
    await expect(listed).toBeVisible();
    await listed.click();
    await expect(page.locator('dialog#orgcal-item').getByRole('heading', { name: m.title })).toBeFocused();
    await page.keyboard.press('Escape');
    expect(await overflow(page)).toEqual([]);
    // Create starts on the picked day.
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await page.getByRole('menuitem', { name: /^Deadline/ }).click();
    const editor = page.locator('dialog#orgcal-editor');
    await expect(editor.getByLabel('Due', { exact: true })).toHaveValue('2027-03-17');
    await editor.getByRole('button', { name: 'Cancel' }).click();

    // Week: opens on the picked day, three days wide, hours pinned; it scrolls, the page doesn't.
    await tabs.getByRole('button', { name: 'Week' }).click();
    const scroller = page.locator('.oc-wk-scroll');
    const gutter = async () => (await page.locator('.oc-wk-gut').boundingBox())!;
    const col = async (d: string) => (await page.locator(`.oc-col[data-date="${d}"]`).boundingBox())!;
    await expect.poll(async () => Math.abs((await col('2027-03-17')).x - ((await gutter()).x + (await gutter()).width))).toBeLessThan(3);
    const pane = (await scroller.boundingBox())!;
    expect((await col('2027-03-17')).width * 3).toBeCloseTo(pane.width - (await gutter()).width, -1);
    expect(pane.y + pane.height).toBeLessThanOrEqual(page.viewportSize()!.height);
    await scroller.evaluate((el) => (el.scrollLeft = 0));
    await expect.poll(async () => Math.abs((await col('2027-03-15')).x - ((await gutter()).x + (await gutter()).width))).toBeLessThan(3);
    expect((await gutter()).x).toBeCloseTo(pane.x, 0);
    expect(await overflow(page)).toEqual([]);
    // Today comes back to today's column, and the choice is remembered.
    await page.getByRole('button', { name: 'Today', exact: true }).click();
    const today = page.locator('.oc-col[data-date="2027-03-12"]');
    await expect(today).toBeInViewport();
    // The overlays add the all-day row, which moves the hours: let them land before the tap below.
    const feed = page.waitForResponse(/\/api\/calendar\/feed/);
    await page.goto('/calendar');
    await feed;
    await settle(page);
    await expect(page.locator('.oc-wk-ad')).toBeVisible();
    await expect(tabs.getByRole('button', { name: 'Week' })).toHaveAttribute('aria-pressed', 'true');
    await expect(today).toBeInViewport();
    // A tap on an empty slot starts an event there.
    await page.locator('.oc-col[data-date="2027-03-12"]').tap({ position: { x: 40, y: (await col('2027-03-12')).height * (15.25 / 24) } });
    await expect(page).toHaveURL(/new=2027-03-12T15(%3A|:)00/);
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: Escape closes an item as soon as it has the focus', async ({ page }, info) => {
  await page.clock.setFixedTime(new Date('2027-03-12T10:00:00-08:00'));
  const m = await meeting(page, { title: `E2E escape ${stamp()}`, startsAt: '2027-03-12T10:00:00-08:00', endsAt: '2027-03-12T11:00:00-08:00', sendInvites: false });
  try {
    await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
    await settle(page);
    // Before the next frame: a real key can come that soon, but not every time.
    await page.evaluate(() => document.addEventListener('focusin', (e) => {
      const title = e.target as HTMLElement;
      if (!title.matches('[data-pop-title]')) return;
      queueMicrotask(() => {
        title.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
        document.body.dataset.escaped = 'yes';
      });
    }));
    const item = page.locator('.oc-main [data-cal-event]', { hasText: m.title }).filter({ visible: true }).first();
    await item.click();
    await expect(page.locator('body[data-escaped]')).toHaveCount(1);
    await expect(page.locator('dialog#orgcal-item')).toHaveCount(0);
    await expect(page).not.toHaveURL(/[?&]id=/);
    await expect(item).toBeFocused();
  } finally {
    await removeMeeting(page, m.id);
  }
});

test('calendar: the phone week names a range that began before the days on screen', async ({ page }, info) => {
  test.skip(!phone(info.project.name), 'phone layout');
  await page.clock.setFixedTime(new Date('2027-03-18T10:00:00-07:00'));
  const range = await meeting(page, { title: `E2E retreat ${stamp()}`, startsAt: '2027-03-15', endsAt: '2027-03-20', allDay: true, sendInvites: false });
  const maybe = await meeting(page, { title: `E2E offsite ${stamp()}`, tentativeFrom: '2027-03-16', tentativeTo: '2027-03-19', sendInvites: false });
  const hour = await meeting(page, { title: `E2E hour ${stamp()}`, startsAt: '2027-03-18T10:00:00-07:00', endsAt: '2027-03-18T11:00:00-07:00', sendInvites: false });
  try {
    await page.goto('/calendar?view=week');
    await settle(page);
    const gutter = (await page.locator('.oc-wk-gut').boundingBox())!;
    const edge = gutter.x + gutter.width;
    const titleX = (t: string) => page.locator('.oc-wk-ad .oc-ad', { hasText: t }).locator('.oc-ad-t').evaluate((el) => el.getBoundingClientRect().left);
    // Opens on Thursday: both bars began earlier, and their titles start at Thursday.
    await expect.poll(async () => Math.abs((await page.locator('.oc-col[data-date="2027-03-18"]').boundingBox())!.x - edge)).toBeLessThan(3);
    for (const m of [range, maybe]) {
      await expect.poll(async () => (await titleX(m.title)) - edge).toBeGreaterThanOrEqual(0);
      expect((await titleX(m.title)) - edge).toBeLessThan(20);
    }
    // Back at Monday, each title is at its own bar's start.
    await page.locator('.oc-wk-scroll').evaluate((el) => (el.scrollLeft = 0));
    const start = async (d: string) => (await page.locator(`.oc-col[data-date="${d}"]`).boundingBox())!.x;
    for (const [m, d] of [[range, '2027-03-15'], [maybe, '2027-03-16']] as const) await expect.poll(async () => Math.abs((await titleX(m.title)) - (await start(d)) - 11)).toBeLessThan(5);
    // An hour-long item shows only its title here; its name still has the time.
    const item = page.getByRole('button', { name: new RegExp(`${hour.title}.*10–11 AM`) });
    await expect(item).toHaveCount(1);
    expect((await item.locator('.oc-ev-m').boundingBox())!.width).toBeLessThanOrEqual(1);
  } finally {
    for (const m of [range, maybe, hour]) await removeMeeting(page, m.id);
  }
});

test('calendar: after stepping months on a phone, Week opens on the day picked', async ({ page }, info) => {
  test.skip(!phone(info.project.name), 'phone layout');
  await page.clock.setFixedTime(new Date('2027-04-14T10:00:00-07:00'));
  await page.goto('/calendar?view=month');
  await settle(page);
  const picked = page.locator('.oc-mp [aria-pressed="true"]');
  await expect(picked).toHaveAttribute('data-date', '2027-04-14');
  // May 1 is a Saturday, in a week that starts in April.
  await page.getByRole('button', { name: 'Next month', exact: true }).click();
  await expect(picked).toHaveAttribute('data-date', '2027-05-01');
  const tabs = page.getByRole('group', { name: 'Calendar view' });
  await tabs.getByRole('button', { name: 'Week' }).click();
  await expect(page.locator('.oc-col[data-date="2027-05-01"]')).toBeInViewport();
  await expect(page.locator('.oc-col[data-date="2027-04-28"]')).not.toBeInViewport();
  // Back to this month picks today again.
  await page.goto('/calendar?view=month&m=2027-05&w=2027-04-26');
  await settle(page);
  await page.getByRole('button', { name: 'Previous month', exact: true }).click();
  await expect(picked).toHaveAttribute('data-date', '2027-04-14');
});

test('calendar: a meeting with notes over the limit can still be edited', async ({ page }) => {
  const m = await meeting(page, { title: `E2E notes ${stamp()}`, startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T11:00:00-08:00', sendInvites: false });
  // Only an import from Google can bring notes this long.
  const notes = 'n'.repeat(10001);
  await page.route('**/api/orgcal/events?**', async (route) => {
    const r = await route.fetch();
    const data = await r.json();
    await route.fulfill({ response: r, json: { ...data, events: data.events.map((e: Created) => (e.id === m.id ? { ...e, description: notes } : e)) } });
  });
  try {
    await page.goto(`/calendar?w=${WEEK}&edit=${m.id}`);
    await settle(page);
    const editor = page.locator('dialog#orgcal-editor');
    await expect(editor.locator('[data-rich-text="mt-description"]')).toHaveAttribute('data-state', 'ready');
    await editor.getByLabel('Location').fill('Room 5');
    const sent = page.waitForRequest((r) => r.method() === 'PATCH' && r.url().endsWith(`/api/orgcal/events/${m.id}`));
    const listed = page.waitForResponse((r) => r.request().method() === 'GET' && r.url().includes('/api/orgcal/events?'));
    await editor.getByRole('button', { name: 'Save', exact: true }).click();
    expect((await sent).postDataJSON()).toEqual({ location: 'Room 5' });
    await expect(editor).toBeHidden();
    await listed; // the save reloads the list through the route
  } finally {
    await page.unrouteAll({ behavior: 'wait' });
    await removeMeeting(page, m.id);
  }
});

test('calendar: deleting a meeting just created still warns about Google and its emails', async ({ page }) => {
  // Connected, but the meeting's Google id hasn't reached this page yet.
  await page.route('**/api/orgcal/calendars', async (route) => {
    const r = await route.fetch();
    await route.fulfill({ response: r, json: { ...(await r.json()), googleConnected: true } });
  });
  const m = await meeting(page, { title: `E2E new ${stamp()}`, startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T11:00:00-08:00', invitees: [{ kind: 'email', ref: 'guest@example.org' }], sendInvites: true });
  try {
    await page.goto(`/calendar?w=${WEEK}&delete=${m.id}`);
    await settle(page);
    const confirm = page.locator('dialog#orgcal-delete');
    await expect(confirm).toContainText('from the dashboard and from Google Calendar.');
    await expect(confirm).toContainText('Invitees are told it was cancelled.');
  } finally {
    await removeMeeting(page, m.id);
  }
});

test('calendar: polish screenshots (SHOTS=calendar-redesign)', async ({ page }, info) => {
  const dir = shotsDir('calendar-redesign');
  test.skip(!dir || info.project.name === 'tablet', 'screenshots run only on request, at 1440 and 390');
  test.setTimeout(240_000);
  mkdirSync(dir, { recursive: true });
  const w = phone(info.project.name) ? 390 : 1440;
  // Wednesday 10 March 2027, 2:40 PM Pacific: the week of the 8th holds today and its now line.
  await page.clock.setFixedTime(new Date('2027-03-10T14:40:00-08:00'));
  const made: string[] = [];
  const add = async (body: Record<string, unknown>) => made.push((await meeting(page, body)).id);
  const at = (d: string, hm: string) => `2027-03-${d}T${hm}:00-08:00`;
  await add({ title: 'Early run club', startsAt: at('11', '06:00'), endsAt: at('11', '07:00'), location: 'Track' });
  await add({ title: 'Leadership standup', startsAt: at('08', '09:30'), endsAt: at('08', '10:00') });
  await add({ title: 'Design team standup', startsAt: at('09', '12:00'), endsAt: at('09', '12:30') });
  await add({ calendarKey: 'external', title: 'Sponsor call: Acme', startsAt: at('10', '10:00'), endsAt: at('10', '10:45'), invitees: [{ kind: 'email', ref: 'partner@example.org' }] });
  await add({ calendarKey: 'external', title: 'Alumni panel planning', startsAt: at('10', '13:00'), endsAt: at('10', '14:00'), location: 'Google Meet' });
  await add({ title: 'Marketing sync', startsAt: at('11', '16:00'), endsAt: at('11', '17:00'), location: 'Engineering 2' });
  await add({ title: 'Officer sync', startsAt: at('09', '18:00'), endsAt: at('09', '19:00'), rrule: 'RRULE:FREQ=WEEKLY;UNTIL=20270401T065959Z', location: 'Zoom' });
  await add({ title: 'Budget review', startsAt: at('09', '18:30'), endsAt: at('09', '20:00') });
  await add({ title: 'Treasurer handoff', startsAt: at('09', '19:00'), endsAt: at('09', '20:00') });
  await add({ title: 'Spring retreat planning', tentativeFrom: '2027-03-09', tentativeTo: '2027-03-12' });
  await add({ calendarKey: 'external', title: 'Career fair', startsAt: '2027-03-12', endsAt: '2027-03-13', allDay: true });
  const ev = await (await page.request.post('/api/events', { data: { name: 'Spring Social', startsAt: at('12', '18:00'), endsAt: at('12', '20:00') } })).json();
  const shot = async (name: string, clip?: { x: number; y: number; width: number; height: number }) => page.screenshot({ path: `${dir}/${name}-${w}-${theme}.png`, clip });
  let theme = THEMES[0]!;
  try {
    for (theme of THEMES) {
      await page.addInitScript((t) => localStorage.setItem('cseed-theme', t), theme);
      const feed = page.waitForResponse(/\/api\/calendar\/feed/);
      await page.goto(`/calendar?view=${listView(info.project.name)}&w=${WEEK}`);
      await feed;
      await settle(page);
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
      if (phone(info.project.name)) {
        await shot('agenda');
        await page.getByRole('button', { name: 'Calendars', exact: true }).click();
        await expect(page.locator('.oc-panel-body')).toBeVisible();
        await shot('panel-sheet');
        await page.keyboard.press('Escape');
        continue;
      }
      await expect(page.locator('.orgcal[data-folded]')).toHaveCount(0);
      await shot('week-open');
      // The cascade on Tuesday evening, close up.
      const tue = (await page.locator('.oc-col[data-date="2027-03-09"]').boundingBox())!;
      const six = await hourY(page, '2027-03-09', 18);
      await shot('overlap', { x: tue.x - 70, y: six - 40, width: tue.width + 140, height: 200 });
      await scrollWeek(page, 0);
      await shot('week-early');
      await scrollWeek(page, 99999);
      await shot('week-late');
      // A calendar and an overlay turned off: empty rings in the panel, their items gone.
      for (const sel of ['[data-cal="external"] input', '[data-overlay="purchase"] input']) await page.locator(sel).uncheck();
      await page.mouse.move(800, 60);
      await shot('toggled-off');
      for (const sel of ['[data-cal="external"] input', '[data-overlay="purchase"] input']) await page.locator(sel).check();
      await page.getByRole('button', { name: 'Collapse the calendar panel' }).click();
      await expect(page.locator('.orgcal[data-folded]')).toHaveCount(1);
      await page.getByRole('button', { name: 'Today', exact: true }).click();
      // No hover fill on Today in the shot.
      await page.mouse.move(800, 60);
      await shot('week-rail');
      await page.getByRole('button', { name: 'Show the calendar panel' }).click();
      await page.goto('/calendar?view=month&m=2027-03');
      await settle(page);
      await shot('month');
    }
  } finally {
    for (const id of made) await removeMeeting(page, id);
    if (ev.event) await page.request.delete(`/api/events/${ev.event.id}`);
  }
});

test('calendar: the week covers the whole day under sticky headers and opens on the now line', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'checked against the wide grid');
  const errors = watchErrors(page);
  // Wednesday 7 April 2027, 6 AM Pacific: the week of the 5th holds today.
  await page.clock.setFixedTime(new Date('2027-04-07T06:00:00-07:00'));
  const feed = page.waitForResponse(/\/api\/calendar\/feed/);
  await page.goto('/calendar?view=week&w=2027-04-05');
  await feed;
  await settle(page);
  const scroller = page.locator('.oc-wk-scroll');
  const headBox = async () => (await page.locator('.oc-wk-head').boundingBox())!;
  // How far the now line sits from a third of the way down the pane under the headers.
  const offThird = async () => {
    const [h, p, n] = [await headBox(), (await scroller.boundingBox())!, (await now.boundingBox())!];
    return Math.abs(n.y - (h.y + h.height + (p.y + p.height - h.y - h.height) / 3));
  };
  // 0:00–24:00 in half hours; the gutter labels 1 AM to 11 PM.
  await expect(page.locator('.oc-wk')).toHaveAttribute('style', /--rows: ?48/);
  await expect(page.locator('.oc-hr').first()).toHaveText('1 AM');
  await expect(page.locator('.oc-hr').last()).toHaveText('11 PM');
  // The now line sits about a third of the way down the pane.
  const now = page.locator('.oc-col[data-date="2027-04-07"] .oc-now');
  await expect(now).toBeVisible();
  await expect.poll(offThird).toBeLessThan(24);

  // Centred headers: the weekday over the number on each column; today's number in a disc.
  const dh = page.locator('.oc-dh[aria-current="date"]');
  const [dow, n, col] = [(await dh.locator('.oc-dh-dow').boundingBox())!, (await dh.locator('.oc-dh-n').boundingBox())!, (await page.locator('.oc-col[data-date="2027-04-07"]').boundingBox())!];
  expect(dow.y + dow.height).toBeLessThanOrEqual(n.y + 1);
  for (const b of [dow, n]) expect(Math.abs(b.x + b.width / 2 - (col.x + col.width / 2))).toBeLessThan(2);
  expect(await dh.locator('.oc-dh-n').evaluate((el) => getComputedStyle(el).borderRadius)).toBe('50%');
  // The zone is a quiet "PT" over the hours; screen readers get it in the heading.
  await expect(page.locator('.oc-wk-corner')).toHaveText('PT');
  await expect(page.locator('#orgcal-period')).toContainText('Pacific Time');
  await expect(page.locator('.oc-tb-sub')).toHaveCount(0);

  // Scroll to midnight: the hours move, the date headers stay put.
  const head = await headBox();
  await scrollWeek(page, 0);
  await expect(page.getByText('1 AM', { exact: true })).toBeInViewport();
  expect((await headBox()).y).toBeCloseTo(head.y, 0);
  await scrollWeek(page, 99999);
  expect((await headBox()).y).toBeCloseTo(head.y, 0);
  await expect(page.getByText('11 PM', { exact: true })).toBeInViewport();
  // Today brings the now line back.
  await page.getByRole('button', { name: 'Today', exact: true }).click();
  await expect.poll(offThird).toBeLessThan(24);

  // Another week opens at 8 AM (nothing earlier in it).
  await page.getByRole('button', { name: 'Next week' }).click();
  await expect(page).toHaveURL(/w=2027-04-12/);
  const eight = page.locator('.oc-hr', { hasText: /^8 AM$/ });
  const belowHead = async () => (await eight.boundingBox())!.y - ((await headBox()).y + (await headBox()).height);
  await expect.poll(belowHead).toBeGreaterThan(0);
  expect(await belowHead()).toBeLessThan(80);

  // Month's weekday header is centred too.
  await page.getByRole('group', { name: 'Calendar view' }).getByRole('button', { name: 'Month' }).click();
  expect(await page.locator('.oc-mo-dows span').first().evaluate((el) => getComputedStyle(el).textAlign)).toBe('center');
  expect(errors).toEqual([]);
});

test('calendar: a late overlay can set where the week opens; selected overlays stay outlined; the hours scroll by keyboard', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'checked against the wide grid');
  const errors = watchErrors(page);
  // The overlay feed answers after the meetings, with a design deadline at 6:30 AM.
  await page.route('**/api/calendar/feed**', async (route) => {
    await new Promise((r) => setTimeout(r, 1000));
    await route.fulfill({
      json: {
        timezone: 'America/Los_Angeles',
        sources: [{ id: 'design', label: 'Design', icon: 'brush', hue: 'amber' }],
        items: [{ id: 'e2e-early', source: 'design', type: 'deadline', title: 'E2E early deadline', date: '2027-05-12', startsAt: '2027-05-12T06:30:00-07:00', endsAt: '2027-05-12T07:00:00-07:00', lumaUrl: null, location: null, href: '/design' }],
      },
    });
  });
  await page.goto('/calendar?view=week&w=2027-05-10');
  await settle(page);
  const item = page.locator('.oc-col[data-date="2027-05-12"] .oc-ev', { hasText: 'E2E early deadline' });
  await expect(item).toBeVisible();
  // The week opened at 8 AM at the latest; the 6:30 item, once it arrives, moves it up.
  const head = (await page.locator('.oc-wk-head').boundingBox())!;
  await expect.poll(async () => (await item.boundingBox())!.y - (head.y + head.height)).toBeGreaterThan(0);
  expect((await item.boundingBox())!.y - (head.y + head.height)).toBeLessThan(80);
  // Selected, it shows the ink outline like a meeting.
  await item.click();
  await expect(item).toHaveClass(/is-selected/);
  expect(await item.evaluate((el) => getComputedStyle(el).boxShadow.includes(getComputedStyle(document.body).color))).toBe(true);
  await page.keyboard.press('Escape');
  // The hour pane takes focus and scrolls with the keyboard.
  const scroller = page.getByRole('region', { name: 'Hours, midnight to midnight' });
  await scroller.focus();
  const before = await scroller.evaluate((el) => el.scrollTop);
  await page.keyboard.press('PageDown');
  await expect.poll(() => scroller.evaluate((el) => el.scrollTop)).toBeGreaterThan(before);
  expect(errors).toEqual([]);
});

test('calendar: drag to create works in the early morning', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'mouse drag on the desktop week');
  const errors = watchErrors(page);
  await page.goto('/calendar?view=week&w=2027-04-05');
  await settle(page);
  const col = page.locator('.oc-col[data-date="2027-04-06"]');
  const top = await hourY(page, '2027-04-06', 1);
  const box = (await col.boundingBox())!;
  const half = box.height / 48;
  const x = box.x + box.width / 2;
  await page.mouse.move(x, top + 4);
  await page.mouse.down();
  await page.mouse.move(x, top + half * 2 + 4, { steps: 5 });
  await expect(page.locator('[data-draft]')).toContainText('1–2:30 AM');
  await page.mouse.up();
  await expect(page).toHaveURL(/new=2027-04-06T01(%3A|:)00-02(%3A|:)30/);
  expect(errors).toEqual([]);
});

test('calendar: overlapping meetings cascade as layers instead of thin lanes', async ({ page }, info) => {
  test.skip(phone(info.project.name), 'needs the wide columns');
  const errors = watchErrors(page);
  const made = [
    await meeting(page, { title: `E2E layer A ${stamp()}`, startsAt: '2027-04-13T18:00:00-07:00', endsAt: '2027-04-13T19:00:00-07:00' }),
    await meeting(page, { title: `E2E layer B ${stamp()}`, startsAt: '2027-04-13T18:30:00-07:00', endsAt: '2027-04-13T20:00:00-07:00' }),
    await meeting(page, { title: `E2E layer C ${stamp()}`, startsAt: '2027-04-13T19:00:00-07:00', endsAt: '2027-04-13T20:00:00-07:00' }),
  ];
  try {
    await page.goto('/calendar?view=week&w=2027-04-12');
    await settle(page);
    const col = page.locator('.oc-col[data-date="2027-04-13"]');
    const colBox = (await col.boundingBox())!;
    const blocks = await Promise.all(
      made.map(async (m) => {
        const el = col.locator('.oc-ev', { hasText: m.title });
        await expect(el).toBeVisible();
        return { box: (await el.boundingBox())!, z: Number(await el.evaluate((n) => getComputedStyle(n).zIndex)) };
      }),
    );
    // Each later one steps right and sits on top; none is squeezed into a thin lane.
    expect(blocks[1]!.box.x).toBeGreaterThan(blocks[0]!.box.x);
    expect(blocks[2]!.box.x).toBeGreaterThan(blocks[1]!.box.x);
    expect(blocks[1]!.z).toBeGreaterThan(blocks[0]!.z);
    expect(blocks[2]!.z).toBeGreaterThan(blocks[1]!.z);
    for (const b of blocks) expect(b.box.width).toBeGreaterThan(colBox.width * 0.6);
    // Every title can still be clicked where it shows.
    await col.locator('.oc-ev', { hasText: made[1]!.title }).click({ position: { x: 20, y: 8 } });
    await expect(page.locator('dialog#orgcal-item').getByRole('heading', { name: made[1]!.title })).toBeVisible();
  } finally {
    for (const m of made) await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('calendar: the phone agenda has a swipeable day strip and bottom sheets with a one-pill answer', async ({ page }, info) => {
  test.skip(!phone(info.project.name), 'phone layout');
  const errors = watchErrors(page);
  const me = (await (await page.request.get('/api/me')).json()).user as { id: string };
  const m = await meeting(page, { title: `E2E sheet ${stamp()}`, startsAt: '2027-04-21T15:00:00-07:00', endsAt: '2027-04-21T16:00:00-07:00', invitees: [{ kind: 'user', ref: me.id }] });
  try {
    // Phones open on the agenda: the strip and the list, no grid.
    await page.goto('/calendar?w=2027-04-19');
    await settle(page);
    await expect(page.locator('.oc-wk, .oc-mo, .oc-mp')).toHaveCount(0);
    const strip = page.getByRole('group', { name: 'Pick a day' });
    await expect(strip.getByRole('button')).toHaveCount(7);
    await strip.locator('[data-date="2027-04-21"]').click();
    await expect(strip.locator('[data-date="2027-04-21"]')).toHaveAttribute('aria-pressed', 'true');
    const item = page.locator('.oc-ag-list .oc-ag-i', { hasText: m.title });
    await expect(item).toBeInViewport();
    // The item opens as a bottom sheet with Going / Maybe / Not going in one pill.
    await item.click();
    const card = page.locator('dialog#orgcal-item');
    await expect(card).toBeVisible();
    const answer = card.getByRole('group', { name: 'Your answer' });
    const buttons = answer.getByRole('button');
    await expect(buttons).toHaveCount(3);
    const boxes = await buttons.evaluateAll((elements) => elements.map((button) => {
      const { height, y } = button.getBoundingClientRect();
      return { height, y };
    }));
    for (const b of boxes) expect(b.height).toBeGreaterThanOrEqual(44);
    expect(new Set(boxes.map((b) => Math.round(b.y))).size).toBe(1);
    await answer.getByRole('button', { name: 'Going', exact: true }).click();
    await expect(answer.getByRole('button', { name: 'Going', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(async () => (await eventsIn(page, '2027-04-21', '2027-04-22')).find((e) => e.id === m.id) as unknown as { myStatus: string } | undefined).toMatchObject({ myStatus: 'accepted' });
    await card.getByRole('button', { name: 'Close', exact: true }).click();
    // The calendar panel is a sheet too.
    await page.getByRole('button', { name: 'Calendars', exact: true }).click();
    const sheet = page.locator('.oc-panel-body');
    await expect(sheet).toBeVisible();
    await expect(sheet).toHaveAttribute('role', 'dialog');
    const sb = (await sheet.boundingBox())!;
    expect(Math.round(sb.y + sb.height)).toBe(page.viewportSize()!.height);
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    // Swipe the strip left for the next week.
    const s = (await strip.boundingBox())!;
    await page.mouse.move(s.x + s.width - 20, s.y + s.height / 2);
    await page.mouse.down();
    await page.mouse.move(s.x + 40, s.y + s.height / 2, { steps: 6 });
    await page.mouse.up();
    await expect(page).toHaveURL(/w=2027-04-26/);
    expect(await overflow(page)).toEqual([]);
  } finally {
    await removeMeeting(page, m.id);
  }
  expect(errors).toEqual([]);
});

test('the Create menu rings the item the keyboard is on', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/calendar');
  await settle(page);
  await page.getByRole('button', { name: 'Create', exact: true }).focus();
  await page.keyboard.press('Enter');
  const first = page.getByRole('menuitem').first();
  await expect(first).toBeFocused();
  await expect(first).toHaveCSS('outline-style', 'solid');
  await expect(first).toHaveCSS('outline-width', '2px');
});
