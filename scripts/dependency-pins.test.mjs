import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';

const json = (path) => JSON.parse(readFileSync(new URL(`../${path}`, import.meta.url), 'utf8'));

test('029: the root and web check the shared contract with the same zod', () => {
  assert.equal(json('package.json').dependencies.zod, json('web/package.json').dependencies.zod);
});

test('027: the miniflare override lasts until miniflare 5, which needs none', () => {
  // Not an exact version: that key lapses on an update. Not "miniflare": that would also change
  // the miniflare 5 inside wrangler.
  const { devDependencies, overrides } = json('server/deploy/backup-sink/package.json');
  assert.match(devDependencies.miniflare, /^4\./, 'delete the miniflare override, and this test');
  assert.deepEqual(overrides['miniflare@4'], { '.': '$miniflare', sharp: '0.35.5', undici: '7.30.1' });
});

// A release package leaves out this lockfile. In CI a missing checkout is a failure, never a quiet skip.
const skipWithoutGit = !existsSync(new URL('../.git', import.meta.url)) && !process.env.GITHUB_ACTIONS && 'not a git checkout';
for (const [folder, skip] of [['web', false], ['.github/release-please', skipWithoutGit]]) test(`V004: ${folder} still needs its css-what override`, { skip }, () => {
  // npm audit needs css-what 8.1.0 (pull request 242), but svgo and css-select ask for 6 and 7.
  assert.equal(json(`${folder}/package.json`).overrides?.['css-what'], '8.1.0');
  const asks = Object.values(json(`${folder}/package-lock.json`).packages).map((p) => p.dependencies?.['css-what']).filter(Boolean);
  assert.ok(asks.some((range) => /^\^[67]\./.test(range)), `delete the css-what override in ${folder}/package.json, and its name here`);
});
