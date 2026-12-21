import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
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
  assert.match(digest.run, /actions\/artifacts\/\$artifact_id\/zip/, 'immutable artifact-id download');
  const upload = ci.jobs.publish.steps.find((step) => step.uses?.startsWith('actions/upload-artifact@'));
  assert.equal(upload.with.name, 'image-digest-${{ github.run_attempt }}', 'CI names the artifact with its run attempt');
});

test('alias precedence compares published stable releases, never bare tags', () => {
  assert.match(promote.run, /repos\/\$GITHUB_REPOSITORY\/releases\?per_page=100/, 'candidates come from the Releases API');
  assert.match(promote.run, /--paginate/, 'releases are paginated');
  assert.doesNotMatch(promote.run, /repos\/\$GITHUB_REPOSITORY\/tags/, 'bare tags never reserve alias precedence');
});

test('exact-version guard fails closed on unresolved registry errors', () => {
  assert.doesNotMatch(promote.run, /imagetools inspect[^\n]*\|\| true/, 'no blanket swallow of lookup failures');
  // N3: absence is a structured registry answer for the exact manifest, not a
  // substring in combined CLI output — an authorization endpoint's own 404
  // must retry and fail closed like any other unresolved error.
  assert.doesNotMatch(promote.run, /grep -qiE 'not found/, 'no substring match on combined tool output');
  assert.doesNotMatch(promote.run, /imagetools inspect "\$IMAGE:\$VERSION"/, 'the exact-version check does not string-match CLI errors');
  assert.match(promote.run, /https:\/\/ghcr\.io\/token\?scope=repository:\$repo_path:pull/, 'an authenticated pull-scoped registry token');
  assert.match(promote.run, /https:\/\/ghcr\.io\/v2\/\$repo_path\/manifests\/\$VERSION/, 'queries the exact manifest URL');
  assert.match(promote.run, /refusing to promote without knowing whether the tag already exists/, 'unresolved errors fail closed');
});

test('releases publish one at a time, and a waiting one is not replaced by the next', () => {
  assert.deepEqual(publish.concurrency, { group: 'release-image', queue: 'max', 'cancel-in-progress': false });
});

test('release-image.mjs makes every promotion decision, and its failure stops the step', () => {
  for (const [step, calls] of [
    [gate, ['ci-run <<< "$runs")', 'publish-job <<< "$jobs"']],
    [digest, ['digest-artifact "$RUN_ATTEMPT" <<< "$artifacts")', 'digest)']],
    [promote, ['version-tag "$DIGEST" "$status" "$headers" "$body")', 'tags "$VERSION")']],
  ]) {
    assert.match(step.run, /^set -euo pipefail\n/);
    assert.doesNotMatch(step.run, /\|\| true/);
    for (const call of calls) assert.ok(step.run.includes(`node scripts/release-image.mjs ${call}\n`), call);
  }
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
  assert.equal(merge.if, "contains(fromJSON('[\"version-update:semver-minor\",\"version-update:semver-patch\"]'), steps.update.outputs.highest) && !startsWith(github.head_ref, 'dependabot/github_actions/') && !startsWith(github.head_ref, 'dependabot/docker_compose/') && !startsWith(github.head_ref, 'dependabot/npm_and_yarn/dot-github/release-please/')", 'only minor and patch updates, and never of the actions or the CLI that workflows run or of Compose images');

  // Dependabot-triggered pull_request runs get no Actions secrets, and they
  // run the pull request's copy of this file. pull_request_target runs the
  // copy on main, so a pull request cannot change what handles the App key.
  assert.deepEqual(Object.keys(automerge.on), ['pull_request_target'], 'the workflow file always comes from main');
  // base.sha supplies the parser, so only pull requests into main qualify:
  // another base branch would bring its own copy of the script.
  assert.deepEqual(automerge.on.pull_request_target, { types: ['opened', 'reopened', 'synchronize'], branches: ['main'] });
  assert.equal(job.if, "github.event.pull_request.user.login == 'dependabot[bot]' && github.actor == 'dependabot[bot]'", 'only Dependabot-authored, Dependabot-pushed pull requests');
  assert.deepEqual(Object.keys(automerge.jobs), ['dependabot-automerge']);
  for (const reader of [job, release.jobs['release-please']]) assert.equal(reader.environment, 'release', 'the App key is stored in the main-only environment');

  // One run at a time, so an older one can't act on a newer head. None replaces a waiting one.
  assert.deepEqual(automerge.concurrency, { group: 'dependabot-automerge-${{ github.event.pull_request.number }}', queue: 'max', 'cancel-in-progress': false });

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
    { uses: 'actions/setup-node', with: { 'node-version-file': '.node-version' } },
    { run: 'update', env: ['GH_TOKEN', 'PR_NUMBER'] },
    { uses: 'actions/create-github-app-token', with: {
      'app-id': '${{ secrets.RELEASE_APP_ID }}',
      'private-key': '${{ secrets.RELEASE_APP_PRIVATE_KEY }}',
      'permission-contents': 'write',
      'permission-pull-requests': 'write',
    } },
    { run: 'queue', env: ['GH_TOKEN', 'PR_URL', 'HEAD'] },
    { run: 'Withdraw the queued merge of an update that no longer qualifies', env: ['GH_TOKEN', 'APP_SLUG', 'PR_NUMBER', 'PR_URL'] },
    { run: 'Mark major updates for manual review', env: ['GH_TOKEN', 'PR_URL'] },
    { run: 'Leave updates without fully recognized semver metadata to a person', env: [] },
  ]);
  for (const step of job.steps) assert.deepEqual(Object.keys(step).filter((key) => !['name', 'id', 'if', 'uses', 'with', 'run', 'env', 'shell'].includes(key)), [], 'no other step setting');
  const checkouts = job.steps.filter((step) => step.uses?.startsWith('actions/checkout@'));
  assert.equal(checkouts.length, 1);
  assert.equal(checkouts[0].with.ref, '${{ github.event.pull_request.base.sha }}');
  assert.equal(checkouts[0].with['persist-credentials'], false);
  const update = job.steps.find((step) => step.id === 'update');
  assert.match(update.run, /node scripts\/dependabot-update-type\.mjs/, 'parses via the tested script');
  assert.doesNotMatch(text, /python3|PyYAML|import yaml/, 'no runner-incidental Python dependency');
  assert.doesNotMatch(text, /pull_request\.head\.(sha|ref)|refs\/pull\/|gh pr checkout|npm (ci|install)|actions\/cache/, 'no head checkout, install or cache');
  for (const step of job.steps.filter((s) => s.run)) {
    assert.doesNotMatch(step.run, /\$\{\{/, 'scripts read event data from the environment, never from an inline expression');
  }

  // The App key is read by one pinned step, only to queue a minor or patch update
  // or withdraw a queued merge, and its token is narrowed to what that needs.
  const app = job.steps.find((step) => step.id === 'app');
  assert.equal(app.uses, release.jobs['release-please'].steps.find((step) => step.id === 'app').uses, 'the same pinned action release-please uses');
  assert.equal(app.if, `(${merge.if} || steps.update.outputs.queued_by) && !cancelled()`, 'no token for major, unrecognized, GitHub Actions, Compose image or release-please CLI updates, unless a merge is queued');
  assert.deepEqual(app.with, {
    'app-id': '${{ secrets.RELEASE_APP_ID }}',
    'private-key': '${{ secrets.RELEASE_APP_PRIVATE_KEY }}',
    'permission-contents': 'write',
    'permission-pull-requests': 'write',
  });
  assert.ok(index(update) < index(app) && index(app) < index(merge), 'metadata is inspected before the token exists');
  assert.equal(text.match(/secrets\.RELEASE_APP_/g).length, 2, 'the App secrets appear in that step only');
  const withdraw = job.steps.find((step) => step.run?.includes('--disable-auto'));
  assert.equal(withdraw.env.GH_TOKEN, '${{ steps.app.outputs.token }}');
  assert.equal(text.match(/steps\.app\.outputs\.token/g).length, 2, 'the App token reaches the queue and withdraw steps only');
  for (const step of job.steps.filter((s) => s.uses)) assert.match(step.uses, /^[\w.-]+\/[\w./-]+@[0-9a-f]{40}$/, `${step.uses} is pinned by commit`);

  // GITHUB_TOKEN keeps reading the pull request and labelling major updates;
  // it no longer merges, so it no longer needs to write contents.
  assert.deepEqual(automerge.permissions, { contents: 'read', 'pull-requests': 'write', issues: 'write' });
});

// Stand-ins for what the scripts call. LIVE is who queued the merge now; jq only picks fields here.
const GH = `
node() { command node "$ROOT/$1"; }
jq() { if [[ "$*" == *headRefOid* ]]; then echo ${'a'.repeat(40)}; else echo "$BODIES"; fi; }
gh() {
  case "$1 $2" in
    'api repos/o/r/pulls/7') if [[ -n "$LOOKUP_FAILS" && "$*" == *//* ]]; then return 1; fi; if [[ "$*" != *'endswith("[bot]")'* || "$LIVE" == *'[bot]' ]]; then echo "$LIVE"; fi ;;
    'pr view') [[ -n "$BODIES" ]] ;;
    'pr merge') [[ "$GH_TOKEN" == app ]] && echo "$*" ;;
  esac
}
`;

/** Follows the workflow's own conditions, env and scripts; returns whether the App key was read and the gh calls that change auto-merge. */
function reconcile({ type, live, event = live, branch = 'dependabot/npm_and_yarn/web/minor-and-patch-1', unreadable = false, lookupFails = false, failed = false }) {
  const { steps } = load('dependabot-automerge.yml').jobs['dependabot-automerge'];
  const context = {
    github: { head_ref: branch, event: { pull_request: { auto_merge: event ? {} : null, number: 7, html_url: 'URL' } } },
    secrets: { GITHUB_TOKEN: 'read' },
    steps: {},
    cancelled: () => false,
    contains: (list, item) => list.includes(item),
    fromJSON: JSON.parse,
    startsWith: (text, prefix) => text.startsWith(prefix),
  };
  const evaluate = (expression) => new Function(...Object.keys(context), `return ${expression.replace(/^\$\{\{|\}\}$/g, '').replace('.app-slug', "['app-slug']")}`)(...Object.values(context));
  const body = `---\nupdated-dependencies:\n- dependency-name: x\n${type ? `  update-type: version-update:semver-${type}\n` : ''}...`;
  const cwd = mkdtempSync(join(tmpdir(), 'automerge-'));
  const ran = [];
  try {
    for (const step of steps.slice(steps.findIndex(({ id }) => id === 'update'))) {
      // Without a status function in its condition, GitHub skips a step after a failure.
      const runs = (!failed || /cancelled\(\)/.test(step.if)) && evaluate(step.if ?? 'true');
      const result = context.steps[step.id ?? step.name] = { outcome: runs ? 'success' : 'skipped', outputs: new Proxy({}, { get: (outputs, name) => outputs[name] ?? '' }) };
      if (!runs) continue;
      if (step.id === 'app') {
        Object.assign(result.outputs, { token: 'app', 'app-slug': 'cseed-release' });
        ran.push('app');
        continue;
      }
      writeFileSync(join(cwd, 'output'), '');
      const { status, stdout, stderr } = spawnSync('bash', ['-e', '-c', GH + step.run], { cwd, encoding: 'utf8', env: {
        ...process.env, ROOT: join(import.meta.dirname, '..'), GITHUB_REPOSITORY: 'o/r', GITHUB_OUTPUT: 'output', LIVE: live ?? '', LOOKUP_FAILS: lookupFails ? '1' : '', BODIES: unreadable ? '' : JSON.stringify([body]),
        ...Object.fromEntries(Object.entries(step.env ?? {}).map(([name, value]) => [name, String(evaluate(value))])),
      } });
      if (status !== 0) {
        assert.ok(unreadable && step.id === 'update', stderr || `${step.name} failed`);
        failed = true;
      }
      ran.push(...stdout.split('\n').filter((line) => line.startsWith('pr merge')));
      for (const [, name, value] of readFileSync(join(cwd, 'output'), 'utf8').matchAll(/^(.+?)=(.*)$/gm)) result.outputs[name] = value;
    }
  } finally {
    rmSync(cwd, { recursive: true });
  }
  return ran;
}

const APP = 'cseed-release[bot]';
const QUEUE = ['app', `pr merge --auto --squash --match-head-commit ${'a'.repeat(40)} URL`];
const WITHDRAW = ['app', 'pr merge --disable-auto URL'];
for (const [label, state, expected] of [
  ['a new minor update is queued', { type: 'minor' }, QUEUE],
  ['still minor stays queued', { type: 'minor', live: APP }, QUEUE],
  ['minor to major is withdrawn', { type: 'major', live: APP }, WITHDRAW],
  ['minor to unknown is withdrawn', { live: APP }, WITHDRAW],
  ['a major update queued after the event is withdrawn', { type: 'major', live: APP, event: null }, WITHDRAW],
  ['an unreadable update queued after the event is withdrawn', { unreadable: true, live: APP, event: null }, WITHDRAW],
  ['a failed queue lookup still withdraws', { type: 'major', live: APP, lookupFails: true }, WITHDRAW],
  ["a failed queue lookup leaves a person's merge", { type: 'major', live: 'octocat', lookupFails: true }, ['app']],
  ['a queue gone since the event needs no App key', { type: 'major', event: APP }, []],
  ['a GitHub Actions update is withdrawn', { type: 'minor', live: APP, branch: 'dependabot/github_actions/minor-and-patch-1' }, WITHDRAW],
  ['a release-please CLI update is never queued', { type: 'minor', branch: 'dependabot/npm_and_yarn/dot-github/release-please/minor-and-patch-1' }, []],
  ['a failed checkout withdraws', { type: 'minor', live: APP, failed: true }, WITHDRAW],
  ["a person's merge is left queued", { type: 'major', live: 'octocat' }, []],
  ['a major update with nothing queued reads no App key', { type: 'major' }, []],
]) test(`dependabot auto-merge: ${label}`, () => assert.deepEqual(reconcile(state), expected));

test('Dependabot waits a week before it proposes a new version', () => {
  const { updates } = parse(readFileSync(new URL('../.github/dependabot.yml', import.meta.url), 'utf8'));
  for (const update of updates) assert.deepEqual(update.cooldown, { 'default-days': 7 }, `${update['package-ecosystem']} ${update.directory}`);
});

test('Dependabot updates Playwright on its own, and the release-please CLI like the root packages', () => {
  const { updates } = parse(readFileSync(new URL('../.github/dependabot.yml', import.meta.url), 'utf8'));
  const npm = (directory) => updates.find((update) => update['package-ecosystem'] === 'npm' && update.directory === directory);
  assert.deepEqual(npm('/web').groups, { 'minor-and-patch': { 'update-types': ['minor', 'patch'], 'exclude-patterns': ['@playwright/test'] } });
  assert.deepEqual(npm('/.github/release-please'), { ...npm('/'), directory: '/.github/release-please' });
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
