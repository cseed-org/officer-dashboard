import { timingSafeEqual, createHash } from 'node:crypto';

type Env = { BACKUPS: D1Database; BACKUP_BEARER_SECRET: string; DISCORD_WEBHOOK_URL?: string };
const CHUNK = 1_900_000;
// The Worker's revision. Raise it with every change to this Worker, its migrations or
// its wrangler.toml settings, together with sinkbundle.Revision in
// server/internal/setup/sinkbundle (a Go test fails until both match the source). The
// backup service alerts when the Worker reports an older revision than it was built
// with. 1 is every Worker deployed before this endpoint existed (GET /version is 404).
const SINK_REVISION = 7;
const REJECT_ALERT_INTERVAL = 5 * 60_000;
// Ordinary pruning advances the hourly, daily and monthly retention windows. In one prune, more is reported.
const NORMAL_PRUNE_COUNT = 3;
// Copies removed for space. A full store of steady size loses as many as it gains, seven daily and one
// weekly copy a week, but unevenly when the sizes differ: at most 12 in seven days, in two simulated
// years of many sizes. And one monthly copy a month, or two when a copy made before an update needs room.
const NORMAL_WEEK = 12, NORMAL_MONTH = 2;
const BYTE_LIMIT = 450_000_000;
// The reserve trigger stops at 100 rows; this leaves room for the next uploads.
const MAX_COPIES = 95;
// Room for recent hourly copies ahead of older daily ones: one upload of the largest size.
const RECENT_COPIES = 4, RECENT_BYTES = 50_000_000;
const HOUR = 3_600_000, DAY = 24 * HOUR;
let nextRejectCheck = 0;
let rejected = 0;

function alertContext(request: Request, now: number) {
 const cf = (request as Request & { cf?: { country?: string; asn?: number } }).cf;
 const country = /^(?:[A-Z]{2}|T1)$/.test(cf?.country ?? '') ? cf?.country : 'unknown';
 const asn = Number.isSafeInteger(cf?.asn) ? cf?.asn : 'unknown';
 return `at ${new Date(now).toISOString()} (country ${country}, ASN ${asn})`;
}

let deliveryFailures = 0;

// The authenticated backup service relays a short lease from the dashboard DB.
// Missing, expired or unreadable settings always preserve alert delivery.
export async function discordEnabled(db: D1Database, id: string, now = Date.now()) {
 try {
  const row = await db.prepare('SELECT messages,expires_at FROM discord_settings WHERE id=1').first<{messages: string; expires_at: number}>();
  return !row || row.expires_at <= now || JSON.parse(row.messages)[id] !== false;
 } catch { return true; }
}

async function discordFor(db: D1Database, id: string, webhook: string, content: string) {
 if (!await discordEnabled(db, id)) return true;
 return discord(webhook, content);
}

async function discord(webhook: string, content: string) {
 let status = 0;
 try {
  const url = new URL(webhook);
  url.searchParams.set('wait', 'true');
  const response = await fetch(url, {
   method: 'POST',
   headers: { 'Content-Type': 'application/json', 'User-Agent': 'dashboard-backup-sink' },
   body: JSON.stringify({ content, allowed_mentions: { parse: [] } }),
   redirect: 'error',
   signal: AbortSignal.timeout(5_000),
  });
  status = response.status;
  if (response.ok) {
   const message = await response.json() as { id?: string };
   if (typeof message?.id === 'string' && message.id) return true;
  } else {
   await response.body?.cancel();
  }
 } catch {
  // Exception text and response bodies can contain credentials.
 }
 console.warn("Discord delivery failed", { status, failures: ++deliveryFailures });
 return false;
}

async function alertRejected(db: D1Database, webhook: string, request: Request, now: number) {
 rejected++;
 if (now < nextRejectCheck) return;
 // Count locally to avoid writing to D1 for every rejection. Only one isolate
 // can claim the alert across all locations, even after a cold start.
 nextRejectCheck = now + REJECT_ALERT_INTERVAL;
 try {
  const claim = await db.prepare(`INSERT INTO rejected_alert(id,next_at) VALUES(1,?)
   ON CONFLICT(id) DO UPDATE SET next_at=excluded.next_at WHERE rejected_alert.next_at<=?`)
   .bind(nextRejectCheck, now).run();
  if (!claim.meta.changes) return;
  const count = rejected;
  if (await discordFor(db, "host.worker.rejected", webhook, `Backup store rejected ${count} ${count === 1 ? 'request' : 'requests'} in this Worker instance (missing or wrong bearer) ${alertContext(request, now)}.`)) rejected -= count;
 } catch {
  console.warn('Rejected alert database claim failed');
 }
}
const json = (data: unknown, status = 200) => Response.json(data, {status, headers:{'Cache-Control':'no-store'}});
const fail = (status: number, message: string): never => { throw Object.assign(new Error(message), {status}); };
const sha = (s: string) => createHash('sha256').update(s).digest();
async function bounded(request: Request, max: number) {
 const reader = request.body?.getReader();
 if (!reader) return new Uint8Array();
 const parts: Uint8Array[] = []; let size=0;
 while (true) {
  const {done,value} = await reader.read(); if (done) break;
  size += value.length;
  if (size > max) { await reader.cancel(); fail(413,'body too large'); }
  parts.push(value);
 }
 const result = new Uint8Array(size); let offset=0;
 for (const part of parts) { result.set(part,offset); offset+=part.length; }
 return result;
}
async function manifest(request: Request) {
 try { const m=JSON.parse(new TextDecoder().decode(await bounded(request,2048))); if (!m || typeof m!=='object' || Array.isArray(m)) fail(400,'invalid JSON object'); return m; }
 catch (e) { if ((e as any).status) throw e; fail(400,'invalid JSON'); }
}
type Copy = { id: string; kind: string; created_at: string; allocation: number };
type Removal = Copy & { early: boolean; monthly: boolean };

/**
 * The committed copies a prune removes, from all of them, newest first. The caller chooses kind and
 * size but never created_at, so a new upload can't take the place of the first copy of an earlier
 * hour, day, week or month: those stay whatever is uploaded after them, and go last when space runs
 * out. `early` marks a removal for space, before its retention ended.
 */
export function removals(copies: Copy[], now: number, hourly: number, expireHourly: boolean, reserve: number): Removal[] {
 const rows = copies.map(c => {
  const at = Date.parse(c.created_at);
  // Weeks start on Monday, as in the backup service.
  const period = c.kind === 'hourly' ? c.created_at.slice(0, 13) : c.kind === 'daily' ? c.created_at.slice(0, 10) : String(Math.floor((at / DAY + 3) / 7));
  return { ...c, age: now - at, period, rank: 0, first: 0, month: false, monthly: false, early: false };
 });
 for (const kind of ['hourly', 'daily', 'd1-weekly']) {
  const own = rows.filter(r => r.kind === kind);
  own.forEach((r, i) => { r.rank = i + 1; });
  // The first copy of each period, numbered from the newest period.
  own.filter((r, i) => own[i + 1]?.period !== r.period).forEach((r, i) => { r.first = i + 1; });
  if (kind === 'daily') own.filter((r, i) => own[i + 1]?.period.slice(0, 7) !== r.period.slice(0, 7)).slice(0, 12).forEach(r => { r.month = true; });
 }
 const newestDaily = rows.find(r => r.kind === 'daily');
 const retained = (r: typeof rows[number]) => {
  if (r.kind === 'daily') return r.rank <= 30 || r.month || (r.first > 0 && r.first <= 30);
  if (r.kind === 'd1-weekly') return r.rank <= 4 || (r.first > 0 && r.first <= 4);
  if (expireHourly && r.age > 48 * HOUR && (r.rank > 1 || (newestDaily && newestDaily.created_at > r.created_at))) return false;
  return r.rank <= hourly || (r.first > 0 && r.age < hourly * HOUR);
 };
 const removed = rows.filter(r => !retained(r));
 if (reserve > 0) {
  // A few hourly copies of the last day. Scheduled backups start on the hour, so one made later in
  // it, by hand or before an update, comes first.
  const extra = (r: typeof rows[number]) => Number(Number(r.created_at.slice(14, 16)) >= 5);
  const recent = new Set<string>();
  let room = RECENT_BYTES;
  for (const r of rows.filter(r => r.kind === 'hourly' && r.rank > 1 && r.age < DAY).sort((a, b) => extra(b) - extra(a))) {
   if (recent.size < RECENT_COPIES && r.allocation <= room) { recent.add(r.id); room -= r.allocation; }
  }
  // The newest of each kind always stays, so the store is never left without one.
  const order = (r: typeof rows[number]) => r.rank === 1 ? 0 : r.kind === 'daily' && r.first > 0 && r.first <= 7 ? 1 : r.month ? 2
   : recent.has(r.id) ? 3 : r.first > 0 ? (r.kind === 'hourly' ? 5 : 4) : 6;
  let used = 0, count = 0;
  for (const r of rows.filter(r => !removed.includes(r)).sort((a, b) => order(a) - order(b))) {
   if (r.rank === 1 || (used + r.allocation <= BYTE_LIMIT - reserve && count < MAX_COPIES)) { used += r.allocation; count++; }
   else {
    r.early = true;
    // In a store too full for monthly copies, the oldest daily one is also the first of its month.
    r.monthly = r.month && r.age > 31 * DAY;
    removed.push(r);
   }
  }
 }
 return removed;
}

/** Reports a prune that removed more than ordinary retention does. */
async function alertPruned(db: D1Database, webhook: string, removed: Removal[], where: string) {
 const history = removed.filter(r => r.early && r.kind !== 'hourly'), monthly = history.filter(r => r.monthly).length;
 let unusual = false;
 if (history.length) {
  // Small prunes add up, in budgets rows of their own that the daily budget never reads:
  // uploads counts the copies, writes the monthly ones among them.
  try {
   await db.prepare(`INSERT INTO budgets(day,uploads,writes) VALUES('pruned-'||date('now'),?,?)
    ON CONFLICT(day) DO UPDATE SET uploads=uploads+excluded.uploads,writes=writes+excluded.writes`).bind(history.length, monthly).run();
   const sum = await db.prepare(`SELECT sum(CASE WHEN day>'pruned-'||date('now','-7 days') THEN uploads END) AS week, sum(writes) AS month
    FROM budgets WHERE day>'pruned-'||date('now','-27 days') AND day<='pruned-'||date('now')`).first<{week: number; month: number}>();
   unusual = !sum || sum.week > NORMAL_WEEK || (monthly > 0 && sum.month > NORMAL_MONTH);
  } catch { unusual = true; }
 }
 if (unusual) {
  // Not a message that settings can turn off: whoever can prune can also send settings.
  await discord(webhook, `Backup store removed more daily, weekly or monthly snapshots before their time than usual, now ${history.length}, ${where}. `
   + "The database has grown, or someone is misusing the backup credentials. This alert can't be turned off.");
 } else if (removed.length > NORMAL_PRUNE_COUNT) {
  await discordFor(db, "host.worker.pruned", webhook, `Backup store pruned ${removed.length} snapshots ${where}.`);
 }
}
async function usage(db: D1Database) {
 const q = await db.prepare(`SELECT COALESCE(sum(allocation),0) AS bytes, count(*) AS snapshots,
 COALESCE((SELECT writes FROM budgets WHERE day=date('now')),0) AS writes,
 COALESCE((SELECT uploads FROM budgets WHERE day=date('now')),0) AS uploads FROM snapshots`).all();
 return {...q.results[0], physical_bytes:q.meta.size_after, write_limit:40000, byte_limit:BYTE_LIMIT};
}
export default {
 async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
  const authorization = request.headers.get('Authorization') || '';
  const webhook = env.DISCORD_WEBHOOK_URL;
  if (!env.BACKUP_BEARER_SECRET || new TextEncoder().encode(env.BACKUP_BEARER_SECRET).length < 32 || !timingSafeEqual(sha(authorization),sha('Bearer '+env.BACKUP_BEARER_SECRET))) {
   if (webhook) ctx.waitUntil(alertRejected(env.BACKUPS, webhook, request, Date.now()));
   return json({error:'unauthorized'},401);
  }
  try {
   const db = env.BACKUPS, path = new URL(request.url).pathname, method=request.method;
   if (method==='PUT' && path==='/discord-settings') {
    const body = await manifest(request);
    if (!body.messages || typeof body.messages !== 'object' || Array.isArray(body.messages) ||
      Object.entries(body.messages).some(([id, enabled]) => !/^host\.[a-z.-]{1,80}$/.test(id) || typeof enabled !== 'boolean')) fail(400, 'invalid Discord settings');
    await db.prepare('INSERT INTO discord_settings(id,messages,expires_at) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET messages=excluded.messages,expires_at=excluded.expires_at')
      .bind(JSON.stringify(body.messages), Date.now() + 150_000).run();
    return json({ok:true});
   }
   if (method==='POST' && path==='/verify-discord') {
    if (!webhook) return json({error:'Discord webhook unconfigured'},503);
    const delivered = await discordFor(db, 'host.test.worker', webhook, 'TEST: Backup Worker alert delivery test.');
    return delivered ? json({ok:true}) : json({error:'Discord delivery failed'},502);
   }
   if (method==='GET' && path==='/version') return json({revision:SINK_REVISION});
   if (method==='GET' && path==='/usage') return json(await usage(db));
   if (method==='GET' && path==='/snapshots') return json((await db.prepare('SELECT id,kind,created_at,sha256,size,chunks FROM snapshots WHERE committed=1 ORDER BY created_at DESC,id DESC LIMIT 100').all()).results);
   if (method==='POST' && path==='/snapshots') {
    const m = await manifest(request);
    if (!/^[a-zA-Z0-9_-]{1,80}$/.test(m.id) || !['hourly','daily','d1-weekly'].includes(m.kind) || !/^[a-f0-9]{64}$/.test(m.sha256)
      || !Number.isInteger(m.size) || m.size<1 || m.size>13*CHUNK || m.chunks!==Math.ceil(m.size/CHUNK)) fail(400,'invalid manifest');
    const allocation=2*(Math.ceil(m.size/4096)*4096 + m.chunks*8192 + 16384);
    // Check current physical usage without treating reusable deleted pages as a new allocation.
    // Logical lifetime reservations still enforce headroom atomically in the insert trigger.
    const u=await usage(db);
    if (Number(u.physical_bytes || 0)>BYTE_LIMIT) fail(409,'physical storage budget exhausted');
    try {
     await db.prepare('INSERT INTO snapshots(id,kind,sha256,size,chunks,allocation,write_cost) VALUES(?,?,?,?,?,?,?)').bind(m.id,m.kind,m.sha256,m.size,m.chunks,allocation,100+20*m.chunks).run();
    } catch { fail(409,'snapshot exists or budget exhausted'); }
    return json({id:m.id,...await usage(db)},201);
   }
   if (method==='POST' && path==='/prune') {
    const m=await manifest(request), hourly=m.hourly===24?24:48;
    const expireHourly=m.hourly_max_age_hours===48;
    const reserve=m.reserve ?? 0;
    if (!Number.isSafeInteger(reserve) || reserve<0 || reserve>50000000) fail(400,'invalid reservation');
    const copies = (await db.prepare('SELECT id,kind,created_at,allocation FROM snapshots WHERE committed=1 ORDER BY created_at DESC,id DESC').all<Copy>()).results;
    const planned = removals(copies, Date.now(), hourly, expireHourly, reserve);
    // The backup service prunes before it uploads, one upload at a time, so a reservation still
    // open now is an interrupted upload. It must not push a stored copy out.
    // All deletion writes were reserved at creation.
    const gone = new Set((await db.prepare('DELETE FROM snapshots WHERE committed=0 OR id IN (SELECT value FROM json_each(?)) RETURNING id')
     .bind(JSON.stringify(planned.map(r => r.id))).all<{id: string}>()).results.map(r => r.id));
    const removed = planned.filter(r => gone.has(r.id));
    if (webhook && (removed.length > NORMAL_PRUNE_COUNT || removed.some(r => r.early && r.kind !== 'hourly'))) ctx.waitUntil(alertPruned(db, webhook, removed, alertContext(request, Date.now())));
    return json(await usage(db));
   }
   const match=path.match(/^\/snapshots\/([a-zA-Z0-9_-]{1,80})(?:\/(commit|promote|chunks\/(\d{1,2})))?$/);
   if (!match) return json({error:'not found'},404);
   const [,id,action,num]=match;
   const s:any=await db.prepare('SELECT * FROM snapshots WHERE id=?').bind(id).first();
   if (!s) fail(404,'snapshot not found');
   if (action==='promote' && method==='POST' && s.committed && s.kind==='hourly') {
    // Only a day without a daily copy needs one: a surplus one would count against the daily limit.
    await db.prepare(`UPDATE snapshots SET kind='daily' WHERE id=? AND kind='hourly' AND NOT EXISTS
     (SELECT 1 FROM snapshots AS d WHERE d.kind='daily' AND d.committed=1 AND substr(d.created_at,1,10)=substr(snapshots.created_at,1,10))`).bind(id).run();
    return json({ok:true});
   }
   if (action?.startsWith('chunks/')) {
    const n=Number(num); if (n>=s.chunks) fail(400,'invalid chunk');
    if (method==='PUT') {
     if (s.committed) fail(409,'snapshot immutable');
     const body=await bounded(request,CHUNK);
     if (body.length!==Math.min(CHUNK,s.size-n*CHUNK)) fail(400,'chunk length mismatch');
     // Immutable chunks: retries must use a new snapshot id, never spend unreserved writes.
     try { await db.prepare('INSERT INTO chunks(snapshot_id,n,blob) VALUES(?,?,?)').bind(id,n,body).run(); }
     catch { fail(409,'chunk exists'); }
     return json({ok:true});
    }
    if (method==='GET' && s.committed) {
     const row:any=await db.prepare('SELECT blob FROM chunks WHERE snapshot_id=? AND n=?').bind(id,n).first();
     const response = new Response(new Uint8Array(row.blob),{headers:{'Content-Type':'application/octet-stream','Cache-Control':'no-store'}});
     if (webhook && n===0) {
      ctx.waitUntil(discordFor(db, "host.worker.read", webhook, `Backup snapshot read: ${id} (${s.kind}, created_at ${s.created_at}) ${alertContext(request, Date.now())}.`));
     }
     return response;
    }
   }
   if (action==='commit' && method==='POST') {
    if (s.committed) return json({id,sha256:s.sha256});
    // Bound memory to one chunk and queries to <= 17. Hash actual stored ciphertext.
    const hash=createHash('sha256'); let size=0;
    for (let n=0;n<s.chunks;n++) {
     const row:any=await db.prepare('SELECT blob FROM chunks WHERE snapshot_id=? AND n=?').bind(id,n).first();
     if (!row) fail(409,'missing chunk');
     const bytes=new Uint8Array(row.blob); hash.update(bytes); size+=bytes.length;
    }
    if (size!==s.size || hash.digest('hex')!==s.sha256) fail(422,'sha256 mismatch');
    await db.prepare('UPDATE snapshots SET committed=1 WHERE id=? AND committed=0').bind(id).run();
    return json({id,sha256:s.sha256});
   }
   return json({error:'not found'},404);
  } catch (e) { return json({error:(e as any).status ? (e as Error).message : 'sink unavailable'},(e as any).status || 503); }
 }
};
