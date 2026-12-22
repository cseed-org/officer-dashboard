import { test, expect, type Page } from '@playwright/test';
import { devLogin, devSignIn, openFilters, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';
import { defaultWidgetLayout } from '../src/ui/widgets/catalog';

/**
 * V0.6 purchase "needed by" deadlines: the form, the Finance list (due hints and deadline
 * sort), the request detail's inline edit, the Home calendar source and the My actions hint.
 * Uses the seeded requests (BuildHer workshop snacks, approved, needed by 2026-11-06) and
 * creates its own `deadline-e2e-…` drafts, deleting them afterwards. Pages that show
 * "due in N days" run with the browser clock fixed at 2026-11-04 (America/Los_Angeles).
 * SHOTS=purchase-deadlines also writes tmp/shots/purchase-deadlines/ screenshots (shots.ts).
 */
const shotDir = shotsDir('purchase-deadlines');
const SHOTS = !!shotDir;
const FIXED = new Date('2026-11-04T10:00:00-08:00');

/** YYYY-MM-DD `days` after today in Los Angeles (the tests' time zone). */
const laDate = (days: number) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Los_Angeles' }).format(new Date(Date.now() + days * 86_400_000));

async function draft(page: Page, title: string, neededBy: string | null) {
  const lookups = await (await page.request.get('/api/lookups')).json();
  const account = lookups.expenseAccounts.find((a: { budgetable?: boolean }) => a.budgetable !== false) ?? lookups.expenseAccounts[0];
  const res = await page.request.post('/api/requests', {
    data: { type: 'club_purchase', title, vendor: 'E2E vendor', quantity: 1, unitCostCents: 1234, taxShipCents: 0, expenseAccountId: account.id, fundId: lookups.funds[0].id, justification: 'Deadline e2e', neededBy },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request as { id: string; number: string };
}
const remove = (page: Page, id: string) => page.request.delete(`/api/requests/${id}`).catch(() => {});

test('the form rejects a past needed-by date and offers today as the earliest', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await page.goto('/finance?new=1');
  const input = page.getByLabel('needed by');
  await expect(input).toHaveAttribute('min', laDate(0));
  await page.getByLabel('what is it?').fill('deadline-e2e past');
  await input.fill(laDate(-1));
  await page.getByRole('button', { name: /save as draft|save draft/i }).click();
  await expect(page.locator('#rq-needed-error')).toContainText('today or later');
  await expect(input).toHaveAttribute('aria-invalid', 'true');
  expect(errors).toEqual([]);
});

test('Finance lists due hints, sorts by deadline, and the requester edits a draft deadline', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const soon = await draft(page, `deadline-e2e soon ${Date.now()}`, laDate(3));
  const later = await draft(page, `deadline-e2e later ${Date.now()}`, laDate(20));
  try {
    await page.goto('/finance?scope=mine');
    const row = page.locator('tr, li').filter({ hasText: soon.number }).first();
    await expect(row).toContainText('in 3 days');
    await openFilters(page);
    await page.getByLabel('sort').selectOption('deadline');
    await expect(page).toHaveURL(/sort=deadline/);
    // The address changes before the sorted list is in.
    await expect.poll(async () => {
      const numbers = await page.locator('[data-request-link]').evaluateAll((els) => els.map((e) => e.getAttribute('data-request-link')));
      return numbers.includes(soon.number) && numbers.indexOf(soon.number) < numbers.indexOf(later.number);
    }).toBe(true);

    await page.goto(`/finance?id=${soon.id}`);
    await page.getByRole('button', { name: 'change' }).click();
    const edit = page.getByLabel('Needed by', { exact: true }).last();
    await expect(edit).toBeFocused();
    await edit.fill(laDate(-2));
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('alert')).toContainText('today or later');
    await edit.fill(laDate(10));
    const patch = page.waitForResponse((r) => r.url().includes(`/api/requests/${soon.id}`) && r.request().method() === 'PATCH');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    expect((await patch).ok()).toBe(true);
    await expect(page.locator('.due-fact')).toContainText('due in 10 days');
    expect(errors).toEqual([]);
  } finally {
    await remove(page, soon.id);
    await remove(page, later.id);
  }
});

// D-22: a draft is private to its requester and directors, so another officer can neither
// open it nor edit its deadline.
test('another officer cannot open or edit someone else’s draft', async ({ page }) => {
  await devLogin(page, 'officer');
  const mine = await draft(page, `deadline-e2e private ${Date.now()}`, laDate(5));
  try {
    await devSignIn(page, { as: 'officer', user: 'user-marcus' });
    await page.goto(`/finance?id=${mine.id}`);
    expect((await page.request.get(`/api/requests/${mine.id}`)).status()).toBe(404);
    await expect(page.locator('.due-fact')).toHaveCount(0);
  } finally {
    await devLogin(page, 'officer');
    await remove(page, mine.id);
  }
});

for (const theme of THEMES) {
  test(`Home calendar shows purchase deadlines for directors · ${theme}`, async ({ page }, info) => {
    const errors = watchErrors(page);
    await page.clock.setFixedTime(FIXED);
    await useTheme(page, theme);
    await devLogin(page, 'coordinator');
    // V0.7: the Home calendar has no source controls; directors see the role's default sources,
    // which include purchase deadlines. The 2×2 week (Nov 2–8) has room for Nov 6's items.
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: [{ id: 'calendar', size: '2x2' }, { id: 'links', size: '2x1' }] } });
    await page.goto('/');
    await settle(page);
    const chip = page.locator('a.cal-chip', { hasText: 'BuildHer workshop snacks' }).first();
    await expect(chip).toBeVisible();
    await chip.focus();
    const popover = page.getByRole('group', { name: 'BuildHer workshop snacks details' });
    await expect(popover).toContainText('#2027-0004');
    await expect(popover).toContainText('approved');
    await expect(popover).toContainText('Purchase deadlines');
    await expect(popover.getByRole('link', { name: 'Open details →' })).toHaveAttribute('href', /\/finance\?id=req-0004/);
    expect(await overflow(page)).toEqual([]);
    if (SHOTS && info.project.name !== 'tablet') await page.screenshot({ path: `${shotDir}/calendar-${info.project.name}-${theme}.png` });
    await page.keyboard.press('Escape');
    await page.request.put('/api/me/prefs', { data: { widgetLayout: defaultWidgetLayout } });
    expect(errors).toEqual([]);
  });

  test(`Finance list and My actions show due hints · ${theme}`, async ({ page }, info) => {
    const errors = watchErrors(page);
    await page.clock.setFixedTime(FIXED);
    await useTheme(page, theme);
    // Ava requested the seeded BuildHer snacks (approved, needed by Nov 6).
    await devSignIn(page, { as: 'officer', user: 'user-ava' });
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
    await page.goto('/');
    await settle(page);
    const actions = page.locator('li[data-widget="my-action"]');
    await expect(actions).toContainText('due in 2 days');
    await page.goto('/finance?scope=all&sort=deadline');
    await settle(page);
    await expect(page.locator('tr, li').filter({ hasText: '2027-0004' }).first()).toContainText('in 2 days');
    await expect(page.locator('tr, li').filter({ hasText: '2027-0005' }).first()).toContainText('in 8 days');
    expect(await overflow(page)).toEqual([]);
    if (SHOTS && info.project.name !== 'tablet') await page.screenshot({ path: `${shotDir}/finance-${info.project.name}-${theme}.png`, fullPage: info.project.name === 'phone' });
    if (SHOTS && info.project.name !== 'tablet') {
      await page.goto('/finance?id=req-0005');
      await settle(page);
      await expect(page.locator('.due-fact')).toContainText('due in 8 days');
      await page.screenshot({ path: `${shotDir}/detail-${info.project.name}-${theme}.png` });
    }
    // Four days later the approved snacks are overdue; fulfilled/closed rows never are.
    await page.clock.setFixedTime(new Date('2026-11-08T10:00:00-08:00'));
    await page.goto('/finance?scope=all&sort=deadline');
    await settle(page);
    const overdue = page.locator('tr, li').filter({ hasText: '2027-0004' }).first().locator('[data-due]');
    await expect(overdue).toHaveAttribute('data-due', 'overdue');
    await expect(overdue).toContainText('overdue by 2 days');
    await expect(page.locator('tr, li').filter({ hasText: '2027-0001' }).first().locator('[data-due]')).toHaveCount(0);
    if (SHOTS && info.project.name !== 'tablet') {
      await overdue.scrollIntoViewIfNeeded();
      await page.screenshot({ path: `${shotDir}/overdue-${info.project.name}-${theme}.png` });
    }
    expect(errors).toEqual([]);
  });
}

// Position, size and controls are the same in both themes; screenshots are wanted in each.
for (const theme of SHOTS ? THEMES : THEMES.slice(0, 1)) {
  for (const size of ['4x2', '2x2', '2x1'] as const) {
    test(`calendar at ${size}: no source controls, no overflow, no layout shift when the feed loads · ${theme}`, async ({ page }, info) => {
      const errors = watchErrors(page);
      await page.clock.setFixedTime(FIXED);
      await useTheme(page, theme);
      await devLogin(page, 'coordinator');
      await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true, widgetLayout: [{ id: 'calendar', size }, { id: 'links', size: '2x1' }] } });
      // Hold the feed so the grid's first paint (before items arrive) can be measured.
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      await page.route('**/api/calendar/feed**', async (route) => { await held; await route.continue(); });
      await page.goto('/');
      const widget = page.locator('section[data-block="calendar"]');
      const grid = widget.locator(size === '4x2' ? '.calm' : '.hcal');
      await expect(grid).toBeVisible();
      // The page and its tiles slide in. Measure once everything around the tile stands still; the feed is still held.
      await widget.evaluate((tile) => Promise.all(document.getAnimations()
        .filter((a) => ((a.effect as KeyframeEffect | null)?.target ?? null)?.contains(tile) && a.effect!.getComputedTiming().endTime !== Infinity)
        .map((a) => a.finished.catch(() => {}))));
      const before = await widget.boundingBox();
      release();
      // Phone-width month cells show dots instead of chips.
      await expect(widget.locator(size === '4x2' && info.project.name === 'phone' ? '.cal-dot' : 'a.cal-chip').first()).toBeVisible();
      await settle(page);
      const after = (await widget.boundingBox())!;
      for (const k of ['x', 'y', 'width', 'height'] as const) expect(Math.abs(after[k] - before![k]), `the tile keeps its ${k} once items load`).toBeLessThan(1);
      await expect(widget.locator('button:not([aria-haspopup=dialog])')).toHaveCount(0);
      await expect(widget.locator('select, details, summary')).toHaveCount(0);
      expect(await overflow(page)).toEqual([]);
      if (SHOTS && info.project.name !== 'tablet') await widget.screenshot({ path: `${shotDir}/calendar-${size}-${info.project.name}-${theme}.png` });
      await page.request.put('/api/me/prefs', { data: { widgetLayout: defaultWidgetLayout } });
      expect(errors).toEqual([]);
    });
  }
}
