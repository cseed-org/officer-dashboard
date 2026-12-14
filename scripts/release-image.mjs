#!/usr/bin/env node
// What image promotion decides from GitHub's and the registry's replies.
// Lists are `gh api --paginate --slurp` output: an array of pages. A rerun of an
// old release runs its own workflow file with this script from main, so keep
// commands and output compatible.
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const TAG = /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/;
const DIGEST = /^sha256:[a-f0-9]{64}$/;

/** "<run id> <attempt>" of the commit's newest CI run, or "waiting" until it completes. */
export function ciRun({ workflow_runs: runs }) {
  const run = runs.toSorted((a, b) => a.run_number - b.run_number).at(-1);
  if (run?.status !== 'completed') return 'waiting';
  if (run.conclusion !== 'success') throw new Error('Main CI failed for the release commit; refusing promotion.');
  return `${run.id} ${run.run_attempt}`;
}

export function publishJob(pages) {
  if (!pages.flatMap((page) => page.jobs).some((job) => job.name === 'publish' && job.conclusion === 'success')) {
    throw new Error('Main CI succeeded but its publish job did not; refusing promotion.');
  }
  return 'published';
}

/** The artifact id. Artifacts are listed per run; CI puts the attempt in the name. */
export function digestArtifact(pages, attempt) {
  const name = `image-digest-${attempt}`;
  const matches = pages.flatMap((page) => page.artifacts).filter((artifact) => artifact.name === name && !artifact.expired);
  if (matches.length !== 1) throw new Error(`Expected exactly one non-expired ${name} artifact in the validated CI run, found ${matches.length}; refusing promotion.`);
  return matches[0].id;
}

export function digest(text) {
  const value = text.trim();
  if (!DIGEST.test(value)) throw new Error('The recorded digest is malformed; refusing promotion.');
  return value;
}

function manifestUnknown(body) {
  try {
    const { errors } = JSON.parse(body);
    return errors.length > 0 && errors.every((error) => error.code === 'MANIFEST_UNKNOWN');
  } catch {
    return false;
  }
}

/** Whether the exact-version tag is "absent", already the "same" digest, or unclear: "retry". */
export function versionTag(recorded, status, headers, body) {
  if (status === '404' && manifestUnknown(body)) return 'absent';
  if (status !== '200') return 'retry';
  const existing = /^[Dd]ocker-[Cc]ontent-[Dd]igest:[ \t]*(.*)$/m.exec(headers)?.[1];
  if (!DIGEST.test(existing)) throw new Error('GHCR returned HTTP 200 for the version tag without a valid Docker-Content-Digest header; refusing promotion.');
  if (existing !== recorded) throw new Error(`The version tag already points to ${existing}, not the recorded ${recorded}; refusing to replace a different build.`);
  return 'same';
}

/** The exact version, plus each alias with no newer published stable release in its scope. */
export function tags(pages, version) {
  const newer = pages.flatMap((page) => [...page])
    .filter((release) => !release.draft && !release.prerelease && TAG.test(release.tag_name))
    .map((release) => release.tag_name.slice(1))
    .filter((other) => other.localeCompare(version, 'en', { numeric: true }) > 0);
  const [major, minor] = version.split('.');
  const scopes = [['latest', ''], [`${major}.${minor}`, `${major}.${minor}.`], [major, `${major}.`]];
  const free = scopes.filter(([alias, scope]) => alias !== '0' && !newer.some((other) => other.startsWith(scope)));
  return [version, ...free.map(([alias]) => alias)].join('\n');
}

const stdin = () => readFileSync(0, 'utf8');
const COMMANDS = {
  'ci-run': () => ciRun(JSON.parse(stdin())),
  'publish-job': () => publishJob(JSON.parse(stdin())),
  'digest-artifact': (attempt) => digestArtifact(JSON.parse(stdin()), attempt),
  digest: () => digest(stdin()),
  'version-tag': (recorded, status, headers, body) => versionTag(recorded, status, readFileSync(headers, 'utf8'), readFileSync(body, 'utf8')),
  tags: (version) => tags(JSON.parse(stdin()), version),
};

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [command, ...args] = process.argv.slice(2);
  try {
    console.log(COMMANDS[command](...args));
  } catch (error) {
    console.error(`::error::${error.message.replace(/\s+/g, ' ')}`);
    process.exitCode = 1;
  }
}
