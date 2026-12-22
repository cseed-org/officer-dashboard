import { expect, test, type Page } from '@playwright/test';
import type { DesignRequestsListResponse } from '../src/lib/contracts';
import { devLogin, escapeSaved, openDialog, overflow, settle, watchErrors } from './helpers';

/**
 * V0.10 PersonDrawer, the one side drawer every people page opens: from a row on Board
 * Members, Members and External Contacts; deep-linked with ?person=<id> (old ?id= links land
 * on it too); Esc and Back close it, Forward reopens it, focus returns to the row; edits work
 * from its Manage tab; and on phones it fills the screen.
 */

/** On phones (< 768px) the drawer covers the whole viewport. */
async function expectFullScreenOnPhone(page: Page) {
  const vw = page.viewportSize()!.width;
  // Polled: the drawer slides in, so an early box is mid-animation.
  const box = async () => {
    const b = await openDialog(page).boundingBox();
    return b ? [Math.round(b.x), Math.round(b.width)] : null;
  };
  if (vw < 768) await expect.poll(box).toEqual([0, vw]);
  else await expect.poll(async () => ((await box())?.[1] ?? vw) < vw).toBe(true);
  expect(await overflow(page)).toEqual([]);
}

test('Board Members: open from the list, stats and activity, edit, Esc, Back and Forward', async ({ page }) => {
  const errors = watchErrors(page);
  // Activity lists the newest eight, so look for one Priya has just made, not a seeded one.
  const title = `Recap slides ${Date.now()}`;
  await devLogin(page, 'officer');
  const made = await page.request.post('/api/design-requests', { data: { title, type: 'slides', brief: 'Slides for the recap.' } });
  expect(made.ok(), await made.text()).toBe(true);
  await devLogin(page, 'coordinator');
  const design = await page.request.get('/api/design-requests');
  await expect(design).toBeOK();
  const { items }: DesignRequestsListResponse = await design.json();
  const openDesign = items.filter((r) => r.stage !== 'delivered' &&
    (r.requester.id === 'user-priya' || r.assignee?.id === 'user-priya')).length;
  expect(openDesign).toBeGreaterThanOrEqual(2); // Priya's two open seed requests.
  await page.goto('/officers');
  await settle(page);

  const name = page.locator('[data-section="officers"]').getByRole('button', { name: 'Priya Shah', exact: true });
  await name.click();
  await expect(page).toHaveURL(/\/officers\?person=user-priya$/);
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Priya Shah' })).toBeFocused();
  await expectFullScreenOnPhone(page);
  // Check the drawer's aggregate against the design board, including any added requests.
  const stats = d.locator('[data-person-stats]');
  await expect(stats).toContainText('Open design requests');
  await expect(stats.locator('div', { hasText: 'Open design requests' }).locator('dd')).toHaveText(String(openDesign));
  await d.getByRole('tab', { name: 'Activity', exact: true }).click();
  await expect(d.locator('[data-person-activity]')).toContainText(title);

  // Esc closes, drops ?person and gives focus back to the name in the row.
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
  await expect(name).toBeFocused();

  // Back closes a drawer opened from the list; Forward opens it again.
  await name.click();
  await expect(openDialog(page)).toHaveCount(1);
  await page.goBack();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
  await expect(page.locator('html')).not.toHaveClass(/has-modal/); // the panel has heard that it closed
  await page.goForward();
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Priya Shah' })).toBeVisible();

  // Edit from the Manage tab (Edit officers changes teams, title, term).
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  const role = openDialog(page).getByLabel('Title', { exact: true });
  await role.fill('VP Events (acting)');
  await openDialog(page).getByRole('button', { name: 'Save changes' }).click();
  await expect(openDialog(page).getByRole('status')).toContainText('Saved');
  await expect(page.locator('[data-section="officers"]')).toContainText('VP Events (acting)');
  await role.fill('VP Events');
  await openDialog(page).getByRole('button', { name: 'Save changes' }).click();
  await expect(openDialog(page).getByRole('status')).toContainText('Saved');
  expect(errors).toEqual([]);
});

test('Board Members: a deep link opens the drawer and closing keeps you on the page', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/officers?person=user-riley');
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Riley Park' })).toBeVisible();
  // Officers see no Manage tab and no phone numbers.
  await expect(d.getByRole('tab', { name: 'Manage' })).toHaveCount(0);
  await expect(d).toContainText('Visible to people with Edit officers');
  await d.getByRole('button', { name: 'Close' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
});

test('Members: a row opens the drawer and old ?id= links land on ?person=', async ({ page }) => {
  const member = {
    person_id: 'person-7', first_name: 'Rowan', last_name: 'Ito', preferred_name: 'Ro', uw_email: 'rowan@uw.example', cs_email: null, personal_email: null,
    major: 'Design', grad_year: '2028', campus: 'Seattle', pronouns: 'they/them', demographics: null, join_date: '2026-09-30', agreed_to_membership_agreement: 1, has_been_cseed_officer: 0,
  };
  await page.route('**/api/members?*', (route) =>
    route.fulfill({ json: { officers: [], officerRows: [], items: [member], total: 1, offset: 0, limit: 25, connected: true, lastSync: Date.now(), syncError: '', facets: { campus: ['Seattle'], grad_year: ['2028'] } } }),
  );
  await page.route('**/api/members/person-7', (route) => route.fulfill({ json: { member } }));
  await devLogin(page, 'officer');
  await page.goto('/members');
  await settle(page);
  // A click on the row outside the name (here the avatar) opens it too.
  await page.locator('[data-person-row="person-7"] .avatar').click();
  await expect(page).toHaveURL(/\/members\?person=person-7$/);
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Rowan Ito' })).toBeVisible();
  await expect(d).toContainText('Goes by Ro');
  await expectFullScreenOnPhone(page);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/members$/);

  await page.goto('/members?id=person-7');
  await expect(page).toHaveURL(/\/members\?person=person-7$/);
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Rowan Ito' })).toBeVisible();
});

test('Members: an officer with no membership record opens in the drawer, not on another page', async ({ page }) => {
  const officer = { id: 'user-solo', name: 'Sol Okafor', title: 'VP Outreach', subteams: ['Outreach'], email: 'sol@uw.example', memberId: null };
  await page.route('**/api/members?*', (route) =>
    route.fulfill({ json: { officers: [officer], officerRows: [officer], items: [], total: 1, offset: 0, limit: 25, connected: true, lastSync: Date.now(), syncError: '', facets: { campus: [], grad_year: [] } } }),
  );
  let memberLookups = 0;
  await page.route('**/api/members/user-solo', (route) => {
    memberLookups++;
    return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Not found' } } });
  });
  await page.route('**/api/officers/user-solo/activity', (route) =>
    route.fulfill({ json: { stats: { eventsHosted: 3, openDesign: 1, openPurchases: 0 }, items: [] } }),
  );
  await devLogin(page, 'officer');
  await page.goto('/members');
  await settle(page);
  await page.getByLabel('Search members').fill('Sol');
  const row = page.locator('[data-officer-row="user-solo"]');
  // Both the name and the rest of the row open the drawer on Members.
  for (const [target, close] of [
    [row.getByRole('button', { name: 'Sol Okafor', exact: true }), 'escape'],
    [row.locator('.avatar'), 'back'],
  ] as const) {
    await target.click();
    await expect(page).toHaveURL(/\/members\?person=user-solo$/);
    const d = openDialog(page);
    await expect(d.getByRole('heading', { level: 2, name: 'Sol Okafor' })).toBeVisible();
    await expect(d.locator('[data-person-stats]').locator('div', { hasText: 'Events hosted' }).locator('dd')).toHaveText('3');
    await expect(d.getByRole('link', { name: 'Officer profile' })).toHaveAttribute('href', '/officers?person=user-solo');
    await expectFullScreenOnPhone(page);
    if (close === 'back') await page.goBack();
    else await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
    // Still on Members with the search kept.
    await expect(page).toHaveURL(/\/members$/);
    await expect(page.getByLabel('Search members')).toHaveValue('Sol');
  }
  // A deep link resolves the officer too, without asking for a member record.
  await page.goto('/members?person=user-solo');
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Sol Okafor' })).toBeVisible();
  expect(memberLookups).toBe(0);
});

test('External Contacts: open, stats, edit in a record pop-up, Back closes', async ({ page }) => {
  await devLogin(page, 'officer');
  const name = `Drawer ${Date.now().toString(36)}`;
  const made = await page.request.post('/api/contacts', { data: { name, org: 'Drawer Labs', type: 'mentor', email: 'drawer@example.org' } });
  const id = (await made.json()).contact.id as string;
  try {
    await page.goto('/contacts');
    await settle(page);
    await page.locator(`[data-person-row="${id}"]`).getByRole('button', { name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/contacts\\?person=${id}$`));
    const d = openDialog(page);
    await expect(d.getByRole('heading', { level: 2, name })).toBeFocused();
    await expect(d.locator('[data-person-stats]')).toContainText('Outreach logged');
    await expect(d.getByRole('link', { name: 'Email' })).toHaveAttribute('href', 'mailto:drawer@example.org');
    await expectFullScreenOnPhone(page);
    await d.getByRole('tab', { name: 'Edit', exact: true }).click();
    await d.getByLabel('Role').fill('Mentor lead');
    await d.getByRole('button', { name: 'Save contact' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await escapeSaved(page, '#contact-edit');
    await expect(d).toContainText('Mentor lead · Drawer Labs');
    await page.goBack();
    await expect(openDialog(page)).toHaveCount(0);
    await expect(page).toHaveURL(/\/contacts$/);
  } finally {
    await page.request.delete(`/api/contacts/${id}`);
  }
});

test('Buildspace builder: every drawer tab is reachable, with a visible cue when the strip is clipped (R-6)', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/buildspace-launchpad?person=bs-person-01');
  await settle(page);
  const d = openDialog(page);
  const wrap = d.locator('.person-tabs');
  const strip = wrap.locator('.tabs');
  const tabs = strip.getByRole('tab');
  await expect(tabs).toHaveCount(6);
  const clipped = await strip.evaluate((el) => el.scrollWidth > el.clientWidth + 1);
  if (clipped) {
    // At the start the end is cut: it fades and shows an arrow; the start shows neither.
    await expect(wrap).toHaveAttribute('data-scroll-end', 'true');
    await expect(wrap).not.toHaveAttribute('data-scroll-start', /.*/);
    await expect(wrap.locator('.person-tabs-arrow.is-end')).toBeVisible();
    await expect(wrap.locator('.person-tabs-arrow.is-start')).toBeHidden();
    expect(await strip.evaluate((el) => getComputedStyle(el).maskImage || (getComputedStyle(el) as any).webkitMaskImage)).toContain('gradient');
    // The arrow pages the strip; then the start is cut instead.
    await wrap.locator('.person-tabs-arrow.is-end').click();
    await expect(wrap).toHaveAttribute('data-scroll-start', 'true');
    await expect(wrap.locator('.person-tabs-arrow.is-start')).toBeVisible();
    await wrap.locator('.person-tabs-arrow.is-start').click();
    await expect.poll(() => strip.evaluate((el) => el.scrollLeft)).toBe(0);
  }
  // Keyboard: End selects the last tab and scrolls it fully into the strip.
  await tabs.first().focus();
  await page.keyboard.press('End');
  const last = strip.getByRole('tab', { name: 'Add entry', exact: true });
  await expect(last).toHaveAttribute('aria-selected', 'true');
  const inView = () => last.evaluate((t) => {
    const s = t.closest('.tabs')!.getBoundingClientRect(), r = t.getBoundingClientRect();
    return r.left >= s.left - 1 && r.right <= s.right + 1;
  });
  await expect.poll(inView).toBe(true);
  // Every tab can be clicked (each scrolls into view first).
  for (const name of ['Overview', 'Timeline', 'Requests', 'Purchases', 'Absences', 'Add entry']) {
    await strip.getByRole('tab', { name, exact: true }).click();
    await expect(strip.getByRole('tab', { name, exact: true })).toHaveAttribute('aria-selected', 'true');
  }
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('Members: an officer summary says when the activity cannot be loaded', async ({ page }) => {
  const officer = { id: 'user-solo', name: 'Sol Okafor', title: 'VP Outreach', subteams: ['Outreach'], email: 'sol@uw.example', memberId: null };
  await page.route('**/api/members?*', (route) =>
    route.fulfill({ json: { officers: [officer], officerRows: [officer], items: [], total: 1, offset: 0, limit: 25, connected: true, lastSync: Date.now(), syncError: '', facets: { campus: [], grad_year: [] } } }),
  );
  await page.route('**/api/officers/user-solo/activity', (route) => route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The activity failed.' } } }));
  await devLogin(page, 'officer');
  await page.goto('/members?person=user-solo');
  const d = openDialog(page);
  await expect(d.locator('[data-person-stats]').locator('div', { hasText: 'Events hosted' }).locator('dd')).toHaveText('—');
  await d.getByRole('tab', { name: 'Activity' }).click();
  await expect(d.getByRole('alert')).toContainText('The activity failed.');
});
