import assert from 'node:assert/strict';
import { mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';
import { build } from 'esbuild';

// Settings > Audit log says each action in words (web/src/ui/settings/panels/auditSentence.ts). This reads
// the server's Go code for every action it writes, and fails on one without a sentence.

const root = resolve(import.meta.dirname, '..');

/** Names the server builds while it runs: the expression in the Go code, and what it can be. */
const BUILT = {
  '"request."+in.To': ['submitted', 'approved', 'denied', 'fulfilling', 'fulfilled', 'reimbursed', 'closed', 'cancelled'].map((s) => `request.${s}`),
  '"fiscal_period."+next.Status': ['fiscal_period.closed', 'fiscal_period.locked'],
  '"job."+j.Status': ['job.queued', 'job.failed', 'job.done'],
  ...Object.fromEntries(['requested', 'unconfirmed', 'failed'].map((s) => [`"member."+verb+"_${s}"`, [`member.remove_${s}`, `member.delete_${s}`]])),
};

/** The text between the bracket at `from` and the one that closes it. Strings are stepped over. */
function inside(text, from) {
  let depth = 0;
  for (let i = from; i < text.length; i++) {
    const c = text[i];
    if (c === '"' || c === '`' || c === "'") {
      for (i++; text[i] !== c; i++) if (text[i] === '\\' && c !== '`') i++;
    } else if ('([{'.includes(c)) depth++;
    else if (')]}'.includes(c) && --depth === 0) return text.slice(from + 1, i);
  }
  return '';
}
/** Split at the commas that are not inside a bracket or a string. */
function parts(text) {
  const out = [];
  let start = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if ('([{'.includes(c)) i += inside(text, i).length + 1;
    else if (c === '"' || c === '`') {
      for (i++; text[i] !== c; i++) if (text[i] === '\\' && c !== '`') i++;
    } else if (c === ',') {
      out.push(text.slice(start, i).trim());
      start = i + 1;
    }
  }
  return [...out, text.slice(start).trim()].filter(Boolean);
}

/** Every action the server writes, and the places whose action could not be read. */
function serverActions() {
  const files = readdirSync(join(root, 'server'), { recursive: true })
    .map((f) => join(root, 'server', f))
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .map((path) => ({ path, pkg: dirname(path), text: readFileSync(path, 'utf8').replaceAll('\r', '').replace(/(^|[ \t])\/\/.*$/gm, '') }));
  const actions = new Set();
  const unread = [];
  const writers = []; // functions that are handed the action: { name, pkg, at: which argument }

  /** The function around a place: its header, parameters, and the text of its file from there on. */
  const funcsAround = (file, at) =>
    [...file.text.slice(0, at).matchAll(/^func (?:\([^)]*\) )?(\w+)\(|(\w+) := func\(/gm)]
      .map((m) => ({ name: m[1] ?? m[2], from: m.index, open: m.index + m[0].length - 1 }))
      .filter((f) => {
        const body = file.text.indexOf('{', f.open + inside(file.text, f.open).length + 1);
        return at < body + inside(file.text, body).length + 1;
      })
      .reverse();

  /** What an expression can be: a string, one of a map's strings, or one the server builds. */
  const values = (expr) => {
    if (/^"[^"]*"$/.test(expr)) return [expr.slice(1, -1)];
    if (/^map\[string\]string\{.*\}\[[\w.]+\]$/.test(expr)) return [...expr.matchAll(/: "([^"]*)"/g)].map((m) => m[1]);
    return BUILT[expr.replace(/\s*\+\s*/g, '+')];
  };

  function read(expr, file, at) {
    const place = `${file.path.slice(root.length + 1).replaceAll('\\', '/')}:${file.text.slice(0, at).split('\n').length}: ${expr}`;
    const plain = values(expr);
    if (plain) return plain.forEach((a) => actions.add(a));
    if (!/^\w+$/.test(expr)) return void unread.push(place);
    const around = funcsAround(file, at);
    for (const f of around) {
      const index = parts(inside(file.text, f.open)).findIndex((p) => p.split(/\s/)[0] === expr);
      if (index < 0) continue;
      if (!writers.some((w) => w.name === f.name && w.pkg === file.pkg)) writers.push({ name: f.name, pkg: file.pkg, at: index });
      return;
    }
    // A variable of the function, or a constant of the package.
    const found = [];
    if (around.length) {
      const outer = around.at(-1);
      for (const m of file.text.slice(outer.from, at).matchAll(/^\s*([\w, ]+?) :?= (.+)$/gm)) {
        const i = m[1].split(', ').indexOf(expr);
        if (i >= 0) found.push(parts(m[2].replace(/ \{$/, ''))[i]);
      }
    }
    if (!found.length)
      for (const f of files.filter((f) => f.pkg === file.pkg))
        for (const m of f.text.matchAll(new RegExp(`^(?:const |\\t)${expr}\\s+= (".*")$`, 'gm'))) found.push(m[1]);
    if (!found.length || !found.every(values)) return void unread.push(place);
    found.flatMap(values).forEach((a) => actions.add(a));
  }

  for (const file of files) {
    for (const m of file.text.matchAll(/\bAuditEntry\{/g)) {
      const action = parts(inside(file.text, m.index + m[0].length - 1)).find((p) => p.startsWith('Action:'));
      if (action) read(action.slice(7).trim(), file, m.index);
    }
    for (const m of file.text.matchAll(/^\s*([\w., ]*\w\.Action\b[\w., ]*) = (.+)$/gm)) {
      const at = m.index + m[0].indexOf('=');
      const [f] = funcsAround(file, at);
      if (f && inside(file.text, file.text.indexOf('{', f.open + inside(file.text, f.open).length)).includes('InsertAudit(')) read(parts(m[2])[m[1].split(', ').findIndex((n) => n.endsWith('.Action'))], file, at);
    }
  }
  for (const w of writers) // grows while it runs
    for (const file of files.filter((f) => f.pkg === w.pkg))
      for (const m of file.text.matchAll(new RegExp(`(?<!func )(?<!func \\([^)]*\\) )\\b${w.name}\\(`, 'g'))) {
        const given = parts(inside(file.text, m.index + m[0].length - 1));
        if (given.length > w.at) read(given[w.at], file, m.index);
      }
  return { actions: [...actions].sort(), unread };
}

// The sentences format dates in the officer's time zone, whose module also has Preact hooks. None
// runs here, and CI runs this without web/node_modules.
const noPreact = {
  name: 'no-preact',
  setup(b) {
    b.onResolve({ filter: /^preact/ }, (a) => ({ path: a.path, namespace: 'no-preact' }));
    b.onLoad({ filter: /.*/, namespace: 'no-preact' }, () => ({ contents: 'module.exports = {};' }));
  },
};

async function sentences() {
  const work = mkdtempSync(join(process.env.PANE_SCRATCH_DIR ?? tmpdir(), 'audit-actions-'));
  try {
    const bundle = join(work, 'sentence.mjs');
    await build({ entryPoints: [join(root, 'web/src/ui/settings/panels/auditSentence.ts')], bundle: true, format: 'esm', platform: 'node', outfile: bundle, logLevel: 'error', plugins: [noPreact] });
    return await import(pathToFileURL(bundle).href);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

const { actions, unread } = serverActions();
const { auditSentence } = await sentences();
const says = (action) => auditSentence({ action, actor: null, actorTokenName: null, actorAgentName: null, entityType: 'thing', entityId: 'x', before: null, after: null }).what;

test('the action of every audit entry in the server code can be read', () => {
  assert.deepEqual(unread, [], 'write the action as a string, or add the expression to BUILT');
  assert.ok(actions.length > 150, `found only ${actions.length} actions: the search is stale`);
  for (const known of ['calendar.deleted', 'owner.bootstrap', 'request.denied', 'event.luma_conflict', 'agent.revoked_token_reuse', 'user.provision_owner', 'calendar.google_retired']) assert.ok(actions.includes(known), known);
});

test('every action the server writes has a sentence', () => {
  assert.ok(says('nobody.wrote_this').includes('nobody.wrote_this'), 'an unknown action shows its name');
  assert.deepEqual(actions.filter((a) => says(a).includes(a)), [], 'add a sentence to web/src/ui/settings/panels/auditSentence.ts');
});
