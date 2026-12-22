import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

test('a stale MCP catalog fails the check and leaves no temporary files', t => {
  const work = mkdtempSync(join(tmpdir(), 'mcp-check-'));
  t.after(() => rmSync(work, { recursive: true, force: true }));
  const result = spawnSync(process.execPath, ['scripts/gen-mcp-tools.mjs', '--check', 'package.json'], {
    cwd: join(import.meta.dirname, '..'),
    env: { ...process.env, TMPDIR: work, TEMP: work, TMP: work },
    encoding: 'utf8',
  });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /out of date/);
  assert.deepEqual(readdirSync(work), []);
});
