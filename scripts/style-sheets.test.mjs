// Where a style sheet lives, who imports it and which layer it is in. The build orders sheets by their
// imports, so a rule that two places import, or that sits far from its markup, can change which of two equal
// rules wins. A rule outside the layers beats every rule in them.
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

const LAYERS = ['tokens', 'base', 'components', 'features'];
const SHARED_LAYERS = { 'styles/tokens.css': 'tokens', 'styles/base.css': 'base', 'styles/motion.css': 'base' };
const layerOf = (sheet) => {
  if (sheet.startsWith('styles/')) return SHARED_LAYERS[sheet] ?? 'components';
  return /^ui\/(components|shell|brand|richtext)\//.test(sheet) ? 'components' : 'features';
};

/** The statements outside every block, each with the start of its block if it has one. */
function statements(css) {
  const found = [];
  let depth = 0;
  let text = '';
  for (const [part] of css.replace(/\/\*[^]*?\*\//g, '').matchAll(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^]/g)) {
    if (depth === 0 && part !== '}') text += part;
    if (part === '{') depth += 1;
    else if (part === '}') depth -= 1;
    if (depth === 0 && (part === '}' || part === ';')) {
      found.push(text.replace(/\s+/g, ' ').trim());
      text = '';
    }
  }
  if (text.trim()) found.push(text.trim());
  return found;
}

/** Which sheets are outside their layer, one line for each fault. */
export function layerFaults(files) {
  const faults = [];
  for (const [path, text] of Object.entries(files)) {
    if (!path.endsWith('.css')) {
      const code = text.replace(/\/\*[^]*?\*\//g, '').replace(/(^|\s)\/\/.*$/gm, '$1');
      if (path !== 'layouts/LayerOrder.astro' && /<style\b/.test(code)) faults.push(`${path} has a <style>, which is outside the layers: put the rules in a sheet beside the component and import it.`);
      continue;
    }
    const layer = layerOf(path);
    const outside = statements(text);
    if (ENTRIES[path]) {
      for (const statement of outside) {
        const [, target, rest] = statement.match(/^@import ['"]([^'"]+)['"]\s*(.*?);?$/) ?? [];
        if (!target) faults.push(`${path} has "${statement}" outside a layer: move it to a sheet in styles/ and import that.`);
        else {
          const sheet = posix.join(posix.dirname(path), target);
          const want = ENTRIES[sheet] ? '' : `layer(${layerOf(sheet)})`;
          if (rest !== want) faults.push(`${path} imports ${target} ${rest || 'without a layer'}: write @import '${target}'${want && ` ${want}`};`);
        }
      }
    } else if (path.startsWith('styles/')) {
      if (outside.some((statement) => statement.startsWith('@layer'))) faults.push(`${path} names a layer: remove it. styles/core.css or styles/app.css gives the sheet its layer.`);
    } else {
      const wrap = `@layer ${layer} {`;
      for (const statement of outside) {
        if (statement === wrap) continue;
        const other = statement.match(/^@layer ([\w-]+) \{$/)?.[1];
        if (other) faults.push(`${path} is in the layer ${other}: its folder belongs to ${layer}, so write ${wrap} … }.`);
        else faults.push(`${path} has "${statement}" outside a layer: put it inside ${wrap} … }.`);
      }
    }
  }
  const order = `@layer ${LAYERS.join(', ')};`;
  if (!files['layouts/LayerOrder.astro']?.includes(`<style is:inline>${order}</style>`)) faults.push(`layouts/LayerOrder.astro does not declare the layers: write <style is:inline>${order}</style>.`);
  for (const layout of new Set(Object.values(ENTRIES))) {
    const head = (files[layout] ?? '').match(/<head>([^]*?)<\/head>/)?.[1] ?? '';
    if (!/^\s*(<meta charset="utf-8" \/>\s*)?<LayerOrder \/>/.test(head)) faults.push(`${layout} does not start its head with the layers: put <LayerOrder /> right after <meta charset="utf-8" />, before anything that can load a sheet.`);
  }
  return faults;
}

function sources() {
  const paths = readdirSync(root, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && /\.(css|tsx?|astro)$/.test(entry.name))
    .map((entry) => relative(root, join(entry.parentPath, entry.name)).split(sep).join('/'));
  return Object.fromEntries(paths.map((path) => [path, readFileSync(join(root, path), 'utf8')]));
}

/** The custom properties that a sheet declares and nothing reads, one line for each. */
export function unusedVariables(files) {
  const code = Object.entries(files).map(([path, text]) => [path, text.replace(/\/\*[^]*?\*\//g, '')]);
  const read = new Set();
  for (const [path, text] of code) {
    for (const [, name] of text.matchAll(/var\(\s*(--[\w-]+)/g)) read.add(name);
    if (!path.endsWith('.css')) for (const [, name] of text.matchAll(/getPropertyValue\(\s*['"`](--[\w-]+)/g)) read.add(name);
  }
  // A name put together in code, such as var(--c-${hue}), reads every variable that starts like it.
  const starts = [...read].filter((name) => name.endsWith('-'));
  return code.filter(([path]) => path.endsWith('.css')).flatMap(([path, text]) =>
    [...new Set([...text.matchAll(/(?<=[{;]\s*)(--[\w-]+)\s*:/g)].map(([, name]) => name))]
      .filter((name) => !read.has(name) && !starts.some((start) => name.startsWith(start)))
      .map((name) => `${path} sets ${name}, which nothing uses: delete it.`));
}

test('every variable is used', () => {
  assert.deepEqual(unusedVariables(sources()), []);
});

test('an unused variable is named', () => {
  const css = ':root {--a:1px;--c-blue:#00f;/* --old:1; */--b:2px;\n--ease:linear;}\n.x {margin:var(--a);}';
  assert.deepEqual(unusedVariables({ 'styles/tokens.css': css, 'ui/x.tsx': 'const c = `var(--c-${hue})`; s.getPropertyValue("--ease"); s.setProperty("--b", 1);' }),
    ['styles/tokens.css sets --b, which nothing uses: delete it.']);
});

test('every style sheet has one importer beside it, or is a shared one that only the layouts load', () => {
  const files = sources();
  assert.ok(Object.keys(files).filter((path) => path.endsWith('.css')).length > 40, 'web/src has style sheets');
  assert.deepEqual(sheetFaults(files), []);
});

test('every style sheet is in the layer of its folder', () => {
  assert.deepEqual(layerFaults(sources()), []);
});

test('each rule outside its layer is named', () => {
  const head = '<head>\n    <meta charset="utf-8" />\n    <LayerOrder />\n    <title>x</title></head>';
  const good = {
    'styles/core.css': "/* Shared. */\n@import './tokens.css' layer(tokens);\n@import './base.css' layer(base);", 'styles/app.css': "@import './core.css';\n@import './cards.css' layer(components);",
    'styles/tokens.css': ':root {--a:1px;}', 'styles/base.css': 'a {color:inherit;}', 'styles/cards.css': '.card {margin:0;}',
    'layouts/LayerOrder.astro': '<style is:inline>@layer tokens, base, components, features;</style>', 'layouts/AppLayout.astro': head, 'layouts/PortalLayout.astro': head,
    'ui/components/part.css': '@layer components {\n@media (max-width:767px) {.part {margin:0;}}\n}', 'ui/views/a/a.css': '/* A. */\n@layer features {\n.a::before {content:"}";}\n}',
  };
  assert.deepEqual(layerFaults(good), []);
  const one = (change, message) => { const found = layerFaults({ ...good, ...change }); assert.equal(found.length, 1, found.join('\n')); assert.match(found[0], message); };
  one({ 'ui/views/a/a.css': '.a {margin:0;}' }, /a\.css has "\.a \{" outside a layer: put it inside @layer features \{/);
  one({ 'ui/views/a/a.css': '@layer features {.a {margin:0;}}\n@media print {.a {margin:0;}}' }, /has "@media print \{" outside a layer/);
  one({ 'ui/views/a/a.css': '@layer components {.a {margin:0;}}' }, /is in the layer components: its folder belongs to features/);
  one({ 'ui/components/part.css': '@layer features {.part {margin:0;}}' }, /is in the layer features: its folder belongs to components/);
  one({ 'styles/app.css': "@import './core.css';\n@import './cards.css';" }, /imports \.\/cards\.css without a layer: write @import '\.\/cards\.css' layer\(components\);/);
  one({ 'styles/core.css': "@import './tokens.css' layer(tokens);\n@import './base.css' layer(components);" }, /write @import '\.\/base\.css' layer\(base\);/);
  one({ 'styles/app.css': "@import './core.css';\n@import './cards.css' layer(components);\n.card {margin:0;}" }, /has "\.card \{" outside a layer: move it to a sheet in styles\//);
  one({ 'styles/cards.css': '@layer features {.card {margin:0;}}' }, /cards\.css names a layer: remove it/);
  one({ 'layouts/LayerOrder.astro': '<style is:inline>@layer base, tokens, components, features;</style>' }, /does not declare the layers/);
  one({ 'ui/views/a/A.tsx': 'const A = () => <style>{`.a {margin:0;}`}</style>;' }, /A\.tsx has a <style>, which is outside the layers: put the rules in a sheet beside the component/);
  one({ 'layouts/AppLayout.astro': head.replace('<LayerOrder />', '') }, /AppLayout\.astro does not start its head with the layers/);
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
