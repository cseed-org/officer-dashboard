import { expect, test } from '@playwright/test';
import { devSignIn, settle } from './helpers';

// V0.10 (V0.11: clientWidth, Events + Finance tables): every non-home page fits the viewport (no sideways scroll, nothing pushed past the edge),
// and the StatRow tiles are Home's widget cards. Runs in the phone / tablet / desktop projects.
const PAGES = ['/buildspace-launchpad', '/events', '/finance', '/settings', '/design', '/officers', '/members', '/analytics', '/contacts'];

for (const path of PAGES) {
  test(`${path} fits the viewport`, async ({ page }) => {
    const res = await devSignIn(page, { as: 'coordinator' }, path);
    expect(res?.ok(), 'dev login failed; is the Go server running with DEV_AUTH=1?').toBe(true);
    await settle(page);
    // clientWidth, not innerWidth: Chromium's mobile zoom-out inflates innerWidth to the overflowing page's width.
    const m = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, inner: document.documentElement.clientWidth }));
    expect(m.scroll, `${path}: scrollWidth ${m.scroll} > clientWidth ${m.inner}`).toBeLessThanOrEqual(m.inner);
    // Nothing in the page's own flow sticks out of the right edge (scroll containers clip their own overflow).
    const clipped = await page.evaluate(() => {
      const inner = document.documentElement.clientWidth;
      const out: string[] = [];
      const scrolls = (el: Element | null) => {
        for (; el && el !== document.body; el = el.parentElement) {
          const o = getComputedStyle(el).overflowX;
          if (o === 'auto' || o === 'scroll' || o === 'hidden' || o === 'clip') return true;
        }
        return false;
      };
      for (const el of document.querySelectorAll('main *')) {
        const r = el.getBoundingClientRect();
        if (r.width === 0 || r.height === 0 || r.right <= inner + 1) continue;
        const cs = getComputedStyle(el);
        if (cs.position === 'fixed' || cs.visibility === 'hidden') continue;
        if (!scrolls(el.parentElement)) out.push(`${el.tagName.toLowerCase()}.${String((el as HTMLElement).className).split(' ')[0]} right=${Math.round(r.right)}`);
      }
      return out.slice(0, 5);
    });
    expect(clipped, `${path}: elements past the right edge`).toEqual([]);
  });
}

test('pages fill the width of a 1920 screen, and a record to read keeps its column in the middle', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the wide screen');
  await page.setViewportSize({ width: 1920, height: 1080 });
  await devSignIn(page, { as: 'coordinator' }, '/');
  const column = () => page.evaluate(() => {
    const main = document.getElementById('main')!;
    const { paddingLeft, paddingRight } = getComputedStyle(main);
    const { left, right } = main.getBoundingClientRect();
    return { left: left + parseFloat(paddingLeft), right: right - parseFloat(paddingRight), window: document.documentElement.clientWidth, sidebar: document.getElementById('sidebar')!.getBoundingClientRect().right };
  });
  for (const path of ['/events', '/design', '/finance', '/members', '/officers', '/contacts', '/analytics', '/buildspace-launchpad']) {
    await page.goto(path);
    await settle(page);
    const c = await column();
    // 48px of margin on each side of the space beside the sidebar, whatever is in it.
    expect({ left: c.left - c.sidebar, right: c.window - c.right }, path).toEqual({ left: 48, right: 48 });
    const header = (await page.locator('#main .page-header').boundingBox())!;
    expect([Math.round(header.x), Math.round(header.x + header.width)], `${path}: header`).toEqual([c.left, c.right]);
  }
  const { items } = await (await page.request.get('/api/events?when=all&limit=1')).json();
  await page.goto(`/events/${items[0].id}`);
  await settle(page);
  const record = (await page.locator('.drawer--page').boundingBox())!;
  const c = await column();
  expect(record.width).toBe(880);
  expect(Math.abs(record.x + record.width / 2 - (c.left + c.right) / 2)).toBeLessThanOrEqual(1);
});

test('no page scrolls sideways on a wide screen, whatever the sidebar, and no column is wider than 480px', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the wide screens');
  test.setTimeout(240_000);
  await devSignIn(page, { as: 'coordinator' }, '/');
  const WIDTHS = [1280, 1440, 1600, 1920, 1960, 2048, 2200, 2360, 2560, 2920, 3840];
  const tables = ['/events', '/members', '/analytics?tab=events', '/officers', '/contacts', '/finance', '/finance?tab=periods', '/finance?tab=budgets', '/finance?tab=reports', '/design?view=list', '/design?view=mine'];
  for (const path of [...tables, '/analytics', '/design', '/buildspace-launchpad']) {
    await page.goto(path);
    await settle(page);
    if (tables.includes(path)) await expect(page.locator('#main :is(.tt, .fin-table):visible').first(), path).toBeVisible();
    for (const sidebar of [232, 64]) {
      await page.evaluate((px) => {
        document.documentElement.dataset.sidebar = px <= 64 ? 'rail' : 'wide';
        document.documentElement.style.setProperty('--sidebar', px + 'px');
        window.dispatchEvent(new Event('cseed-sidebar'));
      }, sidebar);
      await expect.poll(async () => Math.round((await page.locator('#sidebar').boundingBox())!.width)).toBe(sidebar);
      for (const width of WIDTHS) {
        await page.setViewportSize({ width, height: 900 });
        const at = `${path} at ${width}, sidebar ${sidebar}px`;
        // The grid's columns may still be moving to their new width.
        const measure = () => page.evaluate(() => {
          const shown = [...document.querySelectorAll<HTMLElement>('#main :is(.tt, .fin-table)')].filter((t) => t.offsetWidth);
          return {
            scroll: document.documentElement.scrollWidth - document.documentElement.clientWidth,
            past: shown.some((t) => t.getBoundingClientRect().right > t.parentElement!.getBoundingClientRect().right + 1),
            wide: shown.some((t) => [...t.querySelectorAll('thead th')].some((th) => th.getBoundingClientRect().width > 481)),
          };
        });
        await expect.poll(measure, at).toEqual({ scroll: 0, past: false, wide: false });
      }
    }
  }
});

test('every Requests & Finance tab and its buttons end at the right edge of the page', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the wide screens');
  test.slow();
  await devSignIn(page, { as: 'coordinator' }, '/');
  const reports = ['budget-vs-actual', 'fund-balances', 'statement-of-activities', 'statement-of-financial-position', 'statement-of-functional-expenses', 'form-990', 'trial-balance'];
  for (const path of ['/finance', '/finance?tab=budgets', '/finance?tab=periods', ...reports.map((r) => `/finance?tab=reports&report=${r}`)]) {
    await page.goto(path);
    await settle(page);
    await expect(page.locator('#fin-panel :is(.tt, .fin-table)').first(), path).toBeVisible();
    for (const width of [1440, 1920, 2560]) {
      await page.setViewportSize({ width, height: 900 });
      const measure = () => page.evaluate(() => {
        const main = document.getElementById('main')!;
        const edge = main.getBoundingClientRect().right - parseFloat(getComputedStyle(main).paddingRight);
        const off = (el: Element) => Math.round(edge - el.getBoundingClientRect().right);
        const boxes = [...document.querySelectorAll('#fin-panel :is(.tt, .fin-table)')];
        return {
          tables: Math.min(...boxes.map(off)),
          // A table that isn't at the edge has another one beside it.
          alone: boxes.filter((b) => off(b) > 1 && !boxes.some((o) => o.getBoundingClientRect().left > b.getBoundingClientRect().right)).length,
          buttons: [...document.querySelectorAll('#fin-panel .fin-head-do')].filter((b) => b.closest('section, .fin-head')!.getBoundingClientRect().right > edge - 2).map(off).filter((n) => n > 1),
          names: boxes.every((b) => b.querySelector('thead th')!.getBoundingClientRect().width >= 150),
          beside: boxes.length > 1 && new Set(boxes.map((b) => Math.round(b.getBoundingClientRect().left))).size > 1,
        };
      });
      const two = width >= 1920 && (await page.locator('#fin-panel .fin-split > :nth-child(2)').count()) > 0;
      await expect.poll(measure, `${path} at ${width}`).toEqual({ tables: 0, alone: 0, buttons: [], names: true, beside: two });
    }
  }
});

test('names in the officers and contacts lists have the room they need at every width', async ({ page }, info) => {
  test.skip(info.project.name === 'phone', 'a phone has no columns');
  await devSignIn(page, { as: 'coordinator' }, '/');
  for (const path of ['/officers', '/contacts']) {
    await page.goto(path);
    await settle(page);
    const names = page.locator('.tt tbody tr:not(.tt-group) td.tt-name:visible');
    await expect(names.first()).toBeVisible();
    const widths = await names.evaluateAll((els) => els.map((el) => el.getBoundingClientRect().width));
    expect(Math.min(...widths), path).toBeGreaterThanOrEqual(info.project.name === 'tablet' ? 165 : 200);
  }
});

test('the headings of the Buildspace roster stay at the top of the window', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'on smaller screens the table scrolls sideways in its box');
  await page.setViewportSize({ width: 1440, height: 600 });
  await devSignIn(page, { as: 'coordinator' }, '/buildspace-launchpad?tab=people');
  await settle(page);
  const heading = page.getByRole('columnheader', { name: 'Builder / project' });
  await expect(heading).toBeVisible();
  await page.locator('.bs-table tbody tr').nth(8).evaluate((row) => row.scrollIntoView());
  await expect.poll(async () => Math.round((await heading.boundingBox())!.y)).toBe(0);
});

test('a Buildspace table that is too wide for its box scrolls in it', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'smaller screens always scroll it');
  await page.setViewportSize({ width: 1280, height: 800 });
  await devSignIn(page, { as: 'coordinator' }, '/buildspace-launchpad?tab=people');
  await settle(page);
  const box = page.locator('.bs-wrap').first();
  const state = () => box.evaluate((el) => [getComputedStyle(el).overflowX, el.scrollWidth > el.clientWidth + 1]);
  await expect.poll(state).toEqual(['clip', false]);
  // Long names, in the widest sidebar.
  await page.evaluate(() => {
    document.documentElement.dataset.sidebar = 'wide';
    document.documentElement.style.setProperty('--sidebar', '320px');
    for (const el of document.querySelectorAll('.bs-table tbody tr:first-child :is(.bs-title, .bs-partner)')) el.textContent = 'Wolfeschlegelsteinhausen Featherstonehaugh';
    for (const el of document.querySelectorAll<HTMLElement>('.bs-table tbody tr:first-child td')) el.style.whiteSpace = 'nowrap';
  });
  await expect.poll(state).toEqual(['auto', true]);
  await box.evaluate((el) => el.scrollTo(el.scrollWidth, 0));
  const edge = (await box.boundingBox())!;
  const last = (await page.getByRole('columnheader', { name: 'Activity' }).boundingBox())!;
  expect(last.x + last.width).toBeLessThanOrEqual(edge.x + edge.width + 1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
});

test('an officer with many teams has them cut short with an ellipsis in Members on phones', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'the line under a name is for phones');
  await devSignIn(page, { as: 'coordinator' }, '/members');
  await settle(page);
  const lines = page.locator('.tt .members-phone:visible');
  await expect(lines.first()).toBeVisible();
  const past = await lines.evaluateAll((els) => els.filter((el) => el.getBoundingClientRect().right > el.parentElement!.getBoundingClientRect().right + 1).map((el) => el.textContent));
  expect(past).toEqual([]);
});

test('info boxes are one size on every page: a Home widget card, 96px high and 84px on phones', async ({ page }, info) => {
  const phone = info.project.name === 'phone';
  await devSignIn(page, { as: 'coordinator' }, '/');
  await settle(page);
  const card = page.locator('[data-block].wc').first();
  await expect(card).toBeVisible();
  const style = (loc: typeof card) => loc.evaluate((el) => {
    const cs = getComputedStyle(el);
    return { border: cs.borderTopWidth + cs.borderTopStyle + cs.borderTopColor, shadow: cs.boxShadow, title: getComputedStyle(el.querySelector('.wc-title')!).fontSize };
  });
  const home = await style(card);
  for (const path of ['/buildspace-launchpad', '/events', '/design', '/finance', '/finance?tab=budgets', '/finance?tab=reports', '/finance?tab=periods', '/members', '/analytics']) {
    await page.goto(path);
    await settle(page);
    const row = page.locator('[data-stat-row]').first();
    const tiles = row.locator('.stat-tile');
    await expect(tiles, path).toHaveCount(4);
    await expect(row.locator('[aria-busy="true"]'), path).toHaveCount(0);
    expect(await row.evaluate((el) => getComputedStyle(el).gridTemplateColumns.split(' ').length), path).toBe(info.project.name === 'desktop' ? 4 : 2);
    for (let i = 0; i < 4; i++) {
      const tile = tiles.nth(i);
      const at = `${path} tile ${i}`;
      expect(await style(tile), at).toEqual(home);
      await expect(tile, at).toHaveCSS('border-radius', '12px');
      await expect(tile.locator('.stat-tile-value'), at).toHaveCSS('font-size', phone ? '22px' : '26px');
      expect(Math.round((await tile.boundingBox())!.height), at).toBe(phone ? 84 : 96);
      // The label and the note each keep to one line, whole.
      const cut = await tile.locator('.stat-tile-label, .stat-tile-sub').evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent));
      expect(cut, at).toEqual([]);
      await (phone ? expect(tile.locator('.wc-chip')).toBeHidden() : expect(tile.locator('.wc-chip svg')).toBeVisible());
    }
  }
});

test('compact tables: 38px rows, 48px for lists of people; two-line rows of 56 and 64px on phones', async ({ page }, info) => {
  await devSignIn(page, { as: 'coordinator' }, '/');
  await page.goto('/events');
  await settle(page);
  const table = page.locator('#view-list .tt');
  const heights = () => table.locator('tbody tr').evaluateAll((rows) => [...new Set(rows.map((r) => Math.round(r.getBoundingClientRect().height)))]);
  const [list, people] = info.project.name === 'phone' ? [56, 64] : [38, 48];
  expect(await heights()).toEqual([list]);
  // The variant DataTable compact="people" adds, for the people pages to pick up.
  await table.evaluate((t) => t.classList.add('tt--people'));
  expect(await heights()).toEqual([people]);
});
