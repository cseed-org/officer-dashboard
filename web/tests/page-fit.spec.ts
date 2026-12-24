import { expect, test } from '@playwright/test';
import { devSignIn, openFilters, pastEdge, settle } from './helpers';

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
    expect(await pastEdge(page), `${path}: elements past the right edge`).toEqual([]);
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
  const tables = ['/events', '/members', '/analytics?tab=events', '/officers', '/contacts', '/finance', '/finance?tab=periods', '/finance?tab=budgets', '/finance?tab=reports', '/design?view=list', '/design?view=mine',
    '/buildspace-launchpad', '/buildspace-launchpad?tab=projects', '/buildspace-launchpad?tab=mentors', '/buildspace-launchpad?tab=invites'];
  for (const path of [...tables, '/analytics', '/design', '/buildspace-launchpad?view=cards', '/buildspace-launchpad?tab=projects&view=cards', '/buildspace-launchpad?tab=projects&view=board', '/buildspace-launchpad?tab=programs']) {
    await page.goto(path);
    await settle(page);
    if (path === '/events') await page.getByRole('button', { name: /^Completed/ }).click();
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
        // A list ends with its card, whose border is outside it.
        const off = (el: Element) => Math.round(edge - (el.closest('.tidy-card') ?? el).getBoundingClientRect().right);
        const boxes = [...document.querySelectorAll('#fin-panel :is(.tt, .fin-table)')];
        const short = (table: Element) => {
          const card = table.closest('.tidy-card');
          return card ? Math.abs(Math.round(card.getBoundingClientRect().right - parseFloat(getComputedStyle(card).borderRightWidth) - table.getBoundingClientRect().right)) : 0;
        };
        return {
          tables: Math.min(...boxes.map(off)),
          inCard: Math.max(...boxes.map(short)),
          // A table that isn't at the edge has another one beside it.
          alone: boxes.filter((b) => off(b) > 1 && !boxes.some((o) => o.getBoundingClientRect().left > b.getBoundingClientRect().right)).length,
          buttons: [...document.querySelectorAll('#fin-panel .fin-head-do')].filter((b) => b.closest('section, .fin-head')!.getBoundingClientRect().right > edge - 2).map(off).filter((n) => n > 1),
          names: boxes.every((b) => b.querySelector('thead th')!.getBoundingClientRect().width >= 150),
          beside: boxes.length > 1 && new Set(boxes.map((b) => Math.round(b.getBoundingClientRect().left))).size > 1,
        };
      });
      const two = width >= 1920 && (await page.locator('#fin-panel .fin-split > :nth-child(2)').count()) > 0;
      await expect.poll(measure, `${path} at ${width}`).toEqual({ tables: 0, inCard: 0, alone: 0, buttons: [], names: true, beside: two });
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
  test.skip(info.project.name !== 'desktop', 'a wide screen is enough');
  await page.setViewportSize({ width: 1440, height: 600 });
  await devSignIn(page, { as: 'coordinator' }, '/buildspace-launchpad?tab=people');
  await settle(page);
  const heading = page.getByRole('columnheader', { name: 'Builder', exact: true });
  await expect(heading).toBeVisible();
  await page.locator('.tt tbody tr').nth(8).evaluate((row) => row.scrollIntoView());
  await expect.poll(async () => Math.round((await heading.boundingBox())!.y)).toBe(0);
});

test('long names in a Buildspace table are cut short, and the table stays in its box', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers it');
  await page.setViewportSize({ width: 1280, height: 800 });
  await devSignIn(page, { as: 'coordinator' }, '/buildspace-launchpad?tab=people');
  await settle(page);
  const table = page.locator('#bs-panel .tt');
  // Long names, in the widest sidebar.
  await page.evaluate(() => {
    document.documentElement.dataset.sidebar = 'wide';
    document.documentElement.style.setProperty('--sidebar', '320px');
    for (const el of document.querySelectorAll('#bs-panel .tt tbody tr:first-child td:nth-child(-n+5):not(:first-child)')) el.textContent = 'Wolfeschlegelsteinhausen Featherstonehaugh';
  });
  await expect.poll(() => table.evaluate((el) => {
    const box = el.parentElement!;
    return { past: box.scrollWidth - box.clientWidth, cut: el.querySelector('tbody td:nth-child(2)')!.scrollWidth > el.querySelector('tbody td:nth-child(2)')!.clientWidth };
  })).toEqual({ past: 0, cut: true });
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

test('the longest choice of a filter fits its field on phones', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'it sets its own widths');
  await devSignIn(page, { as: 'owner' }, '/');
  for (const [path, ...labels] of [
    ['/buildspace-launchpad?tab=people', 'Filter by track', 'Filter by attention'],
    ['/contacts', 'Speaking history', 'Topic'],
    ['/members', 'Has been officer'],
    ['/officers', 'Team'],
    ['/settings#audit-log', 'Who', 'Action'],
  ] as const) {
    await page.goto(path);
    await settle(page);
    await openFilters(page);
    for (const width of [390, 360]) {
      await page.setViewportSize({ width, height: 844 });
      for (const label of labels) {
        const cut = await page.getByLabel(label, { exact: true }).evaluate((el: HTMLSelectElement) => {
          const style = getComputedStyle(el);
          const pen = document.createElement('canvas').getContext('2d')!;
          pen.font = `500 ${style.fontSize} ${style.fontFamily}`;
          const room = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
          return [...el.options].map((o) => o.text).filter((text) => pen.measureText(text).width > room);
        });
        expect(cut, `${path}, ${label}, ${width}px`).toEqual([]);
      }
    }
  }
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
  for (const path of ['/buildspace-launchpad', '/design', '/finance', '/finance?tab=budgets', '/finance?tab=reports', '/finance?tab=periods', '/members', '/analytics']) {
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
  await page.getByRole('button', { name: /^Completed/ }).click();
  const table = page.locator('#events-completed .tt');
  await expect(table).toBeVisible();
  const heights = () => table.locator('tbody tr:not(.tt-group)').evaluateAll((rows) => [...new Set(rows.map((r) => Math.round(r.getBoundingClientRect().height)))]);
  const [list, people] = info.project.name === 'phone' ? [56, 64] : [38, 48];
  expect(await heights()).toEqual([list]);
  // The variant DataTable compact="people" adds, for the people pages to pick up.
  await table.evaluate((t) => t.classList.add('tt--people'));
  expect(await heights()).toEqual([people]);
});
