import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { ciRun, digest, digestArtifact, publishJob, tags, versionTag } from './release-image.mjs';

const D1 = `sha256:${'a'.repeat(64)}`;
const D2 = `sha256:${'b'.repeat(64)}`;

// Rows: label, arguments, expected result (an Error pattern when it must throw).
function table(decide, rows) {
  for (const [label, args, expected] of rows) {
    if (expected instanceof RegExp) assert.throws(() => decide(...args), expected, label);
    else assert.equal(decide(...args), expected, label);
  }
}

test('CI run: the newest run decides, and only a successful one is used', () => {
  const run = (id, over) => ({ id, run_number: id, run_attempt: 1, status: 'completed', conclusion: 'success', ...over });
  const running = { status: 'in_progress', conclusion: null };
  table((...runs) => ciRun({ workflow_runs: runs }), [
    ['none yet', [], 'waiting'],
    ['running', [run(1, running)], 'waiting'],
    ['latest attempt', [run(1, { run_attempt: 3 })], '1 3'],
    ['newest by number, not by position', [run(9), run(10), run(8)], '10 1'],
    ['an older success does not stand in', [run(1), run(2, running)], 'waiting'],
    ['failed', [run(1), run(2, { conclusion: 'failure' })], /Main CI failed/],
    ['cancelled', [run(1, { conclusion: 'cancelled' })], /Main CI failed/],
  ]);
  assert.throws(() => ciRun({ message: 'Server Error' }));
});

test('publish job: must have succeeded, on any page of the attempt', () => {
  const page = (name, conclusion) => ({ jobs: [{ name, conclusion }] });
  table(publishJob, [
    ['second page', [[page('web', 'success'), page('publish', 'success')]], 'published'],
    ['missing', [[page('web', 'success')]], /publish job did not/],
    ['skipped', [[page('publish', 'skipped')]], /publish job did not/],
    ['failed', [[page('publish', 'failure')]], /publish job did not/],
  ]);
});

test('digest artifact: exactly one unexpired artifact, of the validated attempt', () => {
  const page = (...artifacts) => ({ artifacts: artifacts.map(([id, name, expired = false]) => ({ id, name, expired })) });
  const one = [1, 'image-digest-1'];
  table(digestArtifact, [
    ['second page', [[page([9, 'web-dist']), page(one)], '1'], 1],
    ['the other attempt is ignored', [[page(one, [2, 'image-digest-2'])], '2'], 2],
    ['an expired twin does not count', [[page([2, 'image-digest-1', true], one)], '1'], 1],
    ['missing', [[page([9, 'web-dist'])], '1'], /found 0/],
    ['expired', [[page([1, 'image-digest-1', true])], '1'], /found 0/],
    ['wrong attempt', [[page(one)], '2'], /found 0/],
    ['longer name', [[page([1, 'image-digest-11'])], '1'], /found 0/],
    ['duplicate', [[page(one), page([2, 'image-digest-1'])], '1'], /found 2/],
  ]);
  assert.throws(() => digestArtifact([{ message: 'Server Error' }], '1'));
});

test('recorded digest: one sha256 value', () => {
  table(digest, [
    ['trailing newline', [`${D1}\r\n`], D1],
    ...['', 'latest', D1.slice(0, -1), `${D1}0`, D1.toUpperCase(), `${D1}\n${D2}`, `${D1.slice(0, -1)}\u00a0a`].map((text) => [text, [text], /malformed/]),
  ]);
});

test('registry reply: absent needs a 404 with MANIFEST_UNKNOWN, anything unclear retries or throws', () => {
  const header = (value) => `HTTP/2 200 \r\ndocker-content-digest: ${value}\r\n\r\n`;
  const unknown = '{"errors":[{"code":"MANIFEST_UNKNOWN"}]}';
  table(versionTag, [
    ['200, same digest', [D1, '200', header(D1), ''], 'same'],
    ['200, title-case header', [D1, '200', `Docker-Content-Digest: ${D1}\r\n`, ''], 'same'],
    ['200, another digest', [D1, '200', header(D2), ''], /refusing to replace a different build/],
    ['200, malformed digest', [D1, '200', header('sha256:abc'), ''], /without a valid Docker-Content-Digest/],
    ['200, no digest', [D1, '200', '', ''], /without a valid Docker-Content-Digest/],
    ['404 MANIFEST_UNKNOWN', [D1, '404', '', unknown], 'absent'],
    ['404 for another reason that mentions the code', [D1, '404', '', '{"errors":[{"code":"NAME_UNKNOWN","message":"not MANIFEST_UNKNOWN"}]}'], 'retry'],
    ['404 with a second error', [D1, '404', '', '{"errors":[{"code":"MANIFEST_UNKNOWN"},{"code":"DENIED"}]}'], 'retry'],
    ['404 page that mentions the code', [D1, '404', '', '<h1>MANIFEST_UNKNOWN</h1>'], 'retry'],
    ['auth error', [D1, '401', '', ''], 'retry'],
    ['server error, whatever its body', [D1, '503', '', unknown], 'retry'],
    ['no reply, old body left behind', [D1, '000', '', unknown], 'retry'],
  ]);
});

test('alias precedence: an alias moves only when no newer published stable release is in its scope', () => {
  const release = (tag_name) => ({ tag_name, draft: false, prerelease: false });
  const all = '1.2.3 latest 1.2 1';
  table((version, ...releases) => tags([[], releases], version).replaceAll('\n', ' '), [
    ['newest', ['1.2.3', release('v1.2.3'), release('v1.1.9'), release('v0.9.0')], all],
    ['newer patch', ['1.2.3', release('v1.2.4'), release('v1.2.3')], '1.2.3'],
    ['newer minor', ['1.2.3', release('v1.3.0')], '1.2.3 1.2'],
    ['newer major', ['1.2.3', release('v2.0.0')], '1.2.3 1.2 1'],
    ['1.10 is above 1.9', ['1.9.0', release('v1.10.0')], '1.9.0 1.9'],
    ['1.9 is below 1.10', ['1.10.0', release('v1.9.0')], '1.10.0 latest 1.10 1'],
    ['1.10 is not in the scope of 1.1, nor 10 in that of 1', ['1.1.0', release('v10.0.0')], '1.1.0 1.1 1'],
    ['major 0 has no major alias', ['0.24.1', release('v0.24.0')], '0.24.1 latest 0.24'],
    ['draft', ['1.2.3', { ...release('v1.2.4'), draft: true }], all],
    ['prerelease', ['1.2.3', { ...release('v1.2.4'), prerelease: true }], all],
    ...['v1.2.4-rc.1', '1.2.4', 'v1.2', 'v01.2.4'].map((tag) => [tag, ['1.2.3', release(tag)], all]),
  ]);
  assert.throws(() => tags([{ message: 'Server Error' }], '1.2.3'));
});

test('command line: the result on stdout, or one ::error:: line, exit 1 and no output', () => {
  const run = (input, ...args) => {
    const { status, stdout, stderr } = spawnSync(process.execPath, [fileURLToPath(new URL('release-image.mjs', import.meta.url)), ...args], { input, encoding: 'utf8' });
    return [status, stdout, stderr];
  };
  assert.deepEqual(run('[[]]', 'tags', '0.1.0'), [0, '0.1.0\nlatest\n0.1\n', '']);
  for (const [input, command] of [['', 'ci-run'], ['<h1>\n::warning::x', 'publish-job'], ['x', 'digest'], ['', 'unknown']]) {
    const [status, stdout, stderr] = run(input, command);
    assert.deepEqual([status, stdout], [1, ''], command);
    assert.match(stderr, /^::error::[^\n]+\n$/, command);
  }
});
