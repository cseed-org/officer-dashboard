import assert from 'node:assert/strict';
import test from 'node:test';
import { build } from 'esbuild';

const { outputFiles } = await build({
  entryPoints: ['src/core/contracts.ts'], bundle: true, format: 'esm', platform: 'node', write: false,
});
const { ENDPOINTS } = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].contents).toString('base64')}`);
const id = 'b'.repeat(71);

test('pending reviews accept long directory IDs and keep local review IDs short', () => {
  const match = {
    id: 'review', email: 'guest@example.org', guestName: 'Pax Example', events: 1,
    member: { id, name: 'Pax Example', email: 'pax@example.org', joinDate: '2026-01-01' },
  };
  const schema = ENDPOINTS.peopleReviews.response;
  schema.parse({ matches: [match], holds: [] });
  assert.equal(schema.safeParse({ matches: [{ ...match, id }], holds: [] }).success, false);
});

const scope = {
  months: 1, from: '2026-10-01', to: '2026-10-31', currentTerm: 'fall-2026',
  minPeople: 10, officersLeftOut: null, events: 0, checkedIn: 0, firstCheckInOn: null,
  pendingMatches: 0, erasedCheckIns: 0, undatedCheckIns: 0,
};

test('attendance accepts long directory IDs for lapsed members', () => {
  ENDPOINTS.analyticsAttendance.response.parse({
    scope,
    active: { members: 0, attendees: 0 }, terms: [], frequency: [],
    lapsed: { total: 1, people: [{
      kind: 'member', id, name: 'Pax Example', visits: 4, visitsThen: 0,
      lastVisit: '2026-05-01', joinedOn: '2026-01-01', mayBeMember: false, potentialAlum: null,
    }] },
  });
});

test('analytics events accept long directory IDs for member hosts', () => {
  const event = {
    id: 'event', name: 'Workshop', startsAt: '2026-10-10T12:00:00Z',
    registered: 0, attended: 0, showUp: null, firstTimers: 0, members: null, reflected: null,
    hosts: [{ name: 'Pax Example', kind: 'member', id }],
  };
  const response = {
    scope: { ...scope, events: 1 }, events: [event], showUpLine: 0,
    showUp: { events: 0, attended: 0, registered: 0, rate: null },
  };
  const schema = ENDPOINTS.analyticsEvents.response;
  schema.parse(response);
  event.hosts[0].kind = 'attendee';
  assert.equal(schema.safeParse(response).success, false);
});
