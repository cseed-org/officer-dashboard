// Long stretches of time through the real handler: node:sqlite with the Worker's own schema and a clock
// that the test moves. Contents are left out: a copy is reserved and then marked as stored.
import { afterEach, expect, test, vi } from 'vitest';
import { DatabaseSync } from 'node:sqlite';
import { readFileSync } from 'node:fs';
import worker, { removals } from '../src/index';

const HOUR = 3_600_000, DAY = 24 * HOUR, START = Date.parse('2026-01-05T00:00:00Z'); // a Monday
const bearer = 'test-secret-at-least-32-bytes-long';
const allocation = (size: number) => 2 * (Math.ceil(size / 4096) * 4096 + Math.ceil(size / 1_900_000) * 8192 + 16384);
type Row = { id: string; kind: string; created_at: string; allocation: number };
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function store() {
 let now = START, next = 0;
 const iso = () => new Date(now).toISOString();
 const db = new DatabaseSync(':memory:');
 db.exec("CREATE TABLE clock(t TEXT); INSERT INTO clock VALUES('')");
 for (const m of ['0001', '0002', '0003']) db.exec(readFileSync(`migrations/${m}.sql`, 'utf8').replaceAll("date('now')", 'date((SELECT t FROM clock))'));
 const prepare = (sql: string, args: (string | number)[] = []) => {
  const all = async () => ({ results: db.prepare(sql.replaceAll("'now'", `'${iso()}'`)).all(...args), meta: { size_after: 0 } });
  return { bind: (...a: (string | number)[]) => prepare(sql, a), all, run: all, first: async () => (await all()).results[0] ?? null };
 };
 const alerts: { at: number; text: string }[] = [], pending: Promise<unknown>[] = [];
 vi.spyOn(Date, 'now').mockImplementation(() => now);
 vi.stubGlobal('fetch', async (_url: unknown, init: RequestInit) => {
  alerts.push({ at: now, text: JSON.parse(String(init.body)).content });
  return Response.json({ id: '1' });
 });
 async function call(path: string, method: string, body: unknown) {
  db.prepare('UPDATE clock SET t=?').run(iso());
  const response = await worker.fetch(new Request('https://sink.invalid' + path, { method, headers: { Authorization: 'Bearer ' + bearer }, body: JSON.stringify(body) }),
   { BACKUPS: { prepare } as unknown as D1Database, BACKUP_BEARER_SECRET: bearer, DISCORD_WEBHOOK_URL: 'https://discord.invalid/x' },
   { waitUntil: (p: Promise<unknown>) => pending.push(p) } as ExecutionContext);
  await Promise.all(pending.splice(0));
  return response.status;
 }
 const rows = () => db.prepare('SELECT id,kind,created_at,allocation FROM snapshots ORDER BY created_at DESC,id DESC').all() as unknown as Row[];
 async function put(kind: string, size: number, id = 'copy-' + String(next++).padStart(6, '0')) {
  const status = await call('/snapshots', 'POST', { id, kind, size, chunks: Math.ceil(size / 1_900_000), sha256: '0'.repeat(64) });
  if (status === 201) db.prepare('UPDATE snapshots SET committed=1,created_at=? WHERE id=?').run(iso(), id);
  return { status, id };
 }
 /** What the backup service does; every backup must find room. */
 async function backup(schedule: string, kind: string, size: number) {
  const reserve = allocation(size), prune = { hourly: 48, reserve, ...(schedule === 'daily' && { hourly_max_age_hours: 48 }) };
  await call('/prune', 'POST', prune);
  if (schedule !== 'daily' && (rows().reduce((sum, r) => sum + r.allocation, reserve) > 350_000_000 || reserve * 94 > 450_000_000)) await call('/prune', 'POST', { ...prune, hourly: 24 });
  const { status, id } = await put(kind, size);
  expect(status).toBe(201);
  return id;
 }
 /** Backups on that schedule from day `from` to day `to`, with a weekly export, and what `each` does at an hour. */
 async function run(schedule: 'daily' | '6h' | 'hourly', size: number, exported: number, from: number, to: number, each?: (hour: number) => Promise<void>) {
  const step = { daily: 24, '6h': 6, hourly: 1 }[schedule];
  for (let h = from * 24 + (schedule === 'daily' ? 3 : 0); h < to * 24; h += step) {
   now = START + h * HOUR;
   const id = await backup(schedule, schedule === 'daily' ? 'daily' : 'hourly', size);
   if (schedule !== 'daily' && h % 24 === 0) await call(`/snapshots/${id}/promote`, 'POST', {});
   if (exported && h % (7 * 24) < step) { now += 60_000; await backup(schedule, 'd1-weekly', exported); }
   await each?.(h);
  }
 }
 const always = () => alerts.filter(a => a.text.includes("can't be turned off"));
 return { call, rows, put, backup, run, alerts, always, at: (t: number) => { now = t; } };
}

test.each([
 ['daily', 5, 5], ['daily', 6, 24], ['daily', 8, 20], ['daily', 15, 0], ['daily', 24.7, 0], ['6h', 3, 20], ['6h', 5, 24], ['6h', 24.7, 24.7],
] as const)('a year on the %s schedule with steady %d MB snapshots and a %d MB export refuses nothing and raises no false alarm', async (schedule, size, exported) => {
 const s = store();
 await s.run(schedule, size * 1e6, exported * 1e6, 0, 400);
 expect(s.always()).toEqual([]);
}, 30_000);

test.each([[5, 24]])('a year on the hourly schedule with steady %d MB snapshots and a %d MB export refuses nothing and raises no false alarm', async (size, exported) => {
 const s = store();
 await s.run('hourly', size * 1e6, exported * 1e6, 0, 400);
 expect(s.always()).toEqual([]);
}, 60_000);

/** Days until the alert and the original copies then left, while each day's prunes remove at most `limit` copies early. */
async function misuse(size: number, limit: number) {
 const s = store();
 await s.run('daily', size, size, 0, 200);
 const original = new Set(s.rows().map(r => r.id));
 for (let day = 200; day < 214; day++) {
  let quota = limit;
  for (let i = 0; i < (limit < 100 ? 2 : 12); i++) {
   s.at(START + day * DAY + (i + 1) * 60_000);
   await s.call('/discord-settings', 'PUT', { messages: { 'host.worker.pruned': false } });
   for (let reserve = 50_000_000; reserve > 0; reserve -= 5_000_000) {
    const early = removals(s.rows(), Date.now(), 48, true, reserve).filter(r => r.early && r.kind !== 'hourly').length;
    if (early > quota) continue;
    quota -= early;
    await s.call('/prune', 'POST', { hourly: 48, reserve });
    break;
   }
   const left = 450_000_000 - s.rows().reduce((sum, r) => sum + r.allocation, 0);
   await s.put(['daily', 'd1-weekly', 'hourly'][i % 3], Math.max(1000, Math.min(24_700_000, Math.floor(left / 2) - 200_000)));
  }
  s.at(START + day * DAY + 3 * HOUR);
  await s.backup('daily', 'daily', size);
  if (s.always().length) return { days: day - 199, left: s.rows().filter(r => original.has(r.id)).length, of: original.size };
 }
 return { days: Infinity, left: 0, of: original.size };
}
test.each([[2, 3], [2, 2], [5, 3], [5, 2], [10, 3], [10, 2]])('a slow removal is reported in time: %d MB snapshots, at most %d copies a day', async (size, limit) => {
 const { days, left, of } = await misuse(size * 1e6, limit);
 expect(days).toBeLessThanOrEqual(8);
 expect(left).toBeGreaterThan(of / 2);
});
test.each([2, 5, 10])('a fast removal is reported within a day, two at most: %d MB snapshots', async size => {
 expect((await misuse(size * 1e6, 100)).days).toBeLessThanOrEqual(size < 5 ? 2 : 1);
});

test.each([['hourly', 14.4], ['6h', 14.4]] as const)('in a full store on the %s schedule, the copy made before an update stays a day', async (schedule, hour) => {
 const s = store();
 await s.run(schedule, 5e6, 5e6, 0, 60);
 let id = '';
 const updated = START + (60 * 24 + hour) * HOUR;
 await s.run(schedule, 5e6, 5e6, 60, 62, async h => {
  const next = START + (h + (schedule === 'hourly' ? 1 : 6)) * HOUR;
  if (!id && next > updated) { s.at(updated); id = await s.backup(schedule, 'hourly', 5e6); }
  if (id && START + h * HOUR < updated + 24 * HOUR) expect(s.rows().map(r => r.id)).toContain(id);
 });
 expect(id).not.toBe('');
});

test('large uploads as recent hourly copies push out neither monthly copies nor the newest seven days', async () => {
 const s = store();
 await s.run('6h', 5e6, 5e6, 0, 200);
 s.at(START + 200 * DAY - HOUR / 2);
 const guaranteed = s.rows().filter(r => r.kind === 'daily');
 const months = guaranteed.filter((r, i) => guaranteed[i + 1]?.created_at.slice(0, 7) !== r.created_at.slice(0, 7));
 const keep = [...guaranteed.slice(0, 7), ...months].map(r => r.id);
 expect(months.length).toBeGreaterThan(5);
 for (let n = 0; n < 12; n++) {
  s.at(START + 200 * DAY - HOUR / 2 + n * 60_000);
  await s.call('/prune', 'POST', { hourly: 24, reserve: 50_000_000 });
  await s.put('hourly', 24_700_000);
 }
 await s.call('/prune', 'POST', { hourly: 24, reserve: 50_000_000 });
 expect(s.rows().map(r => r.id)).toEqual(expect.arrayContaining(keep));
});

test('large snapshots on the daily schedule with a copy before an update every 60 days raise no false alarm', async () => {
 const s = store();
 await s.run('daily', 15e6, 0, 0, 760, async h => {
  if (Math.floor(h / 24) % 60 !== 59) return;
  s.at(START + h * HOUR + 11.4 * HOUR);
  await s.backup('daily', 'hourly', 15e6);
 });
 expect(s.always()).toEqual([]);
});

test('a third monthly copy removed for space within four weeks is reported, however few copies go', async () => {
 const s = store(), today = Date.parse('2026-12-05T03:00:00Z'), size = 20_200_000;
 for (let n = 0; n < 11; n++) { s.at(Date.UTC(2026, n, 1, 3)); await s.put('daily', size, 'month-' + n); }
 const left = () => s.rows().filter(r => r.id.startsWith('month-')).length;
 // Ten days apart: a full store with updates loses two in that time.
 for (const [i, kind] of (['daily', 'd1-weekly', 'hourly'] as const).entries()) {
  s.at(today + i * 10 * DAY);
  await s.put(kind, i ? size : 1000);
  await s.call('/prune', 'POST', { hourly: 48, reserve: 40_000_000 });
  expect(left()).toBe(10 - i);
  expect(s.always()).toHaveLength(i < 2 ? 0 : 1);
 }
});

const copy = (id: string, kind: string, at: string, size = 1_000_000): Row => ({ id, kind, created_at: at, allocation: allocation(size) });
test('the newest seven days outlast monthly copies in a store of the largest snapshots', () => {
 const days = Array.from({ length: 7 }, (_, n) => copy('day-' + n, 'daily', new Date(Date.parse('2026-06-28T03:00:00Z') - n * DAY).toISOString(), 24_700_000));
 const months = Array.from({ length: 6 }, (_, n) => copy('month-' + n, 'daily', new Date(Date.UTC(2026, 4 - n, 1, 3)).toISOString(), 24_700_000));
 const removed = removals([...days, ...months], Date.parse('2026-06-29T03:00:00Z'), 48, true, allocation(24_700_000)).map(r => r.id);
 expect(removed.filter(id => id.startsWith('day-'))).toEqual([]);
 expect(removed.length).toBe(5);
});
test('a week starts on Monday, as in the backup service', () => {
 // Many later exports in one week leave its first one; Sunday belongs to the week before.
 const flood = Array.from({ length: 6 }, (_, n) => copy('late-' + n, 'd1-weekly', `2026-06-24T0${9 - n}:00:00.000Z`));
 const kept = [...flood, copy('monday', 'd1-weekly', '2026-06-22T00:00:01.000Z'), copy('sunday-late', 'd1-weekly', '2026-06-21T23:59:00.000Z'), copy('earlier-monday', 'd1-weekly', '2026-06-15T00:00:01.000Z')];
 expect(removals(kept, Date.parse('2026-06-25T00:00:00Z'), 48, true, 0).map(r => r.id)).toEqual(['late-4', 'late-5', 'sunday-late']);
});
test('recent hourly copies take the room of one large upload from older daily ones, not more', () => {
 const now = Date.parse('2026-06-29T12:00:00Z');
 const days = Array.from({ length: 30 }, (_, n) => copy('day-' + n, 'daily', new Date(now - n * DAY - 9 * HOUR).toISOString(), 5_000_000));
 const large = Array.from({ length: 5 }, (_, n) => copy('large-' + n, 'hourly', new Date(now - (n + 1) * 60_000).toISOString(), 24_700_000));
 expect(removals([...large, ...days], now, 48, true, allocation(5_000_000)).map(r => r.id).sort()).toEqual(['large-2', 'large-3', 'large-4']);
});
