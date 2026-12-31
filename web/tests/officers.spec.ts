import { expect, test, type Page } from '@playwright/test';
import { devLogin, discordId, openDialog, overflow, settle, THEMES, useTheme, watchErrors, devSignIn } from './helpers';

/**
 * Officers and onboarding against the Go server (API_ORIGIN, DEV_AUTH=1, seeded). No
 * Discord bot, SMTP or Google is configured there, so invites are links only and
 * calendar delivery shows "not configured".
 */

async function invite(page: Page, name: string, discordId: string) {
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  await d.getByLabel('Name').fill(name);
  await d.getByLabel('Discord user ID').fill(discordId);
  await d.locator('[data-invite-school-email]').fill(`invitee.${discordId}@example.org`);
  // Two teams: a person can be on several.
  await d.locator('#inv-team').getByLabel('Build', { exact: true }).check();
  await d.locator('#inv-team').getByLabel('Events', { exact: true }).check();
  // No bot token: DM is unavailable and its card says so.
  await expect(d.locator('[data-invite-dm]')).toBeDisabled();
  await expect(d).toContainText('Not available: no Discord bot token is saved.');
  await expect(d.locator('[data-send-invite]')).toHaveText('Create link');
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('[data-invite-link] code')).toContainText('/login?invite=');
  await d.getByRole('button', { name: 'Done' }).click();
}

test('invite → sign in as the invitee → onboarding → home', async ({ page }) => {
  const errors = watchErrors(page);
  const id = discordId();
  await devLogin(page, 'coordinator');
  await invite(page, 'Robin Park', id);
  await page.getByRole('tab', { name: /^Invites/ }).click();
  await expect(page.locator(`[data-invite="${id}"]`)).toContainText('Awaiting sign-in');

  // Inviting an existing account is refused with a clear reason.
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('#inv-name-error')).toBeVisible();
  await d.getByLabel('Name').fill('Priya');
  await d.getByLabel('Discord user ID').fill('100000000000000002');
  await d.locator('[data-invite-school-email]').fill('priya.again@example.org');
  await d.locator('#inv-team input[type=checkbox]').first().check();
  await d.locator('[data-send-invite]').click();
  await expect(d.getByRole('alert')).toContainText('already belongs to');
  await d.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Discard changes' }).click();

  // Sign in as the invitee: their account is created and onboarding starts.
  await page.goto('about:blank'); // leave first: a late 401 would send the next page to sign-in
  await page.context().clearCookies();
  await devSignIn(page, { discord: id });
  await expect(page).toHaveURL(/\/onboarding$/);
  // The welcome intro comes first; skipping it lands on the first intake stage.
  const skipIntro = async () => {
    // There is no Skip button; Escape is the invisible skip.
    await expect(page.locator('.wi')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.wi')).toHaveCount(0, { timeout: 5000 });
  };
  await skipIntro();
  await expect(page.locator('#step-title')).toHaveText('Your details');
  await expect(page.locator('[data-onb-user]')).toHaveText('Signed in as Robin Park'); // names keep their capitals
  // Other pages send unfinished invitees back here. The intro plays once per account in a
  // browser, so it does not come back.
  await page.goto('/finance');
  await expect(page).toHaveURL(/\/onboarding$/);
  await expect(page.locator('#step-title')).toHaveText('Your details');
  await expect(page.locator('.wi')).toHaveCount(0);

  // Profile: inline errors, then a valid month-day birthday.
  await expect(page.locator('[data-finish-later]')).toBeVisible(); // phones too
  await page.locator('[data-onb-next]').click();
  await expect(page.locator('#pf-phone-error')).toContainText('phone');
  await expect(page.locator('#pf-birthday-error')).toBeVisible();
  await expect(page.locator('#pf-birthday-hint')).toHaveText('Month and day only; the year is not collected. Visible to all officers.');
  await page.getByLabel('Phone (required)').fill('+1 206 555 0177');
  await page.getByLabel('Birthday month').selectOption('04');
  await page.getByLabel('Birthday day').selectOption('21');
  await page.locator('[data-onb-next]').click();
  await expect(page.locator('.onb')).toHaveAttribute('data-step', '2');
  await page.locator('[data-onb-next]').click(); // about you: all optional
  await expect(page.locator('.onb')).toHaveAttribute('data-step', '3');
  await page.locator('[data-onb-next]').click(); // your role

  // Widgets, then done.
  await page.getByLabel('Budget vs actual').uncheck();
  await page.locator('[data-onb-next]').click();
  // Review, then finish.
  await expect(page.locator('#step-title')).toHaveText('Review');
  await expect(page.locator('[data-onb-summary="widgets"]')).not.toContainText('Budget vs actual');
  await expect(page.locator('[data-onb-next]')).toHaveText('Finish setup');
  await page.locator('[data-onb-next]').click();
  await expect(page).toHaveURL(/\/\?tutorial=onboarding/); // Home, with the guided tour
  await page.getByRole('button', { name: 'Skip tour' }).click();
  await settle(page);

  // The coordinator (Edit officers) sees them as an officer with a phone; officers don't see phones.
  await page.goto('about:blank'); // leave first: a late 401 would send the next page to sign-in
  await page.context().clearCookies();
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.getByRole('button', { name: 'Robin Park' }).first().click();
  await expect(openDialog(page).locator('[data-phone]')).toHaveText('+1 206 555 0177');
  // Both teams from the invite are on the profile.
  await expect(openDialog(page)).toContainText('Build, Events');
  // The coordinator deactivates officers, but no one changes roles (both live on the Manage tab).
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  await expect(openDialog(page).getByRole('button', { name: 'Deactivate officer' })).toBeVisible();
  await expect(openDialog(page).getByLabel('Role')).toHaveCount(0);
  await page.keyboard.press('Escape');
  // Only owners can manage another owner. The coordinator also gets the sign-in attention
  // list, which names Sam too, so open him from the directory.
  await page.getByRole('table', { name: 'Officers directory' }).getByRole('button', { name: 'Sam Rivera' }).click();
  await expect(openDialog(page)).toContainText('Sam Rivera');
  await expect(openDialog(page).getByRole('tab', { name: 'Manage', exact: true })).toHaveCount(0);
  await expect(openDialog(page).getByRole('button', { name: 'Deactivate officer' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page).not.toHaveURL(/person=/); // closing goes Back: not once the page has been left
  await page.goto('about:blank'); // leave first: a late 401 would send the next page to sign-in
  await page.context().clearCookies();
  await devLogin(page, 'officer');
  await page.goto('/officers');
  await settle(page);
  await page.getByRole('button', { name: 'Robin Park' }).first().click();
  await expect(openDialog(page)).toContainText('Visible to people with the “Edit officers” permission');
  await expect(openDialog(page)).toContainText('Apr 21');
  // The only failed request is the deliberate re-invite of an existing account.
  expect(errors).toEqual(['http: /api/invites → 409']);
});

test('the team filter matches any of a person’s teams', async ({ page }, info) => {
  // Seed: Ava Romero is on Build and Events, Priya Shah on Events only.
  await devLogin(page, 'officer');
  await page.goto('/officers');
  await settle(page);
  const team = page.getByLabel('Team', { exact: true });
  if (info.project.name === 'phone') {
    await expect(team).toBeHidden();
    await page.getByRole('button', { name: 'Filters', exact: true }).click();
  }
  const section = page.locator('[data-section="officers"]');
  await team.selectOption({ label: 'Events' });
  await expect(section.getByRole('button', { name: 'Ava Romero' }).first()).toBeVisible();
  await expect(section.getByRole('button', { name: 'Priya Shah' }).first()).toBeVisible();
  await team.selectOption({ label: 'Build' });
  await expect(section.getByRole('button', { name: 'Ava Romero' }).first()).toBeVisible();
  await expect(section.getByRole('button', { name: 'Priya Shah' })).toHaveCount(0);
});

test('an unknown account from an invite link sees the unavailable screen', async ({ page }) => {
  await devSignIn(page, { discord: discordId() });
  await expect(page).toHaveURL(/error=not_allowlisted/);
  await page.goto('/onboarding?unavailable=1');
  await expect(page.locator('#step-title')).toHaveText('This invitation cannot be used');
  await expect(page.getByRole('link', { name: 'Return to sign in' })).toHaveAttribute('href', '/login');
});

test('The Officers page shows Officers, Club Support Contacts and Ex-Officers', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const name = `Support ${Date.now()}`;
  const made = await page.request.post('/api/contacts', { data: { name, org: 'Dept. of Things', role: 'Advisor', types: ['mentor', 'club_support'], email: 'adviser@example.org' } });
  expect(made.ok()).toBe(true);
  const plain = await page.request.post('/api/contacts', { data: { name: `Plain ${Date.now()}`, types: ['speaker'] } });
  const ids = [(await made.json()).contact.id as string, (await plain.json()).contact.id as string];
  try {
    // Ex-officers are the deactivated accounts; show one without touching shared seed data.
    await page.route('**/api/officers', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      const victim = body.officers.find((o: { name: string }) => o.name === 'Priya Shah');
      victim.active = false;
      body.formerPeople.push({ accounts: [victim.id], memberId: null, name: victim.name, preferredName: null, email: null, reason: 'account_off' });
      await route.fulfill({ response: res, json: body });
    });
    await page.goto('/officers');
    await settle(page);
    const officers = page.locator('[data-section="officers"]');
    const support = page.locator('[data-section="club-support"]');
    const ex = page.locator('[data-section="ex-officers"]');
    await expect(officers.getByRole('button', { name: /^Officers/ })).toBeVisible();
    await expect(officers).toContainText('Sam Rivera');
    await expect(officers).not.toContainText('Priya Shah');
    await expect(support.getByRole('heading', { name: /^Club Support contacts \d+$/ })).toBeVisible();
    await expect(support).toContainText(name);
    await expect(support).not.toContainText('Plain ');
    // The contact links sit in a column that phones fold into the drawer, so check presence.
    await expect(support.locator('a[aria-label="adviser@example.org"]')).toHaveAttribute('href', 'mailto:adviser@example.org');
    await expect(ex.getByRole('button', { name: /^Former officers/ })).toBeVisible();
    await expect(ex).toContainText('Priya Shah');
    // One search box narrows every section.
    await page.locator('[data-officer-search]').fill('Dept. of Things');
    await expect(support).toContainText(name);
    await expect(officers).not.toContainText('Sam Rivera');
    expect(await overflow(page)).toEqual([]);
  } finally {
    for (const id of ids) await page.request.delete(`/api/contacts/${id}`);
  }
});

test('a single officer account still shows its Club Support Contacts', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const name = `Solo ${Date.now()}`;
  const made = await page.request.post('/api/contacts', { data: { name, types: ['mentor', 'club_support'] } });
  const id = (await made.json()).contact.id as string;
  try {
    await page.route('**/api/officers', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.officers = body.officers.slice(0, 1);
      await route.fulfill({ response: res, json: body });
    });
    await page.goto('/officers');
    await settle(page);
    await expect(page.locator('[data-section="officers"] [data-officer]')).toHaveCount(1);
    await expect(page.locator('[data-section="club-support"]')).toContainText(name);
  } finally {
    await page.request.delete(`/api/contacts/${id}`);
  }
});

test('support contacts sit beside the officers at 1920, and under them at 1280', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers both widths');
  await devLogin(page, 'coordinator');
  const name = `Beside ${Date.now()}`;
  const made = await page.request.post('/api/contacts', { data: { name, org: 'Dept. of Things', role: 'Advisor', types: ['mentor', 'club_support'], email: 'adviser@example.org' } });
  const id = (await made.json()).contact.id as string;
  try {
    // Still boxes: without this the first reading is taken while the page slides in.
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.setViewportSize({ width: 1920, height: 1080 });
    await page.goto('/officers');
    await settle(page);
    const officers = page.locator('[data-people-card="officers"]');
    const support = page.locator('[data-people-card="support"]');
    const box = async (l: typeof officers) => (await l.boundingBox())!;
    const heads = () => officers.locator('thead th').evaluateAll((els) => els.filter((e) => e.getClientRects().length).map((e) => e.textContent!.trim()));
    let [o, s] = [await box(officers), await box(support)];
    expect(s.y).toBe(o.y);
    expect(Math.round(s.x - (o.x + o.width))).toBe(16);
    expect(s.width).toBeGreaterThanOrEqual(300);
    expect(s.width).toBeLessThanOrEqual(380);
    // Nothing is given up for it: the officers keep every column, and the contact's role and organization are under the name.
    expect(await heads()).toEqual(['Name', 'Title', 'Teams', 'Email', 'Sign-in', 'Since', 'Contact']);
    await expect(support.locator(`[data-support="${id}"] .person-sub`)).toBeVisible();
    await expect(support.locator(`[data-support="${id}"]`)).toContainText('Advisor · Dept. of Things');
    expect(await overflow(page)).toEqual([]);

    await page.setViewportSize({ width: 1280, height: 900 });
    [o, s] = [await box(officers), await box(support)];
    expect(s.x).toBe(o.x);
    expect(s.width).toBe(o.width);
    expect(Math.round(s.y - (o.y + o.height))).toBe(16);
    await expect(support.getByRole('columnheader', { name: 'Organization' })).toBeVisible();
    // The columns that are left fill the card: a hidden one leaves no gap at the end.
    const edge = async (l: typeof officers) => { const b = await box(l); return b.x + b.width; };
    expect((await edge(officers)) - (await edge(officers.locator('thead th').last()))).toBeLessThanOrEqual(2);
    expect(await overflow(page)).toEqual([]);
  } finally {
    await page.request.delete(`/api/contacts/${id}`);
  }
});

for (const theme of THEMES) {
  test(`officers page and invite dialog fit the screen (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    await devLogin(page, 'coordinator');
    await page.goto('/officers');
    await settle(page);
    await expect(page.locator('[data-directory]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    await page.screenshot({ path: `test-results/officers-${info.project.name}-${theme}.png`, fullPage: true });
    await page.locator('[data-open-invite]').click();
    await expect(openDialog(page)).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    await page.screenshot({ path: `test-results/officers-invite-${info.project.name}-${theme}.png` });
  });
}

test('a failed invite DM says once, in the dialog, to copy the link instead', async ({ page }) => {
  // The server's DM messages say only what happened; the dialog adds the action exactly once (D-29).
  await page.route('**/api/invites', async (r) => {
    const res = await r.fetch();
    const json = await res.json();
    if (r.request().method() === 'GET') json.dmConfigured = true;
    else json.dm = { status: 'failed', sentAt: null, message: 'Discord couldn’t deliver the invite.' };
    await r.fulfill({ response: res, json });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  const id = discordId();
  await d.getByLabel('Name').fill('Unreachable Invitee');
  await d.getByLabel('Discord user ID').fill(id);
  await d.locator('[data-invite-school-email]').fill(`unreachable.${id}@example.org`);
  await d.locator('#inv-team').getByLabel('Events', { exact: true }).check();
  await d.locator('[data-invite-dm]').check();
  await d.locator('[data-invite-copy]').uncheck();
  await d.locator('[data-send-invite]').click();
  const status = d.locator('[data-dm-status="failed"]');
  await expect(status).toHaveText('Discord couldn’t deliver the invite. Copy the link below instead.');
  await expect(d.locator('[data-invite-link] code')).toContainText('/login?invite=');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});
