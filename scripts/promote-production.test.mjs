import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

const workflow = parse(readFileSync(new URL('../.github/workflows/promote-production.yml', import.meta.url), 'utf8'));
const precheck = workflow.jobs.promote.steps.find((step) => step.name === 'Require main ancestry and a successful CI publish').run;

// The environment precheck must fail closed: protected branches pass directly,
// otherwise custom branch policies must be enabled and the complete paginated
// policy list must be exactly one branch-type policy named main.
assert.match(precheck, /--paginate /, 'enumerate every deployment branch policy page');
const programs = [...precheck.matchAll(/jq -s?e '([^']+)'/g)].map((match) => match[1]);
const protectedRule = programs.find((program) => program.includes('.deployment_branch_policy.protected_branches'));
const customRule = programs.find((program) => program.includes('.deployment_branch_policy.custom_branch_policies'));
const exactPolicy = programs.find((program) => program.includes('[{name: "main", type: "branch"}]'));
assert.ok(protectedRule && customRule && exactPolicy, 'precheck keeps the protected/custom/exact-policy jq predicates');
const pageProjection = [...precheck.matchAll(/--jq '([^']+)'/g)]
  .map((match) => match[1])
  .find((program) => program.includes('branch_policies[]'));
assert.ok(pageProjection, 'the gh api step projects each policy to its name and type');

const jq = spawnSync('jq', ['--version'], { encoding: 'utf8' });
const missing = jq.error ? `jq not on PATH (${jq.error.message}); CI runners provide it` : false;

test('branch-policy precheck accepts only protected branches or exactly one branch-type main policy', { skip: missing }, () => {
  const evaluate = (program, input, slurp = false) => {
    const result = spawnSync('jq', [...(slurp ? ['-s'] : []), program], { input, encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr || `jq rejected ${program}`);
    return result.stdout.trim() === 'true';
  };
  // Mirrors the workflow: protected branches pass directly; otherwise custom
  // branch policies must be enabled and every paginated policy projected by the
  // gh --jq filter must slurp to exactly one branch-type main policy.
  const gateAllows = (env, pages) => {
    if (evaluate(protectedRule, JSON.stringify(env))) return true;
    if (!evaluate(customRule, JSON.stringify(env))) return false;
    const projected = pages.map((page) => {
      const result = spawnSync('jq', ['-c', pageProjection], { input: JSON.stringify(page), encoding: 'utf8' });
      assert.equal(result.status, 0, result.stderr);
      return result.stdout;
    }).join('');
    return evaluate(exactPolicy, projected, true);
  };

  const custom = { deployment_branch_policy: { protected_branches: false, custom_branch_policies: true } };
  const page = (policies) => ({ total_count: policies.length, branch_policies: policies });
  const main = { name: 'main', type: 'branch' };

  assert.equal(gateAllows({ deployment_branch_policy: { protected_branches: true, custom_branch_policies: false } }, []), true, 'protected branches');
  assert.equal(gateAllows(custom, [page([main])]), true, 'a single branch-type main policy');
  assert.equal(gateAllows(custom, [page([main, { name: '*', type: 'branch' }])]), false, '[main, *] permits unrestricted deployments');
  assert.equal(gateAllows(custom, [page([main, { name: 'main', type: 'tag' }])]), false, 'main branch plus a tag policy');
  assert.equal(gateAllows(custom, [page([])]), false, 'custom policies enabled but none configured');
  assert.equal(gateAllows(custom, []), false, 'custom policies enabled with an empty policy list');
  assert.equal(gateAllows(custom, [page([{ name: 'main', type: 'tag' }])]), false, 'a tag-type main policy');
  assert.equal(gateAllows(custom, [page([{ name: 'develop', type: 'branch' }])]), false, 'a non-main branch policy');
  assert.equal(gateAllows(custom, [page([main]), page([main])]), false, 'main repeated across paginated results');
  assert.equal(gateAllows({ deployment_branch_policy: { protected_branches: false, custom_branch_policies: false } }, [page([main])]), false, 'unrestricted branch policy');
  assert.equal(gateAllows({ deployment_branch_policy: null }, [page([main])]), false, 'no deployment branch policy at all');
});

const COMMIT = 'c'.repeat(40);
const CHECKED = `sha256:${'a'.repeat(64)}`;
const REBUILT = `sha256:${'b'.repeat(64)}`;

// Stand-ins for the commands the steps call. The sha- tag points at REBUILT;
// CI recorded CHECKED. A call that matches BREAKS answers, then fails.
const STUBS = `
git() { [[ -z "$BREAKS" || "$*" != *"$BREAKS"* ]]; }
node() { "$NODE" "$ROOT$1" "\${@:2}"; }
unzip() { cat "$2"; }
docker() {
  case "$*" in
    *' create '*) echo "promoted \${*: -1}" ;;
    *) echo '{"digest":"${REBUILT}","annotations":{"org.opencontainers.image.revision":"'"$REVISION"'"}}' ;;
  esac
  [[ -z "$BREAKS" || "$*" != *"$BREAKS"* ]]
}
gh() {
  local reply filter=. call="$*"
  case "$call" in
    */deployment-branch-policies*) reply='{"branch_policies":[{"name":"main","type":"branch"}]}' ;;
    */environments/production*) reply='{"protection_rules":[{"type":"required_reviewers","reviewers":[{}]}],"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' ;;
    *"/workflows/ci.yml/runs?head_sha=$COMMIT&event=push&branch=main&per_page=100") reply=$RUNS ;;
    */runs/"$RUN_ID"/attempts/"$ATTEMPT"/jobs*) reply=$JOBS ;;
    */runs/"$RUN_ID"/artifacts*) reply=$ARTIFACTS ;;
    */artifacts/1/zip) reply=$(jq -n --arg digest "$RECORDED" '$digest') ;;
    *) return 1 ;;
  esac
  while (( $# )); do case "$1" in --jq) filter=$2 ;; --slurp) filter='[.]' ;; esac; shift; done
  jq -rc "$filter" <<< "$reply"
  [[ -z "$BREAKS" || "$call" != *"$BREAKS"* ]]
}
`;

/** Runs the workflow's own scripts; returns the promoted image, or what the step that refused printed. */
function promote({ commit = COMMIT, runs = [{}], publish = 'success', artifacts = [{}], recorded = CHECKED, revision = COMMIT, breaks = '' }) {
  const workflow_runs = runs.map((run, i) => ({ id: 70 + i, run_number: i + 1, run_attempt: 1, head_branch: 'main', status: 'completed', conclusion: 'success', ...run }));
  const cwd = mkdtempSync(join(tmpdir(), 'promote-'));
  const output = join(cwd, 'output');
  const outputs = {};
  writeFileSync(output, '');
  // What GitHub runs for `shell: bash`, and without a shell setting.
  const flags = workflow.jobs.promote.defaults?.run?.shell === 'bash' ? ['--noprofile', '--norc', '-eo', 'pipefail'] : ['-e'];
  try {
    for (const step of workflow.jobs.promote.steps.filter((s) => s.run)) {
      const env = Object.entries(step.env ?? {}).map(([key, value]) => [key, value.replace(/^\$\{\{ steps\.\w+\.outputs\.(\S+) \}\}$/, (_, name) => outputs[name])]);
      const result = spawnSync('bash', [...flags, '-c', STUBS + step.run], { cwd, encoding: 'utf8', env: {
        ...process.env, NODE: process.execPath, ROOT: fileURLToPath(new URL('..', import.meta.url)), COMMIT: commit, IMAGE: 'img', GITHUB_REPOSITORY: 'o/r', GITHUB_OUTPUT: 'output', ...Object.fromEntries(env),
        REVISION: revision, RECORDED: recorded, BREAKS: breaks, RUN_ID: String(workflow_runs.at(-1)?.id), ATTEMPT: String(workflow_runs.at(-1)?.run_attempt),
        RUNS: JSON.stringify({ workflow_runs }),
        JOBS: JSON.stringify({ jobs: [{ name: 'web', conclusion: 'success' }, { name: 'publish', conclusion: publish }] }),
        ARTIFACTS: JSON.stringify({ artifacts: artifacts.map((artifact) => ({ id: 1, name: 'image-digest-1', expired: false, ...artifact })) }),
      } });
      if (result.status !== 0) return result.stdout + result.stderr;
      const promoted = /^promoted (.*)$/m.exec(result.stdout);
      if (promoted) return promoted[1];
      for (const [, name, value] of readFileSync(output, 'utf8').matchAll(/^(.+?)=(.*)$/gm)) outputs[name] = value;
    }
  } finally {
    rmSync(cwd, { recursive: true });
  }
}

test('only the digest recorded by the validated CI attempt is promoted', { skip: missing }, () => {
  assert.equal(promote({}), `img@${CHECKED}`, 'the recorded digest, not what the sha- tag points at now');
  assert.equal(promote({ runs: [{}, { run_attempt: 2 }], artifacts: [{ id: 9 }, { name: 'image-digest-2' }] }), `img@${CHECKED}`, "the newest run and attempt's own artifact");
});

test('a commit pasted with whitespace around it is promoted', { skip: missing }, () => {
  for (const commit of [` ${COMMIT}  `, `\t${COMMIT}\n`]) assert.equal(promote({ commit }), `img@${CHECKED}`);
});

// release-image.test.mjs covers what the script refuses; this, that a refusal stops the workflow.
for (const [label, state, reason] of [
  ...[['short', 'c'.repeat(39)], ['uppercase', 'C'.repeat(40)], ['multi-line', `${COMMIT}\n::warning::pasted`]]
    .map(([kind, commit]) => [`${kind} commit`, { commit }, /^::error::The commit must be 40 lowercase hex characters[^\n]*\n$/]),
  ['a failed rebuild after a good attempt', { runs: [{ run_attempt: 2, conclusion: 'failure' }] }, /Main CI failed/],
  ['a rebuild still running', { runs: [{}, { status: 'in_progress', conclusion: null }] }, /Main CI has not finished/],
  ['no CI run', { runs: [] }, /Main CI has not finished/],
  ['publish skipped', { publish: 'skipped' }, /publish job did not/],
  ['no artifact', { artifacts: [] }, /docs\/deploy\/updating\.md[^]*found 0/],
  ['an artifact id that is no number', { artifacts: [{ id: '1/zip/../../artifacts/1' }] }, /docs\/deploy\/updating\.md/],
  ['a malformed digest', { recorded: 'latest' }, /digest is malformed/],
  ["another commit's image", { revision: 'd'.repeat(40) }, /^$/],
  ...['merge-base', '/deployment-branch-policies', '/ci.yml/runs', '/jobs', '/artifacts?', '/zip', ' inspect ']
    .map((call) => [`${call.trim()} answers, then fails`, { breaks: call }, /^(?!img@)/]),
]) test(`not promotable: ${label}`, { skip: missing }, () => assert.match(promote(state), reason));

test('the selection script comes from main, not from the commit being promoted', () => {
  const { if: condition, steps } = workflow.jobs.promote;
  assert.equal(condition, "github.ref == 'refs/heads/main'");
  const checkouts = steps.filter((step) => step.uses?.startsWith('actions/checkout@'));
  assert.deepEqual(checkouts.map((step) => step.with.ref), [undefined], 'the dispatched ref, which is main');
  for (const step of steps) assert.doesNotMatch(step.run ?? '', /git (checkout|switch|restore|reset|show)/);
});
