/**
 * What each built page asks for before anyone does anything: its scripts (with everything they import),
 * its style sheets, and the images and fonts the markup names, raw and gzipped.
 *
 *   node tests/perf/bundle.mjs <dist folder> [page path to list file by file]
 */
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { gzipSync } from 'node:zlib';
import { moduleGraph } from '../../integrations/modulepreload.mjs';

const [dist, detail] = process.argv.slice(2);
const pages = readdirSync(dist, { recursive: true }).map(String).filter((f) => f.endsWith('.html')).map((f) => f.replaceAll('\\', '/')).sort();
const sizes = new Map();
const size = (url) => {
  if (!sizes.has(url)) {
    const body = readFileSync(join(dist, url));
    sizes.set(url, [body.length, gzipSync(body, { level: 9 }).length]);
  }
  return sizes.get(url);
};
const total = (urls) => urls.reduce(([a, b], u) => [a + size(u)[0], b + size(u)[1]], [0, 0]);
const kb = (n) => (n / 1000).toFixed(1).padStart(8);
const all = (html, re) => [...new Set([...html.matchAll(re)].map((m) => m[1]))].filter((u) => existsSync(join(dist, u)) && statSync(join(dist, u)).isFile());

console.log('page'.padEnd(34), 'js raw kB', 'js gz kB', ' css raw', '  css gz', ' img/font', ' html gz', 'files');
for (const page of pages) {
  const html = readFileSync(join(dist, page), 'utf8');
  const js = await moduleGraph(dist, all(html, /(?:component-url|renderer-url|src|href)="(\/[^"]+\.js)"/g));
  const css = all(html, /<link rel="stylesheet" href="(\/[^"]+)"/g);
  const media = all(html, /(?:src|href)="(\/[^"]+\.(?:png|svg|woff2|webp|jpg|ico))"/g);
  const [jr, jg] = total(js), [cr, cg] = total(css), [mr] = total(media);
  console.log(page.padEnd(34), kb(jr), kb(jg), kb(cr), kb(cg), kb(mr), kb(gzipSync(html, { level: 9 }).length), String(js.length + css.length).padStart(5));
  if (detail && page === detail) for (const u of [...js, ...css, ...media].sort((a, b) => size(b)[1] - size(a)[1])) console.log('   ', kb(size(u)[0]), kb(size(u)[1]), u);
}
const loose = readdirSync(join(dist, '_astro')).filter((f) => f.endsWith('.js')).map((f) => `/_astro/${f}`).sort((a, b) => size(b)[1] - size(a)[1]);
console.log('\nlargest scripts, also those loaded on demand');
for (const u of loose.slice(0, 20)) console.log('   ', kb(size(u)[0]), kb(size(u)[1]), u);
