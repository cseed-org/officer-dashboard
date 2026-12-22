import { expect, test, type Page } from '@playwright/test';
import { devLogin, devLoginSkipTour, devSignIn, isPhone, markTourSeen, ownerLoginAvailable, settle, useTheme, watchErrors } from './helpers';
import { drawn, openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/**
 * The Settings pop-up (ui/settings, ui/shell/SettingsHost.tsx; tidy spec §11): how it opens, what
 * is in it for whom, search, unsaved changes, Escape, and links to it. What each panel does is in
 * that panel's own spec.
 */
const list = (page: Page) => settingsDialog(page).getByRole('navigation', { name: 'Settings' });
const item = (page: Page, id: string) => list(page).locator(`[data-panel="${id}"]`);
const search = (page: Page) => settingsDialog(page).getByLabel('Search settings');
/** The gear, in the side menu (on a phone, behind the menu button). */
async function gear(page: Page) {
  if (isPhone(page)) await page.locator('[data-nav-toggle]').click();
  return page.locator('[data-nav="settings"]');
}

test('the gear opens Settings over the page, which stays where it was', async ({ page }) => {
  const errors = watchErrors(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/events?view=month');
  await settle(page);
  const before = page.url();
  await (await gear(page)).click();
  await expect(settingsDialog(page)).toBeVisible();
  expect(page.url()).toBe(before);
  // A phone starts on the list; wider screens show a panel beside it.
  if (isPhone(page)) await expect(settingsPanel(page, 'profile')).toBeHidden();
  else await expect(settingsPanel(page, 'profile')).toBeVisible();
  await settingsDialog(page).getByRole('button', { name: 'Close settings' }).first().click();
  await expect(settingsDialog(page)).toHaveCount(0);
  expect(page.url()).toBe(before);
  expect(errors).toEqual([]);
});

test('the profile name opens Profile; the last panel reopens from the gear', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await page.goto('/members');
  await openSettings(page, 'time-zone');
  await page.locator('dialog[data-settings]').press('Escape');
  if (isPhone(page)) await page.locator('dialog[data-settings]').press('Escape');
  await expect(settingsDialog(page)).toHaveCount(0);

  await (await gear(page)).click();
  if (!isPhone(page)) await expect(settingsPanel(page, 'time-zone')).toBeVisible();
  await settingsDialog(page).getByRole('button', { name: 'Close settings' }).first().click();

  if (isPhone(page)) await page.locator('[data-nav-toggle]').click();
  await page.locator('[data-user-chip]').click();
  await expect(settingsPanel(page, 'profile')).toBeVisible();
});

test('Ctrl + comma opens it, and not over another pop-up', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'A keyboard shortcut');
  await devLoginSkipTour(page, 'officer');
  await page.goto('/members');
  await settle(page);
  await page.keyboard.press('Control+k');
  await expect(page.locator('dialog.palette')).toBeVisible();
  await page.keyboard.press('Control+,');
  await expect(settingsDialog(page)).toHaveCount(0);
  await page.keyboard.press('Escape');
  await page.keyboard.press('Control+,');
  await expect(settingsDialog(page)).toBeVisible();
});

test('an address opens its panel, old addresses included, and a missing permission is said', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  const cases: [address: string, panel: string][] = [
    ['/settings#club-links', 'club-links'],
    ['/settings#club-location', 'organization'],
    ['/settings#sign-in-list', 'sign-in-list'],
    ['/settings#advanced', 'sign-in-list'],
    ['/admin', 'accounts'],
    ['/admin/tokens', 'service-tokens'],
    ['/admin/audit', 'audit-log'],
    ['/officers?tab=access', 'accounts'],
    ['/officers?tab=tokens', 'service-tokens'],
    ['/officers?tab=audit', 'audit-log'],
    ['/setup#sign-in-list', 'sign-in-list'],
    ['/settings?google=retired', 'calendar'],
  ];
  for (const [address, panel] of cases) {
    await page.goto('about:blank');
    await page.goto(address);
    await expect(settingsPanel(page, panel), address).toBeVisible();
  }
  // Coordination has no Manage connections: the link says so, and nothing is asked of the server.
  const asked: string[] = [];
  page.on('request', (r) => /\/api\/(setup|settings|admin\/agents)/.test(r.url()) && asked.push(r.url()));
  await page.goto('about:blank');
  await page.goto('/settings#drive');
  await expect(settingsDialog(page).locator('[data-settings-missing="google-accounts"]')).toContainText('needs the Manage connections permission');
  expect(asked).toEqual([]);
});

test.describe('who has what', () => {
  const MINE = ['profile', 'time-zone', 'agents', 'tour', 'appearance', 'calendar'];
  const people: [who: string, sign: { as?: string; user?: string }, more: string[]][] = [
    ['the owner', { as: 'owner' }, ['organization', 'teams', 'club-links', 'welcome-pictures', 'discord', 'luma', 'accounts', 'sign-in-list', 'service-tokens', 'audit-log', 'connections', 'google-accounts', 'backups', 'install-steps']],
    ['Coordination', { as: 'coordinator' }, ['organization', 'club-links', 'welcome-pictures', 'accounts', 'sign-in-list', 'service-tokens', 'audit-log']],
    ['Operations', { as: 'officer' }, []],
    ['Design', { user: 'user-riley' }, []],
    ['Events', { user: 'user-priya' }, []],
    ['Build and Events', { user: 'user-ava' }, []],
  ];
  for (const [who, sign, usual] of people) {
    test(`${who}: the list, and no request the server refuses`, async ({ page }) => {
      test.skip(sign.as === 'owner' && !ownerLoginAvailable, 'Requires local owner sign-in');
      const refused: string[] = [];
      page.on('response', (r) => r.status() === 403 && refused.push(r.url()));
      await devSignIn(page, sign, '/settings');
      await markTourSeen(page);
      await expect(settingsDialog(page)).toBeVisible();
      await settle(page);
      // Officer calendars is there only on a server that offers them.
      const offered = usual.includes('google-accounts') && (await (await page.request.get('/api/me/calendar')).json()).calendarModeAvailable;
      const more = offered ? usual.flatMap((id) => (id === 'luma' ? [id, 'officer-calendars'] : [id])) : usual;
      const ids = async () => list(page).locator('[data-panel]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.panel));
      await expect.poll(ids).toEqual([...MINE, ...more]);
      // A group shows only when there is something in it.
      await expect(list(page).getByRole('heading', { name: 'Organization' })).toHaveCount(more.includes('organization') ? 1 : 0);
      await expect(list(page).getByRole('heading', { name: 'Admin' })).toHaveCount(more.includes('accounts') ? 1 : 0);
      for (const id of [...MINE, ...more]) {
        await openSettings(page, id);
        await expect(settingsDialog(page).locator('.st-b [aria-busy="true"]'), id).toHaveCount(0);
        await expect(settingsDialog(page).locator('.st-b .state--error, .st-b [data-error-state]'), id).toHaveCount(0);
      }
      expect(refused).toEqual([]);
    });
  }
});

test('search finds a setting inside a panel and goes to it', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/settings');
  await expect(settingsDialog(page)).toBeVisible();
  if (isPhone(page) && (await settingsDialog(page).getAttribute('data-at')) === 'panel') await settingsDialog(page).getByRole('button', { name: 'All settings' }).click();
  await search(page).fill('notion');
  await expect(list(page).locator('[data-panel]')).toHaveCount(1);
  await expect(item(page, 'club-links')).toContainText('Notion');
  await search(page).press('Enter');
  await expect(settingsPanel(page, 'club-links')).toBeVisible();
  await expect(settingsDialog(page).locator('[data-found]')).toContainText('Notion');

  if (isPhone(page)) await settingsDialog(page).getByRole('button', { name: 'All settings' }).click();
  await search(page).fill('zzzz');
  await expect(list(page).getByText('No setting called “zzzz”.')).toBeVisible();
  // What the person can't use isn't offered.
  await search(page).fill('webhook');
  await expect(list(page).locator('[data-panel]')).toHaveCount(0);
});

test('Escape closes an open menu, then the search, then (phone) the panel, then Settings', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/members');
  await openSettings(page, 'accounts');
  if (!isPhone(page)) await search(page).fill('acc');
  const row = settingsDialog(page).locator('[data-officer]').filter({ hasNotText: 'You' }).filter({ has: page.locator('.row-menu') }).first();
  await row.getByRole('button', { name: /^Actions for/ }).click();
  await expect(settingsDialog(page).getByRole('menu')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(settingsDialog(page).getByRole('menu')).toHaveCount(0);
  await expect(settingsDialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  if (isPhone(page)) await expect(item(page, 'accounts')).toBeFocused();
  else await expect(search(page)).toHaveValue('');
  await expect(settingsDialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(settingsDialog(page)).toHaveCount(0);
});

test('unsaved changes: one bar, leaving points at it, Discard and Save', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  const before = await (await page.request.get('/api/club/settings')).json();
  await page.goto('/members');
  await openSettings(page, 'organization');
  const dialog = settingsDialog(page);
  const bar = dialog.locator('[data-settings-bar]');
  const location = dialog.getByLabel('Club location');
  await expect(bar).toHaveCount(0);
  try {
    await location.fill('Somewhere else');
    await expect(bar).toContainText('You have unsaved changes');
    // Nothing leaves the panel: not the list, not Escape, not the close button.
    if (isPhone(page)) await dialog.getByRole('button', { name: 'All settings' }).click();
    else await item(page, 'profile').click();
    await expect(bar).toContainText('Save or discard these first');
    await expect(bar.getByRole('button', { name: 'Save' })).toBeFocused();
    await page.keyboard.press('Escape');
    await dialog.getByRole('button', { name: 'Close settings' }).last().click();
    await expect(settingsPanel(page, 'organization')).toBeVisible();
    await expect(location).toHaveValue('Somewhere else');

    await bar.getByRole('button', { name: 'Discard' }).click();
    await expect(bar).toHaveCount(0);
    await expect(location).toHaveValue(before.location);

    await location.fill('Kane Hall, Seattle');
    await bar.getByRole('button', { name: 'Save' }).click();
    await expect(dialog.locator('[data-settings-saved]')).toBeVisible();
    await expect(bar).toHaveCount(0);
    expect((await (await page.request.get('/api/club/settings')).json()).location).toBe('Kane Hall, Seattle');
    // Undone by hand, there is nothing to save.
    await location.fill('X');
    await expect(bar).toBeVisible();
    await location.fill('Kane Hall, Seattle');
    await expect(bar).toHaveCount(0);
  } finally {
    const { clubTimezone, location: was, orgName } = before;
    await page.request.put('/api/club/settings', { data: { clubTimezone, location: was, orgName } });
  }
});

test('after Discard the title takes the focus, but not from a field already in use', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/members');
  await openSettings(page, 'organization');
  const dialog = settingsDialog(page);
  const location = dialog.getByLabel('Club location');
  const discard = dialog.locator('[data-settings-bar]').getByRole('button', { name: 'Discard' });
  await location.fill('Somewhere else');
  await discard.click();
  await expect(dialog.locator('#st-title')).toBeFocused();

  await location.fill('Somewhere else');
  const id = (await location.getAttribute('id'))!;
  await discard.evaluate((button: HTMLElement, field) => {
    // Runs just before the pop-up's own frame.
    requestAnimationFrame(() => document.getElementById(field)!.focus());
    button.click();
  }, id);
  await drawn(page);
  await expect(location).toBeFocused();
});

test('a half-typed new team is asked about before leaving', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await devLoginSkipTour(page, 'owner');
  await page.goto('/members');
  await openSettings(page, 'teams');
  const dialog = settingsDialog(page);
  await dialog.getByLabel('Team name').fill('Outreach');
  await expect(dialog.locator('[data-settings-bar]')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Close settings' }).last().click();
  await expect(dialog.locator('[data-settings-bar]')).toContainText('Save or discard these first');
  await dialog.getByRole('button', { name: 'Discard' }).click();
  await dialog.getByRole('button', { name: 'Close settings' }).last().click();
  await expect(dialog).toHaveCount(0);
});

test('the palette opens Settings in place', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'Same palette at every size');
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/members');
  await settle(page);
  await page.keyboard.press('Control+k');
  await page.getByRole('combobox', { name: 'Search requests, events and pages' }).fill('officer access');
  await page.locator('[role="option"][data-href^="/settings"]').first().click();
  await expect(settingsPanel(page, 'accounts')).toBeVisible();
  await expect(page).toHaveURL(/\/members$/);
});

test('focus stays inside, and returns to the gear', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'Keyboard');
  await devLoginSkipTour(page, 'officer');
  await page.goto('/members');
  await settle(page);
  await page.locator('[data-nav="settings"]').focus();
  await page.keyboard.press('Enter');
  await expect(settingsDialog(page)).toBeVisible();
  // The arrows walk the list; Enter opens what they reach.
  await expect(item(page, 'profile')).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(item(page, 'time-zone')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(settingsPanel(page, 'time-zone')).toBeVisible();
  for (let i = 0; i < 30; i++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !document.activeElement || document.activeElement === document.body || !!document.activeElement.closest('dialog[data-settings]'))).toBe(true);
  }
  await page.keyboard.press('Escape');
  await expect(page.locator('[data-nav="settings"]')).toBeFocused();
});

for (const theme of ['light', 'dark'] as const) {
  test(`nothing runs off the edge of any panel (${theme})`, async ({ page }) => {
    await useTheme(page, theme);
    await devLogin(page, ownerLoginAvailable ? 'owner' : 'coordinator');
    await page.goto('/settings');
    await expect(settingsDialog(page)).toBeVisible();
    const ids = await list(page).locator('[data-panel]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.panel!));
    for (const id of ids) {
      await openSettings(page, id);
      await expect(settingsDialog(page).locator('.st-b [aria-busy="true"]'), id).toHaveCount(0);
      const wide = await settingsDialog(page).evaluate((d) => {
        const b = d.querySelector('.st-b')!;
        return { body: b.scrollWidth - b.clientWidth, dialog: d.scrollHeight - d.clientHeight };
      });
      expect(wide.body, `${id} scrolls sideways`).toBeLessThanOrEqual(0);
      expect(wide.dialog, `${id} scrolls the pop-up itself`).toBeLessThanOrEqual(0);
    }
  });
}

test('reduced motion: nothing slides', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await devLoginSkipTour(page, 'officer');
  await page.goto('/settings');
  await expect(settingsDialog(page)).toBeVisible();
  const seconds = await settingsDialog(page).evaluate((d) => parseFloat(getComputedStyle(d).animationDuration));
  expect(seconds).toBeLessThanOrEqual(0.01);
});
