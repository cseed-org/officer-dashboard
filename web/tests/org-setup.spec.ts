import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { devLogin, devSignIn, openDialog, overflow, ownerLoginAvailable, settle, THEMES, useTheme, watchErrors } from './helpers';

/**
 * Organization setup (/org-setup): the forced, one-time setup of a new install, then team
 * management in Settings. The dev sign-in resets the install to "needs setup" (as=owner with
 * orgsetup=reset, local servers only), and the test puts it back when it ends, pass or fail.
 * SHOTS=1 also runs the dark theme and saves review screenshots to tmp/shots/.
 */
test.skip(!ownerLoginAvailable, 'owner dev sign-in needs a local server without DEV_AUTH_KEY');

const ORG = 'Playwright Builders';
const TEAM = 'QA Crew';
const TEAM_RENAMED = 'QA Team';
const OWNER_EMAIL = 'owner.signin@example.org';

/** Put the install back: named, set up, and without what this test added. */
async function restore(request: APIRequestContext, before: { orgName: string; location: string; clubTimezone: string }, discordId: string) {
  await request.put('/api/club/settings', { data: { orgName: before.orgName || 'CSEED', location: before.location, clubTimezone: before.clubTimezone } });
  // Finishing needs the owner's sign-in email, whether or not the test got as far as typing it.
  await request.put('/api/org-setup/sign-in-email', { data: { accessEmail: OWNER_EMAIL } });
  await request.post('/api/org-setup/complete');
  const invites = (await (await request.get('/api/invites')).json()) as { invites: { id: string; discordId: string }[] };
  for (const i of invites.invites.filter((i) => i.discordId === discordId)) await request.delete(`/api/invites/${i.id}`);
  const teams = (await (await request.get('/api/subteams')).json()) as { subteams: { id: string; name: string }[] };
  const fallback = teams.subteams.find((t) => t.name === 'Operations');
  for (const t of teams.subteams.filter((t) => [TEAM, TEAM_RENAMED].includes(t.name))) await request.delete(`/api/subteams/${t.id}${fallback ? `?reassignTo=${fallback.id}` : ''}`);
}

const next = (page: Page) => page.locator('[data-onb-next]');

for (const theme of process.env.SHOTS ? THEMES : (['light'] as const)) {
  test(`organization setup: name, teams, review, finish, invite (${theme})`, async ({ page }, info) => {
    const shot = async (name: string) => {
      if (!process.env.SHOTS) return;
      await page.waitForTimeout(900); // the step's entrance animation
      await page.screenshot({ path: `tmp/shots/org-setup-${info.project.name}-${theme}-${name}.png`, fullPage: !(await openDialog(page).count()) });
    };
    const discordId = `1000000000000099${{ phone: '01', tablet: '02', desktop: '03' }[info.project.name] ?? '09'}`;
    await useTheme(page, theme);
    const errors = watchErrors(page);

    // The install as it was, to restore at the end.
    await devSignIn(page, { as: 'owner' });
    const before = await (await page.request.get('/api/club/settings')).json();
    try {
      // A new install: setup is required, and the owner is sent to it from sign-in and from any page.
      await devSignIn(page, { as: 'owner', orgsetup: 'reset' });
      await expect(page).toHaveURL(/\/org-setup$/);
      await page.goto('/events');
      await expect(page).toHaveURL(/\/org-setup$/);
      await settle(page);
      await expect(page.locator('#step-title')).toContainText('organization');

      // Nobody can be added yet. (The refusal is the expected 409.)
      const refused = await page.request.post('/api/invites', { data: { name: 'Too Soon', discordId, subteamIds: ['team-events'], accessEmail: 'too.soon@example.org' } });
      expect(refused.status()).toBe(409);
      expect((await refused.json()).error.code).toBe('org_setup_required');

      // 1 · Organization. A new install has no name and no location; the time zone starts from this device.
      await expect(page.locator('#org-orgName')).toHaveValue('');
      await expect(page.locator('#org-location')).toHaveValue('');
      await expect(page.locator('#org-clubTimezone')).toHaveValue('America/Los_Angeles');
      await next(page).click();
      await expect(page.locator('#org-orgName-error')).toHaveText('Enter your organization’s name.');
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
      await expect(page.locator('#org-signInEmail-error')).toContainText('Enter your sign-in email');
      await expect(signIn).toBeFocused();
      await signIn.fill('owner');
      await next(page).click();
      await expect(page.locator('#org-signInEmail-error')).toHaveText('That isn’t an email address.');
      await signIn.fill(` ${OWNER_EMAIL.toUpperCase()} `);
      expect(await overflow(page)).toEqual([]);
      await shot('1-organization');
      await next(page).click();

      // 2 · Teams. No team is special: any can be renamed or removed, and any can handle design
      // requests. Names are unique ignoring case.
      await expect(page.locator('#step-title')).toContainText('team');
      const teams = page.locator('[data-teams]');
      await expect(teams.locator('[data-team="Design"]')).toContainText('handles design requests');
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
      // The design switch goes on any team, and comes off again.
      const row = teams.locator(`[data-team="${TEAM}"]`);
      await expect(row).toHaveAttribute('data-team-design', 'off');
      await row.getByRole('switch', { name: /Handles design requests/ }).check();
      await expect(teams.locator(`[data-team="${TEAM}"][data-team-design="on"]`)).toContainText('handles design requests');
      await teams.locator(`[data-team="${TEAM}"]`).getByRole('switch', { name: /Handles design requests/ }).uncheck();
      await expect(teams.locator(`[data-team="${TEAM}"][data-team-design="off"]`)).toBeVisible();
      await teams.getByRole('button', { name: `Rename ${TEAM}` }).click();
      await teams.getByLabel(`New name for ${TEAM}`).fill(TEAM_RENAMED);
      await teams.getByRole('button', { name: 'Save' }).click();
      await expect(teams.locator(`[data-team="${TEAM_RENAMED}"]`)).toBeVisible();
      expect(await overflow(page)).toEqual([]);
      await shot('2-teams');
      await next(page).click();

      // 3 · Review: what was set, and the owner's install checklist, which never blocks finishing.
      await expect(page.locator('[data-org-summary]')).toContainText(ORG);
      await expect(page.locator('[data-org-summary]')).toContainText('America/Chicago');
      await expect(page.locator('[data-org-summary]')).toContainText(TEAM_RENAMED);
      await expect(page.locator('[data-org-summary-sign-in]')).toHaveText(OWNER_EMAIL);
      await expect(page.locator('[data-install-steps]')).toBeVisible();
      // The review says where the sign-in list stands. Here the dashboard does not manage it.
      await expect(page.locator('[data-sign-in-list="off"]')).toContainText('isn’t managing the Cloudflare sign-in list');
      await expect(next(page)).toHaveText(/Finish setup/);
      // Back keeps what was entered.
      await page.locator('[data-onb-back]').click();
      await page.locator('[data-onb-back]').click();
      await expect(page.locator('#org-orgName')).toHaveValue(ORG);
      await next(page).click();
      await next(page).click();
      expect(await overflow(page)).toEqual([]);
      await shot('3-review');
      await next(page).click();

      // 4 · Invite, now that setup is finished. It can be skipped.
      await expect(page.locator('#step-title')).toContainText('officers');
      await expect(next(page)).toHaveText(/Skip for now/);
      await expect(page.locator('[data-onb-back]')).toBeDisabled();
      await shot('4-invite');
      await page.locator('[data-org-invite]').click();
      const dialog = openDialog(page);
      await dialog.locator('#inv-name').fill('Sam Lee');
      await dialog.locator('#inv-discord').fill(discordId);
      await dialog.locator('#inv-team').getByLabel(TEAM_RENAMED, { exact: true }).check();
      await dialog.locator('#inv-team').getByLabel('Operations', { exact: true }).check();
      // The invite step uses the same dialog, so the sign-in email is required here too.
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.locator('#inv-accessEmail-error')).toContainText('Enter their sign-in email');
      await expect(dialog.getByText(/The link expires/)).toHaveCount(0);
      await dialog.locator('[data-invite-access-email]').fill(`sam.lee.${info.project.name}@example.org`);
      await shot('4-invite-dialog');
      await dialog.locator('[data-send-invite]').click();
      await expect(dialog.getByText(/The link expires/)).toBeVisible();
      await dialog.getByRole('button', { name: 'Done' }).click();
      await expect(page.locator('[data-org-invited]')).toContainText('1 invitation sent');
      // The seeded owner has already been through their own onboarding, so Home is next.
      await expect(next(page)).toHaveText(/Go to dashboard/);
      await next(page).click();
      await expect(page).toHaveURL(/\/$/);

      // Setup happens once: the page is Home from now on, and nothing redirects there.
      await page.goto('/org-setup');
      await expect(page).toHaveURL(/\/$/);

      // Settings keeps everything editable: the name, and the teams. Removing a team in use
      // asks where its people and invites go.
      await page.goto('/settings#teams');
      await settle(page);
      await expect(page.locator('#club-org-name')).toHaveValue(ORG);
      const panel = page.locator('[data-teams]');
      await panel.getByRole('button', { name: `Remove ${TEAM_RENAMED}` }).click();
      await panel.locator('[data-team-remove-confirm]').click();
      await expect(panel.getByText(`${TEAM_RENAMED} still has 1 invite.`, { exact: false })).toBeVisible();
      await panel.getByLabel('Move them to').selectOption({ label: 'Operations' });
      await page.locator('#teams').scrollIntoViewIfNeeded();
      expect(await overflow(page)).toEqual([]);
      if (process.env.SHOTS) await page.locator('section[aria-labelledby="teams"]').screenshot({ path: `tmp/shots/org-setup-${info.project.name}-${theme}-5-settings-teams.png` });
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
      await restore(page.request, before, discordId);
    }
  });
}

test('officers and directors are not sent to organization setup and cannot manage teams', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/org-setup');
  await expect(page).toHaveURL(/\/$/);
  await page.goto('/settings');
  await settle(page);
  await expect(page.locator('#club-location')).toBeVisible();
  await expect(page.locator('[data-teams]')).toHaveCount(0);
  for (const as of ['officer', 'director'] as const) {
    await devLogin(page, as);
    expect((await page.request.post('/api/subteams', { data: { name: 'Rogue' } })).status()).toBe(403);
    expect((await page.request.post('/api/org-setup/complete')).status()).toBe(403);
  }
});
