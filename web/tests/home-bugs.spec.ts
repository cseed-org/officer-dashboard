import { expect, test, type Page, type Route } from '@playwright/test';

/** Home regressions, on components mounted alone (web-bugs.fixture.tsx). Every request is answered here: no API needed. */
const json = (route: Route, value: unknown, status = 200) => route.fulfill({ status, json: value });
const failure = { error: { code: 'internal', message: 'Temporary failure' } };
const user = { id: 'u', name: 'Ada', avatarUrl: null, isOwner: false, discordId: '1', role: 'officer', title: null };
const me = { ...user, permissions: [] };
const club = { websiteUrl: 'https://club.example', notionUrl: '', driveUrl: '', clubTimezone: 'America/Los_Angeles', location: 'Seattle', orgName: 'Club', websiteIcon: '', notionIcon: '', driveIcon: '' };
const layout = [{ id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'kpi-budget', size: '1x1' }];
let prefs: Record<string, unknown>;

test.beforeEach(async ({ page }) => {
  prefs = { sidebarWidth: 0, dashboardTutorialSeen: true, timezoneMode: 'club', timezone: '', effectiveTimezone: 'America/Los_Angeles', widgetLayout: layout };
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => json(r, failure, 500));
  await page.route('**/api/club/settings', (r) => json(r, club));
  await page.route('**/api/me/prefs', (r) => {
    if (r.request().method() === 'PUT') prefs = { ...prefs, ...r.request().postDataJSON() };
    return json(r, prefs);
  });
  await page.route('**/__regression*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><body><style>#fixture > .wc { width:640px; height:360px }</style><div id="fixture"></div></body></html>' }));
});

async function mount(page: Page, kind: string, props: Record<string, unknown> = {}, query = '') {
  await page.goto('/__regression' + query);
  await render(page, kind, props);
}
const render = (page: Page, kind: string, props: Record<string, unknown> = {}) => page.evaluate(async ({ kind, props }) => {
  const path = '/tests/web-bugs.fixture.tsx';
  (await import(/* @vite-ignore */ path)).mount(kind, props);
}, { kind, props });

const order = (page: Page) => page.locator('[data-widget]').evaluateAll((els) => els.map((e) => e.getAttribute('data-widget')));
/** Home's grid in the page gate, in edit mode when `edit`. `allow` changes the person's permissions. */
async function home(page: Page, edit = true) {
  let permissions: string[] = [];
  await page.route('**/api/me', (r) => r.fulfill({ json: { user, onboarding: null, orgSetupRequired: false, permissions }, headers: { 'x-perm-version': permissions.join() || 'none' } }));
  await mount(page, 'Home');
  await expect(page.locator('[data-widget]')).toHaveCount(3);
  if (edit) await page.getByRole('button', { name: 'Edit home' }).click();
  return async (permission: string) => {
    permissions = [permission];
    await page.evaluate(() => dispatchEvent(new Event('cseed-permissions')));
    await expect(page.locator('[data-permissions-changed]')).toBeVisible();
  };
}
const handle = (page: Page, id: string) => page.locator(`[data-widget="${id}"] .blk-handle`);

test('10-home-003: a permission change keeps the layout being arranged', async ({ page }) => {
  const allow = await home(page);
  await handle(page, 'kpi-budget').press('Home');
  await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
  await allow('manage_teams');
  await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
  expect(await order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
});

// Monday December 14, 2026, 5 PM Pacific: already Tuesday in UTC.
const NOW = '2026-12-15T01:00:00Z';
const event = (id: string, startsAt: string, endsAt: string | null = null, type = 'published') => ({ id, source: 'events', type, title: id, date: startsAt.slice(0, 10), startsAt, endsAt, href: `/events?id=${id}`, lumaUrl: null, location: null });
async function calendar(page: Page, items: unknown[], size = '2x2') {
  await page.clock.setFixedTime(NOW);
  await page.route('**/api/calendar/feed?*', (r) => json(r, { items, sources: [], timezone: 'America/Los_Angeles' }));
  await page.route('**/api/orgcal/events?*', (r) => json(r, { events: [], timezone: 'America/Los_Angeles' }));
  await mount(page, 'Calendar', { id: 'calendar', size, me });
  return page.locator('[data-block="calendar"]');
}

test('10-home-005: an event that began before this week is counted in it', async ({ page }) => {
  const widget = await calendar(page, [event('Retreat', '2026-12-12T10:00:00-08:00', '2026-12-14T20:00:00-08:00')]);
  await expect(widget.locator('.cal-chip')).toContainText('Retreat');
  await expect(widget.locator('.cal-summary')).toHaveText('1 event this week');
});

test('10-home-004: "next" is the next event by instant, whatever offset it is stored with', async ({ page }) => {
  const widget = await calendar(page, [event('Wednesday', '2026-12-16T18:00:00-08:00'), event('Tonight', '2026-12-14T18:00:00-08:00')]);
  await expect(widget.locator('.cal-summary')).toHaveText('2 events this week · next: Tonight, Mon 6p');
});

test('10-home-004: Upcoming events names the first event by instant', async ({ page }) => {
  await page.clock.setFixedTime(NOW);
  const at = (name: string, startsAt: string) => ({ id: name, name, status: 'published', startsAt });
  const overview = { status: 'ready', data: { kpis: { upcomingEvents: 2 }, recentEvents: [at('Second', '2026-12-15T09:00:00-08:00'), at('First', '2026-12-15T10:00:00-05:00')] } };
  await mount(page, 'Kpi', { id: 'kpi-upcoming', size: '1x1', me, overview });
  await expect(page.locator('[data-block="kpi-upcoming"]')).toContainText('next: First');
});

test('10-home-V003: a draft event says so, and is neither counted nor next', async ({ page }) => {
  const items = [event('Idea', '2026-12-15T18:00:00-08:00', null, 'draft'), event('Social', '2026-12-17T18:00:00-08:00')];
  const widget = await calendar(page, items);
  await expect(widget.locator('.cal-chip', { hasText: 'Idea' })).toContainText('Draft: Idea');
  await expect(widget.locator('.cal-chip', { hasText: 'Social' })).not.toContainText('Draft');
  await expect(widget.locator('.cal-summary')).toHaveText('1 event this week · next: Social, Thu 6p');
  await render(page, 'Calendar', { id: 'calendar', size: '4x2', me });
  await expect(widget.locator('.wc-aside')).toContainText('1 event');
  // Phone month cells show only dots: the draft keeps its own, and the day's name says what it is.
  await expect(widget.locator('.cal-dot')).toHaveCount(2);
  await expect(widget.getByRole('group', { name: 'Tue, Dec 15: 1 item, includes a draft' })).toBeVisible();
  await expect(widget.getByRole('group', { name: 'Thu, Dec 17: 1 item', exact: true })).toBeVisible();
});

test('10-home-V003: a range with only drafts counts 0 events, not "nothing scheduled"', async ({ page }) => {
  const widget = await calendar(page, [event('Idea', '2026-12-15T18:00:00-08:00', null, 'draft')]);
  await expect(widget.locator('.cal-summary')).toHaveText('0 events this week');
  await render(page, 'Calendar', { id: 'calendar', size: '4x2', me });
  await expect(widget.locator('.wc-aside')).toHaveText('December 2026 · 0 events');
});

// A tablet (icons only until somebody resizes) and a desktop.
for (const [width, edge] of [[820, 64], [1440, 232]] as const) test(`10-home-006: a click on the sidebar handle saves no width; a drag does · ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const saved: unknown[] = [];
  page.on('request', (r) => { if (r.method() === 'PUT') saved.push(r.postDataJSON()); });
  await mount(page, 'SidebarResizer');
  await page.addStyleTag({ content: `.sidebar-resizer { left: ${edge - 4}px !important; }` });
  await page.mouse.move(edge, 200);
  await page.mouse.down();
  await page.mouse.move(edge + 2, 200);
  await page.mouse.up();
  await page.waitForTimeout(700); // longer than the save's 400 ms delay
  expect(saved).toEqual([]);
  await expect(page.locator('html')).not.toHaveAttribute('data-sidebar');
  await page.mouse.move(edge, 200);
  await page.mouse.down();
  await page.mouse.move(200, 200);
  await page.mouse.up();
  await expect.poll(() => saved).toEqual([{ sidebarWidth: 200 }]);
});

test('10-home-007: Retry on the Links widget loads the links', async ({ page }) => {
  let down = true;
  await page.route('**/api/club/settings', (r) => down ? json(r, failure, 500) : json(r, club));
  await mount(page, 'Links', { id: 'links', size: '2x2', me });
  await expect(page.locator('.wc-error')).toBeVisible();
  down = false;
  await page.getByRole('button', { name: 'Retry' }).click();
  await expect(page.getByRole('link', { name: /Club website/ })).toBeVisible();
});

test('10-home-008: Undo puts a removed widget back, and never takes a later change with it', async ({ page }) => {
  await home(page);
  const undo = page.getByRole('button', { name: 'Undo' });
  await page.getByRole('button', { name: 'Remove Upcoming events' }).click();
  await handle(page, 'kpi-budget').press('Home');
  await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-checkin']);
  await expect(undo).toHaveCount(0);
  await page.getByRole('button', { name: 'Remove Avg check-in rate' }).click();
  await undo.click();
  expect(await order(page)).toEqual(['kpi-budget', 'kpi-checkin']);
  await expect(handle(page, 'kpi-checkin')).toBeFocused();
  await expect(page.locator('#blocks-live')).toHaveText('Restored Avg check-in rate');
  await expect(undo).toHaveCount(0);
});

test('10-home-009: a touch that becomes a scroll announces nothing; a cancelled drag does', async ({ page }) => {
  await home(page, false);
  const live = page.locator('#blocks-live');
  await page.locator('[data-widget="kpi-checkin"]').dispatchEvent('pointercancel', { bubbles: true });
  await page.waitForTimeout(100);
  await expect(live).toBeEmpty();
  await page.getByRole('button', { name: 'Edit home' }).click();
  const box = (await page.locator('[data-widget="kpi-checkin"]').boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 30, box.y + box.height / 2 + 30, { steps: 4 });
  await page.keyboard.press('Escape');
  await expect(live).toHaveText('Move cancelled');
  await page.mouse.up();
});

test('10-home-010: a remount after Done shows the saved layout', async ({ page }) => {
  const allow = await home(page);
  await handle(page, 'kpi-budget').press('Home');
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Edit home' })).toBeVisible();
  await allow('manage_teams');
  await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
});

test('10-home-013: the people list loads when the rest of Analytics failed', async ({ page }) => {
  await page.route('**/api/analytics/people?*', (r) => json(r, { event: null, total: 0, named: 0, removed: 0, erased: 0, limit: 50, offset: 0, items: [] }));
  await mount(page, 'Analytics', { me }, '?list=active');
  await expect(page.locator('#analytics-people')).toContainText('Nobody here');
});
