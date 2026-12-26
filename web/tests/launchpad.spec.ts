import { expect, test, type Page } from '@playwright/test';
import { answer, devLogin, devSignIn, markTourSeen, moreMenu, openDialog, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';
import { parseInvites, sendable } from '../src/ui/views/buildspace/launchpad';

// Launchpad cohorts, invites, mentor roster and the builder/mentor portals
// (docs/launchpad-cohorts.md). Local only, against a seeded dev server with DEV_AUTH=1:
// `as=builder` / `as=mentor` sign in to the seeded demo portal accounts.
const SHOTS = 'tmp/verify/launchpad-v12';

async function open(page: Page, path = '/buildspace-launchpad') {
  await page.goto(path);
  await settle(page);
}

test.beforeEach(async ({ page }) => {
  await markTourSeen(page).catch(() => undefined);
});

test('invite parser: emails, name,email CSV, duplicates, invalid rows and existing accounts', () => {
  const rows = parseInvites(
    ['name,email', 'ada@uw.example', 'Grace Hopper, GRACE@uw.example', 'grace@uw.example', 'not-an-email', 'a@uw.example; b@uw.example', 'joined@uw.example', 'pending@uw.example'].join('\n'),
    [
      { email: 'joined@uw.example', status: 'active' },
      { email: 'pending@uw.example', status: 'invited' },
    ] as never,
  );
  expect(rows.map((r) => [r.email, r.state])).toEqual([
    ['ada@uw.example', 'valid'],
    ['grace@uw.example', 'valid'],
    ['grace@uw.example', 'duplicate'],
    ['not-an-email', 'invalid'],
    ['a@uw.example', 'valid'],
    ['b@uw.example', 'valid'],
    ['joined@uw.example', 'active'],
    ['pending@uw.example', 'pending'],
  ]);
  expect(rows[1]!.name).toBe('Grace Hopper');
  expect(sendable(rows).map((r) => r.email)).toEqual(['ada@uw.example', 'grace@uw.example', 'a@uw.example', 'b@uw.example', 'pending@uw.example']);
});

test('cohort switcher drives the register and keeps the URL', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await open(page);
  const select = page.locator('[data-cohort-select]');
  await expect(select).toBeVisible();
  const options = await select.locator('option').evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
  expect(options.length).toBeGreaterThan(0);
  await expect(page.locator('[data-new-cohort]')).toBeVisible();
  if (options.length > 1) {
    await select.selectOption(options[1]!);
    await expect(page).toHaveURL(new RegExp(`cohort=${encodeURIComponent(options[1]!)}`));
    await settle(page);
    await expect(select).toHaveValue(options[1]!);
  }
  // New cohort dialog opens and validates without saving.
  await page.locator('[data-new-cohort]').click();
  await expect(page.locator('#lp-cohort-dialog [data-cohort-form]')).toBeVisible();
  // The dialog is drawn inside the cohort bar, whose own buttons are lower.
  await expect(page.locator('#lp-cohort-dialog .drawer-foot .btn--primary')).toHaveCSS('min-height', info.project.name === 'phone' ? '44px' : '34px');
  await page.keyboard.press('Escape');
  expect(await overflow(page)).toEqual([]);
  await page.screenshot({ path: `${SHOTS}/cohort-${info.project.name}.png` });
  expect(errors).toEqual([]);
});

test('officers without Manage Launchpad see cohorts, invites and mentors without the controls', async ({ page }) => {
  await devLogin(page, 'officer');
  await open(page);
  await expect(page.locator('[data-cohort-select]')).toBeVisible();
  await expect(page.locator('[data-new-cohort]')).toHaveCount(0);
  await open(page, '/buildspace-launchpad?tab=invites');
  await expect(page.locator('[data-invites-table] tr[data-status="invited"]').first()).toBeVisible();
  await expect(page.locator('[data-invite-builders], [data-invites-table] [aria-haspopup="menu"]')).toHaveCount(0);
  await open(page, '/buildspace-launchpad?tab=mentors');
  const roster = page.locator('[data-mentor-roster]');
  await expect(roster.getByText('Maya Chen').first()).toBeVisible();
  await expect(page.locator('[data-auto-assign-open]')).toHaveCount(0);
  await expect(roster.locator('input:enabled, [data-mentor-invite], [aria-haspopup="menu"]')).toHaveCount(0);
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: { ...register, accounts: [] } }));
  await open(page, '/buildspace-launchpad?tab=invites');
  await expect(page.getByText('No one invited yet')).toBeVisible();
  await expect(page.getByText('Paste a list of emails')).toHaveCount(0);
});

test('invite dialog previews pasted rows before sending', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=invites');
  await expect(page.locator('[data-invites-panel]')).toBeVisible();
  await page.locator('[data-invite-builders]').first().click();
  const input = page.locator('[data-invite-input]');
  const run = `${info.project.name}-${Date.now()}`;
  await input.fill(`ada.${run}@uw.example\nGrace Hopper, grace.${run}@uw.example\nada.${run}@uw.example\nnope`);
  const preview = page.locator('[data-invite-preview]');
  await expect(preview.locator('li[data-state="valid"]')).toHaveCount(2);
  await expect(preview.locator('li[data-state="duplicate"]')).toHaveCount(1);
  await expect(preview.locator('li[data-state="invalid"]')).toHaveCount(1);
  await expect(page.locator('[data-invite-send]')).toHaveText(/Invite 2 builders/);
  for (const theme of THEMES) {
    await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
    await page.screenshot({ path: `${SHOTS}/invite-dialog-${info.project.name}-${theme}.png` });
  }
  // Send as links so nothing depends on SMTP; the result lists one copyable link per invite.
  await page.getByLabel('Just give me the links to share').check();
  try {
    await page.locator('[data-invite-send]').click();
    await expect(page.locator('[data-invite-result]')).toBeVisible();
    await expect(page.locator('[data-invite-links] li')).toHaveCount(2);
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-invites-table] tr[data-status="invited"]').first()).toBeVisible();
    await expect(page.locator('[data-copy-link]').first()).toBeVisible();
  } finally {
    const { accounts } = await (await page.request.get('/api/buildspace-launchpad')).json();
    for (const a of accounts) if (a.email.includes(run)) await page.request.delete(`/api/buildspace-launchpad/accounts/${a.id}`);
  }
  expect(errors).toEqual([]);
});

test('auto-assign shows a preview with shuffle and apply', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=mentors');
  await expect(page.locator('[data-mentor-roster]')).toBeVisible();
  await page.locator('[data-auto-assign-open]').click();
  const dialog = page.locator('#lp-auto-assign');
  await expect(dialog.locator('[data-auto-assign]')).toBeVisible();
  await expect(dialog.locator('[aria-busy="true"]')).toHaveCount(0);
  const rows = dialog.locator('[data-auto-assign-table] tr[data-assignment]');
  if (await rows.count()) {
    await expect(dialog.locator('[data-auto-assign-apply]')).toBeEnabled();
    await dialog.locator('[data-auto-assign-shuffle]').click();
    await expect(rows.first()).toBeVisible();
  } else {
    await expect(dialog.locator('[data-auto-assign-apply]')).toBeDisabled();
  }
  await page.screenshot({ path: `${SHOTS}/auto-assign-${info.project.name}.png` });
  await page.keyboard.press('Escape');
  expect(errors).toEqual([]);
});

test('show archived toggles the query and archived rows are muted', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=projects');
  const toggle = page.locator('[data-show-archived]');
  // On phones it is one of the filters behind the button, which stay open while the list reloads.
  if (!(await toggle.isVisible())) await page.getByRole('button', { name: /^Filters/ }).click();
  await toggle.check();
  await expect(page).toHaveURL(/archived=1/);
  await settle(page);
  for (const row of await page.locator('tr[data-archived]').all()) await expect(row).toHaveClass(/lp-muted-row/);
  await toggle.uncheck();
  await expect(page).not.toHaveURL(/archived=1/);
  await settle(page);
  await expect(page.locator('tr[data-archived]')).toHaveCount(0);
});

test('join page explains missing, invalid and errored links', async ({ page }, info) => {
  await page.goto('/launchpad/join');
  await expect(page.locator('[data-join-state="missing"]')).toBeVisible();
  await page.goto('/launchpad/join?token=not-a-real-token');
  await expect(page.locator('[data-join-error]')).toBeVisible();
  await expect(page.locator('[data-join-continue]')).toHaveCount(0);
  await page.goto('/launchpad/join?token=abc&error=discord_taken');
  await expect(page.locator('[data-join-error="discord_taken"]')).toContainText('already linked');
  await expect(page.locator('[data-join-continue]')).toHaveAttribute('href', '/auth/login?launchpad=abc');
  await page.screenshot({ path: `${SHOTS}/join-error-${info.project.name}.png` });
  await page.goto('/launchpad/login?error=not_found');
  await expect(page.locator('[data-login-error="not_found"]')).toBeVisible();
  await expect(page.locator('[data-portal-signin]')).toHaveAttribute('href', '/auth/login?portal=1');
  expect(await overflow(page)).toEqual([]);
});

test('signed-out portal visits go to the portal sign-in, not the officer one', async ({ page }) => {
  await page.context().clearCookies();
  await page.goto('/launchpad');
  await expect(page).toHaveURL(/\/launchpad\/login/);
});

test('builder onboarding then dashboard', async ({ page }, info) => {
  const errors = watchErrors(page);
  for (const theme of THEMES) {
    await useTheme(page, theme);
    await devSignIn(page, { as: 'builder' }, '/launchpad');
    await settle(page);
    const wizard = page.locator('[data-onboarding]');
    if (await wizard.isVisible()) {
      await page.screenshot({ path: `${SHOTS}/onboarding-${info.project.name}-${theme}.png` });
      await page.getByLabel('Your role on the team').fill('Hardware lead');
      await page.locator('[data-onboarding-next]').click();
      await expect(wizard).toHaveAttribute('data-step', 'Project');
      const joinable = page.locator('[data-joinable] input');
      if (await joinable.count()) await joinable.first().check();
      else await page.getByLabel('Project name').fill('E2E project');
      await page.locator('[data-onboarding-next]').click();
      await expect(wizard).toHaveAttribute('data-step', 'Confirm');
      await page.locator('[data-onboarding-next]').click();
    }
    await expect(page.locator('[data-builder-dashboard]')).toBeVisible();
    await expect(page.locator('[data-card="week"] [data-week]')).toBeVisible();
    await expect(page.locator('[data-card="project"]')).toBeVisible();
    await expect(page.locator('[data-officer-link]')).toHaveCount(0);
    expect(await overflow(page)).toEqual([]);
    await page.screenshot({ path: `${SHOTS}/builder-${info.project.name}-${theme}.png`, fullPage: true });
  }
  expect(errors).toEqual([]);
});

test('mentor dashboard lists assigned projects and opens one', async ({ page }, info) => {
  const errors = watchErrors(page);
  for (const theme of THEMES) {
    await useTheme(page, theme);
    await devSignIn(page, { as: 'mentor' }, '/launchpad');
    await settle(page);
    await expect(page.locator('[data-mentor-dashboard]')).toBeVisible();
    const cards = page.locator('[data-mentor-project]');
    if (await cards.count()) {
      await cards.first().getByRole('button', { name: 'Open project' }).click();
      await expect(page).toHaveURL(/project=/);
      await expect(page.locator('#mentor-project [data-mentor-detail]')).toBeVisible();
      await expect(page.locator('[data-mentor-note]')).toBeVisible();
      await page.screenshot({ path: `${SHOTS}/mentor-detail-${info.project.name}-${theme}.png` });
      await page.keyboard.press('Escape');
    }
    expect(await overflow(page)).toEqual([]);
    await page.screenshot({ path: `${SHOTS}/mentor-${info.project.name}-${theme}.png`, fullPage: true });
  }
  expect(errors).toEqual([]);
});

test('the portal’s “Load older activity” stays underlined while it loads', async ({ page }) => {
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route(/\/api\/portal\/mentor(\?|$)/, async (r) => {
    const older = r.request().url().includes('activityCursor');
    if (older) await held;
    const response = await r.fetch({ url: r.request().url().split('?')[0]! });
    await r.fulfill({ response, json: { ...(await response.json()), activityNextCursor: older ? null : 'older' } });
  });
  await devSignIn(page, { as: 'mentor' }, '/launchpad');
  const more = page.locator('.linkish', { hasText: /activity/ });
  await expect(more).toHaveText('Load older activity');
  await expect(more).toHaveCSS('text-underline-offset', 'auto');
  const color = await more.evaluate((el) => getComputedStyle(el).color);
  await more.click();
  await expect(more).toHaveText('Loading activity…');
  await expect(more).toBeDisabled();
  await expect(more).toHaveCSS('text-decoration-line', 'underline');
  await expect(more).toHaveCSS('color', color);
  release();
  await expect(more).toHaveCount(0);
});

test('a mentor portal account is disabled, enabled and revoked from the roster', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const invited = await page.request.post('/api/buildspace-launchpad/mentors/bs-mentor-jordan/invite', { data: { method: 'link' } });
  expect(invited.ok()).toBe(true);
  await open(page, '/buildspace-launchpad?tab=mentors');
  const pick = async (mentor: string, item: string) => {
    await page.locator(`tr[data-mentor="${mentor}"] [aria-haspopup="menu"]`).click();
    await page.getByRole('menuitem', { name: item }).click();
  };
  const maya = page.locator('tr[data-mentor="bs-mentor-maya"]');
  await pick('bs-mentor-maya', 'Disable portal access');
  await answer(page);
  await expect(maya).toContainText('Disabled');
  await pick('bs-mentor-maya', 'Enable portal access');
  await expect(maya).toContainText('Active');
  await pick('bs-mentor-jordan', 'Revoke invite');
  await answer(page);
  await expect(page.locator('tr[data-mentor="bs-mentor-jordan"]')).toContainText('No account');
});

test('a refused archive or delete says why inside the open record', async ({ page }) => {
  await page.route('**/projects/bs-moss/archive', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Archive failed' } } }));
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?person=bs-person-02');
  await (await moreMenu(page, 'Delete builder')).click();
  await expect(page.locator('#buildspace-person').getByText('Has activity history: archive instead.')).toBeVisible();
  await open(page, '/buildspace-launchpad?project=bs-moss');
  await page.locator('[data-lifecycle="archive"]').click();
  await answer(page);
  await expect(page.locator('#buildspace-detail').getByText('Archive failed')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByText('Archive failed')).toHaveCount(0);
});

test('an account whose builder moved to a newer cohort is never offered Enable', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  const account = { ...register.accounts[0], status: 'disabled', acceptedAt: 1 };
  register.accounts = [
    { ...account, id: 'moved', email: 'moved@uw.example', discordLinked: false },
    { ...account, id: 'paused', email: 'paused@uw.example', discordLinked: true },
  ];
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  await page.route('**/cohorts/*/invites', (r) => r.fulfill({ json: { accounts: [], links: [], skipped: [{ email: 'back@uw.example', reason: 'disabled' }], emailConfigured: true } }));
  await open(page, '/buildspace-launchpad?tab=invites');
  await page.locator('tr[data-account="paused"] [aria-haspopup="menu"]').click();
  await expect(page.getByRole('menuitem', { name: 'Enable portal access' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('tr[data-account="moved"]')).toBeVisible();
  await expect(page.locator('tr[data-account="moved"] [aria-haspopup="menu"]')).toHaveCount(0);
  await page.locator('[data-invite-builders]').first().click();
  await page.locator('[data-invite-input]').fill('back@uw.example');
  await page.locator('[data-invite-send]').click();
  await expect(page.locator('[data-invite-result]')).toContainText('has a disabled account');
  await expect(page.locator('[data-invite-result]')).not.toContainText('enable it');
});

/** Answers every bulk invite for the first pending builder, with email configured. */
async function fakeInvites(page: Page) {
  await devLogin(page, 'coordinator');
  const { accounts } = await (await page.request.get('/api/buildspace-launchpad')).json();
  const account = accounts.find((a: { status: string; inviteExpired: boolean }) => a.status === 'invited' && !a.inviteExpired);
  await page.route('**/cohorts/*/invites', (r) => {
    const links = r.request().postDataJSON().method === 'email' ? [] : [{ accountId: account.id, email: account.email, url: 'http://localhost/launchpad/join?token=first' }];
    return r.fulfill({ json: { accounts: [account], links, skipped: [], emailConfigured: true } });
  });
  await open(page, '/buildspace-launchpad?tab=invites');
  const send = async (how: string) => {
    await page.locator('[data-invite-builders]').first().click();
    await page.locator('[data-invite-input]').fill(account.email);
    await page.getByLabel(how, { exact: true }).check();
    await page.locator('[data-invite-send]').click();
    await expect(page.locator('[data-invite-result]')).toBeVisible();
  };
  return { send, copy: page.locator(`tr[data-account="${account.id}"] [data-copy-link]`) };
}

test('links only: the result asks to share them and does not promise email', async ({ page }) => {
  const { send } = await fakeInvites(page);
  await send('Just give me the links to share');
  await expect(page.locator('[data-invite-result]')).toContainText('Nothing was emailed, so share the links below.');
  await expect(page.locator('[data-invite-result]')).not.toContainText('on their way');
});

test('a field used as soon as the invite dialog opens keeps the focus and the text', async ({ page }) => {
  await fakeInvites(page);
  await page.locator('#lp-invite-dialog').evaluate((d) => {
    new MutationObserver((_, seen) => {
      seen.disconnect();
      d.querySelector<HTMLElement>('[data-invite-input]')!.focus();
    }).observe(d, { attributes: true, attributeFilter: ['open'] });
  });
  await page.locator('[data-invite-builders]').first().click();
  await expect(page.locator('#lp-invite-dialog')).toBeVisible();
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  await expect(page.locator('[data-invite-input]')).toBeFocused();
  await page.keyboard.insertText('new.builder@uw.example');
  await expect(page.locator('[data-invite-send]')).toHaveText('Invite 1 builder');
});

test('the invite dialog opened again while it closes keeps the focus and the text of a field used at once', async ({ page }) => {
  await fakeInvites(page);
  const button = page.locator('[data-invite-builders]').first();
  const dialog = page.locator('#lp-invite-dialog');
  await button.click();
  await expect(page.locator('[data-invite-input]')).toBeVisible();
  await dialog.evaluate((d) => {
    d.style.transitionDuration = '5s';
  });
  await page.keyboard.press('Escape');
  await expect(page.locator('[data-invite-input]')).toHaveCount(0);
  await expect(button).toBeFocused();
  await dialog.evaluate((d) => {
    new MutationObserver((_, seen) => {
      const input = d.querySelector<HTMLElement>('[data-invite-input]');
      if (!input) return;
      seen.disconnect();
      input.focus();
    }).observe(d, { childList: true, subtree: true });
  });
  await page.keyboard.press('Enter');
  await expect(dialog).toHaveAttribute('open');
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  await expect(page.locator('[data-invite-input]')).toBeFocused();
  await page.keyboard.insertText('new.builder@uw.example');
  await expect(page.locator('[data-invite-send]')).toHaveText('Invite 1 builder');
});

test('an invite sent again by email takes the old link off the Invites tab', async ({ page }) => {
  const { send, copy } = await fakeInvites(page);
  await send('Just give me the links to share');
  await page.keyboard.press('Escape');
  await expect(copy).toBeVisible();
  await send('Email each builder their link');
  await page.keyboard.press('Escape');
  await expect(copy).toHaveCount(0);
});

test('a resend says the new link is emailed too, only when email is set up', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  const invite = { status: 'invited', inviteExpired: false };
  const account = Object.assign(register.accounts[0], invite);
  const mentor = register.mentors.find((m: { account: unknown }) => m.account);
  Object.assign(mentor.account, invite);
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  let emailConfigured = true;
  await page.route('**/accounts/*/resend', (r) => r.fulfill({ json: { account, link: { accountId: account.id, email: account.email, url: 'http://localhost/launchpad/join?token=new' }, emailConfigured } }));
  await open(page, '/buildspace-launchpad?tab=invites');
  await page.locator(`tr[data-account="${account.id}"] [aria-haspopup="menu"]`).click();
  await page.getByRole('menuitem', { name: 'Resend invite (new link)' }).click();
  await expect(page.getByText('It is being emailed too.').first()).toBeVisible();
  await open(page, '/buildspace-launchpad?tab=mentors');
  await page.locator(`tr[data-mentor="${mentor.id}"] [data-mentor-invite]`).click();
  await expect(page.getByText('It is being emailed too.').first()).toBeVisible();
  emailConfigured = false;
  await page.locator(`tr[data-mentor="${mentor.id}"] [data-mentor-invite]`).click();
  await expect(page.getByText('It is being emailed too.')).toHaveCount(0);
  await expect(page.getByText(/New portal invite link for/).first()).toBeVisible();
});

test('Delete project is off when its activity is on an older history page', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  register.activity = [];
  Object.assign(register.projects.find((p: { id: string }) => p.id === 'bs-moss'), { builderCount: 0, lastActivityDate: '2026-01-05' });
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  await open(page, '/buildspace-launchpad?project=bs-moss');
  await expect(await moreMenu(page, 'Delete project')).toHaveAttribute('aria-disabled', 'true');
  await expect(page.locator('#buildspace-detail').getByText('Has activity history: archive it instead.')).toBeVisible();
});

test('an archived project or builder takes no new entries, and only the project blocks resolving', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  const project = register.projects.find((p: { id: string }) => p.id === 'bs-moss');
  const [archived, active] = register.people.filter((p: { projectId: string }) => p.projectId === 'bs-moss');
  archived.archivedAt = 1;
  register.activity = [{ ...register.activity[0], id: 'open-request', projectId: 'bs-moss', personId: archived.id, kind: 'request', status: 'open', purchaseId: null, purchaseStatus: null }];
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  const drawer = page.locator('#buildspace-detail');
  const add = drawer.getByRole('button', { name: 'Add entry' });
  const resolve = drawer.getByRole('button', { name: 'Mark resolved' });
  const show = async (tab: string) => {
    await open(page, '/buildspace-launchpad?archived=1&project=bs-moss');
    await drawer.getByRole('tab', { name: tab }).click();
  };
  await show('Requests');
  await expect(resolve).toBeVisible();
  await show('Add entry');
  await drawer.getByLabel('Builder', { exact: true }).selectOption(archived.id);
  await expect(add).toBeDisabled();
  await drawer.getByLabel('Builder', { exact: true }).selectOption(active.id);
  await expect(add).toBeEnabled();
  project.archivedAt = 1;
  await show('Add entry');
  await expect(add).toBeDisabled();
  await show('Requests');
  await expect(drawer.getByText('General request')).toBeVisible();
  await expect(resolve).toHaveCount(0);
});

for (const record of ['project', 'person'] as const) {
  test(`an entry of a ${record} is held while it is sent, and a refused one stays`, async ({ page }) => {
    await devLogin(page, 'officer');
    const register = await (await page.request.get('/api/buildspace-launchpad')).json();
    const { id, name } = record === 'project' ? register.projects.find((p: { id: string }) => p.id === 'bs-moss') : register.people.find((p: { projectId: string }) => p.projectId === 'bs-moss');
    let release = () => {};
    const hold = () => new Promise<void>((r) => { release = r; });
    let held = hold();
    await page.route('**/api/buildspace-launchpad/activity', async (r) => {
      await held;
      await r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no.' } } });
    });
    // From its row, so that Back stays on this page.
    await open(page, `/buildspace-launchpad${record === 'project' ? '?tab=projects' : ''}`);
    await page.locator('.tt').getByRole('button', { name, exact: true }).click();
    const drawer = page.locator(record === 'project' ? '#buildspace-detail' : '#buildspace-person');
    const tab = drawer.getByRole('tab', { name: 'Add entry' });
    await tab.click();
    const form = drawer.locator('form.bs-form');
    await form.getByLabel('Entry type').selectOption('request');
    const text = form.getByRole('textbox', { name: 'Update / notes' });
    await text.fill('Needs a soldering iron');
    const add = form.locator('button.btn--primary');
    await add.click();
    await expect(form).toHaveAttribute('inert', '');
    // Neither another tab nor closing takes the form away before the answer.
    await drawer.getByRole('tab', { name: 'Requests' }).click();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Escape');
    await expect(drawer).toBeVisible();
    await page.evaluate(() => history.back());
    await expect(page).toHaveURL(new RegExp(`[?&]${record}=${id}`));
    // By its place: a held control takes no press, and the project's name would open the project.
    await drawer.locator(record === 'project' ? '.action-row button' : '.person-sub button').first().click({ force: true });
    await expect(form).toHaveAttribute('inert', '');
    await expect(page).toHaveURL(new RegExp(`[?&]${record}=${id}$`));
    release();
    await expect(drawer.getByRole('alert')).toContainText('The server said no.');
    await expect(form).not.toHaveAttribute('inert', '');
    await expect(text).toHaveText('Needs a soldering iron');
    await expect(form.getByLabel('Entry type')).toHaveValue('request');
    // Refused again, with nothing else pressed: the focus comes back from the title.
    held = hold();
    await add.click();
    await expect(drawer.locator('h2[tabindex="-1"]')).toBeFocused();
    release();
    await expect(add).toBeFocused();
    await drawer.getByRole('tab', { name: 'Requests' }).click();
    await expect(tab).toHaveAttribute('aria-selected', 'false');
  });
}

test('a new entry waits for a request that is being resolved', async ({ page }) => {
  await devLogin(page, 'officer');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  register.activity = [{ ...register.activity[0], id: 'open-request', projectId: 'bs-moss', kind: 'request', status: 'open', purchaseId: null, purchaseStatus: null }];
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  let release = () => {};
  const held = new Promise<void>((r) => { release = r; });
  await page.route('**/activity/open-request/**', async (r) => {
    await held;
    await r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no.' } } });
  });
  await open(page, '/buildspace-launchpad?project=bs-moss');
  const drawer = page.locator('#buildspace-detail');
  await drawer.getByRole('tab', { name: 'Requests' }).click();
  await drawer.getByRole('button', { name: 'Mark resolved' }).click();
  await drawer.getByRole('tab', { name: 'Add entry' }).click();
  const add = drawer.getByRole('button', { name: 'Add entry' });
  await expect(add).toBeDisabled();
  release();
  await expect(drawer.getByRole('alert')).toContainText('The server said no.');
  await expect(add).toBeEnabled();
});

test('the entry form offers only the statuses that fit the entry type', async ({ page }) => {
  await devLogin(page, 'officer');
  await open(page, '/buildspace-launchpad?project=bs-moss');
  const drawer = page.locator('#buildspace-detail');
  await drawer.getByRole('tab', { name: 'Add entry' }).click();
  const status = drawer.getByLabel('Status', { exact: true });
  for (const [kind, options] of [
    ['request', ['Open', 'Resolved']],
    ['absence', ['On track', 'Needs help', 'Resolved']],
    ['purchase', ['Open', 'Resolved']],
    ['weekly', ['On track', 'Needs help', 'Resolved']],
  ] as const) {
    await drawer.getByLabel('Entry type').selectOption(kind);
    await expect(status.locator('option')).toHaveText([...options]);
    await expect(status).toHaveValue(kind === 'request' || kind === 'purchase' ? 'open' : 'on-track');
  }
});

test('Escape closes the member search list and leaves the builder form open', async ({ page }) => {
  await page.route(/\/api\/members\?/, (r) => r.fulfill({ json: { officers: [], officerRows: [], items: [], total: 0, limit: 8, offset: 0, connected: true, lastSync: null, syncError: '', stuckMerges: [], facets: { campus: [], grad_year: [] } } }));
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?new=person');
  const form = page.locator('dialog.is-popup[open]');
  // With something typed, an Escape that reaches the form asks whether to leave.
  await form.getByLabel('Builder name').fill('Ada');
  const search = form.getByPlaceholder('Search members by name or email');
  await search.fill('nobody');
  await expect(form.getByText('No members match.')).toBeVisible();
  await search.press('Escape');
  await expect(form.getByText('No members match.')).toHaveCount(0);
  await expect(form.getByText('Searching…')).toHaveCount(0);
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
  await expect(search).toHaveValue('nobody');
});

test('a failed invite check says so instead of checking on', async ({ page }) => {
  await page.route('**/api/portal/invite?*', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Operation failed' } } }));
  await page.goto('/launchpad/join?token=abc');
  await expect(page.getByRole('heading', { name: 'We couldn’t check this invite' })).toBeVisible();
  await expect(page.getByText('Checking your invite')).toHaveCount(0);
});

test('Delete builder is refused at once when their activity is on an older history page', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  register.activity = [];
  register.people.find((p: { id: string }) => p.id === 'bs-person-02').hasActivity = true;
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  await open(page, '/buildspace-launchpad?person=bs-person-02');
  await (await moreMenu(page, 'Delete builder')).click();
  await expect(page.locator('#buildspace-person').getByText('Has activity history: archive instead.')).toBeVisible();
});

test('a project whose only builder is archived is not offered Delete', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const register = await (await page.request.get('/api/buildspace-launchpad')).json();
  register.people = register.people.filter((p: { projectId: string }) => p.projectId !== 'bs-moss');
  register.activity = [];
  Object.assign(register.projects.find((p: { id: string }) => p.id === 'bs-moss'), { builderCount: 1, lastActivityDate: null });
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, (r) => r.fulfill({ json: register }));
  await open(page, '/buildspace-launchpad?project=bs-moss');
  await expect(await moreMenu(page, 'Delete project')).toHaveAttribute('aria-disabled', 'true');
  await expect(page.locator('#buildspace-detail').getByText('Has builders: archive it, or delete its builders first.')).toBeVisible();
});

test('Delete is in the record’s More menu, by keyboard and on its full page too', async ({ page }) => {
  await devLogin(page, 'coordinator');
  for (const [url, item, says] of [
    ['/buildspace-launchpad?person=bs-person-02', 'Delete builder', 'Has activity history: archive instead.'],
    ['/buildspace-launchpad?project=bs-moss', 'Delete project', 'Has builders: archive it, or delete its builders first.'],
    ['/buildspace/projects/bs-moss', 'Delete project', 'Has builders: archive it, or delete its builders first.'],
  ] as const) {
    await open(page, url);
    const record = openDialog(page);
    await expect(record.getByRole('button', { name: /^Archive/ }), url).toBeVisible();
    await expect(record.getByRole('button', { name: /^Delete/ }), url).toHaveCount(0);
    const more = record.getByRole('button', { name: /^More actions/ });
    await more.press('Enter');
    await expect(page.getByRole('menuitem', { name: item }), url).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(more, url).toBeFocused();
    if (item === 'Delete builder') await (await moreMenu(page, item)).click();
    await expect(record.getByText(says), url).toBeVisible();
  }
});
