/**
 * Memory after a page has loaded, and after opening and closing its panels, or moving between its views, again and
 * again: what keeps growing is leaked. Heap, DOM nodes and listeners are read after a collection.
 *
 *   node tests/perf/heap.mjs <origin> [rounds]
 */
import { chromium } from '@playwright/test';

const [origin, rounds = '25'] = process.argv.slice(2);
/** Not waitForSelector: it returns a handle that keeps the closed dialog in memory, which looks like a leak. */
const opened = (p) => p.waitForFunction(() => !!document.querySelector('dialog[open]')).then((h) => h.dispose());
const CASES = {
  'officers drawer': ['/officers', async (p) => { await p.click('[data-officer="user-priya"] .person-name'); await opened(p); await p.keyboard.press('Escape'); }],
  'members drawer': ['/members', async (p) => { await p.click('[data-person-row] .person-name'); await opened(p); await p.waitForTimeout(150); await p.keyboard.press('Escape'); }],
  'event panel': ['/events', async (p) => { await p.click('[data-event-link]'); await opened(p); await p.waitForTimeout(150); await p.keyboard.press('Escape'); }],
  'event editor': ['/events', async (p) => { await p.evaluate(() => { history.pushState(null, '', '/events?new=1'); dispatchEvent(new Event('cseed:locationchange')); }); await opened(p); await p.waitForTimeout(150); await p.keyboard.press('Escape'); }],
  'finance request': ['/finance', async (p) => { await p.click('a[data-request-link]'); await opened(p); await p.waitForTimeout(150); await p.keyboard.press('Escape'); }],
  'calendar weeks': ['/calendar', async (p) => { await p.click('button[aria-label="Previous week"]'); await p.waitForTimeout(100); await p.click('button[aria-label="Next week"]'); }],
  'search palette': ['/', async (p) => { await p.click('.search-trigger'); await opened(p); await p.keyboard.press('Escape'); }],
  'settings dialog': ['/', async (p) => { await p.click('[data-nav="settings"]'); await opened(p); await p.waitForTimeout(300); await p.keyboard.press('Escape'); }],
  'moving between pages': ['/', async (p) => { for (const to of ['/events', '/officers', '/']) { await p.goto(to); await p.waitForLoadState('networkidle'); } }],
};

const browser = await chromium.launch();
for (const [name, [path, round]] of Object.entries(CASES)) {
  const context = await browser.newContext({ baseURL: origin, viewport: { width: 1440, height: 900 }, timezoneId: 'America/Los_Angeles' });
  await context.request.post('/auth/dev', { form: { as: 'coordinator', next: '/' }, maxRedirects: 0 });
  await context.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  await cdp.send('Performance.enable');
  const read = async () => {
    await page.waitForTimeout(700);
    for (let i = 0; i < 3; i++) await cdp.send('HeapProfiler.collectGarbage');
    const m = Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map((x) => [x.name, x.value]));
    return `${(m.JSHeapUsedSize / 1e6).toFixed(2)} MB, ${m.Nodes} nodes, ${m.JSEventListeners} listeners`;
  };
  await page.goto(path);
  await page.waitForLoadState('networkidle', { timeout: 10_000 }).catch(() => {});
  await page.waitForTimeout(1500);
  const seen = [`loaded ${await read()}`];
  try {
    for (let i = 1; i <= Number(rounds); i++) {
      await round(page);
      await page.waitForFunction(() => !document.querySelector('dialog[open]'), null, { timeout: 5000 });
      await page.waitForTimeout(250);
      if (i === 3 || i === Number(rounds)) seen.push(`after ${i}: ${await read()}`);
    }
  } catch (error) {
    seen.push(`stopped: ${error.message.split('\n')[0]}`);
  }
  console.log(`${name}\n  ${seen.join('\n  ')}`);
  await context.close();
}
await browser.close();
