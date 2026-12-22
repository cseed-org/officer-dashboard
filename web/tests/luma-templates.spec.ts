import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { expect, type Page, test } from '@playwright/test';
import { devLogin, devLoginOwner, fillWhen, openDialog, openFold, overflow, ownerLoginAvailable, settle, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';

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
  const r = await page.request.post('/api/events', {
    data: { name, startsAt: inDays(9), endsAt: inDays(9, 20), location: 'The Nest · Room 250', description: 'Demos from five teams.\n\nBring a laptop.', hostTeamIds: teams, hostOfficerIds: others, noLuma: false, ...extra },
  });
  expect(r.ok(), `create → ${r.status()} ${await r.text()}`).toBe(true);
  return { id: (await r.json()).event.id as string, me: me.user.id as string, others, teams };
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

/** Scrolls the open drawer (not the page) so el's top sits just under the drawer header. */
async function scrollDrawerTo(page: Page, selector: string) {
  await page.locator(selector).first().evaluate((el) => {
    let box: HTMLElement | null = el.parentElement;
    while (box && !/(auto|scroll)/.test(getComputedStyle(box).overflowY)) box = box.parentElement;
    if (!box) return;
    const head = box.closest('dialog')?.querySelector('header, .drawer-head, .dialog-head');
    const gap = head ? head.getBoundingClientRect().bottom - box.getBoundingClientRect().top + 12 : 12;
    box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - Math.max(12, gap);
  });
}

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

// PR captures: SHOTS=luma npx playwright test luma-templates --project=desktop
const out = shotsDir('luma');
test.describe('luma screenshots', () => {
  test.skip(!out, 'set SHOTS=1 or SHOTS=luma for PR captures');
  const plusStatus = {
    ...freeStatus, syncError: null, url: 'https://luma.com/demo-night', lumaEventId: 'evt-demo', registered: 96, capacity: 120, registration: 'open', approvalRequired: true,
    guests: { registered: 96, approved: 96, pending: 5, waitlist: 3, declined: 2, checkedIn: 0 },
  };
  const guests = {
    guests: [
      { id: 'gst-1', email: 'sam@uw.edu', name: 'Sam Lee', status: 'pending_approval', registeredAt: '2026-12-01T18:00:00Z', checkedInAt: null, memberId: 'm-1' },
      { id: 'gst-2', email: 'ari@example.org', name: 'Ari Chen', status: 'waitlist', registeredAt: '2026-12-02T18:00:00Z', checkedInAt: null, memberId: null },
      { id: 'gst-3', email: 'kim@uw.edu', name: 'Kim Park', status: 'approved', registeredAt: '2026-11-28T18:00:00Z', checkedInAt: null, memberId: 'm-2' },
    ],
    counts: plusStatus.guests,
  };
  for (const width of [1440, 390]) for (const theme of ['light', 'dark'] as const) {
    test(`luma ${width} ${theme}`, async ({ page, request }, info) => {
      test.skip(info.project.name !== 'desktop', 'capture each size once');
      await page.setViewportSize({ width, height: 900 });
      await useTheme(page, theme);
      await asManager(page);
      mkdirSync(resolve(out), { recursive: true });
      const shot = (name: string) => resolve(out, `${name}-${width}-${theme}.png`);
      try {
        // Settings → Luma: Plus with no key, and Free by default (no plan chosen).
        if ((await setPlan(page, 'plus')).planReason === 'no_key') {
          await page.goto('/settings#luma');
          await settle(page);
          await page.locator('[data-luma-plan-in-use]').scrollIntoViewIfNeeded();
          await page.waitForTimeout(300);
          await page.screenshot({ path: shot('settings-no-key'), animations: 'disabled' });
        }
        await page.route('**/api/settings/luma', async (route) => {
          if (route.request().method() !== 'GET') return route.continue();
          const res = await route.fetch();
          const body = await res.json();
          await route.fulfill({ response: res, json: { settings: { ...body.settings, plan: 'free', effectivePlan: 'free', planReason: 'default', updatedAt: null, updatedBy: null } } });
        });
        await page.goto('/settings#luma');
        await page.reload(); // the same URL as the shot above: load it again
        await settle(page);
        await page.locator('[data-luma-plan-in-use]').scrollIntoViewIfNeeded();
        await page.waitForTimeout(300);
        await page.screenshot({ path: shot('settings-default'), animations: 'disabled' });
        await page.unroute('**/api/settings/luma');
        for (const plan of ['free', 'plus'] as const) {
          if ((await setPlan(page, plan)).effectivePlan !== plan) await asPlus(page);
          await page.goto('/events?new=1');
          await settle(page);
          const editor = openDialog(page);
          await editor.getByLabel('Event name').fill('Demo night');
          await openFold(editor, /^Details/);
          await editor.locator(`[data-luma-template="${plan}"]`).scrollIntoViewIfNeeded();
          await page.waitForTimeout(300);
          await page.screenshot({ path: shot(`editor-${plan}`), animations: 'disabled' });
          // The lead, host teams and co-hosts, from the top of the lead field: the
          // officers dropdown closed, then open. Plus shows it with officers picked.
          await editor.locator('#ev-teams').getByLabel('Events').check();
          const pick = editor.locator('[data-officer-picker-btn]');
          if (plan === 'plus') {
            await pick.click();
            await page.locator('[data-show-all-officers]').click();
            const options = page.locator('[data-officer-picker-pop] [role="option"]:not([aria-disabled])');
            for (let i = 0; i < Math.min(5, await options.count()); i++) await options.nth(i).click();
            await page.keyboard.press('Escape');
          }
          // Closed shots without a focus ring, so Free and Plus match.
          await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
          await scrollDrawerTo(page, 'dialog[open] .field:has(#ev-host)');
          await page.waitForTimeout(300);
          await page.screenshot({ path: shot(`editor-hosts-${plan}`), animations: 'disabled' });
          await pick.click();
          await page.waitForTimeout(300);
          await page.screenshot({ path: shot(`editor-hosts-${plan}-open`), animations: 'disabled' });
          await page.keyboard.press('Escape');
          if (plan === 'free') {
            // No Luma: the same host fields.
            await editor.getByLabel('No Luma for this event').check();
            await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
            await scrollDrawerTo(page, 'dialog[open] .field:has(#ev-host)');
            await page.waitForTimeout(300);
            await page.screenshot({ path: shot('editor-hosts-noluma'), animations: 'disabled' });
          }
        }
        await page.unroute('**/api/lookups');
        await setPlan(page, 'free');
        const { id } = await hostedEvent(page, 'Demo night', { lumaUrl: `https://lu.ma/demo-${width}-${theme}`, status: 'published' });
        try {
          for (const plan of ['free', 'plus'] as const) {
            await setPlan(page, plan);
            await page.unroute(`**/api/events/${id}`);
            await withStatus(page, id, plan === 'free' ? freeStatus : { ...plusStatus, plan: 'plus' });
            if (plan === 'plus') await page.route(`**/api/events/${id}/luma/guests`, (r) => r.fulfill({ json: guests }));
            await page.goto(`/events?id=${id}`);
            await settle(page);
            await page.locator('[data-host-faces]').click();
            await expect(page.locator('[data-host-faces]')).toHaveAttribute('aria-expanded', 'true');
            await page.waitForTimeout(400);
            await page.screenshot({ path: shot(`event-${plan}`), animations: 'disabled' });
            if (plan === 'plus') {
              await page.locator('[data-luma-guests]').scrollIntoViewIfNeeded();
              await page.waitForTimeout(200);
              await page.screenshot({ path: shot('event-plus-guests'), animations: 'disabled' });
            } else {
              // The description, last on the page.
              await page.locator('[data-event-description]').scrollIntoViewIfNeeded();
              await page.waitForTimeout(200);
              await page.screenshot({ path: shot('event-description'), animations: 'disabled' });
            }
          }
          // Luma status unavailable: the last good figures, when they were read, the last try.
          await setPlan(page, 'free');
          await page.unroute(`**/api/events/${id}`);
          await withStatus(page, id, { ...freeStatus, syncError: null, unavailable: true, checkedAt: now - 60_000, okAt: now - 3 * 3_600_000 });
          await page.goto(`/events?id=${id}`);
          await settle(page);
          await scrollDrawerTo(page, '[data-luma-card]');
          await page.waitForTimeout(200);
          await page.screenshot({ path: shot('event-unavailable'), animations: 'disabled' });
        } finally {
          await page.request.delete(`/api/events/${id}`);
        }
        // An event a Luma ingest made with no host team: the list row and the event panel.
        if ((width === 1440 && theme === 'light') || (width === 390 && theme === 'dark')) {
          const stamp = Date.now().toString(36);
          const issued = await page.request.post('/api/admin/tokens', { data: { name: `shots ingest ${stamp}`, scopes: ['ingest:luma'] } }).then((r) => r.json());
          const lumaId = `evt-shot-${stamp}`;
          const made = await request.post('/api/ingest/luma', { headers: { authorization: `Bearer ${issued.plaintext}` }, data: { event: { lumaId, name: 'Spring Gala', startsAt: inDays(12), location: 'Husky Union Building' }, guests: [] } });
          expect(made.ok(), `ingest → ${made.status()}`).toBe(true);
          const found = await page.request.get('/api/events?q=Spring%20Gala').then((r) => r.json());
          const gala = found.items.find((e: { lumaId: string | null }) => e.lumaId === lumaId).id as string;
          try {
            await page.goto('/events?q=Spring%20Gala');
            await settle(page);
            await expect(page.locator('[data-needs-team]').first()).toBeVisible();
            await page.screenshot({ path: shot('events-needs-team-list'), animations: 'disabled' });
            await page.goto(`/events?id=${gala}`);
            await settle(page);
            await page.locator('dialog[open] [data-needs-team]').scrollIntoViewIfNeeded();
            await page.waitForTimeout(300);
            await page.screenshot({ path: shot('events-needs-team-detail'), animations: 'disabled' });
          } finally {
            await page.request.delete(`/api/events/${gala}`);
            await page.request.delete(`/api/admin/tokens/${issued.token.id}`);
          }
        }
      } finally {
        await setPlan(page, 'none');
      }
    });
  }
});
