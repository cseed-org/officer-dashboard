import { expect, test, type Page } from '@playwright/test';
import { type ApiError, EventsListResponse, type EventsListItem } from '../src/lib/contracts';
import { isPhone, openDialog, overflow, THEMES, type Theme } from './helpers';

/** Monday, November 9, 2026, 2:03 PM in the club's time zone. */
const NOW = new Date('2026-11-09T14:03:00-08:00');
const user = (name: string) => ({ id: `user-${name.split(' ')[0]!.toLowerCase()}`, name, avatarUrl: null });
const team = (name: string) => ({ id: `team-${name.toLowerCase()}`, name });
const metrics = (registered: number, checkedIn: number) => ({ registered, checkedIn, reflections: 0, matchedReflections: 0, unmatchedReflections: 0, checkInRate: registered ? checkedIn / registered : null, reflectionRate: null });
type Over = Partial<EventsListItem>;
/** Daylight saving time ends on November 1, 2026. */
const instant = (day: string, time: string) => new Date(`${day}T${time}:00-0${day > '2026-03-08' && day < '2026-11-01' ? 7 : 8}:00`).toISOString();
const event = (id: string, name: string, day: string, hours: [string, string], place: string | null, teamName: string | null, lead: string, over: Over = {}): EventsListItem => ({
  id, name, lumaId: null, startsAt: instant(day, hours[0]), endsAt: instant(day, hours[1]), tentativeFrom: null, tentativeTo: null, location: place, host: user(lead),
  hostSubteam: teamName ? team(teamName) : null, status: 'published', capacity: null, lumaUrl: null, coverUrl: null, designNeed: 'unknown', hostTeams: teamName ? [team(teamName)] : [], hostOfficers: [user(lead)], metrics: metrics(0, 0), guestData: 'none', ...over,
});
const done = (id: string, name: string, day: string, registered: number, checkedIn: number, over: Over = {}) => event(id, name, day, ['18:00', '20:00'], 'Maple Hall 120', 'Speakers', 'Kai Sample', { metrics: metrics(registered, checkedIn), guestData: 'final', ...over });
const seed = (): EventsListItem[] => [
  event('fireside', 'Founder Fireside', '2026-11-12', ['18:00', '20:00'], 'Maple Hall 120', 'Speakers', 'Kai Sample', { capacity: 90, metrics: metrics(64, 0), guestData: 'early' }),
  event('pitch', 'Pitch Practice Night', '2026-11-17', ['17:30', '19:30'], 'Cedar Room', null, 'Noor Sample', { capacity: 40, metrics: metrics(23, 0), guestData: 'early' }),
  event('sprint', 'Design Sprint Workshop', '2026-11-21', ['10:00', '15:00'], 'Studio 2', 'Workshops', 'Remy Sample', { status: 'draft', capacity: 30 }),
  event('mixer', 'Winter Mixer', '2026-12-01', ['00:00', '01:00'], null, 'Social', 'Ira Sample', { startsAt: '', endsAt: null, tentativeFrom: '2026-12-01', tentativeTo: '2026-12-12' }),
  event('demo', 'Fall Demo Day', '2026-12-11', ['17:00', '20:00'], 'Atrium', 'Buildspace', 'Kai Sample', { capacity: 200, metrics: metrics(112, 0), guestData: 'early' }),
  event('resume', 'Resume Night', '2026-11-05', ['18:00', '20:00'], 'Cedar Room', 'Workshops', 'Remy Sample', { capacity: 60 }),
  event('trivia', 'Startup Trivia', '2026-10-29', ['19:00', '21:00'], 'The Commons', 'Social', 'Ira Sample', { capacity: 80 }),
  done('investors', 'Meet the Investors', '2026-10-27', 86, 61),
  done('jam', 'Idea Jam', '2026-10-08', 41, 33),
  done('planning', 'Officer Planning Day', '2026-09-26', 0, 0, { guestData: 'notNeeded' }),
  done('spring', 'Spring Demo Day', '2026-05-28', 174, 139),
  event('build', 'Autumn Build Weekend', '2026-10-17', ['09:00', '18:00'], 'Atrium', 'Buildspace', 'Noor Sample', { status: 'cancelled' }),
];

interface Server {
  events: EventsListItem[];
  /** Answers for the list are a failure while this is set. */
  down?: boolean;
  /** One event can't be read while this is set. */
  detailDown?: boolean;
  patches: { id: string; body: Record<string, unknown> }[];
  /** The list answers once this is done. */
  wait?: Promise<void>;
  /** How often the list was asked for. */
  lists: number;
  /** The event's Luma block, as far as it matters here. */
  luma: { plan: string; lumaEventId: string | null };
  /** What an import answers, when it isn't "imported". */
  imports?: Record<string, unknown>;
  /** Page size, to answer with more than one page. */
  size?: number;
}
/** The answer for a file the event already has. */
const again = { status: 'already_imported', previousImport: { at: '2026-11-04T18:00:00-08:00', by: 'Kai Sample' } };
const failure: ApiError = { error: { code: 'internal', message: 'Temporary failure' } };

/** Mounts the events page alone, over `server`. Its data can change while the page is open. */
async function open(page: Page, { query = '', theme = 'light' as Theme, events = seed(), size, at = NOW, running = false }: { query?: string; theme?: Theme; events?: EventsListItem[]; size?: number; at?: Date; /** Lets the clock run, and tests move it on. */ running?: boolean } = {}): Promise<Server> {
  const server: Server = { events, patches: [], size, lists: 0, luma: { plan: 'none', lumaEventId: null } };
  EventsListResponse.parse({ items: events, nextCursor: null });
  if (running) await page.clock.install({ time: at });
  else await page.clock.setFixedTime(at);
  const me = { ...user('Kai Sample'), email: 'kai@example.org', title: null, isOwner: false, subteams: [] };
  await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const id = /^\/api\/events\/([\w-]+)$/.exec(url.pathname)?.[1];
    if (url.pathname === '/api/events') {
      server.lists++;
      await server.wait;
      if (server.down) return route.fulfill({ status: 500, json: failure });
      const q = (url.searchParams.get('q') ?? '').toLowerCase();
      const all = server.events.filter((e) => `${e.name} ${e.location ?? ''}`.toLowerCase().includes(q));
      const from = Number(url.searchParams.get('cursor') ?? 0);
      const to = from + (server.size ?? 200);
      return route.fulfill({ json: { items: all.slice(from, to), nextCursor: to < all.length ? String(to) : null } });
    }
    const answer = (e: EventsListItem, over: Record<string, unknown>) =>
      route.fulfill({ json: { status: 'imported', dryRun: false, kind: 'luma_guests', eventId: e.id, event: { id: e.id, name: e.name, startsAt: e.startsAt }, chosen: null, rows: 40, created: 40, updated: 0, skipped: 0, errors: [], metrics: e.metrics, people: null, nameMatches: [], sharedNames: [], previousImport: null, similarEvent: null, hold: null, ...over } });
    const complete = { guestData: 'final', metrics: metrics(40, 30) };
    if (url.pathname === '/api/events/import') {
      const field = (name: string) => new RegExp(`name="${name}"\\r\\n\\r\\n([^\\r]+)`).exec(request.postData() ?? '')?.[1];
      const e = server.events.find((x) => x.id === field('eventId'))!;
      if (field('dryRun') === 'true') return answer(e, { status: 'previewed', dryRun: true });
      if (server.imports?.status !== 'held') Object.assign(e, complete);
      return answer(e, server.imports ?? {});
    }
    if (url.pathname === '/api/people/holds/hold-1') {
      const e = server.events.find((x) => x.id === request.postDataJSON().eventId)!;
      Object.assign(e, complete);
      return answer(e, again);
    }
    if (id && request.method() === 'PATCH') {
      const body = request.postDataJSON() as Record<string, unknown>;
      server.patches.push({ id, body });
      const e = server.events.find((x) => x.id === id)!;
      if ('noLuma' in body) e.guestData = body.noLuma ? 'notNeeded' : 'none';
      return route.fulfill({ json: { event: e } });
    }
    if (id) {
      if (server.detailDown) return route.fulfill({ status: 500, json: failure });
      const e = server.events.find((x) => x.id === id)!;
      return route.fulfill({ json: { event: { ...e, url: null, description: null, lumaDescription: null, notion: { url: null, placeholder: true }, updatedAt: NOW.toISOString(), hostProfiles: [], luma: { noLuma: false, url: null, registered: null, capacity: null, registration: null, approvalRequired: null, phase: null, checkedAt: null, okAt: null, unavailable: false, syncError: null, guestsError: null, guests: null, ...server.luma } }, requests: [], spentCents: 0, designRequests: [] } });
    }
    const usual: Record<string, unknown> = {
      '/api/me': { user: me, permissions: [], onboarding: null, orgSetupRequired: false, dobbyUrl: null },
      '/api/lookups': { expenseAccounts: [], funds: [], events: server.events.map(({ id, name, startsAt, tentativeFrom, tentativeTo }) => ({ id, name, startsAt, tentativeFrom, tentativeTo })), subteams: [], hosts: [], currentFiscalYear: 2027, lumaPlan: 'none' },
    };
    return route.fulfill({ json: usual[url.pathname] ?? { items: [], nextCursor: null } });
  });
  await page.route('**/__events*', (r) => r.fulfill({ contentType: 'text/html', body: `<!doctype html><html lang="en" data-theme="${theme}"><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><main id="fixture" style="padding:16px"></main></body></html>` }));
  await page.goto(`/__events${query}`);
  await mount(page);
  return server;
}
/** Also after a reload: the page itself is empty until the component is mounted. */
const mount = (page: Page) =>
  page.evaluate(async () => {
    const path = '/tests/web-bugs.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount('Events', {});
  });

/** Uncaught errors only: the dev server's own socket logs one when its address is mocked. */
const pageErrors = (page: Page) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  return errors;
};
const fold = (page: Page, name: string) => page.getByRole('heading', { name: new RegExp(`^${name}`) }).getByRole('button');
const row = (page: Page, id: string) => page.locator(`[data-event-link="${id}"], [data-event-edit="${id}"]`).filter({ visible: true });
const timeline = (page: Page) => page.locator('[data-timeline]');
const wrapUp = (page: Page) => page.locator('#events-wrap-up');
const search = (page: Page, text: string) => page.getByLabel('Search events', { exact: true }).fill(text);

test('the timeline shows what is ahead by month, with today, drafts and dates still open', async ({ page }) => {
  const errors = pageErrors(page);
  await open(page);
  await expect(timeline(page).locator('h3')).toHaveText(['November 2026', 'December 2026']);
  await expect(timeline(page).locator('li')).toHaveCount(6);
  await expect(timeline(page).locator('li').first()).toHaveText(/9.*Today/);
  const item = (id: string) => page.locator(`[data-timeline] [data-event-row="${id}"]`);
  for (const text of ['12', 'Thu', 'Founder Fireside', '6–8 PM · Maple Hall 120', 'Published', '64 of 90']) await expect(item('fireside')).toContainText(text);
  await expect(item('pitch').locator('[data-needs-team]')).toBeVisible();
  await expect(item('sprint')).toContainText('Draft');
  await expect(item('mixer')).toContainText('Date not set · Place not set');
  await expect(item('mixer')).toContainText('Tentative');
  await expect(item('mixer').locator('[data-tentative-range]')).toContainText('Dec 1 – Dec 12');
  // A press anywhere in a row opens the event, and a draft opens in the form.
  const side = (await item('demo').locator('.tl-side').boundingBox())!;
  await page.mouse.click(side.x + side.width / 2, side.y + side.height / 2);
  await expect(page).toHaveURL(/\?id=demo$/);
  await page.goBack();
  await row(page, 'sprint').first().click();
  await expect(page).toHaveURL(/\?edit=sprint$/);
  expect(errors).toEqual([]);
});

test('beside it: what to wrap up, and on wider screens what is not ready', async ({ page }) => {
  await open(page);
  await expect(wrapUp(page).getByRole('heading')).toHaveText('To wrap up · 2');
  await expect(wrapUp(page)).toContainText('Thu, Nov 5 · Workshops');
  const notReady = page.locator('#events-not-ready');
  const box = (await wrapUp(page).boundingBox())!;
  const ahead = (await timeline(page).boundingBox())!;
  if (isPhone(page)) {
    await expect(notReady).toBeHidden();
    expect(box.y).toBeLessThan(ahead.y);
  } else {
    await expect(notReady.getByRole('heading')).toHaveText('Not ready yet · 3');
    await expect(notReady.locator('li')).toHaveText([/Needs a host team/, /Still a draft/, /Needs a date and a place/]);
    if (page.viewportSize()!.width > 1200) expect(box.x).toBeGreaterThan(ahead.x + ahead.width);
  }
});

test('Completed and Cancelled are folded, open by mouse and keyboard, and are remembered', async ({ page }) => {
  await open(page);
  const completed = fold(page, 'Completed');
  const cancelled = fold(page, 'Cancelled');
  await expect(completed).toHaveText(/Completed · 4/);
  await expect(completed).toContainText('77% checked in on average');
  await expect(cancelled).toHaveText(/Cancelled · 1.*Autumn Build Weekend/);
  for (const f of [completed, cancelled]) await expect(f).toHaveAttribute('aria-expanded', 'false');
  // What is folded away is out of the tab order.
  await completed.focus();
  await page.keyboard.press('Tab');
  await expect(cancelled).toBeFocused();

  await completed.click();
  await expect(completed).toHaveAttribute('aria-expanded', 'true');
  await expect(row(page, 'investors')).toBeVisible();
  await expect(page.locator('#events-completed tbody th')).toHaveText(['October 2026', 'September 2026', 'May 2026']);
  await expect(page.locator('#events-completed tr', { hasText: 'Idea Jam' })).toContainText('3380%');
  await expect(page.locator('#events-completed tr', { hasText: 'Officer Planning Day' })).toContainText('No Luma');
  await cancelled.press('Enter');
  await expect(row(page, 'build')).toBeVisible();
  await page.reload();
  await mount(page);
  await expect(completed).toHaveAttribute('aria-expanded', 'true');
  await expect(cancelled).toHaveAttribute('aria-expanded', 'true');
  await cancelled.press('Space');
  await expect(cancelled).toHaveAttribute('aria-expanded', 'false');
  await page.reload();
  await mount(page);
  await expect(completed).toHaveAttribute('aria-expanded', 'true');
  await expect(cancelled).toHaveAttribute('aria-expanded', 'false');
});

test('the groups fold without storage', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', { get: () => { throw new DOMException('blocked', 'SecurityError'); } }));
  await open(page);
  await fold(page, 'Completed').click();
  await expect(row(page, 'investors')).toBeVisible();
  await fold(page, 'Completed').click();
  await expect(row(page, 'investors')).toHaveCount(0);
  // What was opened outlasts a search, also one that finds nothing.
  await fold(page, 'Cancelled').click();
  await search(page, 'zzz');
  await expect(page.getByText('No matching events')).toBeVisible();
  await search(page, '');
  await expect(fold(page, 'Cancelled')).toHaveAttribute('aria-expanded', 'true');
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'false');
});

test('the average counts an event where nobody checked in, and not one without a rate', async ({ page }) => {
  await open(page, { events: [done('empty', 'Empty room', '2026-10-01', 10, 0), done('full', 'Full house', '2026-10-02', 10, 10), done('none', 'No list', '2026-10-03', 0, 0, { guestData: 'notNeeded' })] });
  await expect(fold(page, 'Completed')).toContainText('50% checked in on average');
});

test('a search opens the groups it finds something in and leaves what is remembered', async ({ page }) => {
  await open(page);
  await fold(page, 'Cancelled').click();
  const saved = () => page.evaluate(() => JSON.stringify({ ...localStorage }));
  const before = await saved();
  await search(page, 'demo');
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 1/);
  await expect(row(page, 'spring')).toBeVisible();
  await expect(timeline(page).locator('li')).toHaveCount(1);
  await expect(page.locator('[data-today]')).toHaveCount(0);
  await expect(fold(page, 'Cancelled')).toHaveCount(0);
  await expect(wrapUp(page)).toHaveCount(0);
  // Folded during the search: for this search only.
  await fold(page, 'Completed').click();
  await expect(row(page, 'spring')).toHaveCount(0);
  // The same search again starts afresh.
  await search(page, '');
  await expect(fold(page, 'Cancelled')).toBeVisible();
  await search(page, 'demo');
  await expect(row(page, 'spring')).toBeVisible();
  await search(page, 'idea');
  await expect(row(page, 'jam')).toBeVisible();
  // Opening an event keeps the search.
  await row(page, 'jam').click();
  await expect(page).toHaveURL(/q=idea.*id=jam/);
  await page.goBack();
  await search(page, 'zzz');
  await expect(page.getByText('No matching events')).toBeVisible();
  await search(page, '');
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'false');
  await expect(fold(page, 'Cancelled')).toHaveAttribute('aria-expanded', 'true');
  expect(await saved()).toBe(before);
});

test('with both groups open, one folded during a search leaves what is remembered', async ({ page }) => {
  await open(page);
  // The answer to a search made before is still there: the list stays on the page when it starts again,
  // and with both groups open before and after, nothing about them tells the list that it did.
  await search(page, 'demo');
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 1/);
  await search(page, '');
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 4/);
  await fold(page, 'Completed').click();
  await fold(page, 'Cancelled').click();
  const remembered = () => page.evaluate(() => localStorage.getItem('cseed-events-open'));
  const before = await remembered();
  expect(before).toContain('completed');
  expect(before).toContain('cancelled');
  await search(page, 'demo');
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 1/);
  await fold(page, 'Completed').click();
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'false');
  expect(await remembered()).toBe(before);
  await search(page, '');
  await expect(fold(page, 'Cancelled')).toHaveAttribute('aria-expanded', 'true');
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'true');
});

test('typing in the search changes no row before it runs, and the groups still fold meanwhile', async ({ page }) => {
  // The clock stands still between the steps, so the search waits to run.
  await open(page, { running: true });
  await fold(page, 'Completed').click();
  await expect(row(page, 'investors')).toBeVisible();
  await page.clock.pauseAt(new Date(NOW.getTime() + 60_000));
  const rows = () => page.locator('#view-list').evaluate((list) => list.innerHTML);
  const before = await rows();
  await search(page, 'd');
  await search(page, 'demo');
  await expect(page.getByLabel('Search events', { exact: true })).toHaveValue('demo');
  expect(await rows()).toBe(before);
  await fold(page, 'Completed').click();
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'false');
  await page.clock.runFor(300);
  await expect(timeline(page).locator('li')).toHaveCount(1);
  await expect(row(page, 'spring')).toBeVisible();
  // What was folded while typing is what is remembered.
  await search(page, '');
  await page.clock.runFor(300);
  await expect(row(page, 'fireside')).toBeVisible();
  await expect(fold(page, 'Completed')).toHaveAttribute('aria-expanded', 'false');
});

test('Import Luma data has the event chosen, and then says where the event went', async ({ page }) => {
  const errors = pageErrors(page);
  await open(page);
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Resume Night' }).click();
  const dialog = openDialog(page);
  await expect(dialog.getByLabel('Event', { exact: true })).toHaveValue('resume');
  await dialog.locator('input[type="file"]').setInputFiles({ name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from('Name,Email\nAnn,ann@example.org\n') });
  await dialog.getByRole('button', { name: 'Import', exact: true }).click();
  await expect(dialog.locator('[data-import-result]')).toContainText('Imported into “Resume Night”');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('status')).toHaveText('Resume Night is now under Completed.');
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 5/);
  await expect(fold(page, 'Completed')).toBeFocused();
  await expect(wrapUp(page).getByRole('heading')).toHaveText('To wrap up · 1');
  // Another event starts with its own choice.
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Startup Trivia' }).click();
  await expect(openDialog(page).getByLabel('Event', { exact: true })).toHaveValue('trivia');
  await page.keyboard.press('Escape');
  await expect(wrapUp(page).getByRole('link', { name: 'Import Luma data for Startup Trivia' })).toBeFocused();
  expect(errors).toEqual([]);
});

test('No guest list takes an event out of To wrap up, and can be undone', async ({ page }) => {
  const events = seed();
  // The server refuses to save an event without a host team, so the button is not offered there.
  Object.assign(events.find((e) => e.id === 'trivia')!, { hostTeams: [], hostSubteam: null });
  const server = await open(page, { events });
  await expect(page.locator('[data-no-guest-list]')).toHaveCount(1);
  await page.getByRole('button', { name: 'No guest list for Resume Night' }).click();
  await expect(page.locator('#moved-note')).toContainText('Resume Night is now under Completed.');
  await expect(fold(page, 'Completed')).toBeFocused();
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(page.locator('#moved-note')).toHaveText('Resume Night is now under To wrap up.');
  await expect(page.locator('#events-wrap-up-h')).toBeFocused();
  expect(server.patches).toEqual([{ id: 'resume', body: { noLuma: true } }, { id: 'resume', body: { noLuma: false } }]);
});

/** Holds the list back until the returned function is called. */
function holdList(server: Server) {
  let go = () => {};
  server.wait = new Promise((resolve) => (go = resolve));
  return () => {
    server.wait = undefined;
    go();
  };
}
const note = (page: Page, name: string) => page.locator('#moved-note p', { hasText: name });
const noList = (page: Page, name: string) => page.getByRole('button', { name: `No guest list for ${name}` });
const csv = { name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from('Name,Email\nAnn,ann@example.org\n') };

test('minutes later, a change still says where the event went', async ({ page }) => {
  const server = await open(page, { running: true });
  await expect(noList(page, 'Resume Night')).toBeVisible();
  await page.clock.fastForward('02:10');
  await noList(page, 'Resume Night').click();
  await expect(note(page, 'Resume Night')).toContainText('is now under Completed.');
  await expect(fold(page, 'Completed')).toBeFocused();
  await page.clock.fastForward('02:10');
  await page.getByRole('button', { name: 'Undo for Resume Night' }).click();
  await expect(note(page, 'Resume Night')).toHaveText('Resume Night is now under To wrap up.');
  await expect(page.locator('#events-wrap-up-h')).toBeFocused();
  expect(server.patches.map((p) => p.body)).toEqual([{ noLuma: true }, { noLuma: false }]);

  // An import that is closed, a minute on, before the list has loaded again.
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Resume Night' }).click();
  await openDialog(page).locator('input[type="file"]').setInputFiles(csv);
  const go = holdList(server);
  await openDialog(page).getByRole('button', { name: 'Import', exact: true }).click();
  await expect(openDialog(page).locator('[data-import-result]')).toBeVisible();
  await page.clock.fastForward('01:10');
  await page.keyboard.press('Escape');
  await page.clock.fastForward('01:10');
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  go();
  await expect(note(page, 'Resume Night')).toHaveText('Resume Night is now under Completed.');
  await expect(fold(page, 'Completed')).toBeFocused();
});

test('one press is one save, and each event keeps its Undo while the list is slow or fails', async ({ page }) => {
  const server = await open(page);
  await expect(noList(page, 'Resume Night')).toBeVisible();
  const go = holdList(server);
  await noList(page, 'Resume Night').evaluate((button: HTMLButtonElement) => {
    button.click();
    button.click();
  });
  await expect(noList(page, 'Resume Night')).toHaveCount(0);
  await noList(page, 'Startup Trivia').click();
  await expect(wrapUp(page)).toHaveCount(0);
  for (const name of ['Resume Night', 'Startup Trivia']) await expect(note(page, name).getByRole('button', { name: 'Undo' })).toBeVisible();
  expect(server.patches.map((p) => p.id)).toEqual(['resume', 'trivia']);
  server.down = true;
  go();
  await expect(page.getByText('The events could not be loaded again')).toBeVisible();
  await expect(page.locator('#moved-note button')).toHaveCount(2);
  await expect(wrapUp(page)).toHaveCount(0);
  const { lists } = server;
  await note(page, 'Startup Trivia').getByRole('button').click();
  await expect(wrapUp(page).locator('li')).toHaveText([/Startup Trivia/]);
  await expect(note(page, 'Resume Night').getByRole('button')).toBeVisible();
  // Undo loads the list too: that has to fail as well, or there is nothing to try again.
  await expect.poll(() => server.lists).toBeGreaterThan(lists);
  server.down = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByText('The events could not be loaded again')).toHaveCount(0);
  await expect(wrapUp(page).locator('li')).toHaveCount(1);
  await expect(note(page, 'Resume Night').getByRole('button')).toBeVisible();
  expect(server.patches).toHaveLength(3);
});

test('on Luma Plus there is no Undo that would publish the event', async ({ page }) => {
  const server = await open(page);
  server.luma = { plan: 'plus', lumaEventId: null };
  await noList(page, 'Resume Night').click();
  await expect(note(page, 'Resume Night')).toHaveText('Resume Night is now under Completed.');
  server.luma = { plan: 'plus', lumaEventId: 'evt-1' };
  await noList(page, 'Startup Trivia').click();
  await expect(note(page, 'Startup Trivia').getByRole('button', { name: 'Undo' })).toBeVisible();
  await expect(note(page, 'Resume Night').getByRole('button')).toHaveCount(0);
});

test('Undo writes nothing when the club has changed to Luma Plus since, or that can’t be checked', async ({ page }) => {
  const server = await open(page);
  await noList(page, 'Resume Night').click();
  const undo = note(page, 'Resume Night').getByRole('button', { name: 'Undo' });
  // The save reads the plan too: change it only once that is done.
  await expect(undo).toBeVisible();
  server.luma = { plan: 'plus', lumaEventId: null };
  await undo.click();
  await expect(page.getByText('Resume Night stays without a guest list, because Luma Plus would publish it as a new event.')).toBeVisible();
  server.detailDown = true;
  await undo.click();
  await expect(page.getByText('because its Luma status could not be checked')).toBeVisible();
  await expect(wrapUp(page).locator('li')).toHaveCount(1);
  expect(server.patches).toEqual([{ id: 'resume', body: { noLuma: true } }]);
  Object.assign(server, { detailDown: false, luma: { plan: 'none', lumaEventId: null } });
  await undo.click();
  await expect(wrapUp(page).locator('li')).toHaveCount(2);
});

test('the same file again finishes the event, and a check of it changes nothing', async ({ page }) => {
  const server = await open(page);
  server.imports = again;
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Resume Night' }).click();
  const dialog = openDialog(page);
  await dialog.locator('input[type="file"]').setInputFiles(csv);
  const lists = server.lists;
  await dialog.getByRole('button', { name: 'Check file' }).click();
  await expect(dialog.locator('[data-import-result]')).toBeVisible();
  expect(server.lists).toBe(lists);
  await dialog.getByRole('button', { name: 'Import', exact: true }).click();
  await expect.poll(() => server.lists).toBe(lists + 1);
  await page.keyboard.press('Escape');
  await expect(note(page, 'Resume Night')).toHaveText('Resume Night is now under Completed.');
  await expect(fold(page, 'Completed')).toBeFocused();
});

test('a held file that goes into an event finishes it, also when the event had it', async ({ page }) => {
  const server = await open(page);
  const { id, name, startsAt } = server.events.find((e) => e.id === 'resume')!;
  server.imports = { status: 'held', eventId: null, event: null, hold: { id: 'hold-1', kind: 'luma_guests', fileName: 'guests.csv', rows: 40, name, startsAt, eventId: null, candidates: [{ id, name, startsAt }], createdBy: 'Kai Sample', createdAt: NOW.toISOString() } };
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Resume Night' }).click();
  await openDialog(page).locator('input[type="file"]').setInputFiles(csv);
  await openDialog(page).getByRole('button', { name: 'Import', exact: true }).click();
  await openDialog(page).getByRole('button', { name: 'Same event: import into it' }).click();
  await expect(openDialog(page).locator('[data-event-hold]')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(note(page, 'Resume Night')).toHaveText('Resume Night is now under Completed.');
});

test('the actions of To wrap up keep the search', async ({ page }) => {
  await open(page, { events: [...seed(), event('old', 'Night draft', '2026-11-02', ['18:00', '20:00'], null, 'Social', 'Ira Sample', { status: 'draft' })] });
  await search(page, 'night');
  await expect(wrapUp(page).locator('li')).toHaveCount(2);
  await wrapUp(page).getByRole('link', { name: 'Import Luma data for Resume Night' }).click();
  await expect(page).toHaveURL(/\?q=night&import=resume$/);
  await page.keyboard.press('Escape');
  await expect(page.getByLabel('Search events', { exact: true })).toHaveValue('night');
  await wrapUp(page).getByRole('link', { name: 'Open draft: Night draft' }).click();
  await expect(page).toHaveURL(/\?q=night&edit=old$/);
});

test('an event is over a second after its end, also on a page left open', async ({ page }) => {
  const tonight = () => [event('tonight', 'Tonight', '2026-11-09', ['13:00', '14:30'], 'Atrium', 'Social', 'Ira Sample')];
  await open(page, { events: tonight(), at: new Date('2026-11-09T14:30:01-08:00') });
  await expect(wrapUp(page).locator('li')).toHaveText([/Tonight/]);
  await page.unrouteAll();
  await page.goto('about:blank');
  await open(page, { events: tonight(), at: new Date('2026-11-09T14:20:00-08:00'), running: true });
  await expect(timeline(page)).toContainText('Tonight');
  await page.clock.fastForward('10:01');
  await expect(wrapUp(page).locator('li')).toHaveText([/Tonight/]);
  await expect(page.getByText('No upcoming events.')).toBeVisible();
  // The clock alone moves on, as when the computer slept: no timer has run.
  await page.unrouteAll();
  await page.goto('about:blank');
  await open(page, { events: tonight(), at: new Date('2026-11-09T14:20:00-08:00'), running: true });
  await expect(timeline(page)).toContainText('Tonight');
  // Effects run after the paint, on two timers in turn: pauseAt runs the first, runFor the second. An effect that
  // ran after the clock moved would regroup the events by itself; one that never ran would not listen.
  await page.clock.pauseAt(new Date('2026-11-09T14:25:00-08:00'));
  await page.clock.runFor(1000);
  await page.clock.setSystemTime(new Date('2026-11-09T15:00:00-08:00'));
  await expect(wrapUp(page)).toHaveCount(0);
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(wrapUp(page).locator('li')).toHaveText([/Tonight/]);
});

test('To wrap up names what is missing when it is not only guest lists', async ({ page }) => {
  await open(page, { events: [
    event('draft', 'Old draft', '2026-11-03', ['18:00', '20:00'], null, 'Social', 'Ira Sample', { status: 'draft' }),
    event('maybe', 'Old plan', '2026-11-02', ['18:00', '20:00'], null, 'Social', 'Ira Sample', { startsAt: '', endsAt: null, tentativeFrom: '2026-10-20', tentativeTo: '2026-10-25' }),
    event('early', 'Early list', '2026-11-01', ['18:00', '20:00'], 'Atrium', 'Social', 'Ira Sample', { guestData: 'early', metrics: metrics(12, 0) }),
  ] });
  await expect(wrapUp(page).locator('li')).toHaveText([/Never published.*Open draft/, /No check-ins yet.*Import Luma data/, /No date was set.*Set the date/]);
  await expect(page.locator('[data-no-guest-list]')).toHaveCount(0);
  await expect(page.getByText('No upcoming events.')).toBeVisible();
  await expect(fold(page, 'Completed')).toHaveCount(0);
  await wrapUp(page).getByRole('link', { name: 'Set the date: Old plan' }).click();
  await expect(page).toHaveURL(/\?edit=maybe$/);
});

test('every page of the list is grouped, and a long box shows its first five', async ({ page }) => {
  const old = Array.from({ length: 12 }, (_, i) => event(`old-${i}`, `Old ${i}`, `2026-0${1 + (i % 9)}-10`, ['18:00', '20:00'], 'Atrium', 'Social', 'Ira Sample'));
  await open(page, { events: [...seed(), ...old], size: 5 });
  await expect(wrapUp(page).getByRole('heading')).toHaveText('To wrap up · 14');
  await expect(wrapUp(page).locator('li')).toHaveCount(5);
  await wrapUp(page).getByRole('button', { name: 'Show all 14' }).click();
  await expect(wrapUp(page).locator('li')).toHaveCount(14);
  await expect(fold(page, 'Completed')).toHaveText(/Completed · 4/);
  await search(page, 'old');
  await expect(wrapUp(page).locator('li')).toHaveCount(12);
});

test('running, several a day, twenty ahead and past the new year', async ({ page }) => {
  const many = Array.from({ length: 16 }, (_, i) => event(`next-${i}`, `Next ${i}`, `2027-01-${String(10 + i)}`, ['18:00', '20:00'], 'Atrium', 'Social', 'Ira Sample'));
  await open(page, { events: [
    event('trip', 'Weekend trip', '2026-11-07', ['09:00', '18:00'], 'Coast', 'Social', 'Ira Sample', { endsAt: '2026-11-10T02:00:00.000Z' }),
    event('running', 'Running now', '2026-11-09', ['13:00', '16:00'], 'Atrium', 'Social', 'Ira Sample'),
    event('tonight', 'Tonight', '2026-11-09', ['18:00', '20:00'], 'Atrium', 'Social', 'Ira Sample'),
    event('eve', 'New Year’s Eve', '2026-12-31', ['21:00', '23:30'], 'Atrium', 'Social', 'Ira Sample'),
    ...many,
  ] });
  await expect(timeline(page).locator('h3')).toHaveText(['November 2026', 'December 2026', 'January 2027']);
  await expect(timeline(page).locator('li')).toHaveCount(21);
  await expect(timeline(page).locator('section').first().locator('li')).toHaveText([/Weekend trip/, /Today/, /Running now/, /Tonight/]);
  await expect(wrapUp(page)).toHaveCount(0);
  await expect(page.locator('#events-not-ready')).toHaveCount(0);
});

test('a load that fails again keeps the events, and none at all offers to create one', async ({ page }) => {
  const server = await open(page);
  await expect(timeline(page)).toBeVisible();
  server.down = true;
  await page.getByRole('button', { name: 'No guest list for Resume Night' }).click();
  await expect(page.getByText('The events could not be loaded again')).toBeVisible();
  await expect(timeline(page)).toBeVisible();
  server.down = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByText('The events could not be loaded again')).toHaveCount(0);
  await expect(page.locator('#moved-note')).toContainText('Resume Night is now under Completed.');
  server.down = true;
  await page.reload();
  await mount(page);
  await expect(page.getByText('Events couldn’t load')).toBeVisible();
  Object.assign(server, { down: false, events: [] });
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByText('No events yet')).toBeVisible();
  await expect(page.locator('#view-list')).toHaveCount(0);
});

for (const theme of THEMES) {
  test(`nothing runs past the edge, with long names, ${theme}`, async ({ page }) => {
    const long = 'An evening with founders, funders and everyone who has ever thought about starting something together';
    const events = seed().map((e) => ({ ...e, name: `${long} ${e.id}`, location: e.location && `${e.location}, Averylongbuildingnamewithoutanyspaces` }));
    await open(page, { theme, events });
    await fold(page, 'Completed').click();
    await fold(page, 'Cancelled').click();
    await expect(row(page, 'build')).toBeVisible();
    for (const width of [page.viewportSize()!.width, ...(isPhone(page) ? [390, 320] : [768, 820, 1024])]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await overflow(page), `${width}px`).toEqual([]);
      const cut = await page.locator('#view-list .badge').evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth || el.getBoundingClientRect().right > innerWidth).map((el) => el.textContent));
      expect(cut, `${width}px`).toEqual([]);
    }
  });
}

test.describe('pictures', () => {
  const dir = process.env.EVENT_PICTURES;
  test.skip(!dir, 'set EVENT_PICTURES to a folder');
  for (const theme of THEMES)
    test(theme, async ({ page }, info) => {
      test.skip(info.project.name !== 'desktop');
      for (const width of [1440, 820, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await open(page, { theme });
        await expect(timeline(page)).toBeVisible();
        await page.screenshot({ path: `${dir}/events-${width}-${theme}.png`, fullPage: true });
        for (const name of ['Completed', 'Cancelled']) await fold(page, name).click();
        await page.waitForTimeout(400);
        await page.screenshot({ path: `${dir}/events-${width}-${theme}-open.png`, fullPage: true });
        await page.evaluate(() => localStorage.clear());
      }
    });
});
