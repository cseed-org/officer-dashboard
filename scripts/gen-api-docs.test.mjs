import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { CONTRACTS } from '../web/integrations/endpoints.mjs';
import { endpointTable, loadContracts } from './gen-api-docs.mjs';

const root = resolve(import.meta.dirname, '..');
const guide = readFileSync(join(root, 'docs/api.md'), 'utf8').replace(/\r\n/g, '\n');

function check(text) {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'api-docs-test-'));
  try {
    const file = join(work, 'api.md');
    writeFileSync(file, text);
    return spawnSync(process.execPath, ['scripts/gen-api-docs.mjs', '--check', file], { cwd: root, encoding: 'utf8' });
  } finally { rmSync(work, { recursive: true, force: true }); }
}

test('--check fails on a stale endpoint table', () => {
  const stale = guide.replace('| GET | `/api/health` | public |', '| GET | `/api/health` | officer |');
  assert.notEqual(stale, guide);
  const result = check(stale);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /out of date/);
});

test('--check accepts a CRLF copy of the guide', () => {
  const result = check(guide.replace(/\n/g, '\r\n'));
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /up to date/);
});

test('--check fails when the markers are missing', () => {
  const result = check(guide.replace('<!-- endpoints:end -->', ''));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /markers not found/);
});

test('a note for an unknown endpoint fails', async () => {
  const contracts = await loadContracts();
  assert.throws(() => endpointTable(readFileSync(CONTRACTS, 'utf8'), contracts, { noSuchEndpoint: 'x' }), /NOTES\.noSuchEndpoint: no such endpoint/);
  assert.throws(() => endpointTable(readFileSync(CONTRACTS, 'utf8'), contracts, {}, { noSuchEndpoint: 'x' }), /WHO\.noSuchEndpoint: no such endpoint/);
});
