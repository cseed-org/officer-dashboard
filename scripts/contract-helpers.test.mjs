import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';
import { build } from 'esbuild';
import { z } from 'zod';
import { droppedKeys, executableName, missingFiscalYears, neededByDate, pacificDate, spawnFailure, unproven, unusedFiscalYear } from './contract-helpers.mjs';

test('M-033: Windows executable names and actual spawn errors survive diagnostics', () => {
  assert.equal(executableName('dashboard', 'win32'), 'dashboard.exe');
  assert.equal(executableName('dashboard', 'linux'), 'dashboard');
  const result = spawnSync('nonexistent-dashboard-contract-check-command', [], { encoding: 'utf8' });
  assert.match(spawnFailure('seed', result), /seed failed: .*ENOENT/);
});

test('M-033: contract checker reports the underlying seed spawn failure', () => {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'contract-error-test-'));
  try {
    const result = spawnSync(process.execPath, ['scripts/contract-check.mjs', '--bin', 'nonexistent-dashboard-contract-check-command'], {
      cwd: resolve(import.meta.dirname, '..'), encoding: 'utf8',
      env: { ...process.env, PANE_SCRATCH_DIR: work },
    });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /seed failed: .*ENOENT/);
    assert.deepEqual(readdirSync(work), [], 'a setup error must not leak its workspace');
  } finally { rmSync(work, { recursive: true, force: true }); }
});

// `node seed` and `node serve` run the two files below, so node stands in for the dashboard binary.
for (const [kind, reply] of [['valid', '{"error":{"code":"not_configured","message":"Refused by the stub"}}'], ['broken', `{"error":${'x'.repeat(5000)}`]]) test(`a refused call is reported with its status and body: ${kind} JSON`, { timeout: 60000 }, () => {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'contract-refused-test-'));
  try {
    const scratch = join(work, 'scratch');
    mkdirSync(scratch);
    writeFileSync(join(work, 'seed'), `
      import { DatabaseSync } from 'node:sqlite';
      const db = new DatabaseSync(process.env.DB_PATH);
      db.exec('CREATE TABLE sessions (id, user_id, expires_at, user_agent, created_at)');
      db.close();
    `);
    writeFileSync(join(work, 'serve'), `
      import { createServer } from 'node:http';
      const [host, port] = process.env.ADDR.split(':');
      createServer((req, res) => {
        const healthy = req.url === '/api/health';
        res.writeHead(healthy ? 200 : 503, { 'content-type': 'application/json' });
        res.end(healthy ? '{}' : ${JSON.stringify(reply)});
      }).listen(Number(port), host);
    `);
    const result = spawnSync(process.execPath, [resolve(import.meta.dirname, 'contract-check.mjs'), '--bin', process.execPath], {
      cwd: work, encoding: 'utf8', env: { ...process.env, PANE_SCRATCH_DIR: scratch },
    });
    assert.equal(result.status, 1, result.stderr);
    assert.ok(result.stderr.includes(`stopped early: Error: orgCalendars GET /api/orgcal/calendars: expected 200, got 503\n    ${reply.slice(0, 600)}\n`), result.stderr);
    assert.doesNotMatch(result.stderr, /TypeError|SyntaxError|no successful call/);
    assert.deepEqual(readdirSync(scratch), [], 'a refusal must not leak the workspace');
  } finally { rmSync(work, { recursive: true, force: true }); }
});

for (const [file, emit] of [
  ['api/access.go', 'fail(409, "made_up", "x")'],
  ['api/connections.go', '&APIError{Status: 409, Code: "made_up"}'],
  ['api/access_sync.go', 'code = "made_up2"'],
  ['api/mcp.go', 'map[string]string{"code": "made_up"}'],
  ['live/live.go', 'writeErr(w, http.StatusConflict, "made_up", "x")'],
]) test(`an error code the contract does not list is caught: ${emit}`, { timeout: 60000 }, () => {
  const preload = `
    import fs from 'node:fs';
    import { syncBuiltinESMExports } from 'node:module';
    const read = fs.readFileSync;
    fs.readFileSync = (path, ...rest) => read(path, ...rest) + (String(path).endsWith(${JSON.stringify(join('server/internal', file))}) ? ${JSON.stringify(emit)} : '');
    syncBuiltinESMExports();
  `;
  const result = spawnSync(process.execPath, ['--import', `data:text/javascript,${encodeURIComponent(preload)}`, resolve(import.meta.dirname, 'contract-check.mjs'), '--bin', 'nonexistent-dashboard-contract-check-command'], { encoding: 'utf8' });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Undocumented ApiError code made_up2? in /);
});

test('an endpoint only ever called to get an error does not count as covered', () => {
  const run = (exceptions) => unproven(['list', 'save', 'login'], new Set(['list']), new Set(['list', 'save']), { errorOnly: {}, notCalled: {}, ...exceptions });
  assert.deepEqual(run({}), ['save', 'login']);
  assert.deepEqual(run({ errorOnly: { save: 'needs the provider' }, notCalled: { login: 'needs the provider' } }), []);
  assert.deepEqual(run({ errorOnly: { save: ' ' }, notCalled: { login: '' } }), ['save', 'login'], 'a blank reason is none');
  assert.deepEqual(run({ errorOnly: { login: 'no longer called' } }), ['save', 'login'], 'an error-only endpoint is still called');
});

test('M-149: undeclared fields at every depth fail while declared arbitrary records survive', () => {
  const schema = z.object({ items: z.array(z.object({ id: z.string(), metadata: z.record(z.string(), z.unknown()) })) });
  const raw = { items: [{ id: 'officer', phone: 'private', metadata: { free: { nested: true } } }], token: 'secret' };
  assert.deepEqual(droppedKeys(raw, schema.parse(raw)), ['$.items[0].phone', '$.token']);
  assert.deepEqual(droppedKeys({ items: [] }, schema.parse({ items: [] })), []);
});

test('M-058: the web app uses the core contract and constants, not a copy that can drift', async () => {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'one-contract-test-'));
  try {
    const outfile = join(work, 'contracts.mjs');
    const pairs = { contracts: 'web/src/lib/contracts.ts', constants: 'web/src/core/constants.ts' };
    await build({
      stdin: { contents: Object.entries(pairs).map(([name, web]) => `export * as ${name} from './src/core/${name}.ts'; export * as ${name}Web from './${web}';`).join('\n'), resolveDir: resolve(import.meta.dirname, '..'), loader: 'ts' },
      bundle: true, format: 'esm', platform: 'node', outfile, logLevel: 'error',
    });
    const modules = await import(pathToFileURL(outfile).href);
    for (const name of Object.keys(pairs)) {
      assert.deepEqual(Object.keys(modules[`${name}Web`]), Object.keys(modules[name]));
      for (const [key, value] of Object.entries(modules[name])) assert.ok(modules[`${name}Web`][key] === value, `${name}.${key} is a copy`);
    }
  } finally { rmSync(work, { recursive: true, force: true }); }
});

test('the contract check sends no fixed "needed by" date: the server refuses one once it has passed', () => {
  const source = readFileSync(join(import.meta.dirname, 'contract-check.mjs'), 'utf8');
  assert.match(source, /\bneededBy:/, 'the check still sends a "needed by" date');
  assert.deepEqual(source.match(/\bneededBy:\s*['"`]\d{4}-\d{2}-\d{2}/g) ?? [], []);
});

test('the "needed by" date is ahead of today on any clock, in every time zone', (t) => {
  // Today, the day the old fixed date had passed, a new fiscal year, a leap day, and years ahead.
  for (const now of [new Date().toISOString(), '2027-01-16T08:00:00Z', '2027-07-01T07:00:00Z', '2028-02-29T23:59:59Z', '2028-12-31T23:59:59Z', '2036-06-30T12:00:00Z']) {
    t.mock.timers.enable({ apis: ['Date'], now: new Date(now) });
    const neededBy = neededByDate();
    const latestToday = new Date(Date.now() + 14 * 36e5).toISOString().slice(0, 10); // UTC+14
    t.mock.timers.reset();
    assert.match(neededBy, /^\d{4}-\d{2}-\d{2}$/);
    assert.ok(neededBy > latestToday, `${neededBy} is after ${latestToday}`);
  }
});

// The 12 monthly periods the server creates for a fiscal year, July to June.
const fiscalYear = (year, status = 'open') => Array.from({ length: 12 }, (_, i) => {
  const day = (month, d) => new Date(Date.UTC(year - 1, month, d)).toISOString().slice(0, 10);
  return { fiscalYear: year, startDate: day(6 + i, 1), endDate: day(7 + i, 0), status };
});

test('the contract check opens the fiscal year the server posts into, by the Pacific date', (t) => {
  for (const [now, date, years] of [
    ['2027-06-30T12:00:00Z', '2027-06-30', []], // the sample books still cover it
    ['2027-07-01T06:59:00Z', '2027-06-30', [2028]], // only the far side of midnight is missing
    ['2028-07-01T03:00:00Z', '2028-06-30', [2028]], // UTC is already in FY2029
    ['2028-07-01T06:59:00Z', '2028-06-30', [2028, 2029]], // the run can pass midnight
    ['2028-07-01T07:00:00Z', '2028-07-01', [2029]],
    ['2028-12-13T20:00:00Z', '2028-12-13', [2029]], // both dates in one year: created once
  ]) {
    t.mock.timers.enable({ apis: ['Date'], now: new Date(now) });
    const got = [pacificDate(), missingFiscalYears(fiscalYear(2027))];
    t.mock.timers.reset();
    assert.deepEqual(got, [date, years], now);
  }
});

test('the contract check creates a spare fiscal year that has no periods yet', () => {
  assert.equal(unusedFiscalYear(fiscalYear(2027)), 2100);
  assert.equal(unusedFiscalYear([...fiscalYear(2027), ...fiscalYear(2099), ...fiscalYear(2100)]), 2098);
});
