import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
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
  const links = find('node scripts/check-doc-links.mjs');
  const review = find('actions/dependency-review-action');
  const title = job.steps.find((step) => step.env?.TITLE);
  assert.equal(links?.if, root);
  assert.equal(review?.if, pullRequest);
  assert.deepEqual(review.with, { 'fail-on-severity': 'high' });
  assert.equal(title?.if, pullRequest);
  assert.ok(job.steps.indexOf(find('npm ci --ignore-scripts')) < job.steps.indexOf(links));
  for (const step of job.steps) assert.equal(step['continue-on-error'], undefined);

  const standalone = load('pr-title.yml').jobs['pr-title'].steps[0];
  assert.deepEqual([title.run, title.env], [standalone.run, standalone.env], 'the same rule as pr-title.yml');
});

test('CodeQL reads every command, the Python host scripts and the workflows', () => {
  const { analyze } = load('codeql.yml').jobs;
  assert.equal(analyze.name, 'CodeQL (${{ matrix.language }})');
  assert.deepEqual(analyze.strategy.matrix, { language: ['go', 'javascript-typescript', 'python', 'actions'] });
  const init = analyze.steps.find((step) => step.uses?.startsWith('github/codeql-action/init@'));
  assert.equal(init.with['build-mode'], "${{ matrix.language == 'go' && 'manual' || 'none' }}");
  assert.match(analyze.steps.find((step) => step.run).run, /go build \.\/cmd\/\.\.\.$/);
});
