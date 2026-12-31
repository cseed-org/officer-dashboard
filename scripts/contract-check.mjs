#!/usr/bin/env node
/**
 * Contract check: proves the Go server speaks the JSON API that src/core/contracts.ts defines.
 *
 * It builds (or is given) the Go binary, seeds a temporary SQLite database with the FY2027
 * sample books, starts the server on a free port, then
 *   1. calls every GET endpoint,
 *   2. scripts a purchase lifecycle (create → attach → submit → approve by ANOTHER approver →
 *      fulfil/settle → close), a reimbursement on a restricted grant, the purchasing-agent
 *      job flow, a Luma ingest, a CSV import, event, budget and fiscal-period writes,
 * and validates every request body, query string and response against the zod schemas in
 * ENDPOINTS (error responses against ApiError). Any schema error or unexpected status fails
 * the run, and so does an endpoint that never answered a success, unless it is on the list
 * of exceptions at the end.
 *
 *   node scripts/contract-check.mjs [--bin path/to/dashboard] [--keep] [--verbose]
 *
 * Needs `npm ci` (zod, esbuild). Go is only needed when --bin is not given.
 */
import { spawn, spawnSync } from 'node:child_process';
import { createHash, createPublicKey, randomBytes, verify } from 'node:crypto';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { droppedKeys, executableName, missingFiscalYears, neededByDate, pacificDate, spawnFailure, unproven, unusedFiscalYear } from './contract-helpers.mjs';
import { withContractWorkspace } from './contract-workspace.mjs';
import { setTimeout as delay } from 'node:timers/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { DatabaseSync } from 'node:sqlite';
import { build } from 'esbuild';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const flag = (name) => args.includes(name);
const option = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : undefined);
const verbose = flag('--verbose');

const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'contract-check-'));
async function check(resources, signal) {

// ───────────── schemas ─────────────
// contracts.ts has extensionless relative imports, so bundle it (zod included) for node.
const bundle = join(work, 'contracts.mjs');
await build({ stdin: { contents: "export * from './src/core/contracts.ts'; export { ENDPOINTS as DEV_ENDPOINTS } from './src/core/dev-contracts.ts';", resolveDir: root, loader: 'ts' }, bundle: true, format: 'esm', platform: 'node', outfile: bundle, logLevel: 'error' });
signal.throwIfAborted();
const { ApiError, LINK_ICONS, TAG_HUES, ...contracts } = await import(pathToFileURL(bundle).href);
const ENDPOINTS = { ...contracts.ENDPOINTS, ...contracts.DEV_ENDPOINTS };
// M-012: every code the server emits must fit the published ApiError schema.
for (const dir of ['server/internal/api', 'server/internal/live']) for (const name of readdirSync(join(root, dir)).filter((n) => n.endsWith('.go') && !n.endsWith('_test.go'))) {
  const source = readFileSync(join(root, dir, name), 'utf8');
  for (const match of source.matchAll(/(?:fail\([^,\n]+,|writeErr\([^,\n]+,[^,\n]+,|\bCode:|"code":|\bcode :?=)\s*"([^"\n]+)"/g)) {
    const payload = { error: { code: match[1], message: 'Server failure' } };
    if (!ApiError.safeParse(payload).success) throw new Error(`Undocumented ApiError code ${match[1]} in ${name}`);
  }
}

signal.throwIfAborted();
const registryBundle = join(work, 'widget-registry.mjs');
await build({ entryPoints: [join(root, 'web/src/ui/widgets/defaultLayout.ts')], bundle: true, format: 'esm', platform: 'node', outfile: registryBundle, logLevel: 'error' });
const { defaultWidgetLayout } = await import(pathToFileURL(registryBundle).href);
signal.throwIfAborted();

// ───────────── binary, database, server ─────────────
let bin = option('--bin');
if (!bin) {
  bin = join(work, executableName('dashboard'));
  process.stdout.write('building the Go server… ');
  const built = spawnSync(process.env.GO ?? 'go', ['build', '-trimpath', '-ldflags', '-s -w -X main.version=contract-check', '-o', bin, './cmd/dashboard'], { cwd: join(root, 'server'), stdio: ['ignore', 'inherit', 'inherit'] });
  if (built.status !== 0) throw new Error(spawnFailure('go build', built));
  console.log('done');
}
const dbPath = join(work, 'check.db');
const env = { ...process.env, DB_PATH: dbPath, RECEIPTS_DIR: join(work, 'receipts') };
for (const k of ['DEV_AUTH', 'DISCORD_CLIENT_ID', 'DISCORD_CLIENT_SECRET', 'DISCORD_WEBHOOK_URL', 'GOOGLE_SERVICE_ACCOUNT_JSON', 'BOOTSTRAP_OWNER_DISCORD_ID', 'BOOTSTRAP_OWNER_NAME', 'CLOUDFLARE_API_TOKEN', 'CLOUDFLARE_ACCOUNT_ID', 'CLOUDFLARE_ZONE_ID', 'D1_DATABASE_ID', 'DISCORD_BOT_TOKEN', 'SMTP_HOST', 'SMTP_FROM', 'GOOGLE_OAUTH_CLIENT_ID', 'GOOGLE_OAUTH_CLIENT_SECRET']) delete env[k];
const seeded = spawnSync(bin, ['seed', '-reset'], { env, encoding: 'utf8' });
if (seeded.status !== 0) throw new Error(spawnFailure('seed', seeded));
console.log(seeded.stdout.trim());

const port = await new Promise((ok) => {
  const s = createServer().listen(0, '127.0.0.1', () => {
    const p = s.address().port;
    s.close(() => ok(p));
  });
});
signal.throwIfAborted();
const base = `http://127.0.0.1:${port}`;
// Keys saved in Settings > Connections are files in this directory (never the database).
const managedDir = join(work, 'app-managed');
mkdirSync(managedDir, { mode: 0o700 });
// The token sealing key `scripts/setup host` generates (synthetic): with it the Google
// OAuth client can be replaced in Settings without touching stored tokens.
// The server reads it from a file only.
const sealingKeyFile = join(work, 'token-sealing-key');
writeFileSync(sealingKeyFile, 'c0'.repeat(32) + '\n', { mode: 0o400 });
// Dobby's page. Nothing listens there: the check reads where the sign-in would go.
const dobbyUrl = 'http://localhost:1';
const server = resources.server = spawn(bin, ['serve'], { env: { ...env, ADDR: `127.0.0.1:${port}`, APP_URL: base, MANAGED_SECRETS_DIR: managedDir, TOKEN_SEALING_KEY_FILE: sealingKeyFile, DOBBY_URL: dobbyUrl }, stdio: ['ignore', 'ignore', verbose ? 'inherit' : 'ignore'] });
server.on('error', (error) => resources.abort(new Error(`server spawn failed: ${error.message}`)));
server.on('exit', (code) => code && console.error(`server exited with ${code}`));
for (let i = 0; ; i++) {
  try {
    if ((await fetch(`${base}/api/health`, { signal })).ok) break;
  } catch {}
  signal.throwIfAborted();
  if (i > 100) throw new Error('server did not start');
  await delay(50, undefined, { signal });
}

// ───────────── sessions without Discord: insert rows the way the server would ─────────────
const db = resources.db = new DatabaseSync(dbPath);
db.exec('PRAGMA busy_timeout = 5000');
function sessionFor(userId) {
  const token = randomBytes(32).toString('base64url');
  const id = createHash('sha256').update(token).digest('hex');
  db.prepare('INSERT INTO sessions (id, user_id, expires_at, user_agent, created_at) VALUES (?, ?, ?, ?, ?)').run(id, userId, Date.now() + 864e5, 'contract-check', Date.now());
  return { cookie: `cseed_session=${token}` };
}
const anon = {};
const directorA = sessionFor('user-director');
const officer = sessionFor('user-priya');
const leadership = sessionFor('user-leadership');

// ───────────── the caller ─────────────
const succeeded = new Set();
const refused = new Set(); // gave an error the script asked for
const failures = [];
let responses = 0;
const log = [];

function fail(label, message, detail) {
  failures.push(`${label}: ${message}${detail ? `\n    ${JSON.stringify(detail).slice(0, 600)}` : ''}`);
}

/**
 * Calls an endpoint by its ENDPOINTS name. `expect` is the status the script is asserting
 * (default 200). Bodies and queries are validated before sending, except when a 400 is
 * expected, and responses after.
 */
async function call(name, { who = anon, params = {}, query, body, form, expect = 200, headers = {}, csv = false } = {}) {
  const spec = ENDPOINTS[name];
  if (!spec) throw new Error(`unknown endpoint ${name}`);
  const problemsBefore = failures.length;
  const label = `${name} ${spec.method} ${spec.path}${expect === 200 ? '' : ` (expect ${expect})`}`;
  let path = spec.path.replace(/:(\w+)/g, (_, k) => encodeURIComponent(params[k] ?? (fail(label, `missing path param ${k}`), k)));
  if (query !== undefined) {
    if (spec.query && expect !== 400) {
      const r = spec.query.safeParse(query);
      if (!r.success) fail(label, 'script query violates the query schema', r.error.issues);
    }
    const qs = new URLSearchParams(query).toString();
    if (qs) path += `?${qs}`;
  }
  const init = { method: spec.method, redirect: 'manual', headers: { ...headers }, signal };
  if (who.cookie) init.headers.cookie = who.cookie;
  if (who.bearer) init.headers.authorization = `Bearer ${who.bearer}`;
  if (form) {
    init.body = form;
  } else if (body !== undefined) {
    if (spec.body && spec.body !== 'multipart' && expect !== 400) {
      const r = spec.body.safeParse(body);
      if (!r.success) fail(label, 'script body violates the request schema', r.error.issues);
    }
    init.body = JSON.stringify(body);
    init.headers['content-type'] = 'application/json';
  }
  const started = performance.now();
  const res = await fetch(base + path, init);
  const ms = performance.now() - started;
  if (res.status !== expect) throw new Error(`${label}: expected ${expect}, got ${res.status}\n    ${(await res.text()).slice(0, 600)}`);
  const type = res.headers.get('content-type') ?? '';
  let json;
  let raw;
  if (type.includes('application/json')) json = await res.json().catch((error) => { throw new Error(`${label}: ${error.message}`); });
  else raw = Buffer.from(await res.arrayBuffer());
  // A 204 has no body; the browser client reads it as { ok: true } (web/src/lib/api/client.ts).
  if (res.status === 204) json = { ok: true };
  responses++;
  let verdict = 'ok';
  if (expect >= 400) {
    const r = ApiError.safeParse(json);
    if (!r.success) {
      verdict = 'bad ApiError';
      fail(label, 'error body is not an ApiError', { json, issues: r.error.issues });
    } else {
      const dropped = droppedKeys(json, r.data);
      if (dropped.length) fail(label, 'error body contains undeclared keys', dropped);
    }
  } else if (csv || spec.response === 'csv') {
    const text = raw?.toString() ?? '';
    if (!type.startsWith('text/csv') || !res.headers.get('content-disposition')?.includes('attachment')) fail(label, 'CSV headers wrong', { type });
    if (!(name === 'membersExport' ? text.startsWith('Person ID,First name,Last name') && text.endsWith('\r\n') : text.startsWith('"fiscalYear"') && text.endsWith('\r\n'))) fail(label, 'CSV body is not the report table', text.slice(0, 120));
  } else if (typeof spec.response !== 'string') {
    const r = spec.response.safeParse(json);
    if (!r.success) {
      verdict = 'SCHEMA ERROR';
      fail(label, 'response violates the contract', r.error.issues.slice(0, 5));
    } else {
      const dropped = droppedKeys(json, r.data);
      if (dropped.length) fail(label, 'response contains undeclared keys', dropped);
    }
  }
  if (failures.length === problemsBefore) (expect < 400 ? succeeded : refused).add(name);
  log.push(`${verdict === 'ok' ? '✓' : '✗'} ${String(res.status).padEnd(3)} ${spec.method.padEnd(6)} ${path.padEnd(58)} ${ms.toFixed(1).padStart(6)} ms`);
  return { status: res.status, json, raw, headers: res.headers };
}

const today = new Date().toISOString().slice(0, 10);
const must = (cond, message, detail) => cond || fail('assertion', message, detail);
const money = (c) => `${c < 0 ? '-' : ''}$${(Math.abs(c) / 100).toLocaleString('en-US', { minimumFractionDigits: 2 })}`;

try {

// ───────────── 1. every GET endpoint, on the freshly seeded books ─────────────
await call('health');
// Org calendar and programs: all published JSON endpoints, including locks.
await call('orgCalendars', {who: officer});
await call('orgGoogleStatus', {who: leadership});
const grant = { params: { id: 'team-events', permission: 'audit_log_and_tokens' }, who: leadership };
await call('adminAudit', {who: officer, expect: 403});
await call('teamPermissionGrant', grant);
must((await call('me', {who: officer})).json.permissions.includes('audit_log_and_tokens'), 'active session gained team permission');
await call('adminAudit', {who: officer});
await call('teamPermissionRevoke', { ...grant, expect: 204 });
await call('adminAudit', {who: officer, expect: 403});
// Connecting the club's Google account needs Manage connections.
await call('orgGoogleConnect', {who: directorA, expect: 403});
await call('orgGoogleCallback', {who: directorA, query: {state:'synthetic-state', code:'synthetic-code'}, expect: 403});
await call('orgGoogleDisconnect', {who: directorA, expect: 403});
await call('orgGoogleDisconnect', {who: leadership});
// Owner setup returns only safe integration metadata.
await call('setupStatus', {who: officer, expect: 403});
await call('setupStatus', {who: leadership});
// Connections: owner-only. A saved key is a 0400 file in the managed directory, wins over
// the host value until it is removed, and is never in a response. The Google OAuth client
// is used here because its test checks the format only: nothing leaves this machine.
{
  const oauth = {clientId: ['123456789012-', 'contractcheckclient0000000', '.apps.google', 'usercontent.com'].join(''), clientSecret: ['GOC', 'SPX-', 'contractCheckSecret0123456'].join('')} // synthetic, in pieces so secret scanners pass;
  const label = 'connections';
  await call('connectionsList', {who: officer, expect: 403});
  await call('connectionsList', {who: directorA, expect: 403});
  const before = await call('connectionsList', {who: leadership});
  if (before.json.writable !== true || before.json.connections.length !== 4) fail(label, 'expected a writable page with four connections', before.json);
  if (before.json.connections.some((c) => c.source !== 'none' || c.state !== 'unset')) fail(label, 'a connection is set on a fresh install', before.json.connections);
  await call('connectionTest', {who: officer, params: {name: 'discord-bot'}, body: {}, expect: 403});
  const unset = await call('connectionTest', {who: leadership, params: {name: 'discord-bot'}, body: {}});
  if (unset.json.ok !== false) fail(label, 'testing an unset connection must not pass', unset.json);
  await call('connectionPut', {who: officer, params: {name: 'google-oauth'}, body: {values: oauth}, expect: 403});
  await call('connectionPut', {who: leadership, params: {name: 'google-oauth'}, body: {values: {...oauth, clientId: 'not-a-client-id'}}, expect: 400});
  await call('connectionPut', {who: leadership, params: {name: 'discord-login'}, body: {values: {clientSecret: 'x'}}, expect: 404});
  const saved = await call('connectionPut', {who: leadership, params: {name: 'google-oauth'}, body: {values: oauth}});
  // With a client saved, both consent redirects work; nothing follows them to Google.
  for (const name of ['orgGoogleConnect', 'driveConnect']) {
    const consent = await call(name, {who: leadership, expect: 302});
    must(consent.headers.get('location')?.startsWith('https://accounts.google.com/'), `${name} goes to Google's consent page`);
  }
  if (saved.json.connection.source !== 'dashboard' || saved.json.connection.state !== 'active' || !saved.json.connection.updatedAt || !saved.json.connection.updatedBy) fail(label, 'saved connection is not reported as saved', saved.json);
  const after = await call('connectionsList', {who: leadership});
  for (const r of [saved, after, await call('connectionTest', {who: leadership, params: {name: 'google-oauth'}, body: {}}), await call('setupStatus', {who: leadership}), await call('adminAudit', {who: leadership, query: {limit: '100'}})]) {
    if (JSON.stringify(r.json).includes(oauth.clientSecret)) fail(label, 'a response contains the saved secret');
  }
  const files = readdirSync(managedDir).sort();
  if (files.join() !== 'google-oauth-client-id,google-oauth-client-secret') fail(label, 'unexpected files in the managed directory', files);
  if (readFileSync(join(managedDir, 'google-oauth-client-secret'), 'utf8').trim() !== oauth.clientSecret) fail(label, 'the saved file does not hold the value');
  if (db.prepare("SELECT count(*) AS n FROM sqlite_master WHERE name LIKE '%secret%' OR name LIKE '%connection%'").get().n !== 0) fail(label, 'a table for connection secrets exists; keys belong in files');
  await call('connectionDelete', {who: officer, params: {name: 'google-oauth'}, expect: 403});
  const cleared = await call('connectionDelete', {who: leadership, params: {name: 'google-oauth'}});
  if (cleared.json.connection.source !== 'none' || readdirSync(managedDir).length !== 0) fail(label, 'removing did not fall back to the host value', cleared.json);
}
{
  const label = 'Discord messages';
  const id = 'request.submitted';
  const locked = 'host.backup.blocked';
  await call('discordMessagesGet', {who: officer, expect: 403});
  const before = await call('discordMessagesGet', {who: leadership});
  const message = (r, key) => r.json.messages.find((m) => m.id === key);
  if (message(before, id)?.enabled !== true || message(before, 'request.approved.dm')?.enabled !== false) fail(label, 'unexpected delivery defaults');
  if (!message(before, locked)?.sensitive) fail(label, 'missing backup alert warning');
  await call('discordMessagesPut', {who: leadership, body: {messages: {[locked]: false}}});
  const saved = await call('discordMessagesPut', {who: leadership, body: {messages: {[id]: false}}});
  if (message(saved, id)?.enabled !== false) fail(label, 'switch did not save');
  await call('discordMessagesPut', {who: leadership, body: {messages: {[id]: true}}});
  const test = await call('discordMessageTest', {who: leadership, params: {id}});
  if (test.json.ok !== false) fail(label, 'test should report that the webhook is unset');
}
{
  // Luma settings need Manage connections; the key is saved as a file and never returned.
  // Nothing here reaches Luma: Test runs before a key exists and the webhook needs https.
  const label = 'Luma settings';
  await call('lumaSettingsGet', {who: officer, expect: 403});
  const start = await call('lumaSettingsGet', {who: leadership});
  if (start.json.settings.plan !== 'none' || start.json.settings.keySaved) fail(label, 'unexpected defaults', start.json);
  await call('lumaSettingsPut', {who: officer, body: {plan: 'free'}, expect: 403});
  await call('lumaSettingsPut', {who: leadership, body: {plan: 'none'}});
  const untested = await call('lumaTest', {who: leadership});
  if (untested.json.ok !== false) fail(label, 'test without a key should fail', untested.json);
  const saved = await call('lumaKeyPut', {who: leadership, body: {apiKey: 'contract-check-key'}});
  if (!saved.json.settings.keySaved || JSON.stringify(saved.json).includes('contract-check-key')) fail(label, 'key not saved, or sent back', saved.json);
  await call('lumaWebhook', {who: leadership, expect: 400});
  const removed = await call('lumaKeyDelete', {who: leadership});
  if (removed.json.settings.keySaved) fail(label, 'key not removed', removed.json);
}
// Drive storage settings are owner-only; with no Google account connected the root cannot be set.
await call('driveStatus', {who: officer, expect: 403});
await call('driveStatus', {who: leadership});
await call('driveStatus', {who: leadership, query: {refresh: '1'}});
await call('driveRootPut', {who: leadership, body: {folderId: 'contractRootFolder01'}, expect: 409});
await call('driveDisconnect', {who: leadership});
const deadline = (await call('orgEventCreate', {who: officer, body: {calendarKey:'internal',kind:'deadline',title:'Contract deadline',startsAt:'2026-11-24',endsAt:'2026-11-25',allDay:true}})).json.event;
await call('orgEventUpdate', {who: officer,params:{id:deadline.id},body:{done:true,title:'Changed'},expect:400});
const marked = await call('orgEventUpdate', {who: officer,params:{id:deadline.id},body:{done:true}});
must(marked.json.event.done, 'marked deadline done');
const mine = await call('orgEvents', {who: officer,query:{from:'2026-11-24',to:'2026-11-25',mine:'1'}});
must(mine.json.events.some(e => e.id === deadline.id), 'unassigned deadline under My meetings only');
const home = await call('calendarFeed', {who: officer,query:{start:'2026-11-24',end:'2026-11-25'}});
must(home.json.items.some(i => i.source === 'org-deadlines' && i.id === deadline.id && i.done), 'done deadline on Home');
await call('orgEventDelete', {who: officer,params:{id:deadline.id}});
const orgMeeting = await call('orgEventCreate', {who: officer, body: {calendarKey:'internal',title:'Contract meeting',invitees:[{kind:'all',ref:''}],startsAt:'2026-11-24T18:00:00Z',endsAt:'2026-11-24T19:00:00Z'}});
const orgId = orgMeeting.json.event.id;
await call('orgEventUpdate', {who: officer,params:{id:orgId},body:{done:true},expect:400});
await call('orgRSVP', {who: officer,params:{id:orgId},body:{status:'accepted'}});
await call('officerCalendars', {who: leadership});
await call('repairOfficerCalendar', {who: leadership,params:{id:orgMeeting.json.event.createdBy}});
await call('orgEventUpdate', {who: officer,params:{id:orgId},body:{title:'Updated meeting'}});
await call('orgEvents', {who: officer,query:{from:'2026-11-01',to:'2026-12-01'}});
// Recurring meetings: occurrences carry the series times; PATCH from an occurrence keeps the series date.
const series = await call('orgEventCreate', {who: officer, body: {calendarKey:'internal',title:'Contract weekly',startsAt:'2026-11-02T18:00:00Z',endsAt:'2026-11-02T19:00:00Z',rrule:'RRULE:FREQ=WEEKLY;INTERVAL=2;COUNT=4'}});
const occurrences = (await call('orgEvents', {who: officer,query:{from:'2026-11-01',to:'2026-12-31',cal:'internal'}})).json.events.filter((e) => e.id === series.json.event.id);
must(occurrences.length === 4 && occurrences.every((e) => e.seriesStartsAt === '2026-11-02T18:00:00Z'), 'occurrences carry the series start', occurrences);
const kept = await call('orgEventUpdate', {who: officer, params:{id:series.json.event.id}, body:{startsAt:'2026-11-30T19:00:00Z',endsAt:'2026-11-30T20:00:00Z'}});
must(kept.json.event.startsAt.startsWith('2026-11-02T'), 'editing from an occurrence keeps the series date', kept.json.event);
await call('orgEventUpdate', {who: officer, params:{id:series.json.event.id}, body:{startsAt:'2026-11-16T19:00:00Z',endsAt:'2026-11-16T20:00:00Z',moveSeriesStart:true}});
await call('orgEventDelete', {who: officer, params:{id:series.json.event.id}});
await call('orgEventCreate', {who: officer,body:{calendarKey:'events',title:'Locked'},expect:403});
await call('orgEventDelete', {who: officer,params:{id:orgId}});
const tracks = await call('programTracks', {who: officer});
const made = await call('programTrackCreate', {who: leadership,body:{key:'contract-track',name:'Contract track',hue:'blue'}});
await call('programTrackUpdate', {who: leadership, params: {id: made.json.track.id}, body: {name: 'Renamed track', hue: 'teal'}});
const program = await call('programCreate', {who: officer,body:{trackId:tracks.json.tracks[0].id,name:'Contract program',weekday:2,startTime:'10:00',durationMin:60,startsOn:'2026-11-01',endsOn:'2026-11-30'}});
const programId = program.json.program.id;
await call('programUpdate', {who: officer,params:{id:programId},body:{name:'Updated program'}});
await call('programExceptionSave', {who: officer,params:{id:programId},body:{onDate:'2026-11-03',kind:'skip'}});
await call('programExceptionDelete', {who: officer,params:{id:programId},query:{onDate:'2026-11-03'}});
await call('programsList', {who: officer});
await call('programDelete', {who: officer,params:{id:programId}});
const me = await call('me', { who: officer });
must(me.json?.user?.id === 'user-priya', 'me returns the signed-in user');
const lookups = await call('lookups', { who: officer });
await call('overview', { who: officer });
// The seed's events have fixed dates and analytics looks back 24 months at most: hold one yesterday.
await call('eventUpdate', { who: officer, params: { id: 'event-founder-talk' }, body: { startsAt: new Date(Date.now() - 864e5).toISOString(), endsAt: new Date(Date.now() - 828e5).toISOString() } });
for (const name of ['analyticsAttendance', 'analyticsGrowth', 'analyticsEvents']) {
  await call(name, { who: officer });
  await call(name, { who: officer, query: { months: '24', officers: 'out' } });
}
must((await call('analyticsPeople', { who: officer, query: { list: 'active', months: '24', limit: '10', offset: '0' } })).json.total > 0, 'the people behind an analytics number');
await call('analyticsPeople', { who: officer, query: { list: 'event-attended' }, expect: 400 });
await call('search', { who: officer, query: { q: 'demo', limit: '10' } });
must((await call('search', { who: officer, query: { q: 'priya' } })).json.results.length === 0, 'officers get no user results');
must((await call('search', { who: directorA, query: { q: 'priya' } })).json.results.some((r) => r.kind === 'user'), 'the search finds users');
const events = await call('eventsList', { who: officer, query: { limit: '3' } });
must(events.json.nextCursor, 'event list pages');
await call('eventsList', { who: officer, query: { cursor: events.json.nextCursor, when: 'all' } });
const eventId = events.json.items[0].id;
await call('eventDetail', { who: officer, params: { id: eventId } });
await call('eventMetrics', { who: officer, params: { id: 'event-kickoff' } });
const requests = await call('requestsList', { who: officer, query: { scope: 'all', limit: '50' } });
const byDeadline = await call('requestsList', { who: officer, query: { scope: 'all', sort: 'deadline', limit: '2' } });
must(byDeadline.json.items.every((r) => r.neededBy) && byDeadline.json.nextCursor, 'deadline sort lists dated requests with a date cursor');
await call('requestsList', { who: officer, query: { scope: 'all', sort: 'deadline', limit: '2', cursor: byDeadline.json.nextCursor } });
for (const r of requests.json.items.slice(0, 6)) await call('requestDetail', { who: officer, params: { id: r.id } });
await call('financeSummary', { who: officer, query: { fiscalYear: '2027', asOf: '2026-10-31' } });
await call('budgetsGet', { who: officer, query: { fiscalYear: '2027' } });
const REPORTS = ['trial-balance', 'statement-of-activities', 'statement-of-financial-position', 'statement-of-functional-expenses', 'budget-vs-actual', 'fund-balances', 'form-990'];
const reports = {};
for (const report of REPORTS) reports[report] = (await call('financeReport', { who: directorA, params: { report }, query: { fiscalYear: '2027', asOf: '2026-10-31' } })).json;
await call('financeReport', { who: directorA, params: { report: 'trial-balance' }, query: { fiscalYear: '2027', format: 'csv' }, csv: true });
await call('financeReport', { who: officer, params: { report: 'trial-balance' }, expect: 403 });
await call('financeReport', { who: officer, params: { report: 'budget-vs-actual' } });
await call('periods', { who: directorA });
await call('accounts', { who: directorA });
await call('adminUsers', { who: directorA });
await call('adminTokens', { who: directorA });
await call('adminAudit', { who: directorA, query: { limit: '5' } });
await call('adminUsers', { who: officer, expect: 403 });
await call('lookups', { expect: 401 });

// The seeded FY2027 statements foot — show the numbers.
{
  const sum = (rows, k) => rows.reduce((a, r) => a + r[k], 0);
  const a = reports['statement-of-activities'];
  const p = reports['statement-of-financial-position'];
  const rev = sum(a.revenue, 'withoutDonorCents');
  const exp = sum(a.expenses, 'withoutDonorCents');
  const change = a.changeInNetAssets.withoutDonorCents;
  console.log('\nSeeded FY2027 statements (asOf 2026-10-31)');
  console.log(`  unrestricted: ${money(rev)} − ${money(exp)} + ${money(a.releasesCents)} released = ${money(rev - exp + a.releasesCents)}  (statement says ${money(change)})`);
  console.log(`  net assets ending ${money(a.netAssetsEnding.totalCents)} = total assets ${money(p.totals.assetsCents)}  (balanced: ${p.totals.balanced})`);
  must(rev - exp + a.releasesCents === 139500 && change === 139500, 'unrestricted change foots to $1,395.00', { rev, exp, rel: a.releasesCents, change });
  must(a.netAssetsEnding.totalCents === 1190860 && p.totals.assetsCents === 1190860, 'net assets ending = assets = $11,908.60');
  must(p.totals.balanced, 'statement of financial position balances');
  const tb = reports['trial-balance'].totals;
  must(tb.debitCents === tb.creditCents, 'trial balance balances', tb);
}

// ───────────── 2. make sure today has an open fiscal period to post into ─────────────
{
  const periods = (await call('periods', { who: directorA })).json.periods;
  for (const fiscalYear of missingFiscalYears(periods)) await call('periodsCreate', { who: directorA, body: { fiscalYear } });
}

// ───────────── 3. purchase lifecycle: club purchase settled below the estimate ─────────────
const createdB = await call('adminUserCreate', { who: leadership, body: { discordId: '100000000000000077', name: 'Second Director', subteamIds: ['team-coordination', 'team-events'], title: 'Treasurer', email: 'second@example.org', schoolEmail: 'second.signin@example.org' } });
const directorB = sessionFor(createdB.json.user.id);
// Accounts added from Access finish setup before the rest of the API opens (V0.4).
{
  const gated = await call('eventsList', { who: directorB, expect: 403 });
  must(gated.json.error.code === 'onboarding_required', 'new account is held on setup', gated.json);
  must((await call('me', { who: directorB })).json.onboarding?.subteams?.map((t) => t.id).join() === 'team-coordination,team-events', 'admin-created account has an onboarding invite with both teams');
  await call('profilePut', { who: directorB, body: { phone: '+1 206 555 0123', birthday: '01-15' } });
  await call('onboardingComplete', { who: directorB });
}
await call('adminUserUpdate', { who: directorA, params: { id: createdB.json.user.id }, body: { title: 'Co-director' } });

const account = lookups.json.expenseAccounts.find((a) => a.code === '5100').id;
const generalFund = lookups.json.funds.find((f) => f.code === 'GEN').id;
const grantFund = lookups.json.funds.find((f) => f.code === 'GR-BUILDSPACE').id;
const fields = { title: 'Contract check kits', vendor: 'Adafruit', quantity: 2, unitCostCents: 5000, taxShipCents: 0, expenseAccountId: account, fundId: generalFund, functionalClass: 'program', justification: 'Exercise every endpoint', itemUrl: 'https://www.adafruit.com/', neededBy: neededByDate(), eventId };

const draft = await call('requestCreate', { who: directorA, body: { ...fields, type: 'club_purchase', submit: false } });
const id = draft.json.request.id;
must(draft.json.request.status === 'draft' && draft.json.request.totalCents === 10000, 'draft totals 100.00');
must(/^\d{4}-\d{4}$/.test(draft.json.request.number), 'request number is FY-NNNN', draft.json.request.number);
await call('requestUpdate', { who: directorA, params: { id }, body: { title: 'Contract check kits (edited)', taxShipCents: 0 } });
const upload = () => {
  const f = new FormData();
  f.set('kind', 'receipt');
  f.set('file', new Blob(['%PDF-1.4\n% contract check receipt\n'], { type: 'application/pdf' }), 'receipt.pdf');
  return f;
};
const attached = await call('requestAttach', { who: directorA, params: { id }, form: upload() });
const attachmentId = attached.json.attachment.id;
const download = await call('attachmentDownload', { who: directorA, params: { id: attachmentId } });
must(download.raw?.toString().startsWith('%PDF-1.4'), 'receipt downloads byte for byte');
await call('attachmentDownload', { who: officer, params: { id: attachmentId }, expect: 404 }); // a draft the officer can't open
await call('requestSubmit', { who: directorA, params: { id } });
await call('attachmentDownload', { who: officer, params: { id: attachmentId }, expect: 403 }); // receipts: requester and Approve purchases only
await call('requestApprove', { who: directorA, params: { id }, body: {}, expect: 403 }); // no self-approval
const approved = await call('requestApprove', { who: directorB, params: { id }, body: { comment: 'Looks right.' } });
must(approved.json.request.status === 'approved', 'a second approver approves');
const committed = (await call('financeSummary', { who: officer })).json.totals.committedCents;
await call('requestTransition', { who: directorB, params: { id }, body: { to: 'fulfilling' } });
const overCeiling = await call('requestTransition', { who: directorB, params: { id }, body: { to: 'fulfilled', actualTotalCents: 30000, attachmentIds: [attachmentId] }, expect: 409 });
must(overCeiling.json.error?.code === 'over_tolerance', 'M-012: settlement ceiling uses the published error vocabulary');
const settled = await call('requestTransition', { who: directorB, params: { id }, body: { to: 'fulfilled', actualTotalCents: 9500, attachmentIds: [attachmentId], orderReference: 'ORD-1', comment: '5% discount' } });
must(settled.json.request.actualTotalCents === 9500 && settled.json.request.journalEntryIds.length === 1, 'settled at the actual 95.00 with one journal entry');
const afterSettle = (await call('financeSummary', { who: officer })).json.totals.committedCents;
must(afterSettle === committed - 10000, 'settling releases the 100.00 commitment', { before: committed, after: afterSettle });
await call('requestTransition', { who: directorB, params: { id }, body: { to: 'fulfilled', actualTotalCents: 9500 }, expect: 409 }); // already settled
const closed = await call('requestTransition', { who: directorB, params: { id }, body: { to: 'closed' } });
must(closed.json.request.status === 'closed', 'closed');
await call('requestUpdate', { who: directorA, params: { id }, body: { title: 'too late' }, expect: 409 });

// Reimbursement against a restricted grant: expense + restriction release, then payout on close.
const grantOpen = pacificDate() >= '2026-08-01' && pacificDate() <= '2027-06-30'; // the sample grant's spending window
const reimb = await call('requestCreate', { who: officer, body: { ...fields, title: 'Contract check pizza', vendor: 'Pagliacci', type: 'reimbursement', fundId: grantOpen ? grantFund : generalFund, expenseAccountId: lookups.json.expenseAccounts.find((a) => a.code === '5200').id, submit: true, eventId: undefined } });
const rid = reimb.json.request.id;
await call('requestApprove', { who: directorA, params: { id: rid }, body: {} });
const paid = await call('requestTransition', { who: directorB, params: { id: rid }, body: { to: 'reimbursed', actualTotalCents: 8000 } });
must(paid.json.request.journalEntryIds.length === (grantOpen ? 2 : 1), 'restricted settlement posts the expense and the release');
const paidOut = await call('requestTransition', { who: directorA, params: { id: rid }, body: { to: 'closed' } });
must(paidOut.json.request.journalEntryIds.length === (grantOpen ? 3 : 2), 'closing a reimbursement posts the payout');
await call('requestDetail', { who: officer, params: { id: rid } });

// Deny + delete a draft.
const toDeny = await call('requestCreate', { who: officer, body: { ...fields, type: 'club_purchase', submit: true, eventId: undefined } });
await call('requestDeny', { who: directorA, params: { id: toDeny.json.request.id }, body: { comment: 'Out of budget' } });
const scratch = await call('requestCreate', { who: officer, body: { ...fields, type: 'reimbursement', eventId: undefined } });
await call('requestDelete', { who: officer, params: { id: scratch.json.request.id } });

// ───────────── 4. the purchasing agent, with a service token ─────────────
const issued = await call('adminTokenCreate', { who: directorA, body: { name: 'contract check agent', scopes: ['agent:jobs', 'ingest:luma'], expiresInDays: 30 } });
const agent = { bearer: issued.json.plaintext };
const jobRequest = await call('requestCreate', { who: officer, body: { ...fields, type: 'club_purchase', submit: true, eventId: undefined } });
await call('requestApprove', { who: directorA, params: { id: jobRequest.json.request.id }, body: {} });
const jobs = await call('agentJobs', { who: agent, query: { status: 'queued' } });
const job = jobs.json.jobs.find((j) => j.request.id === jobRequest.json.request.id);
must(job, 'the approved club purchase queued a job');
await call('agentJobClaim', { who: agent, params: { id: job.id } });
await call('agentJobClaim', { who: agent, params: { id: job.id }, expect: 409 });
const done = await call('agentJobComplete', { who: agent, params: { id: job.id }, body: { outcome: 'done', actualTotalCents: 9800, orderReference: 'AGENT-1', notes: 'bought' } });
must(done.json.job.request.status === 'fulfilled', 'the agent settles within tolerance');
// A settlement far above the estimate is held for someone with Approve purchases.
const heldRequest = await call('requestCreate', { who: officer, body: { ...fields, type: 'club_purchase', submit: true, eventId: undefined } });
await call('requestApprove', { who: directorA, params: { id: heldRequest.json.request.id }, body: {} });
const heldJob = (await call('agentJobs', { who: agent })).json.jobs.find((j) => j.request.id === heldRequest.json.request.id);
await call('agentJobClaim', { who: agent, params: { id: heldJob.id } });
await call('agentJobComplete', { who: agent, params: { id: heldJob.id }, body: { outcome: 'done', actualTotalCents: 50000 }, expect: 409 });
const held = await call('requestDetail', { who: directorA, params: { id: heldRequest.json.request.id } });
must(held.json.request.settlementHold?.attemptedCents === 50000, 'the hold is visible on the request', held.json.request.settlementHold);
await call('agentJobs', { who: agent, query: { status: 'held' } });
await call('agentJobs', { who: officer, expect: 401 });

// Dobby, the Discord bot: a token, and the officer it acts for in a header.
{
  const forOfficer = (key, discordId = '100000000000000002') => ({ 'x-dobby-officer': discordId, ...(key && { 'idempotency-key': `contract-${key}` }) });
  const secret = async (...scopes) => ({ bearer: (await call('adminTokenCreate', { who: leadership, body: { name: 'contract check Dobby', scopes, expiresInDays: null } })).json.plaintext });
  const dobby = await secret('dobby:read', 'dobby:write', 'dobby:requests');
  const reader = await secret('dobby:read');
  const start = (await call('dobbyChanges', { who: dobby })).json;
  must(start.reset && !start.items.length && start.cursor, 'the first changes answer is only a cursor', start);
  await call('dobbyOfficers', { who: dobby });
  // Its page: the public key, and a code that this key checks.
  const { publicKey } = (await call('dobbySignInKey', { who: reader })).json;
  await call('dobbySignInKey', { who: officer, expect: 401 });
  await call('dobbySignInKey', { who: agent, expect: 403 });
  const state = createHash('sha256').update('contract check').digest('base64url');
  const signIn = async (who) => {
    const { headers } = await call('dobbySignIn', { who, query: { state }, expect: 302 });
    const to = new URL(headers.get('location'));
    must(to.origin + to.pathname === `${dobbyUrl}/sign-in` && to.searchParams.get('state') === state && headers.get('cache-control') === 'no-store', 'the sign-in goes back to Dobby, uncached');
    return to.searchParams;
  };
  const [payload, signature] = (await signIn(officer)).get('code').split('.');
  const key = createPublicKey({ key: { kty: 'OKP', crv: 'Ed25519', x: publicKey }, format: 'jwk' });
  must(verify(null, Buffer.from(`dobby-sign-in-v1.${payload}`), key, Buffer.from(signature, 'base64url')), "the key checks the code's signature");
  const code = JSON.parse(Buffer.from(payload, 'base64url'));
  must(Object.keys(code).sort().join() === 'admin,aud,discordId,exp,iat,jti,state' && code.aud === dobbyUrl && code.discordId === '100000000000000002' && code.admin === false, 'the code names the officer', { ...code, jti: '' });
  for (const who of [anon, dobby]) must((await signIn(who)).get('error') === 'signed_out', 'without a session, Dobby gets an error and no code');
  await call('dobbySignIn', { who: officer, query: { state: 'short' }, expect: 400 });
  await call('dobbySignIn', { who: officer, expect: 400 });
  await call('dobbyEvents', { who: dobby, query: { when: 'upcoming', limit: '10' } });
  await call('dobbyPrograms', { who: dobby });
  await call('dobbyCalendar', { who: dobby, query: { from: '2026-10-01', to: '2027-01-01' } });
  await call('dobbyCalendar', { who: dobby, query: { from: '2026-10-01' }, expect: 400 });
  await call('dobbyEvents', { who: officer, expect: 401 });
  await call('dobbyEvents', { who: agent, expect: 403 });
  await call('dobbyEvents', { who: dobby, headers: forOfficer('', '199999999999999999'), expect: 403 });

  const event = (await call('dobbyEvent', { who: dobby, params: { id: eventId } })).json.event;
  const change = { expectedUpdatedAt: event.updatedAt, location: 'Room 9' };
  const moved = await call('dobbyEventUpdate', { who: dobby, params: { id: eventId }, headers: forOfficer('event'), body: change });
  must(moved.json.event.location === 'Room 9' && moved.json.event.name === event.name, 'Dobby changes only what it sent', moved.json);
  await call('dobbyEventUpdate', { who: dobby, params: { id: eventId }, headers: forOfficer('event'), body: change });
  await call('dobbyEventUpdate', { who: dobby, params: { id: eventId }, headers: forOfficer('stale'), body: change, expect: 409 });
  await call('dobbyEventUpdate', { who: dobby, params: { id: eventId }, body: change, expect: 403 }); // for nobody
  await call('dobbyEventUpdate', { who: reader, params: { id: eventId }, headers: forOfficer('scope'), body: change, expect: 403 });
  const project = (await call('dobbyProjects', { who: dobby })).json.projects[0];
  await call('dobbyProjectUpdate', { who: dobby, params: { id: project.id }, headers: forOfficer('project'), body: { expectedUpdatedAt: project.updatedAt, stage: project.stage } });

  const meeting = { calendarKey: 'internal', title: 'Contract check meeting', startsAt: '2026-12-10T18:00:00-08:00', endsAt: '2026-12-10T19:00:00-08:00', invitees: [{ kind: 'all', ref: '' }] };
  let made = (await call('dobbyMeetingCreate', { who: dobby, headers: forOfficer('meeting'), body: meeting })).json.meeting;
  must((await call('dobbyMeetingCreate', { who: dobby, headers: forOfficer('meeting'), body: meeting })).json.meeting.id === made.id, 'a repeated create answers with the first meeting');
  await call('dobbyMeetingCreate', { who: dobby, headers: forOfficer(''), body: meeting, expect: 400 }); // no Idempotency-Key
  made = (await call('dobbyMeetingUpdate', { who: dobby, params: { id: made.id }, headers: forOfficer('meeting-2'), body: { expectedUpdatedAt: made.updatedAt, title: 'Contract check meeting 2' } })).json.meeting;
  const another = '100000000000000005'; // each officer has 10 writes a minute
  const guests = { addInvitees: [{ kind: 'user', id: 'user-marcus' }], expectedUpdatedAt: made.updatedAt };
  must(made.guests.everyone && !made.guests.officers.length, 'the meeting invites everyone', made);
  made = (await call('dobbyMeetingUpdate', { who: dobby, params: { id: made.id }, headers: forOfficer('guests', another), body: guests })).json.meeting;
  must(made.guests.officers.length === 1 && made.guests.officers[0].id === 'user-marcus', 'Dobby adds one guest', made);
  await call('dobbyMeetingUpdate', { who: dobby, params: { id: made.id }, headers: forOfficer('guests-2', another), body: { removeInvitees: [{ kind: 'user', id: 'user-priya' }], expectedUpdatedAt: made.updatedAt }, expect: 400 }); // not invited by name
  await call('dobbyMeetingDelete', { who: dobby, params: { id: made.id }, headers: forOfficer('meeting-3'), query: { expectedUpdatedAt: made.updatedAt } });

  const check = { emails: ['nobody@example.org'] };
  must((await call('dobbyOfficersCheck', { who: reader, headers: forOfficer(''), body: check })).json.active.join() === 'false', 'nobody is no officer');
  await call('dobbyOfficersCheck', { who: reader, body: check, expect: 403 }); // for nobody
  await call('dobbyOfficersCheck', { who: reader, headers: forOfficer(''), body: { emails: [] }, expect: 400 });
  await call('dobbyCalendarEmailGet', { who: reader, headers: forOfficer(''), expect: 403 });
  const inviteAt = await call('dobbyCalendarEmailPut', { who: dobby, headers: forOfficer('calendar', another), body: { calendarEmail: 'owner.calendar@example.org' } });
  must(inviteAt.json.effectiveEmail === 'owner.calendar@example.org', 'invitations go to the new address', inviteAt.json);
  await call('dobbyCalendarEmailPut', { who: dobby, headers: forOfficer(''), body: { calendarEmail: null }, expect: 400 }); // no Idempotency-Key
  await call('dobbyCalendarEmailPut', { who: dobby, headers: forOfficer('calendar-2', another), body: { calendarEmail: null } });
  must((await call('dobbyCalendarEmailGet', { who: dobby, headers: forOfficer('', another) })).json.calendarEmail === null, 'the account email is used again');
  // Meeting notes: a draft for the officer, filled by Dobby, until they edit it. Another officer and token than above: they may make 10 and 20 changes a minute.
  const notesBot = await secret('dobby:write');
  const notes = { title: 'Contract check notes', startsAt: '2026-11-20T18:00:00-08:00', recording: 'processing', restricted: false };
  const begun = (await call('dobbyMeetingNoteCreate', { who: notesBot, headers: forOfficer('notes', '100000000000000001'), body: notes })).json.meeting;
  const noteParams = { id: begun.id };
  await call('dobbyMeetingNoteCreate', { who: notesBot, headers: forOfficer('notes-2', '100000000000000001'), body: { ...notes, restricted: undefined }, expect: 400 });
  await call('dobbyMeetingNoteCreate', { who: reader, headers: forOfficer('notes-3', '100000000000000001'), body: notes, expect: 403 });
  await call('dobbyMeetingNote', { who: notesBot, params: noteParams, headers: forOfficer('', '100000000000000001') });
  await call('dobbyMeetingNote', { who: notesBot, params: noteParams, headers: forOfficer('', '100000000000000005'), expect: 404 }); // an owner, and still not theirs
  await call('dobbyMeetingNoteState', { who: notesBot, params: noteParams, headers: forOfficer('notes-4', '100000000000000001'), body: { recording: 'failed', reason: 'No sound' } });
  await call('dobbyMeetingNoteState', { who: notesBot, params: noteParams, headers: forOfficer('notes-5', '100000000000000001'), body: { recording: 'failed' }, expect: 400 });
  const result = { summary: 'Short', gaps: ['Paused'], items: [{ kind: 'decision', certainty: 'decided', text: 'It moves to Friday', eventIds: [eventId] }] };
  await call('dobbyMeetingNoteResult', { who: notesBot, params: noteParams, headers: forOfficer('notes-6', '100000000000000001'), body: result });
  const filled = (await call('meetingNote', { who: directorA, params: noteParams })).json.meeting;
  must(filled.items.length === 1 && filled.recording === 'done', 'the officer has what Dobby wrote', filled);
  const { title, startsAt, kind, version } = filled;
  await call('meetingNoteSave', { who: directorA, params: noteParams, body: { title, startsAt, kind, version, attendeeIds: [], summary: 'Edited', items: [] } });
  await call('dobbyMeetingNoteResult', { who: notesBot, params: noteParams, headers: forOfficer('notes-7', '100000000000000001'), body: result, expect: 409 });

  const options = (await call('dobbyRequestOptions', { who: dobby, headers: forOfficer('') })).json;
  const { functionalClass: _, ...bought } = fields;
  const order = { ...bought, type: 'club_purchase', expenseAccountId: options.expenseAccounts[0].id, fundId: options.funds[0].id };
  const mine = (await call('dobbyPurchaseCreate', { who: dobby, headers: forOfficer('buy'), body: order })).json.request;
  await call('dobbyPurchaseAttach', { who: dobby, params: { id: mine.id }, headers: forOfficer('receipt'), form: upload() });
  const sent = await call('dobbyPurchaseSubmit', { who: dobby, params: { id: mine.id }, headers: forOfficer('submit') });
  must(sent.json.request.status === 'submitted' && sent.json.request.attachments === 1, 'Dobby submits the request with its receipt', sent.json);
  await call('dobbyPurchase', { who: dobby, params: { id: mine.id }, headers: forOfficer('') });
  const filed = (await call('requestDetail', { who: leadership, params: { id: mine.id } })).json.request;
  must(filed.otherApproverNeeded && !filed.allowedTransitions.includes('approved') && filed.allowedTransitions.includes('denied'), 'a request filed by a token needs another approver than its creator', filed);
  await call('requestApprove', { who: leadership, params: { id: mine.id }, body: {}, expect: 403 });
  await call('dobbyPurchase', { who: dobby, params: { id: mine.id }, headers: forOfficer('', '100000000000000005'), expect: 404 }); // an owner's bot, still not theirs
  await call('dobbyPurchases', { who: dobby, headers: forOfficer('') });
  const poster = (await call('dobbyDesignRequestCreate', { who: dobby, headers: forOfficer('poster'), body: { title: 'Contract check poster', type: 'poster', brief: 'Exercise every endpoint', eventId } })).json.request;
  await call('dobbyDesignRequest', { who: dobby, params: { id: poster.id }, headers: forOfficer('') });
  await call('dobbyDesignRequests', { who: dobby, headers: forOfficer('') });

  const trail = (await call('adminAudit', { who: leadership, query: { entityType: 'purchase_request', entityId: mine.id } })).json.items;
  must(trail.length && trail.every((e) => e.actor?.id === 'user-priya' && e.actorTokenName === 'contract check Dobby'), 'the audit log names the officer and the token', trail);

  const changed = (await call('dobbyChanges', { who: dobby, query: { cursor: start.cursor } })).json;
  for (const type of ['event', 'project', 'meeting', 'purchase_request', 'design_request']) must(changed.items.some((i) => i.type === type), `changes list the ${type}`, changed);
  must(!(await call('dobbyChanges', { who: reader, query: { cursor: start.cursor } })).json.items.some((i) => i.type.endsWith('_request')), 'requests are named only to dobby:requests');
}

// Luma ingest + CSV import
const ingest = await call('ingestLuma', { who: agent, body: { event: { lumaId: 'contract-check', name: 'Contract check mixer', startsAt: '2026-12-05T18:00:00-08:00', endsAt: '2026-12-05T20:00:00-08:00', location: 'Room 5', url: 'https://lu.ma/contract-check' }, guests: [{ email: 'Ann@Example.org', name: 'Ann', approvalStatus: 'approved', registeredAt: '2026-11-20T10:00:00Z', checkedInAt: '2026-12-05T18:05:00-08:00' }, { email: 'bo@example.org' }] } });
must(ingest.json.created === 2 && ingest.json.metrics.checkedIn === 1, 'ingest creates two guests', ingest.json);
const again = await call('ingestLuma', { who: agent, body: { event: { lumaId: 'contract-check', name: 'Contract check mixer', startsAt: '2026-12-05T18:00:00-08:00' }, guests: [{ email: 'ann@example.org' }] } });
must(again.json.created === 0 && again.json.updated === 1, 'ingest is idempotent');
const csv = (kind, text, extra = {}) => {
  const f = new FormData();
  f.set('kind', kind);
  for (const [k, v] of Object.entries(extra)) f.set(k, v);
  f.set('file', new Blob([text], { type: 'text/csv' }), `${kind}.csv`);
  return f;
};
const dry = await call('eventsImport', { who: officer, form: csv('reflections', 'Email,Timestamp\nann@example.org,2026-12-06T09:00:00Z\n', { eventId: ingest.json.eventId, dryRun: 'true' }) });
must(dry.json.dryRun === true && dry.json.metrics.matchedReflections === 1, 'dry run reports the match');
const real = await call('eventsImport', { who: officer, form: csv('reflections', 'Email,Timestamp\nann@example.org,2026-12-06T09:00:00Z\n', { eventId: ingest.json.eventId }) });
must(real.json.created === 1, 'import writes the reflection');
// People: a member found by email, a name match, an attendee; the same file again; a likely duplicate event.
const guestMemberId = 'b'.repeat(71);
db.prepare('INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES (?,?,?,?,?,0,?)').run(guestMemberId, 'Zed', 'Alvarez', 'zed@example.org', '2026-01-01', '{}');
db.prepare('INSERT INTO audit_log(id,action,entity_type,entity_id) VALUES (?,?,?,?)').run('guest-audit', 'member.updated', 'member', guestMemberId);
const memberAudit = await call('adminAudit', { who: directorA, query: { entityType: 'member', entityId: guestMemberId } });
must(memberAudit.json.items[0]?.entityId === guestMemberId, 'the audit filter accepts a long directory ID', memberAudit.json);
const guestFile = 'Name,Email\nZed,zed@example.org\nZed Alvarez,zed.home@example.org\nYan,yan@example.org\nBad,not-an-email\n';
const csvEvent = { lumaEventId: 'contract-csv', eventName: 'CSV event', eventStartsAt: '2026-12-10T18:00:00-08:00' };
const guestPreview = await call('eventsImport', { who: officer, form: csv('luma_guests', guestFile, { ...csvEvent, dryRun: 'true' }) });
must(guestPreview.json.status === 'previewed' && guestPreview.json.eventId === null && guestPreview.json.nameMatches[0]?.id === null, 'a preview of a new event names nothing saved', guestPreview.json);
const imported = await call('eventsImport', { who: officer, form: csv('luma_guests', guestFile, csvEvent) });
must(imported.json.people.members === 1 && imported.json.people.reviews === 1 && imported.json.people.attendeesNew === 1, 'an import sorts guests into groups', imported.json);
const repeated = await call('eventsImport', { who: officer, form: csv('luma_guests', guestFile, csvEvent) });
must(repeated.json.status === 'already_imported' && repeated.json.previousImport.by && repeated.json.people.alreadyImported === 3, 'the same file again changes nothing', repeated.json);
const csvListed = await call('eventsList', { who: officer, query: { q: 'CSV event' } });
must(csvListed.json.items.find((e) => e.id === imported.json.eventId)?.guestData === 'final', 'a guest list read after the event is final', csvListed.json);
// A guest whose member record was deleted for good is left out, and counted.
db.prepare('INSERT INTO erased_guests(luma_guest_id) VALUES (?)').run('contract-erased');
const leftOut = await call('eventsImport', { who: officer, form: csv('luma_guests', 'Name,Email,Guest ID\nGone,gone@example.org,contract-erased\n', { ...csvEvent, dryRun: 'true' }) });
must(leftOut.json.people.erased === 1 && leftOut.json.people.attendeesNew === 0, 'a deleted person is left out of an import', leftOut.json);
const copy = { lumaEventId: 'contract-csv-copy', eventName: 'CSV EVENT!', eventStartsAt: '2026-12-10T19:00:00-08:00' };
const heldImport = await call('eventsImport', { who: officer, form: csv('luma_guests', guestFile, copy) });
must(heldImport.json.status === 'held' && heldImport.json.hold.candidates[0].id === imported.json.eventId, 'a likely duplicate event is held', heldImport.json);
const waiting = await call('peopleReviews', { who: officer });
must(waiting.json.matches.length === 1 && waiting.json.holds.length === 1, 'both questions are listed', waiting.json);
await call('matchReviewDecide', { who: officer, params: { id: waiting.json.matches[0].id }, body: { decision: 'confirm' }, expect: 403 });
await call('matchReviewDecide', { who: directorA, params: { id: waiting.json.matches[0].id }, body: { decision: 'confirm' } });
await call('matchReviewDecide', { who: officer, params: { id: waiting.json.matches[0].id }, body: { decision: 'reject' }, expect: 409 });
const separate = await call('eventHoldResolve', { who: officer, params: { id: waiting.json.holds[0].id }, body: { decision: 'different' } });
must(separate.json.status === 'imported' && separate.json.eventId !== imported.json.eventId && separate.json.people.members === 2, 'a different event imports into its own', separate.json);
const merged = db.prepare("SELECT id, entity_id FROM audit_log WHERE action = 'attendee.merged' ORDER BY created_at DESC LIMIT 1").get();
await call('mergeUndo', { who: officer, params: { id: merged.id }, expect: 403 });
const unmerged = await call('mergeUndo', { who: directorA, params: { id: merged.id } });
must(unmerged.json.events === 2 && unmerged.json.personId === merged.entity_id, 'Undo gives the guest their events back', unmerged.json);
await call('mergeUndo', { who: directorA, params: { id: merged.id }, expect: 409 });
const guestPage = await call('personProfile', { who: officer, params: { id: merged.entity_id } });
must(guestPage.json.kind === 'attendee' && guestPage.json.events.length === 2, 'an attendee has a page', guestPage.json);
await call('personProfile', { who: officer, params: { id: 'nobody' }, expect: 404 });
await call('eventHoldResolve', { who: officer, params: { id: waiting.json.holds[0].id }, body: { decision: 'same', eventId: imported.json.eventId }, expect: 409 });
// Another Luma event's file goes into the event on an officer's word, which can be taken back.
const choice = { lumaEventId: 'contract-csv-choice', eventName: 'Renamed event', eventStartsAt: '2026-12-10T18:00:00-08:00' };
const into = await call('eventsImport', { who: officer, form: csv('luma_guests', 'Email\nyan@example.org\n', { ...choice, eventId: imported.json.eventId }) });
must(into.json.status === 'imported' && into.json.event.name === csvEvent.eventName, 'the result names the event the file went into', into.json);
const chosenPreview = await call('eventsImport', { who: officer, form: csv('luma_guests', 'Email\nnew@example.org\n', { ...choice, dryRun: 'true' }) });
must(chosenPreview.json.event.id === imported.json.eventId && chosenPreview.json.chosen.by, 'a preview says why the file goes there', chosenPreview.json);
const forgotten = await call('eventHoldResolve', { who: officer, params: { id: chosenPreview.json.chosen.id }, body: { decision: 'forget' } });
must(forgotten.json.status === 'separate' && forgotten.json.eventId === null, 'the choice is taken back', forgotten.json);
await call('eventHoldResolve', { who: officer, params: { id: chosenPreview.json.chosen.id }, body: { decision: 'forget' }, expect: 409 });
const heldSurvey = await call('eventsImport', { who: officer, form: csv('reflections', 'Email,Timestamp\nyan@example.org,2026-12-11T09:00:00Z\n', { ...copy, lumaEventId: 'contract-csv-third' }) });
must(heldSurvey.json.status === 'held' && heldSurvey.json.hold.kind === 'reflections' && heldSurvey.json.hold.candidates.length === 2, 'a survey of a likely duplicate is held, with every candidate', heldSurvey.json);
const discarded = await call('eventHoldResolve', { who: officer, params: { id: heldSurvey.json.hold.id }, body: { decision: 'discard' } });
must(discarded.json.status === 'discarded' && discarded.json.eventId === null, 'a held file can be thrown away', discarded.json);
const twin = await call('ingestLuma', { who: agent, body: { event: { lumaId: 'contract-twin', name: copy.eventName, startsAt: copy.eventStartsAt }, guests: [] } });
const flagged = await call('peopleReviews', { who: officer });
must(flagged.json.holds.length === 1 && flagged.json.holds[0].eventId === twin.json.eventId, 'an ingested duplicate is listed, not held', flagged.json);
const ownEvent = await call('eventHoldResolve', { who: officer, params: { id: flagged.json.holds[0].id }, body: { decision: 'different' } });
must(ownEvent.json.status === 'separate', 'and confirmed as its own event', ownEvent.json);
await call('eventsImport', { who: officer, form: csv('reflections', 'Name\nAnn\n', { eventId }), expect: 422 });

// Events
const newEvent = await call('eventCreate', { who: officer, body: { name: 'Contract check social', startsAt: '2026-12-12T19:00:00-08:00', endsAt: '2026-12-12T21:00:00-08:00', location: 'Atrium', url: 'https://example.org/social', hostUserId: 'user-ava', hostTeamIds: ['team-events'] } });
await call('eventUpdate', { who: officer, params: { id: newEvent.json.event.id }, body: { location: 'Lobby', endsAt: null } });
await call('eventDetail', { who: officer, params: { id: newEvent.json.event.id } });
// With No Luma as the plan, the Luma event routes answer 409 and the event keeps working.
await call('eventLumaRefresh', { who: officer, params: { id: newEvent.json.event.id }, expect: 409 });
await call('eventLumaGuests', { who: officer, params: { id: newEvent.json.event.id }, expect: 409 });
await call('eventLumaGuestSet', { who: officer, params: { id: newEvent.json.event.id, guestId: 'gst-none' }, body: { status: 'approved' }, expect: 409 });
{
  // The guest list comes from the database. Plus is set there too, with the worker's queues empty: nothing is sent to Luma.
  const id = newEvent.json.event.id;
  await call('lumaKeyPut', { who: leadership, body: { apiKey: 'contract-check-key' } });
  db.exec('UPDATE luma_links SET push_pending = 0; UPDATE luma_status SET next_check_at = NULL');
  db.prepare("INSERT OR REPLACE INTO luma_links(event_id, luma_event_id) VALUES (?, 'evt-contract')").run(id);
  db.prepare("INSERT INTO luma_guests(event_id, guest_id, email, status, updated_at) VALUES (?, 'gst-contract', 'guest@example.org', 'approved', 0)").run(id);
  db.exec("UPDATE luma_settings SET plan_in_use = 'plus'");
  const listed = await call('eventLumaGuests', { who: officer, params: { id } });
  must(listed.json.guests[0]?.id === 'gst-contract' && listed.json.counts.approved === 1, 'Luma guests listed', listed.json);
  db.exec("UPDATE luma_settings SET plan_in_use = 'none'");
  await call('lumaKeyDelete', { who: leadership });
}
// Tentative Events stay first-class: every read that carries an event start stays contract-valid.
const tentative = await call('eventCreate', { who: officer, body: { name: 'Contract tentative mixer', startsAt: null, tentativeFrom: '2026-12-01', tentativeTo: '2026-12-05', status: 'published', hostUserId: 'user-priya', hostTeamIds: ['team-events'] } });
const tentativeId = tentative.json.event.id;
must((await call('lookups', { who: officer })).json.events.some((e) => e.id === tentativeId && e.startsAt === '' && e.tentativeFrom === '2026-12-01'), 'tentative events are selectable in lookups');
must((await call('search', { who: officer, query: { q: 'tentative mixer' } })).json.results.some((r) => r.id === tentativeId), 'tentative events are searchable');
must((await call('officerActivity', { who: officer, params: { id: 'user-priya' } })).json.items.some((i) => i.id === tentativeId && i.at === '' && i.status === 'tentative'), 'tentative events are in person activity');
await call('meStats', { who: officer });
await call('calendarFeed', { who: officer, query: { start: '2026-11-01', end: '2026-12-31' } });
const tentativeContact = await call('contactCreate', { who: officer, body: { name: 'Tentative speaker', types: ['speaker', 'mentor'], eventIds: [tentativeId] } });
must(tentativeContact.json.contact.events[0]?.tentativeTo === '2026-12-05', 'contact events carry the tentative range', tentativeContact.json.contact);
await call('contactsList', { who: officer });
// V0.3: a draft with the handoff fields, a cover, the pasted Luma link, then delete.
const evDraft = await call('eventCreate', {
  who: officer,
  body: { name: 'Contract check draft', startsAt: '2026-12-14T18:00:00-08:00', description: 'Internal notes', lumaDescription: 'Public text', capacity: 80, hostSubteamId: 'team-events', hostUserId: 'user-priya' },
});
const draftId = evDraft.json.event.id;
must(evDraft.json.event.status === 'draft', 'new events start as drafts');
const draftDetail = await call('eventDetail', { who: officer, params: { id: draftId } });
must(draftDetail.json.event.notion.placeholder === true, 'the Notion stub stores a placeholder');
must(draftDetail.json.event.description === 'Internal notes' && draftDetail.json.event.lumaDescription === 'Public text', 'the notes and the Luma description are apart');
await call('eventUpdate', { who: officer, params: { id: draftId }, body: { description: 'Newer', descriptionWas: 'Older' }, expect: 409 });
await call('eventUpdate', { who: officer, params: { id: draftId }, body: { lumaUrl: 'https://lu.ma/discover' }, expect: 400 });
const linked = await call('eventUpdate', { who: officer, params: { id: draftId }, body: { lumaUrl: 'https://lu.ma/contract-draft', status: 'published' } });
must(linked.json.event.lumaUrl === 'https://lu.ma/contract-draft', 'Luma link saved');
const coverForm = () => {
  const f = new FormData();
  f.set('file', new Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0])], { type: 'image/png' }), 'cover.png');
  return f;
};
const covered1 = await call('eventCoverPut', { who: officer, params: { id: draftId }, form: coverForm() });
must(covered1.json.event.coverUrl?.startsWith(`/api/events/${draftId}/cover`), 'cover URL listed');
const coverBytes = await call('eventCoverGet', { who: officer, params: { id: draftId } });
must(coverBytes.raw?.[0] === 0x89, 'cover served byte for byte');
await call('eventCoverDelete', { who: officer, params: { id: draftId } });
await call('eventDelete', { who: officer, params: { id: draftId } });
await call('eventDetail', { who: officer, params: { id: draftId }, expect: 404 });

// ───────────── 5. finance and admin writes that need a permission ─────────────
const budgets = (await call('budgetsGet', { who: officer, query: { fiscalYear: '2027' } })).json;
await call('budgetsPut', { who: directorA, body: { fiscalYear: 2027, version: budgets.version, lines: budgets.lines.map((l) => ({ accountId: l.account.id, fundId: l.fund?.id ?? null, amountCents: l.amountCents, notes: l.notes })) } });
const allPeriods = (await call('periods', { who: directorA })).json.periods;
const julyOfFY2027 = allPeriods.find((p) => p.startDate === '2026-07-01');
await call('periodClose', { who: directorA, params: { id: julyOfFY2027.id }, body: { to: 'locked' } });
await call('periodClose', { who: directorA, params: { id: julyOfFY2027.id }, body: { to: 'closed' }, expect: 409 });
const unusedYear = unusedFiscalYear(allPeriods);
await call('periodsCreate', { who: directorA, body: { fiscalYear: unusedYear } });
await call('periodsCreate', { who: directorA, body: { fiscalYear: unusedYear }, expect: 409 });
await call('adminTokenRevoke', { who: directorA, params: { id: issued.json.token.id } });
await call('agentJobs', { who: agent, expect: 401 });
const audit = await call('adminAudit', { who: directorA, query: { entityType: 'purchase_request', entityId: id } });
must(audit.json.items.some((a) => a.action === 'request.fulfilled'), 'the audit log recorded the settlement');

// Ownership is restricted to owners, whatever permissions someone has.
await call('ownerAdd', { who: directorA, params: { userId: 'user-ava' }, expect: 403 });
await call('ownerAdd', { who: leadership, params: { userId: 'user-ava' } });
await call('ownerRemove', { who: leadership, params: { userId: 'user-ava' } });
await call('ownerTransfer', { who: leadership, body: { toUserId: 'user-ava' } });
await call('ownerAdd', { who: leadership, params: { userId: 'user-priya' }, expect: 403 });
const syncOwner = sessionFor('user-ava'); // the new owner

// Error shapes
await call('requestDetail', { who: officer, params: { id: 'nope' }, expect: 404 });
await call('eventCreate', { who: officer, body: {}, expect: 400 });
const noTeam = await call('eventCreate', { who: officer, body: { name: 'No team', startsAt: '2026-12-12T19:00:00-08:00' }, expect: 400 });
must(noTeam.json.error.details?.fieldErrors?.hostTeamIds?.length === 1, 'every event needs a host team (D-48)', noTeam.json);
await call('search', { who: officer, query: {}, expect: 400 });

// V0.3 foundation endpoints, ownership and calendar limits.
must(JSON.stringify((await call('prefsGet', { who: officer })).json.widgetLayout) === JSON.stringify(defaultWidgetLayout), 'server defaults match the web registry');
const layout = { widgetLayout: [{ id: 'budget', size: 'L' }] };
await call('prefsPut', { who: officer, body: layout });
must(JSON.stringify((await call('prefsGet', { who: officer })).json.widgetLayout) === JSON.stringify(layout.widgetLayout), 'layout persists');
const club = (await call('clubSettingsGet', { who: officer })).json;
await call('backupSettingsGet', { who: officer, expect: 403 });
await call('backupSettingsGet', { who: syncOwner });
const savedBackups = (await call('backupSettingsPut', {
  who: syncOwner, body: { d1Schedule: '6h', driveSchedule: 'weekly' },
})).json;
if (savedBackups.d1Schedule !== '6h' || savedBackups.driveSchedule !== 'weekly' || savedBackups.d1UtcHour !== 3) {
  fail('backup settings', 'expected saved schedules and preserved UTC hour', savedBackups);
}
// The Discord bot's settings: owners save them, and only a token for them reads them.
const botRole = '100000000000000101';
const botToken = await call('adminTokenCreate', { who: syncOwner, body: { name: 'Discord bot', scopes: ['bot:settings', 'bot:launchpad-roles'], expiresInDays: 30 } });
const botWho = { bearer: botToken.json.plaintext };
must(JSON.stringify((await call('botSettings', { who: botWho })).json) === '{"revision":0,"settings":{}}', 'nothing saved for the bot yet');
await call('launchpadRoles', { who: botWho });
await call('discordBotSettingsGet', { who: officer, expect: 403 });
await call('discordBotSettingsPut', { who: officer, body: { revision: 0, settings: {} }, expect: 403 });
must((await call('discordBotSettingsGet', { who: syncOwner })).json.updatedAt === null, 'nobody has saved the bot settings');
const botSaved = { memberRoleId: botRole, officerChannelViewerIds: [], mentionChannelIds: ['100000000000000102'], practiceMode: false };
must((await call('discordBotSettingsPut', { who: syncOwner, body: { revision: 0, settings: { ...botSaved, mentorRoleId: null } } })).json.revision === 1, 'the first save is revision 1');
await call('discordBotSettingsPut', { who: syncOwner, body: { revision: 0, settings: {} }, expect: 409 });
await call('discordBotSettingsPut', { who: syncOwner, body: { revision: 1, settings: { memberRoleId: botRole, officerRoleId: botRole } }, expect: 400 });
must(JSON.stringify((await call('botSettings', { who: botWho })).json) === JSON.stringify({ revision: 1, settings: botSaved }), 'the bot reads what was saved');
must(JSON.stringify((await call('discordBotSettingsPut', { who: syncOwner, body: { revision: 1, settings: {} } })).json.settings) === '{}', 'back to the bot setup');
const botHas = { memberRoleId: botRole, builderRoleId: null, mentorRoleId: null, officerRoleId: null, officerChannelId: null, officerChannelViewerIds: [], mentionChannelIds: [], practiceMode: true };
const botReport = { appliedRevision: 1, refused: { revision: 2, setting: 'practiceMode' }, settings: { ...botHas, practiceMode: false }, setupSettings: botHas };
await call('botSettingsCurrent', { who: botWho, body: botReport });
const botNow = (await call('discordBotSettingsGet', { who: syncOwner })).json.current;
must(botNow.appliedRevision === 1 && botNow.refused.setting === 'practiceMode' && botNow.settings.practiceMode === false && botNow.setupSettings.practiceMode === true, 'an owner sees what the bot uses', botNow);
await call('botSettingsCurrent', { who: botWho, body: { ...botReport, settings: {} }, expect: 400 });
await call('botSettingsCurrent', { body: botReport, expect: 401 });
await call('botSettingsCurrent', { who: syncOwner, body: botReport, expect: 401 });
await call('botSettings', { expect: 401 });
await call('botSettings', { who: syncOwner, expect: 401 });
await call('adminTokenRevoke', { who: syncOwner, params: { id: botToken.json.token.id } });
await call('botSettings', { who: botWho, expect: 401 });
await call('clubSettingsPut', { who: officer, body: club, expect: 403 });
await call('clubSettingsPut', { who: syncOwner, body: { location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles' } });
// Organization name, teams and organization setup. The seeded install is
// already set up, so completing it again is a no-op.
must(club.orgName === 'CSEED', 'the seeded organization is named');
must((await call('clubSettingsPut', { who: syncOwner, body: { location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles' } })).json.orgName === 'CSEED', 'a save without orgName keeps it');
must((await call('clubSettingsPut', { who: syncOwner, body: { location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles', orgName: 'Contract Club' } })).json.orgName === 'Contract Club', 'orgName saves');
await call('clubSettingsPut', { who: syncOwner, body: { location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles', orgName: 'CSEED' } });
must((await call('me', { who: syncOwner })).json.orgSetupRequired === false, 'a seeded install needs no organization setup');
// Link icons and the hello screen's pictures. Every built-in name in the contract is one the server takes.
const clubSave = { location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles' };
must(club.websiteIcon === '' && club.notionIcon === '' && club.driveIcon === '', 'links start without icons', club);
for (const icon of LINK_ICONS) must((await call('clubSettingsPut', { who: syncOwner, body: { ...clubSave, driveIcon: icon } })).json.driveIcon === icon, `the icon ${icon} saves`);
await call('clubSettingsPut', { who: syncOwner, body: { ...clubSave, driveIcon: '' } });
await call('clubSettingsPut', { who: syncOwner, body: { ...clubSave, driveIcon: 'not-an-icon' }, expect: 400 });
const picturePNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');
const pictureForm = (fields = {}, type = 'image/png', body = picturePNG) => {
  const f = new FormData();
  f.set('file', new Blob([body], { type }), 'picture');
  for (const [k, v] of Object.entries(fields)) f.set(k, v);
  return f;
};
await call('linkIconPut', { who: officer, params: { link: 'drive' }, form: pictureForm(), expect: 403 });
await call('linkIconPut', { who: syncOwner, params: { link: 'drive' }, form: pictureForm({}, 'image/svg+xml', '<svg>'), expect: 400 });
must(/^upload:/.test((await call('linkIconPut', { who: syncOwner, params: { link: 'drive' }, form: pictureForm() })).json.driveIcon), 'an uploaded icon is the link’s own');
must((await call('linkIconGet', { who: officer, params: { link: 'drive' } })).raw?.[0] === 0x89, 'an uploaded icon is served');
await call('linkIconGet', { who: officer, params: { link: 'notion' }, expect: 404 });
await call('clubSettingsPut', { who: syncOwner, body: { ...clubSave, driveIcon: '' } });
await call('welcomePictureAdd', { who: officer, form: pictureForm({ alt: 'Founders' }), expect: 403 });
await call('welcomePictureAdd', { who: syncOwner, form: pictureForm(), expect: 400 });
const paddedPNG = Buffer.alloc((10 << 20) + 1);
picturePNG.copy(paddedPNG);
await call('welcomePictureAdd', { who: syncOwner, form: pictureForm({ alt: 'Too large' }, 'image/png', paddedPNG), expect: 400 });
const { pictures } = (await call('welcomePictureAdd', { who: syncOwner, form: pictureForm({ alt: 'Founders' }, 'image/png', paddedPNG.subarray(0, -1)) })).json;
must((await call('welcomePictureGet', { who: officer, params: { id: pictures[0].id } })).raw?.[0] === 0xff, 'a welcome picture is served as a JPG');
await call('welcomePicturesPut', { who: syncOwner, body: { base: pictures, pictures: [] }, expect: 409 });
const editedPictures = (await call('welcomePicturesPut', { who: syncOwner, body: { base: pictures, pictures: [{ id: pictures[0].id, alt: 'Demo night' }] } })).json.pictures;
must(editedPictures[0].alt === 'Demo night', 'its words save');
await call('welcomePicturesPut', { who: syncOwner, body: { base: editedPictures, pictures: [], removed: [pictures[0].id] } });
must((await call('welcomePicturesList', { who: officer })).json.pictures.length === 0, 'a removed picture is gone');
const teamsBefore = (await call('subteamsList', { who: officer })).json.subteams;
must(teamsBefore.some((t) => t.name === 'Design') && teamsBefore.some((t) => t.members > 0), 'teams list with member counts');
await call('subteamCreate', { who: directorA, body: { name: 'Contract team' }, expect: 403 });
const contractTeam = (await call('subteamCreate', { who: syncOwner, body: { name: 'Contract team' }, expect: 201 })).json.subteam;
must((await call('subteamCreate', { who: syncOwner, body: { name: 'contract TEAM' }, expect: 409 })).json.error.code === 'team_name_taken', 'team names are unique ignoring case');
must((await call('subteamCreate', { who: syncOwner, body: { name: 'design' }, expect: 409 })).json.error.code === 'team_name_taken', 'Design is a name like any other: taken while a team has it');
await call('subteamRename', { who: officer, params: { id: contractTeam.id }, body: { name: 'Contract crew' }, expect: 403 });
must((await call('subteamRename', { who: syncOwner, params: { id: contractTeam.id }, body: { name: 'Contract crew' } })).json.subteam.name === 'Contract crew', 'team renames');
must(teamsBefore.find((t) => t.id === 'team-design')?.handlesDesign === true && teamsBefore.find((t) => t.id === 'team-events')?.handlesDesign === false, 'teams list the design switch');
await call('subteamRename', { who: directorA, params: { id: contractTeam.id }, body: { handlesDesign: true }, expect: 403 });
must((await call('subteamRename', { who: syncOwner, params: { id: contractTeam.id }, body: { handlesDesign: true } })).json.subteam.handlesDesign === true, 'any team can handle design requests');
must((await call('subteamRename', { who: syncOwner, params: { id: contractTeam.id }, body: { handlesDesign: false } })).json.subteam.name === 'Contract crew', 'the switch changes without a name');
const renamedDesign = (await call('subteamRename', { who: syncOwner, params: { id: 'team-design' }, body: { name: 'Creative' } })).json.subteam;
must(renamedDesign.name === 'Creative' && renamedDesign.handlesDesign === true, 'the Design team can be renamed and keeps its switch');
await call('subteamRename', { who: syncOwner, params: { id: 'team-design' }, body: { name: 'Design' } });
const teamInUse = (await call('subteamDelete', { who: syncOwner, params: { id: 'team-events' }, expect: 409 })).json.error;
must(teamInUse.code === 'team_in_use' && teamInUse.details.profiles > 0, 'a team in use reports its counts', teamInUse);
await call('subteamDelete', { who: directorA, params: { id: contractTeam.id }, expect: 403 });
await call('subteamDelete', { who: syncOwner, params: { id: contractTeam.id }, query: {}, expect: 204 });
await call('subteamDelete', { who: syncOwner, params: { id: contractTeam.id }, expect: 404 });
await call('orgSetupComplete', { who: directorA, expect: 403 });
must((await call('orgSetupComplete', { who: syncOwner })).json.orgSetupRequired === false, 'completing a finished setup is a no-op');
await call('prefsPut', { who: officer, body: { timezoneMode: 'manual', timezone: 'Asia/Tokyo' } });
must((await call('prefsGet', { who: officer })).json.effectiveTimezone === 'Asia/Tokyo', 'manual time zone persists');
await call('prefsPut', { who: officer, body: { timezoneMode: 'club', timezone: '' } });
await call('meStats', { who: officer });

// MCP agents (docs/mcp.md): OAuth 2.1 + PKCE as the officer, one tool call, then the
// Connected agents endpoints and the audit attribution.
{
  const reg = await fetch(`${base}/oauth/register`, { signal, method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ client_name: 'Contract agent', redirect_uris: ['http://127.0.0.1:9/callback'] }) });
  const client = await reg.json();
  must(reg.status === 201 && client.client_id, 'MCP client registers');
  const verifier = randomBytes(32).toString('base64url');
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  const form = new URLSearchParams({ client_id: client.client_id, redirect_uri: 'http://127.0.0.1:9/callback', response_type: 'code', code_challenge: challenge, code_challenge_method: 'S256', state: 'xyz', decision: 'allow' });
  const authz = await fetch(`${base}/oauth/authorize`, { signal, method: 'POST', redirect: 'manual', headers: { cookie: officer.cookie, 'content-type': 'application/x-www-form-urlencoded', origin: base }, body: form });
  const back = new URL(authz.headers.get('location') ?? 'http://x/');
  must(authz.status === 302 && back.searchParams.get('state') === 'xyz' && back.searchParams.get('code'), 'officer authorizes the agent');
  const tok = await (await fetch(`${base}/oauth/token`, { signal, method: 'POST', body: new URLSearchParams({ grant_type: 'authorization_code', code: back.searchParams.get('code'), code_verifier: verifier, client_id: client.client_id, redirect_uri: 'http://127.0.0.1:9/callback' }) })).json();
  must(typeof tok.access_token === 'string' && typeof tok.refresh_token === 'string', 'code exchanges for tokens');
  const rpc = (body, bearer = tok.access_token) => fetch(`${base}/mcp`, { signal, method: 'POST', headers: { authorization: `Bearer ${bearer}`, 'content-type': 'application/json', accept: 'application/json, text/event-stream' }, body: JSON.stringify(body) });
  const created = await (await rpc({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'create_contact', arguments: { body: { name: 'Agent Contact', types: ['speaker'] } } } })).json();
  must(created.result && created.result.isError === false, 'MCP tool call creates a contact as the officer', created);
  const agents = await call('agentsList', { who: officer });
  const agent = agents.json.agents.find((a) => a.clientName === 'Contract agent');
  must(agent, 'connected agent is listed');
  const trail = await call('adminAudit', { who: directorA, query: { limit: '20' } });
  must(trail.json.items.some((e) => e.actorAgentName === 'Contract agent' && e.actor?.id === 'user-priya'), 'audit shows the officer via the agent');
  await call('agentDisconnect', { who: directorA, params: { id: agent.id }, expect: 404 });
  await call('adminAgents', { who: officer, expect: 403 });
  const allAgents = await call('adminAgents', { who: syncOwner });
  must(allAgents.json.agents.some((a) => a.id === agent.id && a.user.id === 'user-priya' && a.scopes.includes('dashboard')), 'admin sees other users connections');
  await call('adminAgentRevoke', { who: officer, params: { id: agent.id }, expect: 403 });
  await call('adminAgentRevoke', { who: syncOwner, params: { id: agent.id } });
  await call('agentDisconnect', { who: officer, params: { id: agent.id }, expect: 404 });
  must((await rpc({ jsonrpc: '2.0', id: 2, method: 'ping' })).status === 401, 'disconnected agent is refused');
  db.prepare('UPDATE oauth_grants SET revoked_at=NULL WHERE id=?').run(agent.id); // connected again
  await call('agentDisconnect', { who: officer, params: { id: agent.id } });
}
await call('inviteCreate', { who: officer, body: { name:'New officer',discordId:'100000000000000088',subteamIds:['team-events'] }, expect: 403 });
// Everyone has a sign-in email: an invite or a new account without one is refused, sync on or off.
await call('inviteCreate', { who: directorA, body: { name:'New officer',discordId:'100000000000000088',subteamIds:['team-events','team-build'],method:'link' }, expect: 400 });
await call('adminUserCreate', { who: directorA, body: { name:'No email',discordId:'100000000000000087',subteamIds:['team-events'] }, expect: 400 });
const invited = await call('inviteCreate', { who: directorA, body: { name:'New officer',discordId:'100000000000000088',subteamIds:['team-events','team-build'],method:'link',schoolEmail:'new.officer@example.org' } });
must(invited.json.invite.access?.state === 'sync_off', 'the invite reply says the sign-in list sync is off', invited.json.invite);
must(invited.json.invite.subteams.map((t) => t.name).join() === 'Build,Events', 'an invite carries several teams', invited.json.invite);
// V0.3 officers: invites, directory, profile, onboarding and calendar delivery (no bot, SMTP or Google configured).
const dmLess = await call('inviteCreate', { who: directorA, body: { name:'DM officer',discordId:'100000000000000089',subteamIds:['team-build'],method:'both',schoolEmail:'dm.officer@example.org' } });
must(dmLess.json.dm.status === 'not_configured' && dmLess.json.link.includes('/login?invite='), 'no bot token falls back to copy-link');
await call('inviteCreate', { who: directorA, body: { name:'Priya again',discordId:'100000000000000002',subteamIds:['team-events'] }, expect: 409 });
// Sign-in email: derived from the school email, or the personal email when an admin ticks the
// flag. Setting the inputs needs Edit officers; officers without it never see which one is
// used; the school email changes but is never emptied.
const withAccess = await call('inviteCreate', { who: directorA, body: { name:'Access officer',discordId:'100000000000000090',subteamIds:['team-events'],method:'link',schoolEmail:'Access.Officer@example.org',personalEmail:'access.home@example.org' } });
must(withAccess.json.invite.accessEmail === 'access.officer@example.org' && withAccess.json.invite.schoolEmail === 'access.officer@example.org', 'invite school email stored lower-case and used for sign-in', withAccess.json.invite);
await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{schoolEmail:'access.officer@example.org'}, expect:409 });
const marcusAccess = await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{schoolEmail:'marcus.access@example.org'} });
must(marcusAccess.json.user.accessEmail === 'marcus.access@example.org' && marcusAccess.json.user.schoolEmail === 'marcus.access@example.org', 'the school email is the sign-in email', marcusAccess.json.user);
await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{accessEmail:'marcus.access@example.org'}, expect:400 }); // its name before 0.17
const marcusPersonal = await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{personalEmail:'marcus.home@example.org',usePersonalEmail:true} });
must(marcusPersonal.json.user.accessEmail === 'marcus.home@example.org' && marcusPersonal.json.user.usePersonalEmail === true, 'the flag switches the sign-in email to the personal one', marcusPersonal.json.user);
await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{personalEmail:null}, expect:400 });
await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{usePersonalEmail:false} });
must((await call('officersList', { who: officer })).json.officers.every((o) => o.accessEmail === undefined && o.signInUses === undefined), 'officers never see which email is the sign-in email');
must((await call('officersList', { who: directorA })).json.officers.some((o) => o.accessEmail === 'marcus.access@example.org' && o.signInUses === 'school'), 'people with Edit officers see sign-in emails');
await call('adminUserUpdate', { who: directorA, params:{id:'user-marcus'}, body:{schoolEmail:null}, expect:400 });
await call('inviteUpdate', { who: directorA, params: { id: withAccess.json.invite.id }, body: { schoolEmail: 'access.officer2@example.org', usePersonalEmail: true } });
// Someone with Approve sign-in changes gets the list of active people with no sign-in email.
const attention = (await call('officersList', { who: syncOwner })).json.signInAttention;
must(Array.isArray(attention) && attention.every((a) => a.kind === 'missing') && !attention.some((a) => a.userId === 'user-marcus'), 'an owner sees who has no sign-in email', attention);
must((await call('officersList', { who: officer })).json.signInAttention === undefined, 'officers without the permission do not get sign-in attention');
// The owner's own sign-in email, for organization setup: typed by hand when the server does not verify Cloudflare Access.
await call('orgSetupProgress', { who: directorA, expect: 403 });
must((await call('orgSetupProgress', { who: syncOwner })).json.step === 'done', 'a seeded install has left organization setup');
await call('orgSetupProgressPut', { who: syncOwner, body: { step: 'billing' }, expect: 400 });
must((await call('orgSetupProgressPut', { who: syncOwner, body: { step: 'teams' } })).json.step === 'done', 'the setup step never moves back');
await call('orgSetupSignInEmail', { who: directorA, expect: 403 });
must((await call('orgSetupSignInEmail', { who: syncOwner })).json.verified === false, 'this server does not verify Cloudflare Access');
await call('orgSetupSignInEmailPut', { who: syncOwner, body: { schoolEmail: 'not-an-email' }, expect: 400 });
// Only an owner sets their own here, and only during setup (this install has finished it;
// user-leadership is no longer an owner after the ownerTransfer above).
await call('orgSetupSignInEmailPut', { who: leadership, body: { schoolEmail: 'Sam.Signin@example.org' }, expect: 403 });
await call('orgSetupSignInEmailPut', { who: syncOwner, body: { schoolEmail: 'ava.signin@example.org' }, expect: 409 });
const { org_setup_completed_at: setupDone } = db.prepare('SELECT org_setup_completed_at FROM club_settings WHERE id=1').get();
db.prepare('UPDATE club_settings SET org_setup_completed_at=NULL WHERE id=1').run();
must((await call('orgSetupSignInEmailPut', { who: syncOwner, body: { schoolEmail: 'ava.signin@example.org' } })).json.email === 'ava.signin@example.org', 'an owner sets their own sign-in email during setup');
db.prepare('UPDATE club_settings SET org_setup_completed_at=? WHERE id=1').run(setupDone);
must((await call('invitesList', { who: directorA })).json.invites.length >= 2, 'invites listed');
// Group invites need Cloudflare Access verification, which this server doesn't have: the list says so, and
// making a group or adding people is refused. Changes to a group are tried on one put in the database.
const groupPeople = [{ name: 'Alex Example', email: 'alex.group@example.org' }];
const groupsOff = await call('inviteGroupsList', { who: directorA });
must(groupsOff.json.available === false && groupsOff.json.missing.join() === 'verification' && groupsOff.json.groups.length === 0, 'group invites say what is missing', groupsOff.json);
await call('inviteGroupsList', { who: officer, expect: 403 });
await call('inviteGroupsList', { expect: 401 });
await call('inviteGroupCreate', { who: directorA, body: { people: groupPeople, subteamIds: ['team-events'], expiresInDays: 7 }, expect: 409 });
await call('inviteGroupCreate', { who: directorA, body: { people: groupPeople, subteamIds: ['team-events'], expiresInDays: 2 }, expect: 400 });
await call('inviteGroupCreate', { who: officer, body: { people: groupPeople, subteamIds: ['team-events'], expiresInDays: 7 }, expect: 403 });
db.prepare("INSERT INTO invite_groups(id,created_by,token_hash,sealed_token,expires_at,created_at) VALUES('group-check','user-director',?,'not sealed',?,?)").run(createHash('sha256').update('group-check-token').digest('hex'), Date.now() + 864e5, Date.now());
db.prepare("INSERT INTO invite_group_subteams(group_id,subteam_id) VALUES('group-check','team-events')").run();
for (const n of [1, 2]) db.prepare("INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES(?,'group-check',?,?,?)").run(`group-person-${n}`, `Person ${n}`, `group.person${n}@example.org`, Date.now());
const inGroup = { id: 'group-check' }, inPerson = { id: 'group-check', personId: 'group-person-1' };
must((await call('inviteGroupsList', { who: directorA })).json.groups[0].people.every((p) => p.email && p.access?.state === 'sync_off'), 'waiting people have their email and access state');
await call('inviteGroupLink', { who: officer, params: inGroup, expect: 403 });
await call('inviteGroupLink', { who: directorA, params: { id: 'missing' }, expect: 404 });
await call('inviteGroupLink', { who: directorA, params: inGroup, expect: 409 });
await call('inviteGroupPeopleAdd', { who: directorA, params: inGroup, body: { people: groupPeople }, expect: 409 });
await call('inviteGroupPeopleAdd', { who: officer, params: inGroup, body: { people: groupPeople }, expect: 403 });
await call('inviteGroupUpdate', { who: directorA, params: inGroup, body: { expiresInDays: 14 } });
await call('inviteGroupUpdate', { who: directorA, params: inGroup, body: { expiresAt: new Date(Date.now() + 40 * 864e5).toISOString() }, expect: 400 });
await call('inviteGroupUpdate', { who: officer, params: inGroup, body: { expiresInDays: 14 }, expect: 403 });
await call('inviteGroupPersonUpdate', { who: directorA, params: inPerson, body: { email: 'marcus.access@example.org' }, expect: 400 });
const movedPerson = await call('inviteGroupPersonUpdate', { who: directorA, params: inPerson, body: { name: 'Person One', email: 'Person.One@example.org' } });
must(movedPerson.json.group.people.some((p) => p.name === 'Person One' && p.email === 'person.one@example.org') && movedPerson.json.access === 'off', 'a waiting person is fixed', movedPerson.json);
await call('inviteGroupPersonUpdate', { who: officer, params: inPerson, body: { name: 'x' }, expect: 403 });
await call('inviteCreate', { who: directorA, body: { name: 'Twice', discordId: '100000000000000086', subteamIds: ['team-events'], schoolEmail: 'person.one@example.org' }, expect: 409 });
await call('inviteGroupPersonRemove', { who: officer, params: inPerson, expect: 403 });
await call('inviteGroupPersonRemove', { who: directorA, params: inPerson });
const notJoinable = await call('joinPreview', { query: { token: 'group-check-token' }, headers: { 'cf-access-authenticated-user-email': 'group.person2@example.org' } });
must(notJoinable.json.valid === false && notJoinable.json.email === null, 'an email Cloudflare did not verify is not used', notJoinable.json);
await call('inviteGroupEnd', { who: officer, params: inGroup, expect: 403 });
const endedGroup = await call('inviteGroupEnd', { who: directorA, params: inGroup });
must(endedGroup.json.group.status === 'turned_off' && endedGroup.json.group.neverJoined === 1 && endedGroup.json.group.people.length === 0, 'turning the link off removes who waits', endedGroup.json);
await call('inviteGroupEnd', { who: directorA, params: inGroup, expect: 409 });
// The Cloudflare Access sync is off on this server (no CLOUDFLARE_ACCESS_SYNC_*): the status says so,
// officers can't read it, and the owner actions refuse without touching Cloudflare.
const syncStatus = await call('accessSyncStatus', { who: directorA });
must(syncStatus.json.configured === false && syncStatus.json.plan === null && syncStatus.json.held === null && syncStatus.json.canManage === false, 'access sync is off without its settings', syncStatus.json);
must((await call('invitesList', { who: directorA })).json.accessSync === false, 'invites say the access sync is off');
must((await call('officersList', { who: directorA })).json.officers.every((o) => o.access?.state === 'sync_off'), 'every officer shows sync off');
must((await call('officersList', { who: officer })).json.officers.every((o) => o.access === undefined), 'officers never see access state');
await call('accessSyncStatus', { who: officer, expect: 403 });
await call('accessSyncApprove', { who: officer, body: { fingerprint: 'x' }, expect: 403 });
await call('accessSyncApprove', { who: syncOwner, body: { fingerprint: 'x' }, expect: 409 });
await call('accessSyncDriftChecked', { who: officer, body: { fingerprint: 'x' }, expect: 403 });
await call('accessSyncDriftChecked', { who: syncOwner, body: { fingerprint: 'x' }, expect: 409 });
await call('accessSyncPause', { who: officer, expect: 403 });
await call('accessSyncPause', { who: syncOwner, expect: 409 });
await call('accessSyncResume', { who: syncOwner, expect: 409 });
await call('accessSyncRestore', { who: officer, body: { accessEmail: 'marcus.access@example.org' }, expect: 403 });
await call('accessSyncRestore', { who: directorA, body: { accessEmail: 'marcus.access@example.org' }, expect: 409 });
must(syncStatus.json.takeOver === null, 'no take-over without the sync', syncStatus.json);
// The owner take-over: owners only, and with the sync off it refuses without touching Cloudflare.
const takeOverBody = { emails: ['stranger@example.org'], fingerprint: 'x' };
await call('accessSyncTakeOverPreview', { who: directorA, body: takeOverBody, expect: 403 });
await call('accessSyncTakeOverPreview', { who: syncOwner, body: takeOverBody, expect: 409 });
await call('accessSyncTakeOver', { who: directorA, body: { ...takeOverBody, previewFingerprint: 'p', confirm: 'take over 1' }, expect: 403 });
await call('accessSyncTakeOver', { who: syncOwner, body: { ...takeOverBody, previewFingerprint: 'p', confirm: 'take over 1' }, expect: 409 });
await call('accessSyncRelease', { who: directorA, body: { accessEmail: 'stranger@example.org' }, expect: 403 });
await call('accessSyncRelease', { who: syncOwner, body: { accessEmail: 'stranger@example.org' }, expect: 409 });
await call('invitesList', { who: officer, expect: 403 });
await call('inviteUpdate', { who: officer, params: { id: invited.json.invite.id }, body: { name: 'x' }, expect: 403 });
const edited = await call('inviteUpdate', { who: directorA, params: { id: invited.json.invite.id }, body: { name: 'New officer (fixed)', subteamIds: ['team-build'] } });
must(edited.json.invite.name === 'New officer (fixed)' && edited.json.invite.subteams.map((t) => t.id).join() === 'team-build', 'invite details edited', edited.json.invite);
await call('inviteRevoke', { who: directorA, params: { id: dmLess.json.invite.id } });
const officersOfficer = await call('officersList', { who: officer });
must(officersOfficer.json.officers.every((o) => o.phone === undefined), 'officers never see phone');
must((await call('officersList', { who: directorA })).json.officers.some((o) => typeof o.phone === 'string'), 'people with Edit officers see phone');
await call('officerDetail', { who: officer, params: { id: 'user-ava' } });
const activity = await call('officerActivity', { who: officer, params: { id: 'user-priya' } });
must(activity.json.stats.openDesign >= 1 && activity.json.items.some((i) => i.kind === 'design'), 'person activity lists the design requests an officer requested', activity.json);
must(activity.json.stopsBots === undefined && Array.isArray((await call('officerActivity', { who: directorA, params: { id: 'user-priya' } })).json.stopsBots), 'only people who can turn an account off see which bots stop with it');
await call('officerUpdate', { who: directorA, params: { id: 'user-marcus' }, body: { subteamIds: ['team-events', 'team-build'], title: 'Events crew' } });
await call('officerUpdate', { who: officer, params: { id: 'user-marcus' }, body: { title: 'x' }, expect: 403 });
// A former officer: off every team with the account off, until "Make officer again" gives them a team.
const formerDraft = (await call('meetingNoteCreate', { who: sessionFor('user-marcus'), body: {
  title: 'Unlisted draft', startsAt: new Date().toISOString(), kind: 'written', attendeeIds: [], items: [],
} })).json.meeting;
const formerParams = { id: formerDraft.id };
await call('formerMeetingDelete', { who: syncOwner, params: formerParams, expect: 404 });
const seenTeams = { subteamIds: ['team-events', 'team-build'], active: true, isOwner: false };
await call('officerMakeFormer', { who: officer, params: { id: 'user-marcus' }, body: seenTeams, expect: 403 });
await call('officerMakeFormer', { who: directorA, params: { id: 'user-marcus' }, body: { ...seenTeams, subteamIds: ['team-events'] }, expect: 409 });
const madeFormer = (await call('officerMakeFormer', { who: directorA, params: { id: 'user-marcus' }, body: seenTeams })).json.officer;
await call('formerMeetingNotes', { who: directorA, expect: 403 });
await call('formerMeetingDelete', { who: directorA, params: formerParams, expect: 403 });
const formerNotes = (await call('formerMeetingNotes', { who: syncOwner })).json.items;
must(formerNotes.some((m) => m.id === formerDraft.id && m.status === 'draft'), 'owner can identify a former officer draft');
await call('formerMeetingDelete', { who: syncOwner, params: formerParams });
must(!madeFormer.active && madeFormer.subteams.length === 0 && madeFormer.former.subteams.length === 2, 'a former officer has no team and no account', madeFormer);
must((await call('adminUsers', { who: directorA })).json.users.find((u) => u.id === 'user-marcus').former === true, 'Accounts says who is a former officer');
const formerList = (await call('officersList', { who: directorA })).json.formerPeople;
must(formerList.some((p) => p.reason === 'former' && p.accounts.join() === 'user-marcus'), 'the list says why somebody is a former officer', formerList);
must((await call('officersList', { who: officer })).json.formerPeople === undefined, 'officers do not get the former officers');
await call('adminUserUpdate', { who: directorA, params: { id: 'user-marcus' }, body: { active: true }, expect: 409 });
await call('officerMakeAgain', { who: officer, params: { id: 'user-marcus' }, body: { subteamIds: ['team-events'] }, expect: 403 });
await call('officerMakeAgain', { who: directorA, params: { id: 'user-marcus' }, body: { subteamIds: [] }, expect: 400 });
const madeAgain = (await call('officerMakeAgain', { who: directorA, params: { id: 'user-marcus' }, body: { subteamIds: ['team-events', 'team-build'] } })).json.officer;
must(madeAgain.active && madeAgain.subteams.length === 2 && madeAgain.former === undefined, 'an officer again', madeAgain);
await call('officerMakeAgain', { who: directorA, params: { id: 'user-marcus' }, body: { subteamIds: ['team-events'] }, expect: 409 });
await call('profileGet', { who: officer });
await call('profilePut', { who: officer, body: { phone: '+1 206 555 0199', birthday: '04-21', pronouns: 'she/her' } });
await call('profilePut', { who: officer, body: { phone: '1', birthday: '2004-04-21' }, expect: 400 });
// Accept the invite the way sign-in does, then walk onboarding.
db.prepare(`INSERT INTO users (id, discord_id, name, role, active, created_at, updated_at) VALUES ('user-invitee', '100000000000000088', 'New officer', 'officer', 1, ?, ?)`).run(Date.now(), Date.now());
db.prepare(`UPDATE invites SET accepted_at = ?, user_id = 'user-invitee' WHERE id = ?`).run(Date.now(), invited.json.invite.id);
const invitee = sessionFor('user-invitee');
must((await call('me', { who: invitee })).json.onboarding?.step === 1, 'invitee starts onboarding');
await call('onboardingSave', { who: invitee, body: { step: 3 } });
await call('onboardingComplete', { who: invitee, expect: 409 });
await call('profilePut', { who: invitee, body: { phone: '+1 206 555 0123', birthday: '12-01' } });
await call('calendarFeed', { who: invitee, query: { start: '2026-11-01', end: '2026-12-01' }, expect: 403 });
await call('calendarFeed', { who: officer, query: { start: '2026-11-01', end: '2026-12-01' } });
await call('calendarWidgetGet', { who: invitee });
await call('calendarWidgetPut', { who: invitee, body: { view: 'month', colourBy: 'source', showWeekends: true, sources: [] } });
await call('calendarWidgetPut', { who: invitee, body: { view: 'week', colourBy: 'source', showWeekends: false, events: true, design: true } });
await call('calendarGet', { who: invitee });
must((await call('calendarPut', { who: invitee, body: { calendarEmail: 'invitee.cal@example.org' } })).json.effectiveEmail === 'invitee.cal@example.org', 'calendar email is used for invitations');
await call('calendarPut', { who: invitee, body: { calendarEmail: null } });
await call('calendarPut', { who: invitee, body: { mode: 'google' }, expect: 400 });
await call('calendarPut', { who: invitee, body: { mode: 'calendar' }, expect: 409 }); // ORG_CALENDAR_PERSONAL_MODE is off
await call('onboardingComplete', { who: invitee });
must((await call('me', { who: invitee })).json.onboarding === null, 'onboarding done');
await call('adminUserUpdate', { who: officer, params:{id:'user-priya'}, body:{title:'Changed'}, expect:403 });
await call('adminUserUpdate', { who: syncOwner, params:{id:createdB.json.user.id}, body:{title:'Team coordinator'} });

// Design requests: board, designer flow, requester-only approval, files, prefill from an event.
const designer = sessionFor('user-riley');
const designBoard = await call('designRequestsList', { who: officer });
must(designBoard.json.designers.some((d) => d.id === 'user-riley'), 'the seeded designer is on the board', designBoard.json.designers);
const designDraft = await call('designRequestDraftFromEvent', { who: officer, params: { id: eventId } });
const dr = await call('designRequestCreate', { who: officer, body: { title: 'Contract check poster', type: 'poster', formats: 'A3 PDF', dueDate: '2026-12-01', urgency: 'high', brief: 'Exercise the board', references: 'Fall template', eventId, program: null } });
const drId = dr.json.request.id;
await call('designRequestDetail', { who: designer, params: { id: drId } });
await call('designRequestUpdate', { who: officer, params: { id: drId }, body: { title: 'Contract check poster v2', program: 'Officer program' } });
await call('designRequestMove', { who: officer, params: { id: drId }, body: { stage: 'accepted' }, expect: 403 });
await call('designRequestAssign', { who: designer, params: { id: drId }, body: { assigneeId: 'user-riley' } });
await call('designRequestMove', { who: designer, params: { id: drId }, body: { stage: 'in-review' } });
await call('designRequestComment', { who: designer, params: { id: drId }, body: { body: 'Ready for your review.' } });
const designFile = new FormData();
designFile.set('kind', 'review');
designFile.set('file', new Blob(['%PDF-1.4\n% design proof\n'], { type: 'application/pdf' }), 'proof.pdf');
const uploaded = await call('designRequestUpload', { who: designer, params: { id: drId }, form: designFile });
await call('designFileDownload', { who: officer, params: { id: uploaded.json.request.files[0].id } });
await call('designRequestApprove', { who: directorA, params: { id: drId }, expect: 403 });
const deliveredReq = await call('designRequestApprove', { who: officer, params: { id: drId } });
must(deliveredReq.json.request.stage === 'delivered', 'requester approval delivers', deliveredReq.json.request.stage);
const fromEvent = await call('designRequestCreateFromEvent', { who: officer, params: { id: eventId }, body: { type: 'social' } });
must(fromEvent.json.request.event?.id === eventId && fromEvent.json.request.title === designDraft.json.draft.title, 'event prefill creates a linked request');
await call('designRequestDelete', { who: officer, params: { id: fromEvent.json.request.id } });
must(Array.isArray(designBoard.json.upcomingEvents), 'the board lists upcoming events');
await call('eventDesignNeed', { who: officer, params: { id: eventId }, body: { designNeed: 'needed' } });
const skipped = await call('eventDesignNeed', { who: syncOwner, params: { id: eventId }, body: { designNeed: 'not_needed' } });
must(skipped.json.event.designNeed === 'not_needed', 'an owner marks an event as not needing design', skipped.json.event);

// Membership mirror and disconnected Cloudflare. Remote writes are fake-server tested in Go.
const member = {person_id:'contract-member',first_name:'Ada',last_name:'Member',preferred_name:null,uw_email:'ada@uw.example',cs_email:null,personal_email:null,major:'CS',grad_year:'2028',campus:'Seattle',pronouns:null,demographics:null,join_date:'2026-10-31',agreed_to_membership_agreement:1,has_been_cseed_officer:0};
db.prepare('INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,major,grad_year,campus,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,?,?,?,?,?)').run(member.person_id,member.first_name,member.last_name,member.uw_email,member.major,member.grad_year,member.campus,member.join_date,0,JSON.stringify(member));
await call('membersList',{who:officer,query:{q:'Ada',limit:'50',offset:'0'}});
await call('memberDetail',{who:officer,params:{id:member.person_id}});
const unlinkedPage = await call('personProfile',{who:officer,params:{id:member.person_id}});
must(unlinkedPage.json.discord?.length === 0, 'a member without a Discord account', unlinkedPage.json);
db.prepare('INSERT INTO member_discord(discord_id,person_id,username) VALUES(?,?,?)').run('100000000000000061',member.person_id,'ada.member');
const linkedPage = await call('personProfile',{who:officer,params:{id:member.person_id}});
must(linkedPage.json.discord?.[0]?.id === '100000000000000061', "a member's Discord account", linkedPage.json);
await call('memberUpdate',{who:directorA,params:{id:member.person_id},body:{major:'Math',auditNote:'Correction'},expect:503});
await call('memberUpdate',{who:officer,params:{id:member.person_id},body:{major:'Math',auditNote:'Correction'},expect:403});
await call('membersExport',{who:directorA,csv:true});
// The same person twice: any officer sees the pair, and Edit officers says they are two people.
const secondAda = {...member,person_id:'contract-twin',uw_email:'ada.member@uw.example'};
db.prepare('INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,0,?)').run(secondAda.person_id,secondAda.first_name,secondAda.last_name,secondAda.uw_email,secondAda.join_date,JSON.stringify(secondAda));
const doubles = await call('duplicatesList',{who:officer});
must(doubles.json.total === 1 && doubles.json.items[0].reason === 'name', 'two records with one name are listed', doubles.json);
const apart = {personIds:doubles.json.items[0].people.map((p) => p.id),fingerprint:doubles.json.items[0].fingerprint};
await call('duplicateDismiss',{who:officer,body:apart,expect:403});
await call('duplicateDismiss',{who:directorA,body:{...apart,fingerprint:'old'},expect:409});
const keptApart = await call('duplicateDismiss',{who:directorA,body:apart});
must((await call('duplicatesList',{who:officer})).json.total === 0, 'an answered pair is not listed again');
await call('duplicateDismissUndo',{who:officer,body:keptApart.json,expect:403});
await call('duplicateDismissUndo',{who:directorA,body:keptApart.json});
await call('duplicateDismissUndo',{who:directorA,body:keptApart.json,expect:409});
must((await call('duplicatesList',{who:officer})).json.total === 1, 'Undo lists the pair again');
// An officer linked to a member by hand: Edit officers sees both sides first, and Unlink ends it.
const toLink = {userId:'user-priya',memberId:secondAda.person_id};
await call('officerLinkPreview',{who:officer,query:toLink,expect:403});
const bothSides = await call('officerLinkPreview',{who:directorA,query:toLink});
must(bothSides.json.remove === 'stays' && bothSides.json.link === null, 'Remove leaves an account on that has no email of the member', bothSides.json);
const linkThem = {...toLink,fingerprint:bothSides.json.fingerprint};
await call('officerLink',{who:officer,body:linkThem,expect:403});
await call('officerLink',{who:directorA,body:{...linkThem,fingerprint:'old'},expect:409});
const linkedOfficer = await call('officerLink',{who:directorA,body:linkThem});
must((await call('membersList',{who:officer,query:{q:'Ada'}})).json.officers.find((o) => o.id === 'user-priya')?.memberId === secondAda.person_id, 'a linked officer is on the line of the member');
await call('officerLinkPreview',{who:directorA,query:toLink,expect:409});
await call('officerLinkCurrent',{who:officer,query:{userId:'user-priya'},expect:403});
must((await call('officerLinkCurrent',{who:directorA,query:{userId:'user-priya'}})).json.link?.revision === linkedOfficer.json.revision, 'the link an account has can always be read');
const unlinkThem = {userId:'user-priya',revision:linkedOfficer.json.revision};
await call('officerUnlink',{who:officer,body:unlinkThem,expect:403});
await call('officerUnlink',{who:directorA,body:unlinkThem});
await call('officerUnlink',{who:directorA,body:unlinkThem,expect:409});
// The officer and a member with one name are a pair too, and a paused link waits for a decision.
const [priyaFirst, priyaLast] = db.prepare("SELECT name FROM users WHERE id='user-priya'").get().name.split(' ');
db.prepare('UPDATE members_mirror SET first_name=?,last_name=?,record_json=? WHERE person_id=?').run(priyaFirst,priyaLast,JSON.stringify({...secondAda,first_name:priyaFirst,last_name:priyaLast}),secondAda.person_id);
const mixed = (await call('duplicatesList',{who:officer})).json.items.find((i) => i.people.some((p) => p.kind === 'officer'));
must(mixed?.people[0].id === 'user-priya' && mixed.people[1].kind === 'member', 'an officer and a member with one name are listed', mixed);
const mixedApart = {kind:'officer_member',personIds:mixed.people.map((p) => p.id),fingerprint:mixed.fingerprint};
await call('duplicateDismiss',{who:officer,body:mixedApart,expect:403});
await call('duplicateDismiss',{who:directorA,body:{...mixedApart,kind:'members'},expect:409});
await call('duplicateDismissUndo',{who:directorA,body:(await call('duplicateDismiss',{who:directorA,body:mixedApart})).json});
await call('officerLinksList',{who:officer,expect:403});
must((await call('officerLinksList',{who:directorA})).json.paused.length === 0, 'no link waits');
const twoSides = await call('officerLinkPreview',{who:directorA,query:toLink});
await call('officerLink',{who:directorA,body:{...toLink,fingerprint:twoSides.json.fingerprint}});
db.prepare("UPDATE officer_links SET paused='returned',paused_at=?").run(Date.now());
const pausedLinks = (await call('officerLinksList',{who:directorA})).json.paused;
must(pausedLinks.length === 1 && pausedLinks[0].link.paused === 'returned', 'a paused link waits', pausedLinks);
await call('officerUnlink',{who:directorA,body:{userId:'user-priya',revision:pausedLinks[0].link.revision}});
db.prepare('DELETE FROM members_mirror WHERE person_id=?').run(secondAda.person_id);
// Member admin: D1 isn't connected here, so Remove, Undo and Delete stop before changing anything.
for (const [name, body] of [['memberRemove', {}], ['memberRestore', {}], ['memberDeletePreview'], ['memberDelete', {confirmName:'Ada Member',fingerprint:'none'}]]) {
  await call(name,{who:syncOwner,params:{id:member.person_id},body,expect:503});
  await call(name,{who:officer,params:{id:member.person_id},body,expect:403});
}
// Merging two members, too.
for (const [name, body] of [['memberMergePreview', {extraId:'contract-other',take:[]}], ['memberMerge', {extraId:'contract-other',take:['major'],fingerprint:'none'}], ['memberMergeUndoPreview'], ['memberMergeUndo', {fingerprint:'none'}]]) {
  await call(name,{who:syncOwner,params:{id:member.person_id},body,expect:503});
  await call(name,{who:officer,params:{id:member.person_id},body,expect:403});
}
// There is no merge here to settle.
for (const name of ['memberMergeFound', 'memberMergeLookAgain']) {
  await call(name,{who:syncOwner,params:{id:member.person_id},expect:name === 'memberMergeFound' ? 404 : 503});
  await call(name,{who:officer,params:{id:member.person_id},expect:403});
}
for (const name of ['memberFormerMark', 'memberFormerClear']) {
  await call(name,{who:syncOwner,params:{id:member.person_id},expect:503});
  await call(name,{who:officer,params:{id:member.person_id},expect:403});
}
await call('memberAlumMark',{who:officer,params:{id:member.person_id},body:{},expect:403});
const alumMark = await call('memberAlumMark',{who:syncOwner,params:{id:member.person_id},body:{note:'Mentor next year'}});
must(alumMark.json.potentialAlum?.note === 'Mentor next year', 'the mark comes back', alumMark.json);
// A member removed yesterday: on the Show removed list and in the drawer, not in the directory.
db.prepare('INSERT INTO member_status(person_id,state,removed_at,removed_by,undo_until,snapshot_json) VALUES(?,?,?,?,?,?)').run('contract-removed','removed',Date.now()-864e5,null,Date.now()+29*864e5,JSON.stringify({person:{...member,person_id:'contract-removed'},submissions:[]}));
const removedList = await call('membersList',{who:syncOwner,query:{removed:'yes'}});
must(removedList.json.items.length === 1 && removedList.json.removals[0]?.personId === 'contract-removed' && removedList.json.potentialAlums.includes(member.person_id), 'removed members are listed with their removal', removedList.json);
const removedDetail = await call('memberDetail',{who:syncOwner,params:{id:'contract-removed'}});
must(removedDetail.json.removal?.access.state === 'none', 'a member with no officer account has no access to revoke', removedDetail.json);
await call('memberDetail',{who:officer,params:{id:'contract-removed'},expect:404});
const removedPage = await call('personProfile',{who:syncOwner,params:{id:'contract-removed'}});
must(removedPage.json.kind === 'removed' && removedPage.json.discord === null, 'a removed member has a page', removedPage.json);
await call('personProfile',{who:officer,params:{id:'contract-removed'},expect:404});
must(Array.isArray(removedDetail.json.removal.accounts) && removedDetail.json.removal.registeredAgainOn === null && removedDetail.json.removal.mismatch === null, 'a removal names its accounts and any newer registration', removedDetail.json);
// Past the 30 days only the ID is left, and one that Cloudflare never confirmed is pointed out.
db.prepare('INSERT INTO member_status(person_id,state,removed_at,removed_by,undo_until,snapshot_json) VALUES(?,?,?,?,?,?)').run('contract-expired','expired',Date.now()-31*864e5,null,Date.now()-864e5,'{}');
db.prepare('INSERT INTO member_status(person_id,state,removed_at,removed_by,undo_until,snapshot_json) VALUES(?,?,?,?,?,?)').run('contract-unfinished','removing',Date.now()-36e5,null,Date.now()+29*864e5,JSON.stringify({person:{...member,person_id:'contract-unfinished'},submissions:[]}));
// Undone, and then a late delete took their rows in Cloudflare.
db.prepare('INSERT INTO member_status(person_id,state,removed_at,removed_by,undo_until,snapshot_json,unanswered_at,mismatch) VALUES(?,?,?,?,?,?,?,?)').run('contract-undone','restored',Date.now()-36e5,null,Date.now()+29*864e5,JSON.stringify({person:{...member,person_id:'contract-undone'},submissions:[]}),Date.now()-36e5,'gone');
const pastList = await call('membersList',{who:syncOwner,query:{removed:'yes'}});
must(pastList.json.pastRemovals.length === 1 && pastList.json.pastRemovals[0].personId === 'contract-expired' && pastList.json.pastRemovals[0].name === null && pastList.json.unfinishedRemovals === 2, 'expired and unfinished removals are listed', pastList.json);
must(pastList.json.removals.some((r) => r.state === 'restored' && r.mismatch === 'gone'), 'an undo that did not last is listed', pastList.json);
await call('memberRestore',{who:syncOwner,params:{id:'contract-expired'},body:{},expect:503});
db.prepare('DELETE FROM member_status WHERE person_id IN (?,?,?)').run('contract-expired','contract-unfinished','contract-undone');
await call('membersList',{who:officer,query:{removed:'yes'},expect:403});
await call('memberAlumClear',{who:syncOwner,params:{id:member.person_id}});
await call('cloudflareWidgets',{who:officer});
await call('cloudflareSync',{who:directorA});
await call('cloudflareSync',{who:officer,expect:403});

// Speakers CRM: all writes as an officer, dated outreach independent of profile edits.
const contact = await call('contactCreate', { who: officer, body: { name: 'Contract speaker', org: 'CSEED example', types: ['mentor', 'speaker'], topics: ['Climate tech'], eventIds: [eventId] } });
const contactParams = { id: contact.json.contact.id };
must(contact.json.contact.types.join() === 'speaker,mentor', 'a contact has its types in their order', contact.json.contact);
must((await call('contactsList', { who: officer, query: { q: 'contract', type: 'mentor', topic: 'Climate tech' } })).json.items.length === 1, 'the type filter finds a contact with several types');
await call('contactsList', { who: officer, query: { type: 'both' }, expect: 400 });
// Contact types: made, recolored and deleted by an officer. Deleting one only takes the tag off.
{
  const { type } = (await call('contactTypeCreate', { who: officer, body: { name: ' Contract donor ', hue: 'pink' } })).json;
  const params = { id: type.id };
  must(type.name === 'Contract donor' && !type.builtin && type.contacts === 0, 'a new contact type', type);
  await call('contactTypeCreate', { who: officer, body: { name: 'contract DONOR', hue: 'blue' }, expect: 409 });
  await call('contactTypeCreate', { who: officer, body: { name: 'x'.repeat(41), hue: 'blue' }, expect: 400 });
  await call('contactTypeCreate', { who: officer, body: { name: 'Contract other', hue: '#ff0000' }, expect: 400 });
  for (const hue of TAG_HUES) await call('contactTypeUpdate', { who: officer, params, body: { hue } });
  await call('contactTypeUpdate', { who: officer, params: { id: 'missing' }, body: { name: 'Nobody' }, expect: 404 });
  await call('contactUpdate', { who: officer, params: contactParams, body: { types: [type.id, 'speaker'] } });
  await call('contactUpdate', { who: officer, params: contactParams, body: { types: ['missing'] }, expect: 400 });
  const types = (await call('contactTypesList', { who: officer })).json.items;
  must(types.map((t) => t.id).join() === ['speaker', 'mentor', 'club_support', type.id].join() && types[3].contacts === 1, 'contact types come in order, with their contacts', types);
  await call('contactTypeDelete', { who: officer, params: { id: 'mentor' }, expect: 409 });
  await call('contactTypeDelete', { who: officer, params });
  must((await call('contactDetail', { who: officer, params: contactParams })).json.contact.types.join() === 'speaker', 'deleting a type keeps its contacts');
}
await call('contactDetail', { who: officer, params: contactParams });
await call('contactUpdate', { who: officer, params: contactParams, body: { notes: 'General context', email: 'speaker@example.org' } });
await call('contactOutreachCreate', { who: officer, params: contactParams, body: { date: '2026-10-30T12:00:00-07:00', channel: 'email', outcome: 'interested', note: 'Send the outline' } });
const backdated = await call('contactOutreachCreate', { who: directorA, params: contactParams, body: { date: '2026-10-29T12:00:00Z', channel: 'linkedin', outcome: 'awaiting_reply' } });
must(backdated.json.contact.lastOutreach.officerId === 'user-priya', 'backdated outreach does not replace latest contact');
await call('search', { who: officer, query: { q: 'Contract speaker' } });
await call('contactCreate', { who: officer, body: { name: '', types: ['speaker'] }, expect: 400 });
await call('contactUpdate', { who: officer, params: contactParams, body: { eventIds: ['missing'] }, expect: 400 });
await call('contactDelete', { who: officer, params: contactParams });
await call('contactDetail', { who: officer, params: contactParams, expect: 404 });

// Meeting notes: a draft is its writer's alone, sharing adds each event's part, and only the writer can take it back.
{
  const body = { title: 'Contract check meeting notes', startsAt: '2026-11-21T18:00:00-08:00', kind: 'in_person', attendeeIds: ['user-priya'], items: [{ kind: 'decision', certainty: 'decided', text: 'Contract check decision', eventIds: [eventId] }] };
  const made = (await call('meetingNoteCreate', { who: officer, body })).json.meeting;
  const params = { id: made.id };
  const step = async () => { const { version, preview } = (await call('meetingNoteParts', { who: officer, params })).json; return { version, preview }; };
  await call('meetingNotes', { who: officer, query: { limit: '5' } });
  await call('meetingNoteCreate', { who: officer, body: { ...body, title: '' }, expect: 400 });
  await call('meetingNotes', { expect: 401 });
  await call('meetingNotes', { who: agent, expect: 401 });
  await call('meetingNote', { who: leadership, params, expect: 404 }); // an owner reads no one else's draft
  await call('meetingNoteShare', { who: leadership, params, body: { version: 1, preview: '' }, expect: 404 });
  const saved = (await call('meetingNoteSave', { who: officer, params, body: { ...body, summary: 'Saved', version: made.version } })).json.meeting;
  await call('meetingNoteSave', { who: officer, params, body: { ...body, version: made.version }, expect: 409 });
  await call('meetingNoteShare', { who: officer, params, body: { version: saved.version, preview: 'stale' }, expect: 409 });
  await call('meetingNoteShare', { who: officer, params, body: await step() });
  await call('meetingNote', { who: leadership, params });
  await call('search', { who: leadership, query: { q: 'Contract check meeting notes' } });
  const listed = (await call('meetingNoteEvents', { who: leadership })).json.events.find((e) => e.event.id === eventId);
  must(listed?.decision?.text === 'Contract check decision', 'the events list has the shared decision', listed);
  await call('meetingNotePrivate', { who: leadership, params, body: { version: saved.version, preview: '' }, expect: 403 });
  await call('meetingNotePrivate', { who: officer, params, body: await step() });
  await call('meetingNote', { who: leadership, params, expect: 404 });
  await call('meetingNoteDelete', { who: officer, params, body: await step() });
  await call('meetingNote', { who: officer, params, expect: 404 });
}

// Buildspace + Launchpad: project membership, manual history, scoped and replay-safe Discord ingestion.
await call('buildspaceList', { who: officer });
await call('buildspaceList', { expect: 401 });
await call('buildspaceProjectSave', {who: officer, params: {id: 'contract-buildspace'}, body: {
 name: 'Contract garden', description: 'A campus garden prototype', track: 'Hardware', stage: 'Building', links: ['https://example.org/garden'], mentorIds: ['bs-mentor-jordan'],
}});
await call('buildspacePersonSave', {who: officer, params: {id: 'contract-builder'}, body: {
 name: 'Contract builder', projectId: 'contract-buildspace', joinedOn: today, memberId: null, discordId: '123456789012345678',
}});
await call('buildspaceActivityCreate', {who: officer, body: {projectId: 'contract-buildspace', personId: 'contract-builder', kind: 'request', date: today, body: 'Need a sensor', status: 'open'}});
let bs = await call('buildspaceList', {who: officer});
const bsRequest = bs.json.activity.find(a => a.body === 'Need a sensor');
await call('buildspaceActivityResolve', {who: officer, params: {id: bsRequest.id}});
const bsToken = await call('adminTokenCreate', {who: directorA, body: {name: 'Buildspace + Launchpad bot', scopes: ['ingest:buildspace'], expiresInDays: 30}});
const bsWho = {bearer: bsToken.json.plaintext};
const bsUpdate = {discordId: '123456789012345678', externalId: 'contract-discord-message-1', kind: 'weekly', date: today, body: 'First working prototype', status: 'on-track'};
const bsIngested = await call('buildspaceIngest', {who: bsWho, body: bsUpdate});
must(bsIngested.json.week.start <= today && today <= bsIngested.json.week.due, 'Ingest reports the check-in week containing its date');
await call('buildspaceIngest', {who: bsWho, body: bsUpdate});
await call('buildspaceIngest', {who: bsWho, body: {...bsUpdate, body: 'Conflicting replay'}, expect: 409});
await call('buildspaceIngest', {who: officer, body: bsUpdate, expect: 401});
bs = await call('buildspaceList', {who: officer});
must(bs.json.activity.filter(a => a.externalId === bsUpdate.externalId).length === 1, 'Discord retries do not duplicate check-ins');
await call('adminTokenRevoke', {who: directorA, params: {id: bsToken.json.token.id}});
await call('buildspaceIngest', {who: bsWho, body: bsUpdate, expect: 401});

// The Discord bot's role list requires its own scope. Reads update the token's last use at most every five minutes.
const rolesToken = await call('adminTokenCreate', {who: directorA, body: {name: 'Discord roles', scopes: ['bot:launchpad-roles'], expiresInDays: 30}});
const rolesWho = {bearer: rolesToken.json.plaintext};
await call('adminTokenCreate', {who: directorA, body: {name: 'Mixed', scopes: ['bot:launchpad-roles', 'ingest:luma']}, expect: 400});
const lpRoles = await call('launchpadRoles', {who: rolesWho});
must(lpRoles.json.roles.some(r => r.kind === 'builder') && lpRoles.json.roles.some(r => r.kind === 'mentor'), 'The role list has the seeded builder and mentor');
// Both bots' sign of life, with what the dashboard doesn't know in it, and Settings > Bots.
{
 const status = {version: '1.0.0', startedAt: '2026-12-27T18:00:00Z', practiceMode: false, checks: [{name: 'discord', ok: true}, {name: 'model', ok: false}]};
 const bots = async () => Object.fromEntries((await call('settingsBots', {who: directorA})).json.bots.map(b => [b.bot, b]));
 must((await bots()).public.state === 'never', 'a bot that never called');
 const said = (await call('botStatus', {who: rolesWho, body: {...status, newer: 'x', checks: status.checks.map(c => ({...c, newer: 1}))}})).json;
 must(JSON.stringify(said.features) === '["launchpad-roles","dobby","settings","officers-check","meeting-guests","meeting-notes"]' && said.key.expiresAt === rolesToken.json.token.expiresAt, 'what the dashboard tells a bot', said);
 const now = await bots();
 must(now.public.state === 'degraded' && now.public.keyId === rolesToken.json.token.id && now.public.keys.find(k => k.id === now.public.keyId).lastUsedAt, 'the bot is in Settings, with its key in use', now.public);
 await call('botStatus', {who: rolesWho, body: {...status, version: 'v'.repeat(51)}, expect: 400});
 await call('botStatus', {body: status, expect: 401});
 await call('botStatus', {who: officer, body: status, expect: 401});
 await call('settingsBots', {who: officer, expect: 403});
 await call('settingsBots', {expect: 401});
}
await call('launchpadRoles', {expect: 401});
await call('launchpadRoles', {who: officer, expect: 401});
await call('buildspaceIngest', {who: rolesWho, body: bsUpdate, expect: 403});
const lumaOnly = await call('adminTokenCreate', {who: directorA, body: {name: 'Another scope', scopes: ['ingest:luma'], expiresInDays: 30}});
await call('launchpadRoles', {who: {bearer: lumaOnly.json.plaintext}, expect: 403});
await call('botStatus', {who: {bearer: lumaOnly.json.plaintext}, body: {version: '1', startedAt: '2026-12-27T18:00:00Z', checks: []}, expect: 403});
await call('adminTokenRevoke', {who: directorA, params: {id: lumaOnly.json.token.id}});
await call('adminTokenRevoke', {who: directorA, params: {id: rolesToken.json.token.id}});
await call('launchpadRoles', {who: rolesWho, expect: 401});

// The check-in due day is an audited setting that needs Organization settings.
await call('buildspaceSchedulePut', {who: officer, body: {dueWeekday: 3}, expect: 403});
await call('buildspaceSchedulePut', {who: syncOwner, body: {dueWeekday: 3, dueTime: '25:00'}, expect: 400});
const bsSchedule = await call('buildspaceSchedulePut', {who: syncOwner, body: {dueWeekday: 3, dueTime: '18:00'}});
must(bsSchedule.json.pending?.dueWeekday === 3 && bsSchedule.json.pending.effectiveFrom > bsSchedule.json.week.due, 'A due-day change starts after the current week');
const bsReverted = await call('buildspaceSchedulePut', {who: syncOwner, body: {dueWeekday: bsSchedule.json.current.dueWeekday, dueTime: bsSchedule.json.current.dueTime}});
must(bsReverted.json.pending === null, 'Choosing the current due day cancels a pending change');

// Launchpad cohorts, invites, roster, auto-assign, archive and the builder/mentor portal
// (docs/launchpad-cohorts.md). Portal sessions use their own table and cookie.
function portalSessionFor(accountId) {
  const token = randomBytes(32).toString('base64url');
  const id = createHash('sha256').update(token).digest('hex');
  db.prepare('INSERT INTO buildspace_launchpad_sessions (id, account_id, expires_at, created_at, user_agent) VALUES (?, ?, ?, ?, ?)').run(id, accountId, Date.now() + 864e5, Date.now(), 'contract-check');
  return { cookie: `cseed_launchpad=${token}` };
}
const lpList = await call('buildspaceList', {who: officer, query: {cohort: 'cohort-fall-2026', archived: '1'}});
must(lpList.json.cohortId === 'cohort-fall-2026' && lpList.json.cohorts.length >= 2, 'register is scoped to a cohort');
await call('buildspaceList', {who: officer, query: {cohort: 'missing'}, expect: 404});
await call('launchpadCohortCreate', {who: officer, body: {name: 'Contract cohort', startsOn: '2027-01-04'}, expect: 403});
const lpCohort = await call('launchpadCohortCreate', {who: directorA, body: {name: 'Contract cohort', startsOn: '2027-01-04', endsOn: '2027-03-19'}});
const lpCohortId = lpCohort.json.cohort.id;
await call('launchpadCohortCreate', {who: directorA, body: {name: 'Contract cohort', startsOn: '2027-01-04'}, expect: 409});
await call('launchpadCohortUpdate', {who: directorA, params: {id: lpCohortId}, body: {name: 'Contract cohort (winter)', endsOn: null}});
const lpInvites = await call('launchpadInvite', {who: directorA, params: {id: lpCohortId}, body: {invites: [{email: 'one@uw.example', name: 'One'}, {email: 'ONE@uw.example'}, {email: 'two@uw.example'}], method: 'link'}});
must(lpInvites.json.accounts.length === 2 && lpInvites.json.links.length === 2 && lpInvites.json.skipped[0]?.reason === 'duplicate', 'bulk invites dedupe and return links');
const lpTwo = lpInvites.json.accounts.find(a => a.email === 'two@uw.example');
await call('launchpadInvite', {who: directorA, params: {id: lpCohortId}, body: {invites: [{email: 'bad'}]}, expect: 400});
const lpToken = new URL(lpInvites.json.links[0].url).searchParams.get('token');
const lpPreview = await call('portalInvitePreview', {query: {token: lpToken}});
must(lpPreview.json.valid === true && lpPreview.json.cohortName === 'Contract cohort (winter)', 'invite preview');
// The seed's invite expires on a fixed date (a year after the sample data's), so renew it first.
db.prepare("UPDATE buildspace_launchpad_accounts SET invite_expires_at=? WHERE id='lp-invite-sky'").run(Date.now() + 864e5);
const lpSeeded = await call('portalInvitePreview', {query: {token: 'demo-launchpad-invite-sky'}});
must(lpSeeded.json.valid === true && lpSeeded.json.kind === 'builder', 'seeded demo invite is valid');
await call('portalInvitePreview', {query: {token: 'no-such-token'}});
await call('launchpadAccountResend', {who: directorA, params: {id: lpTwo.id}});
await call('launchpadAccountDisable', {who: officer, params: {id: lpTwo.id}, expect: 403});
await call('launchpadAccountDisable', {who: directorA, params: {id: lpTwo.id}});
await call('launchpadAccountEnable', {who: directorA, params: {id: lpTwo.id}});
await call('launchpadAccountRevoke', {who: directorA, params: {id: lpTwo.id}});
await call('launchpadCohortDelete', {who: directorA, params: {id: lpCohortId}, expect: 409});
const lpOne = lpInvites.json.accounts.find(a => a.email === 'one@uw.example');
await call('launchpadAccountRevoke', {who: directorA, params: {id: lpOne.id}});
await call('launchpadCohortDelete', {who: directorA, params: {id: lpCohortId}});
const lpMentorInvite = await call('launchpadMentorInvite', {who: directorA, params: {contactId: 'bs-mentor-jordan'}, body: {method: 'both'}});
must(lpMentorInvite.json.link && lpMentorInvite.json.account.kind === 'mentor', 'mentor invite');
await call('launchpadMentorInvite', {who: officer, params: {contactId: 'bs-mentor-amara'}, body: {}, expect: 403});
await call('launchpadMentorSettings', {who: directorA, params: {contactId: 'bs-mentor-amara'}, body: {available: true, maxProjects: null}});
await call('launchpadMentorSettings', {who: directorA, params: {contactId: 'bs-mentor-maya'}, body: {available: true, maxProjects: 0}, expect: 400});
const lpPlan = await call('launchpadAutoAssignPreview', {who: directorA, params: {id: 'cohort-fall-2026'}});
must(lpPlan.json.assignments.length >= 1, 'an unmentored project gets a proposed mentor');
await call('launchpadAutoAssign', {who: directorA, params: {id: 'cohort-fall-2026'}, body: {assignments: lpPlan.json.assignments}});
await call('launchpadAutoAssign', {who: directorA, params: {id: 'cohort-fall-2026'}, body: {assignments: lpPlan.json.assignments}, expect: 409});
await call('buildspaceProjectSave', {who: officer, params: {id: 'contract-empty'}, body: {name: 'Empty', description: '', track: 'Creative', stage: 'Ideating', links: [], mentorIds: [], cohortId: 'cohort-fall-2026'}});
await call('launchpadProjectArchive', {who: officer, params: {id: 'contract-empty'}});
await call('launchpadProjectRestore', {who: officer, params: {id: 'contract-empty'}});
await call('launchpadProjectDelete', {who: officer, params: {id: 'contract-empty'}, expect: 403});
await call('launchpadProjectDelete', {who: directorA, params: {id: 'contract-empty'}});
await call('buildspacePersonSave', {who: officer, params: {id: 'contract-temp'}, body: {name: 'Temp', projectId: 'bs-common', joinedOn: today, designation: 'Founder', pronouns: '', bio: '', email: 'temp@uw.example'}});
await call('launchpadPersonArchive', {who: officer, params: {id: 'contract-temp'}});
await call('launchpadPersonRestore', {who: officer, params: {id: 'contract-temp'}});
await call('launchpadPersonDelete', {who: directorA, params: {id: 'contract-temp'}});
await call('launchpadPersonDelete', {who: directorA, params: {id: 'bs-person-02'}, expect: 409});

const lpBuilder = portalSessionFor('lp-account-alex');
const lpMentor = portalSessionFor('lp-account-maya');
await call('portalMe', {expect: 401});
await call('portalMe', {who: officer, expect: 401});
const lpMe = await call('portalMe', {who: lpBuilder});
must(lpMe.json.account.kind === 'builder' && lpMe.json.account.onboarded, 'seeded builder is onboarded');
await call('buildspaceList', {who: lpBuilder, expect: 401});
const lpDash = await call('portalBuilder', {who: lpBuilder});
must(lpDash.json.project?.id === 'bs-moss' && lpDash.json.activity.every(a => a.visibility === 'team'), 'builders see their project and team entries only');
await call('portalBuilderProfile', {who: lpBuilder, body: {name: 'Alex Kim', pronouns: 'they/them', designation: 'Founder', bio: 'Calmer study tools.'}});
await call('portalBuilderProject', {who: lpBuilder, body: {name: 'Moss', description: lpDash.json.project.description, track: 'Software', stage: 'Building', links: lpDash.json.project.links}});
await call('portalBuilderActivity', {who: lpBuilder, body: {kind: 'weekly', date: today, body: 'Contract check-in', status: 'on-track'}});
db.prepare("UPDATE buildspace_launchpad_people SET archived_at=? WHERE id=?").run(Date.now(), lpDash.json.me.id);
const archivedWrite = await call('portalBuilderActivity', {who: lpBuilder, body: {kind: 'weekly', date: today, body: 'Archived write', status: 'on-track'}, expect: 403});
must(archivedWrite.json.error?.code === 'archived', 'M-012: archived portal writes use the published error vocabulary');
db.prepare("UPDATE buildspace_launchpad_people SET archived_at=NULL WHERE id=?").run(lpDash.json.me.id);
await call('portalBuilderOnboarding', {who: lpBuilder, body: {name: 'A', pronouns: '', designation: '', bio: '', project: {mode: 'join', projectId: 'bs-moss'}}, expect: 409});
await call('portalMentor', {who: lpBuilder, expect: 403});
const lpMentorDash = await call('portalMentor', {who: lpMentor});
must(lpMentorDash.json.projects.some(p => p.id === 'bs-moss'), 'mentor sees assigned projects');
await call('portalMentorActivity', {who: lpMentor, body: {projectId: 'bs-moss', personId: 'bs-person-01', date: today, body: 'Nice progress', status: 'on-track', visibility: 'team'}});
await call('portalMentorActivity', {who: lpMentor, body: {projectId: 'bs-afterimage', date: today, body: 'x', status: 'on-track', visibility: 'team'}, expect: 404});
// A fresh builder onboards by joining a project.
db.prepare("UPDATE buildspace_launchpad_accounts SET status='active', discord_id='300000000000000099', accepted_at=1 WHERE id='lp-invite-dev'").run();
const lpNew = portalSessionFor('lp-invite-dev');
const lpNewDash = await call('portalBuilder', {who: lpNew});
must(!lpNewDash.json.onboarded && lpNewDash.json.joinable.length > 0, 'not yet onboarded builders can pick a project');
await call('portalBuilderOnboarding', {who: lpNew, body: {name: 'Dev Patel', pronouns: 'he/him', designation: 'Design lead', bio: '', project: {mode: 'new', name: 'Contract new project', description: 'Idea', track: 'Creative', links: []}}});
await call('portalLogout', {who: lpNew});
await call('portalBuilder', {who: lpNew, expect: 401});

// Only Buildspace absences are opt-in. All three sources share the registry and settings contract.
const purchaseFeed = await call('calendarFeed', {who: officer, query: {start: '2026-11-01', end: '2026-12-01', sources: 'purchase-deadlines'}});
must(purchaseFeed.json.items.some(i => i.source === 'purchase-deadlines' && i.detail), 'purchase deadlines carry an amount/status detail');
for (const source of ['buildspace-absences', 'buildspace-weekly', 'buildspace-mentor']) {
 await call('calendarFeed', {who: officer, query: {start: '2026-11-01', end: '2026-12-01', sources: source}});
}
await call('calendarWidgetPut', {who: officer, body: {view:'month', colourBy:'source', showWeekends:true, sources:['buildspace-absences','buildspace-weekly','buildspace-mentor']}});
await call('calendarWidgetGet', {who: officer});

// Sidebar width: the request schema accepts exactly what the server accepts (0 or 64..320).
const widthBody = ENDPOINTS.prefsPut.body;
for (const w of [0, 64, 240, 320]) must(widthBody.safeParse({sidebarWidth: w}).success, `PrefsUpdate accepts sidebarWidth ${w}`);
for (const w of [1, 63, 321, -1, 100.5, '200']) must(!widthBody.safeParse({sidebarWidth: w}).success, `PrefsUpdate rejects sidebarWidth ${JSON.stringify(w)}`);
const widthPut = await call('prefsPut', {who: officer, body: {sidebarWidth: 240}});
must(widthPut.json.sidebarWidth === 240, 'sidebarWidth saves');
await call('prefsPut', {who: officer, body: {sidebarWidth: 0}});

await call('authLogout', { who: sessionFor('user-marcus'), expect: 303 });

// M-012: exercise the real upload limiter (loopback plus a forwarded hop is not exempt).
for (let i = 0; i < 31; i++) {
  const limited = await call('requestAttach', {who: directorA, params: {id: 'missing-rate-limit'}, form: upload(), headers: {'x-forwarded-for': '192.0.2.200'}, expect: i < 30 ? 404 : 429});
  if (i === 30) must(limited.json.error.code === 'rate_limited', 'upload limiter uses published ApiError');
}

// Every endpoint must have answered a success, except these.
const D1 = 'requires a D1 connection';
const SETTLING = 'needs a merge that stopped half way: member_merge_found_test.go';
const SYNC = 'needs the Cloudflare Access sync, off here: access_sync_test.go, access_sync_takeover_test.go';
const GROUPS = 'needs Cloudflare Access verification, off here: invite_groups_test.go';
const exceptions = {
  // Called here for the error only.
  errorOnly: {
    memberMergePreview: D1, memberMerge: D1, memberMergeUndoPreview: D1, memberMergeUndo: D1, memberMergeFound: SETTLING, memberMergeLookAgain: SETTLING,
    memberUpdate: D1, memberRemove: D1, memberRestore: D1, memberDeletePreview: D1, memberDelete: D1, memberFormerMark: D1, memberFormerClear: D1,
    accessSyncApprove: SYNC, accessSyncDriftChecked: SYNC, accessSyncPause: SYNC, accessSyncResume: SYNC, accessSyncRestore: SYNC,
    accessSyncTakeOverPreview: SYNC, accessSyncTakeOver: SYNC, accessSyncRelease: SYNC,
    inviteGroupCreate: GROUPS, inviteGroupPeopleAdd: GROUPS, inviteGroupLink: GROUPS,
    eventLumaRefresh: 'reads the event from Luma over the network: luma_test.go',
    eventLumaGuestSet: 'changes the guest on Luma, with a real API key: luma_test.go',
    lumaWebhook: 'registers a webhook with Luma, for a public https address: lumasync_test.go',
    driveRootPut: 'needs a connected Google account: drive_test.go',
    orgGoogleCallback: 'needs a code from Google: orgcal_google_test.go',
  },
  notCalled: {
    driveCallback: 'needs a code from Google: drive_test.go',
    authLogin: 'needs a Discord application: auth_test.go',
    authCallback: 'needs a code from Discord: auth_test.go',
    authDev: 'only in dev builds: devauth_on_test.go',
    authDevInfo: 'only in dev builds: devauth_on_test.go',
  },
};
const missed = unproven(Object.keys(ENDPOINTS), succeeded, refused, exceptions).map((name) => `${name} (${ENDPOINTS[name].method} ${ENDPOINTS[name].path})`);
if (missed.length) fail('coverage', `no successful call, and no reason listed: ${missed.join(', ')}`);

} catch (error) {
  signal.throwIfAborted();
  failures.push(`stopped early: ${error.stack}`);
}

if (verbose) console.log(log.join('\n'));
console.log(`\n${responses} responses validated against src/core/contracts.ts`);
console.log(`${Object.keys(ENDPOINTS).length} endpoints: ${succeeded.size} answered a success, ${refused.difference(succeeded).size} only an expected error`);
if (failures.length) {
  console.error(`\n${failures.length} problem(s):\n- ${failures.join('\n- ')}`);
  if (!verbose) console.error('\n(re-run with --verbose for the full call log)');
  process.exitCode = 1;
} else {
  console.log('contract check passed: 0 schema errors');
}
}

try {
  await withContractWorkspace(work, { keep: flag('--keep') }, check);
} catch (error) {
  console.error(error.message);
  process.exitCode = error.exitCode ?? 1;
}
