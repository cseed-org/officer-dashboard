import { expect, test, type Page, type Route } from '@playwright/test';
import { devLoginSkipTour, watchErrors } from './helpers';
import { maya, profiles } from './person-fixture';

/**
 * Analytics. The arithmetic is tested in Go (TestAnalytics…, counted by hand); here the
 * page gets made-up answers, so that each figure on it is known. The last test uses the real API.
 */
const share = (n: number, of: number) => ({ n, of, rate: of < 10 ? null : n / of });
const person = (id: string, name: string, o: Record<string, unknown> = {}) => ({ kind: 'member', id, name, visits: 7, visitsThen: 2, lastVisit: '2026-09-18T18:00:00.000Z', joinedOn: '2025-10-01', mayBeMember: false, potentialAlum: false, ...o });
const THEO = person('m-theo', 'Theo Nguyen');
const LENA = person('a-lena', 'Lena Torres', { kind: 'attendee', visits: 4, joinedOn: null, mayBeMember: true, potentialAlum: null });

/** Twelve months ending on December 12, 2026 touch four terms; three months only Fall. */
function answers(months: number, officers: boolean) {
  const scope = { months, from: months === 3 ? '2026-09-13' : '2025-12-13', to: '2026-12-12', currentTerm: 'fall-2026', minPeople: 10, officersLeftOut: officers ? 3 : null, events: 4, checkedIn: 3, firstCheckInOn: '2025-10-04' as string | null, pendingMatches: 2, erasedCheckIns: 1, undatedCheckIns: 0 };
  const term = (key: string, from: string, members: number, attendees: number, m: [number, number], e: [number, number]) => ({ term: key, from, members, attendees, returned: { members: share(...m), everyone: share(...e) } });
  const terms = [term('fall-2025', 'summer-2025', 30, 10, [0, 0], [0, 0]), term('spring-2026', 'fall-2025', 40, 20, [15, 30], [18, 40]), term('summer-2026', 'spring-2026', 3, 1, [2, 40], [3, 60]), term('fall-2026', 'summer-2026', 96, 46, [2, 3], [2, 4])];
  const month = (from: string, to: string, newMembers: number, members: number, neverCame: number) => ({ from, to, newMembers, members, neverCame });
  const event = (id: string, name: string, startsAt: string, registered: number, attended: number, o: Record<string, unknown> = {}) => ({ id, name, startsAt, registered, attended, showUp: attended ? share(attended, registered) : null, firstTimers: 0, members: null, reflected: null, hosts: [], ...o });
  return {
    attendance: {
      scope,
      active: { members: 96, attendees: 46 },
      terms: months === 3 ? terms.slice(-1) : terms,
      frequency: [{ visits: '1', members: 50, attendees: 40 }, { visits: '2', members: 30, attendees: 6 }, { visits: '3-5', members: 16, attendees: 0 }, { visits: '6+', members: 0, attendees: 0 }],
      lapsed: { total: 12, people: [THEO, LENA] },
    },
    growth: {
      scope,
      months: [month('2026-09-13', '2026-09-30', 25, 75, 8), month('2026-10-01', '2026-10-31', 12, 87, 5), month('2026-11-01', '2026-11-30', 0, 87, 0), month('2026-12-01', '2026-12-12', 0, 87, 0)],
      members: 88, noJoinDate: 1, syncFailed: false, neverCame: share(21, 88), neverCameNoDate: 1,
    },
    events: {
      scope,
      events: [
        event('hack', 'Hack Night', '2026-10-23T01:00:00.000Z', 40, 20, { firstTimers: 5, members: share(15, 20), reflected: share(6, 20), hosts: [{ name: 'Theo Nguyen', kind: 'member', id: 'm-theo' }] }),
        event('panel', 'Panel', '2026-10-09T01:00:00.000Z', 12, 0),
        event('lunch', 'Lunch', '2026-10-02T19:00:00.000Z', 6, 3, { firstTimers: 1, members: share(2, 3) }),
        event('kickoff', 'Kickoff', '2026-09-25T01:00:00.000Z', 50, 40, { firstTimers: 20, members: share(24, 40) }),
      ],
      showUpLine: 0.72,
      showUp: { events: 3, attended: 63, registered: 96, rate: (63 / 96) as number | null },
    },
  };
}
const list = (items: unknown[], o: Record<string, unknown> = {}) => ({ event: null, total: items.length, named: items.length, removed: 0, erased: 0, limit: 50, offset: 0, items, ...o });

/** Answers the four endpoints and keeps what was asked. `people` answers a list. */
async function mock(page: Page, o: { people?: (q: URLSearchParams) => unknown; change?: (a: ReturnType<typeof answers>) => void } = {}) {
  const asked: URL[] = [];
  await page.route('**/api/analytics/**', async (route: Route) => {
    const u = new URL(route.request().url());
    asked.push(u);
    const part = u.pathname.split('/').pop()!;
    if (part === 'people') return route.fulfill({ json: o.people?.(u.searchParams) ?? list([THEO, LENA], { total: 4, removed: 1, erased: 1 }) });
    const a = answers(Number(u.searchParams.get('months') ?? 3), u.searchParams.get('officers') === 'out');
    o.change?.(a);
    return route.fulfill({ json: a[part as keyof typeof a] });
  });
  return asked;
}
/** The calendar months of the so many months that end on December 12, 2026, with 1, 2, 3… new members. */
const calendar = (months: number) =>
  Array.from({ length: months + 1 }, (_, i) => {
    const day = (month: number, d: number) => new Date(Date.UTC(2026, month, d)).toISOString().slice(0, 10);
    const at = 11 - months + i;
    return { from: day(at, i ? 1 : 13), to: i === months ? '2026-12-12' : day(at + 1, 0), newMembers: i + 1, members: 10 * (i + 1), neverCame: 1 };
  });
const tile = (page: Page, name: string) => page.locator(`[data-stat="${name}"]`);
const card = (page: Page, title: string) => page.getByRole('region', { name: title, exact: true });
const popup = (page: Page) => page.getByRole('dialog');

test('the notes of the figures are whole at any width, whatever the term is called', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'it sets its own widths');
  let from = '';
  let came = 0;
  await mock(page, { change: (a) => Object.assign(a.attendance.terms.at(-1)!, { from, returned: { members: share(came, came), everyone: share(came, came) } }) });
  await devLoginSkipTour(page, 'officer');
  for (from of ['spring-2026', 'summer-2026', 'fall-2025'])
    for (came of [0, 40]) {
      await page.goto('/analytics?months=12');
      const note = tile(page, 'came-back').locator('.stat-tile-sub');
      await expect(note).toHaveText(new RegExp(`^${came ? 'from' : 'nobody in'} (Spring|Summer|Fall) ${from.slice(-4)}`));
      for (const [width, sidebar] of [[320, 232], [360, 232], [390, 232], [768, 232], [768, 320], [1100, 320], [1280, 232], [1280, 320], [1440, 232], [1920, 320]] as const) {
        await page.setViewportSize({ width, height: 900 });
        await page.evaluate((px) => {
          document.documentElement.dataset.sidebar = 'wide';
          document.documentElement.style.setProperty('--sidebar', `${px}px`);
        }, sidebar);
        const at = `${from}, ${came}, ${width}px, sidebar ${sidebar}px`;
        const cut = () => page.locator('[data-stat-row] .stat-tile-sub').evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent));
        await expect.poll(cut, at).toEqual([]);
        if (came && width >= 1440) await expect(note.getByText('members 100%'), at).toBeVisible();
      }
    }
});

test('attendance: the figures, and the people behind a column', async ({ page }, info) => {
  const errors = watchErrors(page);
  const asked = await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?months=12');
  await expect(tile(page, 'active-people')).toContainText('142');
  await expect(tile(page, 'active-people')).toContainText('96 members, 46 attendees');
  // Four people came last term: too few for a percentage, so the count shows.
  await expect(tile(page, 'came-back')).toContainText('2 of 4');
  await expect(tile(page, 'show-up-rate')).toContainText('66%');
  await expect(tile(page, 'new-members')).toContainText('37');
  await expect(page.locator('[data-pending-matches]')).toContainText('2 guests may be members');

  const column = card(page, 'Active people per term').getByRole('link', { name: 'Spring 2026: 40 members, 20 attendees. Show the people.' });
  await column.click();
  await expect(page).toHaveURL(/list=active&in=spring-2026/);
  await expect(popup(page).getByRole('heading', { name: 'Came in Spring 2026' })).toBeVisible();
  await expect(popup(page).getByRole('link', { name: 'Theo Nguyen' })).toHaveAttribute('href', '/members/m-theo');
  // Attendees have a profile too; and those who can't be named are counted.
  await expect(popup(page).getByRole('link', { name: 'Lena Torres' })).toHaveAttribute('href', '/members/a-lena');
  await expect(popup(page).getByText("4 people, with 1 removed member and 1 deleted person who can't be named")).toBeVisible();
  expect(asked.filter((u) => u.pathname.endsWith('/people')).map((u) => Object.fromEntries(u.searchParams))).toEqual([{ list: 'active', term: 'spring-2026', months: '12', limit: '50', offset: '0' }]);
  // The list's own count comes first: 2 in the term, 7 ever.
  if (info.project.name === 'phone') await expect(popup(page).getByText('2 visits, 7 ever · last Sep 18')).toBeVisible();
  else await expect(popup(page).getByRole('row', { name: /Theo Nguyen/ }).getByRole('cell', { name: /^[27]$/ })).toHaveText(['2', '7']);
  await popup(page).getByRole('button', { name: 'Attendees' }).click();
  await expect(page).toHaveURL(/kind=attendee/);
  await expect(popup(page).getByText('Attendees are counted by what they were at the end of the term.')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(popup(page)).toHaveCount(0);
  await expect(page).not.toHaveURL(/list=/);
  await expect(column).toBeFocused();
  expect(errors).toEqual([]);
});

test('a name opens the quick panel first, over its list; the profile is one step further', async ({ page }, info) => {
  const errors = watchErrors(page);
  await mock(page);
  await profiles(page, {
    'm-theo': maya({ id: 'm-theo', name: 'Theo Nguyen' }),
    'a-lena': maya({ id: 'a-lena', name: 'Lena Torres', kind: 'attendee', member: null, joinedTerm: null, firstSeenAt: '2026-04-02T20:00:00.000Z', emails: [{ email: 'lena@mail.example', source: 'luma', confirmedBy: null, confirmedAt: null }], merges: [] }),
  });
  await devLoginSkipTour(page, 'officer');
  const people = page.locator('dialog#analytics-people');
  const panel = page.locator('dialog#analytics-person');
  await page.goto('/analytics?list=active');
  const lena = people.getByRole('link', { name: 'Lena Torres' });
  await lena.click();
  await expect(page).toHaveURL(/\/analytics\?list=active&person=a-lena$/);
  await expect(panel.getByRole('heading', { name: 'Lena Torres' })).toBeVisible();
  await expect(panel.locator('.person-hero')).toContainText('Attendee');
  // Analytics shows the full header: the band, the role and the large picture.
  await expect(panel.locator('.person-band')).toBeVisible();
  await expect(panel.locator('.person-hero .eyebrow')).toBeVisible();
  await expect(panel.locator('.person-hero .avatar')).toHaveCSS('width', '80px');
  await expect(panel).toContainText('lena@mail.example');
  await expect(panel).toContainText('Hack Night, Nov 13, 2026');
  // Escape closes the panel alone, and the list is as it was.
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await expect(people).toBeVisible();
  await expect(page).toHaveURL(/\/analytics\?list=active$/);
  await expect(lena).toBeFocused();
  // So does Back, from the keyboard too.
  await people.getByRole('link', { name: 'Theo Nguyen' }).press('Enter');
  await expect(panel.getByRole('heading', { name: 'Theo Nguyen' })).toBeVisible();
  await page.goBack();
  await expect(panel).toHaveCount(0);
  await expect(people).toBeVisible();
  await people.getByRole('link', { name: 'Theo Nguyen' }).click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  await expect(panel.getByRole('link', { name: 'Open profile' })).toHaveAttribute('href', '/members/m-theo');
  await panel.getByRole('link', { name: 'Open profile' }).click();
  await expect(page).toHaveURL(/\/members\/m-theo$/);
  // The short list of lapsed regulars, and an event's hosts.
  await page.goto('/analytics');
  await card(page, 'Lapsed regulars').getByRole('link', { name: 'Theo Nguyen' }).click();
  await expect(panel.getByRole('heading', { name: 'Theo Nguyen' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await page.goto('/analytics?tab=events');
  const host = page.getByRole('table').locator('a.ana-num', { hasText: 'Theo Nguyen' });
  // Only a desktop has room for the Hosts column.
  if (info.project.name === 'desktop') {
    await host.click();
    await expect(panel.getByRole('heading', { name: 'Theo Nguyen' })).toBeVisible();
    await expect(page).toHaveURL(/person=m-theo/);
  } else {
    await expect(page.getByRole('row', { name: /Hack Night/ }).first()).toBeVisible();
    await expect(host).toBeHidden();
  }
  // Somebody deleted since the page was read.
  await page.goto('/analytics?person=m-gone');
  await expect(panel).toContainText('A person who was deleted has no profile');
  expect(errors.filter((e) => !/404/.test(e))).toEqual([]);
});

test('columns keep their proportions: the tallest fills the plot, half as many is half as high', async ({ page }) => {
  await mock(page, { change: (a) => Object.assign(a.attendance.terms.at(-1)!, { members: 80, attendees: 40 }) });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?months=12');
  // Measured in one go: the page still moves while its other parts load.
  const columns = card(page, 'Active people per term').locator('.ana-col');
  await expect(columns.nth(3)).toBeVisible();
  const bars = await columns.evaluateAll((els) => els.map((e) => {
    const r = e.querySelector('.ana-col-bar')!.getBoundingClientRect();
    return { height: r.height, bottom: r.bottom, parts: [...e.querySelectorAll('.ana-col-bar > span')].map((p) => p.getBoundingClientRect().height) };
  }));
  const [all, half] = [bars[3]!, bars[1]!]; // Fall 2026 and Spring 2026
  expect(half.height / all.height).toBeCloseTo(0.5, 1);
  expect(half.bottom).toBeCloseTo(all.bottom, 0);
  expect(all.parts[1]! / all.parts[0]!).toBeCloseTo(2, 0);
});

test('24 months: every column has the same width, and all stay inside their card', async ({ page }) => {
  await mock(page, { change: (a) => { a.growth.months = calendar(24); } });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?tab=growth&months=24');
  await expect(card(page, 'Members over time').locator('.ana-col')).toHaveCount(25);
  const seen = await card(page, 'Members over time').evaluate((el) => ({
    widths: [...el.querySelectorAll('.ana-col-bar')].map((b) => Math.round(b.getBoundingClientRect().width)),
    over: Math.max(...[...el.querySelectorAll('.ana-col-label > span')].map((l) => l.getBoundingClientRect().right)) - el.getBoundingClientRect().right,
  }));
  expect(Math.max(...seen.widths) - Math.min(...seen.widths)).toBeLessThanOrEqual(1);
  expect(seen.over).toBeLessThan(0);
});

test('a column is named by the month people joined in, and a part of a month says so', async ({ page }) => {
  let n = 3;
  await mock(page, { change: (a) => { if (n > 3) a.growth.months = calendar(n); } });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?tab=growth');
  const over = card(page, 'Members over time');
  const never = card(page, 'Members who never came');
  await expect(over.locator('.ana-col-label')).toHaveText(['Sep', 'Oct', 'Nov', 'Dec']);
  for (const c of [over, never]) await expect(c).toContainText('Sep counts from Sep 13, Dec counts up to Dec 12.');
  // Twelve months: September 1 is under September, not under the window that started on August 13.
  n = 12;
  await page.goto('/analytics?tab=growth&months=12');
  await expect(over.locator('.ana-col')).toHaveCount(13);
  await expect(over).toContainText('Dec ’25 counts from Dec 13, Dec ’26 counts up to Dec 12.');
  const september = over.locator('.ana-col').nth(9);
  await expect(september).toHaveAttribute('aria-label', /^Sep 1 to (Sep )?30, 2026: 10 new members/);
  expect((await over.locator('.ana-col-label').allTextContents()).filter(Boolean)).toEqual(['Dec ’25', 'Mar ’26', 'Jun ’26', 'Sep ’26', 'Dec ’26']);
});

test('a chart is one Tab stop: arrows move, the words show, Enter opens, Back closes', async ({ page }) => {
  await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?months=12');
  const chart = page.getByRole('group', { name: /^Active people per term/ });
  await expect(chart.locator('[tabindex="0"]')).toHaveCount(1);
  await chart.locator('[tabindex="0"]').focus();
  await expect(chart.locator('[data-mark]:focus .ana-tip')).toBeVisible();
  await expect(chart.locator('[data-mark]:focus .ana-tip')).toContainText('Fall 2026');
  await page.keyboard.press('ArrowLeft');
  await expect(chart.locator('[data-mark]:focus')).toHaveAttribute('aria-label', /^Summer 2026: 3 members, 1 attendee/);
  await page.keyboard.press('Home');
  await expect(chart.locator('[data-mark]:focus')).toHaveAttribute('aria-label', /^Fall 2025/);
  await page.keyboard.press('Enter');
  await expect(popup(page).getByRole('heading', { name: 'Came in Fall 2025' })).toBeVisible();
  await page.goBack();
  await expect(popup(page)).toHaveCount(0);
  // The table behind the chart has every number, each a link.
  await card(page, 'Term-to-term retention').locator('summary').click();
  const row = card(page, 'Term-to-term retention').getByRole('row', { name: /F25 to Sp26/ });
  await expect(row.getByRole('cell')).toHaveText(['45%', '50%', '18', '22']);
});

test('the period goes a month at a time, from 1 to 24, and stays in the address', async ({ page }) => {
  const asked = await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?tab=growth');
  const period = page.getByRole('combobox', { name: 'Period' });
  const longer = page.getByRole('button', { name: 'One month longer' });
  const shorter = page.getByRole('button', { name: 'One month shorter' });
  await expect(period).toHaveValue('3');
  await expect(page.getByText('Sep 13 to Dec 12, 2026').first()).toBeVisible();
  expect(new Set(asked.map((u) => u.search))).toEqual(new Set(['?months=3']));
  await longer.click();
  await expect(page).toHaveURL(/tab=growth&months=4/);
  await expect(longer).toBeFocused();
  await shorter.click();
  await expect(page).not.toHaveURL(/months/); // the period it opens on
  await period.selectOption('24');
  await expect(page).toHaveURL(/months=24/);
  await expect(longer).toBeDisabled();
  await period.selectOption('1');
  await expect(shorter).toBeDisabled();
  const officers = page.getByRole('switch', { name: 'Leave out officers' });
  await officers.click();
  await expect(page).toHaveURL(/officers=out/);
  await expect(page.getByText('3 people with an active officer account left out.')).toBeVisible();
  asked.length = 0;
  await page.reload();
  await expect(officers).toHaveAttribute('aria-checked', 'true');
  await expect(period).toHaveValue('1');
  await expect(page.getByRole('tab', { name: 'Growth' })).toHaveAttribute('aria-selected', 'true');
  expect(new Set(asked.map((u) => u.search))).toEqual(new Set(['?months=1&officers=out']));
  await officers.click();
  await expect(page).not.toHaveURL(/officers/);
  // A period that can't be is the one the page opens on.
  await page.goto('/analytics?months=99');
  await expect(period).toHaveValue('3');
});

test('a single term shows its figure and asks for a longer period', async ({ page }) => {
  await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics');
  for (const [title, figure] of [['Active people per term', '142'], ['Term-to-term retention', '2 of 4']] as const) {
    await expect(card(page, title)).toContainText('Lengthen the period to compare terms.');
    await expect(card(page, title).getByRole('link', { name: figure, exact: true }).first()).toBeVisible();
    await expect(card(page, title).locator('[data-mark]')).toHaveCount(0);
  }
  // The whole term and the period at the top are different figures, and each says which it is.
  await expect(card(page, 'Active people per term')).toContainText('in all of Fall 2026 so far: 96 members, 46 attendees');
  await expect(card(page, 'Active people per term')).toContainText('The figure at the top of the page is only for check-ins in the last 3 months.');
  await card(page, 'Active people per term').getByRole('link', { name: '142' }).first().click();
  await expect(popup(page).getByRole('heading', { name: 'Came in Fall 2026' })).toBeVisible();
});

test('growth: members over time and members who never came, and no word on why people joined', async ({ page }) => {
  await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?tab=growth');
  await expect(page.getByRole('link', { name: 'By Oct 31, 2026: 87 members. Show the people.' })).toBeAttached();
  const joined = page.getByRole('link', { name: /^Sep 13 to (Sep )?30, 2026: 25 new members. Show the people.$/ });
  await joined.click();
  await expect(page).toHaveURL(/list=joined&from=2026-09-13&to=2026-09-30/);
  await expect(popup(page).getByRole('heading', { name: /^New members, Sep 13 to (Sep )?30, 2026$/ })).toBeVisible();
  await page.keyboard.press('Escape');
  const never = card(page, 'Members who never came');
  await expect(never).toContainText('21 of 88 members');
  await never.locator('summary').click();
  // 21 in all: 13 in the period, one without a join date, so 7 from before it.
  await expect(never.getByRole('row', { name: /Before Sep 13, 2026/ }).getByRole('cell')).toHaveText(['7', '50']);
  await never.getByRole('link', { name: '24%' }).click();
  await expect(page).toHaveURL(/list=never-came/);
  await expect(popup(page).getByRole('heading', { name: 'Members who never came' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('.ana-card')).toHaveCount(2);
  await expect(page.locator('main')).not.toContainText(/convert|conversion|turned into|attendee to member|came first/i);
});

test('events: not known is never 0%, the table sorts in the address, and the trend has its 72% line', async ({ page }, info) => {
  await mock(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?tab=events');
  const trend = card(page, 'Show-up trend');
  await expect(trend).toContainText('72%, typical for free events');
  await expect(trend).toContainText('Those with fewer than 10 RSVPs are only in the table.');
  await expect(trend.locator('.ana-ref')).toHaveCount(1);
  await expect(trend.locator('circle')).toHaveCount(2); // the Panel has no check-ins, and Lunch was too small
  const rows = page.getByRole('table', { name: 'Event scorecard' }).locator('tbody tr');
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(1)).toContainText('not known');
  await expect(rows.nth(1)).not.toContainText('0%');
  await expect(rows.nth(2)).toContainText('3 of 6');
  if (info.project.name === 'phone') await page.getByRole('combobox', { name: 'Sort events by' }).selectOption('-showUp');
  else {
    await page.getByRole('button', { name: 'Show-up' }).click();
    await expect(rows.last()).toContainText('Panel'); // not known comes last either way
    await page.getByRole('button', { name: 'Show-up' }).click();
    await expect(page.getByRole('columnheader', { name: 'Show-up' })).toHaveAttribute('aria-sort', 'descending');
  }
  await expect(page).toHaveURL(/sort=-showUp/);
  await expect(rows.first()).toContainText('Kickoff');
  await expect(rows.last()).toContainText('Panel');
  await rows.first().getByRole('link', { name: '80%' }).click();
  await expect(popup(page).getByRole('heading', { name: 'Kickoff' })).toBeVisible();
  await expect(popup(page).getByRole('button', { name: 'No-shows' })).toHaveAttribute('aria-pressed', 'true');
  await popup(page).getByRole('button', { name: 'First-timers' }).click();
  await expect(page).toHaveURL(/list=event-first-timers/);
});

test('Admin marks a potential alum from a row, and a failed save is seen', async ({ page }) => {
  await mock(page);
  let fail = true;
  const sent: string[] = [];
  await page.route('**/api/members/*/potential-alum', async (route) => {
    sent.push(`${route.request().method()} ${new URL(route.request().url()).pathname}`);
    if (fail) return route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The save did not go through.' } } });
    return route.fulfill({ json: { potentialAlum: { markedAt: '2026-12-01T00:00:00.000Z', markedBy: 'Sam', note: null } } });
  });
  await devLoginSkipTour(page, 'owner');
  await page.goto('/analytics?list=active');
  const mark = async () => {
    await popup(page).getByRole('button', { name: 'Actions for Theo Nguyen' }).click();
    await popup(page).getByRole('menuitem', { name: 'Mark as potential alum' }).click();
  };
  await mark();
  await expect(popup(page).getByRole('alert')).toContainText("Couldn't change Theo Nguyen. The save did not go through.");
  await expect(popup(page).getByRole('alert')).toBeInViewport();
  await expect(popup(page).getByText('Potential alum', { exact: true })).toHaveCount(0);
  fail = false;
  await mark();
  await expect(popup(page).getByText('Theo Nguyen is marked as a potential alum.')).toBeInViewport();
  await expect(popup(page).getByText('Potential alum', { exact: true })).toBeVisible();
  expect(new Set(sent)).toEqual(new Set(['PUT /api/members/m-theo/potential-alum']));
  // An attendee can't be marked. The list on the page shows the mark too.
  await popup(page).getByRole('button', { name: 'Actions for Lena Torres' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Open profile']);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menuitem')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(card(page, 'Lapsed regulars').getByText('Potential alum', { exact: true })).toBeVisible();
});

test('an officer without Admin gets the profile, not the mark', async ({ page }) => {
  await mock(page, { people: () => list([{ ...THEO, potentialAlum: null }]) });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?list=lapsed');
  await popup(page).getByRole('button', { name: 'Actions for Theo Nguyen' }).click();
  await expect(popup(page).getByRole('menuitem')).toHaveText(['Open profile']);
});

test('a long list pages', async ({ page }) => {
  await mock(page, { people: (q) => list([person(`m-${q.get('offset')}`, `Person ${q.get('offset')}`)], { total: 120, named: 120, offset: Number(q.get('offset')) }) });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics?list=active');
  await expect(popup(page).getByText('Person 0')).toBeVisible();
  await popup(page).getByRole('button', { name: 'Next' }).click();
  await expect(popup(page).getByText('Person 50')).toBeVisible();
  await expect(popup(page).getByRole('button', { name: 'Previous' })).toBeEnabled();
});

test('a club without check-ins says so, and shows no 0%', async ({ page }) => {
  await mock(page, {
    change: (a) => {
      for (const part of [a.attendance, a.growth, a.events]) Object.assign(part.scope, { firstCheckInOn: null, events: 0, checkedIn: 0, pendingMatches: 0, erasedCheckIns: 0 });
      a.attendance.active = { members: 0, attendees: 0 };
      a.attendance.terms.forEach((t) => Object.assign(t, { members: 0, attendees: 0, returned: { members: share(0, 0), everyone: share(0, 0) } }));
      a.attendance.lapsed = { total: 0, people: [] };
      a.growth.neverCame = { n: 88, of: 88, rate: null };
      Object.assign(a.events, { events: [], showUp: { events: 0, attended: 0, registered: 0, rate: null } });
    },
  });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/analytics');
  await expect(page.getByText('No check-ins yet', { exact: true })).toBeVisible();
  await expect(tile(page, 'active-people')).toContainText('–');
  await expect(page.locator('main')).not.toContainText('0%');
  await page.getByRole('tab', { name: 'Growth' }).click();
  await expect(card(page, 'Members who never came')).toContainText('Not known: there are no check-ins yet.');
  await page.getByRole('tab', { name: 'Events' }).click();
  await expect(page.getByText('No past events in the last 3 months', { exact: true })).toBeVisible();
});

test('phone: figures two by two, charts stacked, nothing wider than the screen', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'the phone layout');
  await mock(page);
  await devLoginSkipTour(page, 'officer');
  for (const tab of ['attendance', 'growth', 'events']) {
    await page.goto(`/analytics?tab=${tab}&months=12`);
    await expect(tile(page, 'new-members')).toContainText('37');
    const boxes = await page.locator('.stat-tile').evaluateAll((els) => els.map((e) => e.getBoundingClientRect()).map((r) => [Math.round(r.x), Math.round(r.y)]));
    expect(new Set(boxes.map((b) => b[0])).size).toBe(2);
    expect(new Set(boxes.map((b) => b[1])).size).toBe(2);
    const cards = await page.locator('.ana-card').evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().x)));
    expect(new Set(cards).size).toBe(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  }
});

test('on the real API a number and its list agree', async ({ page }) => {
  const errors = watchErrors(page);
  await devLoginSkipTour(page, 'officer');
  for (const tab of ['growth', 'events', 'attendance']) {
    await page.goto(`/analytics?tab=${tab}&months=24`);
    await expect(page.locator('.ana-notes, .state--empty').first()).toBeVisible();
  }
  const a = await (await page.request.get('/api/analytics/attendance?months=24')).json();
  expect(a.active.members + a.active.attendees, 'the seed has check-ins').toBeGreaterThan(0);
  await page.goto('/analytics?months=24&list=active');
  await expect(popup(page).locator('[data-people-total]')).toHaveAttribute('data-people-total', String(a.active.members + a.active.attendees));
  expect(errors).toEqual([]);
});
