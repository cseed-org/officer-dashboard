import { expect, test, type Browser, type Page } from '@playwright/test';
import { devLogin, devSignIn, keepDesignDraft, openDialog, ownerLoginAvailable, settle, THEMES, useTheme, watchErrors } from './helpers';
import { drawn, focusAtOnce, openSection, openSettings, settingsDialog } from './settings-helpers';
import { columnOverflow, expectStep, ORG, OWNER_EMAIL, restoreInstall, type ClubBefore } from './org-setup-helpers';
import { shotsDir } from './shots';

const shots = shotsDir('org-setup');

/**
 * Organization setup (/org-setup): the forced, one-time setup of a new install, in five named
 * steps (Organization, Teams, Connections, Review, Invite officers), then team management in
 * Settings. The dev sign-in resets the install to "needs setup" (as=owner with orgsetup=reset,
 * local servers only), and each test puts it back when it ends, pass or fail.
 * SHOTS=org-setup also runs the dark theme and saves review screenshots (shots.ts).
 */
test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');

const TEAM = 'QA Crew';
const TEAM_RENAMED = 'QA Team';

const next = (page: Page) => page.locator('[data-onb-next]');
const back = (page: Page) => page.locator('[data-onb-back]');
const stepItem = (page: Page, key: string) => page.locator(`[data-step-item="${key}"]`);
const progress = async (page: Page) => (await (await page.request.get('/api/org-setup/progress')).json()) as { step: string; completed: boolean };

/** Step 1, filled and saved. */
async function fillOrganization(page: Page) {
  await page.locator('#org-orgName').fill(ORG);
  await page.locator('#org-location').fill('Austin, TX');
  await page.locator('#org-clubTimezone').fill('America/Chicago');
  await page.locator('#org-signInEmail').fill(OWNER_EMAIL);
  await next(page).click();
  await expectStep(page, 'Teams', 2);
}

/** The same owner in a brand-new browser context (another browser or device): where do they land? */
async function returnInNewBrowser(browser: Browser, check: (page: Page) => Promise<void>) {
  const context = await browser.newContext();
  const page = await context.newPage();
  try {
    await devSignIn(page, { as: 'owner' }, '/events');
    await settle(page);
    await check(page);
  } finally {
    await context.close();
  }
}

for (const theme of shots ? THEMES : (['light'] as const)) {
  test(`organization setup: five steps forward, Back from every step, Edit from Review, finish, invite (${theme})`, async ({ page }, info) => {
    test.setTimeout(240_000);
    const shot = async (name: string) => {
      if (!shots) return;
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${shots}/org-setup-${info.project.name}-${theme}-${name}.png`, fullPage: !(await openDialog(page).count()) });
    };
    const discordId = `1000000000000099${{ phone: '01', tablet: '02', desktop: '03' }[info.project.name] ?? '09'}`;
    await useTheme(page, theme);
    const errors = watchErrors(page);

    // The install as it was, to restore at the end.
    await devSignIn(page, { as: 'owner' });
    const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
    try {
      // A new install: setup is required, and the owner is sent to it from sign-in and from any page.
      await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
      await expect(page).toHaveURL(/\/org-setup(\?step=organization)?$/);
      await page.goto('/events');
      await expect(page).toHaveURL(/\/org-setup(\?step=organization)?$/);
      await settle(page);
      await expect(page.locator('#step-title')).toHaveText('Organization');
      // The stepper is an ordered list of the five named steps; only the first is reached.
      const steps = page.locator('ol[data-stepper] > li');
      await expect(steps).toHaveCount(5);
      await expect(steps).toHaveText([/Organization\s*Current/, /Teams\s*Not started/, /Connections\s*Not started/, /Review\s*Not started/, /Invite officers\s*Not started/]);
      await expect(steps.first()).toHaveAttribute('aria-current', 'step');
      await expect(page.locator('[data-stepper] button')).toHaveCount(0);
      await expect(page.locator('[data-step-required]')).toContainText('organization name, location, time zone and your school email');
      await expect(back(page)).toBeDisabled();

      // Nobody can be added yet. (The refusal is the expected 409.)
      const refused = await page.request.post('/api/invites', { data: { name: 'Too Soon', discordId, subteamIds: ['team-events'], schoolEmail: 'too.soon@example.org' } });
      expect(refused.status()).toBe(409);
      expect((await refused.json()).error.code).toBe('org_setup_required');

      // 1 · Organization. A new install has no name and no location; the time zone starts from this device.
      await expect(page.locator('#org-orgName')).toHaveValue('');
      await expect(page.locator('#org-location')).toHaveValue('');
      await expect(page.locator('#org-clubTimezone')).toHaveValue('America/Los_Angeles');
      await next(page).click();
      await expect(page.locator('#org-orgName-error')).toHaveText('Enter the organization’s name.');
      await expect(page.locator('#org-orgName')).toBeFocused();
      await page.locator('#org-orgName').fill(ORG);
      await page.locator('#org-location').fill('Austin, TX');
      await page.locator('#org-clubTimezone').fill('America/Chicago');
      // This dev server does not verify Cloudflare sign-ins, so the owner types their own
      // sign-in email. It is required: empty and malformed are refused.
      const signIn = page.locator('#org-signInEmail');
      await expect(signIn).toHaveAttribute('data-org-sign-in-email', 'typed');
      await signIn.fill('');
      await next(page).click();
      await expect(page.locator('#org-signInEmail-error')).toContainText('Enter your school email');
      await expect(signIn).toBeFocused();
      for (const wrong of ['owner', 'a@b.c']) {
        await signIn.fill(wrong);
        await expect(page.locator('#org-signInEmail-error')).toHaveCount(0);
        await next(page).click();
        await expect(page.locator('#org-signInEmail-error')).toHaveText('That isn’t an email address.');
      }
      await signIn.fill(` ${OWNER_EMAIL.toUpperCase()} `);
      expect(await columnOverflow(page)).toEqual([]);
      await shot('1-organization');
      await next(page).click();

      // 2 · Teams, in the URL too. No team is special: any can be renamed or removed, and any
      // can handle design requests. Names are unique ignoring case.
      await expectStep(page, 'Teams', 2);
      await expect(page).toHaveURL(/\/org-setup\?step=teams$/);
      expect((await progress(page)).step).toBe('teams');
      const teams = page.locator('[data-teams]');
      await expect(teams.locator('[data-team="Design"]')).toHaveAttribute('data-team-design', 'on');
      await expect(teams.locator('[data-team="Design"]')).toContainText('Handles design requests');
      await expect(teams.getByRole('button', { name: 'Rename Design' })).toBeEnabled();
      await expect(teams.getByRole('button', { name: 'Remove Design' })).toBeEnabled();
      await teams.locator('#team-new').fill(TEAM);
      await teams.locator('[data-team-add]').click();
      await expect(teams.locator(`[data-team="${TEAM}"]`)).toBeVisible();
      await teams.locator('#team-new').fill(TEAM.toUpperCase());
      await teams.locator('[data-team-add]').click();
      await expect(teams.locator('#team-new-error')).toHaveText('Another team already has that name.');
      await teams.locator('#team-new').fill('design');
      await teams.locator('[data-team-add]').click();
      await expect(teams.locator('#team-new-error')).toHaveText('Another team already has that name.');
      await teams.locator('#team-new').fill('');
      // The design switch goes on any team, and comes off again: a real switch, with its
      // state in words, that the keyboard operates.
      const row = teams.locator(`[data-team="${TEAM}"]`);
      await expect(row).toHaveAttribute('data-team-design', 'off');
      await row.locator('summary').click();
      const sw = row.getByRole('switch', { name: `${TEAM}: Handles design requests`, exact: true });
      await expect(sw).not.toBeChecked();
      await expect(sw.locator('xpath=../..').locator('.badge')).toHaveText('Off');
      await sw.focus();
      await page.keyboard.press('Space');
      await expect(row).toHaveAttribute('data-team-design', 'on');
      await expect(sw).toBeChecked();
      await expect(sw).toBeEnabled();
      await sw.focus();
      await page.keyboard.press('Space');
      await expect(teams.locator(`[data-team="${TEAM}"][data-team-design="off"]`)).toBeVisible();
      await teams.getByRole('button', { name: `Rename ${TEAM}` }).click();
      await teams.getByLabel(`New name for ${TEAM}`).fill(TEAM_RENAMED);
      await teams.getByRole('button', { name: 'Save' }).click();
      await expect(teams.locator(`[data-team="${TEAM_RENAMED}"]`)).toBeVisible();
      expect(await columnOverflow(page)).toEqual([]);
      await shot('2-teams');

      // Back keeps what was entered; the stepper and the browser's own Back and Forward move
      // between the steps already reached, and nowhere further.
      await back(page).click();
      await expectStep(page, 'Organization', 1);
      await expect(page).toHaveURL(/\?step=organization$/);
      await expect(page.locator('#org-orgName')).toHaveValue(ORG);
      await expect(stepItem(page, 'teams')).toHaveAttribute('data-step-state', 'In progress');
      await expect(stepItem(page, 'connections').getByRole('button')).toHaveCount(0);
      await stepItem(page, 'teams').getByRole('button').click();
      await expectStep(page, 'Teams', 2);
      await page.goBack();
      await expectStep(page, 'Organization', 1);
      await page.goForward();
      await expectStep(page, 'Teams', 2);
      // A field used as soon as the step shows keeps the focus and the text.
      await focusAtOnce(page, '#org-orgName');
      await back(page).click();
      await expect(page.locator('#step-title')).toHaveText('Organization');
      await drawn(page);
      await page.keyboard.press('ControlOrMeta+A');
      await page.keyboard.type('Typed at once');
      await expect(page.locator('#org-orgName')).toHaveValue('Typed at once');
      await page.locator('#org-orgName').fill(ORG);
      await next(page).click();
      await expectStep(page, 'Teams', 2);
      // A step not reached yet cannot be opened by its address.
      await page.goto('/org-setup?step=review');
      await settle(page);
      await expectStepLoaded(page, 'Teams');
      await next(page).click();

      // 3 · Connections: optional. The owner sees the keys table and what the server manages.
      await expectStep(page, 'Connections', 3);
      await expect(page.locator('[data-step-required]')).toContainText('nothing on this step');
      await expect(page.locator('[data-connection]')).toHaveCount(4);
      await expect(page.locator('[data-managed-on-server]')).toBeVisible();
      expect(await columnOverflow(page)).toEqual([]);
      await shot('3-connections');
      await back(page).click();
      await expectStep(page, 'Teams', 2);
      await next(page).click();
      await expectStep(page, 'Connections', 3);
      await next(page).click();

      // 4 · Review: every value so far, the owner's install checklist (which never blocks
      // finishing) and where the sign-in list stands.
      await expectStep(page, 'Review', 4);
      const org = page.locator('[data-org-summary="organization"]');
      await expect(org).toContainText(ORG);
      await expect(org).toContainText('America/Chicago');
      await expect(page.locator('[data-org-summary-sign-in]')).toHaveText(OWNER_EMAIL);
      await expect(page.locator('[data-org-summary="teams"]')).toContainText(TEAM_RENAMED);
      await expect(page.locator('[data-org-summary-connections]')).toBeVisible();
      await expect(page.locator('[data-org-summary-connections]')).toContainText('Discord bot');
      await expect(page.locator('[data-install-steps]')).toBeVisible();
      await expect(page.locator('[data-sign-in-list="off"]')).toContainText('isn’t managing the Cloudflare sign-in list');
      await expect(next(page)).toHaveText('Finish setup');
      // Before Finish the owner can open the install steps in Settings from here, and the checklist reads in sentence case.
      await expect(page.locator('[data-org-setup-link]')).toHaveAttribute('href', '/settings#install-steps');
      await expect(page.locator('[data-install-steps] .badge').first()).toHaveText(/^(Looks done|To do|Not known here|Off)$/);
      expect(await columnOverflow(page)).toEqual([]);
      await shot('4-review');

      // Edit a section: it opens that step, and its main action comes back here.
      await page.locator('[data-org-edit="organization"]').click();
      await expectStep(page, 'Organization', 1);
      await expect(page).toHaveURL(/\?step=organization&return=review$/);
      await expect(next(page)).toHaveText('Save and return to review');
      await page.locator('#org-location').fill('Austin, Texas');
      await next(page).click();
      await expectStep(page, 'Review', 4);
      await expect(org).toContainText('Austin, Texas');
      // An Edit left with Back to review drops the unsaved entries: reopening shows what is saved.
      await page.locator('[data-org-edit="organization"]').click();
      await expectStep(page, 'Organization', 1);
      await page.locator('#org-location').fill('Somewhere Unsaved');
      await back(page).click();
      await expectStep(page, 'Review', 4);
      await expect(org).toContainText('Austin, Texas');
      await page.locator('[data-org-edit="organization"]').click();
      await expect(page.locator('#org-location')).toHaveValue('Austin, Texas');
      await back(page).click();
      await expectStep(page, 'Review', 4);
      await page.locator('[data-org-edit="teams"]').click();
      await expectStep(page, 'Teams', 2);
      await expect(back(page)).toHaveText('Back to review');
      await back(page).click();
      await expectStep(page, 'Review', 4);
      await page.locator('[data-org-edit="connections"]').click();
      await expectStep(page, 'Connections', 3);
      await next(page).click();
      await expectStep(page, 'Review', 4);
      // Back from Review, step by step, to the first.
      await back(page).click();
      await expectStep(page, 'Connections', 3);
      await back(page).click();
      await expectStep(page, 'Teams', 2);
      await back(page).click();
      await expectStep(page, 'Organization', 1);
      await stepItem(page, 'review').getByRole('button').click();
      await expectStep(page, 'Review', 4);
      await next(page).click();

      // 5 · Invite officers, now that setup is finished. It can be skipped, and Back still
      // works: Review is read-only now, and the earlier steps are closed.
      await expectStep(page, 'Invite officers', 5);
      expect(await progress(page)).toMatchObject({ step: 'invite', completed: true });
      await expect(next(page)).toHaveText('Skip for now');
      await expect(page.locator('[data-org-invites-empty]')).toBeVisible();
      await expect(page.locator('[data-org-finish-later]')).toHaveCount(0);
      await shot('5-invite');
      await back(page).click();
      await expectStep(page, 'Review', 4);
      await expect(page.locator('[data-org-edit]')).toHaveCount(0);
      await expect(page.locator('[data-org-summary="organization"]')).toContainText(ORG);
      await expect(page.locator('[data-org-settings-link]').first()).toHaveAttribute('href', '/settings#organization');
      await expect(stepItem(page, 'teams').getByRole('button')).toHaveCount(0);
      await expect(back(page)).toBeDisabled();
      await expect(next(page)).toHaveText('Continue');
      await next(page).click();
      await expectStep(page, 'Invite officers', 5);
      // A reload stays on this step until the owner leaves it.
      await page.reload();
      await settle(page);
      await expectStepLoaded(page, 'Invite officers');

      await page.locator('[data-org-invite]').click();
      const dialog = openDialog(page);
      // The same form as on the Officers page: required fields are marked and checked.
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.locator('#inv-name-error')).toHaveText('Enter their full name');
      await expect(dialog.locator('#inv-discordId-error')).toContainText('17 to 20 digits');
      await expect(dialog.locator('#inv-schoolEmail-error')).toContainText('Enter their school email');
      await expect(dialog.locator('#inv-personalEmail-error')).toHaveCount(0); // optional
      await expect(dialog.locator('#inv-team-error')).toHaveText('Choose at least one team');
      await expect(dialog.getByLabel('Role', { exact: true })).toHaveCount(0);
      await expect(dialog.locator('#inv-name')).toBeFocused();
      // The setup page's own look: fields as high as in any pop-up, and two in a row on phones too.
      const [name, discord] = [await dialog.locator('#inv-name').boundingBox(), await dialog.locator('#inv-discord').boundingBox()];
      expect(name!.height).toBe(info.project.name === 'phone' ? 44 : 36);
      expect(discord!.x).toBeGreaterThan(name!.x + name!.width);
      await dialog.locator('#inv-name').fill('Sam Lee');
      await dialog.locator('#inv-discord').fill(discordId);
      await dialog.locator('#inv-team').getByLabel(TEAM_RENAMED, { exact: true }).check();
      await dialog.locator('#inv-team').getByLabel('Operations', { exact: true }).check();
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.locator('#inv-schoolEmail-error')).toContainText('Enter their school email');
      await expect(dialog.getByText(/The link expires/)).toHaveCount(0);
      await dialog.locator('[data-invite-school-email]').fill(`sam.lee.${info.project.name}@example.org`);
      await shot('5-invite-dialog');
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.locator('[data-invite-link] code')).toBeVisible();
      await expect(dialog.getByText(/The link expires/)).toBeVisible();
      await dialog.getByRole('button', { name: 'Done' }).click();
      // The invitations sent in this setup are listed.
      await expect(page.locator('[data-org-invited]')).toContainText('1 invitation sent');
      await expect(page.locator('[data-org-invites] tbody tr')).toHaveCount(1);
      const sent = page.locator(`[data-org-invite-row="${discordId}"]`);
      await expect(sent).toContainText('Sam Lee');
      await expect(sent).toContainText(TEAM_RENAMED);
      await expect(sent).toContainText('Awaiting sign-in');
      expect(await columnOverflow(page)).toEqual([]);
      await shot('5-invited');
      // The seeded owner has already been through their own onboarding, so Home is next.
      await expect(next(page)).toHaveText('Go to dashboard');
      await next(page).click();
      await expect(page).toHaveURL(/\/$/);
      expect((await progress(page)).step).toBe('done');

      // Setup happens once: the page is Home from now on, and nothing redirects there.
      await page.goto('/org-setup');
      await expect(page).toHaveURL(/\/$/);

      // Settings keeps everything editable: the name, and the teams. Removing a team in use
      // asks where its people and invites go.
      await page.goto('/settings#teams');
      await settle(page);
      await openSettings(page, 'organization');
      await expect(page.locator('#club-org-name')).toHaveValue(ORG);
      await openSettings(page, 'teams');
      const panel = page.locator('[data-teams]');
      await openSection(page, TEAM_RENAMED);
      await panel.getByRole('button', { name: `Remove ${TEAM_RENAMED}` }).click();
      await panel.locator('[data-team-remove-confirm]').click();
      await expect(panel.getByText(`${TEAM_RENAMED} still has 1 invite.`, { exact: false })).toBeVisible();
      await panel.getByLabel('Move them to').selectOption({ label: 'Operations' });
      expect(await columnOverflow(page)).toEqual([]);
      if (shots) await settingsDialog(page).screenshot({ path: `${shots}/org-setup-${info.project.name}-${theme}-6-settings-teams.png` });
      await panel.locator('[data-team-remove-confirm]').click();
      await expect(panel.locator('[data-teams-note]')).toHaveText(`Removed ${TEAM_RENAMED}. Its events, and anyone with no other team, moved to Operations.`);
      await expect(panel.locator(`[data-team="${TEAM_RENAMED}"]`)).toHaveCount(0);
      const moved = (await (await page.request.get('/api/invites')).json()) as { invites: { discordId: string; subteams: { name: string }[] }[] };
      // The invite was on two teams, so it just lost the removed one.
      expect(moved.invites.find((i) => i.discordId === discordId)?.subteams.map((t) => t.name)).toEqual(['Operations']);

      // Expected refusals: the early invite, the duplicate team names, the team in use.
      expect(errors.filter((e) => !/\/api\/(invites|subteams(\/[\w-]+)?) → 409$/.test(e))).toEqual([]);
    } finally {
      await devSignIn(page, { as: 'owner' }).catch(() => {});
      await restoreInstall(page.request, before, { discordIds: [discordId], teams: [TEAM, TEAM_RENAMED] });
    }
  });
}

/** After a page load focus is not moved, so only the heading and the stepper are checked. */
async function expectStepLoaded(page: Page, title: string) {
  await expect(page.locator('#step-title')).toHaveText(title);
  await expect(page.locator('[data-stepper] > li[aria-current="step"] .step-name')).toHaveText(title);
}

test('an owner who leaves at any step lands back on it in a new browser, with everything saved; nothing locks them out', async ({ page, browser }, info) => {
  test.setTimeout(240_000);
  const team = `Resume ${info.project.name}`;
  await devSignIn(page, { as: 'owner' });
  const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
  try {
    await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
    await settle(page);

    // Left at step 1 with nothing saved: a new browser starts there, and so does every page.
    await returnInNewBrowser(browser, async (p) => {
      await expect(p).toHaveURL(/\/org-setup\?step=organization$/);
      await expectStepLoaded(p, 'Organization');
      await expect(p.locator('#org-orgName')).toHaveValue('');
    });
    // With setup unfinished the owner can still sign out, and still reach what setup needs
    // (Connections, install steps), which says so and links back. Other pages return to setup.
    await page.goto('/setup#connections');
    await settle(page);
    await expect(page).toHaveURL(/\/settings#connections$/);
    await expect(page.locator('[data-connection]')).toHaveCount(4);
    await openSettings(page, 'install-steps');
    await expect(page.locator('[data-install-steps]')).toBeVisible();
    await page.locator('[data-org-setup-unfinished] a').click();
    await expect(page).toHaveURL(/\/org-setup/);
    await settle(page);
    // Settings itself stays open to the owner, with only what setup needs and the same link back.
    await page.goto('/settings');
    await expect(settingsDialog(page).getByRole('link', { name: 'Return to organization setup' })).toHaveCount(1);
    await expect(settingsDialog(page).locator('.st-list [data-panel]')).toHaveCount(5);
    for (const path of ['/', '/officers', '/onboarding']) {
      await page.goto(path);
      await expect(page, path).toHaveURL(/\/org-setup/);
    }
    await settle(page);
    await expect(page.locator('[data-org-sign-out]')).toBeVisible();

    // Save and finish later at step 1 with half the fields: it says they are not saved, and
    // leaving without them is one press. Signing in again returns to step 1.
    await page.locator('#org-orgName').fill(ORG);
    const draft = await keepDesignDraft(page);
    await page.locator('[data-org-finish-later]').click();
    await expect(page.locator('[data-step-error]')).toContainText('not saved yet');
    await page.locator('[data-step-error]').getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page).toHaveURL(/\/login/);
    expect(await draft()).toBeNull();
    await devSignIn(page, { as: 'owner' });
    await expect(page).toHaveURL(/\/org-setup\?step=organization$/);
    await settle(page);

    // Step 1 saved, left at Teams.
    await fillOrganization(page);
    await returnInNewBrowser(browser, async (p) => {
      await expect(p).toHaveURL(/\/org-setup\?step=teams$/);
      await expectStepLoaded(p, 'Teams');
      await expect(p.locator('[data-step-item="organization"]')).toHaveAttribute('data-step-state', 'Complete');
      // What was saved is intact, one step back.
      await p.locator('[data-onb-back]').click();
      await expect(p.locator('#org-orgName')).toHaveValue(ORG);
      await expect(p.locator('#org-signInEmail')).toHaveValue(OWNER_EMAIL);
    });
    // The footer says where setup resumes, and Save and finish later signs out without losing anything.
    await expect(page.locator('[data-org-finish-later-note]')).toContainText('resumes at this step');
    await page.locator('#team-new').fill(team);
    await page.locator('[data-team-add]').click();
    await expect(page.locator(`[data-team="${team}"]`)).toBeVisible();
    await page.locator('[data-org-finish-later]').click();
    await expect(page).toHaveURL(/\/login/);
    await devSignIn(page, { as: 'owner' }, '/finance');
    await expect(page).toHaveURL(/\/org-setup\?step=teams$/);
    await settle(page);
    await expect(page.locator(`[data-team="${team}"]`)).toBeVisible();

    // Left at Connections, then at Review.
    await next(page).click();
    await expectStep(page, 'Connections', 3);
    await returnInNewBrowser(browser, async (p) => {
      await expect(p).toHaveURL(/\/org-setup\?step=connections$/);
      await expectStepLoaded(p, 'Connections');
    });
    await next(page).click();
    await expectStep(page, 'Review', 4);
    // Going back does not move the saved place back: a new browser still resumes at Review.
    await back(page).click();
    await expectStep(page, 'Connections', 3);
    await expect(page.locator('[data-org-finish-later-note]')).toContainText('resumes at Review');
    await returnInNewBrowser(browser, async (p) => {
      await expect(p).toHaveURL(/\/org-setup\?step=review$/);
      await expectStepLoaded(p, 'Review');
      await expect(p.locator('[data-org-summary="organization"]')).toContainText(ORG);
      await expect(p.locator('[data-org-summary="teams"]')).toContainText(team);
      await expect(p.locator('[data-onb-next]')).toHaveText('Finish setup');
    });

    // Finished in one browser: another one opens the invite step, and can leave it.
    await stepItem(page, 'review').getByRole('button').click();
    await next(page).click();
    await expectStep(page, 'Invite officers', 5);
    const context = await browser.newContext();
    const other = await context.newPage();
    try {
      // Setup no longer holds the owner: sign-in goes where they asked.
      await devSignIn(other, { as: 'owner' }, '/events');
      await expect(other).toHaveURL(/\/events$/);
      await other.goto('/org-setup');
      await settle(other);
      await expectStepLoaded(other, 'Invite officers');
      await other.locator('[data-onb-next]').click();
      await expect(other).toHaveURL(/\/$/);
    } finally {
      await context.close();
    }
    await page.goto('/org-setup');
    await expect(page).toHaveURL(/\/$/);
  } finally {
    await devSignIn(page, { as: 'owner' }).catch(() => {});
    await restoreInstall(page.request, before, { teams: [team] });
  }
});

test('organization setup: edits to step 1 are saved when the owner leaves by the stepper or the browser Back button', async ({ page }) => {
  await devSignIn(page, { as: 'owner' });
  const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
  try {
    await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
    await settle(page);
    await fillOrganization(page);
    await next(page).click();
    await expectStep(page, 'Connections', 3);
    await next(page).click();
    await expectStep(page, 'Review', 4);
    const org = page.locator('[data-org-summary="organization"]');
    const editOrganization = async () => {
      await page.locator('[data-org-edit="organization"]').click();
      await expectStep(page, 'Organization', 1);
    };

    await editOrganization();
    await page.locator('#org-location').fill('Austin, Texas');
    await stepItem(page, 'review').getByRole('button').click();
    await expectStep(page, 'Review', 4);
    await expect(org).toContainText('Austin, Texas');

    await editOrganization();
    await page.locator('#org-location').fill('Dallas, Texas');
    await page.goBack();
    await expectStep(page, 'Review', 4);
    await expect(org).toContainText('Dallas, Texas');

    // Entries that cannot be saved keep the owner on the step, with the reason.
    await editOrganization();
    await page.locator('#org-orgName').fill('');
    await page.goBack();
    await expect(page.locator('#org-orgName-error')).toHaveText('Enter the organization’s name.');
    await expect(page).toHaveURL(/\?step=organization&return=review$/);
    await stepItem(page, 'review').getByRole('button').click();
    await expect(page.locator('#org-orgName')).toBeFocused();
    await expect(page.locator('#step-title')).toHaveText('Organization');
    await back(page).click();
    await expectStep(page, 'Review', 4);
    await expect(org).toContainText(ORG);
  } finally {
    await devSignIn(page, { as: 'owner' }).catch(() => {});
    await restoreInstall(page.request, before);
  }
});

test('organization setup: Save and finish later says why step 1 could not be saved', async ({ page }) => {
  await devSignIn(page, { as: 'owner' });
  const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
  try {
    await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
    await settle(page);
    await page.locator('#org-orgName').fill(ORG);
    await page.locator('#org-location').fill('Austin, TX');
    await page.locator('#org-signInEmail').fill(OWNER_EMAIL);
    const reason = 'The database is busy. Try again in a minute.';
    await page.route('**/api/club/settings', (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: reason } } }) : route.fallback(),
    );
    await page.locator('[data-org-finish-later]').click();
    const error = page.locator('[data-step-error]');
    await expect(error).toContainText(reason);
    await expect(error).not.toContainText('marked fields');
    await error.getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page).toHaveURL(/\/login/);
  } finally {
    await devSignIn(page, { as: 'owner' }).catch(() => {});
    await restoreInstall(page.request, before);
  }
});

test('organization setup: on a new install, a changed time zone alone is an unsaved change', async ({ page }) => {
  await devSignIn(page, { as: 'owner' });
  const before = (await (await page.request.get('/api/club/settings')).json()) as ClubBefore;
  try {
    await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
    await settle(page);
    const zone = page.locator('#org-clubTimezone');
    await expect(zone).not.toHaveValue('');
    await zone.fill((await zone.inputValue()) === 'America/Chicago' ? 'America/Denver' : 'America/Chicago');
    await page.locator('[data-org-finish-later]').click();
    await expect(page.locator('[data-step-error]')).toContainText('not saved yet');
    await expect(page).toHaveURL(/\/org-setup/);
    // Left untouched, nothing is unsaved: it signs out at once.
    await page.reload();
    await settle(page);
    await page.locator('[data-org-finish-later]').click();
    await expect(page).toHaveURL(/\/login/);
  } finally {
    await devSignIn(page, { as: 'owner' }).catch(() => {});
    await restoreInstall(page.request, before);
  }
});

test('officers and coordinators are not sent to organization setup and cannot manage teams', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/org-setup');
  await expect(page).toHaveURL(/\/$/);
  await page.goto('/settings');
  await settle(page);
  // Club details needs Organization settings and Teams needs Manage teams: neither is listed, nor opens by its address.
  for (const id of ['organization', 'teams']) await expect(settingsDialog(page).locator(`.st-list [data-panel="${id}"]`)).toHaveCount(0);
  await page.goto('/settings#organization');
  await expect(settingsDialog(page).locator('[data-settings-missing="organization"]')).toBeVisible();
  // An old Teams address shows them the teams they are on, in their profile.
  await page.goto('/settings#teams');
  await expect(settingsDialog(page).locator('[data-settings-panel="profile"] #profile-teams')).toBeVisible();
  await expect(page.locator('[data-teams]')).toHaveCount(0);
  await expect(page.locator('[data-team-add], [data-teams] button[aria-label^="Rename "]')).toHaveCount(0);
  for (const as of ['officer', 'coordinator'] as const) {
    await devLogin(page, as);
    expect((await page.request.post('/api/subteams', { data: { name: 'Rogue' } })).status()).toBe(403);
    expect((await page.request.post('/api/org-setup/complete')).status()).toBe(403);
  }
});
