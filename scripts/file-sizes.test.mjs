import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

// Not a Go test: Go reuses a cached pass when only files outside server/ changed.
const SOURCE = /^(server|scripts|src|web\/(src|integrations|scripts))\/.*\.(go|tsx?|m?js|astro|css|py|sh)$|^(server\/)?scripts\/[^./]+$/;
const limit = (file) => (file.startsWith('web/src/') ? 400 : 800);
const TEST = /_test\.go$|\.test\.\w+$|\/test_\w+\.py$|^scripts\/contract-check\.mjs$/;

test('no source file has over 800 lines (400 under web/src), and the older ones in file-sizes.json only get shorter', () => {
  const root = new URL('../', import.meta.url);
  const long = {};
  for (const file of execFileSync('git', ['ls-files'], { cwd: root, encoding: 'utf8' }).split('\n')) {
    if (!SOURCE.test(file) || TEST.test(file) || file === 'src/core/contracts.ts') continue;
    const source = readFileSync(new URL(file, root), 'utf8');
    const lines = source.split('\n').length - Number(source.endsWith('\n'));
    if (lines > limit(file)) long[file] = lines;
  }
  assert.deepEqual(long, JSON.parse(readFileSync(new URL('file-sizes.json', import.meta.url), 'utf8')),
    'Split growing files to stay within 800 lines (400 under web/src/) or their listed size. ' +
    'For shorter files, lower the count in scripts/file-sizes.json, or remove the entry once the file is within the limit.');
});
