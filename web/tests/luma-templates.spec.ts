import { expect, type Page, test } from '@playwright/test';
import { devLogin, devLoginOwner, fillWhen, makeEvent, openDialog, openFold, overflow, ownerLoginAvailable, settle, watchErrors } from './helpers';

/**
 * Event hosts and lead (every template), and the Luma templates: No Luma, Free and Plus.
 * The Luma plan is a club setting, so these run one at a time and put it back to No Luma.
 */
test.describe.configure({ mode: 'serial' });

const inDays = (n: number, hour = 18) => {
  const d = new Date(Date.now() + n * 86_400_000);
  d.setUTCHours(hour + 8, 0, 0, 0);
  return d.toISOString();
};

/** Sign in as the owner, who holds Manage connections (the Luma plan is a Settings change). */
async function asManager(page: Page) {
  test.skip(!ownerLoginAvailable, 'changing the Luma plan needs owner sign-in: an unkeyed loopback server');
  await devLoginOwner(page);
}

async function setPlan(page: Page, plan: 'none' | 'free' | 'plus'): Promise<{ effectivePlan: string; planReason: string; canSaveKey: boolean }> {
  const r = await page.request.put('/api/settings/luma', { data: { plan } });
  expect(r.ok(), `PUT /api/settings/luma → ${r.status()}`).toBe(true);
  return (await r.json()).settings;
}

/** Plus runs as Free on a server with no Luma key: show the editor as Plus runs with one. */
async function asPlus(page: Page) {
  await page.route('**/api/lookups', async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), lumaPlan: 'plus' } });
  });
}

async function lookups(page: Page) {
  return page.request.get('/api/lookups').then((r) => r.json());
}

/** Create an event through the API with several host teams and officers. */
async function hostedEvent(page: Page, name: string, extra: Record<string, unknown> = {}) {
  const look = await lookups(page);
  const me = await page.request.get('/api/me').then((r) => r.json());
  const others = look.hosts.filter((h: { id: string }) => h.id !== me.user.id).slice(0, 4).map((h: { id: string }) => h.id);
  const teams = look.subteams.slice(0, 2).map((t: { id: string }) => t.id);
  const { id } = await makeEvent(page, { name, startsAt: inDays(9), endsAt: inDays(9, 20), location: 'The Nest · Room 250', description: 'Demos from five teams.\n\nBring a laptop.', hostTeamIds: teams, hostOfficerIds: others, noLuma: false, ...extra });
  return { id, me: me.user.id as string, others, teams };
}

test('hosts: the avatar row shows the lead first with a ring, then opens into the host list', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const { id, me, others } = await hostedEvent(page, `E2E hosts ${info.project.name} ${Date.now().toString(36)}`);
  try {
    await page.goto(`/events?id=${id}`);
    await settle(page);
    const row = page.locator('[data-host-row]');
    const faces = row.locator('[data-host-faces]');
    await expect(faces).toHaveAttribute('aria-expanded', 'false');
    // The lead, two more hosts, then +N for the rest.
    await expect(faces.locator('.host-face')).toHaveCount(4);
    await expect(faces.locator('.host-face').first()).toHaveClass(/host-face--lead/);
    await expect(faces.locator('.host-more')).toHaveText(`+${others.length + 1 - 3}`);
    await expect(row.locator('[data-host-item]')).toHaveCount(others.length + 1);
    // Hover opens it; Escape closes it; click pins it open (touch).
    await faces.hover();
    await expect(faces).toHaveAttribute('aria-expanded', 'true');
    await expect(row.locator('[data-host-item]').first()).toBeVisible();
    await expect(row.locator('[data-host-item]').first()).toContainText('Lead');
    await faces.press('Escape');
    await expect(faces).toHaveAttribute('aria-expanded', 'false');
    await page.mouse.move(0, 0);
    await faces.click();
    await expect(faces).toHaveAttribute('aria-expanded', 'true');
    // The lead is always a host, and is first.
    const detail = await page.request.get(`/api/events/${id}`).then((r) => r.json());
    expect(detail.event.hostProfiles[0]).toMatchObject({ id: me, lead: true });
    // The description sits below the details, at the bottom of the page.
    await expect(page.locator('[data-event-description]')).toContainText('Bring a laptop.');
    expect(await overflow(page)).toEqual([]);
    // Reduced motion: the list opens without a transition.
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.reload();
    await settle(page);
    const duration = await page.locator('.host-list-wrap').evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(duration.split(',').every((d) => parseFloat(d) === 0)).toBe(true);
    expect(errors).toEqual([]);
  } finally {
    await page.request.delete(`/api/events/${id}`);
  }
});

test('templates: Free needs the Luma link unless the event is No Luma; Plus says it publishes; No Luma shows nothing', async ({ page }, info) => {
  const errors = watchErrors(page);
  await asManager(page);
  try {
    await setPlan(page, 'free');
    await page.goto('/events?new=1');
    await settle(page);
    const editor = openDialog(page);
    const luma = editor.locator('[data-luma-template="free"]');
    await expect(luma).toBeVisible();
    await editor.getByLabel('Event name').fill(`E2E free ${info.project.name} ${Date.now().toString(36)}`);
    await fillWhen(editor, inDays(5).slice(0, 10), inDays(5).slice(11, 16));
    await editor.getByRole('button', { name: 'Save draft' }).click();
    await expect(editor.getByText("Paste the event's Luma link, or choose No Luma.")).toBeVisible();
    // Host teams are required and co-hosts are an optional dropdown, on every template.
    await openFold(editor, /^Details/);
    await expect(editor.getByText('Pick at least one host team.')).toBeVisible();
    await expect(editor.locator('[data-officer-picker-btn]')).toContainText('Add officers');
    await editor.locator('#ev-teams').getByLabel('Events').check();
    await expect(editor.getByLabel('Luma link')).toHaveAttribute('aria-invalid', 'true');
    await editor.getByLabel('No Luma for this event').check();
    await expect(editor.getByLabel('Luma link')).toHaveCount(0);
    await editor.getByRole('button', { name: 'Save draft' }).click();
    await expect(editor.locator('#ev-saved')).toContainText('Draft saved');
    const id = new URL(page.url()).searchParams.get('edit')!;
    const saved = await page.request.get(`/api/events/${id}`).then((r) => r.json());
    expect(saved.event.luma).toMatchObject({ plan: 'free', noLuma: true });
    // The open editor joins the event's live typing: with the event gone, that is a 404.
    await page.goto('about:blank');
    await page.request.delete(`/api/events/${id}`);

    const plusSettings = await setPlan(page, 'plus');
    if (plusSettings.effectivePlan !== 'plus') {
      // No key on this server: Plus runs as Free until one is saved, and Settings says so.
      expect(plusSettings.planReason).toBe('no_key');
      await page.goto('/settings#luma');
      await settle(page);
      await expect(page.locator('[data-luma-plan-in-use]')).toContainText('In use: Luma Free');
      await expect(page.locator('[data-luma-plan-in-use]')).toContainText("Luma Plus isn't connected yet");
      await expect(page.locator('[data-luma-no-key]')).toContainText('Luma Plus is chosen but not connected, so events use Luma Free');
      // The notice points to where the key can be added: here, or in Connections.
      const here = 'Add the Plus API key below to switch.';
      const connections = 'An owner can see how to add the Plus API key in Settings > Connections.';
      const noKey = page.locator('[data-luma-no-key]');
      await expect(noKey).toContainText(plusSettings.canSaveKey ? here : connections);
      await expect(noKey).not.toContainText(plusSettings.canSaveKey ? connections : here);
      await page.route('**/api/settings/luma', async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const res = await route.fetch();
        const body = await res.json();
        await route.fulfill({ response: res, json: { settings: { ...body.settings, canSaveKey: !plusSettings.canSaveKey } } });
      });
      await page.reload();
      await settle(page);
      await expect(noKey).toContainText(plusSettings.canSaveKey ? connections : here);
      await expect(noKey).not.toContainText(plusSettings.canSaveKey ? here : connections);
      await page.unroute('**/api/settings/luma');
      await asPlus(page);
    }
    await page.goto('/events?new=1');
    await settle(page);
    const plus = openDialog(page);
    // Plus asks for nothing up front, so it sits with the details.
    await openFold(plus, /^Details/);
    await expect(plus.locator('[data-luma-template="plus"]')).toBeVisible();
    await expect(plus.locator('[data-luma-plus-note]')).toContainText('Publishing creates the Luma event');
    const note = plus.getByText('Draft. Publishing it creates the Luma event.');
    // Phones give the footer to its two buttons; the note in Details says the same.
    await (info.project.name === 'phone' ? expect(note).toBeHidden() : expect(note).toBeVisible());
    await expect(plus.getByLabel('Luma link')).toHaveCount(0);
    await expect(plus.locator('[data-officer-picker-btn]')).toContainText('Add officers');
    await expect(plus.locator('#ev-teams')).toBeVisible();
    await page.unroute('**/api/lookups');

    await setPlan(page, 'none');
    await page.goto('/events?new=1');
    await settle(page);
    await expect(openDialog(page).getByLabel('Event name')).toBeVisible();
    await openFold(openDialog(page), /^Details/);
    await expect(openDialog(page).locator('[data-luma-template]')).toHaveCount(0);
    await expect(openDialog(page).locator('[data-officer-picker-btn]')).toContainText('Add officers');
    expect(errors).toEqual([]);
  } finally {
    await setPlan(page, 'none');
  }
});

/** Shows the event page with a Luma status read (the test server cannot reach Luma). */
async function withStatus(page: Page, id: string, luma: Record<string, unknown>) {
  await page.route(`**/api/events/${id}`, async (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    const res = await route.fetch();
    const body = await res.json();
    body.event.luma = { ...body.event.luma, ...luma };
    await route.fulfill({ response: res, json: body });
  });
}

const now = Date.now();
const freeStatus = { url: 'https://lu.ma/demo-night', registered: 211, capacity: 250, registration: 'open', approvalRequired: false, phase: 'upcoming', checkedAt: now - 4 * 60_000, okAt: now - 4 * 60_000, unavailable: false };

test('status card: counts, capacity, state and last checked; unavailable keeps the last good values', async ({ page }, info) => {
  const errors = watchErrors(page);
  await asManager(page);
  await setPlan(page, 'free');
  const { id } = await hostedEvent(page, `E2E status ${info.project.name} ${Date.now().toString(36)}`, { lumaUrl: 'https://lu.ma/e2e-status' });
  try {
    await withStatus(page, id, freeStatus);
    await page.goto(`/events?id=${id}`);
    await settle(page);
    const card = page.locator('[data-luma-card="free"]');
    await expect(card.locator('[data-luma-count]')).toHaveText('211 registered of 250');
    await expect(card.getByText('Registration open')).toBeVisible();
    await expect(card.getByText('Upcoming')).toBeVisible();
    await expect(card.locator('[data-luma-checked]')).toContainText('Last checked 4 minutes ago');
    await expect(card.getByRole('meter')).toHaveAttribute('aria-valuenow', '84');
    // The registered tile shows the same figure as the card, never "no Luma id".
    const tile = page.locator('section[aria-label="Turnout figures"] .stat-tile').first();
    await expect(tile).toContainText('211');
    await expect(tile).toContainText('on Luma');
    await expect(page.getByText('no Luma id')).toHaveCount(0);
    // Further down, the attendance figures say they are the imported list.
    await expect(page.locator(`section[aria-labelledby="guests-${id}"]`).getByText('Registered (imported)')).toBeVisible();
    await page.unroute(`**/api/events/${id}`);
    await withStatus(page, id, { ...freeStatus, unavailable: true, checkedAt: now - 60_000, okAt: now - 3 * 3_600_000 });
    await page.reload();
    await settle(page);
    await expect(card.locator('[data-luma-unavailable]')).toContainText('Luma status unavailable. Showing the values from 3 hours ago');
    await expect(card.locator('[data-luma-count]')).toHaveText('211 registered of 250');
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    await page.request.delete(`/api/events/${id}`);
    await setPlan(page, 'none');
  }
});
