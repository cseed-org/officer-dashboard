import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { CONTRACTS, GENERATED, endpointsModule, writeEndpoints } from '../web/integrations/endpoints.mjs';

const root = resolve(import.meta.dirname, '..');
test('M-013: MCP freshness accepts a CRLF copy of the generated output', () => {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'mcp-tools-test-'));
  try {
    const file = join(work, 'mcp_tools.json');
    writeFileSync(file, readFileSync(join(root, 'server/internal/api/mcp_tools.json'), 'utf8').replace(/\r?\n/g, '\r\n'));
    assert.match(execFileSync(process.execPath, ['scripts/gen-mcp-tools.mjs', '--check', file], { cwd: root, encoding: 'utf8' }), /up to date/);
  } finally { rmSync(work, { recursive: true, force: true }); }
});

test('M-013: endpoint generation leaves an equivalent CRLF file untouched', () => {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'endpoints-test-'));
  try {
    const file = join(work, 'endpoints.generated.ts');
    const crlf = endpointsModule(readFileSync(CONTRACTS, 'utf8')).replace(/\n/g, '\r\n');
    writeFileSync(file, crlf);
    assert.equal(writeEndpoints(file), false);
    assert.equal(readFileSync(file, 'utf8'), crlf);
  } finally { rmSync(work, { recursive: true, force: true }); }
});

// Here, where nothing has built web/ yet: a build rewrites the file.
test('the committed endpoints.generated.ts matches the contracts', () => {
  const committed = readFileSync(GENERATED, 'utf8').replace(/\r\n/g, '\n');
  assert.ok(committed === endpointsModule(readFileSync(CONTRACTS, 'utf8')),
    'web/src/lib/endpoints.generated.ts is stale: run `npm run build` in web/ and commit the file');
});

test('the older ESLint violations only get fewer', () => {
  const files = JSON.parse(readFileSync(join(root, 'web/eslint-suppressions.json'), 'utf8'));
  const total = Object.values(files).flatMap(Object.values).reduce((sum, { count }) => sum + count, 0);
  assert.ok(total <= 120, `${total} violations, 120 allowed`);
});
