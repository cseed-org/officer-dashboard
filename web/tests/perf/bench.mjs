/**
 * Front-end benchmarks on the built site, served by the Go server with the made-up data of seed.mjs.
 *
 *   node tests/perf/bench.mjs --size high --out results --samples 10 --old http://127.0.0.1:8090 [--new http://127.0.0.1:8091] [--only events]
 *
 * With --new every sample is taken on both, taking turns at going first. Each origin gets a file for benchstat,
 * <out>/<old|new>-<size>.txt, and one with every figure as JSON lines. The processor is slowed four times and
 * the network limited, in the same way for both.
 * Units: ms (what a person waits), cpu-ms (all main-thread work), and for page
 * loads also script-ms (JavaScript at the top level), tbt-ms (long tasks past 50 ms), heap-MB (JavaScript heap after a collection) and wire-kB.
 */
import { appendFileSync, mkdirSync } from 'node:fs';
import { chromium } from '@playwright/test';

const args = Object.fromEntries(process.argv.slice(2).join('\n').split(/^--/m).filter(Boolean).map((a) => a.trim().split('\n')));
const { size = 'low', out = 'results', only = '' } = args;
const samples = Number(args.samples ?? 10);
const origins = Object.entries({ old: args.old, new: args.new }).filter(([, url]) => url);
const CPU = 4;
const NETWORK = { offline: false, latency: 60, downloadThroughput: 1_250_000, uploadThroughput: 625_000 };
mkdirSync(out, { recursive: true });

const settled = (page) => page.waitForFunction(() => document.readyState !== 'loading' && document.querySelector('astro-island') && !document.querySelector('astro-island[ssr]') && !document.querySelector('main [aria-busy="true"]'), null, { timeout: 90_000 });
const metrics = async (cdp) => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map((m) => [m.name, m.value]));

/** Runs `action` in the page and waits until what it changed is on screen. */
async function timed(page, cdp, action, arg) {
  const before = await metrics(cdp);
  const ms = await page.evaluate(async ([source, arg]) => {
    const run = (0, eval)(`(${source})`);
    await new Promise((r) => requestAnimationFrame(() => setTimeout(r)));
    const start = performance.now();
    const done = run(arg);
    if (done) await done;
    await new Promise((r) => requestAnimationFrame(() => setTimeout(r)));
    return performance.now() - start;
  }, [action.toString(), arg]);
  const after = await metrics(cdp);
  return { ms, 'cpu-ms': (after.TaskDuration - before.TaskDuration) * 1000 };
}
const mean = (list) => Object.fromEntries(Object.keys(list[0]).map((k) => [k, list.reduce((n, x) => n + x[k], 0) / list.length]));

const type = ([id, text]) => {
  const input = document.getElementById(id);
  input.value = text;
  input.dispatchEvent(new InputEvent('input', { bubbles: true }));
};
const click = (selector) => document.querySelector(selector).click();
/** Clicks, then waits for a selector. */
const clickFor = ([selector, wanted]) => {
  document.querySelector(selector).click();
  return new Promise((done) => {
    const look = () => (document.querySelector(wanted) ? done() : requestAnimationFrame(look));
    look();
  });
};
/** One letter in a search box and its removal, before the search itself starts. */
async function typing(page, cdp, id) {
  const runs = [];
  for (let i = 0; i < 3; i++) {
    runs.push(await timed(page, cdp, type, [id, 'q']), await timed(page, cdp, type, [id, '']));
    await page.waitForTimeout(400);
    await settled(page);
  }
  return mean(runs);
}
/** Several clicks of a button that loads nothing, or whose loading is not counted. */
async function clicks(page, cdp, selector, times = 4) {
  const runs = [];
  for (let i = 0; i < times; i++) {
    runs.push(await timed(page, cdp, click, selector));
    await settled(page);
    await page.waitForTimeout(150);
  }
  return mean(runs);
}
const openCompleted = async (page) => {
  await page.click('#events-completed-btn');
  await page.waitForSelector('#events-completed tr[data-person-row], #events-completed table tbody tr');
  await page.waitForTimeout(500);
};

const PAGES = { home: '/', buildspace: '/buildspace-launchpad', events: '/events', calendar: '/calendar', finance: '/finance', design: '/design', analytics: '/analytics', officers: '/officers', members: '/members', contacts: '/contacts', admin: '/admin', settings: '/settings' };
/** Interaction name → [page, what to do once it has loaded]. */
const ACTIONS = {
  'events-type': ['/events', (page, cdp) => typing(page, cdp, 'event-search')],
  'events-open-completed': ['/events', (page, cdp) => timed(page, cdp, clickFor, ['#events-completed-btn', '#events-completed table tbody tr'])],
  'events-type-completed-open': ['/events', async (page, cdp) => { await openCompleted(page); return typing(page, cdp, 'event-search'); }],
  'events-drawer-completed-open': ['/events', async (page, cdp) => { await openCompleted(page); return timed(page, cdp, clickFor, ['#events-completed a.cell-title', '#event-panel[open], dialog[open]']); }],
  'events-month-step': ['/events?view=month', (page, cdp) => clicks(page, cdp, 'button[aria-label="Previous month"]')],
  'events-week-step': ['/events?view=week', (page, cdp) => clicks(page, cdp, 'button[aria-label="Previous week"]')],
  'officers-type': ['/officers', (page, cdp) => typing(page, cdp, 'officer-search')],
  'officers-drawer': ['/officers', (page, cdp) => timed(page, cdp, clickFor, ['[data-officer="user-priya"] button', 'dialog[open]'])],
  'members-type': ['/members', (page, cdp) => typing(page, cdp, 'member-search')],
  'calendar-week-step': ['/calendar', (page, cdp) => clicks(page, cdp, 'button[aria-label="Previous week"]')],
  'calendar-month-step': ['/calendar?view=month', (page, cdp) => clicks(page, cdp, 'button[aria-label="Previous month"]')],
  'finance-type': ['/finance', (page, cdp) => typing(page, cdp, 'req-search')],
};

/** A signed-in browser context of its own, so nothing is cached; the tour is marked seen. */
async function open(browser, origin) {
  const context = await browser.newContext({ baseURL: origin, viewport: { width: 1440, height: 900 }, locale: 'en-US', timezoneId: 'America/Los_Angeles' });
  await context.request.post('/auth/dev', { form: { as: 'coordinator', next: '/' }, maxRedirects: 0 });
  await context.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  const page = await context.newPage();
  await page.addInitScript(() => {
    window.__long = 0;
    new PerformanceObserver((l) => { for (const e of l.getEntries()) window.__long += Math.max(0, e.duration - 50); }).observe({ type: 'longtask', buffered: true });
  });
  const cdp = await context.newCDPSession(page);
  await cdp.send('Performance.enable');
  await cdp.send('Network.enable');
  return { context, page, cdp };
}

async function load(browser, origin, path) {
  const { context, page, cdp } = await open(browser, origin);
  let wire = 0;
  cdp.on('Network.loadingFinished', (e) => { wire += e.encodedDataLength; });
  await cdp.send('Network.emulateNetworkConditions', NETWORK);
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: CPU });
  const start = Date.now();
  await page.goto(path, { waitUntil: 'commit' });
  await settled(page);
  const ms = Date.now() - start;
  // The API contract loads once the page is idle: its cost is part of the page's.
  await page.waitForLoadState('networkidle', { timeout: 20_000 }).catch(() => {});
  await page.waitForTimeout(500);
  const m = await metrics(cdp);
  const long = await page.evaluate(() => window.__long);
  await cdp.send('HeapProfiler.collectGarbage');
  const heap = await cdp.send('Runtime.getHeapUsage');
  await context.close();
  return { ms, 'cpu-ms': m.TaskDuration * 1000, 'script-ms': m.ScriptDuration * 1000, 'tbt-ms': long, 'heap-MB': heap.usedSize / 1e6, 'wire-kB': wire / 1e3 };
}

async function act(browser, origin, [path, run]) {
  const { context, page, cdp } = await open(browser, origin);
  await page.goto(path);
  await settled(page);
  await page.waitForLoadState('networkidle', { timeout: 20_000 }).catch(() => {});
  await page.waitForTimeout(1000);
  await cdp.send('HeapProfiler.collectGarbage');
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: CPU });
  const result = await run(page, cdp);
  await context.close();
  return result;
}

const jobs = [
  ...Object.entries(PAGES).map(([name, path]) => [`load-${name}`, (browser, origin) => load(browser, origin, path)]),
  ...Object.entries(ACTIONS).map(([name, action]) => [name, (browser, origin) => act(browser, origin, action)]),
].filter(([name]) => !only || new RegExp(only).test(name));

const browser = await chromium.launch({ args: ['--enable-precise-memory-info'] });
for (const [name, run] of jobs) {
  // The first visit warms the server's caches and the browser process; it is not counted.
  for (const [, origin] of origins) await run(browser, origin);
  for (let i = 0; i < samples; i++) {
    for (const [label, origin] of i % 2 ? [...origins].reverse() : origins) {
      const result = await run(browser, origin);
      const figures = Object.entries(result).map(([unit, value]) => `${value.toFixed(3)} ${unit}`).join('\t');
      appendFileSync(`${out}/${label}-${size}.txt`, `BenchmarkWeb/${name}/${size}\t1\t${figures}\n`);
      appendFileSync(`${out}/${label}-${size}.jsonl`, `${JSON.stringify({ name, size, sample: i, ...result })}\n`);
    }
  }
  console.log(`${size} ${name} done`);
}
await browser.close();
