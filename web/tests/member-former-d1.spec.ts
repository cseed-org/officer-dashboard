import { expect, test, type Page } from '@playwright/test';
import { answer, devLoginOwner, overflow, settle } from './helpers';
import type { fakeD1 } from './fake-d1';

/**
 * The former officer mark on a member, and their line under Former officers, against the real
 * server. Only Cloudflare D1 is a stand-in. Runs with compose.e2e-d1.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
test.beforeAll(async () => {
  if (port) d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterAll(() => d1?.close());

/** Syncs the members. The stand-in has no analytics, so the answer is 502 although D1 was read. */
const sync = (page: Page) => page.evaluate(() => fetch('/api/cloudflare/sync', { method: 'POST' }).then(() => {}));
const drawer = (page: Page) => page.locator('#member-detail');

test('a member is marked as a former officer, listed, and unmarked', async ({ page }, info) => {
  const stamp = `${info.project.name}${Date.now().toString(36)}`;
  const id = `e2e-f-${stamp}`;
  d1.add(id, 'Fern', `Alder${stamp}`, `fern-${stamp}@uw.example`);
  await devLoginOwner(page);
  await sync(page);
  await page.goto(`/members?person=${id}`);
  await settle(page);
  await drawer(page).getByRole('tab', { name: 'Manage' }).click();
  // What is typed above stays while the mark changes.
  await drawer(page).getByLabel('Major', { exact: true }).fill('Botany');
  // Changed on the site since the sync: it comes in with the mark, and isn't taken for something typed.
  d1.save(id, { grad_year: '2031' });
  const mark = drawer(page).locator('[data-former-mark]');

  // Cloudflare refuses: nothing changes, and the question says why.
  d1.state.refuse = 'UPDATE People';
  await mark.getByRole('button', { name: 'Mark as former officer' }).click();
  await page.locator('[data-confirm-go]').click();
  await expect(page.getByText('Cloudflare D1 refused, so nothing was changed. Cloudflare said: D1 is read-only')).toBeVisible();
  await expect(mark).toHaveAttribute('data-former-mark', 'off');
  d1.state.refuse = '';
  const said = await answer(page);
  expect(said).toContain('They get no account and no access.');
  expect(said).toContain('Every officer sees it in Members.');
  await expect(mark.getByRole('status')).toHaveText('Marked as a former officer.');
  await expect(mark).toHaveAttribute('data-former-mark', 'on');
  await expect(drawer(page).getByText('Former officer', { exact: true }).first()).toBeVisible();
  await expect(drawer(page).getByLabel('Major', { exact: true })).toHaveValue('Botany');
  await expect(drawer(page).getByLabel('Graduation year', { exact: true })).toHaveValue('2031');
  await drawer(page).locator('.members-audit [contenteditable="true"]').fill('They asked');
  await drawer(page).getByRole('button', { name: 'Review changes' }).click();
  const review = page.locator('dialog[open]').filter({ hasText: 'Confirm D1 update' }).last();
  await expect(review.locator('tbody tr')).toHaveCount(1);
  await expect(review.locator('tbody')).toContainText('Botany');
  await review.getByRole('button', { name: 'Back to edit' }).click();
  expect(await overflow(page)).toEqual([]);

  // Their line says why it is there, and opens the member.
  page.once('dialog', (d) => void d.accept());
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-officer-search]').fill(stamp);
  const line = page.locator(`[data-section="ex-officers"] [data-person-row="${id}"]`);
  await expect(line).toContainText('Marked as former officer');
  expect(await overflow(page)).toEqual([]);
  await line.getByRole('button', { name: /^Fern/ }).click();
  await expect(page).toHaveURL(new RegExp(`/members\\?person=${id}`));
  await drawer(page).getByRole('tab', { name: 'Manage' }).click();
  await mark.getByRole('button', { name: 'Remove the mark' }).click();
  expect(await answer(page)).toContain('This doesn’t bring back an officer account or any access.');
  await expect(mark).toHaveAttribute('data-former-mark', 'off');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-officer-search]').fill(stamp);
  await expect(page.locator('[data-section="ex-officers"]')).toContainText('No former officers match.');
});
