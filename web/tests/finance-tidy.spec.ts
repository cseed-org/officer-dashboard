import { expect, test, type Page } from '@playwright/test';
import { devLogin, devSignIn, openDialog, openFold, overflow, settle, watchErrors } from './helpers';

/**
 * The Tidy Requests & Finance page (web/design/spec.md § Tidy): the same figures, toolbar and
 * compact tables on every tab, and the forms in the record pop-up. The purchase lifecycle is
 * covered in lifecycle.spec.ts and deadlines in purchase-deadline.spec.ts.
 */
const form = (page: Page) => openDialog(page).locator('[data-request-form]');
const leaving = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });
const laDate = (days: number) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Los_Angeles' }).format(new Date(Date.now() + days * 86_400_000));

async function draft(page: Page, data: Record<string, unknown> = {}) {
  const lookups = await (await page.request.get('/api/lookups')).json();
  const res = await page.request.post('/api/requests', {
    data: { type: 'club_purchase', title: `tidy-e2e ${Date.now()}`, vendor: 'Tidy vendor', quantity: 1, unitCostCents: 1234, taxShipCents: 0, expenseAccountId: lookups.expenseAccounts[0].id, fundId: lookups.funds[0].id, justification: 'Tidy e2e', ...data },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request as { id: string; number: string; title: string };
}
const remove = (page: Page, id: string) => page.request.delete(`/api/requests/${id}`).catch(() => {});

test('a request is one row that says what, who, when and how much, and opens on a click', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const r = await draft(page, { type: 'reimbursement', neededBy: laDate(3) });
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
    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(row).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    await remove(page, r.id);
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

test('a report keeps every amount, named, on a phone', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'phones only');
  await devLogin(page, 'coordinator');
  await page.goto('/finance?tab=reports&report=budget-vs-actual');
  await settle(page);
  const cells = page.locator('#fin-panel tbody tr').first().locator('td.num');
  await expect(cells).toHaveCount(5);
  for (const cell of await cells.all()) await expect(cell).toBeVisible();
  for (const label of ['Budget', 'Actual', 'Committed', 'Variance', 'Used']) await expect(page.locator(`#fin-panel tbody tr:first-child td[data-label="${label}"]`)).toBeVisible();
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

test('while a request is being saved, the form stays open, then shows the request', async ({ page }) => {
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
  await remove(page, new URL(page.url()).searchParams.get('id')!);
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

  // Saving asks first, as before; a change shows on the page behind it.
  const notes = editor.getByLabel('Notes, line 1', { exact: true });
  const kept = await notes.inputValue();
  for (const text of [`Tidy note ${Date.now()}`, kept]) {
    await notes.fill(text);
    page.once('dialog', (d) => void d.accept());
    await editor.getByRole('button', { name: 'Save budget' }).click();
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
  const r = await draft(page);
  expect((await page.request.post(`/api/requests/${r.id}/submit`)).ok()).toBe(true);
  await devLogin(page, 'coordinator');
  await page.goto(`/finance?id=${r.id}`);
  await settle(page);
  await openDialog(page).getByLabel(/^Comment/).fill('Ask for a quote first.');
  await openDialog(page).getByRole('button', { name: 'Close', exact: true }).click();
  await expect(leaving(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await openDialog(page).getByRole('button', { name: 'Deny' }).click();
  await expect(openDialog(page).getByText('Denied. The requester has been notified.')).toBeVisible();
  await expect(openDialog(page).locator('.detail-sub .badge')).toHaveText('Denied');
  // Nothing is waiting to be saved now, so it just closes.
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
});
