import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parse } from 'yaml';

const read = (path) => readFileSync(new URL(`../.github/${path}`, import.meta.url), 'utf8');

test('release-please runs from its lockfile, installed before the App token exists', () => {
  const text = read('workflows/release-please.yml');
  const { steps } = parse(text).jobs['release-please'];
  assert.doesNotMatch(text, /\bnpx\b/, 'nothing is resolved at run time');
  const install = steps.findIndex((step) => step.run === 'npm ci --prefix .github/release-please --ignore-scripts');
  assert.ok(install >= 0 && install < steps.findIndex((step) => step.id === 'app'));
  assert.equal(steps[install].env, undefined);
  const commands = steps.filter((step) => step.run?.startsWith('.github/release-please/node_modules/.bin/release-please '));
  assert.deepEqual(commands.map((step) => [step.run.split(' ')[1], step.if]), [
    ['release-pr', "steps.gate.outputs.eligible == 'true'"],
    ['github-release', undefined],
  ], 'the gate decides only the pull request step');
  assert.match(JSON.parse(read('release-please/package.json')).dependencies['release-please'], /^\d+\.\d+\.\d+$/, 'an exact version');
});

// A release package leaves out this lockfile. In CI a missing checkout is a failure, never a quiet skip.
const skipWithoutGit = !existsSync(new URL('../.git', import.meta.url)) && !process.env.GITHUB_ACTIONS && 'not a git checkout';
test('the release-please lockfile pins what it installs', { skip: skipWithoutGit }, () => {
  assert.ok(JSON.parse(read('release-please/package-lock.json')).packages['node_modules/release-please'].integrity);
});
