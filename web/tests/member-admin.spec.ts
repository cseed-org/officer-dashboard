import { test, expect, type Page } from '@playwright/test';
import { devLogin, devLoginOwner, overflow, ownerLoginAvailable, THEMES, useTheme } from './helpers';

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

async function standIn(page: Page, opts: { refuse?: string } = {}) {
  const members = [person('m-ada', 'Ada', 'ada.seed@uw.example'), person('m-bo', 'Bo', 'bo.seed@uw.example')];
  const removed = new Set<string>();
  const alums = new Set<string>();
  const calls: string[] = [];
  const state = { refuse: opts.refuse ?? '' };
  const access = { state: 'queued', message: 'Cloudflare: queued. The Access sync removes them on its next run.' };
  const removal = (id: string) => ({ personId: id, state: 'removed', removedAt: '2026-12-11T20:00:00.000Z', removedBy: 'Seed Owner', undoUntil: '2027-01-10T20:00:00.000Z', access });
  const alum = (id: string) => (alums.has(id) ? { markedAt: '2026-12-11T20:00:00.000Z', markedBy: 'Seed Owner', note: null } : null);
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
        },
      });
    }
    const i = members.findIndex((m) => m.person_id === id);
    if (method !== 'GET') calls.push(`${method} ${action}`);
    if (state.refuse && method === 'POST') return route.fulfill({ status: 502, json: { error: { code: 'internal', message: state.refuse } } });
    if (action === 'remove') {
      removed.add(id);
      return route.fulfill({ json: { removal: removal(id) } });
    }
    if (action === 'restore') {
      removed.delete(id);
      return route.fulfill({ json: { member: members[i] } });
    }
    if (action === 'delete') {
      expect(route.request().postDataJSON()).toEqual({ confirmName: `${members[i]!.first_name} Seed` });
      members.splice(i, 1);
      return route.fulfill({ json: { ok: true, access: { state: 'none', message: 'No Cloudflare access to revoke.' } } });
    }
    if (action === 'potential-alum') {
      if (method === 'PUT') alums.add(id);
      else alums.delete(id);
      return route.fulfill({ json: { potentialAlum: alum(id) } });
    }
    return route.fulfill({ json: { member: members[i], removal: removed.has(id) ? removal(id) : null, potentialAlum: alum(id) } });
  });
  return { calls, state };
}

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
    const api = await standIn(page);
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
    await shot('remove');
    await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
    const result = page.locator('[data-member-outcome]');
    await expect(result).toContainText('Ada Seed is removed. Cloudflare: queued.');
    await expect(result).toBeFocused();
    await expect(row(page, 'm-ada')).toHaveCount(0);
    await shot('removed-notice');
    expect(await overflow(page)).toEqual([]);

    await page.getByLabel('Show removed').check();
    await expect(page.getByRole('heading', { name: '1 removed member' })).toBeVisible();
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
    await shot('delete');
    await go.click();
    await expect(result).toContainText('Ada Seed is permanently deleted. No Cloudflare access to revoke.');
    await expect(result.getByRole('button', { name: 'Undo' })).toHaveCount(0);
    await expect(row(page, 'm-ada')).toHaveCount(0);
    expect(api.calls).toEqual(['POST remove', 'POST restore', 'POST delete']);
    expect(await overflow(page)).toEqual([]);
  });
}

test('A refusal from Cloudflare is shown and nothing is removed', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'needs the owner sign-in');
  await devLoginOwner(page);
  const refusal = 'Cloudflare D1 refused, so nothing was changed. Cloudflare said: D1 is read-only';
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
