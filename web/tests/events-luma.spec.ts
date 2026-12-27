import { expect, type Page, test } from '@playwright/test';

// The events page over made-up API answers: no server needed, only the dev server's modules.
const me = { id: 'u-1', name: 'Ada Lane', avatarUrl: null, isOwner: false, discordId: '1', role: 'officer', title: null };
const person = { id: 'u-1', name: 'Ada Lane', avatarUrl: null };
const team = { id: 'team-events', name: 'Events' };
const item = (id: string, over: Record<string, unknown> = {}) => ({
  id, lumaId: null, name: id, startsAt: '2030-05-15T18:00:00.000Z', endsAt: '2030-05-15T20:00:00.000Z', tentativeFrom: null, tentativeTo: null, location: 'Hall', host: person, hostSubteam: team,
  status: 'published', capacity: null, lumaUrl: null, coverUrl: null, designNeed: 'unknown', hostTeams: [team], hostOfficers: [person], guestData: 'none',
  metrics: { registered: 0, checkedIn: 0, reflections: 0, matchedReflections: 0, unmatchedReflections: 0, checkInRate: null, reflectionRate: null }, ...over,
});
const range = (id: string, from: string, to: string) => item(id, { startsAt: '', endsAt: null, tentativeFrom: from, tentativeTo: to });
const luma = { plan: 'plus', noLuma: false, url: 'https://luma.com/demo', lumaEventId: 'evt-1', registered: 12, capacity: 40, registration: 'open', approvalRequired: false, phase: 'upcoming', checkedAt: Date.now(), okAt: Date.now(), unavailable: false, syncError: null, guestsError: null, guests: null };
const detail = (over: Record<string, unknown> = {}, more: Record<string, unknown> = {}) => ({
  event: { ...item('ev-1', { name: 'Demo night' }), url: null, description: null, notion: { url: null, placeholder: true }, updatedAt: '2026-12-01T00:00:00.000Z', hostProfiles: [], luma, ...over },
  requests: [], spentCents: 0, designRequests: [], ...more,
});
const lookups = { expenseAccounts: [], funds: [], events: [], subteams: [team], hosts: [{ ...person, teamIds: [team.id] }], currentFiscalYear: 2027, lumaPlan: 'plus' };
const later = Array.from({ length: 200 }, (_, i) => item(`later-${i}`, { startsAt: '2031-01-01T10:00:00.000Z', endsAt: null }));

type Answer = (url: URL, method: string) => unknown;
/** Opens the events page at `query`, with `answers` by path on top of the usual ones. */
async function open(page: Page, query: string, answers: Record<string, Answer> = {}, theme = 'light') {
  await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
    const url = new URL(route.request().url());
    const own = answers[url.pathname]?.(url, route.request().method());
    if (own === 500) return route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Temporary failure' } } });
    const usual: Record<string, unknown> = { '/api/me': { user: me, permissions: [], onboarding: null, orgSetupRequired: false }, '/api/lookups': lookups, '/api/events/ev-1/notes': { notes: { body: '', updatedAt: null } }, '/api/events/ev-1/metrics': { eventId: 'ev-1', totals: item('x').metrics, registrationsByDay: [], reflectionsByDay: [] }, '/api/events/ev-1/luma/guests': { guests: [], counts: { registered: 0, approved: 0, pending: 0, waitlist: 0, declined: 0, checkedIn: 0 } } };
    return route.fulfill({ json: own ?? usual[url.pathname] ?? { items: [], nextCursor: null, deliveredTotal: 0 } });
  });
  await page.route('**/__events*', (r) => r.fulfill({ contentType: 'text/html', body: `<!doctype html><html lang="en" data-theme="${theme}"><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><main id="fixture" style="padding:16px"></main></body></html>` }));
  await page.goto(`/__events${query}`);
  await page.evaluate(async () => {
    const path = '/tests/web-bugs.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount('Events', {});
  });
}
const shown = (page: Page, id: string) => page.locator(`[data-cal-event="${id}"]`).filter({ visible: true }).first();

/** 200 later events fill the first page of the list; a calendar's own days have a second page too. */
const calendar = (secondPage: unknown = { items: [item('first-page'), item('second-page'), item('june', { startsAt: '2030-06-20T18:00:00.000Z' }), range('starts-in-may', '2030-05-10', '2030-05-12'), range('around', '2030-01-01', '2030-12-31')], nextCursor: null }): Record<string, Answer> => ({
  '/api/events': ({ searchParams: q }) => (q.get('cursor') ? secondPage : q.get('from') ? { items: [item('first-page'), range('starts-in-may', '2030-05-10', '2030-05-12')], nextCursor: 'more' } : { items: later, nextCursor: 'more' }),
});

for (const view of ['month&m=2030-05', 'week&w=2030-05-13']) {
  test(`the ${view.split('&')[0]} shows every event, dated or tentative, past the first page`, async ({ page }) => {
    await open(page, `?view=${view}`, calendar());
    for (const id of ['around', 'first-page', 'second-page']) await expect(shown(page, id), id).toBeVisible();
    if (view.startsWith('month')) await expect(shown(page, 'starts-in-may')).toBeVisible();
    else await expect(page.locator('[data-cal-event="starts-in-may"]')).toHaveCount(0);
    await expect(page.locator('[data-cal-event="june"]')).toHaveCount(0);
  });
}

test('a calendar that could not load every page says so', async ({ page }) => {
  await open(page, '?view=month&m=2030-05', calendar(500));
  await expect(page.getByText('Events couldn’t load')).toBeVisible();
  await expect(page.locator('[data-cal-event]')).toHaveCount(0);
});

test('the form names a design request delivered long ago', async ({ page }) => {
  // The board opens with other requests: the event's own comes with the event.
  await open(page, '?edit=ev-1', { '/api/events/ev-1': () => detail({}, { designRequests: [{ id: 'design-1', title: 'Old poster', stage: 'delivered' }] }) });
  const fold = page.getByRole('button', { name: /^Design request/ });
  await expect(fold).toContainText('1 request');
  await fold.click();
  await expect(page.getByRole('link', { name: 'Old poster' })).toBeVisible();
});

for (const theme of ['light', 'dark']) {
  test(`an event cancelled here asks for it to be cancelled in Luma (${theme})`, async ({ page }) => {
    let status = 'published';
    const answers: Record<string, Answer> = {
      '/api/events/ev-1': (_, method) => {
        if (method === 'PATCH') status = 'cancelled';
        return method === 'PATCH' ? { event: item('ev-1', { status }) } : detail({ status });
      },
    };
    await open(page, '?id=ev-1', answers, theme);
    await expect(page.locator('[data-luma-card]')).toBeVisible();
    await expect(page.locator('[data-luma-cancelled]')).toHaveCount(0);

    await open(page, '?edit=ev-1', answers, theme);
    await page.getByRole('button', { name: /^Details/ }).click();
    await page.locator('#ev-status').selectOption('cancelled');
    await page.getByRole('button', { name: 'Save changes' }).click();
    await expect(page.locator('#ev-saved')).toHaveText('Changes saved. It is still on Luma: cancel it there too.');

    await open(page, '?id=ev-1', answers, theme);
    await expect(page.locator('[data-luma-cancelled]')).toContainText('cancel it in Luma too');
  });
}

test('an event cancelled with No Luma still asks for it to be cancelled in Luma', async ({ page }) => {
  let saved = { status: 'published', luma };
  const answers: Record<string, Answer> = {
    '/api/events/ev-1': (_, method) => {
      if (method === 'PATCH') saved = { status: 'cancelled', luma: { ...luma, noLuma: true } };
      return method === 'PATCH' ? { event: item('ev-1', { status: 'cancelled' }) } : detail(saved);
    },
  };
  await open(page, '?edit=ev-1', answers);
  await page.getByRole('button', { name: /^Details/ }).click();
  // Unfolded: until then the section is clipped, and scrolling to the box inside it moves the box mid-click.
  await expect(page.locator('#fold-details .fold-body')).toHaveCSS('overflow', 'visible');
  await page.locator('#ev-status').selectOption('cancelled');
  await page.getByLabel('No Luma for this event').check();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.locator('#ev-saved')).toHaveText('Changes saved. It is still on Luma: cancel it there too.');

  await open(page, '?id=ev-1', answers);
  await expect(page.locator('[data-luma-cancelled]')).toContainText('cancel it in Luma too');
});

test('a cover removed from an event on Luma Plus says that Luma keeps it', async ({ page }) => {
  let coverUrl: string | null = '/api/events/ev-1/cover?v=1';
  await open(page, '?edit=ev-1', {
    '/api/events/ev-1': (_, method) => (method === 'PATCH' ? { event: item('ev-1', { coverUrl }) } : detail({ coverUrl })),
    '/api/events/ev-1/cover': (_, method) => {
      if (method === 'DELETE') coverUrl = null;
      return { event: item('ev-1', { coverUrl }) };
    },
  });
  await page.getByRole('button', { name: /^Details/ }).click();
  await page.getByRole('button', { name: 'Remove cover' }).click();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.locator('#ev-saved')).toHaveText('Changes saved. Luma keeps the old cover: change it there.');
  expect(coverUrl).toBeNull();
});

for (const [name, over] of [
  ['a draft that Luma Plus has not published', { status: 'draft', luma: { ...luma, url: null, lumaEventId: null } }],
  ['a No Luma event without a link', { luma: { ...luma, noLuma: true, url: null, lumaEventId: null } }],
] as const) {
  test(`the handoff kit opens from the menu of ${name}`, async ({ page }) => {
    for (const query of ['?id=ev-1', '?edit=ev-1']) {
      await open(page, query, { '/api/events/ev-1': () => detail(over) });
      await page.locator('dialog[open]').getByRole('button', { name: 'More actions' }).click();
      await page.getByRole('menuitem', { name: 'Open handoff kit' }).click();
      await expect(page.locator('[data-handoff-kit="ev-1"]').getByRole('button', { name: 'Copy name' })).toBeVisible();
      await page.unrouteAll();
    }
  });
}

test('refresh and a guest decision move the Registered tile with the Luma card', async ({ page }) => {
  let registered = 12;
  const guest = (status: string) => ({ guests: [{ id: 'gst-1', email: 'sam@uw.edu', name: 'Sam Lee', status, registeredAt: '2026-12-01T18:00:00Z', checkedInAt: null, memberId: null }], counts: { registered, approved: registered, pending: status === 'approved' ? 0 : 1, waitlist: 0, declined: 0, checkedIn: 0 } });
  await open(page, '?id=ev-1', {
    '/api/events/ev-1': () => detail({ luma: { ...luma, registered } }),
    '/api/events/ev-1/luma/refresh': () => ({ luma: { ...luma, registered: (registered = 30) } }),
    '/api/events/ev-1/luma/guests': () => guest('pending_approval'),
    '/api/events/ev-1/luma/guests/gst-1': () => ((registered = 31), guest('approved')),
  });
  const tile = page.locator('section[aria-label="Turnout figures"] .stat-tile').first().locator('.stat-tile-value');
  const card = page.locator('[data-luma-count]');
  await expect(tile).toHaveText('12');
  await page.locator('[data-luma-refresh]').click();
  await expect(card).toHaveText('30 registered of 40');
  await expect(tile).toHaveText('30');
  await page.getByRole('button', { name: 'Approve Sam Lee' }).click();
  await expect(card).toHaveText('31 registered of 40');
  await expect(tile).toHaveText('31');
});

test('notes being typed stay when the event cannot be loaded again after a refresh', async ({ page }) => {
  let reads = 0;
  await open(page, '?id=ev-1', {
    '/api/events/ev-1': () => (++reads === 2 ? 500 : detail(reads > 2 ? { location: 'Atrium' } : {})),
    '/api/events/ev-1/luma/refresh': () => ({ luma: { ...luma, registered: 30 } }),
  });
  await page.getByRole('button', { name: 'Add notes' }).click();
  const editor = page.getByRole('textbox', { name: 'Notes' });
  await editor.click();
  await page.keyboard.type('Half a thought');
  await page.locator('[data-luma-refresh]').click();
  const failed = page.locator('[data-event-detail]').getByRole('alert').filter({ hasText: 'Temporary failure' });
  await expect(failed).toBeVisible();
  await expect(editor).toHaveText('Half a thought');
  await failed.getByRole('button', { name: 'Try again' }).click();
  await expect(failed).toHaveCount(0);
  await expect(page.locator('[data-event-detail]')).toContainText('Atrium');
  await expect(editor).toHaveText('Half a thought');
});

test('reflections show without a day of registrations, and the reason given is certain', async ({ page }) => {
  const metrics = { ...item('x').metrics, registered: 3, checkedIn: 2, reflections: 2, matchedReflections: 2 };
  await open(page, '?id=ev-1', {
    '/api/events/ev-1': () => detail({ metrics }),
    // All three registered after the start, so no day counts them.
    '/api/events/ev-1/metrics': () => ({ eventId: 'ev-1', totals: metrics, registrationsByDay: [], reflectionsByDay: [{ date: '2030-05-16', count: 2 }] }),
  });
  await expect(page.getByText('The imported guest list has no dated registrations from before the event’s start.')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Reflections received per day after the event' })).toBeVisible();
});

for (const [name, reading, says] of [
  ['a count that is current', {}, 'on Luma'],
  ['a refresh that failed', { unavailable: true, okAt: Date.parse('2030-05-01T18:00:00Z') }, 'on Luma, as of May 1'],
  ['a first read that failed', { unavailable: true, registered: null, okAt: null }, 'no count from Luma'],
] as const) {
  test(`Registered names ${name}`, async ({ page }) => {
    await open(page, '?id=ev-1', { '/api/events/ev-1': () => detail({ luma: { ...luma, ...reading } }) });
    const tile = page.locator('[data-stat=registered]');
    await expect(tile.getByText(says, { exact: true })).toBeVisible();
    await expect(tile.locator('.stat-tile-value')).toHaveText('registered' in reading ? '0' : '12');
  });
}
