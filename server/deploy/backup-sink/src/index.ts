import { timingSafeEqual, createHash } from 'node:crypto';

type Env = { BACKUPS: D1Database; BACKUP_BEARER_SECRET: string; DISCORD_WEBHOOK_URL?: string };
const CHUNK = 1_900_000;
// The Worker's revision. Raise it with every change to this Worker, its migrations or
// its wrangler.toml settings, together with sinkbundle.Revision in
// server/internal/setup/sinkbundle (a Go test fails until both match the source). The
// backup service alerts when the Worker reports an older revision than it was built
// with. 1 is every Worker deployed before this endpoint existed (GET /version is 404).
const SINK_REVISION = 6;
const REJECT_ALERT_INTERVAL = 5 * 60_000;
// Ordinary pruning advances the hourly, daily and monthly retention windows.
const NORMAL_PRUNE_COUNT = 3;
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
async function usage(db: D1Database) {
 const q = await db.prepare(`SELECT COALESCE(sum(allocation),0) AS bytes, count(*) AS snapshots,
 COALESCE((SELECT writes FROM budgets WHERE day=date('now')),0) AS writes,
 COALESCE((SELECT uploads FROM budgets WHERE day=date('now')),0) AS uploads FROM snapshots`).all();
 return {...q.results[0], physical_bytes:q.meta.size_after, write_limit:40000, byte_limit:450000000};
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
    if (Number(u.physical_bytes || 0)>450000000) fail(409,'physical storage budget exhausted');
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
    // Bounded count/expiry cleanup; all deletion writes were reserved at creation.
    const countDeleted = webhook ? ' RETURNING 1 AS deleted' : '';
    const expired = await db.prepare(`WITH ranked AS (
      SELECT id,kind,created_at,row_number() OVER(PARTITION BY kind ORDER BY created_at DESC,id DESC) AS rn,
       row_number() OVER(PARTITION BY kind,substr(created_at,1,7) ORDER BY created_at,id) AS month_first,
       dense_rank() OVER(PARTITION BY kind ORDER BY substr(created_at,1,7) DESC) AS month_rank
      FROM snapshots WHERE committed=1
    ) DELETE FROM snapshots WHERE (committed=0 AND created_at < strftime('%Y-%m-%dT%H:%M:%fZ','now','-2 hours'))
     OR id IN (SELECT id FROM ranked WHERE
       (kind='hourly' AND (rn>? OR (? AND created_at < strftime('%Y-%m-%dT%H:%M:%fZ','now','-48 hours')
         AND (rn>1 OR EXISTS(SELECT 1 FROM ranked AS daily WHERE daily.kind='daily' AND daily.created_at>ranked.created_at)))))
       OR (kind='daily' AND rn>30 AND (month_first>1 OR month_rank>12))
       OR (kind='d1-weekly' AND rn>4))${countDeleted}`).bind(hourly, expireHourly ? 1 : 0).run();
    // Preserve the newest copy of each kind; evict older committed copies by
    // reservation as well as count so a growing database can keep backing up.
    let deleted = expired.results.length;
    try {
     if (reserve>0) {
      const evicted = await db.prepare(`WITH ranked AS (
      SELECT id,allocation,created_at,row_number() OVER(PARTITION BY kind ORDER BY created_at DESC,id DESC) AS rn
      FROM snapshots WHERE committed=1
    ), fitted AS (
      SELECT id,rn,sum(allocation) OVER(ORDER BY CASE WHEN rn=1 THEN 0 ELSE 1 END,created_at DESC,id DESC) AS used
      FROM ranked
    ) DELETE FROM snapshots WHERE id IN (SELECT id FROM fitted WHERE rn>1 AND used >
      450000000 - ? - COALESCE((SELECT sum(allocation) FROM snapshots WHERE committed=0),0))${countDeleted}`).bind(reserve).run();
      deleted += evicted.results.length;
     }
    } finally {
     if (webhook && deleted > NORMAL_PRUNE_COUNT) {
      ctx.waitUntil(discordFor(db, "host.worker.pruned", webhook, `Backup store pruned ${deleted} snapshots ${alertContext(request, Date.now())}.`));
     }
    }
    return json(await usage(db));
   }
   const match=path.match(/^\/snapshots\/([a-zA-Z0-9_-]{1,80})(?:\/(commit|promote|chunks\/(\d{1,2})))?$/);
   if (!match) return json({error:'not found'},404);
   const [,id,action,num]=match;
   const s:any=await db.prepare('SELECT * FROM snapshots WHERE id=?').bind(id).first();
   if (!s) fail(404,'snapshot not found');
   if (action==='promote' && method==='POST' && s.committed && s.kind==='hourly') {
    await db.prepare("UPDATE snapshots SET kind='daily' WHERE id=? AND kind='hourly'").bind(id).run();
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
