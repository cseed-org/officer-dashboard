import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { crc32, inflateRawSync } from 'node:zlib';
import { checkFiles } from './check-doc-links.mjs';
import { buildPackage, checkVersion, rewriteLinks, upsertDownloads } from './release-package.mjs';

const root = fileURLToPath(new URL('../', import.meta.url));
const REPO = 'cseed-org/officer-dashboard';
const PNG = Buffer.from('89504e470d0a1a0a0000000d49484452', 'hex');

function git(cwd, ...args) {
  return execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', '-c', 'commit.gpgsign=false',
    '-c', 'tag.gpgsign=false', '-c', 'core.autocrlf=false', ...args], { cwd, encoding: 'utf8' });
}

/** A throwaway repository shaped like this one. `files` overrides or adds to the defaults; null removes. */
function fixture(t, files = {}, { tag = 'v1.2.3' } = {}) {
  const dir = mkdtempSync(path.join(tmpdir(), 'release-package-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const all = {
    '.gitattributes': 'docs/evidence export-ignore\nweb/design/**/*.png export-ignore\n',
    'version.txt': '1.2.3\n',
    'package.json': '{ "name": "root", "version": "1.2.3" }\n',
    'web/package.json': '{ "name": "web", "version": "1.2.3" }\n',
    'README.md': '# Fixture\n\nSee [the guide](docs/guide.md).\n',
    'docs/guide.md': [
      '# Guide',
      'Screenshots are in [evidence/run](evidence/run/).',
      'Read the [notes](evidence/run/README.md#setup).',
      '![Home page](evidence/run/home.png "Home")',
      'An [unrelated link](other.md) and <https://example.org/docs/evidence/x.png> stay.',
      '',
    ].join('\n'),
    'docs/other.md': '# Other\n',
    'docs/evidence/run/README.md': '# Run\n\n## Setup\n',
    'docs/evidence/run/home.png': PNG,
    'web/design/spec.md': '# Design\n',
    'web/design/shots/home.png': PNG,
    'web/public/logo.png': PNG,
    'scripts/update': '#!/usr/bin/env python3\nprint("update")\n',
    ...files,
  };
  for (const [name, content] of Object.entries(all)) {
    if (content === null) continue;
    mkdirSync(path.join(dir, path.dirname(name)), { recursive: true });
    writeFileSync(path.join(dir, name), content);
  }
  git(dir, 'init', '--quiet', '--initial-branch=main');
  git(dir, 'add', '--all');
  git(dir, 'update-index', '--chmod=+x', 'scripts/update');
  git(dir, 'commit', '--quiet', '-m', 'feat: fixture');
  if (tag) git(dir, 'tag', tag);
  return dir;
}

const outDir = (dir) => path.join(dir, 'dist-out');
const build = (dir, options = {}) => buildPackage({ cwd: dir, ref: 'v1.2.3', outDir: outDir(dir), repo: REPO, publishedTags: [], ...options });

/** List and read a .tar.gz with the system tar, independently of the script's own tar code. */
function tarList(dir, name) {
  return execFileSync('tar', ['-tzf', name], { cwd: dir, encoding: 'utf8' }).split(/\r?\n/).filter(Boolean).sort();
}
function tarRead(dir, name, member) {
  return execFileSync('tar', ['-xzOf', name, member], { cwd: dir, encoding: 'utf8' });
}

/** A minimal zip reader: names, Unix modes and CRC-checked contents from the central directory. */
function zipEntries(file) {
  const zip = readFileSync(file);
  const end = zip.lastIndexOf(Buffer.from('504b0506', 'hex'));
  assert.ok(end >= 0, 'zip has an end-of-central-directory record');
  const count = zip.readUInt16LE(end + 10);
  let at = zip.readUInt32LE(end + 16);
  const entries = new Map();
  for (let i = 0; i < count; i += 1) {
    assert.equal(zip.readUInt32LE(at), 0x02014b50, 'central directory entry signature');
    const method = zip.readUInt16LE(at + 10);
    const expectedCrc = zip.readUInt32LE(at + 16);
    const compressed = zip.readUInt32LE(at + 20);
    const nameLength = zip.readUInt16LE(at + 28);
    const skip = zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32);
    const mode = zip.readUInt32LE(at + 38) >>> 16;
    const local = zip.readUInt32LE(at + 42);
    const name = zip.subarray(at + 46, at + 46 + nameLength).toString('utf8');
    assert.equal(zip.readUInt32LE(local), 0x04034b50, 'local header signature');
    const start = local + 30 + zip.readUInt16LE(local + 26) + zip.readUInt16LE(local + 28);
    const raw = zip.subarray(start, start + compressed);
    const data = method === 8 ? inflateRawSync(raw) : raw;
    assert.equal(crc32(data), expectedCrc, `${name}: CRC matches`);
    entries.set(name, { mode, data });
    at += 46 + nameLength + skip;
  }
  return entries;
}

test('the package holds the source without screenshots, in tar.gz and zip with checksums', (t) => {
  const dir = fixture(t);
  const result = build(dir);
  assert.equal(result.version, '1.2.3');
  const out = outDir(dir);
  assert.deepEqual(readdirSync(out).sort(), ['SHA256SUMS', 'officer-dashboard-1.2.3.tar.gz', 'officer-dashboard-1.2.3.zip']);

  const expected = ['.gitattributes', 'README.md', 'docs/guide.md', 'docs/other.md', 'package.json', 'scripts/update',
    'version.txt', 'web/design/spec.md', 'web/package.json', 'web/public/logo.png']
    .map((file) => `officer-dashboard-1.2.3/${file}`).sort();
  assert.deepEqual(tarList(out, 'officer-dashboard-1.2.3.tar.gz'), expected);
  const zip = zipEntries(path.join(out, 'officer-dashboard-1.2.3.zip'));
  assert.deepEqual([...zip.keys()].sort(), expected);

  // Executable scripts stay executable in both formats; ordinary files do not become executable.
  assert.equal(zip.get('officer-dashboard-1.2.3/scripts/update').mode & 0o777, 0o755);
  assert.equal(zip.get('officer-dashboard-1.2.3/version.txt').mode & 0o777, 0o644);
  const verbose = execFileSync('tar', ['-tvzf', 'officer-dashboard-1.2.3.tar.gz'], { cwd: out, encoding: 'utf8' });
  assert.match(verbose, /^-rwxr-xr-x .*scripts\/update$/m);
  assert.match(verbose, /^-rw-r--r-- .*version\.txt$/m);
  assert.deepEqual(zip.get('officer-dashboard-1.2.3/web/public/logo.png').data, PNG, 'binary files survive unchanged');

  const sums = readFileSync(path.join(out, 'SHA256SUMS'), 'utf8');
  for (const name of ['officer-dashboard-1.2.3.tar.gz', 'officer-dashboard-1.2.3.zip']) {
    const digest = createHash('sha256').update(readFileSync(path.join(out, name))).digest('hex');
    assert.ok(sums.includes(`${digest}  ${name}\n`), `SHA256SUMS lists ${name} in sha256sum format`);
  }
});

test('links into docs/evidence point at GitHub at the release tag in the packaged docs', (t) => {
  const dir = fixture(t);
  build(dir);
  const out = outDir(dir);
  const guide = tarRead(out, 'officer-dashboard-1.2.3.tar.gz', 'officer-dashboard-1.2.3/docs/guide.md');
  assert.equal(guide, [
    '# Guide',
    'Screenshots are in [evidence/run](https://github.com/cseed-org/officer-dashboard/tree/v1.2.3/docs/evidence/run/).',
    'Read the [notes](https://github.com/cseed-org/officer-dashboard/blob/v1.2.3/docs/evidence/run/README.md#setup).',
    '![Home page](https://github.com/cseed-org/officer-dashboard/raw/v1.2.3/docs/evidence/run/home.png "Home")',
    'An [unrelated link](other.md) and <https://example.org/docs/evidence/x.png> stay.',
    '',
  ].join('\n'));
  const zip = zipEntries(path.join(out, 'officer-dashboard-1.2.3.zip'));
  assert.equal(zip.get('officer-dashboard-1.2.3/docs/guide.md').data.toString('utf8'), guide, 'both formats carry the same docs');
  assert.match(readFileSync(path.join(dir, 'docs/guide.md'), 'utf8'), /\]\(evidence\/run\/\)/, 'the repository copy is untouched');
});

test('evidence links are rewritten wherever Markdown can hold them', () => {
  const at = { repo: REPO, ref: 'v9.9.9' };
  const base = 'https://github.com/cseed-org/officer-dashboard';
  const cases = [
    // [file, input, expected]
    ['README.md', '[shots](docs/evidence/a/)', `[shots](${base}/tree/v9.9.9/docs/evidence/a/)`],
    ['README.md', '[shots](./docs/evidence)', `[shots](${base}/tree/v9.9.9/docs/evidence)`],
    ['docs/deploy/x.md', '[shot](../evidence/a/b.png)', `[shot](${base}/blob/v9.9.9/docs/evidence/a/b.png)`],
    ['docs/x.md', '[![alt](evidence/a.png)](evidence/a.png)', `[![alt](${base}/raw/v9.9.9/docs/evidence/a.png)](${base}/blob/v9.9.9/docs/evidence/a.png)`],
    ['docs/x.md', '[a [nested] label](evidence/a.md) and ![shot](evidence/b.png)', `[a [nested] label](${base}/blob/v9.9.9/docs/evidence/a.md) and ![shot](${base}/raw/v9.9.9/docs/evidence/b.png)`],
    ['docs/x.md', '[ref]: evidence/a.md\n', `[ref]: ${base}/blob/v9.9.9/docs/evidence/a.md\n`],
    ['docs/x.md', '<img src="evidence/a.gif" alt="demo">', `<img src="${base}/raw/v9.9.9/docs/evidence/a.gif" alt="demo">`],
    ['docs/x.md', '<a href="evidence/a/README.md">notes</a>', `<a href="${base}/blob/v9.9.9/docs/evidence/a/README.md">notes</a>`],
    ['docs/x.md', '[root-relative](/docs/evidence/a.md)', `[root-relative](${base}/blob/v9.9.9/docs/evidence/a.md)`],
    // Not links into docs/evidence: left exactly as written.
    ['docs/x.md', 'Screenshots: `docs/evidence/org-calendar/`.', 'Screenshots: `docs/evidence/org-calendar/`.'],
    ['docs/x.md', '[other](evidence.md) [up](../README.md) [abs](https://example.org/evidence/a.png)', '[other](evidence.md) [up](../README.md) [abs](https://example.org/evidence/a.png)'],
    ['web/x.md', '[own folder](evidence/a.png)', '[own folder](evidence/a.png)'],
  ];
  for (const [file, input, expected] of cases) {
    assert.equal(rewriteLinks(input, file, at), expected, `${file}: ${input}`);
  }
});

test('links to any file the package leaves out point at GitHub at the release tag', (t) => {
  const dir = fixture(t, {
    '.gitattributes': 'docs/evidence export-ignore\nweb/design/**/*.png export-ignore\n*_test.go export-ignore\nweb/tests export-ignore\ntools/Smoke export-ignore\n',
    'server/main.go': 'package main\n', 'server/main_test.go': 'package main\n', 'web/tests/a.spec.ts': '', 'tools/Smoke': '',
    'docs/other.md': '[test](../server/main_test.go#L3) [specs](../web/tests) [specs](../web/tests/) [tool](../tools/Smoke) [folder](../tools)\n'
      + '[code](../server/main.go) [server](../server) [gone](../server/gone_test.go) `../web/tests`\n\n[ref]: ../server/main_test.go\n',
  });
  build(dir);
  const url = 'https://github.com/cseed-org/officer-dashboard';
  assert.equal(tarRead(outDir(dir), 'officer-dashboard-1.2.3.tar.gz', 'officer-dashboard-1.2.3/docs/other.md'),
    `[test](${url}/blob/v1.2.3/server/main_test.go#L3) [specs](${url}/tree/v1.2.3/web/tests) [specs](${url}/tree/v1.2.3/web/tests/) [tool](${url}/blob/v1.2.3/tools/Smoke) [folder](${url}/tree/v1.2.3/tools)\n`
      + `[code](../server/main.go) [server](../server) [gone](../server/gone_test.go) \`../web/tests\`\n\n[ref]: ${url}/blob/v1.2.3/server/main_test.go\n`);
});

test('packaging fails on an image outside web/public that is not one of the four allowed', (t) => {
  const dir = fixture(t, { 'docs/new-shots/page.png': PNG, 'web/src/hero.JPG': PNG, 'docs/images/cseed-logo-white.png.bak.png': PNG, 'web/design/images/brand/extra.mp4': PNG });
  assert.throws(() => build(dir), (error) => {
    assert.match(error.message, /docs\/new-shots\/page\.png/);
    assert.match(error.message, /web\/src\/hero\.JPG/);
    assert.match(error.message, /cseed-logo-white\.png\.bak\.png/);
    assert.match(error.message, /brand\/extra\.mp4/);
    assert.match(error.message, /export-ignore/);
    return true;
  });
  assert.deepEqual(readdirSync(dir).includes('dist-out') ? readdirSync(outDir(dir)) : [], [], 'nothing is written on failure');
});

test('packaging fails on a link into docs/evidence it cannot rewrite, instead of shipping it dead', (t) => {
  for (const html of ['<img src=evidence/run/home.png>', '<img src = "evidence/run/home.png">', "<a href= 'evidence/run/README.md'>notes</a>"]) {
    const dir = fixture(t, { 'docs/other.md': `# Other\n\n${html}\n` });
    assert.throws(() => build(dir), /docs\/other\.md: link\(s\) to files the package leaves out could not be rewritten: evidence\/run\//, html);
    assert.equal(existsSync(outDir(dir)), false, 'nothing is written on failure');
  }
  // The same shapes pointing elsewhere are not this check's business.
  assert.doesNotThrow(() => build(fixture(t, { 'docs/other.md': '# Other\n\n<img src=../web/public/logo.png> <a href = "guide.md">guide</a>\n' })));
});

test('packaging fails on a file name outside printable ASCII', (t) => {
  const dir = fixture(t, { 'docs/ünï/ファイル.md': '# Named\n' });
  assert.throws(() => build(dir), (error) => {
    assert.ok(error.message.includes('docs/ünï/ファイル.md'), error.message);
    assert.match(error.message, /ASCII/);
    return true;
  });
  assert.equal(existsSync(outDir(dir)), false, 'nothing is written on failure');
});

test('packaging fails when the package is over the size ceiling', (t) => {
  const dir = fixture(t);
  assert.throws(() => build(dir, { maxBytes: 200 }), /larger than the 200-byte ceiling/);
  assert.doesNotThrow(() => build(dir, { maxBytes: 1024 * 1024 }));
});

test('the release number must match version.txt and both package.json files', (t) => {
  const next = { 'version.txt': '1.2.4\n', 'package.json': '{ "version": "1.2.4" }\n', 'web/package.json': '{ "version": "1.2.4" }\n' };
  assert.throws(() => build(fixture(t, next)), /v1\.2\.3.*version\.txt.*1\.2\.4/s);
  assert.throws(() => build(fixture(t, { 'version.txt': '1.2.4\n' })), /package\.json.*1\.2\.3.*version\.txt.*1\.2\.4/s);
  assert.throws(() => build(fixture(t, { 'package.json': '{ "version": "1.2.2" }\n' })), /package\.json.*1\.2\.2/s);
  assert.throws(() => build(fixture(t, { 'web/package.json': '{ "version": "1.3.0" }\n' })), /web\/package\.json.*1\.3\.0/s);
  assert.throws(() => build(fixture(t, { 'version.txt': null })), /version\.txt/);
});

test('the release number must be greater than every earlier published stable release', () => {
  const files = { versionTxt: '1.10.0\n', packageJson: '{"version":"1.10.0"}', webPackageJson: '{"version":"1.10.0"}' };
  const check = (options) => checkVersion({ ref: 'v1.10.0', ...files, ...options });
  assert.equal(check({ publishedTags: ['v1.9.9', 'v1.2.0', 'v0.15.0'] }), '1.10.0', 'numeric, not text, comparison');
  assert.equal(check({ publishedTags: ['v1.10.0', 'v1.9.0'] }), '1.10.0', 'its own release is not an earlier one');
  assert.equal(check({ publishedTags: ['v1.9.0', 'v2.0.0-rc.1', 'nightly', ''] }), '1.10.0', 'only stable vX.Y.Z releases count');
  assert.throws(() => check({ publishedTags: ['v1.9.0', 'v1.10.1'] }), /v1\.10\.0 is not greater than the published release v1\.10\.1/);
  assert.throws(() => check({ publishedTags: ['v2.0.0'] }), /not greater than the published release v2\.0\.0/);
  assert.equal(check({ publishedTags: ['v2.0.0'], backfill: true }), '1.10.0', 'a manual backfill of an older tag skips the ordering check');
  assert.throws(() => check({}), /published releases/, 'the ordering check is never skipped by leaving the list out');
  assert.throws(() => checkVersion({ ref: 'v1.10', ...files, publishedTags: [] }), /vX\.Y\.Z/);
  assert.throws(() => checkVersion({ ref: 'v01.10.0', ...files, publishedTags: [] }), /vX\.Y\.Z/);
  assert.throws(() => checkVersion({ ref: 'HEAD', ...files, publishedTags: [] }), /vX\.Y\.Z/);
  assert.equal(checkVersion({ ref: 'HEAD', ...files, snapshot: true }), '1.10.0', 'a local snapshot of an untagged commit is named from version.txt');
});

test('the Downloads section is added once and replaced on a rerun', () => {
  const notes = '## [1.2.3](https://example.org/compare)\n\n### Features\n\n* something new\n';
  const first = upsertDownloads(notes, { repo: REPO, tag: 'v1.2.3', version: '1.2.3' });
  assert.ok(first.startsWith(notes.trimEnd()), 'release-please notes stay first and unchanged');
  for (const expected of [
    '## Downloads',
    '[officer-dashboard-1.2.3.tar.gz](https://github.com/cseed-org/officer-dashboard/releases/download/v1.2.3/officer-dashboard-1.2.3.tar.gz)',
    '[officer-dashboard-1.2.3.zip](https://github.com/cseed-org/officer-dashboard/releases/download/v1.2.3/officer-dashboard-1.2.3.zip)',
    '[SHA256SUMS](https://github.com/cseed-org/officer-dashboard/releases/download/v1.2.3/SHA256SUMS): finds a damaged download',
    '`gh attestation verify <file> --repo cseed-org/officer-dashboard --signer-workflow cseed-org/officer-dashboard/.github/workflows/release-package.yml`',
    'https://github.com/cseed-org/officer-dashboard/tree/v1.2.3/docs',
    '`ghcr.io/cseed-org/officer-dashboard:1.2.3`',
  ]) assert.ok(first.includes(expected), `Downloads names ${expected}`);
  assert.equal(upsertDownloads(first, { repo: REPO, tag: 'v1.2.3', version: '1.2.3' }), first, 'a rerun changes nothing');
  assert.equal(upsertDownloads(first.replace(/\n/g, '\r\n'), { repo: REPO, tag: 'v1.2.3', version: '1.2.3' }), first, 'GitHub CRLF bodies are handled');
  const edited = first.replace('officer-dashboard-1.2.3.zip]', 'stale]') + '\nA maintainer note added by hand.\n';
  const again = upsertDownloads(edited, { repo: REPO, tag: 'v1.2.3', version: '1.2.3' });
  assert.equal(again.match(/## Downloads/g).length, 1, 'never a second section');
  assert.ok(!again.includes('stale]'), 'the section is rebuilt between its markers');
  assert.ok(again.includes('A maintainer note added by hand.'), 'text outside the markers is kept');
  assert.equal(upsertDownloads('', { repo: REPO, tag: 'v1.2.3', version: '1.2.3' }).startsWith('<!-- release-package:start -->'), true);
});

test('this repository at HEAD packages without screenshots and with docs links that open', (t) => {
  const out = mkdtempSync(path.join(tmpdir(), 'release-package-head-'));
  t.after(() => rmSync(out, { recursive: true, force: true }));
  const result = buildPackage({ cwd: root, ref: 'HEAD', outDir: out, repo: REPO, snapshot: true });
  const version = readFileSync(new URL('../version.txt', import.meta.url), 'utf8').trim();
  assert.equal(result.version, version);
  const prefix = `officer-dashboard-${version}/`;
  const files = tarList(out, `officer-dashboard-${version}.tar.gz`);
  assert.ok(files.every((file) => file.startsWith(prefix)), 'one top-level folder named for the version');
  const names = files.map((file) => file.slice(prefix.length));
  assert.deepEqual(names.filter((file) => file.startsWith('docs/evidence')), [], 'no docs/evidence');
  assert.deepEqual(names.filter((file) => /\.(png|jpe?g|gif|webp|svg)$/i.test(file) && !file.startsWith('web/public/')).sort(), ['docs/images/cseed-logo-white.png',
    'web/design/images/brand/buildher-tall.webp', 'web/design/images/brand/buildher-wide.webp', 'web/design/images/brand/community-tall.webp'], 'no screenshots');
  assert.ok(names.includes('web/public/favicon.ico') && names.some((file) => /^web\/public\/.*\.png$/.test(file)), 'web/public images stay');
  for (const kept of ['README.md', 'scripts/setup', 'scripts/release-package.mjs', 'server/go.mod', 'web/package.json', 'src/core/contracts.ts', 'docs/releases.md']) {
    assert.ok(names.includes(kept), `${kept} is in the package`);
  }
  const mcp = tarRead(out, `officer-dashboard-${version}.tar.gz`, `${prefix}docs/mcp.md`);
  assert.ok(mcp.includes('](https://github.com/cseed-org/officer-dashboard/blob/v1.1.1/docs/evidence/mcp-agents/README.md)'), 'the archive link is kept as written');
  assert.doesNotMatch(mcp, /\]\(evidence\//);
  assert.ok(result.unpackedBytes < 15 * 1024 * 1024, `unpacked size ${result.unpackedBytes} stays under 15 MB`);
});

// What a test is, by its path or by what it loads, so that a new kind of test file is caught too.
const TEST_PATH = /(^|\/)(tests?|__tests__|testdata|e2e|fixtures)\/|_test\.\w+$|\.(test|spec|bench|fixture|stories)\.\w+$|(^|\/)(test_|conftest)[^/]*\.py$|(^|\/)(compose\.e2e|fake-|playwright\.)|[-_]e2e\.|(rehearsal|roundtrip|smoke)\.m?js$|^server\/internal\/(.*\/)?\w*(fake|mock|test)\//;
const TEST_CODE = [
  [/\.go$/, /^\s*(\w+ )?"(testing|net\/http\/httptest)"$/m],
  [/\.([cm]?[jt]sx?|astro)$/, /(from|import|require\()\s*['"](node:test|vitest|@playwright\/test|preact-render-to-string)/],
  [/\.py$/, /^\s*(import|from) (unittest|pytest)\b/m],
];
// Left out for another reason.
const NOT_TESTS = ['.github/release-please/package-lock.json', 'scripts/file-sizes.json'];

test('this repository at HEAD packages no tests, and everything else', (t) => {
  const out = mkdtempSync(path.join(tmpdir(), 'release-package-tests-'));
  t.after(() => rmSync(out, { recursive: true, force: true }));
  const { version } = buildPackage({ cwd: root, ref: 'HEAD', outDir: out, repo: REPO, snapshot: true });
  const prefix = `officer-dashboard-${version}/`;
  const files = new Map([...zipEntries(path.join(out, `officer-dashboard-${version}.zip`))].map(([name, { data }]) => [name.slice(prefix.length), data.toString('utf8')]));
  const names = [...files.keys()];
  const has = (name) => files.has(name) || names.some((file) => file.startsWith(`${name}/`));

  // Building the image runs these: `go test` passes when there are none, so the check would vanish unseen.
  const tracked = git(root, 'ls-tree', '-r', '--name-only', '-z', 'HEAD').split('\0').filter(Boolean);
  const dockerfile = files.get('server/Dockerfile');
  const tested = [...dockerfile.matchAll(/^RUN go test .* \.\/(\S+?)\/?$/gm)].map((match) => `server/${match[1]}/`);
  assert.deepEqual(tested, ['server/internal/setup/sinkbundle/']);
  const imageTests = tracked.filter((file) => /_test\.go$/.test(file) && tested.includes(file.slice(0, file.lastIndexOf('/') + 1)));
  assert.ok(imageTests.length >= 4, imageTests.join());
  assert.deepEqual(imageTests.filter((file) => !files.has(file)), [], 'the image build needs these tests');

  const isTest = (file, text) => TEST_PATH.test(file) || TEST_CODE.some(([name, code]) => name.test(file) && code.test(text));
  const shipped = names.filter((file) => !imageTests.includes(file) && isTest(file, files.get(file)));
  assert.deepEqual(shipped, [], 'export-ignore these tests in .gitattributes');
  const missing = tracked.filter((file) => !files.has(file) && !NOT_TESTS.includes(file) && !TEST_PATH.test(file));
  assert.deepEqual(missing, [], 'these are not tests: .gitattributes must not leave them out');

  // A Go package that no packaged code imports is a test helper with a new kind of name.
  const goCode = names.filter((file) => file.endsWith('.go') && !imageTests.includes(file));
  const imported = new Set(goCode.flatMap((file) => [...files.get(file).matchAll(/"officerdashboard\/([^"]+)"/g)].map((match) => `server/${match[1]}`)));
  const packages = [...new Set(goCode.map((file) => path.posix.dirname(file)))].filter((folder) => folder.startsWith('server/internal/'));
  assert.ok(packages.length > 20);
  assert.deepEqual(packages.filter((folder) => !imported.has(folder)), [], 'only tests import these packages: export-ignore them');
  assert.deepEqual([...imported].filter((folder) => !packages.includes(folder)), [], 'packaged code imports these packages');

  // What packaged code, image builds, npm scripts and the production Compose files name is there.
  const needs = [];
  const need = (from, target) => { if (!has(path.posix.normalize(target).replace(/\/$/, ''))) needs.push(`${from}: ${target}`); };
  for (const [file, text] of files) {
    const folder = path.posix.dirname(file);
    if (/\.([cm]?[jt]sx?|astro)$/.test(file)) {
      for (const [, target] of text.matchAll(/^\s*(?:import|export|\} from)\b[^'"\n]*['"](\.{1,2}\/[^'"\n?]+)['"]/gm)) {
        const at = path.posix.join(folder, target);
        if (!['', '.ts', '.tsx', '.mjs', '/index.ts', '/index.tsx'].some((end) => files.has(at + end))) needs.push(`${file}: ${target}`);
      }
    }
    if (file.endsWith('.go')) {
      for (const [, target] of text.matchAll(/^\/\/go:embed (\S+)$/gm)) if (target !== 'all:dist') need(file, `${folder}/${target.replace(/\/\*[^/]*$/, '')}`);
    }
    if (/Dockerfile$/.test(file)) {
      for (const [, sources] of text.matchAll(/^COPY (?!--from)(.+) \S+$/gm)) for (const source of sources.split(' ')) need(file, source);
    }
  }
  for (const folder of ['', 'web/', 'server/deploy/backup-sink/']) {
    for (const command of Object.values(JSON.parse(files.get(`${folder}package.json`)).scripts)) {
      for (const [, script] of command.matchAll(/\bnode (\S+\.mjs)\b/g)) need(`${folder}package.json`, folder + script);
    }
  }
  assert.deepEqual(needs, [], 'packaged files need these');
  for (const kept of ['compose.dev.yaml', 'docker/dev.Dockerfile', 'scripts/hostlib.py', 'scripts/update', 'scripts/restore-from-d1', 'scripts/buildspace-discord-stub.mjs', 'scripts/contract-check.mjs',
    'server/deploy/compose.cloudflare.yml', 'server/deploy/backup.py', 'server/cmd/dashboard/seed_local.go', 'server/internal/api/devauth_on.go', 'server/internal/seed/data.go', 'web/tsconfig.json']) {
    assert.ok(files.has(kept), `${kept} is in the package`);
  }
});

test('every relative link in the packaged docs opens', (t) => {
  const out = mkdtempSync(path.join(tmpdir(), 'release-package-links-'));
  t.after(() => rmSync(out, { recursive: true, force: true }));
  const { version } = buildPackage({ cwd: root, ref: 'HEAD', outDir: out, repo: REPO, snapshot: true });
  execFileSync('tar', ['-xzf', `officer-dashboard-${version}.tar.gz`], { cwd: out });
  const unpacked = path.join(out, `officer-dashboard-${version}`);
  const docs = readdirSync(unpacked, { recursive: true }).map((file) => file.replaceAll('\\', '/')).filter((file) => file.endsWith('.md'));
  const { checked, failures } = checkFiles(unpacked, docs);
  assert.deepEqual(failures, []);
  assert.ok(checked > 100, `${checked} links`);
});
