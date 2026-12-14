import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

// Not a Go test: Go reuses a cached pass when only files outside server/ changed.
const SOURCE = /^(server|scripts|src|web\/(src|integrations|scripts))\/.*\.(go|tsx?|m?js|astro|css|py|sh)$|^scripts\/[^./]+$/;
const TEST = /_test\.go$|\.test\.\w+$|\/test_\w+\.py$|\/contract-check\.mjs$/;
// Every new endpoint adds to these.
const CONTRACTS = /\/(contracts|endpoints\.generated)\.ts$/;

test('no source file has over 800 lines, and the older ones in file-sizes.json only get shorter', () => {
  const root = new URL('../', import.meta.url);
  const long = {};
  for (const file of execFileSync('git', ['ls-files'], { cwd: root, encoding: 'utf8' }).split('\n')) {
    if (!SOURCE.test(file) || TEST.test(file) || CONTRACTS.test(file)) continue;
    const lines = readFileSync(new URL(file, root), 'utf8').split('\n').length - 1;
    if (lines > 800) long[file] = lines;
  }
  assert.deepEqual(long, JSON.parse(readFileSync(new URL('file-sizes.json', import.meta.url), 'utf8')),
    'split a file that grew; take one that got shorter into scripts/file-sizes.json');
});
