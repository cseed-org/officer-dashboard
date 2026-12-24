import { expect, test, type Locator, type Page } from '@playwright/test';
import { answer, devLogin, openDialog, overflow, settle, watchErrors } from './helpers';

/**
 * The full purchase lifecycle through the v2 UI against the real API: an officer creates a
 * club purchase with files in the new-request drawer, an approver denies-without-comment
 * (blocked), approves, marks it bought with the actual amount, then closes it. A second run
 * covers a reimbursement through payout. Each run creates new requests (agent-e2e marker).
 */
const badge = (page: Page) => openDialog(page).locator('.detail-sub .badge');
const contractChunk = /\/contracts[.\w-]*\.(?:js|ts)(?:\?.*)?$/;

async function fillRequiredRequest(form: Locator, title: string) {
  await form.getByLabel('what is it?').fill(title);
  await form.getByLabel('vendor').fill('E2E vendor');
  await form.getByLabel('unit cost').fill('18');
  await form.getByLabel('budget category').selectOption({ label: '5100 · Program supplies' });
  await form.getByLabel('justification').fill('Request form regression coverage.');
}

test('club purchase: officer submits, an approver approves, records the purchase and closes it', async ({ page }) => {
  const errors = watchErrors(page);
  const marker = `agent-e2e-${Date.now()}`;
  await devLogin(page, 'officer');
  await page.goto('/finance');
  await settle(page);
  await page.locator('[data-new-request]').click();
  const form = openDialog(page);
  await expect(form.getByRole('heading', { name: 'new purchase request' })).toBeVisible();
  await expect(form.getByLabel('what is it?')).toBeVisible();

  // Empty submit: field errors, first field focused.
  await form.getByRole('button', { name: 'submit for approval' }).click();
  await expect(form.getByText('fields need attention')).toBeVisible();
  await expect(form.getByLabel('what is it?')).toBeFocused();

  await form.getByLabel('club buys it').check();
  await form.getByLabel('what is it?').fill(`Hack Night pizza ${marker}`);
  await form.getByLabel('vendor').fill('Pagliacci');
  await form.getByLabel('quantity').fill('6');
  await form.getByLabel('unit cost').fill('24.50');
  await form.getByLabel('tax + shipping').fill('12.30');
  await expect(form.locator('[data-total]')).toHaveText('$159.30');
  await form.getByLabel('budget category').selectOption({ label: '5200 · Food & events' });
  await form.getByLabel('Fund', { exact: true }).selectOption({ label: 'General operating' });
  await form.getByLabel('justification').fill('Dinner for about 40 hackers at Hack Night.');
  await form.getByLabel(/Quote files/).setInputFiles([{ name: 'quote.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4 test quote') }]);
  expect(await overflow(page)).toEqual([]);
  await form.getByRole('button', { name: 'submit for approval' }).click();

  // The drawer swaps to the new request, focus on the confirmation.
  await expect(page).toHaveURL(/\/finance\?id=/);
  const detail = openDialog(page);
  await expect(detail.getByRole('heading', { level: 2, name: `Hack Night pizza ${marker}` })).toBeVisible();
  await expect(detail.getByText('Submitted. Your request is awaiting review.')).toBeVisible();
  await expect(detail.locator('[data-status-region]')).toBeFocused();
  await expect(badge(page)).toHaveText('Pending');
  await expect(detail.getByText('quote.pdf')).toBeVisible();
  // 05-finance-022: it never was a draft.
  await expect(detail.locator('.timeline-title').first()).toHaveText('Created');
  await expect(detail.getByRole('button', { name: /^Approve/ })).toHaveCount(0);
  const url = page.url();

  // The list behind the drawer has it.
  await page.keyboard.press('Escape');
  await expect(page.locator('main').getByRole('link', { name: `Hack Night pizza ${marker}` })).toBeVisible();

  // An approver (the coordinator).
  await devLogin(page, 'coordinator');
  await page.goto(url);
  await settle(page);
  const d = openDialog(page);
  await d.getByRole('button', { name: 'deny' }).click();
  await expect(d.getByText('Say why it is denied')).toBeVisible();
  await d.getByLabel(/Comment/).fill('Approved for Hack Night.');
  await d.getByRole('button', { name: 'approve $159.30' }).click();
  await answer(page);
  await expect(d.getByText('Approved.', { exact: true })).toBeVisible();
  await expect(badge(page)).toHaveText('Approved');
  await expect(d.locator('.timeline-comment')).toHaveText('Approved for Hack Night.');

  await d.getByRole('button', { name: 'mark as buying' }).click();
  await expect(badge(page)).toHaveText('Buying');
  await d.getByLabel('actual total').fill('151.10');
  await d.getByRole('button', { name: 'mark bought' }).click();
  await expect(d.getByText('Marked bought and posted $151.10')).toBeVisible();
  await expect(badge(page)).toHaveText('Bought');
  const close = d.locator('.action-row').getByRole('button', { name: 'Close request', exact: true });
  await close.click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
  await expect(close).toBeEnabled();
  await expect(badge(page)).toHaveText('Bought');
  await close.click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Close request' }).click();
  await expect(badge(page)).toHaveText('Closed');
  await expect(d.locator('ol.timeline')).toContainText('Bought · $151.10');
  expect(errors).toEqual([]);
});

test('reimbursement: an approver approves, approves the payout and confirms it was paid', async ({ page }) => {
  const errors = watchErrors(page);
  const marker = `agent-e2e-${Date.now()}`;
  await devLogin(page, 'officer');
  await page.goto('/finance?new=1');
  await settle(page);
  const form = openDialog(page);
  await form.getByLabel('what is it?').fill(`Workshop markers ${marker}`);
  await form.getByLabel('vendor').fill('Target');
  await form.getByLabel('unit cost').fill('18');
  await form.getByLabel('budget category').selectOption({ label: '5100 · Program supplies' });
  await form.getByLabel('justification').fill('Markers for BuildHer.');
  await form.getByRole('button', { name: 'submit for approval' }).click();
  await expect(page).toHaveURL(/\/finance\?id=/);
  const url = page.url();

  await devLogin(page, 'coordinator');
  await page.goto(url);
  await settle(page);
  const d = openDialog(page);
  await d.getByRole('button', { name: /^Approve/ }).click();
  await answer(page);
  await expect(badge(page)).toHaveText('Approved');
  await d.getByLabel('actual total').fill('16.40');
  await d.getByRole('button', { name: 'approve payout' }).click();
  await expect(d.getByText('Payout of $16.40')).toBeVisible();
  await expect(badge(page)).toHaveText('Approved for payout, awaiting payment');
  await d.getByRole('button', { name: 'confirm reimbursement paid' }).click();
  await answer(page);
  await expect(badge(page)).toHaveText('Closed');
  const timeline = d.locator('ol.timeline');
  await expect(timeline).toContainText('Payout approved · $16.40');
  await expect(timeline).toContainText('Reimbursement paid');
  expect(errors).toEqual([]);
});

test('request save guards a double submit while the contract chunk is pending', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  const marker = `agent-e2e-double-${Date.now()}`;
  const created: string[] = [];
  page.on('response', (response) => {
    if (new URL(response.url()).pathname !== '/api/requests' || response.request().method() !== 'POST') return;
    void response.json().then((body) => { if (body.request?.id) created.push(body.request.id); }).catch(() => {});
  });
  let release!: () => void;
  const held = new Promise<void>((r) => { release = r; });
  await page.route(contractChunk, async (route) => { await held; await route.continue(); });
  try {
    await devLogin(page, 'officer');
    await page.goto('/finance?new=1');
    const form = openDialog(page);
    await fillRequiredRequest(form, marker);
    const submit = form.locator('button[type="submit"]');
    await submit.evaluate((button) => {
      (button as HTMLButtonElement).click();
      (button as HTMLButtonElement).click();
    });
    await expect(submit).toBeDisabled();
    release();
    await expect(page).toHaveURL(/\/finance\?id=/);
    await expect.poll(() => created.length).toBe(1);
  } finally {
    release();
    for (const id of created) await page.request.delete(`/api/requests/${id}`).catch(() => {});
  }
});

test('request save reports a contract chunk import failure and re-enables submit', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  await page.route(contractChunk, (route) => route.abort());
  await devLogin(page, 'officer');
  await page.goto('/finance?new=1');
  const form = openDialog(page);
  const submit = form.getByRole('button', { name: 'submit for approval' });
  await submit.click();
  const alert = form.getByRole('alert');
  await expect(alert).toBeVisible();
  await expect(alert).not.toBeEmpty();
  await expect(submit).toBeEnabled();
});
