import { existsSync, mkdirSync, readdirSync, readFileSync, symlinkSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { compareLooks } from './looks';
import { looksDirs } from './shots';
import { ApiError } from '../src/lib/contracts';
import { h } from 'preact';
import { render } from 'preact-render-to-string';
import { designMoveTargets, designStats, designTool, dueText, laneItems, laneOf, laneTarget, matchesFilter, matchesSearch, thisWeek, withHistory } from '../src/lib/design';
import type { CalendarFeedItem, DesignRequestItem, DesignRequestsListResponse } from '../src/lib/contracts';
import { isEmail, isGradMonth, isLinkedIn } from '../src/lib/profileRules';
import { LINK_ICONS } from '../src/core/constants';
import { findLinkIcons, hasDarkIcon, isBrandIcon } from '../src/lib/linkIcons';
import { pictureProblem, welcomePictureProblem } from '../src/lib/pictures';
import { weekSlot } from '../src/lib/calendar';
import { dollars } from '../src/lib/format';
import { parseInvites } from '../src/ui/views/buildspace/launchpad';
import { auditHref } from '../src/ui/widgets/activity/audit';
import { normalizeHref } from '../src/lib/routes';
import { listUrl, pageOf, recordAt, recordHref, routeFor } from '../src/lib/records';
import { sanitizeResults } from '../src/lib/search';
import { internalPath, internalRoute, safeImageUrl, safeUrl } from '../src/lib/url';
import { migrateLayout, moveTo, nearestSize } from '../src/ui/widgets/grid/layout';
import { defaultWidgetLayout, layoutForChoices } from '../src/ui/widgets/catalog';
import { mergeActivity } from '../src/ui/components/LoadHistory';
import { timedIn } from '../src/ui/views/events/shared';
import { blankWhen, endsNextDay, endsOf, splitWhen, startsOf } from '../src/lib/eventWhen';
import { byDay, cascade, clipSpan, daySlot, dayTime, entryDays, hourRange, overlapLanes, weekOpensAt, type CalEntry } from '../src/ui/components/calendar/layout';
import { buildRepeat, canRSVP, occurrenceKey, orgEntry, overlayEntry, overlayGroups, overlayTitle, parseRepeat, periodFromParams, periodParams, pickView, prefill, readToggles, repeatText, stepView, viewRange } from '../src/lib/orgcal';
import type { OrgCalendarEvent } from '../src/lib/contracts';
import { itemTitle, orgDateOf } from '../src/lib/orgcal';
import { countItems, homeItems } from '../src/ui/widgets/calendar/items';
import { check, draftOf, endDay, meetingBody } from '../src/ui/views/calendar/meeting';
import { SettlementHoldNotice } from '../src/ui/components/SettlementHoldNotice';
import { BudgetSection, budgetSummary } from '../src/ui/views/events/BudgetSection';
import type { EventDetailResponse } from '../src/lib/contracts';

/** Pure-function tests (no browser); run once, in the desktop project. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));
const O = 'http://localhost:4340';

test('M-012: API failures including oversized MCP bodies match the contract', () => {
  for (const code of ['bad_request', 'unauthenticated', 'forbidden', 'not_found', 'conflict', 'invalid_transition', 'import_failed', 'internal', 'onboarding_required', 'over_tolerance', 'archived', 'rate_limited', 'not_configured', 'too_large', 'storage_quota', 'org_setup_required', 'org_setup_incomplete', 'team_name_taken', 'team_in_use', 'last_team']) {
    for (const error of [{ code, message: 'Server failure' }, { code, message: 'Server failure', details: {} }]) {
      expect(ApiError.safeParse({ error }).success, code).toBe(true);
    }
  }
});

test('Home groups a day’s check-ins and deadlines as Calendar does, and counts them one by one', () => {
  const due = (id: string, date: string, over: Partial<CalendarFeedItem> = {}) => ({ id, source: 'buildspace-weekly', type: 'check-in', title: `Weekly check-in due: ${id}`, date, startsAt: null, endsAt: null, done: false, location: null, lumaUrl: null, href: `/x/${id}`, detail: null, ...over }) as CalendarFeedItem;
  const items = homeItems([due('a', '2026-12-20'), due('b', '2026-12-20', { done: true }), due('c', '2026-12-21'), due('d', '2026-12-20', { type: 'cancelled' })], []);
  expect(items.map((i) => i.group?.map((g) => g.id) ?? i.id)).toEqual([['a', 'b'], 'c']);
  expect(items[0]).toMatchObject({ id: 'feed~buildspace-weekly~2026-12-20', done: false });
  expect(items[0]!.href).toMatch(/^\/calendar\?id=feed/);
  expect(countItems(items)).toBe(3);
});

test('a club event that is not published reads "Draft:", and a meeting keeps the title it was given', () => {
  expect(itemTitle({ sourceKind: 'event', title: '[Draft] Demo day', done: false })).toBe('Draft: Demo day');
  expect(itemTitle({ sourceKind: 'manual', title: '[Draft] Agenda', done: false })).toBe('[Draft] Agenda');
  expect(itemTitle({ sourceKind: 'event', title: '[Draft] Demo day', done: true })).toBe('Done · Draft: Demo day');
});

test('activity history merges in timeline order across page boundaries', () => {
  const old = [
    { id: 'live-old', date: '2026-01-01', createdAt: 50 },
    { id: 'same-b', date: '2026-10-20', createdAt: 10 },
  ];
  const more = [
    { id: 'newer', date: '2026-11-01', createdAt: 1 },
    { id: 'same-new', date: '2026-10-20', createdAt: 20 },
    { id: 'same-a', date: '2026-10-20', createdAt: 10 },
  ];
  expect(mergeActivity(old, more).map((a) => a.id)).toEqual(['newer', 'same-new', 'same-a', 'same-b', 'live-old']);
});

test('P2-2: internalPath accepts same-origin paths and refuses every off-site form', () => {
  expect(internalPath('/finance?id=req-1', O)).toBe('/finance?id=req-1');
  expect(internalPath('/events#x', O)).toBe('/events#x');
  for (const bad of ['//evil.example', '/\\evil.example', '\\\\evil.example', '/\\/evil', 'https://evil.example/', 'javascript:alert(1)', 'data:text/html,x', 'evil', '', '  //evil']) {
    expect(internalPath(bad, O), bad).toBeNull();
  }
});

test('P2-2: safeUrl keeps http(s) and same-origin links, drops backslash and script URLs', () => {
  expect(safeUrl('https://example.com/pizza', O)).toBe('https://example.com/pizza');
  expect(safeUrl('/api/attachments/a1', O)).toBe('/api/attachments/a1');
  expect(safeUrl('/\\evil.example/x', O)).toBeNull();
  expect(safeUrl('\\\\evil.example', O)).toBeNull();
  expect(safeUrl('//evil.example', O)).toBeNull();
  expect(safeUrl('javascript:alert(1)', O)).toBeNull();
  expect(safeUrl(' JAVASCRIPT:alert(1)', O)).toBeNull();
  expect(safeImageUrl('http://cdn.example/a.png')).toBeNull();
  expect(safeImageUrl('https://cdn.discordapp.com/a.png')).toBe('https://cdn.discordapp.com/a.png');
});

test('P2-3: search results keep only internal dashboard routes', () => {
  const r = (href: string) => ({ kind: 'request', id: href, title: 't', subtitle: 's', href });
  const out = sanitizeResults(
    [
      r('javascript:alert(document.cookie)'),
      r('//evil.example/finance'),
      r('/\\evil.example'),
      r('https://evil.example/finance?id=1'),
      r('/api/me'),
      r('/auth/logout'),
      r('/requests/2027-0007'),
      r('/events?id=event-hack-night'),
      r('/admin/tokens'),
      r('/contacts?id=contact-1'),
    ],
    O,
  ).map((x) => x.href);
  expect(out).toEqual(['/finance?id=2027-0007', '/events?id=event-hack-night', '/settings#service-tokens', '/contacts?id=contact-1']);
  expect(internalRoute('/settings', O)).toBe('/settings');
  expect(internalRoute('/favicon.svg', O)).toBeNull();
  expect(normalizeHref('/requests/new?eventId=e1')).toBe('/finance?new=1&eventId=e1');
});

test('events: calendar helpers keep the Pacific wall clock and Monday weeks', async () => {
  const c = await import('../src/lib/calendar');
  expect(c.pacificParts('2026-11-13T02:00:00Z')).toEqual({ date: '2026-11-12', minutes: 18 * 60 });
  expect(c.mondayOf('2026-11-15')).toBe('2026-11-09');
  expect(c.mondayOf('2026-11-09')).toBe('2026-11-09');
  const grid = c.monthGrid('2026-11');
  expect(grid[0]).toEqual({ date: '2026-10-26', outside: true });
  expect(grid.length % 7).toBe(0);
  expect(grid.filter((d) => !d.outside)).toHaveLength(30);
  expect(c.addMonths('2026-12', 1)).toBe('2027-01');
  expect(c.weekLabel('2026-11-09')).toBe('November 9–15, 2026');
  expect(c.minuteRange(18 * 60, 20 * 60)).toBe('6–8 PM');
  expect(c.minuteRange(11 * 60, 13 * 60)).toBe('11 AM–1 PM');
  expect(c.minuteRange(23 * 60 + 30, 24 * 60)).toBe('11:30 PM–12 AM');
  expect(c.weekLabel('2026-11-30')).toBe('Nov 30 – Dec 6, 2026');
  expect(c.timeRange('2026-11-12T18:00:00-08:00', '2026-11-12T20:00:00-08:00')).toBe('6–8 PM');
  expect(c.timeRange('2026-11-21T10:00:00-08:00', '2026-11-21T11:30:00-08:00')).toBe('10–11:30 AM');
  expect(c.timeRange('2026-11-21T11:00:00-08:00', '2026-11-21T13:00:00-08:00')).toBe('11 AM–1 PM');
  expect(c.whenLong('2026-11-12T18:00:00-08:00', '2026-11-12T20:00:00-08:00')).toBe('November 12, 2026 · 6–8 PM · America/Los_Angeles');
  // datetime-local round trip across the November DST change
  expect(c.fromLocalInput('2026-11-12T18:00')).toBe('2026-11-12T18:00:00-08:00');
  expect(c.fromLocalInput('2026-10-30T18:00')).toBe('2026-10-30T18:00:00-07:00');
  expect(c.toLocalInput('2026-11-12T18:00:00-08:00')).toBe('2026-11-12T18:00');
  expect(c.fromLocalInput('')).toBeNull();
  expect(c.weekSlot('2026-11-12T18:00:00-08:00', '2026-11-12T20:00:00-08:00', 9, 21)).toEqual({ start: 18, len: 4 });
  expect(c.weekSlot('2026-11-12T06:00:00-08:00', '2026-11-12T07:00:00-08:00', 9, 21)).toBeNull();
});

test('events: the Luma URL rule matches the server', async () => {
  const { lumaEventUrlProblem } = await import('../src/lib/contracts');
  for (const ok of ['https://lu.ma/founder-stories', 'https://www.luma.com/abc123xy/', 'https://lu.ma/event/evt-AbCd1234', 'https://lu.ma/x1?utm=1'])
    expect(lumaEventUrlProblem(ok), ok).toBeNull();
  for (const bad of ['http://lu.ma/x1', 'https://lu.ma/', 'https://lu.ma', 'https://lu.ma/create', 'https://lu.ma/discover', 'https://lu.ma/calendar', 'https://lu.ma/a/b', 'https://evil.example/x1', 'https://lu.ma:444/x1', 'https://lu.ma:443/x1', 'https://lu.ma\\x1', 'https:lu.ma/x1', 'nope'])
    expect(lumaEventUrlProblem(bad), bad).not.toBeNull();
});

test('URLs: stored links accept http(s) only, like the server (validate.IsURL)', async () => {
  const { EventUpsertRequest, LumaIngestRequest, PurchaseRequestUpdateRequest } = await import('../src/lib/contracts');
  const schemas = [
    EventUpsertRequest.shape.url,
    LumaIngestRequest.shape.event.shape.url,
    PurchaseRequestUpdateRequest.shape.itemUrl,
  ];
  for (const schema of schemas) {
    for (const ok of ['https://www.adafruit.com/', 'http://x.y/path?q=1']) expect(schema.safeParse(ok).success, ok).toBe(true);
    for (const bad of ['javascript:alert(1)', 'data:text/html,<b>x</b>', 'ftp://x.y/file', 'mailto:a@b.co', 'file:///etc/passwd'])
      expect(schema.safeParse(bad).success, bad).toBe(false);
  }
});

test('V0.4: V0.3 widget layouts migrate to block sizes in place', () => {
  const layout = migrateLayout([
    { id: 'activity', size: 'L' },
    { id: 'kpis', size: 'M' },
    { id: 'my-action', size: 'S' },
    { id: 'member-signups', size: 'M' },
    { id: 'kpi-budget', size: '1x1' }, // already produced by kpis: dropped, not duplicated
    { id: 'unknown', size: 'S' },
  ]);
  expect(layout).toEqual([
    { id: 'activity', size: '4x2' },
    { id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'kpi-reflection', size: '1x1' }, { id: 'kpi-budget', size: '1x1' }, { id: 'kpi-pending', size: '1x1' },
    { id: 'my-action', size: '2x1' },
    { id: 'member-signups', size: '2x2' },
    { id: 'unknown', size: '1x1' },
  ]);
  // A saved V0.4 layout passes through untouched; an unsupported size snaps to the nearest.
  expect(migrateLayout(defaultWidgetLayout)).toEqual(defaultWidgetLayout);
  expect(migrateLayout([{ id: 'kpi-pending', size: '4x2' }])).toEqual([{ id: 'kpi-pending', size: '2x1' }]);
  expect(nearestSize(['1x1', '2x2'], '2x1')).toBe('1x1');
  expect(nearestSize(['2x2', '4x2'], '4x1')).toBe('2x2');
});

test('moveTo clamps and keeps the array when nothing moves', () => {
  const l = [{ id: 'a', size: '1x1' as const }, { id: 'b', size: '1x1' as const }, { id: 'c', size: '1x1' as const }];
  expect(moveTo(l, 'c', 0).map((w) => w.id)).toEqual(['c', 'a', 'b']);
  expect(moveTo(l, 'a', 99).map((w) => w.id)).toEqual(['b', 'c', 'a']);
  expect(moveTo(l, 'a', -5)).toBe(l);
  expect(moveTo(l, 'zzz', 1)).toBe(l);
});

test('onboarding Key figures expands to the five stat tiles in default order', () => {
  const l = layoutForChoices(new Set(['kpis', 'member-signups']));
  expect(l.map((w) => w.id)).toEqual(['kpi-upcoming', 'kpi-checkin', 'kpi-reflection', 'kpi-budget', 'kpi-pending', 'member-signups']);
});

test('profile rules match the server (isLinkedIn, YYYY-MM graduation month)', () => {
  for (const ok of ['https://linkedin.com', 'https://www.linkedin.com/in/casey', 'https://LinkedIn.com/in/x', 'https://uk.linkedin.com/in/x'])
    expect(isLinkedIn(ok), ok).toBe(true);
  for (const bad of ['http://linkedin.com/in/x', 'https://evil.example/in/x', 'https://linkedin.com.evil.example/', 'https://notlinkedin.com/in/x', 'javascript:alert(1)', 'linkedin.com/in/x'])
    expect(isLinkedIn(bad), bad).toBe(false);
  for (const ok of ['2028-05', '2030-12']) expect(isGradMonth(ok), ok).toBe(true);
  for (const bad of ['2028-13', '2028-00', '28-05', '2028-5', 'May 2028']) expect(isGradMonth(bad), bad).toBe(false);
});

// Greeting dates are constructed in the runtime's local calendar, never parsed as UTC.
import { localDay, pickGreeting, readState, writeState } from '../src/ui/views/home/greeting';
const greetingDate = (hour: number, minute = 0) => new Date(2026, 10, 11, hour, minute);
for (const [hour, minute, message] of [
  [4, 59, 'Go sleep, bro'], [5, 0, 'Good morning, Ada'],
  [11, 59, 'Good morning, Ada'], [12, 0, 'Good afternoon, Ada'],
  [16, 59, 'Good afternoon, Ada'], [17, 0, 'Good evening, Ada'],
  [23, 59, 'Good evening, Ada'], [0, 0, 'Go sleep, bro'],
] as const) {
  test(`greeting boundary ${hour}:${minute}`, () => {
    expect(pickGreeting(greetingDate(hour, minute), 'Ada', null, () => 1)).toBe(message);
  });
}
test('greeting precedence, randomness, signed-out state and empty name', () => {
  const today = { day: localDay(greetingDate(10)), signedOut: true };
  expect(pickGreeting(greetingDate(10), 'Ada', null, () => 1 / 365 - 0.000001)).toBe('Lenny was here');
  expect(pickGreeting(greetingDate(10), 'Ada', null, () => 1 / 365)).toBe('Good morning, Ada');
  expect(pickGreeting(greetingDate(2), 'Ada', today, () => 0)).toBe('Go sleep, bro');
  expect(pickGreeting(greetingDate(10), 'Ada', today, () => 0)).toBe('Lenny was here');
  expect(pickGreeting(greetingDate(10), 'Ada', today, () => 1)).toBe('Welcome back, Ada');
  expect(pickGreeting(greetingDate(10), 'Ada', { ...today, signedOut: false }, () => 0)).toBeNull();
  expect(pickGreeting(greetingDate(10), 'Ada', { day: '2026-11-10', signedOut: true }, () => 1)).toBe('Good morning, Ada');
  expect(pickGreeting(greetingDate(10), '  ', null, () => 1)).toBe('Good morning');
});
test('greeting storage catches read/write failures and claims fallback once per tab', () => {
  const values = new Map<string, string>();
  const session = () => ({ getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } });
  const blocked = (): Storage => { throw new Error('blocked'); };
  const state = { day: '2026-11-11', signedOut: false };
  expect(readState('a', blocked, blocked).available).toBe(false);
  expect(writeState('a', state, blocked, blocked)).toBe(false);
  expect(readState('a', blocked, session)).toEqual({ state: null, fallback: true, available: true });
  expect(writeState('a', state, blocked, session)).toBe(true);
  expect(writeState('a', { ...state, day: '2026-11-12' }, blocked, session)).toBe(false);
  expect(readState('a', blocked, session).state).toEqual(state);
  expect(readState('b', blocked, session).state).toBeNull();
  expect(writeState('b', state, session, blocked)).toBe(true);
  expect(readState('b', session, blocked).state).toEqual(state);
  values.set('home-greeting:b', '{invalid');
  expect(readState('b', session, blocked).state).toBeNull();
  const brokenReads = () => ({ getItem: () => { throw new Error('read denied'); }, setItem: () => {} });
  const memory = readState('d', brokenReads, session);
  expect(writeState('d', state, brokenReads, session, memory.fallback)).toBe(true);
  expect(readState('d', brokenReads, session).state).toEqual(state);
  const readOnly = () => ({ getItem: () => null, setItem: () => { throw new Error('quota'); } });
  expect(writeState('c', state, readOnly, session)).toBe(true);
  expect(writeState('c', state, readOnly, session)).toBe(false);
});

import { addSlot, footprint, gridColumns, pack, readingOrder, settle, type GridCell, type Placement } from '../src/ui/widgets/grid/layout';
for (const [width, columns] of [[390, 2], [650, 4], [960, 4], [1200, 5], [1450, 6], [1700, 7], [1950, 8], [2200, 9], [2500, 10], [5000, 10]]) {
  test(`Home dense packing stays bounded and fills the top at ${columns} columns (${width}px container)`, () => {
    expect(gridColumns(width!)).toBe(columns);
    const layout: Placement[] = [
      { id: 'a', size: '1x1' }, { id: 'b', size: '4x2' }, { id: 'c', size: '2x2' },
      { id: 'd', size: '1x2' }, { id: 'e', size: '2x1' }, { id: 'f', size: '1x1' },
    ];
    const covers = (cells: GridCell[], x: number, y: number) => cells.some(c => x >= c.x && x < c.x + c.w && y >= c.y && y < c.y + c.h);
    const bounded = (cells: GridCell[]) => {
      for (const cell of cells) {
        expect(cell.x).toBeGreaterThanOrEqual(0);
        expect(cell.x + cell.w).toBeLessThanOrEqual(columns!);
        expect(cells.filter(other => other.id !== cell.id && cell.x < other.x + other.w && other.x < cell.x + cell.w && cell.y < other.y + other.h && other.y < cell.y + cell.h)).toEqual([]);
      }
    };
    /** A gap is left only where no widget placed later (in reading order) could have started. */
    const dense = (cells: GridCell[]) => {
      const bottom = Math.max(...cells.map(c => c.y + c.h));
      for (let y = 0; y < bottom; y++) for (let x = 0; x < columns!; x++) {
        if (covers(cells, x, y)) continue;
        for (const later of cells.filter(c => c.y > y || (c.y === y && c.x > x))) {
          const others = cells.filter(c => c.id !== later.id && (c.y < y || (c.y === y && c.x < x)));
          let fits = x + later.w <= columns!;
          for (let dy = 0; fits && dy < later.h; dy++) for (let dx = 0; fits && dx < later.w; dx++) if (covers(others, x + dx, y + dy)) fits = false;
          expect(fits, `${later.id} fits the gap at (${x},${y})`).toBe(false);
        }
      }
    };
    const packed = pack(layout, width!);
    bounded(packed); dense(packed);
    expect(pack(layout, width!)).toEqual(packed); // deterministic
    if (columns! >= 4) expect(packed.find(c => c.id === 'b')!.w).toBe(4);
    // The settled (reading) order packs to the same picture, so a save and reload match.
    expect(pack(settle(layout, width!), width!).map(({ id, x, y }) => ({ id, x, y })).sort((p, q) => p.id.localeCompare(q.id)))
      .toEqual(packed.map(({ id, x, y }) => ({ id, x, y })).sort((p, q) => p.id.localeCompare(q.id)));
    // Growing a widget pinned at its top-left: it keeps the spot; the rest pack around it.
    const a = packed.find(c => c.id === 'a')!;
    const grown = settle(layout.map(p => p.id === 'a' ? { ...p, size: '2x2' as const } : p), width!, { id: 'a', x: a.x, y: a.y });
    const after = pack(grown, width!);
    bounded(after); dense(after);
    if (a.x + footprint('2x2', width!).w <= columns!) expect(after.find(c => c.id === 'a')).toMatchObject({ x: a.x, y: a.y });
    expect(readingOrder(after)).toEqual(grown);
    // Removing a widget never leaves a gap something later fits.
    const removed = pack(settle(layout.filter(p => p.id !== 'c'), width!), width!);
    bounded(removed); dense(removed);
    // The Add tile follows the last widget; a new 1×1 takes the first free cell.
    const slot = addSlot(after, width!);
    const last = Math.max(...after.map(c => (c.y + c.h - 1) * columns! + c.x + c.w - 1));
    expect(slot.y * columns! + slot.x).toBe(last + 1);
    const added = pack([...grown, { id: 'new', size: '1x1' }], width!);
    const fresh = added.find(c => c.id === 'new')!;
    bounded(added);
    for (let at = 0; at < fresh.y * columns! + fresh.x; at++) expect(covers(added, at % columns!, Math.floor(at / columns!))).toBe(true);
  });
}

test('Design "Waiting on me" counts a request once when it is both assigned to me and awaiting my approval', () => {
  const me = { id: 'u1', name: 'Me', avatarUrl: null };
  const item = (id: string, over: Partial<DesignRequestItem>) => ({ id, stage: 'new', dueDate: null, updatedAt: '2026-11-01T00:00:00Z', requester: { id: 'other', name: 'O', avatarUrl: null }, assignee: null, ...over }) as DesignRequestItem;
  const items = [
    item('both', { stage: 'in-review', requester: me, assignee: me }), // assigned to me AND to approve
    item('assigned', { stage: 'in-progress', assignee: me }),
    item('approve', { stage: 'in-review', requester: me, assignee: { id: 'x', name: 'X', avatarUrl: null } }),
    item('delivered', { stage: 'delivered', assignee: me }),
  ];
  expect(designStats(items, 'u1', '2026-11-13').mine).toBe(3);
  // The tile's link opens what it counts.
  expect(items.filter((i) => matchesFilter(i, 'waiting', 'u1')).map((i) => i.id)).toEqual(['both', 'assigned', 'approve']);
});

test('Design: a reloaded list keeps the delivered work loaded before, and wins where both have a request', () => {
  const item = (id: string, stage = 'delivered') => ({ id, stage }) as DesignRequestItem;
  const list = { items: [item('new'), item('reopened', 'in-review')], deliveredNextCursor: 'first' } as DesignRequestsListResponse;
  const r = withHistory(list, { items: [item('new'), item('reopened'), item('old')], deliveredNextCursor: null });
  expect(r.items.map((i) => [i.id, i.stage])).toEqual([['new', 'delivered'], ['reopened', 'in-review'], ['old', 'delivered']]);
  expect(r.deliveredNextCursor).toBeNull();
});

test('Design lanes map the five stages and only offer moves the viewer may make', () => {
  expect((['new', 'accepted', 'in-progress', 'in-review', 'delivered'] as const).map(laneOf)).toEqual(['todo', 'todo', 'doing', 'review', 'done']);
  const item = (stage: DesignRequestItem['stage'], requester = 'req') => ({ id: 'i', stage, requester: { id: requester, name: 'R', avatarUrl: null }, assignee: null }) as unknown as DesignRequestItem;
  const director = { id: 'd', isDesigner: false, isWorker: true, isLeadership: false };
  const leadership = { ...director, isLeadership: true };
  const officer = { id: 'req', isDesigner: false, isWorker: false, isLeadership: false };
  // To do prefers Accepted; a card never "moves" into its own lane.
  expect(laneTarget(item('in-progress'), 'todo', director)).toBe('accepted');
  expect(laneTarget(item('new'), 'todo', director)).toBeNull();
  // Only an owner drops into Done (as an override); everyone else waits for the requester.
  expect(laneTarget(item('in-review'), 'done', director)).toBeNull();
  expect(laneTarget(item('in-review'), 'done', leadership)).toBe('delivered');
  // The design team reopens delivered work into any earlier lane (the Done toast's Undo uses the exact stage).
  expect(laneTarget(item('delivered'), 'review', director)).toBe('in-review');
  expect(laneTarget(item('delivered'), 'doing', director)).toBe('in-progress');
  expect(laneTarget(item('delivered'), 'todo', director)).toBe('accepted');
  expect(designMoveTargets(item('delivered'), director)).toEqual(['new', 'accepted', 'in-progress', 'in-review']);
  // A requester outside the team can't reopen from the board (their approval Undo lives in the detail).
  expect(designMoveTargets(item('delivered', 'req'), officer)).toEqual([]);
  // A requester outside the design team may only send their review back to Doing.
  expect(laneTarget(item('in-review'), 'doing', officer)).toBe('in-progress');
  expect(laneTarget(item('new'), 'doing', officer)).toBeNull();
});

test('DesignLinks picks Figma or Canva from the URL host', () => {
  expect(designTool('https://www.figma.com/design/abc/Poster')).toBe('figma');
  expect(designTool('https://figma.com/file/x')).toBe('figma');
  expect(designTool('https://www.canva.com/design/DAF/edit')).toBe('canva');
  expect(designTool('https://canva.link/abc')).toBe('canva');
  expect(designTool('https://evilfigma.com/x')).toBe('file');
  expect(designTool('https://drive.google.com/drive/folders/1')).toBe('file');
  expect(designTool('not a url')).toBe('file');
  expect(designTool(null)).toBe('file');
});

test('Design: what is due this week, and the order of the cards in a lane', () => {
  const me = { id: 'u1', name: 'Me', avatarUrl: null };
  const item = (id: string, over: Partial<DesignRequestItem>) => ({ id, stage: 'accepted', dueDate: null, updatedAt: '2026-11-01T00:00:00Z', requester: { id: 'o', name: 'O', avatarUrl: null }, assignee: null, ...over }) as DesignRequestItem;
  const items = [
    item('late', { dueDate: '2026-11-10' }),
    item('soon', { dueDate: '2026-11-19' }),
    item('later', { dueDate: '2026-11-21' }),
    item('approve', { stage: 'in-review', requester: me }),
    item('done', { stage: 'delivered', dueDate: '2026-11-12' }),
  ];
  expect(thisWeek(items, 'u1', '2026-11-13').map((i) => i.id)).toEqual(['late', 'soon', 'approve']);
  // A lane: soonest due first and undated last; Done: the newest first.
  const lanes = [
    item('undated', {}),
    item('later', { dueDate: '2026-12-01', stage: 'new' }),
    item('first', { dueDate: '2026-11-02' }),
    item('doing', { stage: 'in-progress', dueDate: '2026-11-01' }),
    item('older', { stage: 'delivered', updatedAt: '2026-11-03T00:00:00Z', dueDate: '2026-10-01' }),
    item('newest', { stage: 'delivered', updatedAt: '2026-11-09T00:00:00Z', dueDate: '2026-11-08' }),
  ];
  expect(laneItems(lanes, 'todo').map((i) => i.id)).toEqual(['first', 'later', 'undated']);
  expect(laneItems(lanes, 'done').map((i) => i.id)).toEqual(['newest', 'older']);
});

test('Design: a due date says how soon it is, and search reads the title, event and program', () => {
  const due = (dueDate: string | null, stage = 'accepted') => dueText({ dueDate, stage } as DesignRequestItem, '2026-11-13');
  expect(due('2026-11-10')).toBe('Nov 10, overdue');
  expect(due('2026-11-13')).toBe('Nov 13, today');
  expect(due('2026-11-14')).toBe('Nov 14, in 1 day');
  expect(due('2026-11-16')).toBe('Nov 16, in 3 days');
  expect(due('2026-11-17')).toBe('Nov 17');
  expect(due(null)).toBe('No date');
  expect(due('2026-11-10', 'delivered')).toBe('Nov 10');
  const r = { title: 'Welcome card', event: null, program: 'Mentorship' } as DesignRequestItem;
  const e = { title: 'Poster', event: { name: 'Hack Night' }, program: null } as DesignRequestItem;
  expect([matchesSearch(r, ' welcome '), matchesSearch(r, 'MENTOR'), matchesSearch(e, 'hack'), matchesSearch(e, 'mentor'), matchesSearch(e, '')]).toEqual([true, true, true, false, true]);
});

const calendarItem = (id: string, date: string, startsAt: string | null = null, endsAt: string | null = null): CalendarFeedItem => ({
  id, source: 'events', type: 'event', title: id, date, startsAt, endsAt, lumaUrl: null, location: null, href: `/events?id=${id}`,
});

test('M-086: bucketed calendar items equal the old filter for 200 items with ≤ one end conversion each', async () => {
  const { bucketCalendarItems } = await import('../src/ui/widgets/calendar/CalendarWidget');
  const day = (offset: number) => new Date(Date.UTC(2026, 9, 26 + offset)).toISOString().slice(0, 10);
  const feed = Array.from({ length: 200 }, (_, i) => {
    const date = day(i % 42);
    const timed = i % 10 !== 0;
    return calendarItem(`item-${i}`, date, timed ? `${date}T20:00:00Z` : null, timed ? `${day(i % 42 + 2)}T20:00:00Z` : null);
  });
  const original = Intl.DateTimeFormat.prototype.formatToParts;
  let calls = 0;
  Intl.DateTimeFormat.prototype.formatToParts = function (date) {
    calls++;
    return original.call(this, date);
  };
  let buckets: Map<string, CalendarFeedItem[]>;
  try {
    buckets = bucketCalendarItems(feed, day(0), day(42));
  } finally {
    Intl.DateTimeFormat.prototype.formatToParts = original;
  }
  expect(calls, 'one exclusive-end conversion per timed item, not 42 per item').toBe(180);
  const oldItemsOn = (date: string) => feed.filter((item) => {
    if (!item.startsAt) return item.date === date;
    const last = item.endsAt ? new Date(new Date(item.endsAt).getTime() - 1) : null;
    const parts = last ? Object.fromEntries(new Intl.DateTimeFormat('en-US', { timeZone: 'America/Los_Angeles', hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(last).map((x) => [x.type, x.value])) : null;
    const lastDate = parts ? `${parts.year}-${parts.month}-${parts.day}` : item.date;
    return item.date <= date && lastDate >= date;
  }).sort((a, b) => (a.startsAt ?? '').localeCompare(b.startsAt ?? ''));
  for (let i = 0; i < 42; i++) expect(buckets.get(day(i)) ?? [], day(i)).toEqual(oldItemsOn(day(i)));
});

test('M-086: multi-day spans and exclusive-midnight ends keep their dates', async () => {
  const { bucketCalendarItems } = await import('../src/ui/widgets/calendar/CalendarWidget');
  const items = [
    calendarItem('dst-span', '2026-10-31', '2026-11-01T06:00:00Z', '2026-11-02T10:00:00Z'),
    calendarItem('midnight', '2026-11-01', '2026-11-02T07:30:00Z', '2026-11-02T08:00:00Z'),
    calendarItem('after-midnight', '2026-11-01', '2026-11-02T07:30:00Z', '2026-11-02T08:00:00.001Z'),
    calendarItem('date-only', '2026-10-30'),
  ];
  const buckets = bucketCalendarItems(items, '2026-10-31', '2026-11-04');
  const dates = (id: string) => [...buckets.entries()].filter(([, list]) => list.some((item) => item.id === id)).map(([date]) => date);
  expect(dates('dst-span')).toEqual(['2026-10-31', '2026-11-01', '2026-11-02']);
  expect(dates('midnight')).toEqual(['2026-11-01']);
  expect(dates('after-midnight')).toEqual(['2026-11-01', '2026-11-02']);
  expect(dates('date-only')).toEqual([]); // clipped before the visible range
});

test('10-home-004: one day’s calendar items sort by instant across offsets, date-only first', async () => {
  const { bucketCalendarItems } = await import('../src/ui/widgets/calendar/CalendarWidget');
  const items = [
    calendarItem('second', '2026-11-10', '2026-11-10T09:00:00-08:00'),
    calendarItem('first', '2026-11-10', '2026-11-10T10:00:00-05:00'),
    calendarItem('deadline', '2026-11-10'),
  ];
  expect(bucketCalendarItems(items, '2026-11-09', '2026-11-16').get('2026-11-10')!.map((item) => item.id)).toEqual(['deadline', 'first', 'second']);
});

// ───────────── Org calendar: shared calendar layout and /calendar helpers ─────────────

const orgEvent = (over: Partial<OrgCalendarEvent>): OrgCalendarEvent => ({
  id: 'm1', calendarKey: 'internal', title: 'Sync', description: '', location: '', startsAt: '2027-03-10T10:00:00-08:00', endsAt: '2027-03-10T11:00:00-08:00',
  allDay: false, tentativeFrom: null, tentativeTo: null, rrule: null, seriesStartsAt: null, seriesEndsAt: null, reminders: [], sendInvites: false, invitees: [], sourceKind: 'manual', sourceId: null, sourceHref: null,
  googleEventId: null, googleEtag: null, createdBy: null, updatedBy: null, createdAt: 0, updatedAt: 0,
  origin: 'dashboard', organizerEmail: null, guestsCanInvite: false, attendees: [], myStatus: null, kind: 'meeting', done: false, ...over,
});

test('Home keeps invitations by occurrence, skips other meetings and preserves feed originals and cancellations', async () => {
  const { homeItems } = await import('../src/ui/widgets/calendar/items');
  const saved = calendarItem('club', '2027-03-10');
  const deadline = { ...calendarItem('due', saved.date), source: 'org-deadlines' };
  const mine = orgEvent({ myStatus: 'needsAction' });
  const items = homeItems([saved, deadline, { ...saved, id: 'gone', type: 'cancelled' }], [
    mine, mine, orgEvent({ id: 'other' }),
    { ...mine, startsAt: '2027-03-17T17:00:00Z', endsAt: '2027-03-17T18:00:00Z' },
    { ...mine, id: 'projected', sourceKind: 'event', sourceId: 'club' },
    { ...mine, id: 'cancelled', sourceKind: 'event', sourceId: 'gone' },
    orgEvent({ id: 'due', kind: 'deadline', startsAt: saved.date }),
  ]);
  expect(items.map((i) => i.id)).toEqual(['club', 'due', occurrenceKey(mine), 'm1~2027-03-17T17:00:00Z']);
  expect(items[0]).toEqual(saved);
  expect(new URL(items[2]!.href, O).searchParams.get('at')).toBe(occurrenceKey(mine));
});

test('Home clips tentative and all-day meetings and respects Pacific midnight across DST', async () => {
  const { homeItems } = await import('../src/ui/widgets/calendar/items');
  const { bucketCalendarItems } = await import('../src/ui/widgets/calendar/CalendarWidget');
  const mine = orgEvent({ myStatus: 'accepted', allDay: true });
  const items = homeItems([], [
    { ...mine, title: 'Fixed', startsAt: '2026-10-31', endsAt: '2026-11-02' },
    { ...mine, title: 'Maybe', startsAt: null, endsAt: null, tentativeFrom: '2026-11-01', tentativeTo: '2026-11-02' },
    { ...mine, title: 'Late', allDay: false, startsAt: '2026-11-02T07:00:00Z', endsAt: '2026-11-02T08:00:00Z' },
  ]);
  const days = bucketCalendarItems(items, '2026-11-01', '2026-11-03');
  expect([...days.values()].map((day) => day.map((i) => i.title))).toEqual([['Fixed', 'Maybe', 'Late'], ['Maybe']]);
});

test('org calendar: RSVP buttons only where the server accepts an answer', () => {
  expect(canRSVP(orgEvent({ myStatus: 'needsAction' }))).toBe(true);
  expect(canRSVP(orgEvent({ myStatus: null }))).toBe(false);
  expect(canRSVP(orgEvent({ myStatus: 'accepted', origin: 'inbound' }))).toBe(false);
  // Draft and tentative Events hold their invites (orgInvitesHeld), so orgRSVP refuses them.
  expect(canRSVP(orgEvent({ myStatus: 'needsAction', sourceKind: 'event', startsAt: null, endsAt: null, tentativeFrom: '2027-03-01', tentativeTo: '2027-03-05' }))).toBe(false);
  expect(canRSVP(orgEvent({ myStatus: 'needsAction', sourceKind: 'event', title: '[Draft] Gala' }))).toBe(false);
  expect(canRSVP(orgEvent({ myStatus: 'needsAction', sourceKind: 'event', title: 'Gala' }))).toBe(true);
  expect(canRSVP(orgEvent({ myStatus: 'needsAction', title: '[Draft] Sync' }))).toBe(true);
});

test('calendar layout: overlapping blocks share columns; separate clusters stay full width', () => {
  // 10:00–11:00 and 10:30–11:30 overlap; 13:00 stands alone.
  expect(overlapLanes([{ start: 2, len: 2 }, { start: 3, len: 2 }, { start: 8, len: 2 }])).toEqual([{ lane: 0, lanes: 2 }, { lane: 1, lanes: 2 }, { lane: 0, lanes: 1 }]);
  // A long block with two later ones beside it: three in a chain need only two columns.
  expect(overlapLanes([{ start: 0, len: 6 }, { start: 1, len: 2 }, { start: 3, len: 2 }])).toEqual([{ lane: 0, lanes: 2 }, { lane: 1, lanes: 2 }, { lane: 1, lanes: 2 }]);
  // Touching (one ends as the next starts) is not overlapping.
  expect(overlapLanes([{ start: 0, len: 2 }, { start: 2, len: 2 }])).toEqual([{ lane: 0, lanes: 1 }, { lane: 0, lanes: 1 }]);
  expect(overlapLanes([])).toEqual([]);
});

test('calendar layout: spans clip to the week; days bucket spans first, then by start', () => {
  expect(clipSpan('2027-03-09', '2027-03-12', '2027-03-08')).toEqual({ start: 1, len: 4 });
  expect(clipSpan('2027-03-01', '2027-03-20', '2027-03-08')).toEqual({ start: 0, len: 7 });
  expect(clipSpan('2027-03-14', '2027-03-16', '2027-03-08')).toEqual({ start: 6, len: 1 });
  expect(clipSpan('2027-03-15', '2027-03-16', '2027-03-08')).toBeNull();
  const span: CalEntry = { id: 's', title: 'Retreat', from: '2027-03-09', to: '2027-03-11', tentative: true };
  const late: CalEntry = { id: 'b', title: 'Late', startsAt: '2027-03-10T18:00:00-08:00' };
  const early: CalEntry = { id: 'a', title: 'Early', startsAt: '2027-03-10T09:00:00-08:00' };
  expect(entryDays(span)).toEqual(['2027-03-09', '2027-03-10', '2027-03-11']);
  expect(entryDays(late)).toEqual(['2027-03-10']);
  const days = byDay([late, span, early]);
  expect([...days.keys()]).toEqual(['2027-03-09', '2027-03-10', '2027-03-11']);
  expect(days.get('2027-03-10')!.map((e) => e.id)).toEqual(['s', 'a', 'b']);
  // Hours widen from 9–21 to fit an early start and a late end.
  expect(hourRange([early, late])).toEqual([9, 21]);
  expect(hourRange([{ id: 'x', title: 'x', startsAt: '2027-03-10T07:30:00-08:00', endsAt: '2027-03-10T22:15:00-08:00' }])).toEqual([7, 23]);
});

test('org calendar: the full-day week opens at now, the earliest start or 8 AM', () => {
  const week = ['2027-03-08', '2027-03-09', '2027-03-10', '2027-03-11', '2027-03-12', '2027-03-13', '2027-03-14'];
  // Today's week: the now line about a third of the way down.
  expect(weekOpensAt(week, '2027-03-10', 14 * 60 + 40, [9 * 60])).toEqual({ minute: 14 * 60 + 40, at: 1 / 3 });
  // Another week: 8 AM, or the earliest start when it is earlier.
  expect(weekOpensAt(week, '2027-04-01', 600, [])).toEqual({ minute: 8 * 60, at: 0 });
  expect(weekOpensAt(week, '2027-04-01', 600, [13 * 60, 6 * 60 + 30])).toEqual({ minute: 6 * 60 + 30, at: 0 });
  expect(weekOpensAt(week, '2027-04-01', 600, [18 * 60])).toEqual({ minute: 8 * 60, at: 0 });
});

test('org calendar: items become entries (timed, all-day, tentative, locked)', () => {
  const timed = orgEntry(orgEvent({}), 'blue', 'Internal Meetings');
  expect(timed).toMatchObject({ id: 'm1~2027-03-10T10:00:00-08:00', startsAt: '2027-03-10T10:00:00-08:00', hue: 'blue', locked: false });
  const allDay = orgEntry(orgEvent({ startsAt: '2027-03-12', endsAt: '2027-03-14', allDay: true }), 'teal', 'External Meetings');
  expect(allDay).toMatchObject({ from: '2027-03-12', to: '2027-03-13' });
  expect(allDay.startsAt).toBeUndefined();
  const tentative = orgEntry(orgEvent({ startsAt: null, endsAt: null, allDay: true, tentativeFrom: '2027-03-09', tentativeTo: '2027-03-12' }), 'blue', 'Internal Meetings');
  expect(tentative).toMatchObject({ from: '2027-03-09', to: '2027-03-12', tentative: true, agendaWhen: 'Tentative · Mar 9 – Mar 12' });
  const locked = orgEntry(orgEvent({ calendarKey: 'events', sourceKind: 'event', title: '[Draft] Social' }), 'coral', 'Events');
  expect(locked).toMatchObject({ locked: true, draft: true });
  // Recurring occurrences share the master id, so they are keyed by start too.
  expect(occurrenceKey({ id: 'm1', startsAt: null, tentativeFrom: '2027-03-09' })).toBe('m1~2027-03-09');
});

test('org calendar: recurrence round-trips through RRULE text', () => {
  expect(buildRepeat('none', '')).toBeNull();
  expect(buildRepeat('weekly', '')).toBe('RRULE:FREQ=WEEKLY');
  expect(buildRepeat('biweekly', '')).toBe('RRULE:FREQ=WEEKLY;INTERVAL=2');
  expect(buildRepeat('daily', '')).toBe('RRULE:FREQ=DAILY');
  expect(buildRepeat('monthly', '')).toBe('RRULE:FREQ=MONTHLY');
  // Until is the whole last day on the selected (Los Angeles) clock: 23:59:59 PDT → 06:59:59Z.
  expect(buildRepeat('weekly', '2027-06-01')).toBe('RRULE:FREQ=WEEKLY;UNTIL=20270602T065959Z');
  for (const r of ['daily', 'weekly', 'biweekly', 'monthly'] as const) expect(parseRepeat(buildRepeat(r, '2027-06-01'))).toEqual({ repeat: r, until: '2027-06-01' });
  expect(parseRepeat(null)).toEqual({ repeat: 'none', until: '' });
  // Rules the drawer can't express are kept untouched.
  const custom = 'RRULE:FREQ=WEEKLY;BYDAY=MO,WE';
  expect(parseRepeat(custom).repeat).toBe('custom');
  expect(buildRepeat('custom', '', custom)).toBe(custom);
  // Google's own weekly rule names the start's weekday (and often WKST): still plain weekly.
  expect(parseRepeat('RRULE:FREQ=WEEKLY;WKST=SU;BYDAY=WE', '2027-03-10T14:00:00-08:00')).toEqual({ repeat: 'weekly', until: '' });
  expect(parseRepeat('RRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=WE;UNTIL=20270501T065959Z', '2027-03-10T14:00:00-08:00')).toEqual({ repeat: 'biweekly', until: '2027-04-30' });
  expect(parseRepeat('RRULE:FREQ=WEEKLY;BYDAY=TH', '2027-03-10T14:00:00-08:00').repeat).toBe('custom');
  expect(parseRepeat('RRULE:FREQ=WEEKLY;BYDAY=WE').repeat).toBe('custom');
  // An all-day series takes a DATE UNTIL, like its DATE start.
  expect(buildRepeat('weekly', '2027-06-01', null, true)).toBe('RRULE:FREQ=WEEKLY;UNTIL=20270601');
  expect(parseRepeat('RRULE:FREQ=WEEKLY;UNTIL=20270601')).toEqual({ repeat: 'weekly', until: '2027-06-01' });
});

test('org calendar: toggles, ranges and create prefill', () => {
  expect(readToggles(null)).toMatchObject({ internal: true, events: true, design: true, buildspace: true });
  expect(readToggles('{"internal":false,"design":false,"bogus":1}')).toMatchObject({ internal: false, external: true, design: false, purchase: true });
  expect(readToggles('not json').internal).toBe(true);
  // A day of margin each side: the server reads dates as Los Angeles midnights (viewer may be elsewhere).
  expect(viewRange('week', '2027-03', '2027-03-08')).toEqual({ from: '2027-03-07', to: '2027-03-16' });
  expect(viewRange('month', '2027-03', '2027-03-08')).toEqual({ from: '2027-02-28', to: '2027-04-06' });
  expect(stepView('month', '2027-12', '2027-12-06', 1)).toEqual({ m: '2028-01', w: '2027-12-27' });
  expect(stepView('week', '2027-03', '2027-03-29', 1)).toEqual({ m: '2027-04', w: '2027-04-05' });
  expect(prefill('2027-03-10T14:30')).toEqual({ date: '2027-03-10', start: '14:30', end: '15:30' });
  // A drag carries its end; a backwards or empty range still lasts half an hour.
  expect(prefill('2027-03-10T13:00-14:30')).toEqual({ date: '2027-03-10', start: '13:00', end: '14:30' });
  expect(prefill('2027-03-10T13:00-13:00')).toEqual({ date: '2027-03-10', start: '13:00', end: '13:30' });
  expect(prefill('2027-03-10')).toEqual({ date: '2027-03-10', start: '10:00', end: '11:00' });
  expect(prefill('1', new Date('2027-03-10T17:20:00Z'))).toEqual({ date: '2027-03-10', start: '10:00', end: '11:00' });
  // 11:24 PM: no next hour today, so tomorrow morning rather than an hour already half gone.
  expect(prefill('1', new Date('2027-03-11T07:24:00Z'))).toEqual({ date: '2027-03-11', start: '10:00', end: '11:00' });
  expect(prefill('1', new Date('2027-03-11T06:24:00Z'))).toEqual({ date: '2027-03-10', start: '23:00', end: '23:59' });
});

test('org calendar: same-day overlay items group per source', () => {
  const item = (id: string, source: string, date: string, title: string, startsAt: string | null = null) => ({ id, source, type: 'x', title, date, startsAt, endsAt: null, lumaUrl: null, location: null, href: '/x' });
  const groups = overlayGroups([
    item('1', 'buildspace-weekly', '2026-11-08', 'Weekly check-in due · Alex'),
    item('2', 'buildspace-weekly', '2026-11-08', 'Weekly check-in due · Sam'),
    item('3', 'buildspace-weekly', '2026-11-15', 'Weekly check-in due · Alex'),
    item('4', 'design', '2026-11-08', 'Poster'),
    item('5', 'design', '2026-11-08', 'Slides', '2026-11-08T17:00:00Z'),
  ]);
  expect(groups.map((g) => g.map((i) => i.id))).toEqual([['1', '2'], ['3'], ['4'], ['5']]);
  expect(overlayTitle(groups[0]!)).toBe('Weekly check-in due (2)');
  expect(overlayTitle(groups[1]!)).toBe('Weekly check-in due · Alex');
  const done = { ...groups[0]![1]!, title: 'Weekly check-in due · Sam · Project', done: true };
  expect(overlayTitle([done])).toBe('Done · Weekly check-in due · Sam · Project');
  expect(overlayTitle([groups[0]![0]!, done])).toBe('Weekly check-in due (2, 1 done)');
  // Overlays take their toggle's colour (none a calendar uses), not the feed source's.
  expect(overlayEntry(groups[0]!, { id: 'buildspace-weekly', label: 'x', icon: 'x', hue: 'teal' })).toMatchObject({ hue: 'ink', overlay: true, locked: true });
  expect(overlayEntry(groups[2]!, undefined).hue).toBe('amber');
  expect(overlayEntry([item('9', 'buildspace-mentor', '2026-11-16', 'Mentor check-in')], { id: 'buildspace-mentor', label: 'x', icon: 'x', hue: 'violet' }).hue).toBe('ink');
});

test('org calendar: the URL picks the month and week the page shows (navigation round-trips)', () => {
  const nav = (view: 'month' | 'week', url: { m: string | null; w: string | null }, today: string, n: number) => {
    const p = periodFromParams(url.m, url.w, today);
    return periodParams(stepView(view, p.month, p.monday, n), today);
  };
  // Today is Sun Nov 22, 2026; November starts on a Sunday. Month › then ‹ comes back to November.
  let url: { m: string | null; w: string | null } = { m: null, w: null };
  url = nav('month', url, '2026-11-22', 1);
  expect(periodFromParams(url.m, url.w, '2026-11-22').month).toBe('2026-12');
  url = nav('month', url, '2026-11-22', -1);
  expect(periodFromParams(url.m, url.w, '2026-11-22').month).toBe('2026-11');
  // Today is Wed Dec 2: week › from Nov 23 lands on Nov 30 (this week), and ‹ from Dec 7 too.
  expect(periodFromParams(...(Object.values(nav('week', { m: null, w: '2026-11-23' }, '2026-12-02', 1)) as [string | null, string | null]), '2026-12-02').monday).toBe('2026-11-30');
  expect(periodFromParams(...(Object.values(nav('week', { m: null, w: '2026-12-07' }, '2026-12-02', -1)) as [string | null, string | null]), '2026-12-02').monday).toBe('2026-11-30');
  // Picking Nov 1 in the mini month (today Nov 22) shows November, though its week starts Oct 26.
  const picked = periodParams({ m: '2026-11', w: '2026-10-26' }, '2026-11-22');
  expect(periodFromParams(picked.m, picked.w, '2026-11-22')).toEqual({ month: '2026-11', monday: '2026-10-26' });
  // Today's period is the bare URL; hand-written links with one parameter still work.
  expect(periodParams({ m: '2026-11', w: '2026-11-16' }, '2026-11-22')).toEqual({ m: null, w: null });
  expect(periodFromParams(null, null, '2026-11-22')).toEqual({ month: '2026-11', monday: '2026-11-16' });
  expect(periodFromParams('2027-03', null, '2026-11-22')).toEqual({ month: '2027-03', monday: '2027-03-01' });
  expect(periodFromParams('2026-11', null, '2026-11-22')).toEqual({ month: '2026-11', monday: '2026-11-16' });
  expect(periodFromParams(null, '2027-03-10', '2026-11-22')).toEqual({ month: '2027-03', monday: '2027-03-08' });
  expect(periodFromParams('junk', 'junk', '2026-11-22')).toEqual({ month: '2026-11', monday: '2026-11-16' });
});

test('org calendar: BYDAY reads the weekday on the Los Angeles clock', () => {
  // Wednesday 6 PM PT is Thursday 02:00 UTC; the server returns series times in UTC.
  expect(orgDateOf('2027-03-11T02:00:00Z')).toBe('2027-03-10');
  expect(orgDateOf('2027-03-10T18:00:00-08:00')).toBe('2027-03-10');
  expect(orgDateOf('2027-03-10')).toBe('2027-03-10');
  expect(parseRepeat('RRULE:FREQ=WEEKLY;BYDAY=WE', '2027-03-11T02:00:00Z')).toEqual({ repeat: 'weekly', until: '' });
  expect(parseRepeat('RRULE:FREQ=WEEKLY;BYDAY=TH', '2027-03-11T02:00:00Z').repeat).toBe('custom');
});

test('org calendar: moving a series to another weekday or toggling all day resends its rule', () => {
  // A Google-made "weekly on Wednesday at 6 PM", opened from a later occurrence.
  const google = orgEvent({
    startsAt: '2027-03-25T01:00:00Z', endsAt: '2027-03-25T02:00:00Z', rrule: 'RRULE:FREQ=WEEKLY;WKST=SU;BYDAY=WE',
    seriesStartsAt: '2027-03-11T02:00:00Z', seriesEndsAt: '2027-03-11T03:00:00Z',
  });
  const base = draftOf(google, '1', 'internal');
  expect(base).toMatchObject({ date: '2027-03-10', start: '18:00', end: '19:00', repeat: 'weekly' });
  // A time change keeps the Google rule as it is.
  expect(meetingBody({ ...base, start: '19:00', end: '20:00' }, google, base)).not.toHaveProperty('rrule');
  // Move series start to a Thursday: the rule is rebuilt without the stale BYDAY=WE.
  const moved = meetingBody({ ...base, date: '2027-03-11' }, google, base, true);
  expect(moved).toMatchObject({ moveSeriesStart: true, rrule: 'RRULE:FREQ=WEEKLY' });
  // Same weekday a week later: the rule may stay.
  expect(meetingBody({ ...base, date: '2027-03-17' }, google, base, true)).not.toHaveProperty('rrule');
  // A date change without the explicit action never moves the series.
  expect(meetingBody({ ...base, date: '2027-03-11' }, google, base, false)).not.toHaveProperty('moveSeriesStart');
  // Custom rules are left alone even when the start moves.
  const custom = orgEvent({ rrule: 'RRULE:FREQ=WEEKLY;BYDAY=MO,WE', seriesStartsAt: '2027-03-10T18:00:00-08:00', seriesEndsAt: '2027-03-10T19:00:00-08:00' });
  const cb = draftOf(custom, '1', 'internal');
  expect(meetingBody({ ...cb, date: '2027-03-11' }, custom, cb, true)).not.toHaveProperty('rrule');
  // Switching to all day rewrites UNTIL as a DATE.
  const until = orgEvent({ rrule: 'RRULE:FREQ=WEEKLY;UNTIL=20270602T065959Z', seriesStartsAt: '2027-03-10T18:00:00-08:00', seriesEndsAt: '2027-03-10T19:00:00-08:00' });
  const ub = draftOf(until, '1', 'internal');
  expect(ub.until).toBe('2027-06-01');
  expect(meetingBody({ ...ub, allDay: true, endDate: ub.date }, until, ub)).toMatchObject({ allDay: true, rrule: 'RRULE:FREQ=WEEKLY;UNTIL=20270601' });
});

test('org calendar: an event that repeats by added dates only is edited as a series', () => {
  const added = orgEvent({ startsAt: '2027-04-01T01:00:00Z', endsAt: '2027-04-01T02:00:00Z', seriesStartsAt: '2027-03-11T02:00:00Z', seriesEndsAt: '2027-03-11T03:00:00Z' });
  const base = draftOf(added, '1', 'internal');
  expect(base).toMatchObject({ date: '2027-03-10', start: '18:00', repeat: 'none' });
  expect(repeatText(added.rrule, added.seriesStartsAt)).toBe('Repeats');
  expect(repeatText(null, null)).toBeNull();
  expect(meetingBody({ ...base, date: '2027-03-17' }, added, base, true)).toMatchObject({ moveSeriesStart: true });
  expect(meetingBody({ ...base, mode: 'tentative' }, added, base)).toMatchObject({ rrule: null });
});

test('org calendar: an edit sends calendarKey only when the meeting moves calendars (#188)', () => {
  const ev = orgEvent({});
  const base = draftOf(ev, '1', 'internal');
  expect(meetingBody({ ...base, title: 'Renamed' }, ev, base)).not.toHaveProperty('calendarKey');
  expect(meetingBody({ ...base, calendarKey: 'external' }, ev, base)).toEqual({ calendarKey: 'external' });
  // New meetings invite by default on both calendars.
  expect(draftOf(null, '1', 'internal').sendInvites).toBe(true);
  expect(readToggles(null).mine).toBe(false);
});

test('org calendar: a deadline starts without guests or reminders and emails added guests by default', () => {
  const fresh = draftOf(null, '2027-03-12', 'internal', 'deadline');
  expect(fresh).toMatchObject({ kind: 'deadline', allDay: true, date: '2027-03-12', reminders: [], invitees: [], sendInvites: true });
  expect(check({ ...fresh, title: '' })).toEqual({ title: 'Say what is due.' });
  expect(meetingBody({ ...fresh, title: 'Grant report' }, null, null)).toMatchObject({ kind: 'deadline', startsAt: '2027-03-12', endsAt: '2027-03-13', allDay: true, rrule: null });
  // A meeting's body never names its kind, so the server's default holds.
  expect(meetingBody({ ...draftOf(null, '1', 'internal'), title: 'Sync' }, null, null)).not.toHaveProperty('kind');
  // Editing one moves its single day and keeps the kind out of the patch.
  const due = orgEvent({ kind: 'deadline', sendInvites: false, startsAt: '2027-03-12', endsAt: '2027-03-13', allDay: true });
  const base = draftOf(due, '1', 'internal');
  expect(base.kind).toBe('deadline');
  expect(base.sendInvites).toBe(false);
  expect(meetingBody({ ...base, date: '2027-03-15' }, due, base)).toEqual({ startsAt: '2027-03-15', endsAt: '2027-03-16', allDay: true, tentativeFrom: null, tentativeTo: null });
  // On the grid it is a day item with a flag.
  expect(orgEntry(due, 'blue', 'Internal Meetings')).toMatchObject({ deadline: true, from: '2027-03-12', to: '2027-03-12' });
});

test('org calendar: the remembered view and the overlap cascade', () => {
  // The URL wins, then the person's last choice, then Week.
  expect(pickView(null, null)).toBe('week');
  expect(pickView(null, null, 'agenda')).toBe('agenda'); // phones
  expect(pickView(null, 'month')).toBe('month');
  expect(pickView('agenda', 'month')).toBe('agenda');
  expect(pickView('bogus', 'nonsense')).toBe('week');
  // 6–7, 6:30–8 and 7–8 PM: each later one steps right of the deepest one still running and
  // sits on top; the 7 PM one starts after the first ends, so it steps from the 6:30 one.
  expect(cascade([{ start: 18, len: 2 }, { start: 19, len: 3 }, { start: 20, len: 2 }])).toEqual([
    { depth: 0, z: 1, room: 1 },
    { depth: 1, z: 2, room: 1 },
    { depth: 2, z: 3, room: 2 },
  ]);
  // Order in the input doesn't matter; separate clusters start again at depth 0.
  expect(cascade([{ start: 8, len: 2 }, { start: 0, len: 4 }, { start: 1, len: 1 }])).toEqual([
    { depth: 0, z: 3, room: 2 },
    { depth: 0, z: 1, room: 1 },
    { depth: 1, z: 2, room: 1 },
  ]);
  expect(cascade([])).toEqual([]);
});

test('D-51: record links map to their list page and panel parameter, and back', () => {
  expect(recordAt('/events/ev-1')).toMatchObject({ id: 'ev-1', route: { list: '/events', param: 'id' } });
  expect(recordAt('/requests/a%20b/')).toMatchObject({ id: 'a b', route: { list: '/finance', param: 'id' } });
  expect(recordAt('/buildspace/projects/bs-moss')).toMatchObject({ id: 'bs-moss', route: { param: 'project' } });
  expect(recordAt('/buildspace/bs-person-01')).toMatchObject({ id: 'bs-person-01', route: { param: 'person' } });
  for (const p of ['/events', '/events/', '/events/import', '/requests/new', '/buildspace/projects', '/finance/x', '/events/a/b', '/events/.env', '/events/%E0%A4%A', '/events/%69mport', '/requests/a%2Fb', '/events/%2e%2e']) expect(recordAt(p), p).toBeNull();
  expect(pageOf('/requests/r1')).toBe('/finance');
  expect(pageOf('/events/')).toBe('/events');
  expect(listUrl(new URL('/buildspace/programs/p1?x=1', O)).href).toBe(`${O}/buildspace-launchpad?x=1&tab=programs&program=p1`);
  expect(listUrl(new URL('/finance?tab=reports', O)).href).toBe(`${O}/finance?tab=reports`);
  const programs = routeFor('/buildspace-launchpad', 'program')!;
  expect(recordHref(programs, 'p 1', new URLSearchParams('tab=programs&program=p&view=list'))).toBe('/buildspace/programs/p%201?view=list');
  expect(routeFor('/finance/', 'id')?.prefix).toBe('/requests');
  expect(routeFor('/events', 'new')).toBeUndefined();
});

test('an event form’s date and times: same day, past midnight, or an end date of its own', () => {
  // Loaded and written back unchanged, whatever the end.
  for (const [from, to, long, next] of [
    ['2027-03-12T18:00', '2027-03-12T20:00', false, false],
    ['2027-03-12T21:00', '2027-03-13T01:00', false, true],
    ['2027-12-31T22:00', '2028-01-01T00:30', false, true],
    ['2027-03-12T18:00', '2027-03-13T20:00', true, false],
    ['2027-03-12T18:00', '2027-03-14T12:00', true, false],
    ['2027-03-12T18:00', '2027-03-11T20:00', true, false], // wrong, and shown as it is
    ['2027-03-12T18:00', '', false, false],
    ['', '', false, false],
  ] as const) {
    const w = splitWhen(from, to);
    expect([startsOf(w), endsOf(w), w.long, endsNextDay(w)], `${from} – ${to}`).toEqual([from, to, long, next]);
  }
  // The same time as the start stays on the day: nothing to roll over.
  expect(endsOf({ ...blankWhen, date: '2027-03-12', starts: '18:00', ends: '18:00' })).toBe('2027-03-12T18:00');
  // Nothing to send until there is a day to put the time on.
  expect(startsOf({ ...blankWhen, starts: '18:00' })).toBe('');
  expect(endsOf({ ...blankWhen, ends: '20:00' })).toBe('');
  expect(endsOf({ ...blankWhen, date: '2027-03-12', starts: '18:00', ends: '20:00', long: true })).toBe('');
});

test('M-099: whole dollars round negative magnitudes symmetrically without negative zero', () => {
  expect(dollars(-40)).toBe('$0'); expect(dollars(-150)).toBe('-$2'); expect(dollars(150)).toBe('$2');
});
test('M-126: week slots cover both rows at partial half-hour boundaries and clip', () => {
  const slot = (a: string, b: string) => weekSlot('2026-11-18T' + a + ':00-08:00', '2026-11-18T' + b + ':00-08:00', 9, 21);
  expect(slot('09:45', '10:15')).toEqual({ start: 1, len: 2 }); expect(slot('09:55', '10:05')).toEqual({ start: 1, len: 2 });
  expect(slot('08:45', '09:15')).toEqual({ start: 0, len: 1 }); expect(slot('20:45', '21:15')).toEqual({ start: 23, len: 1 });
  expect(slot('09:00', '10:00')).toEqual({ start: 0, len: 2 });
});
test('M-115: address-book lists preserve display names and quoted commas', () => {
  expect(parseInvites('Ada Lovelace <ada@uw.example>\nA <a@uw.example>; B <b@uw.example>\n"Lovelace, Ada" <other@uw.example>').map((r) => [r.email, r.name, r.state])).toEqual([
    ['ada@uw.example', 'Ada Lovelace', 'valid'], ['a@uw.example', 'A', 'valid'], ['b@uw.example', 'B', 'valid'], ['other@uw.example', 'Lovelace, Ada', 'valid'],
  ]);
});
test('M-120: profile email validation mirrors the Go email vocabulary', () => {
  for (const email of ['ada@uw.example', 'first.last+tag@sub.uni.ac.uk', "o'neil@x.org", 'a_b@x.org']) expect(isEmail(email), email).toBe(true);
  for (const email of ['jo!e@x.com', 'ana@uni.ac.k1', 'é@x.org', '.a@x.org', 'a..b@x.org', "a'@x.org"]) expect(isEmail(email), email).toBe(false);
});
test('M-072: audit links distinguish purchase, design and child records', () => {
  expect(auditHref({ entityType: 'purchase_request', entityId: 'p' })).toBe('/finance?id=p');
  expect(auditHref({ entityType: 'design_request', entityId: 'd' })).toBe('/design?id=d');
  expect(auditHref({ entityType: 'design_request_comment', entityId: 'c' })).toBeNull();
  expect(auditHref({ entityType: 'design_request_file', entityId: 'f' })).toBeNull();
});

/** The icons of the club links (Settings > Club links). */
const iconDir = existsSync('public/link-icons') ? 'public/link-icons' : 'web/public/link-icons';
test('every built-in icon has a file, the black logos a second one, and no file is left over', () => {
  const files = LINK_ICONS.flatMap((n) => [`${n}.svg`, ...(hasDarkIcon(n) ? [`${n}-dark.svg`] : [])]);
  expect(readdirSync(iconDir).filter((f) => f.endsWith('.svg')).sort()).toEqual(files.sort());
  expect(LINK_ICONS.filter(hasDarkIcon)).toEqual(['notion', 'github']);
  expect(LINK_ICONS.filter((n) => !isBrandIcon(n))).toEqual(['link', 'website', 'folder', 'document', 'form', 'calendar', 'event', 'people', 'video']);
  for (const f of files) {
    const svg = readFileSync(`${iconDir}/${f}`, 'utf8');
    expect(svg, f).toMatch(/^<svg [^>]*xmlns="http:\/\/www\.w3\.org\/2000\/svg"[^>]*>[\s\S]+<\/svg>\r?\n$/);
    // Drawings only: nothing that runs, and nothing fetched from elsewhere.
    expect(svg, f).not.toMatch(/<script|<foreignObject|<image|\son\w+=|href="(?!#)|url\((?!#)/i);
  }
});
test('the licence file says where every logo comes from', () => {
  const text = readFileSync(`${iconDir}/LICENSES.txt`, 'utf8');
  for (const n of LINK_ICONS) expect(text, n).toMatch(new RegExp(`(^|[\\s,])${n}([\\s,]|$)`, 'm'));
});
test('the search finds an icon by its name or another word for it', () => {
  expect(findLinkIcons('')).toEqual([...LINK_ICONS]);
  expect(findLinkIcons('google').length).toBe(5);
  expect(findLinkIcons(' SLACK ')).toEqual(['slack']);
  expect(findLinkIcons('luma')).toEqual(['event']);
  expect(findLinkIcons('form')[0]).toBe('form');
  expect(findLinkIcons('zzz')).toEqual([]);
});
test('a file the server would refuse is refused before it is sent', () => {
  const svg = ['image/png', 'image/svg+xml'];
  expect(pictureProblem({ name: 'a.png', type: 'image/png', size: 10 })).toBe('');
  expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 10 })).toContain('PNG, JPG or WebP');
  expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 10 }, svg)).toBe('');
  expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 300 * 1024 }, svg)).toContain('200 KB');
  const png = { name: 'a.png', type: 'image/png', size: 5 << 20 };
  expect(pictureProblem(png, svg)).toBe('');
  expect(pictureProblem({ ...png, size: png.size + 1 }, svg)).toContain('5 MB');
  expect(welcomePictureProblem({ ...png, size: 10 << 20 })).toBe('');
  expect(welcomePictureProblem({ ...png, size: (10 << 20) + 1 })).toContain('10 MB');
  expect(welcomePictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 10 })).toContain('PNG, JPG or WebP');
});
test('org calendar: a timed meeting keeps the day it ends on (04-calendar-006)', () => {
  const fresh = { ...draftOf(null, '2027-03-12', 'internal'), title: 'Late' };
  // An end earlier than the start is on the next day, midnight included.
  const late = { ...fresh, start: '22:00', end: '00:00' };
  expect(check(late)).toEqual({});
  expect(endDay(late)).toBe('2027-03-13');
  expect(meetingBody(late, null, null)).toMatchObject({ startsAt: '2027-03-12T22:00:00-08:00', endsAt: '2027-03-13T00:00:00-08:00' });
  expect(check({ ...fresh, start: '22:00', end: '22:00' })).toEqual({ end: 'The meeting ends before it starts.' });
  // An imported one opens, saves a title alone, and keeps its days when a time or the date changes.
  const party = orgEvent({ startsAt: '2027-03-12T22:00:00-08:00', endsAt: '2027-03-13T01:00:00-08:00' });
  const pb = draftOf(party, '1', 'internal');
  expect(check(pb)).toEqual({});
  expect(meetingBody({ ...pb, title: 'Renamed' }, party, pb)).toEqual({ title: 'Renamed' });
  // Friday 9 AM to Sunday 5 PM.
  const retreat = orgEvent({ startsAt: '2027-03-19T09:00:00-07:00', endsAt: '2027-03-21T17:00:00-07:00' });
  const rb = draftOf(retreat, '1', 'internal');
  expect(endDay(rb)).toBe('2027-03-21');
  expect(meetingBody({ ...rb, start: '10:00' }, retreat, rb)).toMatchObject({ startsAt: '2027-03-19T10:00:00-07:00', endsAt: '2027-03-21T17:00:00-07:00' });
  expect(meetingBody({ ...rb, date: '2027-03-26' }, retreat, rb)).toMatchObject({ startsAt: '2027-03-26T09:00:00-07:00', endsAt: '2027-03-28T17:00:00-07:00' });
  // Exactly a day long, and an end date picked before the start.
  const day = orgEvent({ startsAt: '2027-03-19T09:00:00-07:00', endsAt: '2027-03-20T09:00:00-07:00' });
  expect(endDay(draftOf(day, '1', 'internal'))).toBe('2027-03-20');
  expect(check({ ...rb, endDays: -1 })).toEqual({ end: 'The meeting ends before it starts.' });
  // The hour clocks skip is refused on the day the meeting ends (March 14).
  expect(check({ ...fresh, date: '2027-03-13', start: '22:00', end: '02:30' }).end).toContain("doesn't exist");
});

test('an event that runs past midnight is in both weeks and both months it touches', () => {
  const event = (startsAt: string, endsAt: string) => ({ id: 'e', name: 'Late', startsAt, endsAt });
  const night = event('2026-11-15T23:00:00-08:00', '2026-11-16T01:00:00-08:00'); // Sunday to Monday
  expect(timedIn(night, '2026-11-09', '2026-11-15')).toBe(true);
  expect(timedIn(night, '2026-11-16', '2026-11-22')).toBe(true);
  expect(timedIn(night, '2026-11-17', '2026-11-22')).toBe(false);
  // Ending at midnight, it isn't on Monday.
  const midnight = event('2026-11-15T23:00:00-08:00', '2026-11-16T00:00:00-08:00');
  expect(timedIn(midnight, '2026-11-09', '2026-11-15')).toBe(true);
  expect(timedIn(midnight, '2026-11-16', '2026-11-22')).toBe(false);
  const newMonth = event('2026-11-30T22:00:00-08:00', '2026-12-01T02:00:00-08:00');
  expect(timedIn(newMonth, '2026-11-01', '2026-11-30')).toBe(true);
  expect(timedIn(newMonth, '2026-12-01', '2026-12-31')).toBe(true);
});

test('calendar layout: a timed item is on every day it touches (04-calendar-007)', () => {
  const night: CalEntry = { id: 'n', title: 'Night', startsAt: '2027-03-10T22:00:00-08:00', endsAt: '2027-03-11T02:00:00-08:00' };
  const midnight: CalEntry = { id: 'm', title: 'Until midnight', startsAt: '2027-03-10T22:00:00-08:00', endsAt: '2027-03-11T00:00:00-08:00' };
  const trip: CalEntry = { id: 't', title: 'Trip', startsAt: '2027-03-05T09:00:00-08:00', endsAt: '2027-03-09T17:00:00-08:00' };
  expect(entryDays(night)).toEqual(['2027-03-10', '2027-03-11']);
  expect(entryDays(midnight)).toEqual(['2027-03-10']);
  expect(entryDays(trip)).toEqual(['2027-03-05', '2027-03-06', '2027-03-07', '2027-03-08', '2027-03-09']);
  expect(entryDays({ id: 'z', title: 'No length', startsAt: '2027-03-10T00:00:00-08:00', endsAt: '2027-03-10T00:00:00-08:00' })).toEqual(['2027-03-10']);
  // The week draws each day's own part.
  expect(daySlot(night, '2027-03-10', 0, 24)).toEqual({ start: 44, len: 4 });
  expect(daySlot(night, '2027-03-11', 0, 24)).toEqual({ start: 0, len: 4 });
  expect(daySlot(trip, '2027-03-08', 0, 24)).toEqual({ start: 0, len: 48 });
  expect(daySlot(trip, '2027-03-09', 0, 24)).toEqual({ start: 0, len: 34 });
  expect(daySlot(night, '2027-03-11', 9, 21)).toBeNull();
  // Its time, as the agenda says it.
  expect(dayTime(night, '2027-03-10')).toBe('10 PM – Mar 11, 2 AM');
  expect(dayTime(night, '2027-03-11')).toBe('Until 2 AM');
  expect(dayTime(trip, '2027-03-08')).toBe('All day');
  // The Events page's hours widen to show both parts.
  expect(hourRange([night])).toEqual([0, 24]);
  expect(hourRange([midnight])).toEqual([9, 24]);
});

test('05-finance-005: an event’s budget leaves out denied and cancelled requests and shows what was spent', () => {
  const requests = (['approved', 'fulfilled', 'denied', 'cancelled'] as const).map((status, i) => ({ id: `r${i}`, title: status, status, totalCents: 10_000 }));
  const detail = { event: { id: 'ev-1' }, requests, spentCents: 9_500 } as unknown as EventDetailResponse;
  expect(budgetSummary(detail)).toBe('4 requests, $200.00 estimated');
  const html = render(h(BudgetSection, { detail, leave: () => {} }));
  expect(html).toMatch(/data-budget-total[^>]*><span>Estimated total<\/span><span class="num">\$200\.00</);
  expect(html).toMatch(/data-budget-spent[^>]*><span>Spent<\/span><span class="num">\$95\.00</);
});

test('05-finance-007: a held settlement says why', () => {
  const notice = (attemptedCents: number, reason: string, canSettle: boolean) =>
    render(h(SettlementHoldNotice, { hold: { attemptedCents, approvedCents: 10_000, reason, heldAt: '2026-10-20T18:00:00Z' }, canSettle, maxCents: canSettle ? 12_500 : null }));
  expect(notice(9_000, "This token's creator requested the purchase; held for someone else who can approve purchases to settle", true)).toContain("Settle it below with the actual amount. Reason: This token's creator requested the purchase</p>");
  // Each version's ending, which named approvers where only an owner can settle.
  const over = 'Actual $130.00 exceeds the approved $100.00 plus tolerance (max $125.00)';
  for (const ending of ['; held for review by someone who can approve purchases', '. Held for someone with Approve purchases.', '. Held for an owner to settle.']) {
    expect(notice(13_000, over + ending, true)).toContain(`so an owner settles it. Reason: ${over}</p>`);
    expect(notice(13_000, over + ending, false)).toContain(`Someone else who may record that amount settles it. Reason: ${over}</p>`);
  }
});

test('a page comparison never saves over the run it compares with, nor compares nothing', ({}, info) => {
  const root = info.outputPath('shots');
  mkdirSync(`${root}/looks-before`, { recursive: true });
  symlinkSync(`${root}/looks-before`, `${root}/looks-link`, 'junction');
  const dirs = (SHOTS?: string, AGAINST?: string) => () => looksDirs({ SHOTS, AGAINST }, root);
  for (const shots of ['looks-before', 'LOOKS-before', 'looks-BEFORE', 'looks-link', 'looks-before/', './looks-before', 'looks-x/../looks-before', 'looks-before.', 'after', '1', '', undefined])
    expect(dirs(shots, 'looks-before'), `SHOTS=${shots}`).toThrow(/SHOTS/);
  for (const against of ['before', '../looks-before', 'looks-before/']) expect(dirs('looks-after', against), `AGAINST=${against}`).toThrow(/AGAINST/);
  expect(dirs('looks-')).toThrow(/SHOTS/);
  expect(dirs('looks-after', 'looks-before')()).toEqual({ dir: `${root}/looks-after`, base: `${root}/looks-before` });
  expect(dirs('looks-before')()).toEqual({ dir: `${root}/looks-before`, base: '' });
  for (const other of ['1', 'finance', undefined]) expect(dirs(other)()).toEqual({ dir: '', base: '' });
});

test('a page comparison marks an origin that moved with the size, also where the width is inherited', () => {
  const looks = (parent: string[], child: string[]) => ({ props: ['width', 'height', 'transform-origin'], styles: [parent, child], elements: { main: ['main', 0, -1, -1], 'main > p[1]': ['p', 1, -1, -1] } satisfies Record<string, [string, number, number, number]> });
  const before = looks(['100px', '50px', '50px 25px'], ['100px', '20px', '50px 10px']);
  const found = (after: ReturnType<typeof looks>) => compareLooks(before, after).map((d) => [d.element, d.property, !!d.follows]);
  expect(found(looks(['80px', '50px', '40px 25px'], ['80px', '20px', '40px 10px']))).toEqual([
    ['main  (main)', 'width', false],
    ['main  (main)', 'transform-origin', true],
    ['main > p[1]  (p)', 'transform-origin', true],
  ]);
  expect(found(looks(['100px', '50px', '50px 25px'], ['100px', '20px', '0px 10px']))).toEqual([['main > p[1]  (p)', 'transform-origin', false]]);
});
