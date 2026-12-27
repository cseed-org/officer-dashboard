import { expect, test, type Page } from '@playwright/test';
import { devLoginSkipTour, ownerLoginAvailable, settle } from './helpers';
import { drawn, openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/**
 * Leaving the Settings pop-up (ui/settings/SettingsDialog.tsx, ui/shell/SettingsHost.tsx): while a
 * save runs, with something unsaved, and with the browser's Back and Forward.
 */
const phone = (page: Page) => page.viewportSize()!.width < 768;
const item = (page: Page, id: string) => settingsDialog(page).locator(`.st-list [data-panel="${id}"]`);
const bar = (page: Page) => settingsDialog(page).locator('[data-settings-bar]');
const close = (page: Page) => settingsDialog(page).getByRole('button', { name: 'Close settings' }).filter({ visible: true }).click();
async function gear(page: Page) {
  if (phone(page)) await page.locator('[data-nav-toggle]').click();
  await page.locator('[data-nav="settings"]').click();
  await expect(settingsDialog(page)).toBeVisible();
}
/** Home, then Members: somewhere for Back to go wrong. */
async function members(page: Page, as: 'officer' | 'coordinator' | 'owner' = 'officer') {
  await devLoginSkipTour(page, as);
  await page.goto('/');
  await page.goto('/members');
  await settle(page);
}
/** Club settings that take a while to fail. Nothing is written. */
const failingSave = (page: Page, after = 1200) =>
  page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    await new Promise((r) => setTimeout(r, after));
    await route.fulfill({ status: 500, json: { error: 'internal' } });
  });
/** Whether "Saved" shows from now on, however briefly: it goes away by itself. */
async function watchSaved(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { saved: boolean };
    const look = () => { if (document.querySelector('[data-settings-saved]')) w.saved = true; };
    w.saved = false;
    look();
    new MutationObserver(look).observe(document.body, { childList: true, subtree: true });
  });
  return async () => {
    await drawn(page);
    return page.evaluate(() => (window as unknown as { saved: boolean }).saved);
  };
}

test.describe('while saving', () => {
  test('Escape keeps Settings open, and a save that fails is seen', async ({ page }) => {
    await members(page, 'coordinator');
    await failingSave(page);
    await openSettings(page, 'organization');
    const dialog = settingsDialog(page);
    await dialog.getByLabel('Club location').fill('Somewhere else');
    const button = bar(page).getByRole('button', { name: 'Save' });
    await button.focus();
    await page.keyboard.press('Enter');
    await expect(bar(page)).toContainText('Saving…');
    // Save is off while it runs, so the focus it had moves to the panel's title.
    await expect(dialog.locator('#st-title')).toBeFocused();
    for (let i = 0; i < 3; i++) await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('alert').first()).toContainText('Request failed');
    await expect(dialog.getByLabel('Club location')).toHaveValue('Somewhere else');
    await expect(bar(page)).toBeVisible();
  });

  test('Escape is heard when the focus is on nothing', async ({ page }) => {
    await members(page, 'coordinator');
    await openSettings(page, 'organization');
    await settingsDialog(page).getByLabel('Club location').fill('Somewhere else');
    for (let i = 0; i < 3; i++) {
      await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
      await page.keyboard.press('Escape');
    }
    await expect(settingsDialog(page)).toBeVisible();
    await expect(bar(page)).toContainText('Save or discard these first');
  });

  for (const how of ['discarded', 'typed back'] as const) {
    test(`a save that failed and was ${how} never says Saved`, async ({ page }) => {
      await members(page, 'coordinator');
      await failingSave(page, 50);
      await openSettings(page, 'organization');
      const dialog = settingsDialog(page);
      const field = dialog.getByLabel('Club location');
      const was = await field.inputValue();
      const saidSaved = await watchSaved(page);
      await field.fill('Somewhere else');
      await bar(page).getByRole('button', { name: 'Save' }).click();
      await expect(dialog.getByRole('alert').first()).toContainText('Request failed');
      if (how === 'discarded') await bar(page).getByRole('button', { name: 'Discard' }).click();
      else await field.fill(was);
      await expect(bar(page)).toHaveCount(0);
      expect(await saidSaved()).toBe(false);
    });
  }

  test('a value the page itself refuses, typed back, never says Saved', async ({ page }) => {
    await members(page, 'coordinator');
    await openSettings(page, 'organization');
    const dialog = settingsDialog(page);
    const field = dialog.getByLabel('Organization name');
    const was = await field.inputValue();
    const saidSaved = await watchSaved(page);
    await field.fill('');
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await field.fill(was);
    await expect(bar(page)).toHaveCount(0);
    expect(await saidSaved()).toBe(false);
  });
});

test.describe('Back and Forward', () => {
  test('Back closes Settings and stays on the page; Forward opens it again', async ({ page }) => {
    await members(page);
    await gear(page);
    if (phone(page)) {
      await item(page, 'time-zone').click();
      await expect(settingsPanel(page, 'time-zone')).toBeVisible();
      await page.goBack();
      await expect(settingsPanel(page, 'time-zone')).toBeHidden();
      await expect(item(page, 'time-zone')).toBeFocused();
    }
    await page.goBack();
    await expect(settingsDialog(page)).toHaveCount(0);
    await expect(page).toHaveURL(/\/members$/);
    await page.goForward();
    await expect(settingsDialog(page)).toBeVisible();
    await page.goBack();
    await expect(settingsDialog(page)).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  });

  for (const how of ['the close button', 'Escape', 'a click outside'] as const) {
    test(`${how} leaves no entry behind`, async ({ page }) => {
      test.skip(how === 'a click outside' && phone(page), 'It covers a phone');
      await members(page);
      await gear(page);
      if (phone(page)) await item(page, 'time-zone').click();
      if (how === 'the close button') await close(page);
      else if (how === 'Escape') {
        await page.keyboard.press('Escape');
        if (phone(page)) await page.keyboard.press('Escape');
      } else await page.mouse.click(5, 5);
      await expect(settingsDialog(page)).toHaveCount(0);
      // Straight away again: the entry of the first time is gone before the next one is made.
      await gear(page);
      await close(page);
      await expect(settingsDialog(page)).toHaveCount(0);
      await expect(page).toHaveURL(/\/members$/);
      await page.goBack();
      await expect(page).toHaveURL((u) => u.pathname === '/');
      await expect(settingsDialog(page)).toHaveCount(0);
    });
  }

  test('unsaved changes hold Back at the bar, every time', async ({ page }) => {
    await members(page, 'coordinator');
    await openSettings(page, 'organization');
    const field = settingsDialog(page).getByLabel('Club location');
    const was = await field.inputValue();
    await field.fill('Somewhere else');
    for (let i = 0; i < 2; i++) {
      await page.goBack();
      await expect(bar(page)).toContainText('Save or discard these first');
      await expect(page).toHaveURL(/\/members$/);
      await expect(field).toHaveValue('Somewhere else');
    }
    await bar(page).getByRole('button', { name: 'Discard' }).click();
    await expect(field).toHaveValue(was);
    await page.goBack();
    if (phone(page)) {
      await expect(item(page, 'organization')).toBeFocused();
      await page.goBack();
    }
    await expect(settingsDialog(page)).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  });

  test('at /settings an address typed over an open panel opens its panel, and Back still works', async ({ page }) => {
    await devLoginSkipTour(page, 'officer');
    await page.goto('/settings#profile');
    await settle(page);
    await openSettings(page, 'appearance');
    await page.evaluate(() => { location.hash = 'time-zone'; });
    await expect(settingsPanel(page, 'time-zone')).toBeVisible();
    await page.goBack();
    if (phone(page)) {
      await expect(item(page, 'time-zone')).toBeVisible();
      await page.goBack();
    }
    await expect(settingsPanel(page, 'appearance')).toBeVisible();
    await expect(page).toHaveURL(/#appearance$/);
  });

  test('on a phone a link to a panel has the list under it', async ({ page }) => {
    test.skip(!phone(page), 'Two screens only on a phone');
    await members(page);
    await openSettings(page, 'time-zone');
    await page.goBack();
    await expect(item(page, 'time-zone')).toBeFocused();
    await item(page, 'appearance').click();
    await close(page);
    await expect(settingsDialog(page)).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  });

  test('a reload, and coming back from another page, find Settings as the entry left it', async ({ page }) => {
    await members(page);
    await openSettings(page, 'time-zone');
    await page.reload();
    await expect(settingsPanel(page, 'time-zone')).toBeVisible();
    await page.goto('/events');
    await page.goBack();
    await expect(settingsPanel(page, 'time-zone')).toBeVisible();
    await close(page);
    await expect(settingsDialog(page)).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  });
});

test('closing Settings opened by its address goes to Home', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await page.goto('/settings#time-zone');
  await expect(settingsPanel(page, 'time-zone')).toBeVisible();
  // Behind it there is nothing to read.
  await expect(page.locator('main a')).toHaveCount(0);
  await close(page);
  await expect(page).toHaveURL((u) => u.pathname === '/' && !u.hash);
  await expect(page.locator('[data-home], main').first()).toBeVisible();
  await expect(settingsDialog(page)).toHaveCount(0);
});

test.describe('where the sign-ins return to', () => {
  // The addresses the server really sends (drive.go, orgcal_oauth.go): no fragment.
  const cases: [address: string, panel: string, says: string | RegExp][] = [
    ['/settings?drive=connected', 'google-accounts', 'Google account connected'],
    ['/settings?drive=failed', 'google-accounts', 'Google sign-in was cancelled or failed'],
    ['/settings?orgGoogle=connected', 'google-accounts', /connected/i],
    ['/settings?drive=scope_required_kept', 'google-accounts', 'remove it at myaccount.google.com/connections'],
    ['/settings?drive=scope_required_shared', 'google-accounts', 'This dashboard’s access stays at Google'],
    ['/settings?drive=connected_kept', 'google-accounts', 'Google account connected. Google didn’t confirm'],
    ['/settings?drive=connected_shared', 'google-accounts', 'could stop the club calendar'],
    ['/settings?orgGoogle=connected_kept', 'google-accounts', 'Org Google account connected. Google didn’t confirm'],
    ['/settings?orgGoogle=connected_shared', 'google-accounts', 'could stop Google Drive here'],
    ['/settings?orgGoogle=scope_required', 'google-accounts', 'didn’t grant calendar access'],
    ['/settings?orgGoogle=scope_required_shared', 'google-accounts', 'This dashboard’s access stays at Google'],
  ];
  for (const [address, panel, says] of cases) {
    test(`${address} says what happened, once`, async ({ page }) => {
      test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
      await devLoginSkipTour(page, 'owner');
      await page.goto(address);
      await expect(settingsPanel(page, panel)).toBeVisible();
      const note = settingsPanel(page, panel).getByRole('status').filter({ hasText: says });
      await expect(note.first()).toBeVisible();
      await expect.poll(() => new URL(page.url()).search).toBe('');
      await page.reload();
      await expect(settingsPanel(page, panel)).toBeVisible();
      await expect(settingsPanel(page, panel).locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(note).toHaveCount(0);
    });
  }
});

test('a new service token holds Settings until Done', async ({ page }) => {
  await members(page, 'coordinator');
  // The secret is made up, and nothing is created on the server.
  await page.route('**/api/admin/tokens', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const now = new Date().toISOString();
    await route.fulfill({ status: 201, json: { plaintext: 'cseed_sample_not_a_real_token', token: { id: 'tk-sample', name: 'Sample script', prefix: 'cseed_sam', scopes: ['calendar:read'], createdBy: { id: 'user-jordan', name: 'Jordan Lee', avatarUrl: null }, createdAt: now, lastUsedAt: null, expiresAt: null, revokedAt: null } } });
  });
  await openSettings(page, 'service-tokens');
  const dialog = settingsDialog(page);
  await dialog.locator('[data-admin-create]').click();
  await dialog.getByLabel('Name', { exact: true }).fill('Sample script');
  await dialog.getByRole('checkbox').first().check();
  await dialog.locator('dialog').getByRole('button', { name: 'Create token' }).click();
  const secret = dialog.locator('[data-secret]');
  await expect(secret).toBeVisible();
  await expect(bar(page)).toHaveCount(0);

  const held = async (how: string, go: () => Promise<unknown>) => {
    await go();
    await expect(bar(page), how).toContainText('Copy the new token first');
    await expect(secret, how).toBeVisible();
  };
  await held('Escape', () => page.keyboard.press('Escape'));
  await held('the close button', () => close(page));
  await held('Back', () => page.goBack());
  if (!phone(page)) {
    await held('another panel', () => item(page, 'profile').click());
    await held('a click outside', () => page.mouse.click(5, 5));
  }
  await expect(bar(page).getByRole('button')).toHaveText(['Done']);
  await bar(page).getByRole('button', { name: 'Done' }).click();
  await expect(secret).toHaveCount(0);
  await expect(bar(page)).toHaveCount(0);
  await close(page);
  await expect(dialog).toHaveCount(0);
});

test.describe('the last panel', () => {
  const lastWas = (page: Page, id: string) => page.evaluate((panel) => localStorage.setItem('cseed-settings-panel', panel), id);

  test('one the person doesn’t have is passed over without a word; an address still says why', async ({ page }) => {
    await members(page);
    await lastWas(page, 'audit-log');
    await gear(page);
    await expect(item(page, 'profile')).toHaveAttribute('aria-current', 'page');
    await expect(settingsDialog(page).locator('[data-settings-missing]')).toHaveCount(0);
    await close(page);
    await page.goto('about:blank');
    await page.goto('/settings#audit-log');
    await expect(settingsDialog(page).locator('[data-settings-missing="audit-log"]')).toContainText('needs the Audit log and tokens permission');
  });

  for (const offered of [true, false]) {
    test(`Officer calendars waits for the calendar status (offered=${offered})`, async ({ page }) => {
      test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
      await members(page, 'owner');
      await page.route('**/api/me/calendar', async (route) => {
        const real = await (await route.fetch()).json();
        await new Promise((r) => setTimeout(r, 600));
        await route.fulfill({ json: { ...real, calendarModeAvailable: offered } });
      });
      await page.route('**/api/settings/officer-calendars', (route) => route.fulfill({ json: { officers: [] } }));
      await lastWas(page, 'officer-calendars');
      const answered = page.waitForResponse('**/api/me/calendar');
      await gear(page);
      await answered;
      await expect(item(page, offered ? 'officer-calendars' : 'profile')).toHaveAttribute('aria-current', 'page');
      await expect(settingsDialog(page).locator('[data-settings-missing]')).toHaveCount(0);
      if (offered) expect(await page.evaluate(() => localStorage.getItem('cseed-settings-panel'))).toBe('officer-calendars');
    });
  }
});

test.describe('a Ctrl+K result on the page underneath', () => {
  const choose = async (page: Page, words: string, href: string) => {
    await page.keyboard.press('Control+k');
    await page.getByRole('combobox', { name: 'Search the dashboard' }).fill(words);
    await page.locator(`[role="option"][data-href^="${href}"]`).first().click();
  };
  test('closes Settings first', async ({ page }, info) => {
    test.skip(info.project.name !== 'desktop', 'Same palette at every size');
    await devLoginSkipTour(page, 'coordinator');
    await page.goto('/');
    await page.goto('/events');
    await settle(page);
    await openSettings(page, 'organization');
    const location = settingsDialog(page).getByLabel('Club location');
    await location.fill('Somewhere else');
    await choose(page, 'hack night', '/events');
    await expect(bar(page)).toContainText('Save or discard these first');
    await expect(page).toHaveURL(/\/events$/);
    await bar(page).getByRole('button', { name: 'Discard' }).click();
    await choose(page, 'hack night', '/events');
    await expect(settingsDialog(page)).toHaveCount(0);
    await expect(page.locator('dialog[open]:not([data-settings])').first()).toBeVisible();
    await expect(page).toHaveURL(/\/events[/?].+/);
    // The result is one step from the page, with nothing of Settings between them.
    await page.goBack();
    await expect(page).toHaveURL(/\/events$/);
    await expect(settingsDialog(page)).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  });
});

test('permissions changed while typing: after Save the panel is checked again', async ({ page }) => {
  await members(page, 'coordinator');
  let allowed = true;
  await page.route((url) => url.pathname === '/api/me', async (route) => {
    const response = await route.fetch();
    const real = await response.json();
    if (allowed) return route.fulfill({ response });
    real.permissions = real.permissions.filter((p: string) => p !== 'organization_settings');
    await route.fulfill({ response, json: real, headers: { ...response.headers(), 'x-perm-version': 'without-organization' } });
  });
  await page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    await route.fulfill({ json: { ...(await (await page.request.get('/api/club/settings')).json()), ...route.request().postDataJSON() } });
  });
  await openSettings(page, 'organization');
  await settingsDialog(page).getByLabel('Club location').fill('Somewhere else');
  allowed = false;
  await page.evaluate(() => window.dispatchEvent(new Event('cseed-permissions')));
  const notice = settingsDialog(page).locator('[data-permissions-changed]');
  await expect(notice).toContainText('Save or discard your edits');
  await expect(settingsPanel(page, 'organization')).toBeVisible();
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(settingsPanel(page, 'organization')).toHaveCount(0);
  await expect(notice).toContainText('Settings now shows what you can use');
  await page.unrouteAll({ behavior: 'wait' }); // the page may be asking for /api/me once more
});

test('after a click outside the focus is back on the gear', async ({ page }) => {
  test.skip(phone(page), 'It covers a phone');
  await members(page);
  await page.locator('[data-nav="settings"]').click();
  await expect(settingsDialog(page)).toBeVisible();
  await page.mouse.click(5, 5);
  await expect(settingsDialog(page)).toHaveCount(0);
  await expect(page.locator('[data-nav="settings"]')).toBeFocused();
});

test('opened by an address, reading starts at the panel’s title', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await page.goto('/settings#time-zone');
  const title = settingsDialog(page).locator('#st-title');
  await expect(title).toBeFocused();
  expect(await title.evaluate((el) => getComputedStyle(el).outlineStyle)).toBe('none');
});

test('the calendar address has one set of save buttons', async ({ page }) => {
  await members(page);
  const puts: unknown[] = [];
  await page.route('**/api/me/calendar', async (route) => {
    const real = await (await route.fetch({ method: 'GET' })).json();
    if (route.request().method() !== 'PUT') return route.fulfill({ json: real });
    const body = route.request().postDataJSON();
    puts.push(body);
    await route.fulfill({ json: { ...real, ...body, effectiveEmail: body.calendarEmail } });
  });
  const panel = await openSettings(page, 'calendar');
  await panel.getByRole('button', { name: 'Use a different address' }).click();
  // Nothing typed yet: only a way back.
  await panel.getByRole('button', { name: 'Cancel' }).click();
  await panel.getByRole('button', { name: 'Use a different address' }).click();
  await panel.getByLabel('Send invitations to').fill('sample@example.org');
  await expect(bar(page)).toBeVisible();
  await expect(panel.getByRole('button', { name: /^(Save|Save address|Cancel|Discard)$/ })).toHaveText(['Discard', 'Save']);
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(panel.locator('[data-calendar-effective]')).toContainText('sample@example.org');
  await expect(bar(page)).toHaveCount(0);
  await expect(settingsDialog(page).locator('[data-settings-saved]')).toBeVisible();
  expect(puts).toEqual([{ calendarEmail: 'sample@example.org' }]);
});

test('an item that joins the list late doesn’t push the open panel’s into the fade', async ({ page }) => {
  test.skip(phone(page) || !ownerLoginAvailable, 'The list is its own screen on a phone; requires local owner sign-in');
  await members(page, 'owner');
  let answer = () => {};
  const asked = new Promise<void>((r) => { answer = r; });
  await page.route('**/api/me/calendar', async (route) => {
    const real = await (await route.fetch()).json();
    await asked;
    await route.fulfill({ json: { ...real, calendarModeAvailable: true } });
  });
  await page.goto('/settings#audit-log');
  await expect(item(page, 'audit-log')).toBeVisible();
  await expect(item(page, 'officer-calendars')).toHaveCount(0);
  answer();
  await expect(item(page, 'officer-calendars')).toHaveCount(1);
  // The fade is the last 40px.
  const clear = await item(page, 'audit-log').evaluate((el) => el.closest('.st-list')!.getBoundingClientRect().bottom - el.getBoundingClientRect().bottom);
  expect(clear).toBeGreaterThanOrEqual(40);
});

test('the list shows there is more below and above, until its ends', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'Requires local owner sign-in');
  await members(page, 'owner');
  await gear(page);
  const box = settingsDialog(page).locator('.st-list');
  await expect(box).toHaveAttribute('data-more', '');
  await expect(box).not.toHaveAttribute('data-above');
  // Halfway it fades at both ends, and the panel that is open stays clear of the top one.
  await box.evaluate((el) => el.scrollTo(0, 60));
  await expect(box).toHaveAttribute('data-above', '');
  await expect(box).toHaveAttribute('data-more', '');
  await box.evaluate((el) => el.scrollTo(0, el.scrollHeight));
  await expect(box).not.toHaveAttribute('data-more');
  await expect(box).toHaveAttribute('data-above', '');
  await settingsDialog(page).getByLabel('Search settings').fill('smtp');
  await expect(box).not.toHaveAttribute('data-more');
  await expect(box).not.toHaveAttribute('data-above');
});

test.describe('Back with a pop-up open inside Settings', () => {
  const inner = (page: Page) => settingsDialog(page).locator('dialog[open]:not(.leave-question)');
  const question = (page: Page) => settingsDialog(page).getByRole('alertdialog', { name: 'Leave without saving?' });
  /** The panel's own button. The pop-up is inside the panel too, and its submit button has the same name. */
  const addButton = (page: Page, panel: string) => settingsPanel(page, panel).locator('[data-admin-create]');
  /** Where it was: the panel in front and usable, and both entries still under it. */
  const stillThere = async (page: Page, panel: string) => {
    await expect(inner(page)).toHaveCount(0);
    await expect(settingsPanel(page, panel)).toBeVisible();
    await expect(page).toHaveURL(/\/members$/);
  };
  const backToHome = async (page: Page, panel: string) => {
    await page.goBack();
    if (phone(page)) {
      await expect(item(page, panel)).toBeFocused();
      await page.goBack();
    }
    await expect(settingsDialog(page)).toHaveCount(0);
    await expect(page).toHaveURL(/\/members$/);
    await page.goBack();
    await expect(page).toHaveURL((u) => u.pathname === '/');
  };
  const popups = [
    { name: 'Add officer', panel: 'accounts', field: 'Name (required)' },
    { name: 'Create token', panel: 'service-tokens', field: 'Name' },
  ];
  for (const p of popups) {
    test(`${p.name}: Back closes it and leaves Settings where it is`, async ({ page }) => {
      await members(page, 'coordinator');
      await openSettings(page, p.panel);
      const opener = addButton(page, p.panel);
      for (let i = 0; i < 2; i++) {
        await opener.click();
        await expect(inner(page).getByLabel(p.field, { exact: true })).toBeVisible();
        await page.goBack();
        await stillThere(page, p.panel);
        await expect(opener).toBeFocused();
      }
      await backToHome(page, p.panel);
    });

    test(`${p.name}: with something typed the question is in it`, async ({ page }) => {
      await members(page, 'coordinator');
      await openSettings(page, p.panel);
      await addButton(page, p.panel).click();
      const field = inner(page).getByLabel(p.field, { exact: true });
      // It opens with the focus on its title, a frame later.
      await expect(inner(page).getByRole('heading', { level: 2 })).toBeFocused();
      await field.fill('Sample name');
      for (let i = 0; i < 2; i++) {
        await page.goBack();
        await expect(question(page)).toBeVisible();
        await expect(bar(page)).toHaveCount(0);
        // Once more while it asks: it goes on asking.
        await page.goBack();
        await expect(question(page)).toBeVisible();
        await question(page).getByRole('button', { name: 'Keep editing' }).click();
        await expect(question(page)).toHaveCount(0);
        await expect(field).toBeFocused();
        await expect(field).toHaveValue('Sample name');
      }
      // Its other ways out ask too.
      for (const out of ['Close', 'Cancel']) {
        await inner(page).getByRole('button', { name: out, exact: true }).click();
        await question(page).getByRole('button', { name: 'Keep editing' }).click();
        await expect(question(page)).toHaveCount(0);
        await expect(field, out).toBeFocused();
      }
      await page.goBack();
      await question(page).getByRole('button', { name: 'Discard changes' }).click();
      await stillThere(page, p.panel);
      await expect(bar(page)).toHaveCount(0);
      await backToHome(page, p.panel);
    });
  }

  for (const p of [
    { name: 'Add officer', panel: 'accounts', fields: ['Name (required)', 'Title'] },
    { name: 'Create token', panel: 'service-tokens', fields: ['Name'] },
  ]) {
    test(`${p.name}: after a press on Keep editing, typing goes on where it was`, async ({ page }, info) => {
      await members(page, 'coordinator');
      await openSettings(page, p.panel);
      await addButton(page, p.panel).click();
      await expect(inner(page).getByRole('heading', { level: 2 })).toBeFocused();
      for (const how of info.project.use.hasTouch ? (['click', 'tap'] as const) : (['click'] as const)) {
        for (const name of p.fields) {
          const field = inner(page).getByLabel(name, { exact: name !== 'Title' });
          await field.fill('');
          await field.click();
          await page.keyboard.type('One three');
          for (let i = 0; i < 'three'.length; i++) await page.keyboard.press('ArrowLeft');
          await page.goBack();
          await question(page).getByRole('button', { name: 'Keep editing' })[how]();
          await expect(question(page)).toHaveCount(0);
          await page.keyboard.type('two ');
          await expect(field, how).toHaveValue('One two three');
        }
        if (p.name !== 'Create token') continue;
        const expires = inner(page).getByLabel('Expires');
        await expires.selectOption({ index: 0 });
        const first = await expires.inputValue();
        await expires.focus();
        await page.goBack();
        await question(page).getByRole('button', { name: 'Keep editing' })[how]();
        await expect(question(page)).toHaveCount(0);
        await page.keyboard.press('ArrowDown');
        await expect(expires, how).not.toHaveValue(first);
      }
    });
  }

  test('on the Settings page itself, where each panel has its own address', async ({ page }) => {
    await devLoginSkipTour(page, 'coordinator');
    await page.goto('/settings#profile');
    await settle(page);
    await openSettings(page, 'service-tokens');
    await settingsPanel(page, 'service-tokens').getByRole('button', { name: 'Create token' }).click();
    const field = inner(page).getByLabel('Name', { exact: true });
    await field.fill('Sample name');
    test.skip(!phone(page), 'On a wider screen Back leaves the page, and the browser asks');
    await page.goBack();
    await question(page).getByRole('button', { name: 'Discard changes' }).click();
    await expect(inner(page)).toHaveCount(0);
    await expect(settingsPanel(page, 'service-tokens')).toBeVisible();
    await expect(page).toHaveURL(/#service-tokens$/);
    await page.goBack();
    await expect(item(page, 'service-tokens')).toBeFocused();
    await expect(settingsPanel(page, 'service-tokens')).toBeHidden();
  });
});

test('going back two entries at once, the page keeps its own address after Discard', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/finance');
  await settle(page);
  await page.evaluate(() => history.pushState(null, '', '/finance?tab=reports'));
  await openSettings(page, 'organization');
  await settingsDialog(page).getByLabel('Club location').fill('Somewhere else');
  await page.evaluate((n) => history.go(n), phone(page) ? -3 : -2);
  await expect(bar(page)).toContainText('Save or discard these first');
  await bar(page).getByRole('button', { name: 'Discard' }).click();
  await close(page);
  await expect(settingsDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/finance\?tab=reports$/);
});

test.describe('while it is being created', () => {
  // The answers are made up, and nothing is created on the server.
  const token = { plaintext: 'cseed_sample_not_a_real_token', token: { id: 'tk-sample', name: 'Sample script', prefix: 'cseed_sam', scopes: ['calendar:read'], createdBy: { id: 'user-jordan', name: 'Jordan Lee', avatarUrl: null }, createdAt: '2026-12-12T18:00:00.000Z', lastUsedAt: null, expiresAt: null, revokedAt: null } };
  const inner = (page: Page) => settingsDialog(page).locator('dialog[open]:not(.leave-question)');
  /** The answer waits until `answer` is called. */
  async function slow(page: Page, url: string, fulfil: Parameters<import('@playwright/test').Route['fulfill']>[0]) {
    let answer = () => {};
    const asked = new Promise<void>((r) => { answer = r; });
    await page.route(url, async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await asked;
      await route.fulfill(fulfil);
    });
    return () => answer();
  }
  /** None of the ways out does anything, and none asks: it is being saved. */
  async function stays(page: Page) {
    await expect(inner(page).getByRole('button', { name: 'Close', exact: true })).toBeDisabled();
    await expect(inner(page).getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await page.goBack();
    if (!phone(page)) await page.mouse.click(5, 5);
    await drawn(page);
    await expect(inner(page)).toBeVisible();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    await expect(page).toHaveURL(/\/members$/);
  }

  test('a service token: no way out until its secret is shown', async ({ page }) => {
    await members(page, 'coordinator');
    const answer = await slow(page, '**/api/admin/tokens', { status: 201, json: token });
    await openSettings(page, 'service-tokens');
    await settingsDialog(page).locator('[data-admin-create]').click();
    await inner(page).getByLabel('Name', { exact: true }).fill('Sample script');
    await inner(page).getByRole('checkbox').first().check();
    await inner(page).getByRole('button', { name: 'Create token' }).click();
    await expect(inner(page).getByRole('button', { name: 'Creating…' })).toBeVisible();
    await stays(page);
    answer();
    await expect(inner(page)).toHaveCount(0);
    await expect(settingsDialog(page).locator('[data-secret]')).toHaveText(token.plaintext);
    // Straight away: the secret holds Settings from here.
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(bar(page)).toContainText('Copy the new token first');
    await expect(settingsDialog(page).locator('[data-secret]')).toBeVisible();
  });

  test('an officer: no way out until the answer, and a refusal keeps what was typed', async ({ page }) => {
    await members(page, 'coordinator');
    const answer = await slow(page, '**/api/admin/users', { status: 409, json: { error: { code: 'conflict', message: 'That Discord ID has an account.' } } });
    await openSettings(page, 'accounts');
    await settingsDialog(page).locator('[data-admin-create]').click();
    const form = inner(page);
    await form.getByLabel('Discord user ID').fill('912345678901234567');
    await expect(form.getByLabel('Discord user ID')).toHaveCSS('font-family', /mono/i);
    await form.getByLabel('Name (required)', { exact: true }).fill('Sample Officer');
    await form.locator('#au-subteam').getByLabel('Events', { exact: true }).check();
    await form.locator('#au-school').fill('sample@uw.edu');
    await form.getByRole('button', { name: 'Add officer' }).click();
    await expect(form.getByRole('button', { name: 'Adding…' })).toBeVisible();
    await stays(page);
    answer();
    await expect(form).toContainText('That Discord ID has an account.');
    await expect(form.getByLabel('Name (required)', { exact: true })).toHaveValue('Sample Officer');
    // Nothing is being saved now, so leaving asks again.
    await page.goBack();
    await expect(page.getByRole('alertdialog', { name: 'Leave without saving?' })).toBeVisible();
  });
});

test.describe('over an unsaved event', () => {
  const event = (page: Page) => page.locator('dialog#editor');
  const name = (page: Page) => event(page).getByLabel('Event name');
  const question = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });
  const pick = async (page: Page, words: string, href: string) => {
    await page.keyboard.press('Control+k');
    await page.getByRole('combobox', { name: 'Search the dashboard' }).fill(words);
    await page.locator(`[role="option"][data-href^="${href}"]`).first().click();
  };
  async function unsavedEvent(page: Page) {
    await devLoginSkipTour(page, 'coordinator');
    await page.goto('/');
    await page.goto('/events');
    await settle(page);
    await page.locator('[data-new-event]').click();
    await name(page).fill('Not saved yet');
  }
  /** It asks, in the event's own pop-up, and keeps the text. */
  const asks = async (page: Page, how: string, go: () => Promise<unknown>) => {
    await go();
    await expect(event(page).getByRole('alertdialog'), how).toBeVisible();
    await question(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(question(page), how).toHaveCount(0);
    await expect(name(page), how).toHaveValue('Not saved yet');
    await expect(page, how).toHaveURL(/[?&]new=1/);
  };
  const closingTheTabAsks = async (page: Page) => {
    const asked = page.waitForEvent('dialog');
    await page.close({ runBeforeUnload: true });
    const d = await asked;
    expect(d.type()).toBe('beforeunload');
    await d.dismiss();
    await expect(name(page)).toHaveValue('Not saved yet');
  };

  test('Ctrl+K to Settings, Back, and Ctrl+K to another event: the text stays and it asks', async ({ page }) => {
    await unsavedEvent(page);
    await pick(page, 'settings', '/settings');
    await expect(settingsDialog(page)).toBeVisible();
    await page.goBack();
    await expect(settingsDialog(page)).toHaveCount(0);
    await expect(name(page)).toHaveValue('Not saved yet');
    await asks(page, 'another event', () => pick(page, 'hack night', '/events'));
    // The same straight from Settings, which closes first.
    await pick(page, 'settings', '/settings');
    await expect(settingsDialog(page)).toBeVisible();
    await asks(page, 'another event, from Settings', () => pick(page, 'hack night', '/events'));
    await expect(settingsDialog(page)).toHaveCount(0);
    // Discard goes on to what was picked.
    await pick(page, 'hack night', '/events');
    await question(page).getByRole('button', { name: 'Discard changes' }).click();
    await expect(event(page)).toBeHidden();
    await expect(page.locator('dialog#event-panel')).toBeVisible();
  });

  for (const p of [{ what: 'Create token', panel: 'service-tokens', field: 'Name' }, { what: 'Add officer', panel: 'accounts', field: 'Name (required)' }]) {
    for (const end of ['discarded', 'emptied'] as const) {
      test(`${p.what} typed in and ${end}: the event still asks on Back, a link and closing the tab`, async ({ page }) => {
        await unsavedEvent(page);
        await pick(page, 'settings', '/settings');
        await expect(settingsDialog(page)).toBeVisible();
        await openSettings(page, p.panel);
        await settingsDialog(page).locator('[data-admin-create]').click();
        const inner = settingsDialog(page).locator('dialog[open]:not(.leave-question)');
        await inner.getByLabel(p.field, { exact: true }).fill('Sample');
        if (end === 'emptied') await inner.getByLabel(p.field, { exact: true }).fill('');
        await inner.getByRole('button', { name: 'Close', exact: true }).click();
        if (end === 'discarded') await question(page).getByRole('button', { name: 'Discard changes' }).click();
        await expect(inner).toHaveCount(0);
        await close(page);
        await expect(settingsDialog(page)).toHaveCount(0);
        await asks(page, 'Back', () => page.goBack());
        await asks(page, 'a link', () => pick(page, 'hack night', '/events'));
        await closingTheTabAsks(page);
      });
    }
  }
});
