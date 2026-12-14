import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

test('020: the release image carries the licence texts, and NOTICE says where', () => {
  const dockerfile = read('server/Dockerfile');
  assert.match(dockerfile, /^FROM runtime AS release\r?\nCOPY --from=licences \/licenses \/licenses$/m);
  assert.match(read('NOTICE'), /\/licenses\/README\.txt/);
  const checked = /for text in ([^;]+);/.exec(dockerfile)?.[1] ?? '';
  for (const text of ['busybox/LICENSE', 'musl/COPYRIGHT', 'getconf/LICENSE']) {
    assert.ok(read(`scripts/third-party-licenses/${text}`).trim(), text);
    assert.ok(checked.includes(text), `the image build checks ${text}`);
  }
});

test('020: NOTICE credits the icon sets that the icon list names', () => {
  for (const set of ['SVG Logos', 'Dashboard Icons']) {
    assert.ok(read('web/public/link-icons/LICENSES.txt').includes(set));
    assert.ok(read('NOTICE').includes(set));
  }
});

test('020: bundled npm packages get their licence text, and one without fails the build', async (t) => {
  const { default: licenses } = await import('./third-party-licenses.mjs');
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'licences-test-'));
  t.after(() => rmSync(work, { recursive: true, force: true }));
  for (const [path, text] of Object.entries({
    'a/package.json': '{"version":"1.0.0"}', 'a/LICENSE-MIT.txt': 'a text',
    'a/node_modules/@s/b/package.json': '{"version":"2.0.0"}', 'a/node_modules/@s/b/LICENSE': 'b text',
    'bare/package.json': '{"version":"3.0.0"}', 'empty/package.json': '{"version":"4.0.0"}', 'empty/LICENSE': '',
  })) {
    mkdirSync(dirname(join(work, 'node_modules', path)), { recursive: true });
    writeFileSync(join(work, 'node_modules', path), text);
  }
  const build = (...ids) => licenses(join(work, 'out')).generateBundle({}, {
    'x.js': { modules: Object.fromEntries(ids.map((id) => [join(work, id), {}])) }, 'x.css': {},
  });
  build('src/own.ts', 'node_modules/a/x.js', 'node_modules/a/node_modules/@s/b/x.js');
  assert.equal(readFileSync(join(work, 'out/a@1.0.0/LICENSE-MIT.txt'), 'utf8'), 'a text');
  assert.equal(readFileSync(join(work, 'out/@s/b@2.0.0/LICENSE'), 'utf8'), 'b text');
  assert.throws(() => build('node_modules/bare/x.js'), /bare@3\.0\.0 has no licence text/);
  assert.throws(() => build('node_modules/empty/x.js'), /empty@4\.0\.0 has no licence text/);
});

test('021: every font file is in the list with its licence', () => {
  const fonts = readdirSync(new URL('../web/public/fonts/', import.meta.url), { recursive: true }).filter((file) => file.endsWith('.woff2'));
  const list = read('web/public/fonts/LICENSES.txt');
  assert.match(list, /SIL OPEN FONT LICENSE Version 1\.1[^]*PERMISSION & CONDITIONS[^]*DISCLAIMER\r?\nTHE FONT SOFTWARE IS PROVIDED "AS IS"/);
  assert.deepEqual(list.match(/\S+\.woff2/g).sort(), fonts.map((file) => file.replaceAll('\\', '/')).sort());
});
