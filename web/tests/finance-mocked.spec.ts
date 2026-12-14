import { expect, test, type Page, type Route } from '@playwright/test';

/** Finance and purchase screens over made-up responses: needs the dev server, but no API. */
const json = (route: Route, value: unknown) => route.fulfill({ json: value });
const fyOf = (route: Route) => Number(new URL(route.request().url()).searchParams.get('fiscalYear'));
const at = '2026-10-20T18:00:00.000Z';
const officer = { id: 'user-officer', name: 'Ava Officer', avatarUrl: null };
const me = { ...officer, id: 'user-approver', name: 'Priya Approver', isOwner: false, discordId: '1', role: 'director', title: null, permissions: ['approve_purchases'] };
const account = { id: 'acct-1', code: '5100', name: 'Program supplies', type: 'expense', form990Line: null };
const fund = { id: 'fund-1', code: 'GEN', name: 'General operating', kind: 'general', restriction: 'without_donor' };
const lookups = { expenseAccounts: [account], funds: [fund], events: [], subteams: [], hosts: [], currentFiscalYear: 2027, lumaPlan: 'none' };
const request = {
  id: 'req-1', number: '2027-0001', title: 'Lanyards', vendor: 'Acme', type: 'club_purchase', status: 'submitted', totalCents: 10_000, requester: officer, expenseAccount: account, fund,
  eventId: null, neededBy: null, submittedAt: at, updatedAt: at, itemUrl: null, quantity: 1, unitCostCents: 10_000, taxShipCents: 0, actualTotalCents: null, functionalClass: 'program',
  justification: 'For the event.', event: null, decidedAt: null, createdAt: at, approvals: [], attachments: [], journalEntryIds: [], allowedTransitions: [] as string[], canEdit: false, maxSettlementCents: null, settlementHold: null,
};
const attachment = { id: 'att-1', kind: 'quote', filename: 'file.pdf', mimeType: 'application/pdf', sizeBytes: 5, storage: 'local', url: '/api/attachments/att-1', uploadedBy: officer, createdAt: at };
const file = { name: 'file.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-') };
const period = (month: string, fiscalYear: number, name: string, lastDay: string) => ({ id: `period-${month}`, fiscalYear, name, startDate: `${month}-01`, endDate: `${month}-${lastDay}`, status: 'open' });
const october = period('2026-10', 2027, 'October 2026', '31');

const call = (page: Page, name: string, ...args: unknown[]) =>
  page.evaluate(async ({ name, args }) => { const path = '/tests/web-bugs.fixture.tsx'; (await import(/* @vite-ignore */ path))[name](...args); }, { name, args });
async function mount(page: Page, kind: string, props: Record<string, unknown> = {}, query = '') {
  await page.goto(`/__finance${query}`);
  await call(page, 'mount', kind, props);
}

test.beforeEach(async ({ page }) => {
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => json(r, {}));
  await page.route('**/api/lookups', (r) => json(r, lookups));
  await page.route('**/api/finance/periods', (r) => json(r, { periods: [october] }));
  await page.route('**/api/finance/budgets?*', (r) => json(r, { fiscalYear: fyOf(r), version: 'v1', lines: [] }));
  await page.route('**/api/finance/summary?*', (r) => json(r, { fiscalYear: fyOf(r), asOf: '2026-10-20', totals: { budgetCents: 0, spentCents: 0, committedCents: 0, remainingCents: 0 }, byCategory: [], allFunds: [], funds: [] }));
  await page.route('**/__finance*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><body><div id="fixture"></div></body></html>' }));
  page.on('dialog', (d) => void d.accept());
});

test('05-finance-004: a month ends by the Pacific date, not the viewer’s', async ({ page }) => {
  await page.clock.setFixedTime('2026-11-01T06:30:00Z'); // Oct 31, 11:30 PM Pacific; Nov 1 in Tokyo
  await page.goto('/__finance?tab=periods');
  await call(page, 'applyTimezone', { effectiveTimezone: 'Asia/Tokyo', sidebarWidth: 240 });
  await call(page, 'mount', 'Finance', { me });
  await expect(page.getByRole('row', { name: /October 2026/ })).toContainText('In progress');
  await expect(page.locator('[data-period-action]')).toHaveCount(0);
});

test('05-finance-010: next year can be picked, and an address past the API’s range is ignored', async ({ page }) => {
  const asked = new Set<number>();
  await page.route('**/api/finance/summary?*', (r) => { asked.add(fyOf(r)); return r.fallback(); });
  await mount(page, 'Finance', { me }, '?tab=budgets&fy=2101');
  await expect(page.locator('#fin-fy option')).toHaveText([/^FY2028/, /^FY2027/, /^FY2026/]);
  await expect.poll(() => [...asked]).toEqual([2027]);
  await page.locator('#fin-fy').selectOption('2028');
  await expect.poll(() => [...asked]).toEqual([2027, 2028]);
});

test('05-finance-006: a request promises no message', async ({ page }) => {
  await page.route('**/api/requests/req-1', (r) => json(r, { request }));
  await mount(page, 'Request', { id: 'req-1', meId: officer.id });
  await expect(page.getByText('Waiting for approval.', { exact: true })).toBeVisible();

  for (const [decision, button, said] of [['approve', /^Approve \$/, 'Approved.'], ['deny', 'Deny', 'Denied.']] as const) {
    await page.route('**/api/requests/req-1', (r) => json(r, { request: { ...request, allowedTransitions: ['approved', 'denied'] } }));
    await page.route(`**/api/requests/req-1/${decision}`, (r) => json(r, { request: { ...request, status: decision === 'deny' ? 'denied' : 'approved' } }));
    await mount(page, 'Request', { id: 'req-1', meId: me.id, canApprove: true });
    await page.getByLabel(/^Comment/).fill('Looks fine.');
    await page.getByRole('button', { name: button }).click();
    await expect(page.locator('[data-status-region]')).toHaveText(said);
  }
});
