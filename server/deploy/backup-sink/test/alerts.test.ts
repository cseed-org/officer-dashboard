import { afterAll, afterEach, beforeAll, expect, test, vi } from 'vitest';
import { Miniflare } from 'miniflare';
import { readFileSync } from 'node:fs';
import worker, { discordEnabled } from '../src/index';

const bearer = 'test-secret-at-least-32-bytes-long';
const hook = 'https://discord.invalid/api/webhooks/test/private';
let mf: Miniflare;
let db: D1Database;

beforeAll(async () => {
 mf = new Miniflare({ modules: true, script: 'export default {}', d1Databases: ['BACKUPS'] });
 db = await mf.getD1Database('BACKUPS');
 for (const migration of ['0001.sql', '0002.sql', '0003.sql']) {
  await db.exec(readFileSync('migrations/' + migration, 'utf8').replace(/--[^\n]*/g, '').replace(/\s+/g, ' '));
 }
});
afterAll(async () => { await mf?.dispose(); });
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

function harness(webhook = hook, handler = worker) {
 const sent: string[] = [];
 const pending: Promise<unknown>[] = [];
 const send = vi.fn(async (_url, init) => {
  sent.push(JSON.parse(init.body).content);
  return Response.json({ id: "123" });
 });
 vi.stubGlobal('fetch', send);
 function request(path: string, options?: RequestInit, authenticated = true) {
  const headers = new Headers(options?.headers);
  if (authenticated) headers.set('Authorization', 'Bearer ' + bearer);
  const req = Object.assign(new Request('https://sink.invalid' + path, { ...options, headers }), {
   cf: { country: 'US', asn: 64500 },
  });
  return handler.fetch(req, { BACKUPS: db, BACKUP_BEARER_SECRET: bearer, DISCORD_WEBHOOK_URL: webhook }, {
   waitUntil: (promise: Promise<unknown>) => pending.push(promise),
  } as ExecutionContext);
 }
 return { request, sent, send, pending, flush: () => Promise.all(pending.splice(0)) };
}

async function seed(id: string, kind = 'hourly', chunks = 1) {
 await db.prepare('INSERT INTO snapshots(id,kind,size,chunks,sha256,allocation,write_cost,committed,created_at) VALUES(?,?,?,?,?,?,?,1,?)')
  .bind(id, kind, 3, chunks, '0'.repeat(64), 100, 100, '2026-11-25T12:00:00Z').run();
}

test('alerts on the first ciphertext chunk and stays silent on later chunks and metadata reads', async () => {
 const h = harness();
 await seed('download', 'daily', 2);
 for (const n of [0, 1]) {
  await db.prepare('INSERT INTO chunks(snapshot_id,n,blob) VALUES(?,?,?)').bind('download', n, new Uint8Array([1, 2, 3])).run();
 }
 for (const path of ['/version', '/usage', '/snapshots', '/snapshots/download/chunks/1']) {
  expect((await h.request(path)).status).toBe(200);
 }
 expect(h.pending).toHaveLength(0);
 let release!: (response: Response) => void;
 h.send.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
 const res = await h.request('/snapshots/download/chunks/0?secret=private');
 expect(new Uint8Array(await res.arrayBuffer())).toEqual(new Uint8Array([1, 2, 3]));
 expect(h.pending).toHaveLength(1);
 await vi.waitFor(() => expect(release).toBeTypeOf("function"));
 release(Response.json({ id: "123" }));
 await h.flush();
 const init = h.send.mock.calls[0][1];
 expect(init.redirect).toBe('error');
 expect(JSON.parse(init.body).allowed_mentions).toEqual({ parse: [] });
 expect(JSON.parse(init.body).content).toMatch(/download.*daily.*2026-11-25T12:00:00Z/s);
 expect(init.body).toMatch(/US.*64500/s);
 expect(init.body).not.toMatch(/private|Authorization|test-secret/);
});

test('stays silent while writing and promoting a backup', async () => {
 const h = harness();
 const manifest = { id: 'upload', kind: 'hourly', size: 3, chunks: 1, sha256: 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad' };
 expect((await h.request('/snapshots', { method: 'POST', body: JSON.stringify(manifest) })).status).toBe(201);
 expect((await h.request('/snapshots/upload/chunks/0', { method: 'PUT', body: 'abc' })).status).toBe(200);
 expect((await h.request('/snapshots/upload/commit', { method: 'POST' })).status).toBe(200);
 expect((await h.request('/snapshots/upload/promote', { method: 'POST' })).status).toBe(200);
 expect(h.pending).toHaveLength(0);
});

test('throttles missing and wrong bearers and reports the suppressed count on the next alert', async () => {
 const now = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-25T12:00:00Z'));
 const h = harness();
 expect((await h.request('/snapshots', undefined, false)).status).toBe(401);
 await h.flush();
 expect(h.sent).toHaveLength(1);
 expect((await h.request('/verify-discord', {method:'POST'}, false)).status).toBe(401);
 await h.flush();
 expect(h.send).toHaveBeenCalledTimes(1); // only the rejection alert sent before the probe
 for (let i = 0; i < 2; i++) {
  expect((await h.request('/usage', { headers: { Authorization: 'Bearer do-not-echo' } }, false)).status).toBe(401);
 }
 await h.flush();
 expect(h.sent).toHaveLength(1);
 now.mockReturnValue(now() + 300_000);
 expect((await h.request('/usage', undefined, false)).status).toBe(401);
 await h.flush();
 expect(h.sent).toHaveLength(2);
 expect(h.sent[1]).toContain('rejected 4 requests');
 expect(h.sent.join('')).not.toContain('do-not-echo');
});

test('alerts only when more than three snapshots are pruned, counting snapshots rather than chunks', async () => {
 const h = harness();
 const prune = () => h.request('/prune', { method: 'POST', body: JSON.stringify({ hourly: 24, reserve: 1 }) });
 for (let n = 0; n < 27; n++) await seed('prune-' + n);
 expect((await prune()).status).toBe(200);
 expect(h.pending).toHaveLength(0);
 for (let n = 0; n < 4; n++) await seed('prune-extra-' + n);
 expect((await prune()).status).toBe(200);
 await h.flush();
 expect(h.sent).toEqual([expect.stringContaining('4 snapshots')]);
});

test('missing or failing webhook leaves the backup response intact', async () => {
 await seed('hook-failure', 'daily');
 await db.prepare('INSERT INTO chunks(snapshot_id,n,blob) VALUES(?,?,?)').bind('hook-failure', 0, new Uint8Array([1, 2, 3])).run();
 const disabled = harness('');
 expect((await disabled.request('/snapshots/hook-failure/chunks/0')).status).toBe(200);
 expect((await disabled.request('/usage', undefined, false)).status).toBe(401);
 expect(disabled.pending).toHaveLength(0);
 const h = harness();
 h.send.mockRejectedValueOnce(new Error('private'));
 expect((await h.request('/snapshots/hook-failure/chunks/0')).status).toBe(200);
 await expect(h.flush()).resolves.toEqual([false]);
});

test('a second isolate shares the persisted rejection cooldown', async () => {
 const now = Date.parse('2026-11-25T13:00:00Z');
 vi.spyOn(Date, 'now').mockReturnValue(now);
 const primary = harness();
 expect((await primary.request('/snapshots', undefined, false)).status).toBe(401);
 await primary.flush();
 expect(primary.sent).toHaveLength(1);
 vi.resetModules();
 const other = harness(hook, (await import('../src/index')).default);
 expect((await other.request('/snapshots', undefined, false)).status).toBe(401);
 await other.flush();
 expect(other.sent).toHaveLength(0);
});

test('delivery probe requires a Discord message receipt and logs only safe failure details', async () => {
 const h = harness();
 const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
 const probe = () => h.request('/verify-discord', {method:'POST'});
 expect((await probe()).status).toBe(200);
 const [url, init] = h.send.mock.calls[0];
 expect(url.searchParams.get('wait')).toBe('true');
 expect(init.headers['User-Agent']).toBe('dashboard-backup-sink');
 for (const response of [new Response('private token', {status:429}), new Response(null, {status:204})]) {
  h.send.mockResolvedValueOnce(response);
  expect((await probe()).status).toBe(502);
  expect(warn).toHaveBeenLastCalledWith('Discord delivery failed', {status:response.status, failures:expect.any(Number)});
 }
 const [first, second] = warn.mock.calls;
 expect(second[1].failures).toBe(first[1].failures + 1);
});

test('a failed D1 claim leaves the 401 intact and omits the exception', async () => {
 vi.resetModules();
 const fresh = (await import('../src/index')).default;
 const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
 let pending;
 const response = await fresh.fetch(new Request('https://sink.invalid'), {
  BACKUPS: {prepare() { throw Error('private'); }} as unknown as D1Database,
  BACKUP_BEARER_SECRET: bearer, DISCORD_WEBHOOK_URL: hook,
 }, {waitUntil(promise) { pending = promise; }} as ExecutionContext);
 expect(response.status).toBe(401);
 await pending;
 expect(warn.mock.calls).toEqual([['Rejected alert database claim failed']]);
});


test('Worker settings are authenticated, expire, and mute each Worker message independently', async () => {
 const h = harness();
 const ids = ['host.worker.read', 'host.worker.pruned', 'host.worker.rejected', 'host.test.worker'];
 const messages = Object.fromEntries(ids.map(id => [id, false]));
 const options = {method:'PUT', body:JSON.stringify({messages})};
 expect((await h.request('/discord-settings', options, false)).status).toBe(401);
 await h.flush();
 const sentBefore = h.sent.length;
 expect((await h.request('/discord-settings', options)).status).toBe(200);
 try {
  for (const id of ids) expect(await discordEnabled(db, id)).toBe(false);
  expect(await discordEnabled(db, 'host.backup.failed')).toBe(true);
  expect((await h.request('/verify-discord', {method:'POST'})).status).toBe(200);
  expect(h.sent).toHaveLength(sentBefore);
  await db.prepare('UPDATE discord_settings SET expires_at=0').run();
  for (const id of ids) expect(await discordEnabled(db, id)).toBe(true);
  expect((await h.request('/verify-discord', {method:'POST'})).status).toBe(200);
  expect(h.sent).toHaveLength(sentBefore + 1);
 } finally { await db.prepare('DELETE FROM discord_settings').run(); }
});

test('Worker settings failure preserves sending', async () => {
 const broken = {prepare() { throw new Error('unavailable'); }} as unknown as D1Database;
 expect(await discordEnabled(broken, 'host.worker.rejected')).toBe(true);
 const h = harness();
 for (const messages of [null, [], {'host.worker.read': 'false'}, {'request.submitted': false}]) {
  expect((await h.request('/discord-settings', {method:'PUT', body:JSON.stringify({messages})})).status).toBe(400);
 }
});
