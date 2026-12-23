import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { ON_REQUEST, SETUPS } from '../web/tests/setups.ts';

// The nightly browser run covers every spec file, and the list of tests that may fail there only gets shorter.

/** Lower this when an entry goes. Never raise it: fix the test instead. */
const CAP = 0;

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');
const specs = readdirSync(new URL('../web/tests/', import.meta.url)).filter((name) => name.endsWith('.spec.ts'));
const quarantine = JSON.parse(read('web/tests/quarantine.json'));

test('every set-up is run, and names spec files that exist', () => {
  // A file that no set-up names runs in `app`.
  const runs = [...read('.github/workflows/e2e-nightly.yml').matchAll(/E2E_SETUP=(\w+)/g)].map((m) => m[1]);
  assert.deepEqual(runs.sort(), ['app', ...Object.keys(SETUPS)].sort());
  assert.deepEqual([...Object.values(SETUPS).flat(), ...ON_REQUEST].filter((file) => !specs.includes(file)), []);
});

test('the quarantine list does not grow', () => {
  assert.equal(quarantine.length, CAP);
});

/** The nightly verdict when every test passes, but those in `skipped` are skipped. */
function verdict(skipped) {
  const dir = mkdtempSync(join(tmpdir(), 'nightly-'));
  try {
    const suites = specs.map((file) => ({ file, specs: [{ title: 'a test', tests: ['phone', 'tablet', 'desktop'].map((projectName) => ({
      projectName, results: [], ...(skipped.includes(file) ? { status: 'skipped', annotations: [{ type: 'skip' }] } : { status: 'expected', annotations: [] }),
    })) }] }));
    writeFileSync(join(dir, 'app.json'), JSON.stringify({ suites, errors: [] }));
    const { status, stdout } = spawnSync(process.execPath, [fileURLToPath(new URL('../web/tests/nightly-summary.mjs', import.meta.url)), dir], { encoding: 'utf8' });
    return { status, idle: stdout.split('### ').find((part) => part.startsWith('Spec files that ran no test'))?.match(/[\w-]+\.spec\.ts/g) ?? [] };
  } finally {
    rmSync(dir, { recursive: true });
  }
}

test('the nightly run accepts a file without a test only when it runs on request', () => {
  assert.deepEqual(verdict(ON_REQUEST), { status: 0, idle: [] });
  assert.deepEqual(verdict([...ON_REQUEST, 'calendar.spec.ts']), { status: 1, idle: ['calendar.spec.ts'] });
});
