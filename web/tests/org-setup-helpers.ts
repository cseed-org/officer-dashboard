import { expect, type APIRequestContext, type Page } from '@playwright/test';

/** Shared by the organization setup specs (org-setup.spec.ts, setup-redesign-shots.spec.ts). */
export const OWNER_EMAIL = 'owner.signin@example.org';
export const ORG = 'Playwright Builders';

export type ClubBefore = { orgName: string; location: string; clubTimezone: string };

/**
 * Put the install back: named, set up, the wizard left, and without the invites and teams a
 * test added. Runs in a finally block, so it must work wherever the test stopped.
 */
export async function restoreInstall(request: APIRequestContext, before: ClubBefore, opts: { discordIds?: string[]; teams?: string[] } = {}) {
  await request.put('/api/club/settings', { data: { orgName: before.orgName || 'CSEED', location: before.location, clubTimezone: before.clubTimezone } });
  // Finishing needs the owner's sign-in email, whether or not the test got as far as typing it.
  await request.put('/api/org-setup/sign-in-email', { data: { schoolEmail: OWNER_EMAIL } });
  await request.post('/api/org-setup/complete');
  await request.put('/api/org-setup/progress', { data: { step: 'done' } });
  const invites = (await (await request.get('/api/invites')).json()) as { invites: { id: string; discordId: string }[] };
  for (const i of invites.invites.filter((i) => (opts.discordIds ?? []).includes(i.discordId))) await request.delete(`/api/invites/${i.id}`);
  const teams = (await (await request.get('/api/subteams')).json()) as { subteams: { id: string; name: string }[] };
  const fallback = teams.subteams.find((t) => t.name === 'Operations');
  for (const t of teams.subteams.filter((t) => (opts.teams ?? []).includes(t.name))) await request.delete(`/api/subteams/${t.id}${fallback ? `?reassignTo=${fallback.id}` : ''}`);
}

/** The wizard and onboarding scroll inside their own column: nothing in it may be wider than it. */
export async function columnOverflow(page: Page) {
  return page.evaluate(() => {
    const out: string[] = [];
    if (document.documentElement.scrollWidth > document.documentElement.clientWidth + 1) out.push('document scrolls sideways');
    const main = document.querySelector('.onb-main');
    if (main && main.scrollWidth > main.clientWidth + 1) out.push(`.onb-main scrollWidth ${main.scrollWidth} > ${main.clientWidth}`);
    return out;
  });
}

/** The step the wizard or onboarding shows, by its heading and its place in the stepper. */
export async function expectStep(page: Page, title: string, n: number) {
  await expect(page.locator('#step-title')).toHaveText(title);
  await expect(page.locator('[data-stepper] > li[aria-current="step"]')).toHaveCount(1);
  await expect(page.locator(`[data-stepper] > li:nth-child(${n})`)).toHaveAttribute('aria-current', 'step');
  // Focus moves to the step heading on every navigation.
  await expect(page.locator('#step-title')).toBeFocused();
}
