import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const json = (path) => JSON.parse(readFileSync(new URL(`../${path}`, import.meta.url), 'utf8'));

test('029: the root and web check the shared contract with the same zod', () => {
  assert.equal(json('package.json').dependencies.zod, json('web/package.json').dependencies.zod);
});
