import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';
import { build } from 'esbuild';
import { droppedKeys } from './contract-helpers.mjs';

// The Access sync take-over's real server responses, recorded by
// server/internal/api/access_sync_contract_test.go (which fails when the server's output drifts
// from the recording), parsed here with both published contracts. The contract check runs the
// release binary with the sync off, so it never sees these (#135 review 2, R2-1).

const root = resolve(import.meta.dirname, '..');
const recorded = JSON.parse(readFileSync(join(root, 'server/internal/api/testdata/access-sync-contract.json'), 'utf8'));

async function contracts() {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'access-sync-contract-'));
  try {
    const out = {};
    for (const [name, file] of [['core', 'src/core/contracts.ts'], ['web', 'web/src/lib/contracts.ts']]) {
      const bundle = join(work, `${name}.mjs`);
      await build({ entryPoints: [join(root, file)], bundle: true, format: 'esm', platform: 'node', outfile: bundle, logLevel: 'error' });
      out[name] = await import(pathToFileURL(bundle).href);
    }
    return out;
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}
const both = await contracts();

for (const [side, c] of Object.entries(both)) {
  for (const name of ['accessSyncStatus', 'accessSyncTakeOverPreview', 'accessSyncTakeOver', 'accessSyncRelease']) {
    test(`${side} contract: the real ${name} response parses, and keeps every field the server sends`, () => {
      const raw = recorded[name];
      assert.ok(raw, `${name} was not recorded`);
      const parsed = c.ENDPOINTS[name].response.safeParse(raw);
      assert.ok(parsed.success, `${name}: ${JSON.stringify(parsed.error?.issues?.slice(0, 3))}`);
      assert.deepEqual(droppedKeys(raw, parsed.data), [], `${name}: fields the server sends that the contract drops`);
    });
  }

  test(`${side} contract: a take-over refusal is a published ApiError with a documented reason`, () => {
    const parsed = c.ApiError.safeParse(recorded.refusal);
    assert.ok(parsed.success, JSON.stringify(parsed.error?.issues));
    assert.ok(c.AccessTakeOverRefusal.safeParse(recorded.refusal.error.details).success, JSON.stringify(recorded.refusal.error.details));
  });

  test(`${side} contract: every reason the server can give for a refused take-over or release is documented`, () => {
    const source = readFileSync(join(root, 'server/internal/accesssync/takeover.go'), 'utf8');
    const reasons = new Set([...source.matchAll(/refuse\(\d+,\s*"([a-z_]+)"/g)].map((m) => m[1]));
    for (const m of source.matchAll(/Refused\w+\s*=\s*"([a-z_]+)"/g)) reasons.add(m[1]);
    assert.ok(reasons.size >= 15, `found only ${reasons.size} reasons: the pattern is stale`);
    const documented = new Set(c.AccessTakeOverRefusal.shape.reason.options);
    assert.deepEqual([...reasons].filter((r) => !documented.has(r)), []);
  });
}
