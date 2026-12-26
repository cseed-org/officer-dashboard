// The history that the upload credentials alone can't take away: every request here goes through the real
// handler with a valid bearer. Rows that need a past date are put in the database directly.
import { afterAll, afterEach, beforeAll, beforeEach, expect, test, vi } from 'vitest';
import { Miniflare } from 'miniflare';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import worker from '../src/index';

const bearer = 'test-secret-at-least-32-bytes-long';
const HOUR = 3_600_000, DAY = 24 * HOUR;
let mf: Miniflare;
let db: D1Database;
let sent: string[] = [];
let pending: Promise<unknown>[] = [];

beforeAll(async () => {
 mf = new Miniflare({ modules: true, script: 'export default {}', d1Databases: ['BACKUPS'] });
 db = await mf.getD1Database('BACKUPS');
 for (const migration of ['0001.sql', '0002.sql', '0003.sql']) {
  await db.exec(readFileSync('migrations/' + migration, 'utf8').replace(/--[^\n]*/g, '').replace(/\s+/g, ' '));
 }
});
afterAll(async () => { await mf?.dispose(); });
beforeEach(async () => {
 for (const table of ['snapshots', 'budgets', 'discord_settings']) await db.prepare('DELETE FROM ' + table).run();
 sent = [];
 pending = [];
 vi.stubGlobal('fetch', async (_url: unknown, init: RequestInit) => {
  sent.push(JSON.parse(String(init.body)).content);
  return Response.json({ id: '123' });
 });
});
afterEach(() => { vi.unstubAllGlobals(); });

async function call(path: string, method = 'GET', body?: unknown) {
 const response = await worker.fetch(new Request('https://sink.invalid' + path, {
  method, headers: { Authorization: 'Bearer ' + bearer }, body: body === undefined ? undefined : body instanceof Uint8Array ? body as BodyInit : JSON.stringify(body),
 }), { BACKUPS: db, BACKUP_BEARER_SECRET: bearer, DISCORD_WEBHOOK_URL: 'https://discord.invalid/api/webhooks/test/private' }, {
  waitUntil: (promise: Promise<unknown>) => pending.push(promise),
 } as ExecutionContext);
 await Promise.all(pending.splice(0));
 return response;
}
const allocation = (size: number) => 2 * (Math.ceil(size / 4096) * 4096 + Math.ceil(size / 1_900_000) * 8192 + 16384);
/** A committed snapshot of that age, in milliseconds. */
const seed = (id: string, kind: string, age: number, size = 1_000_000) => db.prepare(
 'INSERT INTO snapshots(id,kind,size,chunks,sha256,allocation,write_cost,committed,created_at) VALUES(?,?,?,?,?,?,1,1,?)')
 .bind(id, kind, size, Math.ceil(size / 1_900_000), '0'.repeat(64), allocation(size), new Date(Date.now() - age).toISOString());
/** The budget of a day is not what these tests are about. */
const newDay = () => db.prepare("DELETE FROM budgets WHERE day=date('now')").run();
const ids = async () => (await db.prepare('SELECT id FROM snapshots WHERE committed=1 ORDER BY created_at DESC').all<{ id: string }>()).results.map(r => r.id);

const tiny = new Uint8Array([1, 2, 3]);
async function upload(id: string, kind: string, body = tiny) {
 const manifest = { id, kind, size: body.length, chunks: 1, sha256: createHash('sha256').update(body).digest('hex') };
 expect((await call('/snapshots', 'POST', manifest)).status).toBe(201);
 expect((await call(`/snapshots/${id}/chunks/0`, 'PUT', body)).status).toBe(200);
 expect((await call(`/snapshots/${id}/commit`, 'POST')).status).toBe(200);
}
const reservation = (id: string, size = 24_700_000) => call('/snapshots', 'POST',
 { id, kind: 'hourly', size, chunks: Math.ceil(size / 1_900_000), sha256: '0'.repeat(64) });
const muteAll = () => call('/discord-settings', 'PUT', { messages: { 'host.worker.pruned': false, 'host.worker.read': false, 'host.worker.rejected': false } });

/** Thirty days, twelve months and four weeks of an install that backs up daily. */
async function seedYear(size: number) {
 const days = Array.from({ length: 30 }, (_, n) => seed('day-' + n, 'daily', n * DAY + HOUR, size));
 const months: string[] = [], now = new Date();
 for (let n = 2; n < 12; n++) {
  const first = Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - n, 1, 3);
  months.push('month-' + n);
  days.push(seed('month-' + n, 'daily', Date.now() - first, size));
 }
 for (let n = 0; n < 4; n++) days.push(seed('week-' + n, 'd1-weekly', n * 7 * DAY + 2 * HOUR, size));
 await db.batch(days);
 return months;
}

test('empty reservations do not push stored copies out', async () => {
 await seedYear(1_000_000);
 const before = await ids();
 for (let n = 0; n < 7; n++) expect((await reservation('empty-' + n)).status).toBe(201);
 expect((await call('/prune', 'POST', { hourly: 48, reserve: 50_000_000 })).status).toBe(200);
 expect(await ids()).toEqual(before);
});

test('many small new copies of every kind do not use up the count limits', async () => {
 await seedYear(1_000_000);
 await db.batch(Array.from({ length: 24 }, (_, n) => seed('hour-' + n, 'hourly', n * HOUR + 1000)));
 const before = await ids();
 for (const [kind, count] of [['hourly', 50], ['daily', 32], ['d1-weekly', 6]] as const) {
  await upload(`${kind}-uploaded`, kind);
  for (let n = 0; n < count; n += 4) {
   await db.batch(Array.from({ length: 4 }, (_, i) => seed(`${kind}-${n + i}`, kind, 0, 3)));
   expect((await call('/prune', 'POST', { hourly: 24, reserve: 50_000_000 })).status).toBe(200);
  }
 }
 const after = await ids();
 // The last hour of the 24 can pass its age limit while this runs.
 expect(before.filter(id => id !== 'hour-23' && !after.includes(id))).toEqual([]);
});

test('promoting every hourly copy does not turn them into surplus daily ones', async () => {
 await db.batch([...Array.from({ length: 30 }, (_, n) => seed('day-' + n, 'daily', n * DAY + 60_000)),
  ...Array.from({ length: 48 }, (_, n) => seed('hour-' + n, 'hourly', n * HOUR + 1000))]);
 for (let n = 0; n < 48; n++) await call(`/snapshots/hour-${n}/promote`, 'POST');
 await call('/prune', 'POST', { hourly: 48, reserve: 50_000_000 });
 expect((await ids()).filter(id => id.startsWith('hour-')).length).toBeGreaterThanOrEqual(47);
 expect((await ids()).filter(id => id.startsWith('day-'))).toHaveLength(30);
});

test('large new copies cost at most the oldest part of a big history, and the alert ignores the mute', async () => {
 const months = await seedYear(5_000_000);
 expect((await muteAll()).status).toBe(200);
 for (let n = 0; n < 24; n++) {
  await newDay();
  await call('/prune', 'POST', { hourly: 24, reserve: 50_000_000 });
  await seed('large-' + n, ['hourly', 'daily', 'd1-weekly'][n % 3], 0, 24_700_000).run();
 }
 await call('/prune', 'POST', { hourly: 24, reserve: 50_000_000 });
 const after = await ids();
 for (let n = 0; n < 6; n++) expect(after).toContain('day-' + n);
 expect(after).toEqual(expect.arrayContaining(months));
 expect(sent.length).toBeGreaterThan(0);
 expect(sent[0]).toContain('before their time');
});

test('removals spread over several small prunes are still reported', async () => {
 await seedYear(5_000_000);
 await muteAll();
 for (let reserve = 5_000_000; reserve <= 50_000_000; reserve += 5_000_000) {
  await call('/prune', 'POST', { hourly: 48, reserve });
 }
 expect((await ids()).length).toBeLessThan(44);
 expect(sent.length).toBeGreaterThan(0);
});

test('the switch still turns off the alert about ordinary retention', async () => {
 const expire = async () => {
  await db.batch([seed('today', 'daily', HOUR), ...Array.from({ length: 6 }, (_, n) => seed('old-' + n, 'hourly', (50 + n) * HOUR))]);
  expect((await call('/prune', 'POST', { hourly: 48, hourly_max_age_hours: 48, reserve: 1 })).status).toBe(200);
  expect(await ids()).toEqual(['today']);
  await db.prepare('DELETE FROM snapshots').run();
 };
 await muteAll();
 await expire();
 expect(sent).toEqual([]);
 await db.prepare('DELETE FROM discord_settings').run();
 await expire();
 expect(sent).toEqual([expect.stringContaining('6 snapshots')]);
});

test('a full store takes a backup every day, and gives up hourly and older daily copies before monthly ones', async () => {
 const size = 10_000_000, months: string[] = [];
 const now = new Date();
 for (let n = 2; n < 12; n++) {
  months.push('month-' + n);
  await seed('month-' + n, 'daily', Date.now() - Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - n, 1, 3), size).run();
 }
 for (let n = 9; n >= 0; n--) await seed('day-' + n, 'daily', n * DAY + HOUR, size).run();
 await seed('before-update', 'hourly', 2 * HOUR, size).run();
 expect((await call('/prune', 'POST', { hourly: 48, hourly_max_age_hours: 48, reserve: allocation(size) })).status).toBe(200);
 const after = await ids();
 expect(after).toEqual(expect.arrayContaining([...months, 'before-update', 'day-0', 'day-6']));
 expect((await reservation('next', size)).status).toBe(201);
});

test.each([1_000_000, 10_000_000, 24_700_000])('an upload of %i bytes that stopped half way does not block the next one', async size => {
 const full = Math.min(100, Math.floor(450_000_000 / allocation(size)));
 await db.batch(Array.from({ length: full }, (_, n) => seed('fill-' + n, 'hourly', n * HOUR, size)));
 expect((await reservation('refused', size)).status).toBe(409);
 const usual = { hourly: 48, reserve: allocation(size) };
 expect((await call('/prune', 'POST', usual)).status).toBe(200);
 expect((await reservation('interrupted', size)).status).toBe(201);
 expect((await call('/prune', 'POST', usual)).status).toBe(200);
 expect((await reservation('again', size)).status).toBe(201);
 expect(await ids()).not.toContain('interrupted');
});

test('the number of stored copies never blocks the next backup', async () => {
 await seedYear(1000);
 await db.batch(Array.from({ length: 56 }, (_, n) => seed('hour-' + n, 'hourly', n * HOUR / 2, 1000)));
 expect(await ids()).toHaveLength(100);
 expect((await call('/prune', 'POST', { hourly: 48, reserve: allocation(1000) })).status).toBe(200);
 expect((await reservation('next', 1000)).status).toBe(201);
});

// Every release from 1.0.0 sends these requests, and reads these fields of the answers.
test.each([['daily', { hourly: 48, hourly_max_age_hours: 48 }], ['hourly', { hourly: 48 }]])('a backup service of any release works on the %s schedule', async (kind, prune) => {
 expect((await call('/prune', 'POST', { ...prune, reserve: allocation(3) })).status).toBe(200);
 const usage = await (await call('/usage')).json();
 expect(usage).toEqual(expect.objectContaining({ bytes: 0, writes: 0, uploads: 0, byte_limit: 450_000_000, write_limit: 40_000 }));
 await upload('first', kind);
 const [first] = await (await call('/snapshots')).json() as { id: string; kind: string }[];
 expect(first).toEqual(expect.objectContaining({ id: 'first', kind, size: 3, chunks: 1, created_at: expect.any(String), sha256: expect.any(String) }));
 expect(new Uint8Array(await (await call('/snapshots/first/chunks/0')).arrayBuffer())).toEqual(tiny);
 if (kind === 'hourly') {
  expect((await call('/snapshots/first/promote', 'POST')).status).toBe(200);
  expect(await (await call('/snapshots')).json()).toEqual([expect.objectContaining({ id: 'first', kind: 'daily' })]);
 }
});
