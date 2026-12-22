import { expect, type Page } from '@playwright/test';

/** YYYY-MM-DD `days` after today in Los Angeles (the tests' time zone). */
export const laDate = (days: number) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Los_Angeles' }).format(new Date(Date.now() + days * 86_400_000));

/** A $12.34 draft of the signed-in officer, in the first budget category and fund. */
export async function draftRequest(page: Page, data: Record<string, unknown> = {}) {
  const lookups = await (await page.request.get('/api/lookups')).json();
  const res = await page.request.post('/api/requests', {
    data: { type: 'club_purchase', title: `e2e ${Date.now()}`, vendor: 'E2E vendor', quantity: 1, unitCostCents: 1234, taxShipCents: 0, expenseAccountId: lookups.expenseAccounts[0].id, fundId: lookups.funds[0].id, justification: 'E2E', ...data },
  });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request as { id: string; number: string; title: string };
}
export const removeRequest = (page: Page, id: string) => page.request.delete(`/api/requests/${id}`).catch(() => {});
