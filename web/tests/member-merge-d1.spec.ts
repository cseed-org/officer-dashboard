import { expect, test, type Locator, type Page, type TestInfo } from '@playwright/test';
import type { z } from 'zod';
import { MemberMergeFound, MemberMergePreview, MemberMergeUndoPreview, MemberMergedResponse, MemberMergeUndoneResponse } from '../src/lib/contracts';
import { devLoginSkipTour, discordId, isPhone, makeEvent, openFold, overflow, THEMES } from './helpers';
import type { fakeD1 } from './fake-d1';

/**
 * Merging two member records against the real server: from Needs review and from a profile, refused,
 * unanswered, and without the right. Only Cloudflare D1 is a stand-in. Runs with compose.e2e-d1.yaml
 * and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
/** The accounts a test made. They stay in the database, so afterwards none has a member's email. */
let made: string[] = [];
test.beforeEach(async () => {
  made = [];
  d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterEach(async ({ page }) => {
  // Whatever became of a merge, the next test starts without one.
  d1.state.silent = d1.state.refuse = '';
  if (made.length) await devLoginSkipTour(page, 'owner');
  for (const id of made) {
    const { link } = await (await page.request.get(`/api/people/officer-links/current?userId=${id}`)).json();
    if (link) expect((await page.request.post('/api/people/officer-links/unlink', { data: { userId: id, revision: link.revision } })).ok()).toBe(true);
    const r = await page.request.patch(`/api/admin/users/${id}`, { data: { active: false, name: 'Gone', schoolEmail: `gone-${id}@uw.example`, personalEmail: null } });
    expect(r.ok(), await r.text()).toBe(true);
  }
  await d1.close();
});

/** Reads D1. The stand-in has no analytics, so the answer is 502 although D1 was read. */
const sync = (page: Page) => page.evaluate(async () => void (await fetch('/api/cloudflare/sync', { method: 'POST' })));
const stampOf = (info: TestInfo) => `${info.project.name}${Date.now().toString(36)}`;
const rows = (page: Page) => page.locator('[data-duplicates] .guest-review-row');
const toast = (page: Page) => page.locator('.toast');
const shot = (at: Locator, info: TestInfo, name: string) => at.screenshot({ path: info.outputPath(`${name}-${info.project.name}.png`), animations: 'disabled' });
/** As the page sets it before it draws; the page stays as it is. The last one is dark, so put light back. */
const inTheme = (page: Page, theme: string) => page.evaluate((t) => Object.assign(document.documentElement.dataset, { theme: t }), theme);
const pick = (dialog: Locator, field: string, value: string) => dialog.getByRole('radio', { name: `${field}: ${value}` });
/** An answer has everything the contract says, and nothing else. */
function fits(schema: z.ZodType, answer: unknown) {
  expect(schema.parse(answer)).toEqual(answer);
}
const answerTo = (page: Page, path: RegExp, method: string) => page.waitForResponse((r) => path.test(new URL(r.url()).pathname) && r.request().method() === method);

/** Rowan registered twice, with one name and different emails. The older record has an event. */
async function rowan(page: Page, info: TestInfo) {
  const s = stampOf(info);
  const [older, newer] = [`rowan-old-${s}`, `rowan-new-${s}`];
  d1.save(older, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2025-10-03', uw_email: `rowan-${s}@uw.example`, major: 'Informatics', grad_year: '2027', campus: 'Seattle' });
  d1.save(newer, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2026-09-20', uw_email: `sampleton-${s}@uw.example`, personal_email: `r-${s}@example.com`, major: 'Design', pronouns: 'they/them', campus: 'Seattle' });
  d1.form(older, `f-old-${s}`);
  d1.form(newer, `f-new-${s}`);
  await sync(page);
  return { s, older, newer };
}
async function officer(page: Page, name: string, schoolEmail: string, personalEmail: string | null = null) {
  const r = await page.request.post('/api/admin/users', { data: { discordId: discordId(), name, title: 'VP Events', subteamIds: ['team-events'], schoolEmail, personalEmail } });
  expect(r.ok(), await r.text()).toBe(true);
  const id = (await r.json()).user.id as string;
  made.push(id);
  return id;
}
/** Imports the guests of one event, as Luma exports them. The same guest ID again is the same guest. They stay in the database, so they have a name that no member of another test has. */
const importGuests = (page: Page, event: string, name: string, guests: string[][]) =>
  page.evaluate(
    async ({ event, name, rows }) => {
      const body = new FormData();
      for (const [k, v] of Object.entries({ kind: 'luma_guests', lumaEventId: event, eventName: name, eventStartsAt: '2026-10-08T18:00:00-07:00' })) body.append(k, v);
      body.append('file', new File([`api_id,name,email,approval_status,checked_in_at\n${rows}`], 'guests.csv', { type: 'text/csv' }));
      const res = await fetch('/api/events/import', { method: 'POST', body });
      if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
    },
    { event, name, rows: guests.map(([id, email]) => `${id},Guest ${id},${email},approved,2026-10-09T01:05:00Z\n`).join('') },
  );
const dialogOf = (page: Page, name: string) => page.getByRole('dialog', { name });
async function compare(page: Page) {
  await page.goto('/members');
  await page.getByRole('button', { name: /^Compare and merge: Rowan.* and Rowan/ }).click();
  const dialog = dialogOf(page, 'Compare and merge');
  await expect(dialog.getByRole('radiogroup')).toBeVisible();
  return dialog;
}
async function reviewIt(page: Page) {
  await dialogOf(page, 'Compare and merge').getByRole('button', { name: 'Review the merge' }).click();
  const review = dialogOf(page, 'Review the merge');
  await expect(review).toBeVisible();
  return review;
}

test('a pair is compared, reviewed, merged, and undone', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  await page.goto('/members');
  await expect(rows(page).getByRole('button')).toHaveText(['Compare and merge', 'Not the same person']);
  const open = page.getByRole('button', { name: /^Compare and merge: Rowan/ });
  await open.press('Enter');
  let dialog = dialogOf(page, 'Compare and merge');
  await expect(dialog.getByRole('heading', { name: 'Compare and merge' })).toBeFocused();
  // The one who joined first is suggested, with what it has.
  await expect(dialog.getByRole('radio', { name: new RegExp(older) })).toBeChecked();
  await expect(pick(dialog, 'Major', 'Informatics')).toBeChecked();
  await expect(pick(dialog, 'Personal email', `r-${s}@example.com`)).toBeChecked();
  await expect(pick(dialog, 'Personal email', 'not provided')).not.toBeChecked();
  await expect(dialog.getByRole('button', { name: /The same on both/ })).toContainText('3');
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(dialog.locator('.dialog-inner'), info, `compare-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(open).toBeFocused();

  dialog = await compare(page);
  await pick(dialog, 'Major', 'Design').press('Space');
  const seen = answerTo(page, /\/merge\/preview$/, 'POST');
  await dialog.getByRole('button', { name: 'Review the merge' }).press('Enter');
  fits(MemberMergePreview, await (await seen).json());
  const review = dialogOf(page, 'Review the merge');
  await expect(review.getByRole('heading', { name: 'Review the merge' })).toBeFocused();
  await expect(review.locator('.merge-final')).toContainText('Design · from the extra record');
  await expect(review.locator('.merge-final')).toContainText('Oct 3, 2025');
  await expect(review).toContainText(`sampleton-${s}@uw.example still counts as theirs at later check-ins.`);
  await expect(review).toContainText('1 sign-up form.');
  await expect(review).toContainText('unless somebody edits the name, the join date or a detail that this merge changed, or their sign-up forms together grow past 2 MB. Putting');
  await expect(review).not.toContainText('former officer');
  const confirm = review.getByRole('button', { name: 'Merge members' });
  if (isPhone(page)) {
    // Nobody gets to the button without passing what moves.
    await expect(confirm).not.toBeInViewport();
    await confirm.scrollIntoViewIfNeeded();
    await shot(review.locator('.dialog-inner'), info, 'review-end');
    await review.getByRole('heading', { name: 'Review the merge' }).scrollIntoViewIfNeeded();
  } else await expect(confirm).toBeInViewport({ ratio: 1 });
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(review.locator('.dialog-inner'), info, `review-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  // Back keeps what was picked.
  await review.getByRole('button', { name: 'Back' }).click();
  await expect(pick(dialogOf(page, 'Compare and merge'), 'Major', 'Design')).toBeChecked();
  await reviewIt(page);
  const done = answerTo(page, /\/merge$/, 'POST');
  await review.getByRole('button', { name: 'Merge members' }).press('Enter');
  fits(MemberMergedResponse, await (await done).json());
  await expect(toast(page)).toContainText('The two records of Rowan Sampleton are one member now. 1 sign-up form moved here. You can undo this until');
  await expect(rows(page)).toHaveCount(0);
  expect([d1.value(older, 'major'), d1.value(newer, 'major')]).toEqual(['Design', undefined]);

  // The old address leads to the member they are now.
  await page.goto(`/members/${newer}`);
  await expect(page).toHaveURL(new RegExp(`/members/${older}$`));
  await page.getByRole('button', { name: 'Actions for Rowan Sampleton' }).click();
  await expect(page.getByRole('menuitem', { name: /^Merge with… \(undo the last merge first\)/ })).toHaveAttribute('aria-disabled', 'true');
  await page.keyboard.press('Escape');

  // The list offers the same undo in its message.
  await openFold(page.locator('.profile'), /^About/);
  const record = page.locator(`[data-merged-record="${newer}"]`);
  await expect(record).toContainText(/Merged .+ by .+ · Undo until/);
  await shot(page.locator('.profile .fold').first(), info, 'about');
  const looked = answerTo(page, /\/merge\/undo$/, 'GET');
  await record.getByRole('button', { name: 'Undo the merge with Rowan Sampleton' }).press('Enter');
  fits(MemberMergeUndoPreview, await (await looked).json());
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo.getByRole('heading', { name: 'Undo this merge?' })).toBeFocused();
  await expect(undo).toContainText('Back to the other record: 1 sign-up form.');
  await expect(undo).not.toContainText('What can’t go back as it was');
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(undo.locator('.dialog-inner'), info, `undo-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  const undone = answerTo(page, /\/merge\/undo$/, 'POST');
  await undo.getByRole('button', { name: 'Undo the merge' }).press('Enter');
  fits(MemberMergeUndoneResponse, await (await undone).json());
  const said = page.getByRole('status').filter({ hasText: 'are separate again' });
  await expect(said).toBeFocused();
  await expect(said.getByRole('link', { name: 'Open Rowan Sampleton’s profile' })).toHaveAttribute('href', `/members/${newer}`);
  expect([d1.value(older, 'major'), d1.value(newer, 'major')]).toEqual(['Informatics', 'Design']);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(1);
});

test('the undo in the message, what can’t go back, and an undo that is refused', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { older, newer } = await rowan(page, info);
  await compare(page);
  await (await reviewIt(page)).getByRole('button', { name: 'Merge members' }).click();
  await toast(page).getByRole('button', { name: 'Undo' }).click();
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo).toContainText('Back to the other record');
  // Meanwhile somebody edits what came with the merge.
  d1.save(older, { personal_email: 'newer@example.com' });
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(undo.getByRole('alert').first()).toContainText('It is about: personal email.');
  await expect(undo.getByRole('button', { name: 'Undo the merge' })).toHaveCount(0);
  await shot(undo.locator('.dialog-inner'), info, 'undo-refused');
  expect(d1.value(newer, 'major')).toBe(undefined);
  await undo.getByRole('button', { name: 'Close' }).click();
  await expect(undo).toHaveCount(0);

  // Delete names the record that goes along.
  await page.goto(`/members/${older}`);
  await page.getByRole('button', { name: 'Actions for Rowan Sampleton' }).click();
  await page.getByRole('menuitem', { name: 'Delete permanently…' }).click();
  const del = page.getByRole('dialog', { name: /^Permanently delete/ });
  await expect(del.locator('[data-erased-merged]')).toContainText('Delete also erases the record that was merged into this one (Rowan Sampleton), with its history. The merge can’t be undone after that.');
  await expect(del).toContainText('This can’t be undone.');
  await expect(del).not.toContainText('use Remove instead');
  await shot(del.locator('.dialog-inner'), info, 'delete');
});

test('editing the potential alum mark of a merged member asks first', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { older, newer } = await rowan(page, info);
  for (const [id, note] of [[older, 'moved away'], [newer, 'graduated early']])
    expect((await page.request.put(`/api/members/${id}/potential-alum`, { data: { note } })).ok()).toBe(true);
  await compare(page);
  const review = await reviewIt(page);
  await expect(review).toContainText(/The potential alum mark\. Its note will be: “moved away\s+graduated early”/);
  await expect(review).toContainText('or the potential alum mark');
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(toast(page)).toContainText('are one member now');
  await page.goto(`/members/${older}`);
  const clear = async () => {
    await page.getByRole('button', { name: 'Actions for Rowan Sampleton' }).click();
    await page.getByRole('menuitem', { name: 'Clear potential alum' }).click();
  };
  await expect(page.locator('[data-profile-chips]')).toContainText('Potential alum');
  // When that can't be looked up, the mark stays.
  await page.route(`**/api/people/${older}`, (route) => route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Something went wrong' } } }));
  await clear();
  await expect(page.locator('.members-outcome')).toContainText('Something went wrong');
  await page.unroute(`**/api/people/${older}`);
  await page.reload();
  await expect(page.locator('[data-profile-chips]')).toContainText('Potential alum');
  await clear();
  const ask = dialogOf(page, 'Change the potential alum mark?');
  await expect(ask).toContainText('the merge can never be undone');
  await shot(ask.locator('.dialog-inner'), info, 'alum');
  await ask.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.locator('[data-profile-chips]')).toContainText('Potential alum');
  await clear();
  await ask.getByRole('button', { name: 'Change it anyway' }).click();
  await expect(page.locator('[data-profile-chips]')).not.toContainText('Potential alum');
  await openFold(page.locator('.profile'), /^About/);
  await page.locator(`[data-merged-record="${newer}"]`).getByRole('button').click();
  await expect(dialogOf(page, 'Undo this merge?').getByRole('alert')).toContainText('alum mark was changed since the merge');
});

test('"Merge with…" on a profile, where the other record stays', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  await page.goto(`/members/${older}`);
  const menu = page.getByRole('button', { name: 'Actions for Rowan Sampleton' });
  await menu.click();
  await page.getByRole('menuitem', { name: 'Merge with…' }).click();
  const choose = dialogOf(page, 'Merge with another member');
  await expect(choose.getByRole('button', { name: 'Compare' })).toBeDisabled();
  await choose.getByRole('combobox').fill(`rowan-${s}`);
  await choose.getByRole('option').first().click();
  await expect(choose.getByRole('alert')).toHaveText('This is the same record. Choose another one.');
  await choose.getByRole('button', { name: 'Clear' }).click();
  await choose.getByRole('combobox').fill(`sampleton-${s}`);
  await choose.getByRole('option').first().click();
  await shot(choose.locator('.dialog-inner'), info, 'choose');
  await choose.getByRole('button', { name: 'Compare' }).click();
  const dialog = dialogOf(page, 'Compare and merge');
  await dialog.getByRole('radio', { name: new RegExp(newer) }).check();
  await expect(pick(dialog, 'Major', 'Design')).toBeChecked();
  await expect(pick(dialog, 'Graduation year', '2027')).toBeChecked();
  const review = await reviewIt(page);
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(page).toHaveURL(new RegExp(`/members/${newer}$`));
  const said = page.getByRole('status').filter({ hasText: 'are one member now' });
  await expect(said).toBeFocused();
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(page.locator('.profile'), info, `merged-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
});

test('what changed since the review is shown before it can be merged', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  await compare(page);
  const review = await reviewIt(page);
  // Somebody gives the extra record another form meanwhile.
  d1.form(newer, `f-late-${s}`);
  await sync(page);
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toContainText('changed since you looked');
  const again = review.getByText('Read all of it again first.');
  if (isPhone(page)) {
    await expect(review.getByRole('heading', { name: 'Review the merge' })).toBeFocused();
    await expect(again).toBeInViewport();
    await expect(review.getByRole('button', { name: 'Merge members' })).not.toBeInViewport();
  } else {
    await expect(review.getByRole('alert')).toBeFocused();
    await expect(again).toBeHidden();
  }
  await expect(review).toContainText('2 sign-up forms.');
  await shot(review.locator('.dialog-inner'), info, 'changed');
  expect(d1.value(newer, 'major')).toBe('Design');
  // Now D1 has something the directory hasn't read: this can't be merged as it is.
  d1.save(newer, { major: 'Art' });
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toContainText('since the last sync');
  await expect(review.getByRole('button', { name: 'Merge members' })).toHaveCount(0);
  await shot(review.locator('.dialog-inner'), info, 'refused');
  await review.getByRole('button', { name: 'Close' }).click();
  await expect(rows(page)).toHaveCount(1);
  expect(d1.value(older, 'major')).toBe('Informatics');
});

test('a merge that Cloudflare never confirms', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { older, newer } = await rowan(page, info);
  await compare(page);
  const review = await reviewIt(page);
  // The answer to the first statement that writes is lost, and so is every look after it.
  d1.state.silent = 'json_extract(';
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toContainText('Cloudflare hasn\'t confirmed this yet', { timeout: 60_000 });
  await expect(review.getByRole('button', { name: 'Merge members' })).toHaveCount(0);
  await shot(review.locator('.dialog-inner'), info, 'unconfirmed');
  await review.getByRole('button', { name: 'Close' }).click();
  for (const id of [older, newer]) {
    await page.goto(`/members/${id}`);
    const notice = page.locator('[data-merge-unsettled]');
    await expect(notice).toContainText('Cloudflare hasn’t confirmed the merge with the record of Rowan Sampleton');
    await expect(page.locator('[data-profile-chips]')).toContainText('Merge not confirmed');
    await expect(page.getByRole('button', { name: 'Actions for Rowan Sampleton' })).toHaveCount(0);
  }
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(page.locator('.profile'), info, `unsettled-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  // Cloudflare answers again: the next sync finds the merge and finishes it.
  // An attempt that nobody answered may still run for a while, so it looks only when that is over.
  Object.assign(d1.state, { silent: '', ahead: 3600 });
  await sync(page);
  await page.getByRole('button', { name: 'Reload' }).click();
  await expect(page.locator('[data-merge-unsettled]')).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`/members/${older}$`));
});

test('a merge that stopped half way: what was found, what is in the way, and looking again', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  let dialog = await compare(page);
  await pick(dialog, 'Major', 'Design').press('Space');
  const review = await reviewIt(page);
  d1.state.silent = 'json_extract(';
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toContainText('It may be done, partly done or not done');
  // Before anybody looks, the record is edited in Cloudflare and a form comes in.
  Object.assign(d1.state, { silent: '', ahead: 3600 });
  d1.save(older, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2025-10-03', major: 'Economics', demographics: 'nobody sees this' });
  d1.form(older, `f-late-${s}`);
  await sync(page);
  await page.goto('/members');
  const list = page.locator('[data-stuck-merges]');
  await expect(list).toContainText('can’t finish without a person');
  await shot(list, info, 'stuck-list');
  await list.getByRole('link', { name: 'Rowan Sampleton' }).click();
  await expect(page).toHaveURL(new RegExp(`/members/${older}$`));
  await expect(page.locator('[data-merge-unsettled]')).toContainText('stopped half way');
  await shot(page.locator('[data-merge-unsettled]'), info, 'stuck-profile');

  const open = page.getByRole('button', { name: 'See what was found' });
  const seen = answerTo(page, /\/merge\/found$/, 'GET');
  await open.press('Enter');
  const found = MemberMergeFound.parse(await (await seen).json());
  dialog = dialogOf(page, 'What was found of the merge');
  await expect(dialog).toContainText('isn’t from before, during or after it');
  await expect(dialog.getByRole('link', { name: 'Steps for someone with access' })).toBeVisible();
  await expect(dialog).not.toContainText('Economics');
  await expect(dialog).not.toContainText('nobody sees this');
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(dialog.locator('.dialog-inner'), info, `stuck-found-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  await dialog.getByRole('button', { name: 'Look again' }).press('Enter');
  await expect(dialog.getByRole('alert')).toBeFocused();
  await expect(dialog.getByRole('alert')).toContainText('it still can’t be settled');
  await dialog.getByRole('button', { name: 'Close' }).click();

  // What is in the way, as the server says it when D1 is done and the dashboard can't follow.
  const vera = { id: 'vera', name: 'Vera Lane' };
  await page.route('**/merge/found', (r) => r.fulfill({ json: MemberMergeFound.parse({
    ...found, stands: 'end',
    inTheWay: [{ kind: 'address', name: `sampleton-${s}@uw.example`, person: vera }, { kind: 'officer', name: 'Ro Sample', person: vera }, { kind: 'visit', name: `sampleton-${s}@uw.example`, person: vera }],
  }) }));
  await open.click();
  await expect(dialog).toContainText('Settle what is in the way, then look again');
  await expect(dialog.getByRole('listitem').first()).toContainText('Take it off Vera Lane’s record, not off these two.');
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(dialog.locator('.dialog-inner'), info, `stuck-way-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  await dialog.getByRole('button', { name: 'Close' }).click();
  await page.unroute('**/merge/found');

  // The structure changed when Cloudflare was half way, and changed back. The reason is worded as cfsync/merge.go saves it.
  await page.route('**/merge/found', async (r) => {
    const real = MemberMergeFound.parse(await (await r.fetch()).json());
    await r.fulfill({ json: { ...real, stands: 'step', inTheWay: [{ kind: 'other', name: 'the structure of the membership database was changed', person: null }] } });
  });
  await open.click();
  await expect(dialog).toContainText('Nothing is in the way that the dashboard can name. Look again. If it stays, the last look said: the structure of the membership database was changed.');
  await expect(dialog.getByRole('listitem')).toHaveCount(0);
  await shot(dialog.locator('.dialog-inner'), info, 'stuck-other');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await page.unroute('**/merge/found');

  // Put right in Cloudflare, it finishes.
  d1.save(older, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2025-10-03', major: 'Design', demographics: null });
  await open.click();
  await expect(dialog).toContainText('Cloudflare has finished the merge. Look again to finish it here too.');
  await dialog.getByRole('button', { name: 'Look again' }).click();
  await expect(page.getByText('The merge is finished: the two records are one member now.')).toBeVisible();
  await expect(page.locator('[data-merge-unsettled]')).toHaveCount(0);
  await expect(page.locator(`[data-merged-record="${newer}"]`)).toHaveCount(1); // in a closed list
});

test('an officer’s account and an owner’s, and people without the right', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, newer } = await rowan(page, info);
  const account = await officer(page, 'Rowan Sampleton', `sampleton-${s}@uw.example`);
  await makeEvent(page, { name: `agent-e2e merge ${s}`, hostUserId: account, hostOfficerIds: [account], status: 'published' });
  const dialog = await compare(page);
  await expect(dialog.locator('.choice').filter({ hasText: newer })).toContainText('1 event · officer account');
  const review = await reviewIt(page);
  await expect(review).toContainText('The officer account of Rowan Sampleton');
  await expect(review.getByRole('button', { name: 'Merge members' })).toBeEnabled();
  if (!isPhone(page)) await shot(review.locator('.dialog-inner'), info, 'account');
  // What the server says to somebody who may not: no button to merge.
  for (const [needs, words] of [['deactivate_accounts', 'needs the Deactivate accounts permission'], ['owner', 'only an owner can merge these two']] as const) {
    await page.route('**/merge/preview', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), needs } });
    });
    await review.getByRole('button', { name: 'Back' }).click();
    await reviewIt(page);
    await expect(review.locator('.notice')).toContainText(words);
    await expect(review.getByRole('button', { name: 'Merge members' })).toHaveCount(0);
    await page.unroute('**/merge/preview');
  }

  // Any officer sees the pair, but not a button.
  await devLoginSkipTour(page, 'officer');
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).getByRole('button')).toHaveCount(0);
  await page.goto(`/members/${newer}`);
  await expect(page.locator('[data-profile-chips]')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Actions for Rowan Sampleton' })).toHaveCount(0);
  const refused = await page.request.post(`/api/members/${newer}/merge/preview`, { data: { extraId: 'x', take: [] } });
  expect(refused.status()).toBe(403);
  await openFold(page.locator('.profile'), /^About/);
});

test('several officer accounts, a paused link and answers about a third record go along and come back', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  // One account has an email of each record, so until the merge it is nobody's.
  const both = await officer(page, 'Rowan Sampleton', `rowan-${s}@uw.example`, `sampleton-${s}@uw.example`);
  const link = async (userId: string) => {
    const seen = await (await page.request.get(`/api/people/officer-links/preview?userId=${userId}&memberId=${newer}`)).json();
    const r = await page.request.post('/api/people/officer-links', { data: { userId, memberId: newer, fingerprint: seen.fingerprint } });
    expect(r.ok(), await r.text()).toBe(true);
  };
  const linkOf = async (userId: string) => (await (await page.request.get(`/api/people/officer-links/current?userId=${userId}`)).json()).link;
  const stale = await officer(page, 'Devon Mockley', `devon-${s}@uw.example`);
  await link(stale);
  // The record registered again, so that link waits. The next one is made after it.
  d1.save(newer, { join_date: '2026-10-01' });
  // Both answers are about the same third record, so after the merge they are one.
  const third = `rowan-third-${s}`;
  d1.save(third, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2026-11-20', uw_email: `third-${s}@uw.example` });
  await sync(page);
  const linked = await officer(page, 'Casey Placeholder', `casey-${s}@uw.example`);
  await link(linked);
  const pairs = async () => (await (await page.request.get('/api/people/duplicates')).json()).items as { fingerprint: string; people: { id: string }[] }[];
  for (const pair of (await pairs()).filter((p) => p.people.some((x) => x.id === third))) {
    const r = await page.request.post('/api/people/duplicates/dismiss', { data: { personIds: pair.people.map((x) => x.id), fingerprint: pair.fingerprint } });
    expect(r.ok(), await r.text()).toBe(true);
  }
  expect(await pairs()).toHaveLength(1);
  const links = async () => (await Promise.all([stale, linked].map(linkOf))).map((l) => [l.memberId, l.paused]);
  expect(await links()).toEqual([[newer, 'registered_again'], [newer, null]]);

  await compare(page);
  const review = await reviewIt(page);
  await expect(review).toContainText('2 links to an officer account.');
  await expect(review).toContainText('The officer account of Rowan Sampleton');
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(toast(page)).toContainText('are one member now');
  expect(await links()).toEqual([[older, 'registered_again'], [older, null]]);
  expect(await pairs()).toHaveLength(0);
  const officers = async (id: string) => (await (await page.request.get(`/api/people/${id}`)).json()).officers.map((o: { id: string }) => o.id).sort();
  expect(await officers(older)).toEqual([both, linked].sort());

  await page.goto(`/members/${older}`);
  await expect(page.locator('[data-profile-chips]')).toBeVisible();
  await openFold(page.locator('.profile'), /^About/);
  await page.locator(`[data-merged-record="${newer}"]`).getByRole('button').click();
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo).toContainText('1 sign-up form and 2 officer links.');
  await expect(undo).not.toContainText('What can’t go back as it was');
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'are separate again' })).toBeVisible();
  expect(await links()).toEqual([[newer, 'registered_again'], [newer, null]]);
  expect([await officers(older), await officers(newer)]).toEqual([[], [linked]]);
  // Both answers about the third record hold again, so only the two are a question.
  expect((await pairs()).map((p) => p.people.map((x) => x.id).sort())).toEqual([[newer, older].sort()]);
});

test('a detail that changed while the values were chosen is to be chosen again', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, newer } = await rowan(page, info);
  const dialog = await compare(page);
  await pick(dialog, 'Major', 'Design').check();
  d1.save(newer, { cs_email: `rowan-${s}@cs.example` });
  await sync(page);
  await dialog.getByRole('button', { name: 'Review the merge' }).click();
  await expect(dialog.getByRole('alert')).toHaveText('One of the records changed. Check the values again.');
  await expect(dialog.getByRole('alert')).toBeFocused();
  await expect(pick(dialog, 'CS email', `rowan-${s}@cs.example`)).toBeChecked();
  await expect(pick(dialog, 'Major', 'Design')).toBeChecked();
  await shot(dialog.locator('.dialog-inner'), info, 'values-changed');
  const review = await reviewIt(page);
  await expect(review.locator('.merge-final')).toContainText(`rowan-${s}@cs.example · from the extra record`);
  await expect(review.getByRole('alert')).toHaveCount(0);
});

const UNSURE = 'We couldn’t confirm it. It may still be running. Close this and look at the member in a few minutes.';

test('the connection drops during the merge', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { older, newer } = await rowan(page, info);
  await compare(page);
  const review = await reviewIt(page);
  // The merge never arrives, and nothing else does either.
  await page.route('**/merge{,/preview}', (route) => route.abort());
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toHaveText(UNSURE);
  await expect(review.getByRole('alert')).toBeFocused();
  await expect(review.getByRole('button', { name: 'Merge members' })).toHaveCount(0);
  await shot(review.locator('.dialog-inner'), info, 'merge-lost');
  await page.unroute('**/merge{,/preview}');
  await review.getByRole('button', { name: 'Close' }).click();
  await expect(rows(page)).toHaveCount(1);

  // It is made, and only its answer is lost.
  await compare(page);
  await reviewIt(page);
  await page.route('**/merge', async (route) => {
    await route.fetch();
    await route.abort();
  });
  await review.getByRole('button', { name: 'Merge members' }).click();
  await expect(review.getByRole('alert')).toContainText('already merged');
  expect(d1.value(newer, 'major')).toBe(undefined);
  await review.getByRole('button', { name: 'Close' }).click();
  await expect(rows(page)).toHaveCount(0);

  // The same for its undo: first nothing arrives, then only the answer is lost.
  await page.goto(`/members/${older}`);
  await expect(page.locator('[data-profile-chips]')).toBeVisible();
  await openFold(page.locator('.profile'), /^About/);
  const record = page.locator(`[data-merged-record="${newer}"]`).getByRole('button');
  await record.click();
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo).toContainText('Back to the other record');
  await page.route('**/merge/undo', (route) => route.abort());
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(undo.getByRole('alert')).toHaveText(UNSURE);
  await expect(undo.getByRole('alert')).toBeFocused();
  await expect(undo.getByRole('button')).toHaveText(['Close']);
  await shot(undo.locator('.dialog-inner'), info, 'undo-lost');
  await page.unroute('**/merge/undo');
  await undo.getByRole('button', { name: 'Close' }).click();
  await record.click();
  await expect(undo).toContainText('Back to the other record');
  await page.route('**/merge/undo', async (route) => {
    if (route.request().method() === 'GET') return route.continue();
    await route.fetch();
    await route.abort();
  });
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'are separate again' })).toBeVisible();
  expect(d1.value(newer, 'major')).toBe('Design');
});

test('an undo that Cloudflare never confirms says one thing only', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { older, newer } = await rowan(page, info);
  await compare(page);
  await (await reviewIt(page)).getByRole('button', { name: 'Merge members' }).click();
  await toast(page).getByRole('button', { name: 'Undo' }).click();
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo).toContainText('Back to the other record');
  d1.state.silent = 'json_extract(';
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(undo.getByRole('alert')).toContainText('It may be done, partly done or not done');
  await expect(undo).not.toContainText('Nothing was changed');
  await expect(undo.getByRole('button')).toHaveText(['Close']);
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(undo.locator('.dialog-inner'), info, `undo-unconfirmed-${theme}`);
  }
  await undo.getByRole('button', { name: 'Close' }).click();
  await page.goto(`/members/${older}`);
  await expect(page.locator('[data-profile-chips]')).toContainText('Undo not confirmed');
  Object.assign(d1.state, { silent: '', ahead: 3600 });
  await sync(page);
  await page.getByRole('button', { name: 'Reload' }).click();
  await expect(page.locator('[data-merge-unsettled]')).toHaveCount(0);
  expect(d1.value(newer, 'major')).toBe('Design');
});

test('emails of somebody else, a guest’s visit, and visits that an undo can’t tell apart', async ({ page }, info) => {
  await devLoginSkipTour(page, 'owner');
  const { s, older, newer } = await rowan(page, info);
  const [home, cs] = [`home-${s}@example.com`, `rs-${s}@cs.example`];
  d1.save(older, { join_date: '2025-10-03 09:00:00', personal_email: home });
  d1.save(newer, { join_date: '2025-10-03 14:30:00', personal_email: home, cs_email: cs, has_been_cseed_officer: '1' });
  await sync(page);
  const [first, second, third] = [`agent-e2e one ${s}`, `agent-e2e two ${s}`, `agent-e2e three ${s}`];
  await importGuests(page, `evt-1${s}`, first, [[`g1-${s}`, `rowan-${s}@uw.example`]]);
  await importGuests(page, `evt-2${s}`, second, [[`g2-${s}`, `sampleton-${s}@uw.example`]]);
  await importGuests(page, `evt-3${s}`, third, [[`g3-${s}`, home]]);
  // Somebody else has the CS email as their own.
  d1.save(`vera-${s}`, { first_name: 'Vera', last_name: 'Lane', join_date: '2026-12-01', uw_email: cs });
  await sync(page);

  const dialog = await compare(page);
  await expect(pick(dialog, 'Join date', 'Oct 3, 2025, 09:00:00')).toBeChecked();
  await expect(pick(dialog, 'Join date', 'Oct 3, 2025, 14:30:00')).not.toBeChecked();
  let review = await reviewIt(page);
  await expect(review).toContainText(`${cs} is also on the record of Vera Lane.`);
  await review.getByRole('button', { name: 'Back' }).click();
  await pick(dialog, 'CS email', 'not provided').check();
  review = await reviewIt(page);
  await expect(review).toContainText(`${cs} no longer counts as theirs, because it is on somebody else’s record.`);
  await expect(review).toContainText('They count as a former officer, as on the extra record.');
  await expect(review).toContainText('1 visit of a guest whose email was on both records, so it counted for neither.');
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(review.locator('.dialog-inner'), info, `emails-${theme}`);
  }
  const confirm = review.getByRole('button', { name: 'Merge members' });
  await confirm.scrollIntoViewIfNeeded();
  await shot(review.locator('.dialog-inner'), info, 'emails-end');
  await confirm.click();
  await expect(toast(page)).toContainText('are one member now');

  // Each visit has the email of the other record by now.
  await importGuests(page, `evt-1${s}`, first, [[`g1-${s}`, `sampleton-${s}@uw.example`]]);
  await importGuests(page, `evt-2${s}`, second, [[`g2-${s}`, `rowan-${s}@uw.example`]]);
  await page.goto(`/members/${older}`);
  await expect(page.locator('[data-profile-chips]')).toBeVisible();
  await openFold(page.locator('.profile'), /^About/);
  await page.locator(`[data-merged-record="${newer}"]`).getByRole('button').click();
  const undo = dialogOf(page, 'Undo this merge?');
  await expect(undo).toContainText('1 visit belongs to a guest again, because both records have that email.');
  await expect(undo).not.toContainText('guest visit');
  const stays = undo.getByRole('region', { name: 'What can’t go back as it was' }).getByRole('listitem');
  await expect(stays.filter({ hasText: first })).toHaveText(`The visit of sampleton-${s}@uw.example at ${first} can’t be shown to be one record’s. It goes to the other record, which has that email.`);
  await expect(stays.filter({ hasText: second })).toHaveText(`The visit of rowan-${s}@uw.example at ${second} can’t be shown to be one record’s. It stays with this member.`);
  for (const theme of THEMES) {
    await inTheme(page, theme);
    await shot(undo.locator('.dialog-inner'), info, `undo-stays-${theme}`);
  }
  expect(await overflow(page)).toEqual([]);
  await undo.getByRole('button', { name: 'Undo the merge' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'are separate again' })).toBeVisible();
  const visits = async (id: string) => (await (await page.request.get(`/api/people/${id}`)).json()).events.map((e: { name: string }) => e.name).sort();
  expect([await visits(older), await visits(newer)]).toEqual([[second], [first]]);
});

test.describe('on the membership site’s own tables', () => {
  test.beforeEach(async () => {
    await d1.close();
    d1 = await (await import('./fake-d1')).fakeD1(port, { site: true });
  });

  /** Wren signed up twice, with two school addresses, so there are two forms. */
  async function wren(page: Page, info: TestInfo) {
    const s = stampOf(info).toLowerCase().replace(/[^a-z0-9]/g, '');
    const [older, newer] = [`wren-old-${s}`, `wren-new-${s}`];
    d1.signUp(older, '2025-10-03T10:00:00.000Z', { first_name: 'Rowan', last_name: 'Sampleton', uw_email: `wren-${s}@uw.edu`, major: 'Informatics', campus: 'Seattle' });
    d1.signUp(newer, '2026-09-20T10:00:00.000Z', { first_name: 'Rowan', last_name: 'Sampleton', uw_email: `sampleton-${s}@uw.edu`, cs_email: `sampleton-${s}@cs.washington.edu`, major: 'Design', campus: 'Seattle' });
    d1.exec(`INSERT INTO Graduation_email_submissions(submission_id, person_id, personal_email) VALUES('g-${s}', '${newer}', 'r-${s}@example.com')`);
    await sync(page);
    return { s, older, newer };
  }

  test('two sign-up forms: one stays, and the review says so', async ({ page }, info) => {
    await devLoginSkipTour(page, 'owner');
    const { s, older, newer } = await wren(page, info);
    const before = d1.all(older, newer);
    expect(before).toHaveLength(8);
    await compare(page);
    const seen = answerTo(page, /\/merge\/preview$/, 'POST');
    const review = await reviewIt(page);
    fits(MemberMergePreview, await (await seen).json());
    const form = review.getByRole('region', { name: 'The sign-up form' });
    await expect(form).toContainText('The form of the record that stays is kept.');
    await expect(form).toContainText('The extra record’s form is deleted from the member database. Undoing the merge puts it back. After 30 days it is gone for good.');
    await expect(review).toContainText('3 rows in other tables of the member database: Graduation_email_submissions (1), Member_identities (2).');
    for (const theme of THEMES) {
      await inTheme(page, theme);
      await shot(review.locator('.dialog-inner'), info, `site-review-${theme}`);
      await form.scrollIntoViewIfNeeded();
      await shot(form, info, `site-form-${theme}`);
    }
    expect(await overflow(page)).toEqual([]);
    await review.getByRole('button', { name: 'Merge members' }).click();
    await expect(toast(page)).toContainText('are one member now. 3 rows in other tables of the member database moved here.');
    expect(d1.all(newer)).toEqual([]);
    expect(d1.all(older)).toHaveLength(6);
    // Neither address makes a second member.
    for (const email of [`wren-${s}@uw.edu`, `sampleton-${s}@uw.edu`]) d1.signUp(`again-${s}`, '2026-12-01T10:00:00.000Z', { first_name: 'Rowan', last_name: 'Sampleton', uw_email: email });
    expect(d1.all(`again-${s}`)).toEqual([]);

    await toast(page).getByRole('button', { name: 'Undo' }).click();
    const undo = dialogOf(page, 'Undo this merge?');
    await expect(undo).toContainText('Back to the other record: 1 sign-up form and 3 rows in other tables of the member database.');
    await undo.getByRole('button', { name: 'Undo the merge' }).click();
    await expect(toast(page)).toContainText('are separate again');
    expect(d1.all(older, newer)).toEqual(before);
  });

  test('a trigger in the way is named', async ({ page }, info) => {
    await devLoginSkipTour(page, 'owner');
    const { older, newer } = await wren(page, info);
    d1.exec('CREATE TABLE Copies(name TEXT); CREATE TRIGGER copy_names AFTER UPDATE ON People BEGIN INSERT INTO Copies VALUES(NEW.first_name); END;');
    const before = d1.all(older, newer);
    const dialog = await compare(page);
    await dialog.getByRole('button', { name: 'Review the merge' }).click();
    await expect(dialog.getByRole('alert')).toContainText('runs the trigger “copy_names” when a row in “People” is changed');
    expect(d1.all(older, newer)).toEqual(before);
  });
});
