import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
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
