// Where a style sheet lives and who imports it. The build orders sheets by their imports, so a rule
// that two places import, or that sits far from its markup, can change which of two equal rules wins.
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { join, posix, relative, sep } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../web/src/', import.meta.url));
const ENTRIES = { 'styles/app.css': 'layouts/AppLayout.astro', 'styles/core.css': 'layouts/PortalLayout.astro' };
// A page's sheet in its feature's folder: the page's view, or its layout, is one folder up.
const PAGE_SHEETS = {
  'ui/portal/portal.css': 'layouts/PortalLayout.astro',
  'ui/views/analytics/analytics.css': 'ui/views/AnalyticsView.tsx',
  'ui/views/events/events.css': 'ui/views/EventsView.tsx',
  'ui/views/home/greeting.css': 'ui/views/HomeView.tsx',
};

/** What is wrong with these files ({ path: text }), one line for each. */
export function sheetFaults(files) {
  const faults = [];
  const sheets = Object.keys(files).filter((path) => path.endsWith('.css'));
  const importers = new Map(sheets.map((path) => [path, []]));
  for (const [path, text] of Object.entries(files)) {
    const css = path.endsWith('.css');
    const whole = text.replace(/\/\*[^]*?\*\//g, '');
    const code = css ? whole : whole.replace(/(^|\s)\/\/.*$/gm, '$1');
    const pattern = css ? /@import\s+(?:url\()?['"]([^'"]+)['"]/g : /\bimport\s*\(?\s*(?:[^'";()]*?\bfrom\s*)?['"]([^'"]+\.css)(?:\?[^'"]*)?['"]/g;
    for (const [, target] of code.matchAll(pattern)) {
      if (!target.startsWith('.')) continue;
      const sheet = posix.join(posix.dirname(path), target);
      if (importers.has(sheet)) importers.get(sheet).push(path);
      else faults.push(`${path} imports ${target}, which does not exist: correct the path.`);
    }
  }
  for (const [sheet, all] of importers) {
    let from = all;
    if (!sheet.startsWith('styles/')) {
      from = all.filter((path) => !path.endsWith('.css'));
      for (const path of all) if (!from.includes(path)) faults.push(`${path} imports ${sheet}: only the component, page or layout that draws what it styles may.`);
      if (all.length && !from.length) continue;
      if (!from.length) faults.push(`${sheet} is never imported: import it in the component that draws what it styles, or delete it.`);
      else if (from.length > 1) faults.push(`${sheet} is imported by ${from.join(' and ')}: keep the import in the one component that draws what it styles, or move the rules to web/src/styles/.`);
      else {
        const near = posix.dirname(sheet) === posix.dirname(from[0]) || PAGE_SHEETS[sheet] === from[0];
        if (!near) faults.push(`${sheet} is imported by ${from[0]}: move the sheet beside it.`);
      }
      continue;
    }
    const entry = ENTRIES[sheet];
    for (const path of from) {
      if (path.endsWith('.css') ? !ENTRIES[path] : path !== entry) faults.push(`${path} imports ${sheet}, a shared sheet: remove the import. The layouts load it through styles/core.css or styles/app.css.`);
    }
    if (!from.length) faults.push(`${sheet} is not used: add it to styles/core.css (both layouts) or styles/app.css (the dashboard), or delete it.`);
    if (!entry && from.filter((path) => ENTRIES[path]).length > 1) faults.push(`${sheet} is in both styles/core.css and styles/app.css: app.css starts with core.css, so remove it from app.css.`);
  }
  return faults;
}

function sources() {
  const paths = readdirSync(root, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && /\.(css|tsx?|astro)$/.test(entry.name))
    .map((entry) => relative(root, join(entry.parentPath, entry.name)).split(sep).join('/'));
  return Object.fromEntries(paths.map((path) => [path, readFileSync(join(root, path), 'utf8')]));
}

test('every style sheet has one importer beside it, or is a shared one that only the layouts load', () => {
  const files = sources();
  assert.ok(Object.keys(files).filter((path) => path.endsWith('.css')).length > 40, 'web/src has style sheets');
  assert.deepEqual(sheetFaults(files), []);
});

test('each mistake is named', () => {
  const good = {
    'styles/core.css': "@import './tokens.css';", 'styles/app.css': "@import './core.css';\n@import './cards.css';", 'styles/tokens.css': '', 'styles/cards.css': '',
    'layouts/AppLayout.astro': "import '../styles/app.css';", 'layouts/PortalLayout.astro': "import '../styles/core.css';\nimport '../ui/portal/portal.css';",
    'ui/portal/portal.css': '', 'ui/a/a.css': '', 'ui/a/A.tsx': "import { x } from '../x';\nimport './a.css';",
  };
  assert.deepEqual(sheetFaults(good), []);
  const one = (change, message) => { const found = sheetFaults({ ...good, ...change }); assert.equal(found.length, 1, found.join('\n')); assert.match(found[0], message); };
  one({ 'ui/a/B.tsx': "import './a.css';" }, /A\.tsx and ui\/a\/B\.tsx: keep the import in the one/);
  one({ 'ui/a/A.tsx': '' }, /a\.css is never imported/);
  one({ 'ui/a/A.tsx': '', 'ui/b/B.tsx': "import '../a/a.css';" }, /move the sheet beside it/);
  one({ 'ui/a/A.tsx': '', 'layouts/AppLayout.astro': "import '../styles/app.css';\nimport '../ui/a/a.css';" }, /imported by layouts\/AppLayout\.astro: move the sheet beside it/);
  one({ 'ui/a/A.tsx': '', 'ui/AView.tsx': "import './a/a.css';" }, /imported by ui\/AView\.tsx: move the sheet beside it/);
  one({ 'ui/a/A.tsx': '', 'ui/a/a.css': "@import './a.css';" }, /only the component, page or layout/);
  const cycle = sheetFaults({ ...good, 'ui/a/A.tsx': '', 'ui/a/a.css': "@import './b.css';", 'ui/a/b.css': "@import './a.css';" });
  assert.equal(cycle.length, 2, cycle.join('\n'));
  one({ 'ui/a/A.tsx': "// import './a.css';" }, /a\.css is never imported/);
  one({ 'ui/a/A.tsx': "/* import './a.css'; */" }, /a\.css is never imported/);
  one({ 'ui/b/B.tsx': "const load = () => import('../../styles/cards.css');" }, /a shared sheet: remove the import/);
  one({ 'styles/old.css': '' }, /old\.css is not used/);
  one({ 'styles/app.css': "@import './core.css';\n@import './cards.css';\n@import './tokens.css';" }, /remove it from app\.css/);
  one({ 'ui/a/A.tsx': "import './a.css';\nimport './gone.css';" }, /does not exist/);
});
