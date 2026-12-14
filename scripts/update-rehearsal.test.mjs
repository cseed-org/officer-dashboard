// Runs scripts/update-rehearsal.mjs against fake-docker.mjs. No Docker daemon is contacted.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

const script = new URL('./update-rehearsal.mjs', import.meta.url);
const fake = new URL('./fake-docker.mjs', import.meta.url);

function rehearse(t, env = {}) {
  const scratch = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'update-rehearsal-test-'));
  t.after(() => rmSync(scratch, { recursive: true, force: true }));
  const log = join(scratch, 'docker.log');
  const inherited = { ...process.env };
  delete inherited.COMPOSE_PROJECT_NAME;
  const { status, stdout, stderr } = spawnSync(process.execPath, ['--import', fake.href, fileURLToPath(script)], {
    encoding: 'utf8', env: { ...inherited, PANE_SCRATCH_DIR: scratch, FAKE_DOCKER_LOG: log, ...env },
  });
  const calls = existsSync(log) ? readFileSync(log, 'utf8').trim().split('\n').map((line) => JSON.parse(line)) : [];
  const compose = calls.filter((call) => call.compose);
  return { scratch, status, stdout, stderr, calls, compose, commands: compose.map((call) => call.compose) };
}

function assertIsolated({ compose, stderr }) {
  assert.ok(compose.length, stderr);
  const projects = [...new Set(compose.map((call) => call.project))];
  assert.equal(projects.length, 1, `one project, not ${projects}`);
  assert.match(projects[0], /^p3-rehearsal-\d+$/);
}

test('every Compose call, the updater and the teardown use the rehearsal project', (t) => {
  const run = rehearse(t);
  assertIsolated(run);
  assert.equal(run.commands[0], 'config', 'the project is verified before anything is started');
  assert.ok(run.commands.includes('update'));
  assert.deepEqual(run.compose.at(-1).args, ['down', '-v']);
});

test('an inherited COMPOSE_PROJECT_NAME does not redirect the rehearsal', (t) => {
  const run = rehearse(t, { COMPOSE_PROJECT_NAME: 'officer-dashboard' });
  assertIsolated(run);
  assert.equal(run.commands.at(-1), 'down');
});

test('a rehearsal that fails part-way removes only its own project', (t) => {
  const run = rehearse(t, { FAKE_DRIVER_FAILS: '1' });
  assert.notEqual(run.status, 0);
  assertIsolated(run);
  assert.equal(run.commands.at(-1), 'down');
});

test('nothing is started or removed when Compose resolves another project', (t) => {
  const run = rehearse(t, { FAKE_FOREIGN_FROM_CONFIG: '1' });
  assert.notEqual(run.status, 0);
  assert.deepEqual([...new Set(run.commands)], ['config']);
});

test('nothing is started or removed when a volume belongs to another project', (t) => {
  const run = rehearse(t, { FAKE_FOREIGN_VOLUME: '1' });
  assert.notEqual(run.status, 0);
  assert.deepEqual([...new Set(run.commands)], ['config']);
});

test('the teardown is refused when the project is no longer the rehearsal\'s own', (t) => {
  const run = rehearse(t, { FAKE_FOREIGN_FROM_CONFIG: '2' });
  assert.notEqual(run.status, 0);
  assert.ok(run.commands.includes('update'), run.stderr);
  assert.ok(!run.commands.includes('down'));
  assert.match(run.stderr, /Teardown of p3-rehearsal-\d+ did not finish/);
});

test('the rehearsal passes with the updater in this checkout', (t) => {
  const run = rehearse(t);
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /rejected C is skipped on subsequent polls/);
  // The fake answers the rejected update with this text; keep it the updater's own.
  const updater = readFileSync(new URL('./update', import.meta.url), 'utf8');
  assert.match(updater, /failed\. Previous image \{image_version\(previous\)\} is running\. \{database\}/);
  assert.match(updater, /'Pre-update database restored\.'/);
});

test('only a rehearsal that passed removes its images and scratch folder', (t) => {
  // The second run fails in the update, the third only in the teardown.
  for (const [env, kept] of [[{}, false], [{ FAKE_DRIVER_FAILS: '1' }, true], [{ FAKE_FOREIGN_FROM_CONFIG: '2' }, true]]) {
    const run = rehearse(t, env);
    const built = run.calls.filter((call) => call.docker === 'build').map((call) => call.args[call.args.indexOf('-t') + 1]);
    assert.equal(built.length, 4);
    const removed = run.calls.filter((call) => call.docker === 'image' && call.args[1] === 'rm').flatMap((call) => call.args.slice(2));
    assert.deepEqual(removed, kept ? [] : built);
    const folders = readdirSync(run.scratch).filter((name) => name.startsWith('update-rehearsal-'));
    assert.equal(folders.length, kept ? 1 : 0);
    if (kept) assert.ok(run.stderr.includes(join(run.scratch, folders[0])), run.stderr);
  }
});

test('a rollback that restores nothing fails the rehearsal', (t) => {
  const run = rehearse(t, { FAKE_RESTORES_NOTHING: '1' });
  assert.notEqual(run.status, 0);
  assert.match(run.stderr, /the rollback did not restore the data from before C/);
  assert.equal(run.commands.at(-1), 'down');
});

test('a rollback that starts A while B is pinned fails the rehearsal', (t) => {
  const run = rehearse(t, { FAKE_ROLLBACK_STARTS_A: '1' });
  assert.notEqual(run.status, 0);
  assert.match(run.stderr, /the rollback did not start image B again/);
  assert.equal(run.commands.at(-1), 'down');
});

test('the rollback check fails when C never touched the live data', (t) => {
  const run = rehearse(t, { FAKE_C_NEVER_SERVES: '1' });
  assert.notEqual(run.status, 0);
  assert.match(run.stderr, /rehearsal-c-served is missing/);
});

test('the backup Worker gets its own new state and listens only where containers reach it', (t) => {
  for (const [env, address] of [[{}, '127.0.0.1'], [{ FAKE_BRIDGE: '172.17.0.1' }, '172.17.0.1']]) {
    const run = rehearse(t, env);
    const [migrate, dev, ...rest] = run.calls.filter((call) => call.wrangler);
    assert.deepEqual([migrate.wrangler, dev.wrangler, rest.length], ['d1', 'dev', 0]);
    const option = (call, name) => call.args[call.args.indexOf(name) + 1];
    for (const call of [migrate, dev]) {
      assert.ok(call.args.includes('--persist-to'));
      assert.ok(option(call, '--persist-to').startsWith(run.scratch), 'never the default local D1 state');
      assert.ok(call.cwd.startsWith(run.scratch), 'a copy, without the checkout\'s .dev.vars');
    }
    assert.equal(option(migrate, '--persist-to'), option(dev, '--persist-to'));
    assert.equal(option(dev, '--ip'), address);
    assert.ok(run.calls.some((call) => call.stopped), 'the Worker is stopped');
  }
});

test('a backup Worker that never becomes ready stops the rehearsal before anything is built or started', (t) => {
  const run = rehearse(t, { FAKE_WORKER_EXITS: '1' });
  assert.notEqual(run.status, 0);
  assert.match(run.stderr, /The backup Worker did not become ready on 127\.0\.0\.1:8791/);
  assert.deepEqual(run.commands, []);
  assert.ok(!run.calls.some((call) => call.docker === 'build' || call.args?.includes('-d')));
});

test('the backup Worker gets nothing from the shell environment', (t) => {
  const run = rehearse(t, {
    CLOUDFLARE_INCLUDE_PROCESS_ENV: 'true', DISCORD_WEBHOOK_URL: 'https://discord.invalid/synthetic', SOME_OTHER_SETTING: '1',
  });
  assert.equal(run.status, 0, run.stderr);
  const calls = run.calls.filter((call) => call.wrangler);
  assert.equal(calls.length, 2);
  for (const { variables, processEnvBindings } of calls) {
    assert.ok(variables.includes('PATH'));
    assert.ok(!variables.includes('DISCORD_WEBHOOK_URL') && !variables.includes('SOME_OTHER_SETTING'));
    assert.equal(processEnvBindings, 'false');
  }
});

test('inherited deployment settings do not replace the rehearsal\'s own', (t) => {
  const run = rehearse(t, {
    DASHBOARD_IMAGE: 'ghcr.io/example/dashboard:prod', TUNNEL_NET: '10.250.89',
    APP_URL: 'https://inherited.example.org', TUNNEL_TOKEN_FILE: '/inherited', COMPOSE_PROFILES: 'inherited',
  });
  assert.equal(run.status, 0, run.stderr);
  for (const { image, networks } of run.compose) {
    assert.match(image, /^localhost:5003\/dashboard@sha256:/);
    assert.equal(networks.tunnel.ipam.config[0].subnet, '10.251.243.0/28', 'host and updater use the same settings');
  }
});

test('the real rehearsal runs on pull requests that change what it is built from', () => {
  const workflow = parse(readFileSync(new URL('../.github/workflows/update-rehearsal.yml', import.meta.url), 'utf8'));
  for (const path of ['scripts/update*', 'scripts/hostlib.py', 'server/Dockerfile', 'server/cmd/dashboard-backup/**', 'server/deploy/**']) {
    assert.ok(workflow.on.pull_request.paths.includes(path), path);
  }
});
