import { expect, test, type Page } from '@playwright/test';
import { devLogin, devSession, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';
import { defaultWidgetLayout, widgetCatalog, widgetDef } from '../src/ui/widgets/registry';

/** Widget cards (web/design/spec.md § Home): icon chips, whole-card links, rows, calendar. */
test.beforeEach(async ({ page }) => {
  await devSession(page, 'coordinator');
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: defaultWidgetLayout } });
});

/** Other specs sign in as this person and look at Home. */
test.afterEach(async ({ page }) => {
  await page.request.put('/api/me/prefs', { data: { widgetLayout: defaultWidgetLayout } });
});

for (const theme of THEMES) {
  test(`every widget has an icon chip and a sentence-case title; nothing overflows · ${theme}`, async ({ page }) => {
    const errors = watchErrors(page);
    await useTheme(page, theme);
    await devLogin(page, 'coordinator');
    await settle(page);
    const cards = page.locator('li[data-widget] section.wc');
    await expect(cards).toHaveCount(defaultWidgetLayout.length);
    for (const card of await cards.all()) {
      await expect(card.locator('.wc-chip svg')).toHaveCount(1);
      expect(await card.locator('.wc-title').textContent()).toMatch(/^[A-Z]/);
    }
    // Corner links ("all events →", "budgets →") are gone; tables are compact rows.
    await expect(page.locator('li[data-widget] .tile-link, li[data-widget] table')).toHaveCount(0);
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  });
}

test('calendar defaults to this week and loads one feed range and only my meetings', async ({ page }) => {
  const feeds: string[] = [];
  const meetings: string[] = [];
  let optionReads = 0;
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname;
    if (path === '/api/orgcal/events') meetings.push(r.url());
    if (path === '/api/calendar/feed') feeds.push(r.url());
    if (path === '/api/me/calendar-widget') optionReads++;
  });
  await page.request.put('/api/me/prefs', { data: { widgetLayout: [{ id: 'calendar', size: '2x2' }, { id: 'links', size: '2x1' }] } });
  await devLogin(page, 'coordinator');
  await settle(page);
  const calendar = page.locator('section[data-block="calendar"]');
  await expect(calendar).toHaveClass(/cw--week/);
  await expect(calendar.locator('.hcal-day')).toHaveCount(7);
  await expect(calendar.locator('.hcal-day').first()).toContainText('Mon');
  await expect(calendar.locator('.hcal-day').last()).toContainText('Sun');
  await expect(calendar.locator('.hcal-day.is-today')).toHaveCount(1);
  await expect(calendar.locator('button:not([aria-haspopup=dialog])')).toHaveCount(0);
  await expect(calendar.locator('select, details, summary')).toHaveCount(0);
  await page.waitForLoadState('networkidle');
  expect(feeds).toHaveLength(1);
  // One month-wide range (six weeks), no saved source list.
  const q = new URL(feeds[0]!).searchParams;
  expect(q.has('sources')).toBe(false);
  expect((Date.parse(q.get('end')!) - Date.parse(q.get('start')!)) / 86_400_000).toBe(42);
  expect(meetings).toHaveLength(1);
  const org = new URL(meetings[0]!).searchParams;
  expect(org.get('mine')).toBe('1');
  expect(Date.parse(org.get('from')!)).toBe(Date.parse(q.get('start')!) - 86_400_000);
  expect(Date.parse(org.get('to')!)).toBe(Date.parse(q.get('end')!) + 86_400_000);
  expect(optionReads).toBe(0);
});

test('4×2 calendar shows the month with real chips (dots on phones)', async ({ page }, info) => {
  await page.clock.setFixedTime(new Date('2026-11-04T10:00:00-08:00'));
  await page.request.put('/api/me/prefs', { data: { widgetLayout: [{ id: 'calendar', size: '4x2' }] } });
  await devLogin(page, 'coordinator');
  await settle(page);
  const calendar = page.locator('section[data-block="calendar"]');
  await expect(calendar).toHaveClass(/cw--month/);
  await expect(calendar.locator('.calm-day')).toHaveCount(42);
  if (info.project.name === 'phone') await expect(calendar.locator('.calm-day .cal-dot').first()).toBeVisible();
  else await expect(calendar.locator('.calm-day a.cal-chip').first()).toBeVisible();
  await expect(calendar.locator('.wc-aside')).toContainText('November 2026');
});

test('clicking a card navigates to its page; a row opens its own item', async ({ page }, info) => {
  test.skip(info.project.name === 'tablet', 'phone and desktop cover pointer and touch');
  await devLogin(page, 'coordinator');
  await settle(page);
  // Click empty card space (not the title) on the Budget remaining stat tile.
  const budget = page.locator('section[data-block="kpi-budget"]');
  const box = (await budget.boundingBox())!;
  await page.mouse.click(box.x + box.width - 12, box.y + box.height - 8);
  await expect(page).toHaveURL(/\/finance\?tab=budgets/);
  await page.goBack();
  await settle(page);
  const row = page.locator('section[data-block="recent-events"] a.row').first();
  const href = await row.getAttribute('href');
  expect(href).toMatch(/\/events\?id=/);
  await row.click();
  await expect(page).toHaveURL(new RegExp(href!.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
});

test('Links rows open in a new tab and the card has no link without Organization settings', async ({ page }) => {
  await devLogin(page, 'officer');
  const prefs = await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: defaultWidgetLayout } });
  await expect(prefs).toBeOK();
  await page.reload();
  await settle(page);
  const links = page.locator('section[data-block="links"]');
  await expect(links).toHaveClass(/wc--nolink/);
  await expect(links.locator('.wc-link')).toHaveCount(0);
  await expect(links.locator('a.link-row').first()).toHaveAttribute('target', '_blank');
});

test('Budget at 1×1: a donut with a compact legend, linking to budgets', async ({ page }) => {
  await page.request.put('/api/me/prefs', { data: { widgetLayout: [{ id: 'budget', size: '1x1' }, { id: 'kpi-budget', size: '1x1' }] } });
  await devLogin(page, 'coordinator');
  await settle(page);
  const card = page.locator('section[data-block="budget"]');
  await expect(card.locator('.wc-chip svg')).toHaveCount(1);
  await expect(card.locator('.donut[role="img"]')).toHaveAttribute('aria-label', /Budget FY\d+: \d+% used/);
  await expect(card.locator('.donut-sweep')).toHaveCount(1);
  const legend = card.locator('.blegend--compact li:not(.blegend-more)');
  expect(await legend.count()).toBeGreaterThan(0);
  // Names only: no amounts at 1×1, and "+n" accounts for every category left out.
  await expect(legend.first().locator('b')).not.toBeEmpty();
  await expect(card.locator('.blegend--compact')).not.toContainText('$');
  const more = card.locator('.blegend-more');
  if (await more.count()) await expect(more).toHaveText(/^\+\d+$/);
  await expect(card.locator('.wc-aside')).toHaveCount(0);
  expect(await overflow(page)).toEqual([]);
  const box = (await card.boundingBox())!;
  await page.mouse.click(box.x + box.width - 10, box.y + box.height - 8);
  await expect(page).toHaveURL(/\/finance\?tab=budgets/);
});

/** The widgets that come in 1×1. */
const ONE_BY_ONE = ['kpi-upcoming', 'kpi-checkin', 'kpi-reflection', 'kpi-budget', 'kpi-pending', 'web-analytics', 'traffic-security', 'performance', 'workers-d1', 'member-signups', 'budget'];
for (const role of ['coordinator', 'officer'] as const) {
  test(`every 1×1 widget can be added from the gallery and shows at 1×1 · ${role}`, async ({ page }, info) => {
    test.skip(role === 'officer' && info.project.name !== 'desktop', 'the gallery offers officers the same widgets on every size');
    const errors = watchErrors(page);
    await devLogin(page, role);
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: [] } });
    await page.reload();
    await settle(page);
    await page.getByRole('button', { name: 'Edit home' }).click();
    const gallery = page.getByRole('dialog', { name: 'Add a widget' });
    await page.locator('.blk-add').click();
    for (const id of ONE_BY_ONE) {
      const { title, about } = widgetDef(id)!;
      await expect(gallery.getByRole('listitem').filter({ hasText: `Add ${title}` })).toContainText(about);
      await gallery.getByRole('button', { name: `Add ${title}`, exact: true }).click();
      await expect(gallery.getByRole('button', { name: `Add ${title}`, exact: true })).toHaveCount(0);
    }
    await gallery.getByRole('button', { name: 'Close' }).click();
    const put = page.waitForResponse((r) => r.url().endsWith('/api/me/prefs') && r.request().method() === 'PUT');
    await page.getByRole('button', { name: 'Done' }).click();
    expect((await put).ok()).toBe(true);
    await page.reload();
    await settle(page);
    for (const id of ONE_BY_ONE) {
      const li = page.locator(`li[data-widget="${id}"]`);
      await expect(li, id).toHaveAttribute('data-size', '1x1');
      await expect(li.locator(`section[data-block="${id}"] .wc-title`), id).toContainText(widgetDef(id)!.title);
      await expect(li.locator('.wc-error'), id).toHaveCount(0);
    }
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  });
}

/** Each tile's title: cut off, wrapped past two lines, or under the move handle or remove button. Also its tile's height. */
const titleFaults = (page: Page) => page.locator('li[data-widget]').evaluateAll((tiles) => tiles.flatMap((li) => {
  const title = li.querySelector<HTMLElement>('.wc-title')!;
  const range = document.createRange();
  range.selectNodeContents(title.querySelector('a')?.firstChild ?? title);
  const text = range.getBoundingClientRect();
  const box = title.getBoundingClientRect();
  const card = li.querySelector('.wc')!.getBoundingClientRect();
  const beside = [...li.querySelectorAll('.wc-aside, .blk-handle, .blk-remove')].map((e) => e.getBoundingClientRect()).filter((r) => r.width > 0);
  const faults = [
    title.scrollWidth > title.clientWidth && 'cut',
    text.right > box.right + 1 && 'spills',
    new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size > 2 && 'over two lines',
    (text.top < card.top || text.right > card.right) && 'outside its tile',
    text.bottom > li.querySelector('.wc-body')!.getBoundingClientRect().top && 'over the figure',
    beside.some((r) => text.right > r.left && text.left < r.right && text.bottom > r.top && text.top < r.bottom) && 'covered',
  ].filter(Boolean);
  return faults.length ? [`${li.getAttribute('data-widget')} ${li.getAttribute('data-size')} "${title.textContent}": ${faults.join(', ')}`] : [];
}));

for (const theme of THEMES) {
  for (const width of [390, 360]) {
    test(`phone tiles show every title whole and stay level · ${width}px · ${theme}`, async ({ page }, info) => {
      test.skip(info.project.name !== 'phone', 'phone widths run once');
      await page.setViewportSize({ width, height: 844 });
      await useTheme(page, theme);
      // Every widget at its smallest size, then at its largest, where a note can sit beside the title.
      for (const pick of [0, -1]) {
        const widgetLayout = widgetCatalog.map((w) => ({ id: w.id, size: w.sizes.at(pick)! }));
        expect((await page.request.put('/api/me/prefs', { data: { widgetLayout } })).ok()).toBe(true);
        await page.goto('/');
        await settle(page);
        await expect(page.locator('li[data-widget] .wc-title')).toHaveCount(widgetCatalog.length);
        expect(await titleFaults(page)).toEqual([]);
        const small = await page.locator('li[data-size="1x1"]').evaluateAll((els) => [...new Set(els.map((e) => Math.round(e.getBoundingClientRect().height)))]);
        expect(small.length, `1×1 tile heights ${small}`).toBeLessThanOrEqual(1);
        expect(await overflow(page)).toEqual([]);
        await page.getByRole('button', { name: 'Edit home' }).click();
        await expect(page.locator('.blk-remove')).toHaveCount(widgetCatalog.length);
        expect(await titleFaults(page)).toEqual([]);
        // Each shows, and takes a tap that far around it.
        for (const [control, around] of [['.blk-handle', 3], ['.blk-remove', 7]] as const) {
          await expect(page.locator(control).first()).toHaveCSS('opacity', '1');
          expect(await page.locator(control).first().evaluate((b, by) => {
            b.scrollIntoView({ block: 'center' });
            const r = b.getBoundingClientRect();
            return [[r.left - by, r.top + 12], [r.right + by, r.top + 12], [r.left + 12, r.top - by], [r.left + 12, r.bottom + by]].every(([x, y]) => b.contains(document.elementFromPoint(x!, y!)));
          }, around), control).toBe(true);
        }
        await page.getByRole('button', { name: 'Cancel' }).click();
      }
    });
  }
}

test('phone tiles show the whole title beside “Stale”', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'phone widths run once');
  const ids = ['web-analytics', 'traffic-security', 'performance', 'workers-d1', 'member-signups'];
  const data = { members: 12, last7Days: 2 };
  await page.route('**/api/cloudflare/widgets', (route) => route.fulfill({ json: { widgets: ids.map((id) => ({ id, connected: true, lastSync: Date.now() - 72 * 60 * 60 * 1000, error: '', data })) } }));
  await page.request.put('/api/me/prefs', { data: { widgetLayout: ids.map((id) => ({ id, size: '1x1' })) } });
  for (const width of [390, 360]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/');
    await settle(page);
    await expect(page.locator('.wc-aside', { hasText: 'Stale' })).toHaveCount(ids.length);
    expect(await titleFaults(page), `${width}px`).toEqual([]);
  }
});
