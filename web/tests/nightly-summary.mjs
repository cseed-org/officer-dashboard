// The verdict on a nightly run, as Markdown: node web/tests/nightly-summary.mjs <directory with the JSON reports>
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { ON_REQUEST } from './setups.ts';

const here = import.meta.dirname;
const dir = process.argv[2];
const quarantine = JSON.parse(readFileSync(join(here, 'quarantine.json'), 'utf8'));
const reports = readdirSync(dir, { recursive: true }).filter((f) => f.endsWith('.json')).map((f) => JSON.parse(readFileSync(join(dir, f), 'utf8')));

const flatten = (file, suite, titles = []) => [
  ...suite.specs.flatMap((spec) => spec.tests.map((t) => {
    const skip = [...t.annotations, ...t.results.flatMap((r) => r.annotations ?? [])].find((a) => a.type === 'skip');
    return {
      file,
      title: [...titles, spec.title].join(' › '),
      project: t.projectName,
      // Skipped without a test.skip: an earlier failure in the file stopped it. Playwright also
      // calls a test flaky that failed and was then skipped.
      status: t.status === 'unexpected' || (t.status === 'skipped' && !skip) || (t.status === 'flaky' && t.results.at(-1).status !== 'passed') ? 'failed' : t.status === 'expected' ? 'passed' : t.status,
      reason: skip?.description ?? '',
    };
  })),
  ...(suite.suites ?? []).flatMap((s) => flatten(file, s, [...titles, s.title])),
];
const tests = reports.flatMap((r) => r.suites.flatMap((s) => flatten(s.file, s)));
// An entry without a test excuses a file that runs none, not a failure in it.
const covers = (q, t) => q.file === t.file && q.test === t.title;
const name = (t) => `${t.file} › ${t.title}`;
const entry = (q) => `${q.file} › ${q.test ?? 'every test'}`;

const failed = tests.filter((t) => t.status === 'failed');
const flaky = tests.filter((t) => t.status === 'flaky');
const ran = tests.filter((t) => t.status !== 'skipped');
const ranNames = new Set(ran.map(name));
const red = {
  'Failed': failed.filter((t) => !quarantine.some((q) => covers(q, t))).map((t) => `[${t.project}] ${name(t)}`),
  'Errors outside a test': reports.flatMap((r) => r.errors.map((e) => e.message.split('\n')[0])),
  'Screen sizes without results': ['phone', 'tablet', 'desktop'].filter((p) => !ran.some((t) => t.project === p)),
  'Spec files that ran no test': readdirSync(here).filter((f) => f.endsWith('.spec.ts') && !ON_REQUEST.includes(f) && !ran.some((t) => t.file === f) && !quarantine.some((q) => !q.test && q.file === f)),
  'Quarantine entries that match no test': quarantine.filter((q) => !tests.some((t) => (q.test ? covers(q, t) : q.file === t.file))).map(entry),
};
const notes = {
  'Flaky: failed, then passed on the retry': flaky.map((t) => `[${t.project}] ${name(t)}`),
  'Quarantined and failed': failed.filter((t) => quarantine.some((q) => covers(q, t))).map((t) => `[${t.project}] ${name(t)}`),
  'Quarantined, but passed: take it off the list': quarantine.filter((q) => ran.some((t) => covers(q, t)) && ![...failed, ...flaky].some((t) => covers(q, t))).map(entry),
  'Skipped at every screen size': tests.filter((t) => t.project === 'desktop' && !ranNames.has(name(t))).map((t) => `${name(t)}: ${t.reason}`),
};
console.log(`## ${ran.length - failed.length - flaky.length} passed, ${flaky.length} flaky, ${failed.length} failed\n\nThe shard jobs are green even when a test in them failed: this job gives the verdict.`);
for (const [title, lines] of Object.entries({ ...red, ...notes })) if (lines.length) console.log(`\n### ${title} (${lines.length})\n\n${lines.map((l) => `- ${l}`).join('\n')}`);
process.exitCode = Object.values(red).some((lines) => lines.length) ? 1 : 0;
