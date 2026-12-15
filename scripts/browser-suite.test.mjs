import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { SETUPS } from '../web/tests/setups.ts';

// The nightly browser run covers every spec file, and the list of tests that may fail there only gets shorter.

/** Lower this when an entry goes. Never raise it: fix the test instead. */
const CAP = 11;

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');
const specs = readdirSync(new URL('../web/tests/', import.meta.url)).filter((name) => name.endsWith('.spec.ts'));
const quarantine = JSON.parse(read('web/tests/quarantine.json'));

test('every set-up is run, and names spec files that exist', () => {
  // A file that no set-up names runs in `app`.
  const runs = [...read('.github/workflows/e2e-nightly.yml').matchAll(/E2E_SETUP=(\w+)/g)].map((m) => m[1]);
  assert.deepEqual(runs.sort(), ['app', ...Object.keys(SETUPS)].sort());
  assert.deepEqual(Object.values(SETUPS).flat().filter((file) => !specs.includes(file)), []);
});

test('the quarantine list does not grow', () => {
  assert.equal(quarantine.length, CAP);
});
