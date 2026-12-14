import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { z } from 'zod';
import { droppedKeys, endpointCoverage, executableName, missingFiscalYears, neededByDate, pacificDate, runSteps, scriptReply, spawnFailure, unusedFiscalYear } from './contract-helpers.mjs';
import { compareEndpoints } from './contract-parity.mjs';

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
test('a refused reply the next step needs is reported with its status and error body, not a TypeError', { timeout: 60000 }, () => {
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
        res.writeHead(req.url === '/api/health' ? 200 : 503, { 'content-type': 'application/json' });
        res.end(JSON.stringify({ error: { code: 'not_configured', message: 'Refused by the stub' } }));
      }).listen(Number(port), host);
    `);
    const result = spawnSync(process.execPath, [resolve(import.meta.dirname, 'contract-check.mjs'), '--bin', process.execPath], {
      cwd: work, encoding: 'utf8', env: { ...process.env, PANE_SCRATCH_DIR: scratch },
    });
    assert.equal(result.status, 1, result.stderr);
    assert.match(result.stderr, /me GET \/api\/me: expected 200, got 503\n\s+.*Refused by the stub/);
    assert.match(result.stderr, /stopped early: .*\bme GET \/api\/me\b.* 503/);
    assert.doesNotMatch(result.stderr, /Cannot read properties|never answered/, 'one refusal is not a crash or a list of untried endpoints');
    assert.deepEqual(readdirSync(scratch), [], 'a refusal must not leak the workspace');
  } finally { rmSync(work, { recursive: true, force: true }); }
});

test('a refused purchase stops the steps that build on it, and only those', async () => {
  const label = 'requestCreate POST /api/requests';
  const refused = () => scriptReply(label, 200, { status: 409, json: { error: { code: 'period_closed' } } });
  const signal = new AbortController().signal;
  const problems = [`${label}: expected 200, got 409`];
  let reached = false;
  assert.equal(await runSteps(problems, signal, async () => {
    refused(); // a step that ignores the reply goes on
    reached = true;
    const draft = refused();
    return draft.json.request.id;
  }), false);
  assert.ok(reached);
  assert.deepEqual(problems, [`${label}: expected 200, got 409`, `stopped early: the next step needs the reply to ${label}, which answered 409`]);

  // A call made to be refused, which is not: its body is no error either.
  assert.throws(() => scriptReply(label, 403, { status: 200, json: {} }).json.error.code, /answered 200/);
  assert.deepEqual(scriptReply(label, 200, { status: 200, json: { request: { id: 'r1' } } }), { status: 200, json: { request: { id: 'r1' } } });
  assert.equal(await runSteps([], signal, async () => {}), true);
});

test('a script error keeps its stack, and an interrupted run is not a contract problem', async () => {
  const problems = [];
  await runSteps(problems, new AbortController().signal, async () => undefined.id);
  assert.match(problems[0], /^stopped early: TypeError.*\n\s+at .*contract-helpers\.test\.mjs/);
  await assert.rejects(runSteps(problems, AbortSignal.abort(new Error('interrupted by SIGINT')), async () => undefined.id), /interrupted by SIGINT/);
  assert.equal(problems.length, 1);
});

test('an endpoint only ever called to get an error does not count as covered', () => {
  const endpoints = Object.fromEntries(['list', 'save', 'sync', 'login'].map((name) => [name, { method: 'GET', path: `/api/${name}` }]));
  const run = (succeeded, refused, exceptions) => endpointCoverage(endpoints, { succeeded: new Set(succeeded), refused: new Set(refused) }, { errorOnly: {}, notCalled: {}, ...exceptions });
  const exceptions = { errorOnly: { sync: 'needs the provider' }, notCalled: { login: 'needs the provider' } };

  assert.deepEqual(run(['list', 'save'], ['save', 'sync'], exceptions), { problems: [], succeeded: 2, errorOnly: 1, notCalled: 1 });
  // The fault: save was called, but only to be refused.
  assert.deepEqual(run(['list'], ['save', 'sync'], exceptions), { problems: ['endpoints with no successful call: save (GET /api/save)'], succeeded: 1, errorOnly: 2, notCalled: 1 });
  // An exception still has to be called for its error, and goes once it is not needed.
  assert.deepEqual(run(['list', 'save'], [], exceptions).problems, ['endpoints listed as error-only that gave no expected error: sync (GET /api/sync)']);
  assert.deepEqual(run(['list', 'save', 'sync', 'login'], ['sync'], exceptions).problems, ['endpoints on an exception list that do succeed, so take them off it: sync (GET /api/sync), login (GET /api/login)']);
  assert.deepEqual(run(['list', 'save', 'sync', 'login'], [], { notCalled: { gone: 'x' } }).problems, ['exceptions that name no endpoint: gone']);
  // A name with no reason is not an exception, on either list.
  for (const blank of ['', '  ', undefined]) {
    assert.deepEqual(run(['list', 'save'], ['sync'], { ...exceptions, errorOnly: { sync: blank } }).problems, ['exceptions without a reason: sync (GET /api/sync)']);
    assert.deepEqual(run(['list', 'save'], ['sync'], { ...exceptions, notCalled: { login: blank } }).problems, ['exceptions without a reason: login (GET /api/login)']);
  }
});

test('M-149: undeclared fields at every depth fail while declared arbitrary records survive', () => {
  const schema = z.object({ items: z.array(z.object({ id: z.string(), metadata: z.record(z.string(), z.unknown()) })) });
  const raw = { items: [{ id: 'officer', phone: 'private', metadata: { free: { nested: true } } }], token: 'secret' };
  assert.deepEqual(droppedKeys(raw, schema.parse(raw)), ['$.items[0].phone', '$.token']);
  assert.deepEqual(droppedKeys({ items: [] }, schema.parse({ items: [] })), []);
});

test('M-058: parity detects response, request, query, method, path and missing endpoint drift', () => {
  const endpoint = { method: 'GET', path: '/api/example', auth: 'officer', query: z.object({ q: z.string() }), body: z.object({ id: z.string() }), response: z.object({ id: z.string() }) };
  const compare = (browser) => compareEndpoints({ example: endpoint }, browser, z.toJSONSchema);
  assert.deepEqual(compare({ example: { ...endpoint } }), []);
  for (const key of ['method', 'path', 'auth', 'body', 'query', 'response']) {
    const changed = typeof endpoint[key] === 'string' ? 'changed' : z.object({ id: z.number() });
    assert.deepEqual(compare({ example: { ...endpoint, [key]: changed } }), [`example.${key}`]);
  }
  assert.deepEqual(compare({}), ['example: missing endpoint']);
  assert.deepEqual(compare({ example: endpoint, extra: endpoint }), ['extra: missing endpoint']);
  assert.deepEqual(compareEndpoints({ search: endpoint }, { search: { ...endpoint, response: z.string(), path: '/wrong' }, authDev: endpoint }, z.toJSONSchema), ['search.path']);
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
