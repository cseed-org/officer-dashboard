import { test, expect, type Locator, type Page } from '@playwright/test';
import { devLogin, devLoginOwner, openFilters, overflow, ownerLoginAvailable, THEMES, useTheme } from './helpers';

/**
 * Member admin on the Members page: Remove, Undo, Delete and the potential alum mark. The test
 * server has no Cloudflare D1, so the API is a small stand-in that behaves as the Go handlers do
 * (those are tested against a fake D1 in server/internal/api/member_admin_test.go).
 */
const person = (id: string, first: string, email: string) => ({
  person_id: id, first_name: first, last_name: 'Seed', preferred_name: null, uw_email: email, cs_email: null, personal_email: null,
  major: 'Design', grad_year: '2028', campus: 'Seattle', pronouns: null, demographics: null, join_date: '2026-10-31',
  agreed_to_membership_agreement: 1, has_been_cseed_officer: 0,
});

interface StandInOptions {
  refuse?: string;
  /** Bo registered again after being removed. */
  again?: boolean;
  past?: object[];
  unfinished?: number;
  /** Bo's removal isn't an ordinary one. */
  removal?: object;
  /** Attendance rows Delete leaves. */
  kept?: object[];
  /** What Delete erases on past events. */
  erased?: object[];
  /** The first look at them fails. */
  noPreview?: string;
  /** The first look at the member fails. */
  noDetail?: string;
  /** Their officer accounts have no sign-in email, so no Cloudflare access. */
  noAccess?: boolean;
  /** No officer account has one of their emails. */
  noAccount?: boolean;
  /** Bo was made a former officer after the removal. */
  former?: boolean;
}

/** What happens to the next action: the connection drops before or after the server did it. */
type Lose = '' | 'before' | 'after';

const CHANGED = 'Nothing was deleted: what Delete erases on past events has changed since the list was made. Check the new list, then confirm again.';

async function standIn(page: Page, opts: StandInOptions = {}) {
  const members = [person('m-ada', 'Ada', 'ada.seed@uw.example'), person('m-bo', 'Bo', 'bo.seed@uw.example')];
  const removed = new Set<string>(opts.again || opts.removal ? ['m-bo'] : []);
  const alums = new Set<string>();
  const calls: string[] = [];
  const bodies: unknown[] = [];
  const state = { refuse: opts.refuse ?? '', lose: '' as Lose, erased: opts.erased ?? [], hold: null as Promise<void> | null, reviews: 0 };
  let past = opts.past ?? [];
  let noPreview = opts.noPreview;
  let noDetail = opts.noDetail;
  const fingerprint = () => `list of ${state.erased.length}`;
  // Ada is an officer; Bo's account stays on, because another member record has the same email.
  const accounts = (id: string) =>
    opts.noAccount ? [] : id === 'm-ada'
      ? [{ id: 'u-ada', name: 'Ada Officer', email: 'ada.seed@uw.example', state: removed.has(id) ? 'off' : 'on', access: !opts.noAccess }]
      : [{ id: 'u-bo', name: 'Bo Officer', email: 'bo.seed@uw.example', state: opts.former ? 'left_off' : 'shared', access: true }];
  const access = { state: 'queued', message: 'Cloudflare: queued. The Access sync removes them on its next run.' };
  const removal = (id: string) => ({ personId: id, state: 'removed', removedAt: '2026-12-11T20:00:00.000Z', removedBy: 'Seed Owner', undoUntil: '2027-01-10T20:00:00.000Z', access, accounts: accounts(id), registeredAgainOn: opts.again ? '2026-12-12T08:00:00Z' : null, mismatch: null, ...opts.removal });
  const alum = (id: string) => (alums.has(id) ? { markedAt: '2026-12-11T20:00:00.000Z', markedBy: 'Seed Owner', note: null } : null);
  await page.route('**/api/people/reviews', (route) => {
    state.reviews++;
    return route.fulfill({ json: { matches: [], holds: [] } });
  });
  await page.route(/\/api\/members(\/|\?|$)/, async (route) => {
    const url = new URL(route.request().url());
    const method = route.request().method();
    const [, , , id, action] = url.pathname.split('/');
    if (!id) {
      const showRemoved = url.searchParams.get('removed') === 'yes';
      const items = members.filter((m) => removed.has(m.person_id) === showRemoved);
      return route.fulfill({
        json: {
          officers: [], officerRows: [], items, total: items.length, offset: 0, limit: 25, connected: true, lastSync: Date.now(), syncError: '',
          facets: { campus: ['Seattle'], grad_year: ['2028'] }, removals: showRemoved ? items.map((m) => removal(m.person_id)) : [], potentialAlums: [...alums],
          pastRemovals: showRemoved ? past : [], unfinishedRemovals: opts.unfinished ?? 0, stuckMerges: [],
        },
      });
    }
    const i = members.findIndex((m) => m.person_id === id);
    if (method !== 'GET') {
      calls.push(`${method} ${action}`);
      bodies.push(route.request().postDataJSON());
    }
    if (method !== 'GET' && state.hold) await state.hold;
    if (method !== 'GET' && state.lose === 'before') return route.abort();
    const answer = (json: object) => (state.lose === 'after' ? route.abort() : route.fulfill({ json }));
    if (state.refuse && method !== 'GET') return route.fulfill({ status: 502, json: { error: { code: 'internal', message: state.refuse } } });
    if (action === 'delete-preview') {
      if (noPreview) {
        const message = noPreview;
        noPreview = undefined;
        return route.fulfill({ status: 502, json: { error: { code: 'internal', message } } });
      }
      return route.fulfill({ json: { erased: state.erased, kept: opts.kept ?? [], fingerprint: fingerprint() } });
    }
    if (action === 'remove') {
      removed.add(id);
      return answer({ removal: removal(id) });
    }
    if (action === 'restore') {
      removed.delete(id);
      return answer({ member: members[i], accountsLeftOff: accounts(id).filter((a) => a.state === 'left_off').map((a) => a.name) });
    }
    if (action === 'delete') {
      if (route.request().postDataJSON().fingerprint !== fingerprint())
        return route.fulfill({ status: 409, json: { error: { code: 'conflict', message: CHANGED } } });
      const off = i >= 0 ? accounts(id).map((a) => (a.state === 'on' ? { ...a, state: 'off' } : a)) : [];
      if (i >= 0) members.splice(i, 1);
      else past = [];
      return answer({ ok: true, accounts: off, access: { state: 'none', message: 'No Cloudflare access to revoke.' }, attendanceKept: opts.kept ?? [] });
    }
    if (action === 'potential-alum') {
      if (method === 'PUT') alums.add(id);
      else {
        alums.delete(id);
        past = past.map((p) => ('personId' in p && p.personId === id ? { ...p, name: null, potentialAlum: false } : p));
      }
      return answer({ potentialAlum: alum(id) });
    }
    if (noDetail) {
      const message = noDetail;
      noDetail = undefined;
      return route.fulfill({ status: 500, json: { error: { code: 'internal', message } } });
    }
    if (i < 0) return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Not found' } } });
    return route.fulfill({ json: { member: members[i], removal: removed.has(id) ? removal(id) : null, potentialAlum: alum(id), accounts: accounts(id) } });
  });
  return { calls, bodies, state };
}

/** Show removed, which is under Filters on phones. */
const showRemoved = async (page: Page) => {
  await openFilters(page);
  await page.getByLabel('Show removed').check();
};
const row = (page: Page, id: string) => page.locator(`[data-person-row="${id}"]`);
const menu = async (page: Page, name: string, item: string) => {
  await page.getByRole('button', { name: `Actions for ${name}`, exact: true }).click();
  await page.getByRole('menuitem', { name: item, exact: true }).click();
};

for (const theme of THEMES) {
  test(`Remove, Undo and Delete a member · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const visit = (n: number, more: object = {}) => ({ eventId: `ev-${n}`, eventName: `Evening ${n}`, startsAt: `2026-10-${n}T18:00:00-07:00`, kind: 'guest', names: ['Ada Seed'], emails: ['ada.seed@uw.example'], otherName: false, ...more });
    const api = await standIn(page, {
      erased: [
        visit(28, { eventId: null, kind: 'file' }),
        visit(27, { names: ['Ada Seed', 'A. Seed'], emails: ['ada.seed@uw.example', 'ada@home.example'] }),
        visit(26, { names: ['Grace Seedling'], otherName: true }),
        visit(25, { kind: 'survey', names: [] }),
        ...[24, 23, 22, 21].map((n) => visit(n)),
      ],
      kept: [
        { email: 'typo@home.example', names: ['Grace Typo'], rows: 2, reason: 'other_name' },
        { email: 'shared@home.example', names: ['Kiki Kid', 'Tess Twin'], rows: 2, reason: 'in_use' },
        { email: 'older@home.example', names: [], rows: 3, reason: 'earlier_removal' },
        { email: 'maybe@home.example', names: ['Ada Seed'], rows: 1, reason: 'unanswered' },
        { email: 'other@home.example', names: ['Ada Seed'], rows: 2, reason: 'same_name' },
        { email: 'log@home.example', names: ['Ada Seed'], rows: 1, reason: 'audit_log' },
      ],
    });
    const shot = (name: string) => page.screenshot({ path: info.outputPath(`${name}-${theme}.png`), animations: 'disabled' });
    await page.goto('/members');
    await expect(row(page, 'm-ada')).toBeVisible();
    // Where the email column is shown, emails stay on one line beside the row menu (R-7).
    const email = row(page, 'm-ada').locator('td').nth(1);
    if (await email.isVisible()) {
      const lines = await email.evaluate((td) => {
        const range = document.createRange();
        range.selectNodeContents(td);
        return range.getClientRects().length;
      });
      expect(lines).toBe(1);
    }

    await page.getByRole('button', { name: 'Actions for Ada Seed' }).click();
    const list = page.getByRole('menu', { name: 'Actions for Ada Seed' });
    await expect(list).toBeInViewport({ ratio: 1 });
    await shot('menu');
    await page.getByRole('menuitem', { name: 'Remove…' }).click();
    // Cancel changes nothing.
    let dialog = page.getByRole('dialog', { name: 'Remove Ada Seed' });
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
    expect(api.calls).toEqual([]);
    await menu(page, 'Ada Seed', 'Remove…');
    // It says which Ada this is and whose account goes off, before anything happens.
    await expect(dialog.locator('[data-member-who]')).toContainText('ada.seed@uw.example');
    await expect(dialog.locator('[data-member-who]')).toContainText('Joined 2026-10-31');
    await expect(dialog.locator('[data-account="on"]')).toContainText('Ada Officer’s officer account (ada.seed@uw.example) is turned off and its Cloudflare access is revoked.');
    await expect(dialog).toContainText('Their past events and history are kept, and you find them under Show removed.');
    await shot('remove');
    await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
    const result = page.locator('[data-member-outcome]');
    await expect(result).toContainText('Ada Seed is removed. Ada Officer’s officer account is off. Cloudflare: queued.');
    await expect(result).toBeFocused();
    await expect(row(page, 'm-ada')).toHaveCount(0);
    await shot('removed-notice');
    expect(await overflow(page)).toEqual([]);

    await showRemoved(page);
    await expect(page.getByRole('status').filter({ hasText: '1–1 of 1 removed' })).toBeVisible();
    await expect(row(page, 'm-ada')).toContainText('Undo until Jan 10, 2027');
    await expect(page.getByRole('link', { name: 'Export CSV' })).toHaveCount(0);
    await shot('show-removed');
    // The drawer says what happened and has the same actions, in a menu inside the dialog.
    await page.getByRole('button', { name: 'Ada Seed', exact: true }).click();
    const drawer = page.locator('#member-detail[open]');
    await expect(drawer).toContainText('Seed Owner');
    await expect(drawer).toContainText('Cloudflare: queued.');
    await expect(drawer.getByRole('tab', { name: 'Manage' })).toHaveCount(0);
    // Clicking while the drawer still slides in would scroll it.
    await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== 'running'));
    await drawer.getByRole('button', { name: 'More actions for Ada Seed' }).click();
    await expect(drawer.getByRole('menu')).toBeInViewport({ ratio: 1 });
    await shot('drawer');
    await drawer.getByRole('menuitem', { name: 'Undo removal' }).click();
    await expect(drawer).toHaveCount(0);
    await expect(result).toContainText('Ada Seed is a member again.');
    await page.getByLabel('Show removed').uncheck();
    await expect(row(page, 'm-ada')).toBeVisible();

    await menu(page, 'Ada Seed', 'Delete permanently…');
    dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
    const go = dialog.getByRole('button', { name: 'Delete permanently' });
    await expect(go).toBeDisabled();
    await dialog.getByLabel('Type “Ada Seed” to confirm').fill('ada seed');
    await expect(go).toBeDisabled();
    await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
    // Two short lines and the account, which needs an action. The full text is folded away.
    await expect(dialog.locator('.members-consequences').getByRole('listitem')).toHaveText([
      'Erased: their membership record and their form answers.',
      'Their name and email are taken off the past events listed below. The events and their totals stay.',
      'Ada Officer’s officer account (ada.seed@uw.example) is turned off and its Cloudflare access is revoked.',
    ]);
    const more = dialog.getByRole('button', { name: 'What stays, and what can add them again' });
    await expect(more).toHaveAttribute('aria-expanded', 'false');
    await expect(dialog).toContainText('What stays: an officer account and its history, calendar invitations already sent, backups until they expire');
    await expect(dialog).toContainText('A guest with their name under an email the dashboard doesn’t know is theirs also stays.');
    await expect(dialog).toContainText('Importing an old guest list, a second Luma listing of an event or a survey can add them again.');
    // Every event it erases, with the name and email on it, and what it leaves.
    const erased = dialog.locator('[data-erased-visits]');
    await expect(erased.getByRole('heading', { name: 'Erased from past events (8)' })).toBeVisible();
    await expect(erased.getByRole('listitem').nth(0)).toContainText('In a file that waits for an answer');
    await expect(erased.getByRole('listitem').nth(1)).toContainText('Ada Seed, A. Seed · ada.seed@uw.example, ada@home.example');
    await expect(erased.getByRole('listitem').nth(2)).toContainText('Grace Seedling · ada.seed@uw.exampleDifferent name');
    await expect(erased.getByRole('listitem').nth(3)).toContainText('Oct 25, 2026 · Survey answer');
    // Whoever stays is named, with the address and the number of rows.
    await expect(erased.locator('.members-kept')).toContainText('Kiki Kid, Tess Twin · shared@home.example (2 rows): someone else has that email now.');
    await expect(erased.locator('.members-kept')).toContainText('No name · older@home.example (3 rows)');
    await expect(erased.locator('.members-kept')).toContainText('maybe@home.example (1 row): a guest with the same name, and nobody has said if it is them. If it is, cancel and answer “It\'s them” under Needs review first.');
    await expect(erased.locator('.members-kept')).toContainText('other@home.example (2 rows): their name, under an email the dashboard doesn’t know is theirs. If it is, cancel and put that email on their record first.');
    await expect(erased.locator('.members-kept')).toContainText('log@home.example (1 audit log entry): their name, in an entry about someone else.');
    await expect(erased).toContainText('If a row is someone else’s, cancel, take that email off this member’s record, then come back.');
    await shot('delete');
    await erased.evaluate((el) => el.scrollIntoView());
    await shot('delete-events');
    await more.click();
    await expect(dialog.getByText('What stays: an officer account and its history')).toBeInViewport();
    await shot('delete-more');
    expect(await overflow(page)).toEqual([]);
    await go.click();
    await expect(result).toContainText('Ada Seed is permanently deleted. Ada Officer’s officer account is off. No Cloudflare access to revoke.');
    // What Delete left alone is said, with the email and the count.
    await expect(result).toContainText('2 past event rows under typo@home.example were left: another person’s name is on that email.');
    await expect(result).toContainText('2 past event rows under shared@home.example were left: someone else has that email now.');
    await expect(result).toContainText('3 past event rows under older@home.example were left: another removed member has that email. If that is the same person, delete that one too.');
    await expect(result).toContainText('1 audit log entry under log@home.example was left');
    await shot('deleted-notice');
    await expect(result.getByRole('button', { name: 'Undo' })).toHaveCount(0);
    await expect(row(page, 'm-ada')).toHaveCount(0);
    expect(api.calls).toEqual(['POST remove', 'POST restore', 'POST delete']);
    expect(api.bodies).toEqual([{}, {}, { confirmName: 'Ada Seed', fingerprint: 'list of 8' }]);
    expect(await overflow(page)).toEqual([]);
  });
}

test('A refusal from Cloudflare is shown and nothing is removed', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const refusal = 'Cloudflare D1 refused. Nothing is known to have changed, and their record is saved. Cloudflare said: D1 is read-only';
  const api = await standIn(page, { refuse: refusal });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Remove…');
  const dialog = page.getByRole('dialog', { name: 'Remove Ada Seed' });
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(dialog.getByRole('alert')).toHaveText(refusal);
  await expect(row(page, 'm-ada')).toBeVisible();
  // Trying again after the cause is fixed works from the same dialog, and the notice can undo.
  api.state.refuse = '';
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
  await page.locator('[data-member-outcome]').getByRole('button', { name: 'Undo' }).click();
  await expect(page.locator('[data-member-outcome]')).toContainText('is a member again');
  await expect(row(page, 'm-ada')).toBeVisible();
});

test('Delete waits for the list of past events', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const problem = 'Cloudflare D1 could not say who else has their emails, so nothing was changed.';
  const api = await standIn(page, { noPreview: problem });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Delete permanently…');
  const dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
  await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
  await expect(dialog.getByRole('alert')).toContainText(problem);
  await expect(dialog.getByRole('button', { name: 'Delete permanently' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Try again' }).click();
  await expect(dialog).toContainText('No past events are listed under their name or email.');
  await expect(dialog.getByRole('button', { name: 'Delete permanently' })).toBeEnabled();
  expect(api.calls).toEqual([]);
});

/** Scrolls everything in a dialog that can scroll to its start or end, and says how many parts that is. */
const scrollAll = (dialog: Locator, to: 'start' | 'end') =>
  dialog.evaluate((d, to) => {
    const parts = [d, ...d.querySelectorAll('*')].filter((el) => el.scrollHeight > el.clientHeight + 1 && ['auto', 'scroll'].includes(getComputedStyle(el).overflowY));
    for (const el of parts) el.scrollTop = to === 'end' ? el.scrollHeight : 0;
    return parts.length;
  }, to);

/** The title and the buttons are on screen, wherever the dialog is scrolled to. */
async function expectPinned(dialog: Locator, texts: string[], go: string) {
  const cancel = dialog.getByRole('button', { name: 'Cancel' });
  const action = dialog.getByRole('button', { name: go, exact: true });
  const check = async () => {
    for (const part of [dialog.getByRole('heading').first(), ...texts.map((t) => dialog.getByText(t)), cancel, action]) await expect(part).toBeInViewport({ ratio: 1 });
  };
  await check();
  const parts = await scrollAll(dialog, 'end');
  await check();
  await scrollAll(dialog, 'start');
  // Cancel first, the action at the right edge.
  const [box, left, right] = [await dialog.boundingBox(), await cancel.boundingBox(), await action.boundingBox()];
  expect(left!.x).toBeLessThan(right!.x);
  expect(box!.x + box!.width - right!.x - right!.width).toBeLessThan(24);
  return parts;
}

for (const theme of THEMES) {
  test(`The buttons stay on screen however long the list is · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const full = page.viewportSize()!;
    const visit = (n: number) => ({ eventId: `ev-${n}`, eventName: `Evening ${n}`, startsAt: '2026-10-24T18:00:00-07:00', kind: 'guest', names: ['Ada Seed'], emails: ['ada.seed@uw.example'], otherName: false });
    for (const rows of [0, 4, 24]) {
      await page.unrouteAll();
      await standIn(page, { erased: Array.from({ length: rows }, (_, n) => visit(n)) });
      // The short one leaves what a phone has above its keyboard.
      for (const height of [full.height, 430]) {
        await page.setViewportSize({ width: full.width, height });
        await page.goto('/members');
        await menu(page, 'Ada Seed', 'Delete permanently…');
        const dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
        await expect(dialog).toContainText(`Erased from past events (${rows})`);
        await expect(dialog.locator('[data-account="on"]')).toBeVisible();
        await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== 'running'));
        const parts = await expectPinned(dialog, ['This can’t be undone.', 'Type “Ada Seed” to confirm'], 'Delete permanently');
        expect(parts).toBeLessThanOrEqual(1);
        if (rows === 24) expect(parts).toBe(1);
        await page.screenshot({ path: info.outputPath(`rows-${rows}-${height === 430 ? 'short' : 'full'}-${theme}.png`), animations: 'disabled' });
        expect(await overflow(page)).toEqual([]);
      }
    }
    await page.unrouteAll();
    await standIn(page, { again: true });
    await page.goto('/members');
    await menu(page, 'Ada Seed', 'Remove…');
    await expectPinned(page.getByRole('dialog', { name: 'Remove Ada Seed' }), [], 'Remove');
    await page.screenshot({ path: info.outputPath(`remove-short-${theme}.png`), animations: 'disabled' });
    await page.keyboard.press('Escape');
    await showRemoved(page);
    await menu(page, 'Bo Seed', 'Undo removal…');
    await expectPinned(page.getByRole('dialog', { name: 'Undo removing Bo Seed' }), [], 'Undo and keep the new details');
    await page.screenshot({ path: info.outputPath(`undo-short-${theme}.png`), animations: 'disabled' });
  });
}

test('Delete has no line about an officer account when there is none', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  await standIn(page, { noAccount: true });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Delete permanently…');
  const dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
  await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
  await expect(dialog.getByRole('button', { name: 'Delete permanently' })).toBeEnabled();
  await expect(dialog.locator('.members-consequences').getByRole('listitem')).toHaveCount(2);
});

/** An action that waits for `release`, and then fails. */
const holdAndRefuse = (api: Awaited<ReturnType<typeof standIn>>, message: string) => {
  let release = () => {};
  api.state.hold = new Promise((done) => (release = done));
  api.state.refuse = message;
  return () => release();
};

test('Escape can’t close a dialog while it works, so a failure is always seen', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const old = { personId: 'm-old', name: 'Old Seed', removedAt: '2026-10-01T20:00:00.000Z', undoEndedAt: '2026-10-31T20:00:00.000Z', potentialAlum: true };
  for (const [who, item, title, go] of [
    ['Ada Seed', 'Remove…', 'Remove Ada Seed', 'Remove'],
    ['Ada Seed', 'Delete permanently…', 'Permanently delete Ada Seed', 'Delete permanently'],
    ['Bo Seed', 'Undo removal…', 'Undo removing Bo Seed', 'Undo and keep the new details'],
    ['Old Seed', 'Clear potential alum…', 'Clear potential alum for Old Seed', 'Clear the mark and erase the name'],
  ] as const) {
    await test.step(title, async () => {
      await page.unrouteAll();
      const api = await standIn(page, { again: true, past: [old] });
      await page.goto('/members');
      if (who !== 'Ada Seed') await showRemoved(page);
      await menu(page, who, item);
      const dialog = page.getByRole('dialog', { name: title });
      if (go === 'Delete permanently') await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
      const release = holdAndRefuse(api, 'It failed on purpose.');
      await dialog.getByRole('button', { name: go, exact: true }).click();
      await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
      for (let n = 0; n < 4; n++) await page.keyboard.press('Escape');
      await expect(dialog).toBeVisible();
      release();
      await expect(dialog.getByRole('alert')).toContainText('It failed on purpose.');
      await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 0.9 });
      // Once it is over, Escape closes it as before.
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
    });
  }
});

test('Try again repeats every read that failed', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  for (const noPreview of [undefined, 'The list could not be read.']) {
    await page.unrouteAll();
    await standIn(page, { noDetail: 'The account could not be read.', noPreview });
    await page.goto('/members');
    await menu(page, 'Ada Seed', 'Delete permanently…');
    const dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
    await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
    await expect(dialog).toContainText('The account could not be read.');
    await expect(dialog.getByRole('button', { name: 'Delete permanently' })).toBeDisabled();
    await dialog.getByRole('button', { name: 'Try again' }).click();
    await expect(dialog.locator('[data-account="on"]')).toContainText('Ada Officer’s officer account');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Delete permanently' })).toBeEnabled();
  }
  await page.unrouteAll();
  await standIn(page, { noDetail: 'The account could not be read.' });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Remove…');
  const dialog = page.getByRole('dialog', { name: 'Remove Ada Seed' });
  await dialog.getByRole('button', { name: 'Try again' }).click();
  await expect(dialog.getByRole('button', { name: 'Remove', exact: true })).toBeEnabled();
});

test('When the answer is lost, the dialog says what happened', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const result = page.locator('[data-member-outcome]');
  const unsure = 'We couldn’t confirm it. Reload to check.';
  const api = await standIn(page);
  await page.goto('/members');

  // The server never got it, or may still be busy: nobody can tell.
  api.state.lose = 'before';
  await menu(page, 'Ada Seed', 'Remove…');
  let dialog = page.getByRole('dialog', { name: 'Remove Ada Seed' });
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(dialog.getByRole('alert')).toContainText(unsure);
  // It was done, and only the answer was lost.
  api.state.lose = 'after';
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(result).toContainText('Ada Seed is removed. Ada Officer’s officer account is off.');
  await result.getByRole('button', { name: 'Undo' }).click();
  await expect(result).toContainText('Ada Seed is a member again.');

  await menu(page, 'Ada Seed', 'Delete permanently…');
  dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
  api.state.lose = 'before';
  await dialog.getByLabel('Type “Ada Seed” to confirm').fill('Ada Seed');
  await dialog.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(dialog.getByRole('alert')).toContainText(unsure);
  api.state.lose = 'after';
  await dialog.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(result).toContainText('Ada Seed is permanently deleted. The connection dropped before the details came back: check Officers for an account that is still on.');
  await expect(row(page, 'm-ada')).toHaveCount(0);
});

test('A lost answer about a past removal goes by the list', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const old = { personId: 'm-old', name: null, removedAt: '2026-10-01T20:00:00.000Z', undoEndedAt: '2026-10-31T20:00:00.000Z', potentialAlum: false };
  const api = await standIn(page, { past: [old] });
  await page.goto('/members');
  await showRemoved(page);
  await menu(page, 'm-old', 'Delete permanently…');
  const dialog = page.getByRole('dialog', { name: 'Permanently delete m-old' });
  await expect(dialog).toContainText('Their name and emails are already erased here, so a guest, survey answer, host, waiting file or audit log entry that isn’t filed under them can’t be found or listed.');
  api.state.lose = 'before';
  await dialog.getByLabel('Type “m-old” to confirm').fill('m-old');
  await dialog.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(dialog.getByRole('alert')).toContainText('We couldn’t confirm it. Reload to check.');
  api.state.lose = 'after';
  await dialog.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(page.locator('[data-member-outcome]')).toContainText('m-old is permanently deleted.');
});

test('A changed list needs a new confirmation', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const visit = (name: string) => ({ eventId: name, eventName: name, startsAt: '2026-10-24T18:00:00-07:00', kind: 'guest', names: ['Ada Seed'], emails: ['ada.seed@uw.example'], otherName: false });
  const many = Array.from({ length: 20 }, (_, n) => visit(`Evening number ${n}`));
  const api = await standIn(page, { erased: [visit('Evening one'), ...many] });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Delete permanently…');
  const dialog = page.getByRole('dialog', { name: 'Permanently delete Ada Seed' });
  const go = dialog.getByRole('button', { name: 'Delete permanently' });
  const typed = dialog.getByLabel('Type “Ada Seed” to confirm');
  await typed.fill('Ada Seed');
  await expect(dialog).toContainText('Evening one');
  await scrollAll(dialog, 'end');
  api.state.erased = [visit('Evening two'), visit('Evening one'), ...many];
  await go.click();
  await expect(dialog.getByRole('alert')).toContainText(CHANGED);
  await expect(dialog.locator('[data-erased-visits]')).toContainText('Evening two');
  // It is said once, and the list starts at the top.
  await expect(dialog.getByRole('alert')).toHaveCount(1);
  await expect(dialog.getByText(/changed/)).toHaveCount(1);
  const start = () => dialog.evaluate((d) => Math.round(d.querySelector('#member-erased-head')!.getBoundingClientRect().top - d.querySelector('.drawer-body')!.getBoundingClientRect().top));
  await expect.poll(start).toBeLessThan(24);
  expect(await start()).toBeGreaterThanOrEqual(0);
  await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 0.9 });
  await expect(typed).toHaveValue('');
  await expect(go).toBeDisabled();
  // Any failure reads the list again.
  await typed.fill('Ada Seed');
  api.state.refuse = 'Cloudflare D1 did not answer.';
  api.state.erased = [visit('Evening three')];
  await go.click();
  await expect(dialog.locator('[data-erased-visits]')).toContainText('Evening three');
  await expect(dialog.getByRole('alert')).toHaveText('Cloudflare D1 did not answer. The list has changed. Check it, then confirm again.');
  await expect(typed).toHaveValue('');
  api.state.refuse = '';
  await typed.fill('Ada Seed');
  await go.click();
  await expect(page.locator('[data-member-outcome]')).toContainText('Ada Seed is permanently deleted.');
});

test('Needs review is read again after Remove and Delete', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const api = await standIn(page);
  await page.goto('/members');
  await expect(row(page, 'm-ada')).toBeVisible();
  await expect.poll(() => api.state.reviews).toBeGreaterThan(0);
  let before = api.state.reviews;
  await menu(page, 'Ada Seed', 'Remove…');
  await page.getByRole('dialog').getByRole('button', { name: 'Remove', exact: true }).click();
  await expect.poll(() => api.state.reviews).toBeGreaterThan(before);
  before = api.state.reviews;
  await menu(page, 'Bo Seed', 'Delete permanently…');
  await page.getByRole('dialog').getByLabel('Type “Bo Seed” to confirm').fill('Bo Seed');
  await page.getByRole('dialog').getByRole('button', { name: 'Delete permanently' }).click();
  await expect.poll(() => api.state.reviews).toBeGreaterThan(before);
});

test('Clearing a past member’s alum mark asks first, because the name goes', async ({ page }, info) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const api = await standIn(page, { past: [{ personId: 'm-old', name: 'Old Seed', removedAt: '2026-10-01T20:00:00.000Z', undoEndedAt: '2026-10-31T20:00:00.000Z', potentialAlum: true }] });
  await page.goto('/members');
  await showRemoved(page);
  await menu(page, 'Old Seed', 'Clear potential alum…');
  const dialog = page.getByRole('dialog', { name: 'Clear potential alum for Old Seed' });
  await expect(dialog).toContainText('Their name is kept only for this mark');
  await page.screenshot({ path: info.outputPath('clear-alum.png'), animations: 'disabled' });
  expect(await overflow(page)).toEqual([]);
  expect(api.calls).toEqual([]);
  await dialog.getByRole('button', { name: 'Clear the mark and erase the name' }).click();
  await expect(page.locator('[data-past-removal="m-old"]')).toContainText('Name erased');
  await expect(dialog).toHaveCount(0);
});

test('Remove promises to end Cloudflare access only when they have it', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  await standIn(page, { noAccess: true });
  await page.goto('/members');
  await menu(page, 'Ada Seed', 'Remove…');
  const line = page.getByRole('dialog', { name: 'Remove Ada Seed' }).locator('[data-account="on"]');
  await expect(line).toContainText('is turned off.');
  await expect(line).not.toContainText('Cloudflare');
});

test('An account that stays on is said before removing', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  await standIn(page);
  await page.goto('/members');
  await menu(page, 'Bo Seed', 'Remove…');
  const dialog = page.getByRole('dialog', { name: 'Remove Bo Seed' });
  await expect(dialog.locator('[data-account="shared"]')).toContainText('stays on: another member record uses the same email');
  await expect(dialog).not.toContainText('is turned off');
});

for (const theme of THEMES) {
  test(`Undo and Delete ask about a newer registration · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const api = await standIn(page, { again: true });
    await page.goto('/members');
    await showRemoved(page);
    await expect(row(page, 'm-bo')).toContainText('Registered again on 2026-12-12 · Undo until Jan 10, 2027');
    await menu(page, 'Bo Seed', 'Delete permanently…');
    const del = page.getByRole('dialog', { name: 'Permanently delete Bo Seed' });
    await del.getByLabel('Type “Bo Seed” to confirm').fill('Bo Seed');
    // The name alone isn't enough: the new registration goes too, and that has its own box.
    const both = del.getByLabel('They registered again on 2026-12-12. Delete that new registration too.');
    await expect(both).not.toBeChecked();
    await expect(del.getByRole('button', { name: 'Delete permanently' })).toBeDisabled();
    await both.check();
    await expect(del.getByRole('button', { name: 'Delete permanently' })).toBeEnabled();
    await page.screenshot({ path: info.outputPath(`delete-again-${theme}.png`), animations: 'disabled' });
    expect(await overflow(page)).toEqual([]);
    await del.getByRole('button', { name: 'Cancel' }).click();
    await menu(page, 'Bo Seed', 'Undo removal…');
    const undo = page.getByRole('dialog', { name: 'Undo removing Bo Seed' });
    await expect(undo).toContainText('The details from their new registration are kept.');
    await page.screenshot({ path: info.outputPath(`undo-again-${theme}.png`), animations: 'disabled' });
    expect(api.calls).toEqual([]);
    await undo.getByRole('button', { name: 'Undo and keep the new details' }).click();
    await expect(page.locator('[data-member-outcome]')).toContainText('is a member again, with the details from their new registration.');
    expect(api.bodies).toEqual([{ registeredAgain: true }]);
  });

  test(`Undo says that a former officer’s account stays off · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const off = 'Bo Officer’s officer account stays off, because they were made a former officer.';
    await standIn(page, { again: true, former: true });
    await page.goto('/members');
    await showRemoved(page);
    await menu(page, 'Bo Seed', 'Undo removal…');
    const undo = page.getByRole('dialog', { name: 'Undo removing Bo Seed' });
    await expect(undo).toContainText(off);
    await expect(undo).not.toContainText('so is an officer account');
    await page.screenshot({ path: info.outputPath(`undo-former-${theme}.png`), animations: 'disabled' });
    await undo.getByRole('button', { name: 'Undo and keep the new details' }).click();
    await expect(page.locator('[data-member-outcome]')).toContainText(off);
  });

  test(`An unfinished removal or undo says what to do · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const open = async (removal: object, again = false) => {
      await page.unrouteAll();
      const api = await standIn(page, { removal, again, unfinished: 1 });
      await page.goto('/members');
      await showRemoved(page);
      await expect(row(page, 'm-bo')).toBeVisible();
      return api;
    };
    for (const [name, removal, line, advice] of [
      ['back', { mismatch: 'back' }, 'Cloudflare has them again · Undo until', 'Undo the removal to bring them back here too.'],
      ['gone', { state: 'restored', mismatch: 'gone' }, 'Undo not finished', 'Undo it again to put back what is missing.'],
      ['removing', { state: 'removing' }, 'Removal not confirmed by Cloudflare', 'this closes by itself about 20 minutes after the last try.'],
    ] as const) {
      const api = await open(removal);
      await expect(row(page, 'm-bo')).toContainText(line);
      await page.getByRole('button', { name: 'Bo Seed', exact: true }).click();
      const drawer = page.locator('#member-detail[open]');
      await expect(drawer).toContainText(advice);
      await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== 'running'));
      await page.screenshot({ path: info.outputPath(`${name}-${theme}.png`), animations: 'disabled' });
      await drawer.getByRole('button', { name: 'More actions for Bo Seed' }).click();
      await drawer.getByRole('menuitem', { name: 'Undo removal' }).click();
      await expect(page.locator('[data-member-outcome]')).toContainText('Bo Seed is a member again.');
      expect(api.calls).toEqual(['POST restore']);
    }
    // Never confirmed, and they registered again since: Remove asks about that too.
    const api = await open({ state: 'removing' }, true);
    await expect(row(page, 'm-bo')).toContainText('Registered again on 2026-12-12 · Removal not confirmed by Cloudflare');
    await menu(page, 'Bo Seed', 'Remove again…');
    const dialog = page.getByRole('dialog', { name: 'Remove Bo Seed' });
    const both = dialog.getByLabel('They registered again on 2026-12-12. Remove that new registration too.');
    await expect(dialog.getByRole('button', { name: 'Remove', exact: true })).toBeDisabled();
    await both.check();
    await page.screenshot({ path: info.outputPath(`remove-again-${theme}.png`), animations: 'disabled' });
    expect(await overflow(page)).toEqual([]);
    await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
    await expect(page.locator('[data-member-outcome]')).toContainText('Bo Seed is removed.');
    expect(api.bodies).toEqual([{ registeredAgain: true }]);
  });

  test(`A removal past its 30 days can still be deleted · ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
    await useTheme(page, theme);
    await devLoginOwner(page);
    const past = { personId: 'm-old', name: null, removedAt: '2026-10-01T20:00:00.000Z', undoEndedAt: '2026-10-31T20:00:00.000Z', potentialAlum: false };
    const api = await standIn(page, { past: [past], unfinished: 1 });
    await page.goto('/members');
    // An unfinished removal is pointed out on the directory, with the way to it.
    const reminder = page.locator('[data-unfinished-removals]');
    await expect(reminder).toContainText('A removal or its undo isn’t finished');
    await reminder.getByRole('button', { name: 'Show removed' }).click();
    const old = page.locator('[data-past-removal="m-old"]');
    await expect(old).toContainText('Name erased');
    await expect(old).toContainText('Undo ended Oct 31, 2026');
    await expect(page.locator('.members-past')).toContainText('Delete finds them only if the same email was already on an event when the 30 days ended, and the guest has their name or none.');
    await old.scrollIntoViewIfNeeded();
    await page.screenshot({ path: info.outputPath(`past-${theme}.png`), animations: 'disabled' });
    expect(await overflow(page)).toEqual([]);
    await menu(page, 'm-old', 'Delete permanently…');
    const dialog = page.getByRole('dialog', { name: 'Permanently delete m-old' });
    await dialog.getByLabel('Type “m-old” to confirm').fill('m-old');
    await dialog.getByRole('button', { name: 'Delete permanently' }).click();
    await expect(page.locator('[data-member-outcome]')).toContainText('m-old is permanently deleted.');
    await expect(old).toHaveCount(0);
    expect(api.bodies).toEqual([{ confirmName: 'm-old', fingerprint: 'list of 0' }]);
  });
}

test('Potential alum is marked and cleared from the row and the drawer', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  await standIn(page);
  await page.goto('/members');
  await menu(page, 'Bo Seed', 'Mark as potential alum');
  await expect(row(page, 'm-bo')).toContainText('Potential alum');
  await page.getByRole('button', { name: 'Bo Seed', exact: true }).click();
  const drawer = page.locator('#member-detail[open]');
  await expect(drawer.locator('.person-chips')).toContainText('Potential alum');
  await drawer.getByRole('button', { name: 'More actions for Bo Seed' }).click();
  await drawer.getByRole('menuitem', { name: 'Clear potential alum' }).click();
  // A saved mark keeps the drawer open and updates it in place.
  await expect(drawer.locator('.person-chips')).not.toContainText('Potential alum');
  await expect(drawer).toBeVisible();
});

test('Officers without the permissions see no member actions', async ({ page }) => {
  await devLogin(page, 'officer');
  await standIn(page);
  await page.goto('/members');
  await expect(row(page, 'm-ada')).toBeVisible();
  await expect(page.getByRole('button', { name: /^Actions for/ })).toHaveCount(0);
  await expect(page.getByLabel('Show removed')).toHaveCount(0);
  await page.getByRole('button', { name: 'Ada Seed', exact: true }).click();
  await expect(page.locator('#member-detail[open]').getByRole('button', { name: /^More actions/ })).toHaveCount(0);
});
