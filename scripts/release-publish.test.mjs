import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parse } from 'yaml';

const load = (file) => parse(readFileSync(new URL(`../.github/workflows/${file}`, import.meta.url), 'utf8'));
const publish = load('release-publish.yml');
const ci = load('ci.yml');
const steps = publish.jobs['release-image'].steps;
const gate = steps.find((step) => step.id === 'release');
const digest = steps.find((step) => step.id === 'digest');
const promote = steps.find((step) => step.id === 'image');

test('digest artifact comes from the run-level route, pinned to the validated attempt', () => {
  assert.match(gate.run, /attempts\/\$run_attempt\/jobs/, 'attempt-specific job validation stays');
  assert.match(digest.run, /actions\/runs\/\$RUN_ID\/artifacts/, 'supported run-level artifacts route');
  assert.doesNotMatch(digest.run, /attempts\/\$RUN_ATTEMPT\/artifacts/, 'no unsupported per-attempt artifacts route');
  assert.match(digest.run, /name="image-digest-\$RUN_ATTEMPT"/, 'attempt pinned in the artifact name');
  assert.match(digest.run, /\.expired \| not/, 'expired artifacts are excluded');
  assert.match(digest.run, /length.*!= 1/, 'exactly one matching artifact is required');
  assert.match(digest.run, /actions\/artifacts\/\$artifact_id\/zip/, 'immutable artifact-id download');
  const upload = ci.jobs.publish.steps.find((step) => step.uses?.startsWith('actions/upload-artifact@'));
  assert.equal(upload.with.name, 'image-digest-${{ github.run_attempt }}', 'CI names the artifact with its run attempt');
});

test('alias precedence compares published stable releases, never bare tags', () => {
  assert.match(promote.run, /repos\/\$GITHUB_REPOSITORY\/releases\?per_page=100/, 'candidates come from the Releases API');
  assert.match(promote.run, /--paginate/, 'releases are paginated');
  assert.match(promote.run, /\.draft \| not/, 'draft releases excluded');
  assert.match(promote.run, /\.prerelease \| not/, 'GitHub prereleases excluded');
  assert.match(promote.run, /\.tag_name/, 'release tags feed the comparison');
  assert.doesNotMatch(promote.run, /repos\/\$GITHUB_REPOSITORY\/tags/, 'bare tags never reserve alias precedence');
  assert.match(promote.run, /\^v\(0\|\[1-9\]\[0-9\]\*\)/, 'strict stable vX.Y.Z filter stays');
  assert.match(promote.run, /sort -V/, 'semver-aware comparison stays');
});

test('exact-version guard fails closed on unresolved registry errors', () => {
  assert.doesNotMatch(promote.run, /imagetools inspect[^\n]*\|\| true/, 'no blanket swallow of lookup failures');
  assert.match(promote.run, /for try in 1 2 3 4/, 'bounded retries with backoff');
  // N3: absence is a structured registry answer for the exact manifest, not a
  // substring in combined CLI output — an authorization endpoint's own 404
  // must retry and fail closed like any other unresolved error.
  assert.doesNotMatch(promote.run, /grep -qiE 'not found/, 'no substring match on combined tool output');
  assert.doesNotMatch(promote.run, /imagetools inspect "\$IMAGE:\$VERSION"/, 'the exact-version check does not string-match CLI errors');
  assert.match(promote.run, /https:\/\/ghcr\.io\/token\?scope=repository:\$repo_path:pull/, 'an authenticated pull-scoped registry token');
  assert.match(promote.run, /https:\/\/ghcr\.io\/v2\/\$repo_path\/manifests\/\$VERSION/, 'queries the exact manifest URL');
  assert.match(promote.run, /"\$status" == 404/, 'absence requires HTTP 404 from the manifest API');
  assert.match(promote.run, /grep -q MANIFEST_UNKNOWN/, 'absence requires the registry MANIFEST_UNKNOWN error for that ref');
  assert.match(promote.run, /\[Dd\]ocker-\[Cc\]ontent-\[Dd\]igest/, 'an existing tag is compared by its digest header');
  assert.match(promote.run, /refusing to promote without knowing whether the tag already exists/, 'unresolved errors fail closed');
});

test('dependabot auto-merge parses metadata with the tested repo script, not runner-incidental PyYAML', () => {
  const automerge = load('dependabot-automerge.yml');
  const text = readFileSync(new URL('../.github/workflows/dependabot-automerge.yml', import.meta.url), 'utf8');
  assert.doesNotMatch(text, /python3|PyYAML|import yaml/, 'no runner-incidental Python dependency');
  const update = automerge.jobs['dependabot-automerge'].steps.find((step) => step.id === 'update');
  assert.match(update.run, /node scripts\/dependabot-update-type\.mjs/, 'parses via the tested script');
  const checkout = automerge.jobs['dependabot-automerge'].steps.find((step) => step.uses?.startsWith('actions/checkout@'));
  assert.equal(checkout.with.ref, '${{ github.event.pull_request.base.sha }}', 'the parser comes from the trusted base branch');
  assert.equal(checkout.with['persist-credentials'], false);
  assert.ok(automerge.jobs['dependabot-automerge'].steps.some((step) => step.uses?.startsWith('actions/setup-node@')), 'pinned Node runtime');
});

test('release packages attach on publish or a manual tag, with least permissions and pinned actions', () => {
  const pack = load('release-package.yml');
  const text = readFileSync(new URL('../.github/workflows/release-package.yml', import.meta.url), 'utf8');
  assert.deepEqual(pack.on.release, { types: ['published'] }, 'runs when a release is published');
  assert.equal(pack.on.workflow_dispatch.inputs.tag.required, true, 'a manual run names its tag');
  assert.deepEqual(Object.keys(pack.on).sort(), ['release', 'workflow_dispatch'], 'no other trigger');
  assert.deepEqual(pack.permissions, { contents: 'read' }, 'the workflow default is read-only');
  const job = pack.jobs['release-package'];
  assert.deepEqual(Object.keys(pack.jobs), ['release-package']);
  assert.deepEqual(job.permissions, { contents: 'write', 'id-token': 'write', attestations: 'write' }, 'only what upload and attestation need');
  assert.equal(job.if, "github.event_name == 'workflow_dispatch' || !github.event.release.prerelease", 'prereleases get no package');
  assert.equal(job.env.TAG, '${{ github.event.release.tag_name || inputs.tag }}');
  assert.equal(pack.concurrency['cancel-in-progress'], false);

  const uses = job.steps.filter((step) => step.uses);
  for (const step of uses) assert.match(step.uses, /^[\w.-]+\/[\w./-]+@[0-9a-f]{40}$/, `${step.uses} is pinned by commit`);
  const pins = (file) => new Set([...readFileSync(new URL(`../.github/workflows/${file}`, import.meta.url), 'utf8').matchAll(/uses: (\S+@[0-9a-f]{40})/g)].map((m) => m[1]));
  const known = new Set([...pins('ci.yml'), ...pins('release-publish.yml')]);
  for (const step of uses) assert.ok(known.has(step.uses), `${step.uses} is the same pin the other workflows use`);
  for (const step of job.steps.filter((s) => s.run)) {
    assert.doesNotMatch(step.run, /\$\{\{/, 'scripts read the tag and version from the environment, never from an inline expression');
    assert.match(step.run, /^set -euo pipefail/, 'scripts stop at the first failure');
  }

  assert.match(job.steps[0].run, /\^v\(0\|\[1-9\]\[0-9\]\*\)\\.\(0\|\[1-9\]\[0-9\]\*\)\\.\(0\|\[1-9\]\[0-9\]\*\)\$/, 'strict stable vX.Y.Z check comes first');
  const checkout = uses.find((step) => step.uses.startsWith('actions/checkout@'));
  assert.equal(checkout.with.ref, 'main', 'the packaging script and .gitattributes come from main, so an older tag can be backfilled');
  assert.equal(checkout.with['persist-credentials'], false);
  assert.equal(checkout.with['fetch-depth'], 0, 'tags are fetched');

  const build = job.steps.find((step) => step.id === 'package');
  assert.match(build.run, /merge-base --is-ancestor "refs\/tags\/\$TAG\^\{commit\}" HEAD/, 'only tags on main are packaged');
  assert.match(build.run, /"\$GITHUB_EVENT_NAME" == release/, 'the two triggers are told apart');
  assert.match(build.run, /releases\?per_page=100/, 'published releases feed the number guard');
  assert.match(build.run, /--paginate/);
  assert.match(build.run, /\(\.draft \| not\) and \(\.prerelease \| not\)/, 'drafts and prereleases never count');
  assert.match(build.run, /release-package\.mjs build --ref "\$TAG" --out dist --published "\$RUNNER_TEMP\/published\.txt"/, 'a new release is checked against the published ones');
  assert.match(build.run, /release-package\.mjs build --ref "\$TAG" --out dist --backfill/, 'a manual run skips only the ordering check');
  assert.doesNotMatch(build.run, /--snapshot/, 'CI never packages an untagged commit');
  assert.match(build.run, /sha256sum -c SHA256SUMS/);

  const attest = uses.find((step) => step.uses.startsWith('actions/attest-build-provenance@'));
  for (const file of ['.tar.gz', '.zip']) assert.ok(attest.with['subject-path'].includes('dist/officer-dashboard-${{ steps.package.outputs.version }}' + file));
  assert.ok(attest.with['subject-path'].includes('dist/SHA256SUMS'));
  const upload = job.steps.find((step) => step.run?.includes('gh release upload'));
  assert.match(upload.run, /gh release upload "\$TAG" --clobber/, 'reruns replace the assets');
  assert.ok(job.steps.indexOf(attest) < job.steps.indexOf(upload), 'nothing is attached without its attestation');
  const notes = job.steps.find((step) => step.run?.includes('gh release edit'));
  assert.match(notes.run, /release-package\.mjs downloads --tag "\$TAG"/, 'the Downloads section comes from the tested script');
  assert.match(notes.run, /cmp -s/, 'unchanged notes are not rewritten');
  assert.ok(job.steps.indexOf(upload) < job.steps.indexOf(notes), 'links are added after the files exist');
  assert.doesNotMatch(text, /gh release (create|delete)|git push|git tag /, 'never creates, deletes or retags a release');
});

test('image promotion stays independent of packaging', () => {
  const text = readFileSync(new URL('../.github/workflows/release-publish.yml', import.meta.url), 'utf8');
  assert.doesNotMatch(text, /release-package/, 'release-publish.yml neither calls nor waits for the packaging workflow');
  assert.deepEqual(Object.keys(publish.jobs), ['release-image']);
});
