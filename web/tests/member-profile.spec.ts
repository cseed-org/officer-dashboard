import { expect, test, type Page } from '@playwright/test';
import { devLogin, devLoginOwner, openFold, overflow, ownerLoginAvailable, settle, THEMES, useTheme } from './helpers';
import { directory, maya, person, profiles } from './person-fixture';

/** The profile page (`/members/<id>`) and the way to it. The server's half is in person_profile_test.go and member-profile-d1.spec.ts. */
const row = (page: Page, id: string) => page.locator(`[data-profile-event="${id}"]`);
const timeline = (page: Page) => page.locator('.profile-timeline');
const drawer = (page: Page) => page.locator('#member-detail[open]');

for (const theme of THEMES) {
  test(`A member's profile: facts, figures and one timeline by term · ${theme}`, async ({ page }, info) => {
    await useTheme(page, theme);
    await profiles(page, { 'm-maya': maya({ officers: [{ id: 'user-x', name: 'Maya Seed', title: 'Treasurer', isOwner: false, match: null }] }) });
    await devLogin(page, 'officer');
    await page.goto('/members/m-maya');
    await expect(page.getByRole('heading', { level: 1, name: 'Maya Seed' })).toBeFocused();
    await expect(page).toHaveTitle(/^Maya Seed/);
    await expect(page.locator('[data-profile-facts]')).toHaveText('Computer Science · 2027 · Seattle · joined Spring 2026');
    await expect(page.locator('[data-profile-chips]')).toHaveText('MemberOfficer');
    const figures = page.getByRole('region', { name: 'Attendance' });
    for (const [name, value] of [['rsvp-d', '5'], ['attended', '3'], ['hosted', '1'], ['attendance-rate', '75%']]) await expect(figures.locator(`[data-stat="${name}"] .stat-tile-value`)).toHaveText(value!);
    await expect(figures.locator('[data-stat="attendance-rate"]')).toContainText('3 of 4');
    await expect(figures.locator('[data-stat="rsvp-d"]')).toContainText('incl. 1 upcoming');
    await expect(figures.locator('[data-stat="hosted"]')).not.toContainText('upcoming');
    await expect(page.locator('[data-profile-note]')).toHaveText('Cancelled events are listed but not counted.');

    await expect(timeline(page).locator('h3')).toHaveText(['Winter 2027', 'Fall 2026', 'Spring 2026']);
    await expect(row(page, 'ev-6')).toContainText('Upcoming · Maple Commons');
    await expect(row(page, 'ev-4').locator('.people-chip')).toHaveText(['Hosted', 'RSVP', 'Attended']);
    await expect(row(page, 'ev-3').locator('.people-chip')).toHaveText(['RSVP', 'No show']);
    await expect(row(page, 'ev-2').locator('.people-chip')).toHaveText(['RSVP', 'Cancelled']);
    await expect(row(page, 'ev-1')).toContainText('as an attendee, before joining');
    await expect(row(page, 'ev-5').getByRole('link', { name: 'Hack Night' })).toHaveAttribute('href', '/events?id=ev-5');
    const filter = page.getByRole('group', { name: 'Show' });
    await filter.getByRole('button', { name: 'Hosted' }).click();
    await expect(page.locator('[data-profile-event]')).toHaveCount(1);
    await expect(page.locator('[data-profile-note]')).toHaveCount(0);
    await expect(timeline(page).locator('h3')).toHaveText(['Fall 2026']);
    await filter.getByRole('button', { name: 'Attended' }).click();
    await expect(page.locator('[data-profile-event]')).toHaveCount(3);

    // About is folded. Every officer sees it; only Edit officers gets Undo and the member actions.
    await expect(page.getByRole('list', { name: 'Emails' })).toBeHidden();
    await openFold(page.locator('.profile'), /^About/);
    await expect(page.getByRole('list', { name: 'Emails' })).toContainText('maya.s@home.exampleConfirmed by Priya Shah, Nov 20, 2026');
    await expect(page.locator('.profile .person-facts')).toContainText('Discordmaya.codes (ID 100000000000000061)');
    await expect(page.getByRole('link', { name: 'Maya Seed, Treasurer' })).toHaveAttribute('href', '/officers?person=user-x');
    await expect(page.locator('[data-merge]')).toHaveCount(2);
    await expect(page.getByRole('button', { name: /^Undo/ })).toHaveCount(0);
    await expect(page.locator('[data-merge-blocked]')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Actions for Maya Seed' })).toHaveCount(0);
    expect(await overflow(page)).toEqual([]);
    await page.screenshot({ path: info.outputPath(`profile-${theme}.png`), fullPage: true, animations: 'disabled' });
  });
}

test('A name opens the quick drawer, and Open profile the page; the list is as it was on the way back', async ({ page }) => {
  const queries = await directory(page, [person('m-maya', 'Maya'), person('m-bo', 'Bo')]);
  await profiles(page, { 'm-maya': maya() });
  await devLogin(page, 'officer');
  await page.goto('/members');
  await page.getByLabel('Search members').fill('May');
  await expect(page.locator('[data-person-row]')).toHaveCount(1);
  await page.getByRole('button', { name: 'Maya Seed', exact: true }).click();
  await expect(page).toHaveURL(/\/members\?person=m-maya$/);
  await drawer(page).getByRole('link', { name: 'Open profile' }).click();
  await expect(page).toHaveURL(/\/members\/m-maya$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Maya Seed' })).toBeVisible();
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflow === 'hidden')).toBe(false);
  await page.locator('[data-record-back]').click();
  await expect(page).toHaveURL(/\/members$/);
  await expect(page.getByLabel('Search members')).toHaveValue('May');
  await expect(page.locator('[data-person-row]')).toHaveCount(1);
  expect(queries.at(-1)!.get('q')).toBe('May');
  // Back returns to the profile, then to the drawer it came from.
  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'Maya Seed' })).toBeVisible();
  await page.goBack();
  await expect(drawer(page)).toBeVisible();
});

test('Edit details opens the Manage tab, what is typed is asked about, and closing goes back to the profile', async ({ page }) => {
  await directory(page, [person('m-maya', 'Maya')]);
  await profiles(page, { 'm-maya': maya() });
  await devLogin(page, 'coordinator');
  await page.goto('/members/m-maya');
  await page.getByRole('button', { name: 'Actions for Maya Seed' }).click();
  await page.getByRole('menuitem', { name: 'Edit details…' }).click();
  await drawer(page).getByLabel('Major', { exact: true }).fill('Mathematics');
  // Another tab keeps it, and leaving for the profile asks first.
  await drawer(page).getByRole('tab', { name: 'Overview' }).click();
  await drawer(page).getByRole('link', { name: 'Open profile' }).click();
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  await ask.getByRole('button', { name: 'Keep editing' }).click();
  await drawer(page).getByRole('tab', { name: 'Manage' }).click();
  await expect(drawer(page).getByLabel('Major', { exact: true })).toHaveValue('Mathematics');
  await page.keyboard.press('Escape');
  await ask.getByRole('button', { name: 'Discard changes' }).click();
  await expect(page).toHaveURL(/\/members\/m-maya$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Maya Seed' })).toBeVisible();
});

test("Undo It's them: the reason when it can't be done, a failure that stays in view, then done", async ({ page }) => {
  const people = { 'm-maya': maya() };
  await profiles(page, people);
  let refuse = true;
  await page.route('**/api/people/merges/mg-1/undo', (route) => {
    if (refuse) return route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'Nothing was changed: this can’t be undone now. Reload and try again.' } } });
    people['m-maya'] = maya({ merges: [], figures: { rsvp: 3, attended: 1, hosted: 1, rate: { attended: 1, of: 2 } } });
    return route.fulfill({ json: { ok: true, events: 2, personId: 'a-may', member: null } });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/members/m-maya');
  // openFold doesn't wait for a section that isn't there yet.
  await expect(page.locator('.profile').getByRole('button', { name: /^About/ })).toBeVisible();
  await openFold(page.locator('.profile'), /^About/);
  await expect(page.locator('[data-merge="mg-2"]')).toContainText('Can’t be undone: This email is on their member record');
  await expect(page.locator('[data-merge="mg-2"]').getByRole('button')).toHaveCount(0);

  const open = page.getByRole('button', { name: 'Undo: May S. is not Maya Seed' });
  const dialog = page.getByRole('dialog', { name: "Undo It's them" });
  await open.click();
  await expect(dialog).toContainText('2 events under maya.s@home.example leave Maya Seed’s timeline.');
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(open).toBeFocused();
  await open.click();
  await dialog.getByRole('button', { name: 'Undo', exact: true }).click();
  await expect(dialog.getByRole('alert')).toContainText('Nothing was changed');
  await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 1 });
  refuse = false;
  await dialog.getByRole('button', { name: 'Undo', exact: true }).click();
  const said = page.locator('[data-merge-undone]');
  await expect(said).toHaveText(/May S\. is separate from Maya Seed again\. 2 events moved back to them\. Open May S\.’s profile/);
  await expect(said).toBeFocused();
  await expect(said.getByRole('link')).toHaveAttribute('href', '/members/a-may');
  await expect(page.locator('[data-stat="attendance-rate"] .stat-tile-value')).toHaveText('50%');
  expect(await overflow(page)).toEqual([]);
});

test('A removed member, a potential alum and an attendee say what they are', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  const removal = { personId: 'm-maya', state: 'removed' as const, removedAt: '2026-12-11T20:00:00.000Z', removedBy: 'Seed Owner', undoUntil: '2027-01-10T20:00:00.000Z', access: { state: 'none' as const, message: 'No Cloudflare access to revoke.' }, accounts: [], registeredAgainOn: null, mismatch: null };
  const none = { rsvp: 0, attended: 0, hosted: 0, rate: { attended: 0, of: 0 } };
  await profiles(page, {
    'm-maya': maya({ kind: 'removed', removal, potentialAlum: { markedAt: '2026-12-11T20:00:00.000Z', markedBy: 'Seed Owner', note: null } }),
    'm-old': maya({ id: 'm-old', kind: 'removed', name: 'Olive Seed', member: null, joinedTerm: null, emails: [], merges: [], past: { personId: 'm-old', name: 'Olive Seed', removedAt: '2026-10-01T20:00:00.000Z', undoEndedAt: '2026-10-31T20:00:00.000Z', potentialAlum: true } }),
    'a-may': maya({ id: 'a-may', kind: 'attendee', name: 'May S.', member: null, joinedTerm: null, firstSeenAt: '2026-04-02T20:00:00.000Z', figures: none, events: [], merges: [], emails: [{ email: 'maya.s@home.example', source: 'luma', confirmedBy: null, confirmedAt: null }] }),
  });
  await devLoginOwner(page);
  await page.goto('/members/m-maya');
  await expect(page.locator('[data-profile-chips]')).toHaveText('RemovedPotential alum');
  await expect(page.locator('[data-profile-removal]')).toHaveText('Undo until Jan 10, 2027');
  await page.getByRole('button', { name: 'Actions for Maya Seed' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Clear potential alum', 'Undo removal', 'Delete permanently…']);
  await page.keyboard.press('Escape');

  await page.goto('/members/m-old');
  await expect(page.locator('[data-profile-removal]')).toHaveText('Undo ended Oct 31, 2026');
  await page.getByRole('button', { name: 'Actions for Olive Seed' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Clear potential alum…', 'Delete permanently…']);

  await page.goto('/members/a-may');
  await expect(page.locator('[data-profile-chips]')).toHaveText('Attendee');
  await expect(page.locator('[data-profile-facts]')).toHaveText('first seen Apr 2, 2026');
  await expect(page.locator('[data-stat="attendance-rate"]')).toContainText('Nothing to count yet');
  await expect(timeline(page)).toContainText('No events yet.');
  await expect(page.getByRole('button', { name: /^Actions for/ })).toHaveCount(0);
});

test('Delete from the profile: the page says so, and the address has no profile any more', async ({ page }) => {
  const people: Parameters<typeof profiles>[1] = { 'm-maya': maya() };
  await directory(page, [person('m-maya', 'Maya')]);
  await profiles(page, people);
  await page.route('**/api/members/m-maya/delete-preview', (route) => route.fulfill({ json: { erased: [], kept: [], fingerprint: 'none' } }));
  await page.route('**/api/members/m-maya/delete', (route) => {
    delete people['m-maya'];
    return route.fulfill({ json: { ok: true, accounts: [], access: { state: 'none', message: 'No Cloudflare access to revoke.' }, attendanceKept: [] } });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/members/m-maya');
  await page.getByRole('button', { name: 'Actions for Maya Seed' }).click();
  await page.getByRole('menuitem', { name: 'Delete permanently…' }).click();
  const dialog = page.getByRole('dialog', { name: 'Permanently delete Maya Seed' });
  await dialog.getByLabel('Type “Maya Seed” to confirm').fill('Maya Seed');
  await dialog.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(page.locator('[data-member-outcome]')).toContainText('Maya Seed is permanently deleted.');
  await expect(page.getByText('No profile here')).toBeVisible();
  await expect(page.getByText('A person who was deleted has no profile')).toBeVisible();
  await page.locator('[data-record-back]').click();
  await settle(page);
  await expect(page).toHaveURL(/\/members$/);
});

test('A member with two officer accounts has both, and their old addresses lead to the member', async ({ page }) => {
  const account = (id: string, title: string) => ({ id, name: 'Maya Seed', title, subteams: [], email: `${id}@uw.example`, memberId: 'm-maya' });
  const officers = [account('user-x', 'Treasurer'), account('user-y', 'Events desk')];
  await directory(page, [person('m-maya', 'Maya')], { officers });
  await profiles(page, { 'm-maya': maya({ officers: officers.map(({ id, name, title }) => ({ id, name, title, isOwner: false, match: null })) }) });
  await devLogin(page, 'officer');
  await page.goto('/members');
  await expect(page.locator('[data-officer-badge]')).toHaveText('Officer · 2, 2 accounts');
  await page.goto('/members?person=user-y');
  await expect(page).toHaveURL(/person=m-maya$/);
  for (const [title, id] of [['Treasurer', 'user-x'], ['Events desk', 'user-y']]) await expect(drawer(page).getByRole('link', { name: `Officer profile: ${title}` })).toHaveAttribute('href', `/officers?person=${id}`);
  expect(await overflow(page)).toEqual([]);
  await page.goto('/members/user-y');
  await expect(page).toHaveURL(/\/members\/m-maya$/);
  await expect(page.locator('[data-profile-chips]')).toHaveText('MemberOfficer · 2, 2 accounts');
  await expect(page.getByRole('button', { name: /^About/ })).toContainText('2 officer accounts');
  await openFold(page.locator('.profile'), /^About/);
  for (const [title, id] of [['Treasurer', 'user-x'], ['Events desk', 'user-y']]) await expect(page.getByRole('link', { name: `Maya Seed, ${title}` })).toHaveAttribute('href', `/officers?person=${id}`);
  expect(await overflow(page)).toEqual([]);
});

test('An officer with no profile: a list that fails to load can be tried again', async ({ page }) => {
  const officer = { id: 'user-solo', name: 'Sol Okafor', title: 'VP Outreach', subteams: ['Outreach'], email: 'sol@uw.example', memberId: null };
  await directory(page, [], { officers: [officer], officerRows: [officer], total: 1 });
  await profiles(page, {});
  let fail = true;
  await page.route(/\/api\/members\?/, (route) => (fail ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The list failed.' } } }) : route.fallback()));
  await devLogin(page, 'officer');
  await page.goto('/members/user-solo');
  await expect(page.locator('.profile').getByRole('alert')).toContainText('The list failed.');
  fail = false;
  await page.locator('.profile').getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { level: 2, name: 'Sol Okafor' })).toBeVisible();
});

test("A plain officer is told only that a removed member's page isn't available", async ({ page }) => {
  await directory(page, []);
  await page.route('**/api/people/m-gone', (route) => route.fulfill({ status: 404, json: { error: { code: 'not_found', message: "This page isn't available to you." } } }));
  await devLogin(page, 'officer');
  await page.goto('/members/m-gone');
  await expect(page.locator('.profile [data-state="error"]')).toHaveText("This page isn't available to you.");
});
