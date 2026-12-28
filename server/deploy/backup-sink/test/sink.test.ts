import { beforeAll, afterAll, expect, test } from 'vitest';
import { Miniflare } from 'miniflare';
import { build } from 'esbuild';
import { readFileSync } from 'node:fs';
let mf: Miniflare;
const bundleWorker = () => build({
 stdin:{ contents:readFileSync('src/index.ts','utf8'), sourcefile:'src/index.ts', loader:'ts' },
 bundle:true,write:false,format:'esm',platform:'node',external:['node:crypto'],
});
beforeAll(async () => {
 const bundle = await bundleWorker();
 mf = new Miniflare({modules:true,script:bundle.outputFiles[0].text,compatibilityDate:'2026-07-30',compatibilityFlags:['nodejs_compat'],d1Databases:['BACKUPS'],bindings:{BACKUP_BEARER_SECRET:'test-secret-at-least-32-bytes-long'}});
 await (await mf.getD1Database('BACKUPS')).exec(readFileSync('migrations/0001.sql','utf8').replace(/--[^\n]*/g,'').replace(/\s+/g,' '));
}, 60000);
afterAll(async () => { await mf?.dispose(); });
const call = (path:string, method='GET', body?:unknown) => mf.dispatchFetch('http://sink'+path,{method,headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long','Content-Type':'application/json'},body:body === undefined ? undefined : JSON.stringify(body)});
test('unauthenticated callers cannot list snapshots', async () => {
 expect((await mf.dispatchFetch('http://sink/snapshots')).status).toBe(401);
});
test('bearer authentication stands alone and fails closed for short secrets', async () => {
 // No Access headers or assertions are supplied by call().
 expect((await call('/usage')).status).toBe(200);
 expect((await mf.dispatchFetch('http://sink/usage',{headers:{Authorization:'Bearer wrong-secret-at-least-32-bytes-long'}})).status).toBe(401);
 const bundle=await bundleWorker();
 const short=new Miniflare({modules:true,script:bundle.outputFiles[0].text,compatibilityDate:'2026-07-30',compatibilityFlags:['nodejs_compat'],bindings:{BACKUP_BEARER_SECRET:'short'}});
 try {
  // No D1 binding: auth must reject before accessing storage.
  expect((await short.dispatchFetch('http://sink/usage',{headers:{Authorization:'Bearer short'}})).status).toBe(401);
 } finally {await short.dispose();}
 const config=readFileSync('wrangler.toml','utf8');
 expect(config).toMatch(/^workers_dev = false$/m);
 expect(config).toMatch(/^preview_urls = false$/m);
});
test('commits only verified chunks and serves immutable ciphertext', async () => {
 const m={id:'roundtrip',kind:'hourly',size:3,chunks:1,sha256:'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'};
 expect((await call('/snapshots','POST',m)).status).toBe(201);
 expect((await call('/snapshots/roundtrip/commit','POST')).status).toBe(409);
 expect((await mf.dispatchFetch('http://sink/snapshots/roundtrip/chunks/0',{method:'PUT',headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'},body:'abc'})).status).toBe(200);
 expect((await call('/snapshots/roundtrip/commit','POST')).status).toBe(200);
 expect(await (await call('/snapshots/roundtrip/chunks/0')).text()).toBe('abc');
 expect((await mf.dispatchFetch('http://sink/snapshots/roundtrip/chunks/0',{method:'PUT',headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'},body:'abc'})).status).toBe(409);
 expect((await call('/snapshots/roundtrip/promote','POST')).status).toBe(200);
 expect((await (await call('/snapshots')).json() as any[]).find(s=>s.id==='roundtrip').kind).toBe('daily');
});
test('rejects incorrect hashes without exposing uncommitted data', async () => {
 const m={id:'corrupt',kind:'hourly',size:3,chunks:1,sha256:'0'.repeat(64)};
 expect((await call('/snapshots','POST',m)).status).toBe(201);
 await mf.dispatchFetch('http://sink/snapshots/corrupt/chunks/0',{method:'PUT',headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'},body:'abc'});
 expect((await call('/snapshots/corrupt/commit','POST')).status).toBe(422);
 expect((await call('/snapshots/corrupt/chunks/0')).status).toBe(404);
 expect((await (await call('/snapshots')).json() as any[]).some(s=>s.id==='corrupt')).toBe(false);
});
test('rejects oversize and malformed manifests before writing', async () => {
 expect((await call('/snapshots','POST',{id:'too-big',kind:'hourly',size:24700001,chunks:14,sha256:'0'.repeat(64)})).status).toBe(400);
 expect((await call('/snapshots','POST',{id:'../../escape',kind:'hourly',size:1,chunks:1,sha256:'0'.repeat(64)})).status).toBe(400);
});
test('retention falls back to 24 hourly copies, with the first of the hour, and keeps the daily snapshot', async () => {
 for (let n=0;n<26;n++) {
  const id='retention'+n;
  expect((await call('/snapshots','POST',{id,kind:'hourly',size:3,chunks:1,sha256:'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'})).status).toBe(201);
  await mf.dispatchFetch(`http://sink/snapshots/${id}/chunks/0`,{method:'PUT',headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'},body:'abc'});
  expect((await call(`/snapshots/${id}/commit`,'POST')).status).toBe(200);
 }
 expect((await call('/prune','POST',{hourly:24})).status).toBe(200);
 const snapshots=await (await call('/snapshots')).json() as any[];
 // All were made in one hour (two if it just turned): its first copy stays beside the newest 24.
 expect(snapshots.filter(s=>s.kind==='hourly').length-24).toBeOneOf([1,2]);
 expect(snapshots.filter(s=>s.kind==='daily')).toHaveLength(1);
});
test('daily and weekly retention preserves 30 recent dailies, a monthly recovery point, 4 weeklies and the first of the week', async () => {
 for (const [kind,total] of [['daily',32],['d1-weekly',6]] as const) {
  for (let n=0;n<total;n++) {
   const id=kind+n;
   expect((await call('/snapshots','POST',{id,kind,size:3,chunks:1,sha256:'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'})).status).toBe(201);
   await mf.dispatchFetch(`http://sink/snapshots/${id}/chunks/0`,{method:'PUT',headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'},body:'abc'});
   expect((await call(`/snapshots/${id}/commit`,'POST')).status).toBe(200);
  }
 }
 await call('/prune','POST',{hourly:48});
 const snapshots=await (await call('/snapshots')).json() as any[];
 // One more if the day (or the week) just turned: its first copy stays too.
 expect(snapshots.filter(s=>s.kind==='daily').length-30).toBeOneOf([1,2]);
 expect(snapshots.filter(s=>s.kind==='d1-weekly').length-4).toBeOneOf([1,2]);
});
test('concurrent reservations cannot overcommit storage', async () => {
 const responses=await Promise.all(Array.from({length:12},(_,n)=>call('/snapshots','POST',{id:'budget'+n,kind:'hourly',size:24700000,chunks:13,sha256:'0'.repeat(64)})));
 expect(responses.some(r=>r.status===409)).toBe(true);
 const usage=await (await call('/usage')).json() as any;
 expect(usage.bytes).toBeLessThanOrEqual(450000000);
});
test('space pruning admits the next large copy below retention counts', async () => {
 const db=await mf.getD1Database('BACKUPS');
 // Simulate eleven committed 20 MB copies, the review's permanent-freeze case.
 await db.prepare('DELETE FROM snapshots').run();
 await db.prepare('DELETE FROM budgets').run();
 const allocation=2*(Math.ceil(20000000/4096)*4096+11*8192+16384);
 for(let n=0;n<11;n++) {
  await db.prepare('INSERT INTO snapshots(id,kind,size,chunks,sha256,allocation,write_cost,committed,created_at) VALUES(?,?,?,?,?,?,?,1,?)')
   .bind('space'+n,n===0?'daily':'hourly',20000000,11,'0'.repeat(64),allocation,320,`2026-11-25T${String(n).padStart(2,'0')}:00:00Z`).run();
 }
 const before=await (await call('/usage')).json() as any;
 expect(before.bytes+allocation).toBeGreaterThan(450000000);
 const response=await call('/prune','POST',{hourly:24,reserve:allocation});
 expect(response.status).toBe(200);
 const after=await response.json() as any;
 expect(after.bytes+allocation).toBeLessThanOrEqual(450000000);
 const snapshots=await (await call('/snapshots')).json() as any[];
 expect(snapshots.some(s=>s.id==='space0')).toBe(true);
 expect(snapshots.some(s=>s.id==='space10')).toBe(true);
 expect((await call('/snapshots','POST',{id:'next-large',kind:'hourly',size:20000000,chunks:11,sha256:'0'.repeat(64)})).status).toBe(201);
 expect((await call('/prune','POST',{reserve:50000001})).status).toBe(400);
});
test('daily mode ages out legacy hourlies only when a newer dashboard copy exists', async () => {
 const db=await mf.getD1Database('BACKUPS');
 await db.prepare('DELETE FROM snapshots').run();
 await db.prepare('DELETE FROM budgets').run();
 const seed = (id: string, kind: string, age: string) => db.prepare(
  `INSERT INTO snapshots(id,kind,size,chunks,sha256,allocation,write_cost,committed,created_at)
   VALUES(?,?,3,1,?,1,1,1,strftime('%Y-%m-%dT%H:%M:%fZ','now',?))`
 ).bind(id,kind,'0'.repeat(64),age).run();
 const ids = async () => (await (await call('/snapshots')).json() as {id: string}[]).map(s => s.id);
 await seed('old-hourly', 'hourly', '-80 hours');
 await seed('newest-hourly', 'hourly', '-55 hours');
 await seed('membership-only-newer', 'd1-weekly', '-5 hours');
 expect((await call('/prune','POST',{hourly_max_age_hours:48})).status).toBe(200);
 expect(await ids()).toEqual(['membership-only-newer', 'newest-hourly']);
 await seed('recent-hourly', 'hourly', '-20 hours');
 await seed('first-daily', 'daily', '-1 hours');
 expect((await call('/prune','POST',{hourly_max_age_hours:48})).status).toBe(200);
 expect(await ids()).toEqual(['first-daily', 'membership-only-newer', 'recent-hourly']);

 await db.prepare('DELETE FROM snapshots WHERE id=?').bind('recent-hourly').run();
 await seed('older-hourly', 'hourly', '-60 hours');
 expect((await call('/prune','POST',{hourly_max_age_hours:48})).status).toBe(200);
 expect(await ids()).toEqual(['first-daily', 'membership-only-newer']);
});
test('daily retention keeps 30 recent copies and the first copy of the last 12 months', async () => {
 const db=await mf.getD1Database('BACKUPS');
 await db.prepare('DELETE FROM snapshots').run();
 await db.prepare('DELETE FROM budgets').run();
 const insert=db.prepare(`INSERT INTO snapshots(id,kind,size,chunks,sha256,allocation,write_cost,committed,created_at)
  VALUES(?,'daily',3,1,?,1,1,1,?)`);
 const seed=(id: string, day: string) => insert.bind(id,'0'.repeat(64),day+'T03:00:00.000Z');
 const monthly: string[] = [];
 for (let i=0;i<13;i++) {
  const month=new Date(Date.UTC(2025,i,1)).toISOString().slice(0,7);
  monthly.push(month);
  await seed(month,month+'-01').run();
  if (i<12) await seed(month+'-extra',month+'-02').run();
 }
 const daily=Array.from({length:30},(_,i)=>`2026-01-${String(i+2).padStart(2,'0')}`);
 await db.batch(daily.map(day=>seed(day,day)));
 expect((await call('/prune','POST')).status).toBe(400);
 expect((await call('/prune','POST',{})).status).toBe(200);
 const snapshots=await (await call('/snapshots')).json() as {id: string}[];
 expect(snapshots.map(s=>s.id).sort()).toEqual([...monthly.slice(1),...daily].sort());
});
test('reports its revision only to an authenticated caller, without touching storage', async () => {
 // The revision is SINK_REVISION in src/index.ts; the Go side pins the same number
 // (server/internal/setup/sinkbundle), so the backup service can tell an older Worker.
 const revision=Number(/const SINK_REVISION = (\d+);/.exec(readFileSync('src/index.ts','utf8'))?.[1]);
 expect(revision).toBeGreaterThanOrEqual(3);
 expect((await mf.dispatchFetch('http://sink/version')).status).toBe(401);
 const bundle=await bundleWorker();
 // No D1 binding: the version answer must not need the database.
 const bare=new Miniflare({modules:true,script:bundle.outputFiles[0].text,compatibilityDate:'2026-07-30',compatibilityFlags:['nodejs_compat'],bindings:{BACKUP_BEARER_SECRET:'test-secret-at-least-32-bytes-long'}});
 try {
  const res=await bare.dispatchFetch('http://sink/version',{headers:{Authorization:'Bearer test-secret-at-least-32-bytes-long'}});
  expect(res.status).toBe(200);
  expect(res.headers.get('Cache-Control')).toBe('no-store');
  expect(await res.json()).toEqual({revision});
 } finally {await bare.dispose();}
});
