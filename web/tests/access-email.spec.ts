import { expect, test, type Page } from '@playwright/test';
import { devLogin, devLoginOwner, devSignIn, discordId, openDialog, overflow, ownerLoginAvailable, settle, THEMES, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';

const shots = shotsDir('access-email');

/**
 * The sign-in email: where a person's one-time code goes. Nobody types it as such: it is the
 * person's school email, unless an admin ticks "Use personal email for sign-in" in the
 * officer's drawer. A school email is required when inviting or adding someone and can be
 * changed but not removed. In their own profile a person cannot change whichever of their two
 * emails is their sign-in email. On this dev server (no Cloudflare sync) the UI says
 * Cloudflare is still managed by hand.
 */

const stamp = () => `${Date.now()}${Math.floor(Math.random() * 1e4)}`;
const NOT_YET = 'isn’t managing the Cloudflare sign-in list';
const HELP = 'They will receive a one-time code at this address each time they sign in.';
const TICK_HELP = 'Cloudflare sends this person’s one-time code to their school email. Tick to send it to their personal email instead.';

async function openPerson(page: Page, id: string) {
  await page.goto(`/officers?person=${id}`);
  await expect(openDialog(page).getByRole('heading', { level: 2 })).toBeVisible();
}

async function openManage(page: Page, id: string) {
  await openPerson(page, id);
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  return openDialog(page).locator('[data-access-email]');
}

test('the invite dialog refuses an empty school email; the personal email is optional; edit details has the tick box', async ({ page }) => {
  const errors = watchErrors(page);
  const id = discordId();
  const school = `robin.${stamp()}@school.example`;
  const personal = `robin.${stamp()}@home.example`;
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  await d.getByLabel('Name').fill('Robin Access');
  await d.getByLabel('Discord user ID').fill(id);
  await d.locator('#inv-team input[type=checkbox]').first().check();
  const field = d.locator('[data-invite-school-email]');
  await expect(field).toHaveValue('');
  await expect(d.locator('label[for="inv-school"]')).toHaveText('School email');
  await expect(d.locator('label[for="inv-personal"]')).toHaveText('Personal email');
  await expect(field).toHaveAttribute('aria-required', 'true');
  await expect(d.locator('#inv-personal')).toBeVisible();
  await expect(d.locator('#inv-personal')).not.toHaveAttribute('required');
  await expect(d.locator('#inv-personal')).not.toHaveAttribute('aria-required', 'true');
  await expect(d.locator('#inv-school-hint')).toHaveText(HELP);
  await expect(d.getByText('Sign-in email', { exact: false })).toHaveCount(0);
  // Empty is refused in the dialog: nothing is sent, the field says why and takes focus.
  let posted = 0;
  page.on('request', (r) => {
    if (r.url().endsWith('/api/invites') && r.method() === 'POST') posted++;
  });
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('#inv-schoolEmail-error')).toContainText('Enter their school email');
  await expect(field).toBeFocused();
  expect(posted).toBe(0);
  await field.fill('not-an-email');
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('#inv-schoolEmail-error')).toBeVisible();
  // What the server would refuse is stopped here.
  await field.fill('a..b@school.example');
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('#inv-schoolEmail-error')).toHaveText('That isn’t an email address');
  expect(posted).toBe(0);
  await field.fill(`  ${school.toUpperCase()} `);
  await d.locator('[data-invite-personal-email]').fill(personal);
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('[data-invite-link] code')).toContainText('/login?invite=');
  expect(posted).toBe(1);
  await expect(d.locator('[data-invite-no-code="sync_off"]')).toContainText('or they get no sign-in code');
  await d.getByRole('button', { name: 'Done' }).click();

  await page.getByRole('tab', { name: /^Invites/ }).click();
  const row = page.locator(`[data-invite="${id}"]`);
  await row.locator('.person-name').click();
  const details = page.locator('#invite-details');
  await expect(details.locator('[data-invite-school-email]')).toHaveText(school);
  await expect(details.locator('[data-invite-personal-email]')).toHaveText(personal);
  await expect(details.locator('[data-invite-sign-in-uses]')).toHaveText('Signs in with their school email');
  // Edit details: tick to use the personal email.
  await details.locator('[data-invite-edit]').click();
  const edit = openDialog(page);
  await expect(edit.locator('[data-invite-edit-school-email]')).toHaveValue(school);
  await expect(edit.locator('#inv-edit-use-personal-hint')).toHaveText(TICK_HELP);
  await edit.getByLabel('Use personal email for sign-in').check();
  await edit.locator('[data-invite-edit-save]').click();
  await expect(openDialog(page)).toHaveCount(0);
  await row.locator('.person-name').click();
  await expect(details.locator('[data-invite-sign-in-uses]')).toHaveText('Signs in with their personal email');
  expect(errors).toEqual([]);
});

test('an invite with a stored address that breaks the rule can still be renamed', async ({ page }) => {
  const id = discordId();
  await devLogin(page, 'coordinator');
  const made = await page.request.post('/api/invites', { data: { name: 'Old Address', discordId: id, schoolEmail: `old.${id}@school.example`, subteamIds: ['team-events'], method: 'link' } });
  expect(made.ok(), await made.text()).toBe(true);
  await page.route('**/api/invites', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    json.invites.find((i: { discordId: string }) => i.discordId === id).schoolEmail = 'a&b@school.example';
    await route.fulfill({ response, json });
  });
  await page.goto('/officers?tab=invites');
  const row = page.locator(`[data-invite="${id}"]`);
  await row.locator('.person-name').click();
  await page.locator('#invite-details [data-invite-edit]').click();
  await page.locator('#inv-edit-name').fill('New Name');
  await page.locator('[data-invite-edit-save]').click();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(row).toContainText('New Name');
});

test('the officer drawer shows both emails and which one is used, and the tick box switches it', async ({ page }) => {
  const errors = watchErrors(page);
  const school = `ava.${stamp()}@school.example`;
  await devLogin(page, 'coordinator');
  let section = await openManage(page, 'user-ava');
  await expect(section.getByRole('heading', { name: 'Sign-in' })).toBeVisible();
  await expect(section.locator('#pd-access-hint')).toContainText(NOT_YET);
  await expect(section.locator('#pd-use-personal-hint')).toHaveText(TICK_HELP);
  await section.getByLabel('School email', { exact: true }).fill(school);
  await section.locator('[data-access-email-save]').click();
  await expect(section.getByRole('status')).toHaveText('Saved ✓ Nothing changed in Cloudflare.');
  await expect(section.locator('[data-drawer-sign-in-uses="school"]')).toContainText(`Signs in with their school email (${school})`);

  // Tick: the personal email (seeded) becomes the sign-in email.
  const personal = await section.getByLabel('Personal email', { exact: true }).inputValue();
  await section.getByLabel('Use personal email for sign-in').check();
  await section.locator('[data-access-email-save]').click();
  await expect(section.locator('[data-drawer-sign-in-uses="personal"]')).toContainText(`Signs in with their personal email (${personal})`);
  await openDialog(page).getByRole('tab', { name: 'Overview', exact: true }).click();
  const overview = openDialog(page).getByRole('tabpanel');
  await expect(overview.locator('[data-school-email]')).toHaveText(school);
  await expect(overview.locator('[data-personal-email]')).toHaveText(personal);
  await expect(overview.locator('[data-sign-in-uses="personal"]')).toHaveText('Signs in with their personal email');
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  await section.getByLabel('Personal email', { exact: true }).fill('');
  await section.locator('[data-access-email-save]').click();
  await expect(section.getByRole('alert')).toContainText('Add a personal email before using it for sign-in');
  await section.getByLabel('Personal email', { exact: true }).fill(personal);
  await section.getByLabel('Use personal email for sign-in').uncheck();
  await section.locator('[data-access-email-save]').click();
  await expect(section.locator('[data-drawer-sign-in-uses="school"]')).toBeVisible();
  // The school email can be changed, not removed.
  await section.getByLabel('School email', { exact: true }).fill('');
  await section.locator('[data-access-email-save]').click();
  await expect(section.getByRole('alert')).toContainText('can be changed but not removed');
  expect(errors).toEqual([]);
});

test('only owners switch their own: the tick box is off for a non-owner on themself', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const me = ((await (await page.request.get('/api/me')).json()) as { user: { id: string } }).user.id;
  const section = await openManage(page, me);
  await expect(section.getByLabel('Use personal email for sign-in')).toBeDisabled();
  await expect(section.locator('#pd-use-personal-hint')).toHaveText('You can’t change your own sign-in email. Ask another admin.');
});

// Re-review N3, with the owner's constraint: an install may have a single owner, so an
// owner can always switch their own.
test('an owner can tick the box for themself', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');
  await devLoginOwner(page);
  const me = ((await (await page.request.get('/api/me')).json()) as { user: { id: string } }).user.id;
  const section = await openManage(page, me);
  await expect(section.getByLabel('Use personal email for sign-in')).toBeEnabled();
  await expect(section.locator('#pd-use-personal-hint')).toHaveText(TICK_HELP);
});

test('an owner is told they change their own sign-in email, never to ask an admin', async ({ page }) => {
  test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');
  await devSignIn(page, { as: 'owner' }, '/settings#profile');
  await expect(page.locator('[data-profile-form]')).toBeVisible();
  // The read-only email's note (it may sit in the closed "More about you" section in Settings).
  await expect(page.locator('[data-profile-form]').getByText(/As an owner you (change it|add your school email) on your own record on the Officers page\./)).toHaveCount(1);
  await expect(page.locator('[data-profile-form]').getByText('Ask an admin', { exact: false })).toHaveCount(0);
});

test('in their own profile, an officer sees their sign-in email read-only and can edit the other one', async ({ page }) => {
  const errors = watchErrors(page);
  const school = `officer.${stamp()}@school.example`;
  await devLogin(page, 'officer');
  const me = ((await (await page.request.get('/api/me')).json()) as { user: { id: string } }).user.id;
  // Dispose of the current page before clearing the cookie so its background requests
  // cannot reach the server signed out during the account switch.
  await page.goto('about:blank');
  await page.context().clearCookies();
  await devLogin(page, 'coordinator');
  const section = await openManage(page, me);
  await section.getByLabel('School email', { exact: true }).fill(school);
  await section.locator('[data-access-email-save]').click();
  await expect(section.getByRole('status')).toContainText('Saved');

  await page.goto('about:blank');
  await page.context().clearCookies();
  await devLogin(page, 'officer');
  await page.goto('/settings#profile');
  await settle(page);
  const locked = page.locator('#pf-schoolEmail');
  await expect(locked).toHaveValue(school);
  await expect(locked).toHaveAttribute('readonly', '');
  await expect(page.locator('#pf-schoolEmail-hint')).toHaveText('This is your sign-in email. Ask an admin to change it.');
  const other = page.locator('#pf-personalEmail');
  await expect(other).not.toHaveAttribute('readonly', '');
  const personal = `officer.${stamp()}@home.example`;
  await other.fill(personal);
  // Wait for the answer, not just the request: reloading while it is in flight cancels the save.
  const put = page.waitForResponse((r) => r.url().endsWith('/api/me/profile') && r.request().method() === 'PUT');
  await page.getByRole('button', { name: /^Save/ }).first().click();
  const saved = await put;
  expect(saved.status()).toBe(200);
  const body = saved.request().postDataJSON() as Record<string, unknown>;
  expect(body.personalEmail).toBe(personal);
  expect('schoolEmail' in body).toBe(false);
  await page.reload();
  await settle(page);
  await expect(page.locator('#pf-personalEmail')).toHaveValue(personal);
  await expect(page.locator('#pf-schoolEmail')).toHaveValue(school);
  expect(errors).toEqual([]);
});

for (const theme of THEMES) {
  test(`the email fields fit and read clearly (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    await devLogin(page, 'coordinator');
    await page.goto('/officers');
    await settle(page);
    await page.locator('[data-open-invite]').click();
    await expect(openDialog(page).locator('[data-invite-school-email]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    if (shots) await page.screenshot({ path: `${shots}/invite-${info.project.name}-${theme}.png`, fullPage: true });
    await openDialog(page).getByRole('button', { name: 'Cancel' }).click();
    await openManage(page, 'user-priya');
    await expect(openDialog(page).locator('[data-use-personal-email]')).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    if (shots) await page.screenshot({ path: `${shots}/drawer-${info.project.name}-${theme}.png`, fullPage: true });
  });
}

test('Add officer marks what is required and says what each email is for', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/settings#accounts');
  await settle(page);
  await page.locator('[data-admin-create]').click();
  const d = page.locator('#add-officer[open]');
  await expect(d.locator('#au-school-hint')).toHaveText(HELP);
  await expect(d.locator('.field-label')).toHaveText(['Discord user ID (required)', 'Name (required)', 'Teams (required)', 'Title', 'Email', 'School email (required)', 'Personal email']);
  await expect(d.getByLabel('Email', { exact: true })).toHaveAccessibleDescription(/calendar invitations/);
  await expect(d.locator('[data-personal-email]')).toBeVisible();
  await expect(d.getByText('Sign-in email', { exact: false })).toHaveCount(0);
});

test('a fresh link keeps the invite’s emails; Edit invite details refuses to remove the school email', async ({ page }) => {
  const id = discordId();
  const email = `kept.${stamp()}@school.example`;
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const d = openDialog(page);
  await d.getByLabel('Name').fill('Kept Email');
  await d.getByLabel('Discord user ID').fill(id);
  await d.locator('#inv-team input[type=checkbox]').first().check();
  await d.locator('[data-invite-school-email]').fill(email);
  await d.locator('[data-send-invite]').click();
  await expect(d.locator('[data-invite-link] code')).toContainText('/login?invite=');
  await d.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('tab', { name: /^Invites/ }).click();
  const row = page.locator(`[data-invite="${id}"]`);
  const again = page.waitForRequest((r) => r.url().endsWith('/api/invites') && r.method() === 'POST');
  await row.getByRole('button', { name: 'Copy link' }).click();
  const body = (await again).postDataJSON() as Record<string, unknown>;
  expect('schoolEmail' in body || 'accessEmail' in body).toBe(false);
  await expect(page.locator('[data-invite-note]')).toContainText('New link for Kept Email');
  await row.locator('.person-name').click();
  await expect(page.locator('#invite-details [data-invite-school-email]')).toContainText(email);
  await page.locator('#invite-details [data-invite-edit]').click();
  const edit = openDialog(page);
  await expect(edit.locator('#inv-edit-school-hint')).toContainText('It can be changed, not removed');
  await expect(edit.locator('[data-invite-edit-school-email]')).toHaveValue(email);
  await edit.locator('[data-invite-edit-school-email]').fill('');
  let patched = 0;
  page.on('request', (r) => {
    if (r.url().includes('/api/invites/') && r.method() === 'PATCH') patched++;
  });
  await edit.locator('[data-invite-edit-save]').click();
  await expect(edit.locator('#inv-edit-schoolEmail-error')).toContainText('Enter their school email');
  expect(patched).toBe(0);
  await edit.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await row.locator('.person-name').click();
  await expect(page.locator('#invite-details [data-invite-school-email]')).toContainText(email);
});

test('add account over an expired invite says where the carried-over email came from', async ({ page }) => {
  // The server carries an expired invite's emails over (Go test TestAccessEmailAddAccountOverExpiredInvite);
  // here the response is shaped that way to check what the page says.
  await page.route('**/api/admin/users', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const res = await route.fetch({ postData: JSON.stringify({ ...route.request().postDataJSON(), schoolEmail: `carried.${stamp()}@example.org` }) });
    const json = await res.json();
    json.user.schoolEmail = 'carried@example.org';
    await route.fulfill({ response: res, json });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/settings#accounts');
  await settle(page);
  await page.locator('[data-admin-create]').click();
  const d = page.locator('#add-officer[open]');
  await d.getByLabel('Discord user id').fill(discordId());
  await d.getByLabel('Name (required)', { exact: true }).fill(`Carried ${stamp()}`);
  await d.locator('#au-subteam').getByLabel('Events', { exact: true }).check();
  await d.getByRole('button', { name: 'add officer' }).click();
  await expect(page.locator('[data-access-email-carried]')).toContainText('carried@example.org');
  await expect(page.locator('[data-access-email-carried]')).toContainText('expired invite');
});

// Review of #151, finding 2: someone with no sign-in email cannot choose one in their own
// profile: the school email is read-only, and only an admin (or a verified Cloudflare
// sign-in) fills it.
test('with no sign-in email yet, an officer cannot set their own school email', async ({ page }) => {
  // Riley (seeded) has no school email and so no sign-in email; no spec gives her one.
  await devSignIn(page, { as: 'officer', user: 'user-riley' });
  const me = 'user-riley';
  const profile = (await (await page.request.get('/api/me/profile')).json()) as { emails: { signInUses: string; locked: string } };
  expect(profile.emails).toMatchObject({ signInUses: '', locked: 'school' });
  await page.goto('/settings#profile');
  await settle(page);
  const school = page.locator('#pf-schoolEmail');
  await expect(school).toHaveAttribute('readonly', '');
  await expect(page.locator('#pf-schoolEmail-hint')).toHaveText('Your sign-in email is set by an admin. Ask one to add or confirm your school email.');
  const r = await page.request.put('/api/me/profile', { data: { phone: '+1 206 555 0100', birthday: '01-15', schoolEmail: `self.${me}@example.org` } });
  expect(r.status()).toBe(400);
});

// Re-review of #151, N1: a school email the person typed themself (kept by the update, not
// confirmed) is listed for Approve sign-in changes and confirmed in the drawer by an admin.
test('an unconfirmed school email is listed and an admin confirms it in the drawer', async ({ page }) => {
  const unconfirmed = (o: Record<string, unknown>) => {
    if (o.id !== 'user-riley') return o;
    return { ...o, schoolEmail: 'riley@school.example', accessEmail: undefined, signInUses: undefined };
  };
  await page.route('**/api/officers', async (r) => {
    const res = await r.fetch();
    const json = await res.json();
    json.officers = json.officers.map(unconfirmed);
    if (json.signInAttention) json.signInAttention = [{ userId: 'user-riley', name: 'Riley Park', kind: 'unconfirmed', email: 'riley@school.example', heldBy: null, heldByName: null, source: null }];
    await r.fulfill({ response: res, json });
  });
  await page.route('**/api/officers/user-riley', async (r) => {
    if (r.request().method() !== 'GET') return r.fallback();
    const res = await r.fetch();
    const json = await res.json();
    json.officer = unconfirmed(json.officer);
    await r.fulfill({ response: res, json });
  });
  const sent: unknown[] = [];
  await page.route('**/api/admin/users/user-riley', async (r) => {
    if (r.request().method() !== 'PATCH') return r.fallback();
    sent.push(r.request().postDataJSON());
    await r.fulfill({ json: { user: { id: 'user-riley' } } });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const item = page.locator('[data-sign-in-attention-item="unconfirmed"]');
  await expect(item).toContainText('Not confirmed yet: Riley Park');
  await item.getByRole('button', { name: 'Riley Park' }).click();
  await expect(openDialog(page).locator('[data-sign-in-issue]')).toContainText('Typed riley@school.example themself and has no sign-in email yet');
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  const confirm = openDialog(page).locator('[data-access-email-confirm]');
  await expect(confirm).toHaveText('Confirm riley@school.example for sign-in');
  await confirm.click();
  await expect.poll(() => sent).toEqual([{ schoolEmail: 'riley@school.example' }]);
});
