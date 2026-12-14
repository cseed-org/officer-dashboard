import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parse } from 'yaml';

// D-14 fail-closed layer: the Dependabot odd-major ignore lists in
// .github/dependabot.yml are finite, so they cannot by themselves guarantee
// that a future non-LTS (odd) Node major is never proposed or merged. This
// test is the enforcement: CI goes red if any pinned Node major in the
// repository is odd, or if the ignore ranges stop covering odd majors up to
// the highest pinned major + 10 (the signal to extend the lists).

const read = (rel) => readFileSync(new URL(`../${rel}`, import.meta.url), 'utf8');

const NODE = Number(read('.node-version'));

// Every place a Node major is pinned: { source, major }.
function pinnedNodeMajors() {
  const pins = [{ source: '.node-version', major: NODE }];
  for (const file of ['server/Dockerfile', 'docker/dev.Dockerfile']) {
    const text = read(file);
    for (const match of text.matchAll(/^FROM\s+(?:--platform=\S+\s+)*node:(\d+)/gm)) {
      pins.push({ source: `${file} FROM node:${match[1]}`, major: Number(match[1]) });
    }
  }
  for (const file of ['package.json', 'web/package.json']) {
    const manifest = JSON.parse(read(file));
    const typesNode = manifest.dependencies?.['@types/node'] ?? manifest.devDependencies?.['@types/node'];
    if (typesNode) {
      const major = Number(typesNode.match(/\d+/)[0]);
      pins.push({ source: `${file} @types/node ${typesNode}`, major });
    }
    const engines = manifest.engines?.node;
    if (engines) {
      const lowerBound = engines.match(/(\d+)/);
      assert.ok(lowerBound, `${file} engines.node "${engines}" has no numeric lower bound`);
      pins.push({ source: `${file} engines.node ${engines}`, major: Number(lowerBound[1]) });
    }
  }
  return pins;
}

// Odd majors ignored per Dependabot update entry, parsed from the actual
// dependabot.yml syntax (Bundler-style ranges for docker, X-ranges for npm).
function ignoredOddMajors(update) {
  const covered = new Set();
  for (const rule of update.ignore ?? []) {
    for (const version of rule.versions ?? []) {
      const range = version.match(/^>=\s*(\d+)\s*,\s*<\s*(\d+)$/);
      if (range) {
        for (let m = Number(range[1]); m < Number(range[2]); m += 1) covered.add(m);
        continue;
      }
      const xRange = version.match(/^(\d+)\.x$/);
      assert.ok(xRange, `unrecognized ignore version pattern "${version}"`);
      covered.add(Number(xRange[1]));
    }
  }
  return covered;
}

test('every Node pin equals .node-version', () => {
  assert.deepEqual(pinnedNodeMajors().filter(({ major }) => major !== NODE), [], `.node-version says ${NODE}`);
});

test('every setup-node step reads .node-version', () => {
  const steps = readdirSync(new URL('../.github/workflows/', import.meta.url)).flatMap((name) =>
    Object.values(parse(read(`.github/workflows/${name}`)).jobs)
      .flatMap((job) => job.steps ?? [])
      .filter((step) => step.uses?.startsWith('actions/setup-node@'))
      .map((step) => ({ name, file: step.with?.['node-version-file'], version: step.with?.['node-version'] })));
  assert.ok(steps.length > 0);
  assert.deepEqual(steps.filter(({ file, version }) => file !== '.node-version' || version !== undefined), []);
});

test('every golang image equals the toolchain in server/go.mod', () => {
  const toolchain = read('server/go.mod').match(/^toolchain go(\S+)/m)[1];
  for (const file of ['server/Dockerfile', 'docker/dev.Dockerfile', '.github/workflows/security.yml']) {
    const tags = [...read(file).matchAll(/\bgolang:([\d.]+)/g)].map((match) => match[1]);
    assert.deepEqual([...new Set(tags)], [toolchain], file);
  }
});

test('every pinned Node major is even (LTS)', () => {
  const pins = pinnedNodeMajors();
  for (const { source, major } of pins) {
    assert.equal(major % 2, 0, `${source} pins odd (non-LTS) Node major ${major}; D-14 keeps the repo on even LTS majors`);
  }
});

test('dependabot odd-major ignores stay ahead of the pinned majors', () => {
  const highest = Math.max(...pinnedNodeMajors().map(({ major }) => major));
  const dependabot = parse(read('.github/dependabot.yml'));
  const nodeEntries = dependabot.updates.filter((update) =>
    (update.ignore ?? []).some((rule) => rule['dependency-name'] === 'node' || rule['dependency-name'] === '@types/node'));
  assert.ok(nodeEntries.length >= 3, 'expected docker /server, docker /docker and npm /web ignore entries');
  for (const update of nodeEntries) {
    assert.ok(update.ignore.some((rule) => rule['update-types']?.includes('version-update:semver-major')),
      `${update['package-ecosystem']} ${update.directory} would move one Node pin without the others`);
    const covered = ignoredOddMajors(update);
    for (const major of covered) {
      assert.equal(major % 2, 1, `${update['package-ecosystem']} ${update.directory} ignores even major ${major}; the semver-major rule does that`);
    }
    const first = Math.min(...covered);
    for (let m = first; m <= highest + 10; m += 2) {
      assert.ok(covered.has(m),
        `${update['package-ecosystem']} ${update.directory} does not ignore odd major ${m} ` +
        `(highest pinned major is ${highest}); extend the ignore list in .github/dependabot.yml`);
    }
  }
});
