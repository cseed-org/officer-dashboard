import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parse } from 'yaml';

const load = (file) => parse(readFileSync(new URL(`../.github/workflows/${file}`, import.meta.url), 'utf8'));
const publish = load('release-publish.yml');
const ci = load('ci.yml');
const release = load('release-please.yml');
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

test('dependabot auto-merge is queued by the release App, so the merge starts main CI and release-please', () => {
  const automerge = load('dependabot-automerge.yml');
  const text = readFileSync(new URL('../.github/workflows/dependabot-automerge.yml', import.meta.url), 'utf8');
  const job = automerge.jobs['dependabot-automerge'];
  const index = (step) => job.steps.indexOf(step);

  // A merge queued with GITHUB_TOKEN is made by github-actions[bot], and
  // GitHub starts no workflow for its push to main. The App's merge does.
  const merge = job.steps.find((step) => step.run?.includes('gh pr merge'));
  assert.equal(merge.env.GH_TOKEN, '${{ steps.app.outputs.token }}', 'auto-merge is queued with the App token');
  assert.match(merge.run, /^gh pr merge --auto --squash --match-head-commit "\$HEAD" "\$PR_URL"$/, 'still queued behind required checks, and only if the head is still the inspected commit when it is queued');
  assert.equal(merge.if, "contains(fromJSON('[\"version-update:semver-minor\",\"version-update:semver-patch\"]'), steps.update.outputs.highest) && !startsWith(github.head_ref, 'dependabot/github_actions/')", 'only minor and patch updates, and never of the actions that workflows run');

  // Dependabot-triggered pull_request runs get no Actions secrets, and they
  // run the pull request's copy of this file. pull_request_target runs the
  // copy on main, so a pull request cannot change what handles the App key.
  assert.deepEqual(Object.keys(automerge.on), ['pull_request_target'], 'the workflow file always comes from main');
  // base.sha supplies the parser, so only pull requests into main qualify:
  // another base branch would bring its own copy of the script.
  assert.deepEqual(automerge.on.pull_request_target, { types: ['opened', 'reopened', 'synchronize'], branches: ['main'] });
  assert.equal(job.if, "github.event.pull_request.user.login == 'dependabot[bot]' && github.actor == 'dependabot[bot]'", 'only Dependabot-authored, Dependabot-pushed pull requests');
  assert.deepEqual(Object.keys(automerge.jobs), ['dependabot-automerge']);

  // The pull request's own code never runs here. The whole list of steps is
  // pinned (each action and its inputs, each script's environment), so a
  // cache restore, a package manager, a second checkout or a new action that
  // takes event data fails this test until someone reviews it here. Action
  // versions are left out: Dependabot bumps them.
  const shape = job.steps.map((step) => (step.uses
    ? { uses: step.uses.replace(/@.*$/, ''), with: step.with }
    : { run: step.id ?? step.name, env: Object.keys(step.env ?? {}) }));
  assert.deepEqual(shape, [
    { uses: 'actions/checkout', with: { 'persist-credentials': false, ref: '${{ github.event.pull_request.base.sha }}' } },
    { uses: 'actions/setup-node', with: { 'node-version': 24 } },
    { run: 'update', env: ['GH_TOKEN', 'PR_NUMBER'] },
    { uses: 'actions/create-github-app-token', with: {
      'app-id': '${{ secrets.RELEASE_APP_ID }}',
      'private-key': '${{ secrets.RELEASE_APP_PRIVATE_KEY }}',
      'permission-contents': 'write',
      'permission-pull-requests': 'write',
    } },
    { run: 'Queue minor and patch updates behind required checks', env: ['GH_TOKEN', 'PR_URL', 'HEAD'] },
    { run: 'Mark major updates for manual review', env: ['GH_TOKEN', 'PR_URL'] },
    { run: 'Leave updates without fully recognized semver metadata to a person', env: [] },
  ]);
  for (const step of job.steps) assert.deepEqual(Object.keys(step).filter((key) => !['name', 'id', 'if', 'uses', 'with', 'run', 'env', 'shell'].includes(key)), [], 'no other step setting');
  const checkouts = job.steps.filter((step) => step.uses?.startsWith('actions/checkout@'));
  assert.equal(checkouts.length, 1);
  assert.equal(checkouts[0].with.ref, '${{ github.event.pull_request.base.sha }}');
  assert.equal(checkouts[0].with['persist-credentials'], false);
  assert.doesNotMatch(text, /pull_request\.head\.(sha|ref)|refs\/pull\/|gh pr checkout|npm (ci|install)|actions\/cache/, 'no head checkout, install or cache');
  for (const step of job.steps.filter((s) => s.run)) {
    assert.doesNotMatch(step.run, /\$\{\{/, 'scripts read event data from the environment, never from an inline expression');
  }

  // The App key is read by one pinned step, only once the update is known to
  // be minor or patch, and its token is narrowed to what queuing a merge needs.
  const app = job.steps.find((step) => step.id === 'app');
  assert.equal(app.uses, release.jobs['release-please'].steps.find((step) => step.id === 'app').uses, 'the same pinned action release-please uses');
  assert.equal(app.if, merge.if, 'no token for major, unrecognized or GitHub Actions updates');
  assert.deepEqual(app.with, {
    'app-id': '${{ secrets.RELEASE_APP_ID }}',
    'private-key': '${{ secrets.RELEASE_APP_PRIVATE_KEY }}',
    'permission-contents': 'write',
    'permission-pull-requests': 'write',
  });
  assert.ok(index(job.steps.find((step) => step.id === 'update')) < index(app) && index(app) < index(merge), 'metadata is inspected before the token exists');
  assert.equal(text.match(/secrets\.RELEASE_APP_/g).length, 2, 'the App secrets appear in that step only');
  assert.equal(text.match(/steps\.app\.outputs\.token/g).length, 1, 'the App token reaches the merge step only');
  for (const step of job.steps.filter((s) => s.uses)) assert.match(step.uses, /^[\w.-]+\/[\w./-]+@[0-9a-f]{40}$/, `${step.uses} is pinned by commit`);

  // GITHUB_TOKEN keeps reading the pull request and labelling major updates;
  // it no longer merges, so it no longer needs to write contents.
  assert.deepEqual(automerge.permissions, { contents: 'read', 'pull-requests': 'write', issues: 'write' });
});

test('Dependabot waits a week before it proposes a new version', () => {
  const { updates } = parse(readFileSync(new URL('../.github/dependabot.yml', import.meta.url), 'utf8'));
  for (const update of updates) assert.deepEqual(update.cooldown, { 'default-days': 7 }, `${update['package-ecosystem']} ${update.directory}`);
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
