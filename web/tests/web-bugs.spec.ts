import { expect, test, type Page, type Route } from '@playwright/test';
import { answer, openFilters, question } from './helpers';

// Components run in a real browser, with actual seeded response shapes. Only the
// requests relevant to a regression are held, failed, or changed by each test.
let data: Record<string, any>;
let me: any, lookups: any, b: any, request: any, design: any, event: any;
const base = process.env.WEB_ORIGIN ?? `http://localhost:${process.env.WEB_PORT ?? 4340}`;
const error = { error: { code: 'internal', message: 'Temporary failure' } };
const json = (route: Route, value: unknown, status = 200) => route.fulfill({ status, json: value });
const clone = <T,>(v: T): T => structuredClone(v);
const holds: (() => void)[] = [];
test.afterEach(() => { holds.splice(0).forEach((resolve) => resolve()); });
const gate = () => { let resolve!: () => void; const promise = new Promise<void>((r) => resolve = r); holds.push(resolve); return { promise, resolve }; };

test.beforeAll(async ({ playwright }) => {
  const api = await playwright.request.newContext({ baseURL: base });
  await api.post('/auth/dev', { form: { as: 'coordinator', key: process.env.E2E_DEV_AUTH_KEY ?? 'local-docker-development-only' }, maxRedirects: 0 });
  data = {};
  for (const path of ['/api/me', '/api/me/prefs', '/api/club/settings', '/api/lookups', '/api/subteams', '/api/officers', '/api/invites', '/api/contacts', '/api/me/profile', '/api/me/calendar', '/api/buildspace-launchpad', '/api/design-requests', '/api/events?when=all&limit=200', '/api/requests?scope=all&limit=200', '/api/finance/budgets?fiscalYear=2027', '/api/finance/summary?fiscalYear=2027', '/api/admin/users', '/api/overview']) {
    const r = await api.get(path); expect(r.ok(), path).toBeTruthy(); data[path.split('?')[0]!] = await r.json();
  }
  me = { ...data['/api/me'].user, permissions: data['/api/me'].permissions }; lookups = data['/api/lookups']; b = data['/api/buildspace-launchpad'];
  const items = data['/api/requests'].items;
  const selected = items.find((r: any) => r.type === 'reimbursement' && r.status === 'submitted') ?? items[0];
  request = (await (await api.get(`/api/requests/${selected.id}`)).json()).request;
  design = await (await api.get(`/api/design-requests/${data['/api/design-requests'].items[0].id}`)).json();
  event = await (await api.get(`/api/events/${data['/api/events'].items[0].id}`)).json();
  data['/api/requests/' + request.id] = { request }; data['/api/design-requests/' + design.request.id] = design;
  data['/api/events/a'] = event; data['/api/events/b'] = { ...event, event: { ...event.event, id: 'b', name: 'Resource B' } };
  for (const role of ['builder', 'mentor']) {
    await api.post('/auth/dev', { form: { as: role, key: process.env.E2E_DEV_AUTH_KEY ?? 'local-docker-development-only' }, maxRedirects: 0 });
    for (const path of ['/api/portal/me', `/api/portal/${role}`]) data[path + (path.endsWith('/me') ? ':' + role : '')] = await (await api.get(path)).json();
  }
  await api.dispose();
});

/** Tests whose answer depends on the window size or on touch carry @size and run in every project. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop' && !info.tags.includes('@size'), 'one viewport is enough'));

test.beforeEach(async ({ page }) => {
  await page.route(/^https?:\/\/[^/]+\/api\//, (route) => {
    const path = new URL(route.request().url()).pathname;
    const value = data[path];
    return value ? json(route, clone(value)) : json(route, { items: [], nextCursor: null, emails: [], ok: true });
  });
  await page.route('**/__regression*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><body><style>#fixture > .wc { width:640px; height:360px }</style><div id="fixture"></div></body></html>' }));
  page.on('dialog', (d) => void d.accept()); // the browser's own question on leaving
});

async function mount(page: Page, kind: string, props: Record<string, unknown> = {}, query = '') {
  await page.goto('/__regression' + query);
  await rerender(page, kind, props);
}
async function rerender(page: Page, kind: string, props: Record<string, unknown> = {}) {
  await page.evaluate(async ({ kind, props }) => {
    const path = '/tests/web-bugs.fixture.tsx'; const m = await import(/* @vite-ignore */ path);
    m.mount(kind, props);
  }, { kind, props });
}
async function moduleCall(page: Page, name: string, arg?: unknown) {
  return page.evaluate(async ({ name, arg }) => { const path = '/tests/web-bugs.fixture.tsx'; const m = await import(/* @vite-ignore */ path); return m[name](arg); }, { name, arg });
}
const widget = (id: string, size = '2x2') => ({ id, size, me, overview: { status: 'ready', data: { fiscalYear: 2027, kpis: { pendingRequests: 0, pendingRequestsCents: 0 } } }, cloudflare: { status: 'loading' } });

test('M-002: resource-key switches hide prior ready actions while same-key reloads retain data', async ({ page }) => {
  const hold = gate(); await page.route('**/api/events/b', async (r) => { await hold.promise; await json(r, data['/api/events/b']); });
  await mount(page, 'Hook'); await expect(page.locator('[data-hook]')).toHaveText(event.event.name);
  await page.getByText('Switch', { exact: true }).click(); await expect(page.locator('[data-hook]')).toHaveText('loading');
  hold.resolve(); await expect(page.locator('[data-hook]')).toHaveText('Resource B');
  const holdReload = gate(); await page.route('**/api/events/b', async (r) => { await holdReload.promise; await json(r, data['/api/events/b']); });
  await page.getByText('Reload', { exact: true }).click(); await expect(page.locator('[data-hook]')).toHaveText('Resource B'); holdReload.resolve();
});
test('M-041: Events makes one unfiltered read and never renders an idle placeholder during search', async ({ page }) => {
  let reads = 0; const hold = gate();
  await page.route('**/api/events?*', async (r) => { reads++; if (new URL(r.request().url()).searchParams.get('q')) await hold.promise; await json(r, { items: [data['/api/events'].items[0]], nextCursor: null }); });
  await mount(page, 'Events'); await expect(page.locator('#period')).toContainText('1 event'); expect(reads).toBe(1);
  await page.getByLabel('Search events', { exact: true }).fill('unmatched'); await expect(page.locator('#period')).toHaveText('Loading events…');
  await expect(page.locator('#period')).not.toContainText('matching'); hold.resolve();
});
test('M-014: Events summary follows a second page for attendance and current-month counters', async ({ page }) => {
  const first = Array.from({ length: 200 }, (_, i) => ({ ...data['/api/events'].items[0], id: `future-${i}`, startsAt: '2030-01-01T10:00:00Z', status: 'published', metrics: { ...data['/api/events'].items[0].metrics, checkedIn: 1 } }));
  const last = { ...first[0], id: 'last', startsAt: '2026-12-15T18:00:00Z', metrics: { ...first[0].metrics, checkedIn: 7 } };
  await page.route('**/api/events?*', (r) => json(r, new URL(r.request().url()).searchParams.has('cursor') ? { items: [last], nextCursor: null } : { items: first, nextCursor: 'second' }));
  await page.clock.setFixedTime(new Date(last.startsAt));
  await mount(page, 'Events'); const summary = page.getByRole('region', { name: 'Events summary' });
  await expect(summary).toContainText('207'); await expect(summary).toContainText('This month');
  await expect(summary.locator('[data-stat="this-month"] .stat-tile-value')).toHaveText('1');
});
test('M-011: My profile recovers after a failed load, close and reopen', async ({ page }) => {
  let n = 0; await page.route('**/api/me/profile', (r) => ++n === 1 ? json(r, error, 503) : json(r, data['/api/me/profile']));
  await mount(page, 'Officers', { me }); await page.locator(`[data-officer="${me.id}"] .person-name`).click(); await page.getByRole('button', { name: 'Edit my profile', exact: true }).click();
  const drawer = page.locator('#own-profile'); await expect(drawer).toContainText('Temporary failure');
  await drawer.getByRole('button', { name: 'Close', exact: true }).click(); await page.getByRole('button', { name: 'Edit my profile', exact: true }).click();
  await expect(drawer.locator('#pf-phone')).toBeVisible(); await expect(drawer).not.toContainText('Temporary failure');
});
test('M-016: invite and support failures show retry, never false empty data or Discord configuration', async ({ page }) => {
  const hold = gate(); let fail = true;
  await page.route('**/api/invites', async (r) => { await hold.promise; await json(r, fail ? error : data['/api/invites'], fail ? 500 : 200); });
  await mount(page, 'Officers', { me, section: 'invites' }); await expect(page.getByText('Loading invites', { exact: false })).toBeVisible(); hold.resolve();
  await expect(page.getByText('Temporary failure')).toBeVisible(); await expect(page.getByText('No invites yet')).toHaveCount(0);
  await page.locator('[data-open-invite]').click(); await expect(page.locator('[data-invite-dm]')).toBeDisabled(); await expect(page.getByText('Couldn’t check the Discord bot. Reload to check again.')).toBeVisible();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click(); fail = false; await page.getByRole('button', { name: /try again/i }).click(); await expect(page.locator('[data-invites]')).toBeVisible();
  await page.route('**/api/contacts?*', (r) => json(r, error, 500)); await mount(page, 'Officers', { me }); await expect(page.getByText('Temporary failure')).toBeVisible();
});
test('M-017: request pagination appends 101 rows and labels partial money as shown', async ({ page }) => {
  const sample = data['/api/requests'].items[0]; const rows = Array.from({ length: 101 }, (_, i) => ({ ...sample, id: `r-${i}`, number: `2027-${i}`, title: `Purchase ${i}` }));
  await page.route('**/api/requests?*', (r) => json(r, { items: new URL(r.request().url()).searchParams.has('cursor') ? rows.slice(100) : rows.slice(0, 100), nextCursor: new URL(r.request().url()).searchParams.has('cursor') ? null : 'second', counts: { submitted: 101 } }));
  await mount(page, 'Finance', { me }); await expect(page.getByText(/First 100 of 101 requests.*shown/)).toBeVisible();
  await page.getByRole('button', { name: 'Show more', exact: true }).click(); await expect(page.getByText('Purchase 100', { exact: true })).toBeVisible(); await expect(page.getByText(/101 requests.*total/)).toBeVisible();
});

test('R-01: a failed cursor from the previous Finance search cannot show an old error', async ({ page }) => {
  const hold = gate(); let cursorStarted = false;
  const sample = data['/api/requests'].items[0];
  await page.route('**/api/requests?*', async (r) => {
    const query = new URL(r.request().url()).searchParams;
    if (query.has('cursor')) {
      cursorStarted = true; await hold.promise;
      return json(r, { error: { code: 'internal', message: 'Old page failed' } }, 500);
    }
    return json(r, { items: [{ ...sample, title: query.has('q') ? 'New search result' : 'Original result' }], nextCursor: query.has('q') ? null : 'old-page', counts: { submitted: 1 } });
  });
  await mount(page, 'Finance', { me });
  await page.getByRole('button', { name: 'Show more', exact: true }).click();
  await expect.poll(() => cursorStarted).toBe(true);
  await page.getByLabel('Search requests', { exact: true }).fill('New search');
  await expect(page.getByText('New search result', { exact: true })).toBeVisible();
  const failed = page.waitForResponse((r) => new URL(r.url()).searchParams.get('cursor') === 'old-page');
  hold.resolve(); await (await failed).finished();
  // Let the fetch continuation and Preact's render finish before checking absence.
  await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
  await expect(page.getByText('Old page failed', { exact: true })).toHaveCount(0);
  await expect(page.getByText('New search result', { exact: true })).toBeVisible();
});

test('R-01: Finance query changes clear pagination errors and release only their own busy state', async ({ page }) => {
  const oldPage = gate(), newPage = gate(); let oldCalls = 0, newStarted = false;
  const sample = data['/api/requests'].items[0];
  await page.route('**/api/requests?*', async (r) => {
    const query = new URL(r.request().url()).searchParams;
    if (query.get('cursor') === 'old-page') {
      if (++oldCalls === 1) return json(r, { error: { code: 'internal', message: 'First page failed' } }, 500);
      await oldPage.promise;
      return json(r, { items: [{ ...sample, id: 'stale-row', title: 'Stale cursor row' }], nextCursor: null, counts: { submitted: 2 } });
    }
    if (query.get('cursor') === 'new-page') {
      newStarted = true; await newPage.promise;
      return json(r, { items: [{ ...sample, id: 'new-row', title: 'Current cursor row' }], nextCursor: null, counts: { submitted: 2 } });
    }
    return json(r, { items: [{ ...sample, title: query.has('q') ? 'New search result' : 'Original result' }], nextCursor: query.has('q') ? 'new-page' : 'old-page', counts: { submitted: 2 } });
  });
  await mount(page, 'Finance', { me });
  await page.getByRole('button', { name: 'Show more', exact: true }).click();
  await expect(page.getByText('First page failed', { exact: true })).toBeVisible();
  await page.getByLabel('Search requests', { exact: true }).fill('New search');
  await expect(page.getByText('New search result', { exact: true })).toBeVisible();
  await expect(page.getByText('First page failed', { exact: true })).toHaveCount(0);
  // Return to the original query, retry its cursor, then switch while it is held.
  await page.getByLabel('Search requests', { exact: true }).fill('');
  await expect(page.getByText('Original result', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Show more', exact: true }).click();
  await expect.poll(() => oldCalls).toBe(2);
  await page.getByLabel('Search requests', { exact: true }).fill('New search');
  await expect(page.getByText('New search result', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Show more', exact: true }).click();
  await expect.poll(() => newStarted).toBe(true);
  const completed = page.waitForResponse((r) => new URL(r.url()).searchParams.get('cursor') === 'old-page');
  oldPage.resolve(); await (await completed).finished();
  await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
  await expect(page.getByText('Stale cursor row', { exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Loading…', exact: true })).toBeDisabled();
  newPage.resolve(); await expect(page.getByText('Current cursor row', { exact: true })).toBeVisible();
});

test('M-063 M-080 M-114: budget overlap validation, canonical saved drafts and refreshed summary', async ({ page }) => {
  const budget = clone(data['/api/finance/budgets']); budget.lines = budget.lines.slice(0, 1);
  let summaryReads = 0, writes = 0; let saved = false; const versions: string[] = [];
  await page.route('**/api/finance/summary?*', (r) => { summaryReads++; const d = clone(data['/api/finance/summary']); if (saved) d.totals.budgetCents = 60000; return json(r, d); });
  await page.route('**/api/finance/budgets*', (r) => {
    if (r.request().method() === 'PUT') { writes++; saved = true; const body = r.request().postDataJSON(); versions.push(body.version); return json(r, { ...budget, version: `after-save-${writes}`, lines: [{ ...budget.lines[0], amountCents: body.lines[0].amountCents, notes: body.lines[0].notes }] }); }
    return json(r, budget);
  });
  await mount(page, 'Finance', { me }, '?tab=budgets&edit=budget'); await page.getByLabel('Amount, line 1', { exact: true }).fill('600');
  await page.getByRole('button', { name: 'Save budget', exact: true }).click(); await answer(page, false); await expect(page.getByLabel('Amount, line 1', { exact: true })).toHaveValue('600'); expect(writes).toBe(0);
  await page.getByRole('button', { name: 'Save budget', exact: true }).click(); await answer(page); await expect(page.getByRole('button', { name: 'Save budget', exact: true })).toBeDisabled(); await expect(page.getByRole('button', { name: 'Undo changes', exact: true })).toHaveCount(0);
  await expect.poll(() => summaryReads).toBe(2); expect(writes).toBe(1);
  await page.getByRole('button', { name: 'add line', exact: false }).click(); await page.getByLabel('Category, line 2', { exact: true }).selectOption(budget.lines[0].account.id);
  await page.getByLabel('Fund, line 1', { exact: true }).selectOption(''); await page.getByLabel('Fund, line 2', { exact: true }).selectOption(lookups.funds[0].id);
  await page.getByRole('button', { name: 'Save budget', exact: true }).click(); await expect(page.locator('.field-error').first()).toContainText('all-funds'); expect(writes).toBe(1);
  await page.getByRole('button', { name: 'Remove line 2', exact: true }).click(); await page.getByRole('button', { name: 'Save budget', exact: true }).click(); await answer(page);
  await expect.poll(() => versions).toEqual([budget.version, 'after-save-1']);
});
test('M-002: changing fiscal year removes the previous budget editor until new data arrives', async ({ page }) => {
  const last = lookups.currentFiscalYear - 1;
  const hold = gate(); await page.route(`**/api/finance/budgets?fiscalYear=${last}`, async (r) => { await hold.promise; await json(r, { ...data['/api/finance/budgets'], fiscalYear: last }); });
  await mount(page, 'Finance', { me }, '?tab=budgets&edit=budget'); await expect(page.locator('[data-budget-editor]')).toBeVisible();
  await page.locator('#fin-fy').selectOption(String(last)); await expect(page.locator('[data-budget-editor]')).toHaveCount(0); hold.resolve(); await expect(page.locator('[data-budget-editor]')).toBeVisible();
});
test('M-010 M-035 M-119: uploads preserve a newer approval, reject overlapping batches, and settle at most 20 receipts', async ({ page }) => {
  const r = clone(request); r.status = 'submitted'; r.allowedTransitions = ['approved', 'denied']; r.attachments = [];
  const hold = gate(); let uploads = 0; let sent: any;
  await page.route('**/api/requests/' + r.id, (route) => json(route, { request: r }));
  await page.route('**/api/requests/*/attachments', async (route) => { uploads++; await hold.promise; await json(route, { attachment: { id: 'receipt', kind: 'receipt', filename: 'receipt.png', sizeBytes: 1, mimeType: 'image/png', storage: 'local', url: '/api/attachments/receipt', uploadedBy: r.requester, createdAt: new Date().toISOString() } }); });
  await page.route(/\/api\/requests\/[^/]+\/(?:transition|approve)$/, (route) => { sent = route.request().postDataJSON(); return json(route, { request: { ...r, status: 'approved', allowedTransitions: ['reimbursed'], attachments: r.attachments } }); });
  await mount(page, 'Request', { id: r.id, meId: me.id, canApprove: true });
  await page.locator('#att-files').setInputFiles({ name: 'receipt.png', mimeType: 'image/png', buffer: Buffer.from('a') });
  await page.locator('[data-dropzone]').evaluate((el) => { const dt = new DataTransfer(); dt.items.add(new File(['b'], 'second.png', { type: 'image/png' })); el.dispatchEvent(new DragEvent('drop', { bubbles: true, dataTransfer: dt })); });
  await page.getByRole('button', { name: /^Approve \$/ }).click(); await answer(page); await expect(page.locator('[data-request-detail]')).toContainText('Approved.'); hold.resolve();
  await expect(page.getByText('receipt.png', { exact: true })).toBeVisible(); await expect(page.getByRole('button', { name: /^Approve \$/ })).toHaveCount(0); expect(uploads).toBe(1);
  const lots = clone(r); lots.status = 'approved'; lots.allowedTransitions = ['reimbursed']; lots.attachments = Array.from({ length: 21 }, (_, i) => ({ id: 'att-' + i, kind: 'receipt', filename: 'file-' + i, mimeType: 'image/png', sizeBytes: 1, storage: 'local', url: null, uploadedBy: r.requester, createdAt: new Date().toISOString() }));
  await page.route('**/api/requests/' + r.id, (route) => json(route, { request: lots })); await mount(page, 'Request', { id: r.id, meId: me.id, canApprove: true });
  await page.getByRole('button', { name: 'Approve payout', exact: true }).click(); await expect.poll(() => sent.attachmentIds?.length).toBe(20);
});
for (const [own, canApprove, permitted] of [[true, false, true], [false, false, false], [false, true, true]]) test(`M-119: upload permission own=${own} canApprove=${canApprove}`, async ({ page }) => {
  await mount(page, 'Request', { id: request.id, meId: own ? request.requester.id : 'other-officer', canApprove });
  await expect(page.locator('[data-request-detail]')).toBeVisible(); await expect(page.locator('#att-files')).toHaveCount(permitted ? 1 : 0);
});

test('M-057: design drafts are account scoped and legacy drafts are removed', async ({ page }) => {
  await mount(page, 'DesignForm', { userId: 'a' }); await page.locator('#dr-title').fill('A private brief'); await page.locator('#dr-brief').fill('A private references');
  await expect.poll(() => page.evaluate(() => sessionStorage.getItem('cseed-design-draft:a'))).toContain('A private brief');
  await page.evaluate(() => sessionStorage.setItem('cseed-design-draft', JSON.stringify({ title: 'Legacy secret' })));
  await rerender(page, 'DesignForm', { userId: 'b' }); await expect(page.locator('#dr-title')).toHaveValue(''); expect(await page.evaluate(() => sessionStorage.getItem('cseed-design-draft'))).toBeNull();
  await rerender(page, 'DesignForm', { userId: 'a' }); await expect(page.locator('#dr-title')).toHaveValue('A private brief');
});
test('M-061: a committed write succeeds when its contract module cannot load', async ({ page }) => {
  await page.route('**/src/lib/contracts.ts*', (r) => r.abort());
  // client.ts alone has no eager zod consumer: emulate the lazy Contacts route.
  await page.goto('/__regression');
  let writes = 0; await page.route('**/api/contacts', (r) => { writes++; return json(r, { contact: { ...data['/api/contacts'].items[0], id: 'saved' } }); });
  const result = await page.evaluate(async () => { const path = '/src/lib/api/client.ts'; const { api } = await import(/* @vite-ignore */ path); return api('contactCreate', { body: { name: 'Saved once', type: 'speaker' } }).then(() => 'saved', () => 'failed'); });
  expect(result).toBe('saved'); expect(writes).toBe(1);
});
test('M-078: design comment and upload mutations share the stage-action busy state', async ({ page }) => {
  const d = clone(design); d.request.stage = 'in-review'; d.request.permissions.canApprove = true; d.request.permissions.uploadKinds = ['review'];
  const hold = gate(); await page.route('**/api/design-requests/' + d.request.id, (r) => json(r, d));
  await page.route('**/api/design-requests/*/comments', async (r) => { await hold.promise; await json(r, d); });
  await mount(page, 'DesignDetail', { id: d.request.id, me }); await page.getByLabel('Add a comment', { exact: true }).fill('Review note'); await page.getByRole('button', { name: 'Post comment', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Approve this version', exact: true })).toBeDisabled(); await expect(page.locator('#dr-upload-file')).toBeDisabled(); hold.resolve();
  await expect(page.getByRole('button', { name: 'Approve this version', exact: true })).toBeEnabled();
});
test('reassigning delivered work asks for no delivery override', async ({ page }) => {
  const d = clone(design), calls: string[] = []; const [a, z] = [{ id: 'a', name: 'Ada', avatarUrl: null }, { id: 'z', name: 'Zoe', avatarUrl: null }];
  d.designers = [a, z]; Object.assign(d.request, { stage: 'delivered', assignee: a }); Object.assign(d.request.permissions, { canEdit: false, canAssign: true, moveTo: ['in-review'] });
  await page.route('**/api/design-requests/' + d.request.id, (r) => json(r, d));
  await page.route('**/api/design-requests/*/assign', (r) => { calls.push(r.request().postDataJSON().assigneeId); return json(r, { ...d, request: { ...d.request, assignee: z } }); });
  await mount(page, 'DesignDetail', { id: d.request.id, me: { ...me, isOwner: true } });
  await page.getByLabel('Designer', { exact: true }).selectOption('z'); await page.getByRole('button', { name: 'Update request', exact: true }).click();
  await expect(page.getByText('Assigned to Zoe.')).toBeVisible(); expect(calls).toEqual(['z']); await expect(question(page)).toHaveCount(0);
});
test('M-066: Search close and drawer unmount retain scroll locking for the remaining dialog', async ({ page }) => {
  await mount(page, 'Drawers'); await expect(page.locator('#first[open]')).toBeVisible(); await expect(page.locator('#second[open]')).toBeVisible();
  await page.keyboard.press('Control+k'); await expect(page.locator('.palette[open]')).toBeVisible(); await page.keyboard.press('Escape'); await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
  await page.getByRole('button', { name: 'Unmount first', exact: true }).click(); await expect(page.locator('#first')).toHaveCount(0); await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
});
test('M-069: sidebar writes serialize and coalesce to the latest width', async ({ page }) => {
  const hold = gate(); const writes: number[] = []; let stored = 0;
  await page.route('**/api/me/prefs', async (r) => { const w = r.request().postDataJSON().sidebarWidth; writes.push(w); if (writes.length === 1) await hold.promise; stored = w; return json(r, { ...data['/api/me/prefs'], sidebarWidth: w }); });
  await page.clock.install();
  // Pause ahead of the page's own clock: pauseAt rejects a time in its past.
  await mount(page, 'Sidebar'); await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000));
  await page.getByRole('button', { name: '200', exact: true }).click(); await page.clock.runFor(400); await expect.poll(() => writes.length).toBe(1);
  await page.getByRole('button', { name: '280', exact: true }).click(); await page.clock.runFor(400); expect(writes).toEqual([200]); hold.resolve(); await expect.poll(() => stored).toBe(280); expect(writes).toEqual([200, 280]); await expect(page.locator('html')).toHaveAttribute('style', /280px/);
});
test('M-077: My open requests finds older pending work beyond 50 closed purchases and uses all counts', async ({ page }) => {
  const sample = data['/api/requests'].items[0]; let pending = 0;
  await page.route('**/api/requests?*', (r) => { const q = new URL(r.request().url()).searchParams; const status = q.get('status'); if (status) pending++; return json(r, { items: status ? [{ ...sample, status: 'submitted', title: 'Older outstanding request' }] : Array.from({ length: 50 }, (_, i) => ({ ...sample, id: 'closed-' + i, status: 'closed' })), nextCursor: status ? null : 'older', counts: { closed: 50, submitted: 4 } }); });
  await mount(page, 'MyAction', { ...widget('my-action'), me: { ...me, isOwner: false, permissions: [] } }); await expect(page.getByText('Older outstanding request', { exact: true })).toBeVisible(); await expect(page.locator('.wc-aside')).toContainText('4 open'); expect(pending).toBe(1); await expect(page.getByText('No open requests', { exact: true })).toHaveCount(0);
});
test('M-101: New cohort defaults to the selected-zone day in a Pacific evening', async ({ page }) => {
  await page.clock.setFixedTime('2026-11-18T03:30:00Z'); await mount(page, 'CohortBar', { cohorts: b.cohorts, cohortId: b.cohortId, canManage: true }); await page.getByRole('button', { name: 'New cohort', exact: true }).click(); await expect(page.locator('input[name=startsOn]')).toHaveValue('2026-11-17');
});
test('M-118: project and builder create retries keep their client-chosen IDs', async ({ page }) => {
  for (const kind of ['ProjectForm', 'PersonForm']) {
    const ids: string[] = []; await page.route('**/api/buildspace-launchpad/' + (kind === 'ProjectForm' ? 'projects' : 'people') + '/*', (r) => { ids.push(r.request().url()); return json(r, error, 503); });
    await mount(page, kind, { b }); await page.locator('input[name=name]').fill('Retry record'); if (kind === 'PersonForm') await page.locator('select[name=projectId]').selectOption(b.projects[0].id);
    const save = page.getByRole('button', { name: kind === 'ProjectForm' ? 'Save project' : 'Save builder', exact: true }); await save.click(); await expect(page.getByText('Temporary failure')).toBeVisible(); await save.click(); await expect.poll(() => ids.length).toBe(2); expect(ids[0]).toBe(ids[1]);
  }
});
test('M-062: archived cards and direct edit forms have no enabled edit path', async ({ page }) => {
  for (const kind of ['PersonCard', 'ProjectCard']) {
    const p = kind === 'PersonCard' ? b.people[0] : b.projects[0]; await mount(page, kind, { b, p, scope: '', readOnly: true }); await page.getByRole('button', { name: 'Actions for ' + p.name, exact: true }).click(); await expect(page.getByRole('menuitem', { name: /^Edit/ })).toHaveCount(0);
  }
  await mount(page, 'ProjectForm', { b, project: b.projects[0], readOnly: true }); await expect(page.getByRole('button', { name: 'Save project', exact: true })).toBeDisabled();
  await mount(page, 'PersonForm', { b, person: b.people[0], readOnly: true }); await expect(page.getByRole('button', { name: 'Save builder', exact: true })).toBeDisabled();
});
test('M-146: calendar popovers refuse unsafe server hrefs', { tag: '@size' }, async ({ page }) => {
  await mount(page, 'CalendarChip', { item: { id: 'unsafe', source: 'events', type: 'event', title: 'Unsafe link', date: '2026-11-18', startsAt: null, endsAt: null, location: null, href: 'javascript:alert(1)', lumaUrl: 'javascript:alert(1)' }, index: 0 });
  await page.locator('.cal-chip').hover(); await expect(page.locator('.cw-item-popover')).toBeVisible(); await expect(page.locator('a[href^="javascript:"]')).toHaveCount(0);
});
test('M-110 M-146: archived builder portal has no Past due prompt and filters unsafe project links', async ({ page }) => {
  const d = clone(data['/api/portal/builder']); d.readOnly = true; d.thisWeek = 'past-due'; d.project.links = ['javascript:alert(1)', 'https://example.com'];
  await page.route('**/api/portal/builder', (r) => json(r, d)); await mount(page, 'BuilderHome', { me: data['/api/portal/me:builder'] });
  await expect(page.locator('[data-builder-dashboard]')).toBeVisible(); await expect(page.getByText('Past due', { exact: true })).toHaveCount(0); await expect(page.locator('a[href^="javascript:"]')).toHaveCount(0); await expect(page.locator('a[href="https://example.com/"]')).toBeVisible();
});

test('M-037 M-064: calendar caches by viewer and approval permission, refreshes on expired focus, and ignores resize', { tag: '@size' }, async ({ page }) => {
  let reads = 0;
  await page.route('**/api/orgcal/events?*', (r) => json(r, { events: [], timezone: 'America/Los_Angeles' }));
  await page.route('**/api/calendar/feed?*', (r) => json(r, { items: [{ id: 'item', source: 'events', type: 'event', title: `Feed ${++reads}`, date: new Date().toLocaleDateString('en-CA', { timeZone: 'America/Los_Angeles' }), startsAt: null, endsAt: null, href: '/events?id=item', lumaUrl: null, location: null }], sources: [], timezone: 'America/Los_Angeles' }));
  await mount(page, 'Calendar', { ...widget('calendar'), me: { ...me, isOwner: false, permissions: [] } }); await expect(page.locator('.cal-chip')).toContainText('Feed 1');
  await rerender(page, 'Calendar', { ...widget('calendar'), me: { ...me, isOwner: false, permissions: ['approve_purchases'] } }); await expect(page.locator('.cal-chip')).toContainText('Feed 2');
  await page.setViewportSize({ width: 1200, height: 900 }); expect(reads).toBe(2);
  await page.clock.install(); await page.clock.fastForward(61_000); await page.evaluate(() => dispatchEvent(new Event('focus'))); await expect(page.locator('.cal-chip')).toContainText('Feed 3');
  await rerender(page, 'Calendar', { ...widget('calendar'), me: { ...me, isOwner: false, permissions: [] } }); await expect.poll(() => reads).toBe(4);
});

/** How far a turn of the wheel moves the page. */
async function wheel(page: Page) {
  await page.addStyleTag({ content: '#fixture { min-height: 4000px }' });
  await page.evaluate(() => scrollTo(0, 0));
  await page.mouse.move(5, 300); await page.mouse.wheel(0, 100); await page.waitForTimeout(300);
  return page.evaluate(() => scrollY);
}
test('a day’s list that the next feed read empties leaves a page that scrolls', async ({ page }) => {
  const at = Date.parse('2027-03-10T18:00:00Z'); await page.clock.setFixedTime(at);
  const timezone = 'America/Los_Angeles'; let reads = 0;
  const items = Array.from({ length: 20 }, (_, i) => ({ id: `gone-${i}`, source: 'events', type: 'event', title: `Club ${i}`, date: '2027-03-10', startsAt: null, endsAt: null, href: `/events?id=${i}`, lumaUrl: null, location: null }));
  await page.route('**/api/calendar/feed?*', (r) => json(r, { items: ++reads === 1 ? items : [], sources: [], timezone }));
  await page.route('**/api/orgcal/events?*', (r) => json(r, { events: [], timezone }));
  await mount(page, 'Calendar', widget('calendar', '4x2'));
  await page.getByRole('button', { name: /Show all 20 items/ }).click(); await expect(page.locator('.cal-day-list[open]')).toBeVisible();
  expect(await wheel(page)).toBe(0);
  await page.clock.setFixedTime(at + 61_000); await page.evaluate(() => dispatchEvent(new Event('focus')));
  await expect(page.locator('.cal-day-list')).toHaveCount(0); expect(reads).toBe(2);
  expect(await wheel(page)).toBe(100);
});
test('Home calendar opens every busy day item and clears the list immediately on viewer change', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2027-03-10T18:00:00Z'));
  const timezone = 'America/Los_Angeles';
  const items = Array.from({ length: 20 }, (_, i) => ({
    id: String(i), source: 'events', type: 'event', title: 'Club ' + i, date: '2027-03-10',
    startsAt: null, endsAt: null, href: '/events?id=' + i, lumaUrl: null, location: null,
  }));
  const hold = gate();
  let reads = 0;
  await page.route('**/api/calendar/feed?*', async (r) => {
    if (++reads > 1) await hold.promise;
    await json(r, { items: reads === 1 ? items : [], sources: [], timezone });
  });
  await page.route('**/api/orgcal/events?*', (r) => json(r, { events: [], timezone }));
  await mount(page, 'Calendar', widget('calendar', '2x1'));
  for (const size of ['2x1', '2x2', '4x2']) {
    await rerender(page, 'Calendar', widget('calendar', size));
    const button = page.getByRole('button', { name: /Show all 20 items/ });
    await button.click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('link')).toHaveCount(20);
    await expect(dialog.getByRole('link').last()).toHaveAttribute('href', '/events?id=19');
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(button).toBeFocused();
  }
  expect(reads).toBe(1);
  await page.getByRole('button', { name: /Show all 20 items/ }).click();
  await rerender(page, 'Calendar', { ...widget('calendar', '4x2'), me: { ...me, id: 'another' } });
  await expect(page.locator('dialog, .cal-chip')).toHaveCount(0);
  hold.resolve();
  await expect(page.locator('.wc-aside')).toContainText('nothing scheduled');
});

test('M-045: Budget observers attach after full to compact to full and compact initial mount', async ({ page }) => {
  await page.addInitScript(() => {
    const Native = ResizeObserver; (window as any).observed = new WeakSet();
    window.ResizeObserver = class extends Native { observe(el: Element, options?: ResizeObserverOptions) { (window as any).observed.add(el); super.observe(el, options); } };
  });
  await mount(page, 'Budget', widget('budget')); await expect(page.locator('.donut-wrap:not(.donut-wrap--compact)')).toBeVisible();
  await rerender(page, 'Budget', widget('budget', '1x1')); await expect(page.locator('.donut-wrap--compact')).toBeVisible();
  await rerender(page, 'Budget', widget('budget')); await expect(page.locator('.donut-wrap:not(.donut-wrap--compact)')).toBeVisible();
  for (const selector of ['.donut-wrap', '.blegend-col']) expect(await page.locator(selector).evaluate((el) => (window as any).observed.has(el))).toBe(true);
  await mount(page, 'Budget', widget('budget', '1x1')); await rerender(page, 'Budget', widget('budget')); expect(await page.locator('.donut-wrap').evaluate((el) => (window as any).observed.has(el))).toBe(true);
});
test('M-046: recovered same-zone snapshots update clean settings and links while preserving edits', async ({ page }) => {
  const prefs = { ...data['/api/me/prefs'], timezoneMode: 'manual', timezone: 'America/Los_Angeles', effectiveTimezone: 'America/Los_Angeles' };
  let club = { ...data['/api/club/settings'], location: 'Recovered location', websiteUrl: 'https://first.example' };
  await page.route('**/api/me/prefs', (r) => json(r, prefs)); await page.route('**/api/club/settings', (r) => json(r, club));
  await mount(page, 'Settings', { ...widget('links'), me }); await moduleCall(page, 'refreshTimezone');
  await expect(page.locator('#manual-timezone')).toHaveValue(prefs.timezone); await expect(page.locator('#club-location-label')).toHaveValue('Recovered location'); await expect(page.locator('a[href="https://first.example"]')).toBeVisible();
  await page.locator('#club-location-label').fill('My unsaved location'); club = { ...club, location: 'Other tab', websiteUrl: 'https://second.example' }; await moduleCall(page, 'refreshTimezone');
  await expect(page.locator('#club-location-label')).toHaveValue('My unsaved location'); await expect(page.locator('a[href="https://second.example"]')).toBeVisible();
});
test('M-048: failed auto-zone save still applies loaded preferences and is attempted only once', async ({ page }) => {
  let puts = 0; const p = { ...data['/api/me/prefs'], timezoneMode: 'auto', timezone: 'UTC', effectiveTimezone: 'UTC', sidebarWidth: 280 };
  await page.route('**/api/me/prefs', (r) => r.request().method() === 'PUT' ? (puts++, json(r, { error: { code: 'bad_request', message: 'Unsupported browser zone' } }, 400)) : json(r, p));
  await mount(page, 'TimezonePanel', { me }); await moduleCall(page, 'refreshTimezone'); await expect(page.locator('[data-timezone-preview]')).toContainText('UTC'); await expect(page.locator('html')).toHaveAttribute('style', /280px/);
  await moduleCall(page, 'refreshTimezone'); await moduleCall(page, 'refreshTimezone'); expect(puts).toBe(1);
});
test('M-065: a purchase form that is saving cannot be closed, and then shows the request it created', async ({ page }) => {
  for (const close of ['cancel', 'escape']) {
    const hold = gate(); let started = false;
    await page.route('**/api/requests', async (r) => { started = true; await hold.promise; await json(r, { request }); });
    await mount(page, 'Finance', { me }, '?new=1');
    await page.locator('#rq-title').fill('Pending creation'); await page.locator('#rq-vendor').fill('Vendor'); await page.locator('#rq-unit').fill('10'); await page.locator('#rq-account').selectOption(lookups.expenseAccounts[0].id); await page.locator('#rq-why').fill('Club supplies needed for our event.');
    await page.getByRole('button', { name: 'Save as draft', exact: true }).click(); await expect.poll(() => started).toBe(true);
    if (close === 'cancel') await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled(); else { await page.keyboard.press('Escape'); await page.keyboard.press('Escape'); }
    await expect(page.locator('#new-request[open]')).toHaveCount(1); await expect(page).not.toHaveURL(/[?&]id=/);
    hold.resolve(); await expect(page.locator('#new-request[open]')).toHaveCount(0); await expect(page.locator('#request-panel[open]')).toHaveCount(1); await expect(page).toHaveURL(new RegExp(`[?&]id=${request.id}`));
  }
});
test('M-065: a form that is gone never reopens its request when a late save returns', async ({ page }) => {
  for (const kind of ['RequestForm', 'DesignForm']) {
    const hold = gate(); let started = false; let answered = false;
    const create = kind === 'RequestForm' ? '**/api/requests' : '**/api/design-requests';
    await page.route(create, async (r) => { started = true; await hold.promise; await json(r, kind === 'RequestForm' ? { request } : design); answered = true; });
    await mount(page, kind, kind === 'DesignForm' ? { userId: 'a' } : {});
    if (kind === 'RequestForm') {
      await page.locator('#rq-title').fill('Pending creation'); await page.locator('#rq-vendor').fill('Vendor'); await page.locator('#rq-unit').fill('10'); await page.locator('#rq-account').selectOption(lookups.expenseAccounts[0].id); await page.locator('#rq-why').fill('Reason');
      await page.getByRole('button', { name: 'Save as draft', exact: true }).click();
    } else {
      await page.locator('#dr-title').fill('Pending creation'); await page.locator('#dr-brief').fill('Reason');
      await page.getByRole('button', { name: 'Send request', exact: true }).click();
    }
    await expect.poll(() => started).toBe(true);
    await rerender(page, 'Hook'); await expect(page.locator('[data-hook]')).toBeVisible();
    hold.resolve(); await expect.poll(() => answered).toBe(true);
    // Long enough for the form to have handled the answer, had it still been there.
    await page.waitForTimeout(300);
    expect(await page.evaluate(() => [document.body.dataset.created, document.body.dataset.done])).toEqual([undefined, undefined]);
    await page.unroute(create);
  }
});
test('M-067: an invite reissue disables every action for that invite until completion', async ({ page }) => {
  const invite = { id: 'i', name: 'Invitee', discordId: '900000000000000001', subteams: [lookups.subteams[0]], invitedBy: me, method: 'link', status: 'pending', dmSentAt: null, dmError: null, createdAt: new Date().toISOString(), expiresAt: null, acceptedAt: null, onboardedAt: null, userId: null, schoolEmail: 'invitee@school.example', personalEmail: null, usePersonalEmail: false, accessEmail: 'invitee@school.example' };
  const hold = gate(); let writes = 0;
  await page.route('**/api/invites', async (r) => { if (r.request().method() === 'GET') return json(r, { invites: [invite], dmConfigured: true, accessSync: false }); writes++; await hold.promise; return json(r, { invite, token: 'new', link: base + '/login?invite=new', reinvited: true, dm: { status: 'skipped', sentAt: null, message: null } }); });
  await mount(page, 'Officers', { me, section: 'invites' }); const row = page.locator('[data-invite="900000000000000001"]'); await row.getByRole('button', { name: 'Copy link', exact: true }).click();
  await expect(row.getByRole('button', { name: 'Copy link', exact: true })).toBeDisabled(); await row.getByRole('button', { name: /^More for/ }).click(); await expect(page.getByRole('menuitem', { name: 'Resend DM', exact: true })).toBeDisabled(); expect(writes).toBe(1); hold.resolve();
});
test('M-068 M-112: account writes disable other rows and Add officer retries failed teams', async ({ page }) => {
  const hold = gate(); let writes = 0;
  const deactivator = { ...me, isOwner: false, permissions: [...new Set([...(me.permissions ?? []), 'deactivate_accounts'])] };
  await page.route('**/api/admin/users/*', async (r) => { writes++; await hold.promise; return json(r, { user: data['/api/admin/users'].users[0] }); });
  await mount(page, 'Admin', { me: deactivator });
  const rows = page.locator('li[data-officer]').filter({ has: page.locator('[aria-haspopup=menu]') });
  await rows.first().locator('[aria-haspopup=menu]').click();
  await page.getByRole('menuitem', { name: 'Deactivate', exact: true }).click(); await answer(page);
  await expect.poll(() => writes).toBe(1);
  // While it runs no row offers a write; copying an ID isn't one.
  const menus = rows.locator('[aria-haspopup=menu]');
  expect(await menus.count()).toBeGreaterThan(1);
  for (let i = 0; i < await menus.count(); i++) {
    await menus.nth(i).click();
    const offered = page.locator('[role=menuitem]:not([aria-disabled=true])');
    await expect(offered).toHaveText(['Copy Discord ID']);
    // The menu takes the focus just after it shows, and hears Escape from then on.
    await expect(offered).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(offered).toHaveCount(0);
  }
  hold.resolve();
  let fail = true; await page.route('**/api/subteams', (r) => json(r, fail ? error : data['/api/subteams'], fail ? 500 : 200)); await mount(page, 'Admin', { me }); await page.getByRole('button', { name: 'Add officer', exact: true }).click();
  await expect(page.locator('dialog[open]')).toContainText('Temporary failure'); fail = false; await page.getByRole('button', { name: /try again/i }).click(); await expect(page.locator('dialog[open] [data-team-picker]')).toBeVisible();
});
test('M-073: renaming an explicitly selected cohort refreshes its unchanged query', async ({ page }) => {
  const register = clone(b); let reads = 0;
  await page.route('**/api/buildspace-launchpad?*', (r) => { reads++; return json(r, register); });
  await page.route('**/api/buildspace-launchpad/cohorts/*', (r) => { const c = register.cohorts.find((c: any) => c.id === register.cohortId); c.name = 'Renamed current cohort'; return json(r, { cohort: c }); });
  await mount(page, 'Buildspace', { me }, '?cohort=' + b.cohortId); const current = register.cohorts.find((c: any) => c.id === b.cohortId);
  await page.getByRole('button', { name: current.name + ' settings', exact: true }).click(); await page.getByRole('menuitem', { name: 'Rename or change dates', exact: true }).click();
  await page.locator('input[name=name]').fill('Renamed current cohort'); await page.getByRole('button', { name: 'Save cohort', exact: true }).click();
  await expect(page.locator('[data-cohort-select] option:checked')).toHaveText('Renamed current cohort'); expect(reads).toBe(2);
});
test('M-074: failed mentor invite copy keeps its one-time URL visible', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.reject(new Error('denied')) } }));
  const mentor = { ...b.mentors[0], account: null };
  await page.route('**/api/buildspace-launchpad/mentors/*/invite', (r) => json(r, { account: b.accounts[0], link: { accountId: b.accounts[0].id, email: b.accounts[0].email, url: base + '/launchpad/join?token=one-time' }, email: { status: 'skipped' } }));
  await mount(page, 'MentorRoster', { b, mentors: [mentor], canManageLaunchpad: true, readOnly: false }); await page.locator('[data-mentor-invite]').click(); await page.getByRole('radio', { name: 'Just give me the link', exact: true }).check(); await page.getByRole('button', { name: 'Send invite', exact: true }).click();
  await page.getByRole('button', { name: 'Copy link and close', exact: true }).click(); await expect(page.locator('[data-mentor-invite-result]')).toContainText('one-time'); await expect(page.locator('[data-mentor-invite-result]')).toContainText('Couldn’t copy');
});
test('M-102 M-124: palette page matches lead results and shortcuts track live permission changes', async ({ page }) => {
  let permissions: string[] = []; let version = 'initial'; let meReads = 0;
  await page.route('**/api/me', (r) => { meReads++; return r.fulfill({ json: { ...data['/api/me'], permissions }, headers: { 'x-perm-version': version } }); });
  await page.route('**/api/search?*', (r) => json(r, { results: [{ kind: 'request', id: 'unrelated', title: 'Design purchase', subtitle: 'Unrelated record', href: '/finance?id=unrelated' }] }));
  await mount(page, 'Search'); await expect.poll(() => meReads).toBe(1); await page.keyboard.press('Control+k'); await expect(page.locator('[data-href="/settings#accounts"]')).toHaveCount(0);
  for (const [term, path] of [['Design', '/design'], ['Officers', '/officers'], ['Members', '/members']]) { await page.getByRole('combobox').fill(term!); await expect(page.locator('.palette-option').first()).toHaveAttribute('data-href', path!); }
  permissions = ['edit_officers']; version = 'granted'; await page.evaluate(() => dispatchEvent(new Event('cseed-permissions'))); await page.getByRole('combobox').fill('Officer access'); await expect(page.getByRole('option', { name: /Officer access/ })).toHaveAttribute('data-href', '/settings#accounts');
  // Audit log and tokens alone: the entry lands on the first Admin panel they can open, the Audit log.
  permissions = ['audit_log_and_tokens']; version = 'audit'; await page.evaluate(() => dispatchEvent(new Event('cseed-permissions'))); await expect(page.getByRole('option', { name: /Officer access/ })).toHaveAttribute('data-href', '/settings#audit-log');
  permissions = []; version = 'revoked'; await page.evaluate(() => dispatchEvent(new Event('cseed-permissions'))); await expect(page.getByRole('option', { name: /Officer access/ })).toHaveCount(0);
});
test('M-117: mixed-offset events sort by instant in both calendars and Event health', async ({ page }) => {
  const sample = data['/api/events'].items[0]; const later = { ...sample, id: 'later', name: 'Later instant', startsAt: '2026-11-10T09:00:00-08:00', endsAt: '2026-11-10T09:30:00-08:00', status: 'published' }; const earlier = { ...later, id: 'earlier', name: 'Earlier instant', startsAt: '2026-11-10T10:00:00-05:00', endsAt: '2026-11-10T10:30:00-05:00' };
  for (const kind of ['MonthView', 'WeekView']) { await mount(page, kind, { month: '2026-11', monday: '2026-11-09', events: [later, earlier] }); const text = await page.locator(kind === 'MonthView' ? '.cal-month' : '.cal-week').textContent(); expect(text!.indexOf('Earlier instant')).toBeLessThan(text!.indexOf('Later instant')); }
  await page.route('**/api/events?*', (r) => json(r, { items: [earlier, later], nextCursor: null })); await mount(page, 'Events'); await expect(page.locator('#health h2')).toContainText('Later instant');
});
test('M-128: Make co-owner confirmation says the promoted person stays signed in', async ({ page }) => {
  await mount(page, 'Admin', { me: { ...me, isOwner: true } });
  const target = data['/api/admin/users'].users.find((u: { isOwner: boolean; active: boolean; id: string }) => u.active && !u.isOwner && u.id !== me.id);
  await page.getByRole('button', { name: `Actions for ${target.name}`, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Make co-owner', exact: true }).click();
  const text = await answer(page, false); expect(text).toContain('They stay signed in'); expect(text).not.toContain('signs them out');
});

for (const field of ['mode', 'manual', 'clubZone', 'location'] as const) {
  test(`R-02: reverted ${field} follows the last applied same-zone snapshot`, async ({ page }) => {
    let prefs = { ...data['/api/me/prefs'], timezoneMode: 'manual', timezone: 'America/Los_Angeles', effectiveTimezone: 'America/Los_Angeles' };
    let club = { ...data['/api/club/settings'], clubTimezone: 'America/Los_Angeles', location: 'First' };
    await page.route('**/api/me/prefs', (r) => json(r, prefs));
    await page.route('**/api/club/settings', (r) => json(r, club));
    await mount(page, 'TimeSettings');
    await moduleCall(page, 'refreshTimezone');
    const selector = { mode: 'input[name=timezone-mode]:checked', manual: '#manual-timezone', clubZone: '#club-timezone', location: '#club-location-label' }[field];
    const input = page.locator(selector);
    const original = field === 'mode' ? 'manual' : field === 'location' ? 'First' : 'America/Los_Angeles';
    const temporary = field === 'mode' ? 'club' : field === 'location' ? 'Temporary' : 'Asia/Tokyo';
    const next = field === 'mode' ? 'club' : field === 'location' ? 'Second' : 'UTC';
    const edit = async (value: string) => {
      if (field === 'mode') await page.locator(`input[name=timezone-mode][value=${value}]`).check();
      else await input.fill(value);
    };
    const refresh = async (value: string) => {
      if (field === 'mode') prefs = { ...prefs, timezoneMode: value };
      else if (field === 'manual') prefs = { ...prefs, timezone: value };
      else if (field === 'clubZone') club = { ...club, clubTimezone: value };
      else club = { ...club, location: value };
      await moduleCall(page, 'refreshTimezone');
      await expect(page.locator('[data-timezone-preview]')).toContainText('America/Los_Angeles');
    };
    await expect(input).toHaveValue(original);
    await edit(temporary); await edit(original);
    await refresh(next); await expect(input).toHaveValue(next);
    // An actual edit survives refresh; reverting to the new baseline is clean too.
    await edit(original); await refresh(next); await expect(input).toHaveValue(original);
    await edit(next); await refresh(original); await expect(input).toHaveValue(original);
  });
}

test('M-073: deleting the implicit default cohort reloads the fallback register', async ({ page }) => {
  const empty = { ...b.cohorts[0], id: 'empty', name: 'Empty default', counts: { projects: 0, builders: 0, invited: 0 } };
  let register = { ...clone(b), cohortId: empty.id, projects: [], people: [], activity: [], cohorts: [empty, ...b.cohorts] }; let reads = 0, deletes = 0;
  await page.route('**/api/buildspace-launchpad', (r) => { reads++; return json(r, register); });
  await page.route('**/api/buildspace-launchpad/cohorts/empty', (r) => { deletes++; register = clone(b); return json(r, { ok: true }); });
  await mount(page, 'Buildspace', { me });
  for (const yes of [false, true]) { await page.getByRole('button', { name: 'Empty default settings', exact: true }).click(); await page.getByRole('menuitem', { name: 'Delete cohort', exact: true }).click(); expect(deletes).toBe(0); await answer(page, yes); }
  await expect(page.locator('[data-cohort-select]')).toHaveValue(b.cohortId); expect(reads).toBe(2); expect(deletes).toBe(1);
});
test('a register that changes under an archive question asks again, with the builders it now has', async ({ page }) => {
  const project = { ...b.projects.find((p: { archivedAt: number | null }) => p.archivedAt === null), builderCount: 0 };
  const register = { ...clone(b), projects: [project], people: [], activityNextCursor: 'older' };
  const hold = gate(); let archives = 0;
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, async (r) => {
    if (!new URL(r.request().url()).searchParams.has('activityCursor')) return json(r, register);
    await hold.promise; return json(r, { ...register, projects: [{ ...project, builderCount: 1 }], activityNextCursor: null });
  });
  await page.route('**/api/buildspace-launchpad/projects/*/archive', (r) => { archives++; return json(r, { ok: true }); });
  await mount(page, 'Buildspace', { me }, `?project=${project.id}`);
  const archive = page.locator('[data-lifecycle="archive"]');
  await page.locator('dialog[open]').getByRole('tab', { name: 'Timeline' }).click();
  await page.locator('dialog[open]').getByRole('button', { name: 'Load older activity' }).click();
  await archive.click(); await expect(question(page)).not.toContainText('lose portal access');
  hold.resolve();
  await expect(question(page)).toContainText('This changed while you were deciding.'); await expect(question(page).locator('[data-confirm-go]')).toHaveCount(0);
  await answer(page, false); expect(archives).toBe(0);
  await archive.click(); expect(await answer(page, false)).toContain('Its builders are archived too and lose portal access.'); expect(archives).toBe(0);
  await archive.click(); await answer(page); await expect.poll(() => archives).toBe(1);
});
test('M-002: switching cohorts hides old forms and actions during the delayed new register', async ({ page }) => {
  const hold = gate(); const next = { ...clone(b), cohortId: 'next', cohorts: [...b.cohorts, { ...b.cohorts[0], id: 'next', name: 'Next' }] };
  await page.route('**/api/buildspace-launchpad*', async (r) => { if (new URL(r.request().url()).searchParams.get('cohort') === 'next') { await hold.promise; return json(r, next); } return json(r, { ...b, cohorts: next.cohorts }); });
  await mount(page, 'Buildspace', { me }); await page.locator('[data-cohort-select]').selectOption('next'); await expect(page.getByRole('button', { name: 'New project', exact: true })).toBeDisabled(); await expect(page.locator('[data-person-card], [data-project-card]')).toHaveCount(0);
  hold.resolve(); await expect(page.getByRole('button', { name: 'New project', exact: true })).toBeEnabled();
});
test('M-120: intake exposes server errors for fields in a hidden profile stage', async ({ page }) => {
  await page.route('**/api/me/profile', (r) => json(r, { error: { code: 'bad_request', message: 'Validation failed', details: { fieldErrors: { personalEmail: ['Enter a valid email'] } } } }, 400));
  await mount(page, 'ProfileForm', { data: data['/api/me/profile'], section: 'role' }); await page.locator('[data-profile-form]').evaluate((form: HTMLFormElement) => form.requestSubmit()); await expect(page.getByRole('alert')).toContainText('Personal email: Enter a valid email');
});
test('M-099: functional-expenses footer uses accounting parentheses in every negative column', async ({ page }) => {
  const account = lookups.expenseAccounts[0]; const totals = { programCents: -100, mgmtGeneralCents: -200, fundraisingCents: -300, totalCents: -600 };
  await page.route('**/api/finance/reports/*', (r) => json(r, { report: 'statement-of-functional-expenses', generatedAt: '2026-11-18T18:00:00.000Z', fundId: null, fiscalYear: 2027, from: '2026-07-01', startDate: '2026-07-01', endDate: '2027-06-30', asOf: '2026-11-18', rows: [{ account, ...totals }], totals }));
  await mount(page, 'Report', { name: 'statement-of-functional-expenses', query: { fiscalYear: 2027 } }); await expect(page.locator('tfoot td.num')).toHaveText(['($1.00)', '($2.00)', '($3.00)', '($6.00)']);
});
test('PR-150 F3: an invite name fix and a reissue send no teams, so a stale view never restores a removed team', async ({ page }) => {
  const [t1, t2] = lookups.subteams.map((t: any) => ({ id: t.id, name: t.name }));
  const invite = { id: 'i', name: 'Invitee', discordId: '900000000000000001', subteams: [t1, t2], invitedBy: me, method: 'link', status: 'pending', dmSentAt: null, dmError: null, createdAt: new Date().toISOString(), expiresAt: null, acceptedAt: null, onboardedAt: null, userId: null, schoolEmail: 'invitee@school.example', personalEmail: null, usePersonalEmail: false, accessEmail: 'invitee@school.example' };
  const bodies: any[] = [];
  await page.route('**/api/invites', (r) => { if (r.request().method() === 'GET') return json(r, { invites: [invite], dmConfigured: true, accessSync: false }); bodies.push(r.request().postDataJSON()); return json(r, { invite, token: 'new', link: base + '/login?invite=new', reinvited: true, dm: { status: 'skipped', sentAt: null, message: null } }); });
  await page.route('**/api/invites/i', (r) => { bodies.push(r.request().postDataJSON()); return json(r, { invite: { ...invite, name: 'Invitee Fixed' } }); });
  await mount(page, 'Officers', { me, section: 'invites' }); const row = page.locator('[data-invite="900000000000000001"]');
  await row.getByRole('button', { name: /^More for/ }).click(); await page.getByRole('menuitem', { name: 'Edit details' }).click(); await expect(page.locator('#inv-edit-name')).toHaveValue('Invitee'); await page.locator('#inv-edit-name').fill('Invitee Fixed'); await page.locator('[data-invite-edit-save]').click(); await expect.poll(() => bodies.length).toBe(1);
  expect(bodies[0]).toMatchObject({ name: 'Invitee Fixed' }); expect(bodies[0]).not.toHaveProperty('subteamIds');
  await expect(page.locator('#invite-edit[open]')).toHaveCount(0);
  await row.getByRole('button', { name: 'Copy link', exact: true }).click(); await expect.poll(() => bodies.length).toBe(2);
  expect(bodies[1]).not.toHaveProperty('subteamIds');
});
test('PR-150 F4: a missing team focuses the first team the person may pick, not a blocked design team', async ({ page }) => {
  const profile = data['/api/me/profile'];
  const teams = [{ id: 'team-a', name: 'Art', handlesDesign: true, members: 1 }, { id: 'team-b', name: 'Build', handlesDesign: false, members: 1 }];
  await mount(page, 'ProfileForm', { data: { ...profile, profile: { ...profile.profile, subteams: [] }, subteams: teams, subteamLocked: false, defaultSubteams: [] } });
  await expect(page.locator('[data-team-option="Build"]')).toBeEnabled(); // until the teams load, every box is disabled
  await expect(page.locator('[data-team-option="Art"]')).toBeDisabled();
  await page.locator('[data-profile-form]').evaluate((form: HTMLFormElement) => form.requestSubmit());
  await expect(page.locator('[data-team-option="Build"]')).toBeFocused();
});
test('calendar invites: a different address, back to the account email, and the one-time retired-sync notice', async ({ page }) => {
  const base = { mode: 'invites', calendarState: 'ready', calendarModeAvailable: false, accountEmail: 'priya@example.org', calendarEmail: null, effectiveEmail: 'priya@example.org', retiredGoogle: { accountEmail: 'priya.g@gmail.com', retiredAt: '2026-12-07T00:00:00Z' } };
  const puts: unknown[] = [];
  await page.route('**/api/me/calendar', async (r) => {
    if (r.request().method() !== 'PUT') return json(r, base);
    const body = r.request().postDataJSON() as { calendarEmail: string | null }; puts.push(body);
    return json(r, { ...base, calendarEmail: body.calendarEmail, effectiveEmail: body.calendarEmail ?? base.accountEmail });
  });
  await mount(page, 'CalendarInvitesPanel', {});
  await expect(page.locator('[data-calendar-effective]')).toContainText('priya@example.org');
  await expect(page.locator('[data-calendar-retired]')).toContainText('priya.g@gmail.com');
  await expect(page.locator('[data-calendar-retired]')).toContainText('may show twice');
  await page.getByRole('button', { name: 'Use a different address' }).click();
  await page.getByLabel('Send invitations to').fill('priya.cal@example.org');
  await page.getByRole('button', { name: 'Save address' }).click();
  await expect(page.locator('[data-calendar-effective]')).toContainText('priya.cal@example.org');
  await page.getByRole('button', { name: 'Use my account email' }).click();
  await expect(page.locator('[data-calendar-effective]')).toContainText('priya@example.org');
  expect(puts).toEqual([{ calendarEmail: 'priya.cal@example.org' }, { calendarEmail: null }]);
  await page.getByRole('button', { name: 'Dismiss' }).click();
  await expect(page.locator('[data-calendar-retired]')).toHaveCount(0);
  await mount(page, 'CalendarInvitesPanel', {});
  await expect(page.locator('[data-calendar-effective]')).toBeVisible();
  await expect(page.locator('[data-calendar-retired]')).toHaveCount(0); // dismissed for good in this browser
});

/** Finance and purchase screens over made-up responses. */
test.describe('finance', { tag: '@size' }, () => {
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

  test.beforeEach(async ({ page }) => {
    await page.route('**/api/lookups', (r) => json(r, lookups));
    await page.route('**/api/finance/periods', (r) => json(r, { periods: [october] }));
    await page.route('**/api/finance/budgets?*', (r) => json(r, { fiscalYear: fyOf(r), version: 'v1', lines: [] }));
    await page.route('**/api/finance/summary?*', (r) => json(r, { fiscalYear: fyOf(r), asOf: '2026-10-20', totals: { budgetCents: 0, spentCents: 0, committedCents: 0, remainingCents: 0 }, byCategory: [], allFunds: [], funds: [] }));
  });

  test('05-finance-004: a month ends by the Pacific date, not the viewer’s', async ({ page }) => {
    await page.clock.setFixedTime('2026-11-01T06:30:00Z'); // Oct 31, 11:30 PM Pacific; Nov 1 in Tokyo
    await page.goto('/__regression?tab=periods');
    await moduleCall(page, 'applyTimezone', { effectiveTimezone: 'Asia/Tokyo', sidebarWidth: 240 });
    await rerender(page, 'Finance', { me });
    await expect(page.getByRole('row', { name: /October 2026/ })).toContainText('In progress');
    await expect(page.locator('[data-period-action]')).toHaveCount(0);
  });

  test('05-finance-010: next year can be picked, and an address past the API’s range is ignored', async ({ page }) => {
    const asked = new Set<number>();
    await page.route('**/api/finance/summary?*', (r) => { asked.add(fyOf(r)); return r.fallback(); });
    await mount(page, 'Finance', { me }, '?tab=budgets&fy=2101');
    await expect(page.locator('#fin-fy option')).toHaveText([/^FY2028/, /^FY2027/, /^FY2026/]);
    await expect.poll(() => [...asked]).toEqual([2027]);
    await openFilters(page);
    await page.locator('#fin-fy').selectOption('2028');
    await expect.poll(() => [...asked]).toEqual([2027, 2028]);
  });

  test('05-finance-011: a year without periods gets them even when a later year has some', async ({ page }) => {
    let created: unknown, writes = 0;
    await page.route('**/api/finance/periods', (r) => {
      if (r.request().method() !== 'POST') return r.fallback();
      created = r.request().postDataJSON(); writes++;
      return json(r, { periods: [period('2025-10', 2026, 'October 2025', '31'), october] });
    });
    await mount(page, 'Finance', { me }, '?tab=periods&fy=2026');
    const create = page.getByRole('region', { name: 'FY2026' }).getByRole('button', { name: 'Create FY2026 periods' });
    await create.click(); await answer(page, false); expect(writes).toBe(0);
    await create.click(); await answer(page);
    await expect(page.getByText('FY2026 periods created.')).toBeVisible();
    await expect(page.getByRole('region', { name: 'FY2026' })).toContainText('October 2025');
    expect(created).toEqual({ fiscalYear: 2026 }); expect(writes).toBe(1);
  });

  test('05-finance-006 05-finance-009: a request promises no message and names no file store', async ({ page }) => {
    await page.route('**/api/requests/req-1', (r) => json(r, { request }));
    await mount(page, 'Request', { id: 'req-1', meId: officer.id });
    await expect(page.getByText('Waiting for approval.', { exact: true })).toBeVisible();
    await expect(page.getByText('Receipts are private. The requester and purchase approvers open them here.', { exact: true })).toBeVisible();

    for (const [decision, button, said] of [['approve', /^Approve \$/, 'Approved.'], ['deny', 'Deny', 'Denied.']] as const) {
      await page.route('**/api/requests/req-1', (r) => json(r, { request: { ...request, allowedTransitions: ['approved', 'denied'] } }));
      let writes = 0;
      await page.route(`**/api/requests/req-1/${decision}`, (r) => (writes++, json(r, { request: { ...request, status: decision === 'deny' ? 'denied' : 'approved' } })));
      await mount(page, 'Request', { id: 'req-1', meId: me.id, canApprove: true });
      await page.getByLabel(/^Comment/).fill('Looks fine.');
      await page.getByRole('button', { name: button }).click();
      if (decision === 'approve') { await answer(page, false); expect(writes).toBe(0); await page.getByRole('button', { name: button }).click(); await answer(page); }
      await expect(page.locator('[data-status-region]')).toHaveText(said); expect(writes).toBe(1);
    }
  });

  test('05-finance-008: files are quotes until the purchase is approved, then receipts', async ({ page }) => {
    await page.addInitScript(() => {
      const w = window as unknown as { kinds: unknown[] };
      w.kinds = [];
      const send = window.fetch;
      window.fetch = (url, init) => { if (init?.body instanceof FormData) w.kinds.push(init.body.get('kind')); return send(url, init); };
    });
    const kinds = () => page.evaluate(() => (window as unknown as { kinds: unknown[] }).kinds);
    await page.route('**/api/requests/req-1/attachments', (r) => json(r, { attachment }));
    for (const [type, status, kind] of [['club_purchase', 'draft', 'quote'], ['club_purchase', 'submitted', 'quote'], ['club_purchase', 'approved', 'receipt'], ['club_purchase', 'fulfilling', 'receipt'], ['club_purchase', 'fulfilled', 'receipt'], ['reimbursement', 'submitted', 'receipt']] as const) {
      await page.route('**/api/requests/req-1', (r) => json(r, { request: { ...request, type, status } }));
      await mount(page, 'Request', { id: 'req-1', meId: officer.id });
      if (kind === 'quote') await expect(page.getByText('You can add the receipt once the request is approved.')).toBeVisible();
      await page.locator('#att-files').setInputFiles(file);
      await expect.poll(kinds, `${type} ${status}`).toEqual([kind]);
    }

    await page.route('**/api/requests', (r) => json(r, { request }));
    for (const [choice, label, kind] of [['club buys it', 'Quote files', 'quote'], ['pay me back', 'Receipt files', 'receipt']] as const) {
      await mount(page, 'RequestForm', {});
      await page.getByLabel(choice).check();
      await page.getByLabel('what is it?').fill('Lanyards');
      await page.getByLabel('vendor').fill('Acme');
      await page.getByLabel('unit cost').fill('100');
      await page.getByLabel('budget category').selectOption(account.id);
      await page.getByLabel('Fund', { exact: true }).selectOption(fund.id);
      await page.getByLabel('justification').fill('For the event.');
      if (kind === 'quote') await expect(page.getByText('You can add the receipt once the request is approved.')).toBeVisible();
      await page.getByLabel(label).setInputFiles(file);
      await page.getByRole('button', { name: 'submit for approval' }).click();
      await expect.poll(kinds, `new ${kind}`).toEqual([kind]);
    }
  });

  test('05-finance-017: the approver’s widget does not call every request theirs to approve', async ({ page }) => {
    await page.route('**/api/requests?*', (r) => json(r, { items: [{ ...request, requester: officer }], nextCursor: null, counts: { submitted: 1 } }));
    await mount(page, 'MyAction', { id: 'my-action', size: '2x2', me, overview: { status: 'loading' } });
    await expect(page.getByText('Awaiting approval', { exact: true })).toBeVisible();
  });
});

/** Home, its widgets, the sidebar handle and the Analytics people list, over made-up responses. */
test.describe('home', () => {
  const user = { id: 'u', name: 'Ada', avatarUrl: null, isOwner: false, discordId: '1', role: 'officer', title: null };
  const me = { ...user, permissions: [] };
  const club = { websiteUrl: 'https://club.example', notionUrl: '', driveUrl: '', clubTimezone: 'America/Los_Angeles', location: 'Seattle', orgName: 'Club', websiteIcon: '', notionIcon: '', driveIcon: '' };
  const layout = [{ id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'kpi-budget', size: '1x1' }];
  let prefs: Record<string, unknown>;

  test.beforeEach(async ({ page }) => {
    prefs = { sidebarWidth: 0, dashboardTutorialSeen: true, timezoneMode: 'club', timezone: '', effectiveTimezone: 'America/Los_Angeles', widgetLayout: layout };
    await page.route(/^https?:\/\/[^/]+\/api\//, (r) => json(r, error, 500));
    await page.route('**/api/club/settings', (r) => json(r, club));
    await page.route('**/api/me/prefs', (r) => {
      if (r.request().method() === 'PUT') prefs = { ...prefs, ...r.request().postDataJSON() };
      return json(r, prefs);
    });
  });

  const order = (page: Page) => page.locator('[data-widget]').evaluateAll((els) => els.map((e) => e.getAttribute('data-widget')));
  /** Home's grid in the page gate, in edit mode when `edit`. `allow` changes the person's permissions. */
  async function home(page: Page, edit = true) {
    let permissions: string[] = [];
    await page.route('**/api/me', (r) => r.fulfill({ json: { user, onboarding: null, orgSetupRequired: false, permissions }, headers: { 'x-perm-version': permissions.join() || 'none' } }));
    await mount(page, 'Home');
    await expect(page.locator('[data-widget]')).toHaveCount(3);
    if (edit) await page.getByRole('button', { name: 'Edit home' }).click();
    return async (permission: string) => {
      permissions = [permission];
      await page.evaluate(() => dispatchEvent(new Event('cseed-permissions')));
      await expect(page.locator('[data-permissions-changed]')).toBeVisible();
    };
  }
  const handle = (page: Page, id: string) => page.locator(`[data-widget="${id}"] .blk-handle`);

  test('Home taken out with its widget gallery open leaves a page that scrolls', async ({ page }) => {
    await home(page);
    await page.getByRole('button', { name: 'Add widget', exact: true }).click();
    await expect(page.locator('.blk-gallery[open]')).toBeVisible(); expect(await wheel(page)).toBe(0);
    await rerender(page, 'Sidebar'); await expect(page.locator('.blk-gallery')).toHaveCount(0);
    expect(await wheel(page)).toBe(100);
  });

  test('10-home-003: a permission change keeps the layout being arranged', async ({ page }) => {
    const allow = await home(page);
    await handle(page, 'kpi-budget').press('Home');
    await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
    await allow('manage_teams');
    await expect(page.getByRole('button', { name: 'Done' })).toBeVisible();
    expect(await order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
  });

  // Monday December 14, 2026, 5 PM Pacific: already Tuesday in UTC.
  const NOW = '2026-12-15T01:00:00Z';
  const event = (id: string, startsAt: string, endsAt: string | null = null, type = 'published') => ({ id, source: 'events', type, title: id, date: startsAt.slice(0, 10), startsAt, endsAt, href: `/events?id=${id}`, lumaUrl: null, location: null });
  async function calendar(page: Page, items: unknown[], size = '2x2') {
    await page.clock.setFixedTime(NOW);
    await page.route('**/api/calendar/feed?*', (r) => json(r, { items, sources: [], timezone: 'America/Los_Angeles' }));
    await page.route('**/api/orgcal/events?*', (r) => json(r, { events: [], timezone: 'America/Los_Angeles' }));
    await mount(page, 'Calendar', { id: 'calendar', size, me });
    return page.locator('[data-block="calendar"]');
  }

  test('10-home-005: an event that began before this week is counted in it', async ({ page }) => {
    const widget = await calendar(page, [event('Retreat', '2026-12-12T10:00:00-08:00', '2026-12-14T20:00:00-08:00')]);
    await expect(widget.locator('.cal-chip')).toContainText('Retreat');
    await expect(widget.locator('.cal-summary')).toHaveText('1 event this week');
  });

  test('10-home-004: "next" is the next event by instant, whatever offset it is stored with', async ({ page }) => {
    const widget = await calendar(page, [event('Wednesday', '2026-12-16T18:00:00-08:00'), event('Tonight', '2026-12-14T18:00:00-08:00')]);
    await expect(widget.locator('.cal-summary')).toHaveText('2 events this week · next: Tonight, Mon 6p');
  });

  test('10-home-004: Upcoming events names the first event by instant', async ({ page }) => {
    await page.clock.setFixedTime(NOW);
    const at = (name: string, startsAt: string) => ({ id: name, name, status: 'published', startsAt });
    const overview = { status: 'ready', data: { kpis: { upcomingEvents: 2 }, recentEvents: [at('Second', '2026-12-15T09:00:00-08:00'), at('First', '2026-12-15T10:00:00-05:00')] } };
    await mount(page, 'Kpi', { id: 'kpi-upcoming', size: '1x1', me, overview });
    await expect(page.locator('[data-block="kpi-upcoming"]')).toContainText('next: First');
  });

  test('10-home-V001: past events without check-ins are not called missing', async ({ page }) => {
    await page.clock.setFixedTime(NOW);
    const past = { id: 'past', name: 'Past', status: 'published', startsAt: '2026-12-01T18:00:00-08:00', metrics: { checkInRate: null, reflectionRate: null } };
    const overview = { status: 'ready', data: { kpis: { avgCheckInRate: null }, recentEvents: [past] } };
    await mount(page, 'Kpi', { id: 'kpi-checkin', size: '1x1', me, overview });
    await expect(page.locator('[data-block="kpi-checkin"]')).toContainText('No check-ins yet');
  });

  test('10-home-V003: a draft event says so, and is neither counted nor next', async ({ page }) => {
    const items = [event('Idea', '2026-12-15T18:00:00-08:00', null, 'draft'), event('Social', '2026-12-17T18:00:00-08:00')];
    const widget = await calendar(page, items);
    await expect(widget.locator('.cal-chip', { hasText: 'Idea' })).toContainText('Draft: Idea');
    await expect(widget.locator('.cal-chip', { hasText: 'Social' })).not.toContainText('Draft');
    await expect(widget.locator('.cal-summary')).toHaveText('1 event this week · next: Social, Thu 6p');
    await rerender(page, 'Calendar', { id: 'calendar', size: '4x2', me });
    await expect(widget.locator('.wc-aside')).toContainText('1 event');
    // Phone month cells show only dots: the draft keeps its own, and the day's name says what it is.
    await expect(widget.locator('.cal-dot')).toHaveCount(2);
    await expect(widget.getByRole('group', { name: 'Tue, Dec 15: 1 item, includes a draft' })).toBeVisible();
    await expect(widget.getByRole('group', { name: 'Thu, Dec 17: 1 item', exact: true })).toBeVisible();
  });

  test('10-home-V003: a range with only drafts counts 0 events, not "nothing scheduled"', async ({ page }) => {
    const widget = await calendar(page, [event('Idea', '2026-12-15T18:00:00-08:00', null, 'draft')]);
    await expect(widget.locator('.cal-summary')).toHaveText('0 events this week');
    await rerender(page, 'Calendar', { id: 'calendar', size: '4x2', me });
    await expect(widget.locator('.wc-aside')).toHaveText('December 2026 · 0 events');
  });

  // A tablet (icons only until somebody resizes) and a desktop.
  for (const [width, edge] of [[820, 64], [1440, 232]] as const) test(`10-home-006: a click on the sidebar handle saves no width; a drag does · ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const saved: unknown[] = [];
    page.on('request', (r) => { if (r.method() === 'PUT') saved.push(r.postDataJSON()); });
    await mount(page, 'SidebarResizer');
    await page.addStyleTag({ content: `.sidebar-resizer { left: ${edge - 4}px !important; }` });
    await page.mouse.move(edge, 200);
    await page.mouse.down();
    await page.mouse.move(edge + 2, 200);
    await page.mouse.up();
    await page.waitForTimeout(700); // longer than the save's 400 ms delay
    expect(saved).toEqual([]);
    await expect(page.locator('html')).not.toHaveAttribute('data-sidebar');
    await page.mouse.move(edge, 200);
    await page.mouse.down();
    await page.mouse.move(200, 200);
    await page.mouse.up();
    await expect.poll(() => saved).toEqual([{ sidebarWidth: 200 }]);
  });

  test('10-home-007: Retry on the Links widget loads the links', async ({ page }) => {
    let down = true;
    await page.route('**/api/club/settings', (r) => down ? json(r, error, 500) : json(r, club));
    await mount(page, 'Links', { id: 'links', size: '2x2', me });
    await expect(page.locator('.wc-error')).toBeVisible();
    down = false;
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.getByRole('link', { name: /Club website/ })).toBeVisible();
  });

  test('10-home-008: Undo puts a removed widget back, and never takes a later change with it', async ({ page }) => {
    await home(page);
    const undo = page.getByRole('button', { name: 'Undo' });
    await page.getByRole('button', { name: 'Remove Upcoming events' }).click();
    await handle(page, 'kpi-budget').press('Home');
    await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-checkin']);
    await expect(undo).toHaveCount(0);
    await page.getByRole('button', { name: 'Remove Avg check-in rate' }).click();
    await undo.click();
    expect(await order(page)).toEqual(['kpi-budget', 'kpi-checkin']);
    await expect(handle(page, 'kpi-checkin')).toBeFocused();
    await expect(page.locator('#blocks-live')).toHaveText('Restored Avg check-in rate');
    await expect(undo).toHaveCount(0);
  });

  test('10-home-009: a touch that becomes a scroll announces nothing; a cancelled drag does', async ({ page }) => {
    await home(page, false);
    const live = page.locator('#blocks-live');
    await page.locator('[data-widget="kpi-checkin"]').dispatchEvent('pointercancel', { bubbles: true });
    await page.waitForTimeout(100);
    await expect(live).toBeEmpty();
    await page.getByRole('button', { name: 'Edit home' }).click();
    const box = (await page.locator('[data-widget="kpi-checkin"]').boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 30, box.y + box.height / 2 + 30, { steps: 4 });
    await page.keyboard.press('Escape');
    await expect(live).toHaveText('Move cancelled');
    await page.mouse.up();
  });

  test('10-home-010: a remount after Done shows the saved layout', async ({ page }) => {
    const allow = await home(page);
    await handle(page, 'kpi-budget').press('Home');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('button', { name: 'Edit home' })).toBeVisible();
    await allow('manage_teams');
    await expect.poll(() => order(page)).toEqual(['kpi-budget', 'kpi-upcoming', 'kpi-checkin']);
  });

  test('10-home-013: the people list loads when the rest of Analytics failed', async ({ page }) => {
    await page.route('**/api/analytics/people?*', (r) => json(r, { event: null, total: 0, named: 0, removed: 0, erased: 0, limit: 50, offset: 0, items: [] }));
    await mount(page, 'Analytics', { me }, '?list=active');
    await expect(page.locator('#analytics-people')).toContainText('Nobody here');
  });

  test('10-home-V002: the check-in tile takes its average, best, low and chart from one fiscal year', async ({ page }) => {
    await page.clock.setFixedTime(NOW);
    const past = (name: string, startsAt: string, checkInRate: number) => ({ id: name, name, status: 'published', startsAt, metrics: { checkInRate, reflectionRate: null } });
    // Fiscal year 2027 starts on July 1, 2026, in Seattle: June 30 there is July 1 in UTC.
    const recentEvents = [past('Panel', '2026-10-08T18:00:00-07:00', 0.6), past('Kickoff', '2026-07-01T00:00:00-07:00', 0.8), past('Gala', '2026-07-01T06:30:00Z', 1), past('Picnic', '2026-05-20T18:00:00-07:00', 0.1)];
    const show = (lowCheckIn: unknown) => mount(page, 'Kpi', { id: 'kpi-checkin', size: '2x1', me, overview: { status: 'ready', data: { fiscalYear: 2027, kpis: { avgCheckInRate: 0.7, bestCheckIn: { name: 'Hack Day', rate: 0.95 }, lowCheckIn }, recentEvents } } });
    const tile = page.locator('[data-block="kpi-checkin"]');
    await show({ name: 'Rainy Night', rate: 0.25 });
    await expect(tile).toContainText('past events, FY2027');
    await expect(tile).toContainText('latest events');
    await expect(tile).toContainText('best 95% Hack Day · low 25%'); // neither is among the latest
    await expect(tile.locator('.sparkline-line')).toHaveAttribute('d', /^M[^L]+L[^L]+$/); // two events
    await show({ name: 'Hack Day', rate: 0.95 });
    await expect(tile).toContainText('best 95% Hack Day');
    await expect(tile).not.toContainText('low');
  });

  test('10-home-011: a keyboard resize keeps the focus when the grid is reordered', async ({ page }) => {
    // Browsers without moveBefore drop the focus of a node that moves.
    await page.addInitScript(() => { delete (Element.prototype as { moveBefore?: unknown }).moveBefore; });
    await page.setViewportSize({ width: 1100, height: 900 }); // four columns
    prefs.widgetLayout = [{ id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'calendar', size: '2x2' }];
    await home(page);
    const tile = page.locator('[data-widget="calendar"]');
    for (const control of ['.blk-handle', '.blk-resize--both']) {
      await tile.locator(control).focus();
      await page.keyboard.press('Shift+ArrowRight');
      await expect(tile).toHaveAttribute('data-size', '4x2');
      expect(await order(page)).toEqual(['calendar', 'kpi-upcoming', 'kpi-checkin']);
      await expect(tile.locator(control)).toBeFocused();
      await page.getByRole('button', { name: 'Cancel' }).click();
      await page.getByRole('button', { name: 'Edit home' }).click();
    }
  });

  test('10-home-011: a keyboard resize keeps the focus right after another change, before the page painted', async ({ page }) => {
    await page.setViewportSize({ width: 1100, height: 900 });
    prefs.widgetLayout = [{ id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'calendar', size: '2x2' }];
    await home(page, false);
    const edit = page.getByRole('button', { name: 'Edit home' });
    await expect(edit).toBeEnabled();
    await edit.evaluate(async (button: HTMLElement) => {
      button.click();
      const grip = () => document.querySelector<HTMLElement>('[data-widget="calendar"] .blk-resize--both');
      for (let i = 0; i < 20 && !grip(); i++) await null; // the grid renders, and nothing is painted yet
      grip()!.focus();
      grip()!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', shiftKey: true, bubbles: true }));
    });
    const tile = page.locator('[data-widget="calendar"]');
    await expect(tile).toHaveAttribute('data-size', '4x2');
    await expect(tile.locator('.blk-resize--both')).toBeFocused();
  });

  test('10-home-011: the move handle takes the focus of an edge that is gone after a keyboard resize', async ({ page }) => {
    await page.setViewportSize({ width: 1100, height: 900 });
    prefs.widgetLayout = [{ id: 'kpi-upcoming', size: '1x1' }, { id: 'kpi-checkin', size: '1x1' }, { id: 'links', size: '1x2' }];
    await home(page);
    const tile = page.locator('[data-widget="links"]');
    await tile.locator('.blk-resize--x').focus();
    await page.keyboard.press('Shift+ArrowRight');
    await expect(tile).toHaveAttribute('data-size', '2x1');
    await expect(tile.locator('.blk-resize--x')).toHaveCount(0);
    await expect(tile.locator('.blk-handle')).toBeFocused();
  });

  test('10-home-014: the sidebar handle stops listening to the window size when it goes', async ({ page }) => {
    await page.addInitScript(() => {
      const count = (n: number) => { document.documentElement.dataset.listeners = String(Number(document.documentElement.dataset.listeners ?? 0) + n); };
      const { addEventListener, removeEventListener } = MediaQueryList.prototype;
      MediaQueryList.prototype.addEventListener = function (...args: unknown[]) { if (this.media === '(max-width: 1099px)') count(1); return addEventListener.apply(this, args as never); };
      MediaQueryList.prototype.removeEventListener = function (...args: unknown[]) { if (this.media === '(max-width: 1099px)') count(-1); return removeEventListener.apply(this, args as never); };
    });
    await mount(page, 'SidebarResizer');
    await expect(page.locator('html')).toHaveAttribute('data-listeners', '1');
    await rerender(page, 'Kpi', { id: 'kpi-checkin', size: '1x1', me, overview: { status: 'loading' } });
    await expect(page.locator('html')).toHaveAttribute('data-listeners', '0');
  });

  test('10-home-014: an unknown ?sort= in Analytics is no sort, whatever its name', async ({ page }) => {
    const scope = { months: 3, from: '2026-09-13', to: '2026-12-12', currentTerm: 'fall-2026', minPeople: 10, officersLeftOut: null, events: 1, checkedIn: 0, firstCheckInOn: null, pendingMatches: 0, erasedCheckIns: 0, undatedCheckIns: 0 };
    const talk = { id: 'talk', name: 'Talk', startsAt: '2026-10-09T01:00:00.000Z', registered: 12, attended: 0, showUp: null, firstTimers: 0, members: null, reflected: null, hosts: [] };
    await page.route('**/api/analytics/events?*', (r) => json(r, { scope, events: [talk], showUpLine: 0.72, showUp: { events: 0, attended: 0, registered: 0, rate: null } }));
    for (const sort of ['nonsense', 'constructor']) {
      await mount(page, 'Analytics', { me }, `?tab=events&sort=${sort}`);
      await expect(page.locator('.ana-sort option:checked'), sort).toHaveText('Newest first');
    }
  });

  test('10-home-020: a failed search says so and asks no other list', async ({ page }) => {
    const asked: string[] = [];
    page.on('request', (r) => asked.push(new URL(r.url()).pathname));
    await page.route('**/api/search?*', (r) => json(r, error, 404));
    await page.route(/\/api\/(requests|events)\?/, (r) => json(r, { items: [], nextCursor: null }));
    await mount(page, 'Search');
    await expect.poll(() => asked).toContain('/api/me'); // it listens for the keys by now
    await page.keyboard.press('Control+k');
    await page.getByRole('combobox').fill('robot');
    await expect(page.getByText('Search failed. Check your connection and try again.')).toBeVisible();
    expect(asked).toContain('/api/search');
    expect(asked.filter((p) => p === '/api/requests' || p === '/api/events')).toEqual([]);
  });
});
