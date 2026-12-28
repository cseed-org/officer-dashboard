import type { Page } from '@playwright/test';
import type { PersonEvent, PersonProfile } from '../src/lib/contracts';

/** Made-up people for the Members page and the profile: the API's answers, without a database. */
export const person = (id: string, first: string, more: object = {}) => ({
  person_id: id, first_name: first, last_name: 'Seed', preferred_name: null, uw_email: `${first.toLowerCase()}@uw.example`, cs_email: null, personal_email: null,
  major: 'Computer Science', grad_year: '2027', campus: 'Seattle', pronouns: null, demographics: null, join_date: '2026-04-20',
  agreed_to_membership_agreement: 1, has_been_cseed_officer: 0, ...more,
});

/** GET /api/people/duplicates when no two records look like one person. */
export const noDuplicates = { items: [], total: 0, limit: 10, offset: 0, crowded: [] };

const event = (id: string, name: string, day: string, term: string, more: Partial<PersonEvent> = {}): PersonEvent => ({
  id, name, startsAt: `${day}T18:00:00-08:00`, location: 'Maple Commons', term, cancelled: false, upcoming: false, rsvp: true, attended: true, hosted: false, noShow: false, beforeJoining: false, ...more,
});

export const maya = (more: Partial<PersonProfile> = {}): PersonProfile => ({
  id: 'm-maya', kind: 'member', name: 'Maya Seed', member: person('m-maya', 'Maya', { preferred_name: 'May', pronouns: 'she/they', personal_email: 'maya@mail.example' }) as PersonProfile['member'],
  joinedTerm: 'Spring 2026', firstSeenAt: null, removal: null, past: null, potentialAlum: null, accounts: [], officers: [], offOfficers: [], merging: false, merge: null,
  figures: { rsvp: 5, attended: 3, hosted: 1, rate: { attended: 3, of: 4 } },
  emails: [
    { email: 'maya@uw.example', source: 'uw', confirmedBy: null, confirmedAt: null },
    { email: 'maya@mail.example', source: 'personal', confirmedBy: null, confirmedAt: null },
    { email: 'maya.s@home.example', source: 'confirmed', confirmedBy: 'Priya Shah', confirmedAt: '2026-11-20T20:00:00.000Z' },
  ],
  discord: [{ id: '100000000000000061', username: 'maya.codes' }],
  events: [
    event('ev-6', 'Winter Social', '2027-01-15', 'Winter 2027', { upcoming: true, attended: false }),
    event('ev-5', 'Hack Night', '2026-11-13', 'Fall 2026'),
    event('ev-4', 'Founder Fireside', '2026-10-23', 'Fall 2026', { hosted: true, location: 'Cedar Hall 300' }),
    event('ev-3', 'Intro to Web Apps: your first page, from an empty file to a live site', '2026-10-16', 'Fall 2026', { attended: false, noShow: true, location: 'Cedar Hall 120' }),
    event('ev-2', 'Study Jam', '2026-05-08', 'Spring 2026', { cancelled: true, attended: false, location: null }),
    event('ev-1', 'Pitch Practice', '2026-04-02', 'Spring 2026', { beforeJoining: true }),
  ],
  merges: [
    { id: 'mg-1', email: 'maya.s@home.example', name: 'May S.', by: 'Priya Shah', at: '2026-11-20T20:00:00.000Z', answer: true, events: 2, blocked: null },
    { id: 'mg-2', email: 'maya@mail.example', name: null, by: null, at: '2026-04-20T20:00:00.000Z', answer: false, events: 1, blocked: 'This email is on their member record, so it would be matched to them again. Take it off the record first.' },
  ],
  ...more,
});

/** The directory: `items`, whatever is asked for, and each one's record. */
export async function directory(page: Page, items: Pick<ReturnType<typeof person>, 'person_id' | 'first_name' | 'last_name'>[], more: object = {}) {
  const queries: URLSearchParams[] = [];
  await page.route('**/api/people/reviews', (route) => route.fulfill({ json: { matches: [], holds: [] } }));
  await page.route('**/api/people/duplicates?*', (route) => route.fulfill({ json: noDuplicates }));
  await page.route(/\/api\/members(\/|\?|$)/, (route) => {
    const url = new URL(route.request().url());
    const id = url.pathname.split('/')[3];
    if (id) {
      const member = items.find((m) => m.person_id === id);
      return member ? route.fulfill({ json: { member, removal: null, potentialAlum: null, accounts: [] } }) : route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Not found' } } });
    }
    queries.push(url.searchParams);
    const found = items.filter((m) => !url.searchParams.get('q') || `${m.first_name} ${m.last_name}`.toLowerCase().includes(url.searchParams.get('q')!.toLowerCase()));
    return route.fulfill({
      json: {
        officers: [], officerRows: [], items: found, total: found.length, offset: 0, limit: 25, connected: true, lastSync: Date.now(), syncError: '',
        facets: { campus: ['Bothell', 'Seattle'], grad_year: ['2026', '2027'] }, removals: [], potentialAlums: [], pastRemovals: [], unfinishedRemovals: 0, stuckMerges: [], ...more,
      },
    });
  });
  return queries;
}

/** Answers for profiles, by id. Change an entry to change what the next read says. */
export async function profiles(page: Page, people: Record<string, PersonProfile>) {
  await page.route(/\/api\/people\/(?!reviews|merges|duplicates)[^/]+$/, (route) => {
    const p = people[decodeURIComponent(new URL(route.request().url()).pathname.split('/').pop()!)];
    return p
      ? route.fulfill({ json: p })
      : route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'A person who was deleted has no profile, and a removed member has none once their name is erased.' } } });
  });
}
