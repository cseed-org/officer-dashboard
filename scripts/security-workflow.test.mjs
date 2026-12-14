import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parse } from 'yaml';

const load = (file) => parse(readFileSync(new URL(`../.github/workflows/${file}`, import.meta.url), 'utf8'));
const security = load('security.yml');

test('dependency review, doc links and the PR title run inside the required npm-audit (.) check', () => {
  const job = security.jobs['npm-audit'];
  // A skipped required job counts as passed, so nothing may skip it or hide its result.
  for (const key of ['needs', 'if', 'continue-on-error', 'name']) assert.equal(job[key], undefined, key);
  assert.deepEqual(job.strategy.matrix, { dir: ['web', '.'] }, 'npm-audit (web) and npm-audit (.) are required names');
  assert.ok(Object.hasOwn(security.on, 'pull_request'));
  assert.equal(security.on.pull_request, null, 'no filter: every pull request gets the check');

  const root = "matrix.dir == '.'";
  const pullRequest = `${root} && github.event_name == 'pull_request'`;
  const find = (what) => job.steps.find((step) => step.run === what || step.uses?.startsWith(`${what}@`));
  const install = find('npm ci --ignore-scripts');
  const links = find('node scripts/check-doc-links.mjs');
  const review = find('actions/dependency-review-action');
  const title = job.steps.find((step) => step.env?.TITLE);
  assert.equal(install?.if, root);
  assert.equal(links?.if, root);
  assert.equal(review?.if, pullRequest);
  assert.deepEqual(review.with, { 'fail-on-severity': 'high' });
  assert.equal(title?.if, pullRequest);
  assert.ok(job.steps.indexOf(install) < job.steps.indexOf(links));
  for (const step of job.steps) assert.equal(step['continue-on-error'], undefined);

  const standalone = load('pr-title.yml').jobs['pr-title'].steps[0];
  assert.deepEqual([title.run, title.env], [standalone.run, standalone.env], 'the same rule as pr-title.yml');
});

test('no second workflow reviews dependencies or checks doc links', () => {
  const workflows = new URL('../.github/workflows/', import.meta.url);
  const running = (what) => readdirSync(workflows).filter((file) => readFileSync(new URL(file, workflows), 'utf8').includes(what));
  assert.deepEqual(running('actions/dependency-review-action@'), ['security.yml']);
  assert.deepEqual(running('scripts/check-doc-links.'), ['security.yml']);
  assert.ok(load('ci.yml').jobs.contract.steps.some((step) => step.run === 'npm run test:scripts'), "the link checker's own tests");
});

test('a pull request fails on high npm advisories, main and the weekly run on any', () => {
  const audit = security.jobs['npm-audit'].steps.find((step) => step.run?.startsWith('npm audit'));
  assert.equal(audit.if, undefined);
  assert.equal(audit.run, "npm audit --omit=dev --audit-level=${{ github.event_name == 'pull_request' && 'high' || 'low' }}");
  assert.ok(security.jobs['backup-sink'].steps.some((step) => step.run === 'npm audit --audit-level=high'));
});

test("a newer push cancels only the same pull request's older run", () => {
  const group = "${{ github.event_name == 'pull_request' && github.ref || github.run_id }}";
  assert.deepEqual(security.concurrency, { group: `security-${group}`, 'cancel-in-progress': true });
  assert.deepEqual(load('codeql.yml').concurrency, { group: `codeql-${group}`, 'cancel-in-progress': true });
  const title = load('pr-title.yml');
  assert.deepEqual(Object.keys(title.on), ['pull_request']);
  assert.deepEqual(title.concurrency, { group: 'pr-title-${{ github.ref }}', 'cancel-in-progress': true });
});

test('CodeQL reads every command, the Python host scripts and the workflows', () => {
  const { analyze } = load('codeql.yml').jobs;
  assert.equal(analyze.name, 'CodeQL (${{ matrix.language }})');
  assert.deepEqual(analyze.strategy.matrix, { language: ['go', 'javascript-typescript', 'python', 'actions'] });
  const init = analyze.steps.find((step) => step.uses?.startsWith('github/codeql-action/init@'));
  assert.equal(init.with['build-mode'], "${{ matrix.language == 'go' && 'manual' || 'none' }}");
  assert.match(analyze.steps.find((step) => step.run).run, /go build \.\/cmd\/\.\.\.$/);
});

test('Dependabot reads the Compose files, the Go image has one source and the Python image a digest', () => {
  const { updates } = parse(readFileSync(new URL('../.github/dependabot.yml', import.meta.url), 'utf8'));
  const compose = updates.filter((update) => update['package-ecosystem'] === 'docker-compose').map((update) => update.directory);
  assert.deepEqual(compose, ['/', '/server/deploy']);

  const backup = security.jobs['backup-sink'].steps.map((step) => step.run ?? '').join('\n');
  assert.doesNotMatch(backup, /golang:\d/, 'no second copy of the Go image');
  const pattern = /golang=\$\((sed .+ server\/Dockerfile)\)/.exec(backup)?.[1];
  assert.ok(pattern, 'the Go image comes from server/Dockerfile');
  const { stdout } = spawnSync('bash', ['-c', pattern], { cwd: new URL('..', import.meta.url), encoding: 'utf8' });
  assert.match(stdout, /^golang:[\d.]+-bookworm@sha256:[0-9a-f]{64}\n$/);

  const roundtrip = readFileSync(new URL('backup-roundtrip.mjs', import.meta.url), 'utf8');
  assert.match(roundtrip, /FROM python:3\.14-alpine@sha256:[0-9a-f]{64}\\n/);
});
