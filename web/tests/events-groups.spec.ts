import { expect, test } from '@playwright/test';
import type { EventsListItem } from '../src/lib/contracts';
import { byMonth, firstDay, groupEvents, groupOf, notReady } from '../src/ui/views/events/groups';
import { nextChange } from '../src/ui/views/events/useEventGroups';

const team = { id: 'team-events', name: 'Events' };
const item = (id: string, over: Partial<EventsListItem> = {}): EventsListItem => ({
  id, lumaId: null, name: id, startsAt: '2026-11-12T18:00:00-08:00', endsAt: '2026-11-12T20:00:00-08:00', tentativeFrom: null, tentativeTo: null, location: 'Hall', host: null, hostSubteam: team,
  status: 'published', capacity: null, lumaUrl: null, coverUrl: null, designNeed: 'unknown', hostTeams: [team], hostOfficers: [], guestData: 'none',
  metrics: { registered: 0, checkedIn: 0, reflections: 0, matchedReflections: 0, unmatchedReflections: 0, checkInRate: null, reflectionRate: null }, ...over,
});
const range = (id: string, from: string, to: string | null, over: Partial<EventsListItem> = {}) => item(id, { startsAt: '', endsAt: null, tentativeFrom: from, tentativeTo: to, ...over });
const at = (iso: string) => Date.parse(iso);
/** The group of one event, with what it lacks. */
const where = (e: EventsListItem, now: number) => {
  const groups = groupEvents([e], now);
  expect(groups.upcoming.length + groups.wrapUp.length + groups.completed.length + groups.cancelled.length).toBe(1);
  return [groupOf(e, now), groups.wrapUp[0]?.missing].filter(Boolean).join(': ');
};
const LATER = at('2026-12-01T12:00:00-08:00');

test('an event is over at its end, not at its start', () => {
  const e = item('social');
  expect(where(e, at('2026-11-12T17:59:00-08:00'))).toBe('upcoming');
  expect(where(e, at('2026-11-12T19:00:00-08:00'))).toBe('upcoming');
  expect(where(e, at('2026-11-12T20:00:00-08:00'))).toBe('upcoming');
  expect(where(e, at('2026-11-12T20:00:01-08:00'))).toBe('wrapUp: guests');
  // Without an end it is over once it starts, as its status says.
  expect(where(item('open end', { endsAt: null }), at('2026-11-12T18:01:00-08:00'))).toBe('wrapUp: guests');
});

test('a tentative event is over after its last day', () => {
  const e = range('mixer', '2026-11-10', '2026-11-12');
  expect(where(e, at('2026-11-12T23:59:00-08:00'))).toBe('upcoming');
  expect(where(e, at('2026-11-13T00:00:00-08:00'))).toBe('wrapUp: date');
  expect(where(range('one day', '2026-11-12', null), at('2026-11-13T00:00:00-08:00'))).toBe('wrapUp: date');
});

for (const [name, e, group] of [
  ['cancelled, ahead', item('a', { status: 'cancelled', startsAt: '2027-05-01T18:00:00-07:00', endsAt: null }), 'cancelled'],
  ['cancelled, with guests', item('a', { status: 'cancelled', guestData: 'final' }), 'cancelled'],
  ['a draft ahead', item('a', { status: 'draft', startsAt: '2027-05-01T18:00:00-07:00', endsAt: null }), 'upcoming'],
  ['a draft that passed', item('a', { status: 'draft' }), 'wrapUp: publishing'],
  ['a draft that passed, whatever its guests', item('a', { status: 'draft', guestData: 'final' }), 'wrapUp: publishing'],
  ['a tentative draft that passed', range('a', '2026-11-10', '2026-11-12', { status: 'draft' }), 'wrapUp: publishing'],
  ['tentative, with a complete list', range('a', '2026-11-10', '2026-11-12', { guestData: 'final' }), 'completed'],
  ['tentative, No Luma', range('a', '2026-11-10', '2026-11-12', { guestData: 'notNeeded' }), 'completed'],
  ['tentative, with an early list', range('a', '2026-11-10', '2026-11-12', { guestData: 'early' }), 'wrapUp: date'],
  ['no list, only a link', item('a', { lumaUrl: 'https://lu.ma/a', lumaId: 'evt-a' }), 'wrapUp: guests'],
  ['a list from before the event', item('a', { guestData: 'early', metrics: { ...item('x').metrics, registered: 40 } }), 'wrapUp: checkIns'],
  ['everyone declined', item('a', { guestData: 'final' }), 'completed'],
  ['No Luma', item('a', { guestData: 'notNeeded' }), 'completed'],
  ['completed by hand, without a list', item('a', { status: 'completed', startsAt: '2027-05-01T18:00:00-07:00', endsAt: null }), 'wrapUp: guests'],
  ['no date at all', item('a', { startsAt: '', endsAt: null }), 'upcoming'],
] as const) {
  test(`grouping: ${name}`, () => expect(where(e, LATER)).toBe(group));
}

test('what is ahead comes soonest first, the rest newest first, by instant', () => {
  const groups = groupEvents([
    item('no date', { startsAt: '', endsAt: null }), item('dec', { startsAt: '2026-12-20T18:00:00-08:00', endsAt: null }), range('early dec', '2026-12-05', '2026-12-24'),
    item('10 in New York', { startsAt: '2026-12-10T10:00:00-05:00', endsAt: null }), item('9 in Seattle', { startsAt: '2026-12-10T09:00:00-08:00', endsAt: null }),
    item('old', { startsAt: '2025-01-10T18:00:00-08:00', endsAt: null, guestData: 'final' }), item('recent', { guestData: 'final' }),
  ], LATER);
  expect(groups.upcoming.map((e) => e.id)).toEqual(['early dec', '10 in New York', '9 in Seattle', 'dec', 'no date']);
  expect(groups.completed.map((e) => e.id)).toEqual(['recent', 'old']);
});

test('months follow the days, past the end of the year', () => {
  // 11:30 PM on New Year's Eve here is already January in UTC.
  const events = [item('eve', { startsAt: '2027-01-01T07:30:00Z' }), item('jan', { startsAt: '2027-01-14T18:00:00-08:00' }), item('none', { startsAt: '' })];
  expect(byMonth(events, firstDay).map((m) => [m.month, m.rows.length])).toEqual([['2026-12', 1], ['2027-01', 1], ['', 1]]);
});

test('what an upcoming event still needs, in words', () => {
  expect(notReady(item('ready'))).toBeNull();
  expect(notReady(item('a', { hostTeams: [] }))).toBe('Needs a host team');
  expect(notReady(item('a', { status: 'draft' }))).toBe('Still a draft');
  expect(notReady(range('a', '2026-12-01', '2026-12-12', { location: null }))).toBe('Needs a date and a place');
  expect(notReady(range('a', '2026-12-01', '2026-12-12', { status: 'draft', location: null, hostTeams: [] }))).toBe('Still a draft · Needs a host team, a date and a place');
});

test('the groups change when the next event ends or the day does, and not with nothing ahead', () => {
  const next = (items: EventsListItem[], now: number) => nextChange(groupEvents(items, now), now);
  const now = at('2026-11-12T19:00:00-08:00');
  const tomorrow = item('tomorrow', { startsAt: '2026-11-13T18:00:00-08:00', endsAt: null });
  expect(next([tomorrow, item('running')], now)).toBe(at('2026-11-12T20:00:00-08:00'));
  expect(next([tomorrow], now)).toBe(at('2026-11-13T00:00:00-08:00'));
  expect(next([range('mixer', '2026-11-12', null)], now)).toBe(at('2026-11-13T00:00:00-08:00'));
  // At its very end an event is not over yet.
  expect(next([item('ending')], at('2026-11-12T20:00:00-08:00'))).toBe(at('2026-11-12T20:00:00-08:00'));
  expect(next([item('over'), item('off', { status: 'cancelled' })], LATER)).toBeNull();
});
