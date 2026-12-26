/**
 * Fills a seeded development database (`dashboard seed -reset`) with made-up records, for the front-end
 * benchmarks in this folder. The same size and day always give the same rows.
 *
 *   node web/tests/perf/seed.mjs <database file> <low|high|growth> [YYYY-MM-DD]
 *
 * Members and events are the club's estimate, not production counts: low 2,000 and 200, high 10,000 and 500,
 * growth 20,000 and 2,000. The rest is assumed: 12 guests per event, 50 to 200 officer accounts, 1.5 purchase
 * requests per event, and 8 to 30 meetings a week for a year. Dates count from the given day (the real one by
 * default), because the pages split events into past and upcoming by the clock.
 */
import { DatabaseSync } from 'node:sqlite';

const SIZES = {
  low: { members: 2000, events: 200, officers: 50, requests: 300, meetingsPerWeek: 8 },
  high: { members: 10_000, events: 500, officers: 100, requests: 750, meetingsPerWeek: 12 },
  growth: { members: 20_000, events: 2000, officers: 200, requests: 3000, meetingsPerWeek: 30 },
};
const [file, sizeName, day = new Date().toISOString().slice(0, 10)] = process.argv.slice(2);
const size = SIZES[sizeName];
if (!file || !size) throw new Error('usage: seed.mjs <database file> <low|high|growth> [YYYY-MM-DD]');

/** A small fixed-seed generator (mulberry32), like the server's sample data. */
let state = 20261226;
const random = () => {
  state = (state + 0x6d2b79f5) | 0;
  let t = Math.imul(state ^ (state >>> 15), 1 | state);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const pick = (list) => list[Math.floor(random() * list.length)];
const DAY = 86_400_000;
const base = Date.parse(`${day}T20:00:00Z`);
const iso = (ms) => new Date(ms).toISOString();
const date = (ms) => iso(ms).slice(0, 10);

const FIRST = ['Alex', 'Bailey', 'Casey', 'Devon', 'Emery', 'Finley', 'Gray', 'Harper', 'Indy', 'Jules', 'Kai', 'Logan', 'Morgan', 'Noor', 'Oakley', 'Parker', 'Quinn', 'Riley', 'Sage', 'Taylor'];
const LAST = ['Kim', 'Nguyen', 'Patel', 'Garcia', 'Smith', 'Okafor', 'Muller', 'Tanaka', 'Silva', 'Cohen', 'Haddad', 'Ivanov'];
const KIND = ['Workshop', 'Speaker night', 'Social', 'Demo day', 'Study session', 'Kickoff', 'Office hours', 'Panel'];
const PLACE = ['Sample Hall 101', 'Sample Hall 220', 'Example Library', 'Demo Center', 'Test Commons'];
const TEAMS = ['team-operations', 'team-events', 'team-build', 'team-design', 'team-coordination'];
const TITLES = ['Lead', 'Coordinator', 'Officer', 'Advisor'];

const db = new DatabaseSync(file);
db.exec('PRAGMA foreign_keys=ON; BEGIN');
const insert = (table, row) => {
  const cols = Object.keys(row);
  insert.cache ??= new Map();
  const sql = `INSERT INTO ${table}(${cols.join(',')}) VALUES(${cols.map(() => '?').join(',')})`;
  if (!insert.cache.has(sql)) insert.cache.set(sql, db.prepare(sql));
  insert.cache.get(sql).run(...Object.values(row));
};
const name = () => `${pick(FIRST)} ${pick(LAST)}`;

const onboarding = db.prepare("SELECT onboarding_version v FROM users WHERE id='user-director'").get().v;
for (let i = 0; i < size.officers; i++) {
  const id = `perf-user-${i}`;
  const title = pick(TITLES);
  insert('users', { id, discord_id: String(910000000000000000n + BigInt(i)), name: `${name()} ${i}`, role: 'officer', title, email: `officer${i}@desk.example`, school_email: `officer${i}@school.example`, active: i % 5 ? 1 : 0, created_at: base, updated_at: base, onboarding_version: onboarding });
  insert('officer_profiles', { user_id: id, phone: '+12065550100', birthday: '01-15', title, start_term: `${pick(['Fall', 'Winter', 'Spring'])} ${2020 + (i % 7)}` });
  insert('officer_subteams', { user_id: id, subteam_id: pick(TEAMS) });
}

const campuses = ['Seattle', 'Bothell', 'Tacoma'];
for (let i = 0; i < size.members; i++) {
  const [first, last] = [pick(FIRST), `${pick(LAST)}${i}`];
  const row = { person_id: `perf-m-${i}`, first_name: first, last_name: last, uw_email: `m${i}@uw.example`, major: 'Informatics', grad_year: String(2026 + (i % 5)), campus: pick(campuses), join_date: date(base - (i % 2190) * DAY), has_been_officer: 0 };
  insert('members_mirror', { ...row, record_json: JSON.stringify(row) });
}

// Nine in ten are over, spread over the last six years; the rest are ahead, over the next seven months.
for (let i = 0; i < size.events; i++) {
  const id = `perf-event-${i}`;
  const ahead = i % 10 === 0;
  const step = (2190 / size.events) * DAY;
  const at = ahead ? base + (i / 10 + 1) * step : base - (i + 1) * step;
  insert('events', { id, name: `${pick(KIND)} ${i}`, starts_at: iso(at), ends_at: iso(at + 2 * 3_600_000), starts_at_ms: at, location: pick(PLACE), host_user_id: `perf-user-${1 + (i % 4)}`, status: 'published', capacity: 60, created_at: base, updated_at: base });
  insert('event_host_teams', { event_id: id, subteam_id: pick(TEAMS) });
  if (!ahead) {
    // A few past events still wait for their guest list ("To wrap up").
    for (let g = 0; i % 40 !== 1 && g < 12; g++) insert('event_guests', { id: `${id}-${g}`, event_id: id, email: `g${g}-${i}@guest.example`, approval_status: 'approved', checked_in_at: g % 10 < 7 ? at : null, created_at: at });
  }
}

const account = db.prepare("SELECT expense_account_id a, fund_id f FROM purchase_requests LIMIT 1").get();
const STATUSES = ['submitted', 'approved', 'fulfilling', 'fulfilled', 'reimbursed', 'closed', 'denied'];
for (let i = 0; i < size.requests; i++) {
  const cost = 500 + Math.floor(random() * 20_000);
  const at = base - i * 3_600_000 * 6;
  insert('purchase_requests', { id: `perf-req-${i}`, number: `P-${String(i).padStart(5, '0')}`, requester_id: `perf-user-${i % size.officers}`, type: i % 3 ? 'club_purchase' : 'reimbursement', title: `${pick(['Snacks', 'Posters', 'Stickers', 'Room deposit', 'Cables'])} ${i}`, vendor: pick(['Example Mart', 'Sample Print', 'Demo Supply']), quantity: 1, unit_cost_cents: cost, tax_ship_cents: 0, total_cents: cost, expense_account_id: account.a, fund_id: account.f, justification: 'Made-up request', needed_by: date(base + (i % 60) * DAY), status: STATUSES[i % STATUSES.length], submitted_at: at, created_at: at, updated_at: at });
}

// A year of single meetings around today, on weekdays.
for (let week = -26; week < 26; week++) {
  for (let i = 0; i < size.meetingsPerWeek; i++) {
    const at = base + (week * 7 + (i % 5)) * DAY + ((i * 3) % 10) * 1_800_000;
    insert('org_cal_events', { id: `perf-meeting-${week + 26}-${i}`, calendar_key: i % 4 ? 'internal' : 'external', title: `${pick(['Sync', 'Planning', 'Review', '1:1'])} ${i}`, location: pick(PLACE), starts_at: iso(at), ends_at: iso(at + 3_600_000), created_by: 'user-director', created_at: base, updated_at: base });
  }
}
db.exec('COMMIT; PRAGMA wal_checkpoint(TRUNCATE)');
const n = (table) => db.prepare(`SELECT count(*) n FROM ${table}`).get().n;
console.log(JSON.stringify({ size: sizeName, day, members: n('members_mirror'), events: n('events'), users: n('users'), requests: n('purchase_requests'), meetings: n('org_cal_events') }));
db.close();
