import { expect, test, type Locator, type Page } from '@playwright/test';
import { answer, devLogin, devSignIn, openDialog, openFilters, openFold, overflow, question, settle, watchErrors } from './helpers';
import { draftRequest, laDate, removeRequest } from './request-helpers';

/**
 * The Tidy Requests & Finance page (web/design/spec.md § Tidy): the same figures, toolbar and
 * compact tables on every tab, and the forms in the record pop-up. The purchase lifecycle is
 * covered in lifecycle.spec.ts and deadlines in purchase-deadline.spec.ts.
 */
const form = (page: Page) => openDialog(page).locator('[data-request-form]');
const leaving = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });

test('a request is one row that says what, who, when and how much, and opens on a click', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const r = await draftRequest(page, { type: 'reimbursement', vendor: 'Tidy vendor', neededBy: laDate(3) });
  try {
    await page.goto('/finance?scope=mine');
    await settle(page);
    const row = page.locator('#fin-panel tbody tr', { hasText: r.title });
    for (const said of ['Tidy vendor', 'Draft', '$12.34', r.number, 'in 3 days']) await expect(row).toContainText(said);
    if (info.project.name === 'desktop') expect((await row.boundingBox())!.height).toBeLessThanOrEqual(39);
    await row.getByText('Draft', { exact: true }).click();
    await expect(openDialog(page).locator(`[data-request-detail="${r.number}"]`)).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`scope=mine.*id=${r.id}`));
    await page.keyboard.press('Escape');
    await expect(page).toHaveURL(/\/finance\?scope=mine$/);

    // Searching by number finds it; a search with no result offers the way back.
    const rows = page.locator('#fin-panel tbody tr');
    await page.getByRole('searchbox', { name: 'Search requests' }).fill(r.number);
    await expect(rows).toHaveCount(1);
    await page.getByRole('searchbox', { name: 'Search requests' }).fill('no such purchase');
    await expect(page.getByText('No requests match.')).toBeVisible();
    // It clears the scope and the order too: either can be why nothing matches.
    await page.goto('/finance?scope=all&status=draft&sort=deadline');
    await settle(page);
    await page.getByRole('searchbox', { name: 'Search requests' }).fill('no such purchase');
    await page.locator('[data-state="empty"]').getByRole('button', { name: 'Clear filters' }).click();
    await expect(page).toHaveURL(/\/finance$/);
    await expect(row).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    await removeRequest(page, r.id);
  }
});

test('every tab has the figures, and money lines up at the right', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  for (const path of ['/finance', '/finance?tab=budgets', '/finance?tab=periods', ...['budget-vs-actual', 'fund-balances', 'statement-of-activities', 'statement-of-financial-position', 'statement-of-functional-expenses', 'form-990', 'trial-balance'].map((r) => `/finance?tab=reports&report=${r}`)]) {
    await page.goto(path);
    await settle(page);
    await expect(page.locator('[data-stat-row] .stat-tile'), path).toHaveCount(4);
    await expect(page.locator('#fin-panel table').first(), path).toBeVisible();
    if (info.project.name === 'desktop') {
      const aligned = await page.locator('#fin-panel :is(th, td).num').evaluateAll((cells) => cells.map((c) => getComputedStyle(c).textAlign));
      expect(aligned.every((a) => a === 'right'), path).toBe(true);
    }
    expect(await overflow(page), path).toEqual([]);
  }
  expect(errors).toEqual([]);
});

test('the search, the rows and the count of a list stand in one card', async ({ page }) => {
  await devLogin(page, 'coordinator');
  for (const path of ['/finance', '/design?view=list', '/design?view=mine']) {
    await page.goto(path);
    await settle(page);
    const card = page.locator('.tidy-card');
    const box = (await card.boundingBox())!;
    const parts = [card.getByRole('searchbox', { name: 'Search requests' }), ...(path.endsWith('mine') ? [card.getByRole('heading').first()] : [card.locator('tbody tr').first(), card.locator('.list-foot')])];
    for (const part of parts) {
      const at = (await part.boundingBox())!;
      expect(at.x, path).toBeGreaterThanOrEqual(box.x);
      expect(at.x + at.width, path).toBeLessThanOrEqual(box.x + box.width);
    }
    expect(await overflow(page), path).toEqual([]);
  }
});

test('phones fold the filters, and nothing in them is cut off', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'Wider screens show them all.');
  await devLogin(page, 'coordinator');
  const { width, height } = page.viewportSize()!;
  const inView = async (what: Locator) => {
    for (const el of await what.all()) {
      const box = (await el.boundingBox())!;
      expect(box.x, (await el.textContent())!).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width, (await el.textContent())!).toBeLessThanOrEqual(width);
    }
  };
  await page.goto('/finance');
  await settle(page);
  const status = page.getByRole('group', { name: 'Filter by status' });
  await expect(status).toBeHidden();
  expect((await page.locator('#fin-panel tbody tr').first().boundingBox())!.y).toBeLessThan(height / 2);
  await openFilters(page);
  await inView(status.getByRole('button'));
  await status.getByRole('button', { name: /^Pending/ }).click();
  await page.getByLabel('Sort').selectOption('deadline');
  await expect(page).toHaveURL(/status=pending&sort=deadline/);
  // The order is no filter: it isn't counted, and Clear filters leaves it.
  const toggle = page.locator('.tools-filter-toggle');
  await expect(toggle).toHaveAccessibleName('Filters 1 on');
  await page.locator('#req-filters').getByRole('button', { name: 'Mine', exact: true }).click();
  await expect(toggle).toHaveAccessibleName('Filters 2 on');
  await page.locator('#req-filters').getByRole('button', { name: 'Clear filters' }).click();
  await expect(toggle).toHaveAccessibleName('Filters');
  await expect(toggle).toBeFocused();
  await expect(page).toHaveURL(/\/finance\?sort=deadline$/);
  await expect(page.locator('#req-filters').getByRole('button', { name: 'Clear filters' })).toHaveCount(0);

  // The report is picked from a list, where wider screens have a button for each.
  await page.goto('/finance?tab=reports');
  await settle(page);
  await expect(page.getByRole('group', { name: 'Report' })).toBeHidden();
  await expect(page.getByLabel('Fund', { exact: true })).toBeHidden();
  const pick = page.getByRole('combobox', { name: 'Report' });
  await expect(pick.locator('option')).toHaveCount(7);
  await pick.selectOption({ label: 'Trial balance' });
  await expect(page).toHaveURL(/report=trial-balance/);
  await expect(page.getByRole('heading', { name: 'Trial balance' })).toBeVisible();
  await openFilters(page);
  await page.getByLabel('Fund', { exact: true }).selectOption({ index: 1 });
  await expect(toggle).toHaveAccessibleName('Filters 1 on');
});

test('Budgets and Reports clear their year and fund in one press, and keep the report', async ({ page }) => {
  await devLogin(page, 'coordinator');
  for (const [path, left] of [['/finance?tab=budgets', /\?tab=budgets$/], ['/finance?tab=reports&report=trial-balance', /\?tab=reports&report=trial-balance$/]] as const) {
    await page.goto(path);
    await settle(page);
    await openFilters(page);
    const clear = page.locator('#fin-filters').getByRole('button', { name: 'Clear filters' });
    await expect(clear).toHaveCount(0);
    await page.getByLabel('Fiscal year').selectOption({ index: 2 });
    await page.getByLabel('Fund', { exact: true }).selectOption({ index: 1 });
    await expect(page).toHaveURL(/fy=\d+&fund=/);
    await clear.click();
    await expect(page).toHaveURL(left);
    await expect(clear).toHaveCount(0);
    await expect(page.getByLabel('Fund', { exact: true })).toHaveValue('');
    expect(await overflow(page)).toEqual([]);
  }
});

test('no amount is cut off in any report or budget, from a small tablet up', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'it sets its own widths');
  test.slow();
  await devLogin(page, 'coordinator');
  // As they are, then ten times as large.
  let times = 1;
  const grow = (v: unknown, key = ''): unknown =>
    Array.isArray(v) ? v.map((x) => grow(x)) : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, grow(x, k)])) : typeof v === 'number' && key.endsWith('Cents') ? v * times : v;
  await page.route(/\/api\/finance\/(reports\/|summary)/, async (route) => {
    const r = await route.fetch();
    await route.fulfill({ response: r, json: grow(await r.json()) });
  });
  const reports = ['budget-vs-actual', 'fund-balances', 'statement-of-activities', 'statement-of-financial-position', 'statement-of-functional-expenses', 'form-990', 'trial-balance'];
  for (times of [1, 10])
    for (const path of ['/finance?tab=budgets', ...reports.map((r) => `/finance?tab=reports&report=${r}`)]) {
      await page.setViewportSize({ width: 768, height: 1000 });
      await page.goto(path);
      await settle(page);
      for (const width of [768, 820, 1024, 1440]) {
        await page.setViewportSize({ width, height: 1000 });
        await expect(page.locator('#fin-panel .fin-table td.num').first()).toBeVisible();
        const cut = await page.locator('#fin-panel .fin-wrap').evaluateAll((wraps) =>
          wraps.flatMap((w) => [
            ...(w.scrollWidth > w.clientWidth ? [`the table is ${w.scrollWidth - w.clientWidth}px too wide`] : []),
            ...[...w.querySelectorAll<HTMLElement>('.num')].filter((c) => c.scrollWidth > c.clientWidth).map((c) => c.textContent),
            ...[...w.querySelectorAll<HTMLElement>('td.fin-name, td.is-line')].filter((c) => c.clientWidth < 80).map((c) => `${c.textContent} has only ${c.clientWidth}px`),
          ]),
        );
        expect(cut, `${path} at ${width}, amounts times ${times}`).toEqual([]);
      }
    }
});

test('on a phone the amounts of every row stand in the same columns', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'phones only');
  await devLogin(page, 'coordinator');
  for (const path of ['/finance?tab=budgets', '/finance?tab=reports', '/finance?tab=reports&report=fund-balances', '/finance?tab=reports&report=form-990']) {
    await page.goto(path);
    await settle(page);
    const uneven = await page.locator('#fin-panel .fin-table').evaluateAll((tables) =>
      tables.flatMap((t) => {
        const at: Record<string, number> = {};
        const bad: string[] = [];
        for (const cell of t.querySelectorAll<HTMLElement>('tbody td[data-label], tfoot td[data-label]')) {
          if (!cell.textContent || cell.classList.contains('is-line')) continue;
          const { left, width } = cell.getBoundingClientRect();
          const label = cell.dataset.label!;
          if (Math.abs((at[label] ??= left) - left) > 1) bad.push(`${label} at ${left}, not ${at[label]}`);
          if (cell.scrollWidth > Math.ceil(width)) bad.push(`${label} "${cell.textContent}" is cut off`);
        }
        return bad;
      }),
    );
    expect(uneven, path).toEqual([]);
    expect(await overflow(page), path).toEqual([]);
  }
});

test('a report keeps every amount, named, on a phone', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'phones only');
  await devLogin(page, 'coordinator');
  await page.goto('/finance?tab=reports&report=budget-vs-actual');
  await settle(page);
  const cells = page.locator('#fin-panel tbody tr').first().locator('td.num');
  await expect(cells).toHaveCount(5);
  for (const cell of await cells.all()) await expect(cell).toBeVisible();
  for (const label of ['Budget', 'Actual', 'Committed', 'Variance', 'Spent, %']) await expect(page.locator(`#fin-panel tbody tr:first-child td[data-label="${label}"]`)).toBeVisible();
});

test('the request form keeps its total in view and never loses typed text unasked', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await page.goto('/finance?scope=mine');
  await settle(page);
  await page.locator('[data-new-request]').click();
  await expect(page).toHaveURL(/scope=mine&new=1/);
  // Nothing typed: Escape just closes it, back where it was opened.
  await expect(form(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/finance\?scope=mine$/);

  await page.locator('[data-new-request]').click();
  await form(page).getByLabel('What is it?').fill('Tidy supplies');
  await form(page).getByLabel('Quantity').fill('3');
  await form(page).getByLabel('Unit cost').fill('10.50');
  await form(page).getByLabel('Tax + shipping').fill('2');
  const total = form(page).locator('[data-total]');
  await expect(total).toHaveText('$33.50');
  await form(page).getByLabel('Justification').scrollIntoViewIfNeeded();
  await expect(total).toBeInViewport();

  for (const leave of [() => page.keyboard.press('Escape'), () => page.goBack()]) {
    await leave();
    await expect(leaving(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(form(page).getByLabel('What is it?')).toHaveValue('Tidy supplies');
    await expect(page).toHaveURL(/new=1/);
  }

  // A mistake inside a closed section opens it.
  await openFold(form(page), /^More details/);
  await form(page).getByLabel('Item link').fill('not a link');
  await form(page).getByRole('button', { name: /^More details/ }).click();
  await form(page).getByRole('button', { name: 'Save as draft' }).click();
  await expect(form(page).getByRole('button', { name: /^More details/ })).toHaveAttribute('aria-expanded', 'true');
  await expect(form(page).getByText('fields need attention')).toBeVisible();

  await form(page).getByRole('button', { name: 'Cancel' }).click();
  await leaving(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('while a request is being saved, the form stays open, then shows the request', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'the form is the same on every screen');
  await devLogin(page, 'officer');
  await page.goto('/finance?new=1');
  const f = form(page);
  const title = `tidy-e2e saving ${Date.now()}`;
  await f.getByLabel('What is it?').fill(title);
  await f.getByLabel('Vendor').fill('Target');
  await f.getByLabel('Unit cost').fill('18');
  await f.getByLabel('Budget category').selectOption({ index: 1 });
  await f.getByLabel('Justification').fill('Markers for the workshop.');
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/requests', async (route) => {
    if (route.request().method() === 'POST') await held;
    await route.continue();
  });
  await f.getByRole('button', { name: 'Save as draft' }).click();
  await expect(f.getByRole('button', { name: 'Saving…' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await expect(f).toBeVisible();
  await expect(leaving(page)).toHaveCount(0);
  release();
  await expect(page).toHaveURL(/[?&]id=/);
  await expect(openDialog(page).getByText('Saved as a draft. Submit it when you are ready.')).toBeVisible();
  await expect(openDialog(page).locator('.timeline-title').first()).toHaveText('Created as a draft');
  await removeRequest(page, new URL(page.url()).searchParams.get('id')!);
});

test('the budget is edited in the pop-up at its own address, with its total in view', async ({ page }, info) => {
  test.skip(info.project.name === 'tablet', 'one wide and one narrow screen are enough');
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/finance?tab=budgets');
  await settle(page);
  await page.getByRole('link', { name: 'Edit budget' }).click();
  await expect(page).toHaveURL(/tab=budgets&edit=budget/);
  const editor = openDialog(page).locator('[data-budget-editor]');
  const amount = editor.getByLabel('Amount, line 1', { exact: true });
  const before = await amount.inputValue();
  const total = editor.locator('[data-budget-total]');
  const was = await total.textContent();
  await amount.fill((Number(before) + 100).toFixed(2));
  await expect(total).not.toHaveText(was!);
  await expect(total).toBeInViewport();

  await page.goBack();
  await expect(leaving(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await editor.getByRole('button', { name: 'Undo changes' }).click();
  await expect(amount).toHaveValue(before);
  await expect(editor.getByRole('button', { name: 'Save budget' })).toBeDisabled();

  // Saving asks first; a change shows on the page behind it.
  const notes = editor.getByLabel('Notes, line 1', { exact: true });
  const kept = await notes.inputValue();
  for (const text of [`Tidy note ${Date.now()}`, kept]) {
    await notes.fill(text);
    await editor.getByRole('button', { name: 'Save budget' }).click();
    await answer(page);
    await expect(editor.getByText(/budget saved\./)).toBeVisible();
    await expect(editor.getByRole('button', { name: 'Save budget' })).toBeDisabled();
  }
  expect(await overflow(page)).toEqual([]);
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/finance\?tab=budgets$/);
  await expect(page.locator('#budget-lines').getByText(kept, { exact: true }).first()).toBeAttached();
  expect(errors).toEqual([]);
});

test('officers who cannot approve see the budget but no way to change it', async ({ page }) => {
  await devSignIn(page, { user: 'user-ava' });
  await page.goto('/finance?tab=budgets&edit=budget');
  await settle(page);
  await expect(page.locator('#budget-lines table')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Edit budget' })).toHaveCount(0);
  await expect(openDialog(page)).toHaveCount(0);
});

test('a typed decision comment is not lost by closing the panel', async ({ page }) => {
  await devLogin(page, 'officer');
  const r = await draftRequest(page);
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  await devLogin(page, 'coordinator');
  await page.goto(`/finance?id=${r.id}`);
  await settle(page);
  await openDialog(page).getByLabel(/^Comment/).fill('Ask for a quote first.');
  await openDialog(page).getByRole('button', { name: 'Close', exact: true }).click();
  await expect(leaving(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await openDialog(page).getByRole('button', { name: 'Deny' }).click();
  await expect(openDialog(page).getByText('Denied.', { exact: true })).toBeVisible();
  await expect(openDialog(page).locator('.detail-sub .badge')).toHaveText('Denied');
  // Nothing is waiting to be saved now, so it just closes.
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
});

const refuse = (page: Page, url: string, method: string) =>
  page.route(url, (route) => (route.request().method() === method ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no' } } }) : route.fallback()));

test('Escape does nothing while a decision is saved, and closes the panel right after', async ({ page }) => {
  await devLogin(page, 'officer');
  const r = await draftRequest(page);
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  await devLogin(page, 'coordinator');
  await page.goto(`/finance?id=${r.id}`);
  await settle(page);
  const panel = openDialog(page);
  let release!: () => void;
  const held = new Promise<void>((done) => (release = done));
  await page.route(`**/api/requests/${r.id}/deny`, async (route) => {
    await held;
    await route.continue();
  });
  await panel.getByLabel(/^Comment/).fill('Ask for a quote first.');
  await panel.getByRole('button', { name: 'Deny' }).click();
  await expect(panel.getByRole('button', { name: 'Denying…' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await expect(panel).toBeVisible();
  // A key press from here can come too late to tell: ask the page itself, before it paints the outcome.
  const heard = page.evaluate(() => new Promise<boolean>((resolve) => {
    const seen = new MutationObserver(() => {
      if (!document.querySelector('dialog[open]')?.textContent?.includes('Denied.')) return;
      seen.disconnect();
      setTimeout(() => resolve(document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))));
    });
    seen.observe(document.body, { childList: true, subtree: true, characterData: true });
  }));
  release();
  expect(await heard, 'nothing stops the first Escape').toBe(true);
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
});

test('a decision that fails says so by its button, and keeps the comment', async ({ page }) => {
  await devLogin(page, 'officer');
  const r = await draftRequest(page);
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  await devLogin(page, 'coordinator');
  await refuse(page, `**/api/requests/${r.id}/approve`, 'POST');
  await page.goto(`/finance?id=${r.id}`);
  await settle(page);
  const panel = openDialog(page);
  await panel.getByLabel(/^Comment/).fill('Good price.');
  await panel.getByRole('button', { name: /^Approve \$/ }).click();
  await answer(page);
  const failed = panel.locator('.action-panel [data-failed]');
  await expect(failed).toContainText('The server said no');
  await expect(failed).toBeInViewport({ ratio: 1 });
  await expect(panel.getByLabel(/^Comment/)).toContainText('Good price.');
  await expect(panel.getByLabel(/^Comment/)).toBeFocused();
  await panel.getByRole('button', { name: 'Deny' }).click();
  await expect(panel.getByText('Denied.', { exact: true })).toBeVisible();
  await expect(panel.locator('[data-failed]')).toHaveCount(0);
});

test('a new needed-by date in the panel is not dropped unasked', async ({ page }) => {
  await devLogin(page, 'officer');
  const r = await draftRequest(page, { neededBy: laDate(3) });
  try {
    await page.goto('/finance?scope=mine');
    await settle(page);
    await page.locator(`[data-request-link="${r.number}"]`).click();
    const panel = openDialog(page);
    await panel.getByRole('button', { name: 'Change', exact: true }).click();
    const date = panel.locator('#rq-needed-edit');
    await date.fill(laDate(10));
    for (const leave of [() => panel.getByRole('button', { name: 'Close', exact: true }).click(), () => page.goBack()]) {
      await leave();
      await expect(leaving(page)).toBeVisible();
      await page.getByRole('button', { name: 'Keep editing' }).click();
      await expect(date).toHaveValue(laDate(10));
    }
    // A date that didn't save says so beside it; Cancel puts the old one back, and nothing is asked.
    await refuse(page, `**/api/requests/${r.id}`, 'PATCH');
    await panel.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(panel.locator('#rq-needed-edit-error')).toContainText('The server said no');
    await expect(panel.locator('#rq-needed-edit-error')).toBeInViewport({ ratio: 1 });
    await expect(date).toBeFocused();
    await panel.locator('.due-edit').getByRole('button', { name: 'Cancel' }).click();
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
  } finally {
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await removeRequest(page, r.id);
  }
});

test('a wrong budget line stops asking for attention once it is right or gone', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/finance?tab=budgets&edit=budget');
  await settle(page);
  const editor = openDialog(page).locator('[data-budget-editor]');
  const lines = await editor.locator('tbody tr').count();
  await editor.getByRole('button', { name: 'Add line' }).click();
  await editor.getByLabel('Amount, line 1', { exact: true }).fill('lots');
  await editor.getByRole('button', { name: 'Save budget' }).click();
  await expect(editor.getByText('2 lines need attention.')).toBeVisible();
  await editor.getByLabel('Amount, line 1', { exact: true }).fill('500');
  await expect(editor.getByText('One line needs attention.')).toBeVisible();
  await editor.getByRole('button', { name: `Remove line ${lines + 1}`, exact: true }).click();
  await expect(editor.getByText(/need(s)? attention/)).toHaveCount(0);
  await expect(editor.locator('.field-error')).toHaveCount(0);
});

test('the budget pop-up says when it cannot load, and tries again', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await refuse(page, '**/api/lookups', 'GET');
  await page.goto('/finance?tab=budgets&edit=budget');
  const popup = page.locator('#budget-form');
  await expect(popup.getByText('The server said no')).toBeVisible();
  await page.unroute('**/api/lookups');
  await popup.getByRole('button', { name: /try again/i }).click();
  await expect(popup.locator('[data-budget-editor]')).toBeVisible();
});

for (const [status, to] of [['open', 'closed'], ['closed', 'locked']] as const) {
  test(`a period is ${to} only on a yes, once, and a refusal is said in view`, async ({ page }) => {
    await devLogin(page, 'coordinator');
    const periods: { id: string; name: string }[] = [];
    await page.route('**/api/finance/periods', async (route) => {
      const body = await (await route.fetch()).json();
      // A year that is over, so every month of it can be closed or locked.
      body.periods = Array.from({ length: 12 }, (_, i) => {
        const start = new Date(Date.UTC(2024, 6 + i, 1));
        return {
          id: `past-${i}`, fiscalYear: 2025, status,
          name: start.toLocaleDateString('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' }),
          startDate: start.toISOString().slice(0, 10), endDate: new Date(Date.UTC(2024, 7 + i, 0)).toISOString().slice(0, 10),
        };
      });
      periods.splice(0, periods.length, ...body.periods);
      await route.fulfill({ json: body });
    });
    const sent: unknown[] = [];
    page.on('request', (r) => { if (r.method() !== 'GET' && r.url().includes('/api/finance/periods')) sent.push([r.method(), new URL(r.url()).pathname, r.postDataJSON()]); });
    await refuse(page, '**/api/finance/periods/*/close', 'POST');
    await page.goto('/finance?tab=periods');
    await settle(page);
    const button = page.locator('[data-period-action]').last();
    const label = (await button.getAttribute('aria-label'))!;
    const period = periods.find((p) => label.endsWith(p.name))!;
    await button.click();
    await answer(page, false);
    expect(sent).toEqual([]);
    await button.click();
    expect(await answer(page)).toContain(`${label}?`);
    await expect(page.locator('[data-failed]')).toContainText('The server said no');
    await expect(page.locator('[data-failed]')).toBeInViewport({ ratio: 1 });
    expect(sent).toEqual([['POST', `/api/finance/periods/${period.id}/close`, { to }]]);
  });
}

test('a reimbursement that awaits payment says the payout was approved in its tooltip', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'Tooltips need a mouse.');
  await devLogin(page, 'coordinator');
  await page.route('**/api/requests?*', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.items[0].status = 'reimbursed';
    await route.fulfill({ json: body });
  });
  await page.goto('/finance');
  const row = page.locator('#fin-panel tbody tr').first();
  await expect(row).toContainText('Awaiting payment');
  await expect(row.getByTitle('Approved for payout, awaiting payment')).toBeVisible();
});

test('a reimbursement keeps its title, its kind and its deadline at every width', async ({ page }, info) => {
  test.skip(info.project.name === 'tablet', 'sets its own widths');
  await devLogin(page, 'coordinator');
  await page.route('**/api/requests?*', async (route) => {
    const body = await (await route.fetch()).json();
    const r = body.items[0];
    Object.assign(r, { title: 'Demo night banner printing', type: 'reimbursement', status: 'approved', vendor: 'FedEx Office & Print', neededBy: '2026-01-12', requester: { ...r.requester, name: 'Priya Shahanova' } });
    await route.fulfill({ json: body });
  });
  await page.goto('/finance?scope=all');
  await settle(page);
  const row = page.locator('#fin-panel tbody tr').first();
  const whole = (e: HTMLElement) => e.scrollWidth <= e.clientWidth && e.getBoundingClientRect().right <= e.closest('td')!.getBoundingClientRect().right + 0.5;
  if (info.project.name === 'phone') {
    for (const width of [360, 390]) {
      await page.setViewportSize({ width, height: 844 });
      const line = row.locator('.fin-line');
      await expect(line.getByText('Reimbursement')).toBeVisible();
      const [box, due] = [(await line.boundingBox())!, (await line.locator('[data-line-due]').boundingBox())!];
      expect(due.x + due.width, `the deadline at ${width}`).toBeLessThanOrEqual(box.x + box.width + 0.5);
      expect(await line.locator('.fin-line-who').evaluate((e) => e.clientWidth), `the vendor at ${width}`).toBeGreaterThan(20);
    }
    return;
  }
  const title = row.getByRole('link', { name: 'Demo night banner printing' });
  const kind = row.locator('.fin-kind');
  expect(await title.evaluate(whole), 'the title at 1440').toBe(true);
  expect(await kind.evaluate(whole), 'the kind at 1440').toBe(true);
  expect((await row.boundingBox())!.height).toBeLessThanOrEqual(39);
  await page.setViewportSize({ width: 768, height: 1000 });
  for (const sidebar of [64, 232]) {
    await page.evaluate((w) => { document.documentElement.dataset.sidebar = w === 64 ? 'rail' : 'wide'; document.documentElement.style.setProperty('--sidebar', `${w}px`); }, sidebar);
    const cell = (await row.locator('.fin-title').boundingBox())!;
    const [a, b] = [(await title.boundingBox())!, (await kind.boundingBox())!];
    const own = await title.evaluate((e) => e.scrollWidth);
    expect(a.width, `the title beside a ${sidebar}px sidebar`).toBeGreaterThan(Math.min(cell.width, own) - 1);
    expect(b.y, 'the kind is under it').toBeGreaterThanOrEqual(a.y + a.height - 1);
    expect((await row.boundingBox())!.height).toBeLessThanOrEqual(39);
  }
});

test('on a phone every shaded total has room beside its text', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'phones only');
  await devLogin(page, 'coordinator');
  await page.goto('/finance?tab=reports&report=form-990');
  await settle(page);
  const rows = page.locator('#fin-panel tfoot .is-strong');
  await expect(rows.first()).toBeVisible();
  for (const css of await rows.evaluateAll((trs) => trs.map((tr) => { const s = getComputedStyle(tr); return s.boxShadow !== 'none' || parseFloat(s.paddingLeft) >= 8; }))) expect(css).toBe(true);
});

test('Cancel request is in the More menu, on the panel and on its own page', async ({ page }) => {
  // Only an approver may cancel, their own requests included.
  await devLogin(page, 'coordinator');
  const [a, b] = [await draftRequest(page), await draftRequest(page, { title: `e2e page ${Date.now()}` })];
  for (const r of [a, b]) expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  for (const url of [`/finance?id=${a.id}`, `/requests/${b.id}`]) {
    await page.goto(url);
    await settle(page);
    const panel = openDialog(page);
    await expect(panel.getByRole('button', { name: 'Cancel request' }), url).toHaveCount(0);
    const more = panel.getByRole('button', { name: 'More actions' });
    await more.press('Enter');
    await expect(page.getByRole('menuitem', { name: 'Cancel request' }), url).toBeFocused();
    await page.keyboard.press('Enter');
    expect(await answer(page, false)).toContain('Cancel this request?');
    await expect(more, url).toBeFocused();
    await more.press('Enter');
    await page.keyboard.press('Enter');
    await question(page).getByRole('button', { name: 'Cancel request' }).click();
    await expect(panel.getByText('Cancelled.'), url).toBeVisible();
    await expect(more, url).toHaveCount(0);
    expect(await overflow(page), url).toEqual([]);
  }
});

test('the figures count every request, whatever the list is searched for', async ({ page }) => {
  // One of someone else's, and one of the officer's own.
  await devLogin(page, 'coordinator');
  const other = await draftRequest(page);
  expect((await page.request.post(`/api/requests/${other.id}/submit`)).ok()).toBe(true);
  await devLogin(page, 'officer');
  const r = await draftRequest(page, { title: `e2e figures ${Date.now()}` });
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  try {
    const { counts } = await (await page.request.get('/api/requests?scope=all&limit=1')).json();
    const { counts: mine } = await (await page.request.get('/api/requests?scope=mine&limit=1')).json();
    expect(counts.submitted).toBeGreaterThan(mine.submitted);
    // An officer's list starts with their own.
    await page.goto('/finance');
    await settle(page);
    const pending = page.locator('[data-stat="pending"]');
    const figure = pending.locator('.stat-tile-value');
    await expect(figure).toHaveText(String(counts.submitted));
    await openFilters(page);
    const chip = page.getByRole('group', { name: 'Filter by status' }).getByRole('button', { name: /^Pending/ });
    await expect(chip).toContainText(String(mine.submitted));
    await page.getByRole('searchbox', { name: 'Search requests' }).fill(r.title);
    await expect(chip).toHaveText('Pending1');
    await expect(figure).toHaveText(String(counts.submitted));
    // The figure's link lists what it counts: the search goes, also one typed a moment ago.
    const box = page.getByRole('searchbox', { name: 'Search requests' });
    const rows = page.locator('#fin-panel tbody tr');
    await pending.click();
    await expect(page).toHaveURL(/scope=all&status=pending/);
    await expect(box).toHaveValue('');
    await expect(rows).toHaveCount(counts.submitted);
    await box.pressSequentially('no such purchase');
    await pending.click();
    await expect(box).toHaveValue('');
    await page.waitForTimeout(400); // past the search's own delay
    await expect(rows).toHaveCount(counts.submitted);
    // A status button keeps it.
    await box.fill(r.title);
    await expect(rows).toHaveCount(1);
    await openFilters(page);
    await chip.click();
    await expect(box).toHaveValue(r.title);
  } finally {
    await devLogin(page, 'coordinator');
    for (const { id } of [r, other]) await page.request.post(`/api/requests/${id}/transition`, { data: { to: 'cancelled' } });
  }
});

test('figures that can’t be loaded at first say so while the list works, and Retry gets them', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const { counts } = await (await page.request.get('/api/requests?scope=all&limit=1')).json();
  let down = true;
  await page.route(/\/api\/requests\?(?=.*scope=all)(?=.*limit=1(&|$))/, (route) => (down ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'No' } } }) : route.fallback()));
  await page.goto('/finance');
  const awaiting = page.locator('[data-stat="awaiting-payment"]');
  await expect(awaiting).toContainText('Unavailable');
  await expect(page.locator('#fin-panel tbody tr').first()).toBeVisible();
  down = false;
  await awaiting.getByRole('button', { name: 'Retry' }).click();
  await expect(awaiting.locator('.stat-tile-value')).toHaveText(String(counts.reimbursed ?? 0));
  await expect(page.locator('[data-stat="pending"] .stat-tile-value')).toHaveText(String(counts.submitted ?? 0));
});

test('figures that can’t be loaded again say so, and Retry on them leaves the list alone', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const r = await draftRequest(page);
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  const { counts } = await (await page.request.get('/api/requests?scope=all&limit=1')).json();
  let down = false;
  let hold = Promise.resolve();
  await page.route(/\/api\/requests\?(?=.*scope=all)(?=.*limit=1(&|$))/, async (route) => {
    await hold;
    return down ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'No' } } }) : route.fallback();
  });
  await page.goto(`/finance?id=${r.id}`);
  await settle(page);
  const pending = page.locator('[data-stat="pending"]');
  const figure = pending.locator('.stat-tile-value');
  await expect(figure).toHaveText(String(counts.submitted));
  down = true;
  const panel = openDialog(page);
  await panel.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Cancel request' }).click();
  await answer(page);
  await expect(panel.getByText('Cancelled.')).toBeVisible();
  await panel.locator('.drawer-tools').getByRole('button', { name: 'Close', exact: true }).click();
  await expect(panel).toHaveCount(0);
  await expect(pending).toContainText('Unavailable');
  await expect(figure).toHaveText('—');
  await expect(page.locator('#fin-panel tbody tr').first()).toBeVisible();
  const address = page.url();
  down = false;
  let release!: () => void;
  hold = new Promise<void>((done) => (release = done));
  await pending.getByRole('button', { name: 'Retry' }).click();
  // The old number is known to be wrong: it doesn't come back meanwhile.
  await expect(pending).toHaveAttribute('aria-busy', 'true');
  release();
  await expect(figure).toHaveText(String(counts.submitted - 1));
  expect(page.url()).toBe(address);
});
