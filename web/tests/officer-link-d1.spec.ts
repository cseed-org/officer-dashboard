import { expect, test, type Locator, type Page, type TestInfo } from '@playwright/test';
import { devLogin, devLoginOwner, discordId, makeEvent, openFold, overflow, useTheme } from './helpers';
import type { fakeD1 } from './fake-d1';

/**
 * Linking an officer to their member record, against the real server: the suggestion, the link, a
 * paused one, emails that name two members, and linking by hand. Only Cloudflare D1 is a stand-in.
 * Runs with compose.e2e-d1.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
/** The accounts a test made. They stay in the database, so afterwards none of them is asked about. */
let made: string[] = [];
test.beforeEach(async () => {
  made = [];
  d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterEach(async ({ page }) => {
  if (made.length) await devLoginOwner(page);
  for (const id of made) {
    const { link } = await (await page.request.get(`/api/people/officer-links/current?userId=${id}`)).json();
    if (link) expect((await page.request.post('/api/people/officer-links/unlink', { data: { userId: id, revision: link.revision } })).ok()).toBe(true);
    await change(page, id, { active: false, name: 'Gone', schoolEmail: `gone-${id}@uw.example`, personalEmail: null });
  }
  await d1?.close();
});

/** Reads D1. The stand-in has no analytics, so the answer is 502 although D1 was read. */
const sync = (page: Page) => page.evaluate(async () => void (await fetch('/api/cloudflare/sync', { method: 'POST' })));
async function change(page: Page, id: string, data: object) {
  const r = await page.request.patch(`/api/admin/users/${id}`, { data });
  expect(r.ok(), await r.text()).toBe(true);
}
async function officer(page: Page, name: string, title: string, schoolEmail: string, personalEmail: string | null = null) {
  const r = await page.request.post('/api/admin/users', { data: { discordId: discordId(), name, title, subteamIds: ['team-events'], schoolEmail, personalEmail } });
  expect(r.ok(), await r.text()).toBe(true);
  const { id } = (await r.json()).user;
  made.push(id);
  return id as string;
}

const stampOf = (info: TestInfo) => `${info.project.name}${Date.now().toString(36)}`;
const review = (page: Page) => page.locator('[data-needs-review]');
const rows = (page: Page) => page.locator('[data-duplicates] .guest-review-row');
const paused = (page: Page) => page.locator('[data-paused-links] .guest-review-row');
const toast = (page: Page) => page.locator('.toast');
const lines = (page: Page) => page.locator('[data-person-row]');
const bullets = (dialog: Locator) => dialog.locator('.members-consequences').getByRole('listitem');
async function openAbout(page: Page) {
  await expect(page.locator('[data-profile-chips]')).toBeVisible();
  await openFold(page.locator('.profile'), /^About/);
}
/** The screenshot of one part, for the pull request. */
const shot = (at: Locator, info: TestInfo, name: string) => at.screenshot({ path: info.outputPath(`${name}-${info.project.name}.png`), animations: 'disabled' });

/** Marlo is an officer and a member, with one NetID at two UW addresses. Rowan is two members. */
async function marlo(page: Page, info: TestInfo) {
  const s = stampOf(info);
  d1.save(`marlo-${s}`, { first_name: 'Marlo', last_name: 'Placeholder', join_date: '2025-10-03', major: 'Informatics', grad_year: '2027', campus: 'Seattle', uw_email: 'marlo-sample@uw.edu' });
  d1.save(`rowan-1-${s}`, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2025-10-03', uw_email: 'rowan-sample@uw.edu' });
  d1.save(`rowan-2-${s}`, { first_name: 'Rowan', last_name: 'Sampleton', join_date: '2026-11-20', personal_email: 'r.sampleton@example.com' });
  const id = await officer(page, 'Marlo Placeholder', 'VP Events', 'marlo-sample@u.washington.edu', 'marlo.p@example.com');
  await sync(page);
  return { id, member: `marlo-${s}` };
}

test('a suggested officer is linked, becomes one line, and is unlinked on the profile', async ({ page }, info) => {
  await devLoginOwner(page);
  const { id, member } = await marlo(page, info);
  await makeEvent(page, { name: `agent-e2e link ${member}`, hostUserId: id, hostOfficerIds: [id], status: 'published' });
  await makeEvent(page, { name: `agent-e2e draft ${member}`, hostUserId: id, hostOfficerIds: [id] });
  await page.goto('/members');
  await expect(review(page).getByRole('heading', { name: 'Needs review (2)' })).toBeVisible();
  await expect(rows(page).nth(0).locator('.badge')).toHaveText('Same UW email');
  await expect(rows(page).nth(0).getByRole('listitem')).toHaveText([
    'Officer Marlo Placeholder · VP Events · marlo-sample@u.washington.edu',
    'Member Marlo Placeholder · marlo-sample@uw.edu · joined Oct 3, 2025',
  ]);
  await expect(rows(page).nth(1).getByRole('button')).toHaveText(['Compare and merge', 'Not the same person']);
  expect(await overflow(page)).toEqual([]);
  await shot(review(page), info, 'suggestion');
  await page.getByLabel('Search members').fill('Marlo');
  await expect(lines(page)).toHaveCount(2);
  await expect(page.locator('.tidy-card').last()).toBeVisible();

  const open = page.getByRole('button', { name: /^Link: Marlo Placeholder, marlo-sample@u\.washington\.edu and Marlo/ });
  await open.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Link Marlo Placeholder to their member record?' });
  await expect(dialog.getByRole('heading', { name: 'Link Marlo Placeholder' })).toBeFocused();
  await expect(dialog).toContainText('Suggested because both have the same UW NetID.');
  await expect(bullets(dialog)).toHaveText([
    'They become one line in Members, with the Officer mark.',
    'The event they hosted as an officer shows on the member’s profile and counts for them in Analytics.',
    'Their login, role, emails and access stay exactly as they are.',
    'You can unlink them at any time.',
  ]);
  await expect(dialog.locator('.notice')).toContainText('Removing the member later does not turn off this officer account.');
  await expect(dialog.locator('.notice')).toContainText('here uw.edu and u.washington.edu count as different');
  await shot(dialog.locator('.dialog-inner'), info, 'link');
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(open).toBeFocused();
  await open.click();
  await dialog.getByRole('button', { name: 'Link', exact: true }).click();
  await expect(toast(page)).toHaveText('Marlo Placeholder is linked to their member record. You can unlink them on the member’s profile.');
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByRole('button', { name: /^Not the same person: Rowan/ })).toBeFocused();
  await expect(lines(page)).toHaveCount(1);
  await expect(lines(page).locator('[data-officer-badge]')).toHaveText('Officer');
  await shot(page.locator('[data-people-card="members"]'), info, 'one-line');

  await page.goto(`/members/${member}`);
  await openAbout(page);
  const account = page.locator(`[data-officer-account="${id}"]`);
  await expect(account).toContainText(/Linked by .+ on .+\. No email is exactly the same, so Remove leaves it on\./);
  await expect(page.locator('[data-profile-event]')).toHaveCount(1);
  expect(await overflow(page)).toEqual([]);
  await shot(page.locator('.profile .fold').first(), info, 'profile');
  await account.getByRole('button', { name: 'Unlink: Marlo Placeholder' }).click();
  const unlink = page.getByRole('dialog', { name: 'Unlink Marlo Placeholder?' });
  await expect(bullets(unlink).nth(1)).toHaveText('The event they hosted as an officer leaves this member’s profile. Events they attended stay.');
  await shot(unlink.locator('.dialog-inner'), info, 'unlink');
  await unlink.getByRole('button', { name: 'Unlink', exact: true }).press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'Marlo Placeholder is unlinked.' })).toBeFocused();
  await expect(page.locator('[data-profile-event]')).toHaveCount(0);
  await expect(account).toHaveCount(0);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(2);
});

test('"Not the same person" for an officer and a member, and its Undo', async ({ page }, info) => {
  await devLoginOwner(page);
  await marlo(page, info);
  await page.goto('/members');
  await page.getByRole('button', { name: /^Not the same person: Marlo/ }).press('Enter');
  await expect(toast(page)).toContainText('Marlo Placeholder and Marlo Placeholder stay two people.');
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByRole('button', { name: /^Not the same person: Rowan/ })).toBeFocused();
  await page.reload();
  await expect(rows(page)).toHaveCount(1);
  await page.getByRole('button', { name: /^Not the same person: Rowan/ }).click();
  await expect(review(page)).toHaveCount(0);
  await toast(page).getByRole('button', { name: 'Undo' }).click();
  await expect(rows(page)).toHaveCount(1);
});

test('the pair changed since: the refusal is shown with both as they are now', async ({ page }, info) => {
  await devLoginOwner(page);
  const { id, member } = await marlo(page, info);
  await page.goto('/members');
  await page.getByRole('button', { name: /^Link: Marlo/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Link Marlo Placeholder to their member record?' });
  await expect(dialog).toContainText('marlo.p@example.com');
  await change(page, id, { personalEmail: 'marlo.new@example.com' });
  // The new evidence takes its time: until it is there, nothing can be confirmed.
  let arrive = () => {};
  const held = new Promise<void>((done) => (arrive = done));
  await page.route('**/api/people/officer-links/preview?*', async (route) => {
    await held;
    await route.continue();
  });
  const link = page.getByRole('dialog').getByRole('button', { name: 'Link', exact: true });
  await link.click();
  await expect(dialog.getByRole('alert')).toContainText('changed since you saw them');
  await expect(dialog).toContainText('marlo.p@example.com');
  await expect(link).toBeDisabled();
  arrive();
  await expect(dialog).toContainText('marlo.new@example.com');
  await expect(link).toBeEnabled();
  await shot(dialog.locator('.dialog-inner'), info, 'changed-since');
  d1.save(member, { uw_email: 'somebody.else@uw.edu', first_name: 'Someone' });
  await sync(page);
  await link.click();
  const now = page.getByRole('dialog', { name: 'Link Marlo Placeholder to Someone Placeholder?' });
  await expect(now.getByRole('heading', { name: 'Link Marlo Placeholder to Someone Placeholder?' })).toBeVisible();
  await expect(now).toContainText('Nothing on file says these two are the same person: the names and the emails differ.');
  await now.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page)).toContainText('Rowan');
  await expect(lines(page).filter({ hasText: 'Someone Placeholder' })).toHaveCount(1);
});

test('the names changed since: the confirmation says who was linked', async ({ page }, info) => {
  await devLoginOwner(page);
  const { id } = await marlo(page, info);
  await page.goto('/members');
  await page.getByRole('button', { name: /^Link: Marlo/ }).click();
  await expect(page.getByRole('dialog')).toContainText('marlo.p@example.com');
  await change(page, id, { name: 'Marley Placeholder' });
  await page.getByRole('dialog').getByRole('button', { name: 'Link', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Link Marley Placeholder to Marlo Placeholder?' });
  await dialog.getByRole('button', { name: 'Link', exact: true }).click();
  await expect(toast(page)).toContainText('Marley Placeholder is linked to Marlo Placeholder.');
});

test('an officer without Edit officers sees the pairs, and neither buttons nor links', async ({ page }, info) => {
  await devLoginOwner(page);
  const { id, member } = await marlo(page, info);
  await devLogin(page, 'officer');
  const asked: string[] = [];
  page.on('request', (r) => void (r.url().includes('/api/people/officer-links') && asked.push(r.url())));
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(2);
  await expect(review(page).getByRole('button')).toHaveCount(0);
  await expect(rows(page).first().getByRole('listitem').first()).toHaveText('Officer Marlo Placeholder · VP Events');
  await expect(review(page)).toContainText('Linking them, or answering that they are different people, needs the Edit officers permission.');
  await expect(page.locator('[data-paused-links], [data-officer-conflicts]')).toHaveCount(0);
  await expect(lines(page).first()).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  await shot(review(page), info, 'without-edit-officers');
  await page.goto(`/members?person=${id}`);
  await expect(page.locator('#member-detail')).toContainText('No single membership record matches this officer’s emails.');
  await expect(page.getByRole('button', { name: 'Link to a member…' })).toHaveCount(0);
  expect(asked, 'asks for the links').toEqual([]);

  await devLoginOwner(page);
  const preview = await (await page.request.get(`/api/people/officer-links/preview?userId=${id}&memberId=${member}`)).json();
  expect((await page.request.post('/api/people/officer-links', { data: { userId: id, memberId: member, fingerprint: preview.fingerprint } })).ok()).toBe(true);
  await devLogin(page, 'officer');
  await page.goto(`/members/${member}`);
  await openAbout(page);
  await expect(page.locator(`[data-officer-account="${id}"]`)).toHaveText('Marlo Placeholder, VP Events');
});

test('an owner’s account is marked, and only an owner gets the buttons', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const who = (kind: 'officer' | 'member', id: string, more: object) => ({ kind, id, name: 'Avery Fakename', preferredName: null, title: null, joinDate: null, isOwner: false, ...more });
  await page.route('**/api/people/duplicates?*', (route) =>
    route.fulfill({
      json: {
        items: [{ reason: 'name', field: null, fingerprint: 'f1', people: [who('officer', 'u-avery', { title: 'Executive Director', email: 'avery.f@example.com', isOwner: true }), who('member', 'm-avery', { email: 'avery-sample@uw.edu', joinDate: '2024-09-30' })] }],
        total: 1, limit: 10, offset: 0, crowded: [],
      },
    }),
  );
  await page.goto('/members');
  await expect(rows(page).getByRole('listitem').last()).toHaveText('This is an owner’s account, so only an owner can link it or answer.');
  await expect(rows(page).getByRole('button')).toHaveCount(0);
  await shot(review(page), test.info(), 'owners-account');
});

test('emails on two members, and a link they pause', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  const add = (id: string, first_name: string, last_name: string, uw_email: string, join_date: string) => d1.save(`${id}-${s}`, { first_name, last_name, uw_email, join_date });
  add('casey', 'Casey', 'Examplesen', 'casey-sample@uw.edu', '2024-10-09');
  add('cass', 'Cass', 'Examplesen', 'cass-sample@uw.edu', '2026-03-30');
  add('devon', 'Devon', 'Mockley', 'devon.member@uw.edu', '2025-01-08');
  const casey = await officer(page, 'Casey Examplesen', 'VP Finance', 'casey-sample@uw.edu', 'cass-sample@uw.edu');
  const devon = await officer(page, 'Devon Mockley', 'Outreach Lead', 'devon-desk@uw.edu');
  await sync(page);
  await page.goto('/members');
  const conflict = page.locator('[data-officer-conflicts] .guest-review-row');
  await expect(conflict).toHaveAttribute('data-officer', casey);
  await expect(conflict.getByRole('listitem')).toHaveText([
    'School email casey-sample@uw.edu is on Casey Examplesen · joined Oct 9, 2024',
    'Personal email cass-sample@uw.edu is on Cass Examplesen · joined Mar 30, 2026',
    'The dashboard doesn’t choose between them, so Casey Examplesen has a line of their own. Correct the email that is wrong, on the officer account or on the member record.',
  ]);
  await expect(conflict.getByRole('button')).toHaveCount(0);
  await expect(conflict.getByRole('link', { name: 'Open officer: Casey Examplesen' })).toHaveAttribute('href', `/officers?person=${casey}`);

  await page.goto(`/members?person=${casey}`);
  const panel = page.locator('#member-detail');
  await expect(panel).toContainText('This officer’s emails point to two member records, so they can’t be linked by hand.');
  await expect(panel).toContainText('Personal email cass-sample@uw.edu is on Cass Examplesen');
  await expect(panel).toContainText('Correct the email that is wrong');
  await expect(panel.getByRole('button', { name: 'Link to a member…' })).toHaveCount(0);
  expect(await overflow(page)).toEqual([]);
  await shot(panel, info, 'conflict-panel');
  await page.goto('/members');

  await page.getByRole('button', { name: /^Link: Devon/ }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Link', exact: true }).click();
  await expect(toast(page)).toContainText('Devon Mockley is linked');
  await expect(paused(page)).toHaveCount(0);
  add('dev', 'Dev', 'Mockley', 'devon-desk@uw.edu', '2026-12-01');
  await sync(page);
  await page.reload();
  await expect(paused(page).locator('.badge')).toHaveText('Emails point to someone else');
  await expect(paused(page).getByRole('listitem').nth(0)).toHaveText(/^Linked to Devon Mockley by .+ on .+$/);
  await expect(paused(page).getByRole('listitem').nth(1)).toHaveText(/^Since .+ the officer’s school email devon-desk@uw\.edu is on Dev Mockley instead$/);
  await expect(paused(page).getByRole('listitem').nth(2)).toHaveText('Until this is settled they have a line of their own');
  await expect(paused(page).getByRole('button')).toHaveText(['Unlink…']);
  expect(await overflow(page)).toEqual([]);
  await shot(review(page), info, 'conflict-and-paused');
  await page.getByRole('button', { name: 'Unlink: Devon Mockley' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Unlink Devon Mockley?' });
  await expect(bullets(dialog).nth(1)).toHaveText('Their emails decide from then on: they become one line in Members with Dev Mockley.');
  await dialog.getByRole('button', { name: 'Unlink', exact: true }).press('Enter');
  await expect(toast(page)).toContainText('Devon Mockley is unlinked.');
  await expect(paused(page)).toHaveCount(0);
  await expect(page.locator('#needs-review-h')).toBeFocused();
  const list = await (await page.request.get('/api/members?q=Mockley')).json();
  expect(list.officers.find((o: { id: string }) => o.id === devon).memberId).toBe(`dev-${s}`);
});

test('every paused link is listed and can be ended, whatever the emails say', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  const add = (id: string, first_name: string, last_name: string, uw_email: string) => d1.save(`${id}-${s}`, { first_name, last_name, uw_email, join_date: '2025-10-03' });
  add('ari', 'Ari', 'Placeholdt', 'ari-sample@uw.edu');
  add('blake-1', 'Blake', 'Samplewood', 'blake-one@uw.edu');
  add('blake-2', 'Blake', 'Samplewood', 'blake-two@uw.edu');
  const id = await officer(page, 'Ari Placeholdt', 'Webmaster', 'ari.desk@example.com');
  await sync(page);
  const link = async () => {
    const query = `userId=${id}&memberId=ari-${s}`;
    const { fingerprint } = await (await page.request.get(`/api/people/officer-links/preview?${query}`)).json();
    const r = await page.request.post('/api/people/officer-links', { data: { userId: id, memberId: `ari-${s}`, fingerprint } });
    expect(r.ok(), await r.text()).toBe(true);
  };
  const dialog = page.getByRole('dialog', { name: 'Unlink Ari Placeholdt?' });
  const ask = () => page.getByRole('button', { name: 'Unlink: Ari Placeholdt' }).click();
  const end = async () => {
    await dialog.getByRole('button', { name: 'Unlink', exact: true }).click();
    await expect(toast(page)).toContainText('Ari Placeholdt is unlinked.');
    await expect(paused(page)).toHaveCount(0);
  };

  // Two members with one name are two.
  await link();
  await change(page, id, { schoolEmail: 'blake-one@uw.edu', personalEmail: 'blake-two@uw.edu' });
  await page.goto('/members');
  await expect(paused(page).locator('.badge')).toHaveText('Emails point to someone else');
  await ask();
  await expect(bullets(dialog).nth(1)).toHaveText('Their emails still name two members, so they keep a line of their own until the wrong one is corrected.');
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  // The email is the linked member's own now, and the link stays paused.
  await change(page, id, { schoolEmail: 'ari-sample@uw.edu', personalEmail: null });
  await page.reload();
  await expect(paused(page).locator('.badge')).toHaveText('Emails changed');
  await expect(paused(page).getByRole('listitem').last()).toHaveText('By their emails they are one line in Members with Ari Placeholdt');
  await shot(review(page), info, 'paused-and-matched');
  await ask();
  await expect(bullets(dialog).nth(1)).toHaveText('They stay one line in Members with Ari Placeholdt, because of their emails.');
  await end();

  // The account is off.
  await change(page, id, { schoolEmail: 'ari.desk@example.com' });
  await link();
  await change(page, id, { schoolEmail: 'blake-one@uw.edu' });
  await change(page, id, { active: false });
  await page.reload();
  await expect(paused(page).getByRole('listitem').last()).toHaveText('The officer account is off');
  await expect(paused(page).getByRole('button')).toHaveText(['Unlink…']);
  await shot(review(page), info, 'paused-and-off');
  await ask();
  await end();

  // The member was removed.
  await change(page, id, { active: true, schoolEmail: 'ari.desk@example.com' });
  await link();
  await page.goto(`/members/ari-${s}`);
  await page.getByRole('button', { name: 'Actions for Ari Placeholdt' }).click();
  await page.getByRole('menuitem', { name: 'Remove…' }).click();
  const remove = page.getByRole('dialog', { name: 'Remove Ari Placeholdt', exact: true });
  await remove.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(remove).toHaveCount(0);
  await page.goto('/members');
  await expect(paused(page).locator('.badge')).toHaveText('Member removed');
  await expect(paused(page).getByRole('listitem').last()).toHaveText(/^That member was removed\. Undoing that brings the link back\. The link is erased with their saved copy on /);
  await expect(paused(page).getByRole('button')).toHaveText(['Unlink…']);
  expect(await overflow(page)).toEqual([]);
  await shot(review(page), info, 'paused-and-removed');
  // Cloudflare never confirmed it, or its Undo: then nothing is erased on a date.
  for (const state of ['removing', 'restored']) {
    await page.route('**/api/people/officer-links', async (route) => {
      const response = await route.fetch();
      const lists = await response.json();
      expect(lists.paused[0].removal.state).toBe('removed');
      lists.paused[0].removal.state = state;
      await route.fulfill({ response, json: lists });
    });
    await page.reload();
    await expect(paused(page).getByRole('listitem').last()).toHaveText('The removal or its Undo isn’t finished');
    await expect(paused(page)).not.toContainText('erased');
    await expect(paused(page).getByRole('button')).toHaveText(['Unlink…']);
    expect(await overflow(page)).toEqual([]);
    await page.unroute('**/api/people/officer-links');
  }
  await shot(review(page), info, 'removal-not-finished');
  await page.goto(`/members/ari-${s}`);
  await page.getByRole('button', { name: 'Actions for Ari Placeholdt' }).click();
  await page.getByRole('menuitem', { name: /^Delete/ }).click();
  await expect(page.getByRole('dialog').locator('[data-account="linked"]')).toContainText('stays on: it is linked, and none of its emails is on the member record. The link is erased.');
  await page.goto('/members');
  await ask();
  await expect(bullets(dialog).nth(1)).toHaveText('Undoing the removal no longer links them.');
  await end();
});

test('the search finds a member behind many officers, and keeps the focus', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  d1.save(`juniper-${s}`, { first_name: 'Juniper', last_name: 'Mockdale', uw_email: 'juniper-sample@uw.edu', join_date: '2025-10-03' });
  const ids: string[] = [];
  for (let n = 1; n <= 9; n++) ids.push(await officer(page, `Officer${n} Mockdale`, 'Officer', `mockdale-${n}@example.com`));
  await sync(page);
  await page.goto(`/members?person=${ids[0]}`);
  await page.getByRole('button', { name: 'Link to a member…' }).click();
  const choose = page.getByRole('dialog', { name: 'Link Officer1 Mockdale to a member' });
  const search = choose.getByRole('combobox', { name: 'Member record' });
  await search.fill('mockdale');
  await expect(choose.getByRole('listbox', { name: 'Members' }).getByRole('option')).toHaveText([/Juniper Mockdale/]);
  await page.keyboard.press('Enter');
  await expect(choose.getByRole('button', { name: 'Clear' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(search).toBeFocused();
});

test('a member who came back, or registered again, waits until somebody links again', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  const tamsin = (first: string, join_date: string) => d1.save(`tamsin-${s}`, { first_name: first, last_name: 'Fakeworth', uw_email: 'tamsin-sample@uw.edu', join_date });
  tamsin('Tamsin', '2025-10-01');
  await officer(page, 'Tamsin Fakeworth', 'Webmaster', 'tamsin.desk@example.com');
  await sync(page);
  await page.goto('/members');
  const link = async (button: RegExp) => {
    await page.getByRole('button', { name: button }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Link', exact: true }).click();
    await expect(toast(page)).toContainText('Tamsin Fakeworth is linked');
    await expect(paused(page)).toHaveCount(0);
  };
  await link(/^Link: Tamsin/);
  tamsin('Tamsin', '2026-12-01');
  await sync(page);
  const duplicates = page.waitForResponse((r) => r.url().includes('/api/people/duplicates'));
  await page.reload();
  await (await duplicates).finished();
  await expect(paused(page).locator('.badge')).toHaveText('Member registered again');
  await expect(paused(page)).toContainText('That record was removed. A new registration on Dec 1, 2026 uses the same ID');
  await expect(rows(page)).toHaveCount(0);
  await shot(review(page), info, 'registered-again');
  await link(/^Link again: Tamsin/);

  await d1.close(); // gone from Cloudflare, and back
  d1 = await (await import('./fake-d1')).fakeD1(port);
  d1.save(`other-${s}`, { first_name: 'Noor', last_name: 'Examplar', uw_email: 'noor-sample@uw.edu' });
  await sync(page);
  await page.reload();
  await expect(paused(page).locator('.badge')).toHaveText('Member left the list');
  await expect(paused(page).getByRole('button')).toHaveText(['Unlink…']);
  tamsin('Tamsin', '2026-12-01');
  await sync(page);
  await page.reload();
  await expect(paused(page).locator('.badge')).toHaveText('Member came back to the list');
  await expect(paused(page)).toContainText(/Their record left the member list and returned on .+\./);
  await expect(paused(page).getByRole('button')).toHaveText(['Link again…', 'Unlink…']);
  expect(await overflow(page)).toEqual([]);
  await shot(review(page), info, 'came-back');
  await link(/^Link again: Tamsin/);
});

test('linking by hand, two accounts on one member, and what Remove says', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  d1.save(`quincy-${s}`, { first_name: 'Quincy', last_name: 'Standinson', major: 'Communication', grad_year: '2027', campus: 'Seattle', uw_email: 'quincy-sample@uw.edu', join_date: '2026-01-12' });
  d1.save(`robin-${s}`, { first_name: 'Robin', last_name: 'Standinson', uw_email: 'robin-sample@uw.edu', join_date: '2026-01-12' });
  await officer(page, 'Quincy Standinson', 'President', 'quincy-sample@uw.edu');
  const desk = await officer(page, 'Quinn Standinson', 'Marketing Lead', 'quinn.s@example.com');
  await sync(page);
  await page.goto(`/members?person=${desk}`);
  const panel = page.locator('#member-detail');
  await expect(panel).toContainText('No single member record matches this officer’s emails. If they registered with another one, link it here.');
  await shot(panel, info, 'by-hand-panel');
  await panel.getByRole('button', { name: 'Link to a member…' }).press('Enter');
  const choose = page.getByRole('dialog', { name: 'Link Quinn Standinson to a member' });
  const next = choose.getByRole('button', { name: 'Continue' });
  await expect(next).toBeDisabled();
  await choose.getByRole('combobox', { name: 'Member record' }).fill('standins');
  await expect(choose.getByRole('option')).toHaveText([/Quincy Standinson.*already has an officer account/, /Robin Standinson/]);
  await shot(choose.locator('.dialog-inner'), info, 'by-hand-search');
  await page.keyboard.press('Enter');
  await next.click();
  const confirm = page.getByRole('dialog', { name: 'Link Quinn Standinson to Quincy Standinson?' });
  await expect(confirm).toContainText('Nothing on file says these two are the same person: the names and the emails differ. Check with them first.');
  await expect(bullets(confirm).first()).toHaveText('They become one line in Members, as Quincy Standinson, with the Officer mark.');
  await expect(confirm).toContainText('these two have none');
  await shot(confirm.locator('.dialog-inner'), info, 'by-hand-confirm');
  await confirm.getByRole('button', { name: 'Back' }).click();
  await expect(choose).toContainText('Quincy Standinson · quincy-sample@uw.edu');
  await next.click();
  await expect(confirm.getByRole('heading', { name: 'Link Quinn' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(panel.getByRole('button', { name: 'Link to a member…' })).toBeFocused();
  await page.keyboard.press('Enter');
  await choose.getByRole('combobox', { name: 'Member record' }).fill('quincy');
  await expect(choose.getByRole('option')).toHaveCount(1);
  await page.keyboard.press('Enter');
  await next.click();
  await confirm.getByRole('button', { name: 'Link', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`person=quincy-${s}`));
  await expect(panel).toContainText('Quincy Standinson');

  await page.goto(`/members/quincy-${s}`);
  await expect(page.locator('[data-profile-chips]')).toContainText('Officer · 2');
  await openAbout(page);
  await expect(page.locator('[data-officer-account]').first()).toContainText('Matched by quincy-sample@uw.edu. Remove turns it off.');
  await expect(page.locator('[data-officer-account]').last()).toContainText('No email is exactly the same, so Remove leaves it on.');
  await shot(page.locator('.profile .fold').first(), info, 'two-accounts');
  await page.getByRole('button', { name: 'Actions for Quincy Standinson' }).click();
  await page.getByRole('menuitem', { name: 'Remove…' }).click();
  const remove = page.getByRole('dialog', { name: 'Remove Quincy Standinson' });
  await expect(remove.locator('[data-account="linked"]')).toHaveText('Quinn Standinson’s officer account (quinn.s@example.com) stays on: it is linked, and none of its emails is on the member record. Its link pauses while they are removed.');
  await expect(bullets(remove).last()).toHaveText('You can undo this for 30 days. After that the saved copy is erased, and the link with it.');
  expect(await overflow(page)).toEqual([]);
  await shot(remove.locator('.dialog-inner'), info, 'remove');
  await remove.getByRole('button', { name: 'Cancel' }).click();

  // The account goes off: its link still has a place where it can be ended.
  await change(page, desk, { active: false });
  await page.reload();
  await openAbout(page);
  await expect(page.locator(`[data-officer-account="${desk}"]`)).toContainText('This account is off. Linked by');
  await page.getByRole('button', { name: 'Unlink: Quinn Standinson' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Unlink', exact: true }).click();
  await expect(page.locator(`[data-officer-account="${desk}"]`)).toHaveCount(0);
});

test('two accounts linked on their own pages, and unlinked one after the other', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  d1.save(`remy-${s}`, { first_name: 'Remy', last_name: 'Standinson', uw_email: 'remy-sample@uw.edu', join_date: '2026-01-12' });
  const names = ['Alex Mockley', 'Drew Mockley'];
  const ids: string[] = [];
  for (const [i, name] of names.entries()) ids.push(await officer(page, name, 'Officer', `remy-desk-${i}@example.com`));
  await sync(page);
  const said = page.getByRole('status').filter({ hasText: 'linked' });
  for (const [i, name] of names.entries()) {
    await page.goto(`/members/${ids[i]}`);
    await page.getByRole('button', { name: 'Link to a member…' }).click();
    await page.getByRole('combobox', { name: 'Member record' }).fill('Remy');
    await expect(page.getByRole('option')).toHaveCount(1);
    await page.keyboard.press('Enter');
    await page.getByRole('button', { name: 'Continue' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Link', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/members/remy-${s}$`));
    await expect(said).toContainText(`${name} is linked to Remy Standinson.`);
  }
  await openAbout(page);
  for (const name of names) {
    await page.getByRole('button', { name: `Unlink: ${name}` }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Unlink', exact: true }).click();
    await expect(page.getByRole('button', { name: `Unlink: ${name}` })).toHaveCount(0);
    await expect(said).toContainText(`${name} is unlinked.`);
    await expect(said).toBeFocused();
  }
});

test('an account matched by its email and linked too, then off', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = stampOf(info);
  d1.save(`lou-${s}`, { first_name: 'Lou', last_name: 'Fakeworth', uw_email: 'lou-sample@uw.edu', join_date: '2026-01-12' });
  const id = await officer(page, 'Lou Fakeworth', 'Officer', 'lou-desk@example.com');
  await sync(page);
  const { fingerprint } = await (await page.request.get(`/api/people/officer-links/preview?userId=${id}&memberId=lou-${s}`)).json();
  expect((await page.request.post('/api/people/officer-links', { data: { userId: id, memberId: `lou-${s}`, fingerprint } })).ok()).toBe(true);
  await change(page, id, { schoolEmail: 'lou-sample@uw.edu' });
  await change(page, id, { active: false });
  await page.goto(`/members/lou-${s}`);
  await openAbout(page);
  await page.getByRole('button', { name: 'Unlink: Lou Fakeworth' }).click();
  await expect(bullets(page.getByRole('dialog')).first()).toHaveText('The events they hosted as an officer stay on this profile, because the account has an email of this member.');
});

test('the review and the dialog in the dark', async ({ page }, info) => {
  await useTheme(page, 'dark');
  await devLoginOwner(page);
  await marlo(page, info);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(2);
  await shot(review(page), info, 'dark-suggestion');
  await page.getByRole('button', { name: /^Link: Marlo/ }).click();
  await expect(page.getByRole('dialog')).toContainText('Suggested because');
  await shot(page.getByRole('dialog').locator('.dialog-inner'), info, 'dark-link');
});
