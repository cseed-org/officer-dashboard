import { expect, test, type Page, type Route } from '@playwright/test';
import { openDialog, openFold } from './helpers';
import { shotsDir } from './shots';

/** Files in the purchase and design request forms, and who a purchase waits for, over made-up API answers: no sign-in, nothing is saved. */
const at = '2026-10-20T18:00:00.000Z';
const ada = { id: 'user-ada', name: 'Ada Lane', avatarUrl: null };
const account = { id: 'acct-1', code: '5100', name: 'Program supplies', type: 'expense', form990Line: null };
const fund = { id: 'fund-1', code: 'GEN', name: 'General operating', kind: 'general', restriction: 'without_donor' };
const purchase = {
  id: 'req-1', number: '2027-0001', title: 'Lanyards', vendor: 'Acme', type: 'reimbursement', status: 'submitted', totalCents: 10_000, requester: ada, expenseAccount: account, fund,
  eventId: null, neededBy: null, submittedAt: at, updatedAt: at, itemUrl: null, quantity: 1, unitCostCents: 10_000, taxShipCents: 0, actualTotalCents: null, functionalClass: 'program',
  justification: 'For the event.', event: null, decidedAt: null, createdAt: at, approvals: [], attachments: [], journalEntryIds: [], allowedTransitions: [], canEdit: false, maxSettlementCents: null, otherApproverNeeded: false, settlementHold: null,
};
const attachment = { id: 'att-1', kind: 'receipt', filename: 'a.png', mimeType: 'image/png', sizeBytes: 1, storage: 'local', url: '/api/attachments/att-1', uploadedBy: ada, createdAt: at };
const design = {
  id: 'dr-1', title: 'Lanyards', type: 'poster', formats: '', dueDate: null, urgency: 'normal', stage: 'new', event: null, program: null, requester: ada, assignee: null, commentCount: 0, fileCount: 0,
  createdAt: at, updatedAt: at, brief: 'For the event.', references: '', approvedBy: null, approvedAt: null, comments: [], files: [],
  permissions: { canEdit: true, canDelete: true, canAssign: false, canAssignSelf: false, moveTo: [], canApprove: false, canRequestChanges: false, uploadKinds: ['reference'] },
};
const usual: Record<string, unknown> = {
  '/api/me': { user: { ...ada, isOwner: false, discordId: '1', role: 'officer', title: null }, permissions: [], onboarding: null, orgSetupRequired: false, dobbyUrl: null },
  '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: 'America/Los_Angeles', dashboardTutorialSeen: true, widgetLayout: [] },
  '/api/club/settings': { clubTimezone: 'America/Los_Angeles', location: 'Hall', orgName: 'Club' },
  '/api/subteams': { subteams: [] },
  '/api/finance/summary': { fiscalYear: 2027, asOf: '2026-10-20', totals: { budgetCents: 0, spentCents: 0, committedCents: 0, remainingCents: 0 }, byCategory: [], allFunds: [], funds: [] },
  '/api/lookups': { expenseAccounts: [account], funds: [fund], events: [], subteams: [], hosts: [], currentFiscalYear: 2027, lumaPlan: 'none' },
  '/api/requests': { items: [], nextCursor: null, counts: {} },
  '/api/requests/req-1': { request: purchase },
  '/api/requests/req-1/attachments': { attachment },
  '/api/design-requests': { items: [], designers: [], deliveredNextCursor: null, deliveredTotal: 0, viewer: { isDesigner: false, canAssign: false }, upcomingEvents: [] },
  '/api/design-requests/dr-1': { request: design, designers: [] },
  '/api/design-requests/dr-1/files': { request: design, designers: [] },
};

const png = (name: string, size = 1) => ({ name, mimeType: 'image/png', buffer: Buffer.alloc(size) });
const picked = (page: Page) => openDialog(page).getByRole('list', { name: 'Files to upload' }).getByRole('listitem');
const fail = (route: Route, status: number) => route.fulfill({ status, json: { error: { code: 'internal', message: 'Operation failed' } } });

const FORMS = [
  { name: 'purchase', path: '/finance?new=1', files: '#rq-files', title: '#rq-title', send: 'Submit for approval', tooMany: 'Up to 10 files per request.', create: '/api/requests', upload: '/api/requests/req-1/attachments', saved: /[?&]id=req-1/, sent: 'Submitted. Your request is awaiting review.', someFailed: "1 file didn't upload. Add it again below." },
  { name: 'design', path: '/design?new=1', files: '#dr-files', title: '#dr-title', send: 'Send request', tooMany: 'Up to 10 files at a time.', create: '/api/design-requests', upload: '/api/design-requests/dr-1/files', saved: /[?&]id=dr-1/, sent: 'Sent. The design team can see it now.', someFailed: "Saved, but 1 file didn't upload. Add it below." },
];

for (const f of FORMS) {
  test.describe(`the ${f.name} request form`, () => {
    /** What each upload answers, in turn; past the end they succeed. */
    let answers: ((route: Route) => Promise<void>)[];
    let sent: string[];

    test.beforeEach(async ({ page }) => {
      answers = [];
      sent = [];
      await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
        const path = new URL(route.request().url()).pathname;
        if (route.request().method() === 'POST' && path === f.create) return route.fulfill({ json: usual[`${f.create}/${f.name === 'design' ? 'dr-1' : 'req-1'}`] });
        if (path === f.upload) {
          sent.push(/filename="([^"]+)"/.exec(route.request().postDataBuffer()!.toString('latin1'))![1]!);
          const answer = answers.shift();
          if (answer) return answer(route);
        }
        return route.fulfill({ json: usual[path] ?? { items: [], nextCursor: null } });
      });
      await page.goto(f.path);
      await openDialog(page).locator(f.title).fill('Lanyards');
      if (f.name === 'design') {
        await page.locator('#dr-brief').fill('For the event.');
        await openFold(openDialog(page), /^References and files/);
      } else {
        await page.locator('#rq-vendor').fill('Acme');
        await page.locator('#rq-unit').fill('100');
        await page.locator('#rq-account').selectOption(account.id);
        await page.locator('#rq-why').fill('For the event.');
      }
    });
    const send = (page: Page) => openDialog(page).getByRole('button', { name: f.send }).click();

    test('names each file it refuses, and keeps the others', async ({ page }) => {
      const input = page.locator(f.files);
      const error = page.locator(`${f.files}-error`);
      await input.setInputFiles([png('a.png'), { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('a') }, png('big.png', 10 * 1024 * 1024 + 1)]);
      await expect(error).toHaveText('notes.txt: use PDF, PNG, JPEG, WebP or HEIC. big.png is 10.0 MB; the limit is 10.0 MB.');
      await expect(picked(page)).toHaveCount(1);
      await expect(picked(page)).toContainText('a.png');

      // The same file again is not added twice, and a pick without a mistake clears the message.
      await input.setInputFiles([png('a.png'), ...Array.from({ length: 9 }, (_, i) => png(`${i}.png`))]);
      await expect(error).toHaveCount(0);
      await expect(picked(page)).toHaveCount(10);
      await input.setInputFiles(png('eleventh.png'));
      await expect(error).toHaveText(f.tooMany);
      await expect(picked(page)).toHaveCount(10);
      await page.getByRole('button', { name: 'Remove a.png' }).click();
      await expect(picked(page)).toHaveCount(9);
      await expect(page.getByRole('button', { name: 'Remove a.png' })).toHaveCount(0);
    });

    test('one failed upload does not stop the next, and is said', async ({ page }) => {
      answers = [(r) => fail(r, 500)];
      await page.locator(f.files).setInputFiles([png('a.png'), png('b.png')]);
      await send(page);
      await expect(page).toHaveURL(f.saved);
      await expect(openDialog(page)).toContainText(f.someFailed);
      expect(sent).toEqual(['a.png', 'b.png']);
    });

    test('without file storage it stops at the first file, and says so', async ({ page }) => {
      answers = [(r) => fail(r, 503)];
      await page.locator(f.files).setInputFiles([png('a.png'), png('b.png')]);
      await send(page);
      await expect(page).toHaveURL(f.saved);
      await expect(openDialog(page)).toContainText("File storage (Google Drive) isn't connected.");
      expect(sent).toEqual(['a.png']);
    });

    test('a refused save keeps the text and the files, and the next one sends them', async ({ page }) => {
      await page.route(`**${f.create}`, (r) => (r.request().method() === 'POST' ? fail(r, 500) : r.fallback()), { times: 1 });
      await page.locator(f.files).setInputFiles([png('a.png'), png('b.png')]);
      await send(page);
      await expect(openDialog(page)).toContainText('Operation failed');
      await expect(page.locator(f.title)).toHaveValue('Lanyards');
      await expect(picked(page)).toHaveCount(2);
      expect(sent).toEqual([]);
      await send(page);
      await expect(openDialog(page)).toContainText(f.sent);
      expect(sent).toEqual(['a.png', 'b.png']);
    });

    test('it stays open while files upload, and once gone it opens nothing', async ({ page }) => {
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      answers = [async (r) => { await held; await r.fulfill({ json: usual[f.upload] }); }];
      await page.locator(f.files).setInputFiles([png('a.png'), png('b.png')]);
      await send(page);
      await expect(openDialog(page).getByRole('button', { name: 'Uploading 1 of 2…' })).toBeDisabled();
      await page.keyboard.press('Escape');
      await page.keyboard.press('Escape');
      await expect(page.locator(f.title)).toBeVisible();
      // What the page does when a late answer doesn't fit the contract (Gate.tsx).
      await page.evaluate(() => window.dispatchEvent(new CustomEvent('cseed-contract-error', { detail: new Error('Made up for this test') })));
      await expect(page.locator(f.title)).toHaveCount(0);
      release();
      await expect.poll(() => sent).toEqual(['a.png', 'b.png']);
      await page.waitForTimeout(300); // long enough for the form to have handled the answer
      await expect(page).toHaveURL(/new=1/);
    });
  });
}

test('a request filed by the approver’s own service token says another approver is needed', async ({ page }) => {
  const shots = shotsDir('other-approver');
  const approver = { ...ada, id: 'user-priya', name: 'Priya Shah', isOwner: false, discordId: '2', role: 'director', title: null };
  let request: object = {};
  let isOwner = false;
  await page.route(/^https?:\/\/[^/]+\/api\//, (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/api/me') return route.fulfill({ json: { ...(usual[path] as object), user: { ...approver, isOwner }, permissions: ['approve_purchases'] } });
    if (path === '/api/requests/req-1') return route.fulfill({ json: { request } });
    // An owner's shell asks for these two; without an answer it shows no badge.
    if (path === '/api/setup/status' || path === '/api/admin/access-sync') return fail(route, 404);
    return route.fulfill({ json: usual[path] ?? { items: [], nextCursor: null } });
  });
  const notice = page.locator('.notice', { hasText: 'A service token you created filed this request' });
  for (const [status, allowedTransitions, owner, says] of [
    ['submitted', ['denied', 'cancelled'], false, 'must approve it. You can still deny or cancel it. If nobody else can, give another officer'],
    ['approved', [], false, 'must settle or close it. If nobody else can, give another officer'],
    ['approved', [], true, 'must settle or close it. An amount over the approved estimate needs another owner. If nobody else can, give another officer'],
  ] as const) {
    isOwner = owner;
    request = { ...purchase, status, allowedTransitions, otherApproverNeeded: true };
    await page.goto('/finance?id=req-1');
    await expect(notice).toContainText(says);
    await expect(notice.getByRole('link', { name: 'Teams' })).toHaveAttribute('href', '/settings#teams');
    await expect(page.getByRole('button', { name: /^(Approve|Settle|Close request)/ })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Deny', exact: true })).toHaveCount(status === 'submitted' ? 1 : 0);
    await page.waitForLoadState('networkidle');
    await expect(notice).toBeVisible(); // still there once everything has answered
    for (const theme of shots && (owner || status === 'submitted') ? ['light', 'dark'] : []) {
      await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
      await page.screenshot({ path: `${shots}/${owner ? 'owner' : 'approver'}-${page.viewportSize()!.width}-${theme}.png`, animations: 'disabled' });
    }
  }
  isOwner = false;
  request = { ...purchase, allowedTransitions: ['approved', 'denied'] };
  await page.goto('/finance?id=req-1');
  await expect(page.getByRole('button', { name: /^Approve \$/ })).toBeVisible();
  await expect(notice).toHaveCount(0);
});
