import { expect, type Browser, type Page, test } from '@playwright/test';
import { devLoginSkipTour, makeEvent, officer, openDialog, openFold, settle, THEMES, useTheme } from './helpers';
import { shotsDir } from './shots';

// An event's notes (officers only) and its Luma description (public), on the page and in the editor.
// Luma itself is never reached: the plan is put into the answers.

const NOTES = '## Before the day\n\n- Speaker fee: 200 dollars, paid by the club\n- Pick up the badges at noon\n\nAsk Facilities for a second table.';
const PUBLIC = 'Three founders on their **first year**.\n\nBring a laptop. Snacks at six.';
const SHOTS = shotsDir('event-texts');
type State = { plan: 'none' | 'free' | 'plus'; noLuma?: boolean; lumaEventId?: string };

/** Shows the pages as they are on this plan. */
async function onPlan(page: Page, id: string, { plan, noLuma = false, lumaEventId }: State) {
  await page.route('**/api/lookups', async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), lumaPlan: plan } });
  });
  await page.route(`**/api/events/${id}`, async (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    const res = await route.fetch();
    if (!res.ok()) return route.fulfill({ response: res });
    const body = await res.json();
    body.event.luma = { ...body.event.luma, plan, noLuma, ...(lumaEventId ? { lumaEventId } : {}) };
    await route.fulfill({ response: res, json: body });
  });
}

const notesIn = (page: Page) => openDialog(page).getByRole('textbox', { name: /^Notes/ });
const lumaIn = (page: Page) => openDialog(page).getByRole('textbox', { name: /^Luma description/ });
const stored = async (page: Page, id: string) => (await (await page.request.get(`/api/events/${id}`)).json()).event as { description: string | null; lumaDescription: string | null };
const save = (page: Page) => openDialog(page).getByRole('button', { name: 'Save changes' }).click();

for (const state of [{ plan: 'plus' }, { plan: 'plus', noLuma: true }, { plan: 'free' }, { plan: 'none' }] as State[]) {
  const shows = state.plan === 'plus' && !state.noLuma;
  test(`the Luma description is ${shows ? 'shown' : 'hidden and kept'} on ${state.plan}${state.noLuma ? ' with No Luma' : ''}`, async ({ page }) => {
    await devLoginSkipTour(page, 'coordinator');
    const ev = await makeEvent(page, { description: NOTES, lumaDescription: PUBLIC });
    try {
      await onPlan(page, ev.id, state);
      await page.goto(`/events?id=${ev.id}`);
      await settle(page);
      await expect(page.locator('[data-event-notes]')).toContainText('Speaker fee');
      const luma = page.locator('[data-event-luma-text]');
      await expect(luma).toHaveCount(shows ? 1 : 0);
      if (shows) {
        await expect(luma).toContainText('Bring a laptop');
        await expect(luma).toContainText('Anyone can read this');
      } else await expect(page.getByText('Bring a laptop')).toHaveCount(0);

      await page.goto(`/events?edit=${ev.id}`);
      await expect(notesIn(page)).toHaveAttribute('contenteditable', 'true');
      await expect(lumaIn(page)).toHaveCount(shows ? 1 : 0);
      if (shows) await expect(openDialog(page).getByText('Anyone can read this')).toBeVisible();
      await notesIn(page).fill('Shorter notes');
      const sent = page.waitForRequest((r) => r.method() === 'PATCH' && r.url().endsWith(ev.id));
      await save(page);
      // The heading at its start stays one. Only the text that changed is sent, with the one it was made from.
      const body = (await sent).postDataJSON();
      expect(body).toMatchObject({ description: '## Shorter notes', descriptionWas: NOTES });
      expect(body).not.toHaveProperty('lumaDescription');
      await expect.poll(() => stored(page, ev.id)).toMatchObject({ description: '## Shorter notes', lumaDescription: PUBLIC });
    } finally {
      await page.request.delete(`/api/events/${ev.id}`);
    }
  });
}

test('the handoff kit has no notes to copy', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  const ev = await makeEvent(page, { description: NOTES });
  try {
    await onPlan(page, ev.id, { plan: 'free' });
    await page.goto(`/events?kit=${ev.id}`);
    const kit = page.locator('[data-handoff-kit]');
    await expect(kit).toContainText('Publish manually in Luma');
    await expect(kit).not.toContainText('Speaker fee');
    await expect(kit).not.toContainText('Description');
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

async function pair(browser: Browser) {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page, { description: 'Notes to start', lumaDescription: 'Public to start' });
  for (const { page } of [a, b]) await onPlan(page, ev.id, { plan: 'plus' });
  const close = async () => {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  };
  return { a: a.page, b: b.page, id: ev.id, close };
}

test('two officers type in both texts: each draft shows in its own place, and both saves are kept', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Once.');
  const { a, b, id, close } = await pair(browser);
  try {
    await b.goto(`/events?id=${id}`);
    await a.goto(`/events?edit=${id}`);
    for (const [field, place, text] of [[notesIn(a), '[data-event-notes]', ' badges'], [lumaIn(a), '[data-event-luma-text]', ' snacks']] as const) {
      await expect(field).toHaveAttribute('contenteditable', 'true');
      await field.click();
      await a.keyboard.press('ControlOrMeta+End');
      await a.keyboard.type(text);
      await expect(b.locator(place)).toContainText(text.trim());
    }
    await expect(b.locator('[data-event-notes]')).not.toContainText('snacks');
    await expect(b.locator('[data-event-luma-text]')).not.toContainText('badges');

    // Now one officer in each text, at the same time.
    await b.goto(`/events?edit=${id}`);
    await expect(lumaIn(b)).toHaveAttribute('contenteditable', 'true');
    await lumaIn(a).fill('Public to start');
    await notesIn(a).fill('Notes from A');
    await lumaIn(b).fill('Public from B');
    await save(a);
    await expect.poll(async () => (await stored(a, id)).description).toBe('Notes from A');
    // B never touched the notes, so there is nothing to ask, and saving doesn't put the old ones back.
    await expect(notesIn(b)).toContainText('Notes from A');
    await save(b);
    await expect.poll(() => stored(a, id)).toMatchObject({ description: 'Notes from A', lumaDescription: 'Public from B' });
  } finally {
    await close();
  }
});

for (const keep of ['Keep yours', 'Take theirs']) {
  test(`notes changed by something that isn’t in the form: the save is refused, then the form asks (${keep})`, async ({ browser }, info) => {
    test.skip(info.project.name !== 'desktop', 'Once.');
    const { a, id, close } = await pair(browser);
    try {
      await a.goto(`/events?edit=${id}`);
      await expect(notesIn(a)).toHaveAttribute('contenteditable', 'true');
      await notesIn(a).fill('My own notes');
      // An agent or the dashboard itself adds to the notes; no live message tells the form.
      const added = 'Notes to start\n\n## Updates\n\nFrom the meeting';
      expect((await a.request.patch(`/api/events/${id}`, { data: { description: added } })).ok()).toBe(true);
      await save(a);
      const form = openDialog(a);
      await expect(form.getByText('This text changed while you were editing')).toBeVisible();
      await expect(form.getByText('saved a newer version while you were editing')).toBeVisible();
      expect((await stored(a, id)).description).toBe(added);
      await expect(notesIn(a)).toContainText('My own notes');
      // The next save asks before it sends anything.
      await save(a);
      await form.getByRole('button', { name: keep }).click();
      if (keep === 'Take theirs') {
        await expect(notesIn(a)).toContainText('From the meeting');
        expect((await stored(a, id)).description).toBe(added);
        await a.keyboard.press('ControlOrMeta+End');
        await a.keyboard.type(' and mine');
        await save(a);
      }
      await expect.poll(async () => (await stored(a, id)).description).toBe(keep === 'Take theirs' ? `${added} and mine` : 'My own notes');
    } finally {
      await close();
    }
  });
}

test('beside Save the form says when the Luma description is empty', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  const ev = await makeEvent(page, { description: NOTES });
  const said = openDialog(page).locator('#ev-saved');
  try {
    await onPlan(page, ev.id, { plan: 'plus' });
    await page.goto(`/events?edit=${ev.id}`);
    await expect(lumaIn(page)).toHaveAttribute('contenteditable', 'true');
    await expect(said).toContainText('The Luma description is empty.');
    await lumaIn(page).fill('Doors at six');
    await expect(said).not.toContainText('The Luma description is empty.');
    // On Luma with a text nobody wrote here: Luma can have one of its own.
    await onPlan(page, ev.id, { plan: 'plus', lumaEventId: 'evt-own' });
    await page.goto('about:blank');
    await page.goto(`/events?edit=${ev.id}`);
    await expect(said).toContainText('Luma keeps its own description until you write one here.');
    await expect(said).not.toContainText('is empty');
    await page.goto(`/events?id=${ev.id}`);
    await expect(page.locator('[data-event-luma-text]')).toContainText('Luma keeps its own description until you write one here.');
    await onPlan(page, ev.id, { plan: 'none' });
    await page.goto('about:blank');
    await page.goto(`/events?edit=${ev.id}`);
    await expect(notesIn(page)).toHaveAttribute('contenteditable', 'true');
    await expect(said).not.toContainText('The Luma description');
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('a refused Luma description comes back into view when No Luma was chosen meanwhile', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Once.');
  const { a, b, id, close } = await pair(browser);
  try {
    await a.goto(`/events?edit=${id}`);
    await expect(lumaIn(a)).toHaveAttribute('contenteditable', 'true');
    await lumaIn(a).fill('Mine');
    await openFold(openDialog(a), /^Details/);
    await openDialog(a).getByLabel('No Luma').check();
    await expect(lumaIn(a)).toHaveCount(0);
    expect((await b.request.patch(`/api/events/${id}`, { data: { lumaDescription: 'From elsewhere' } })).ok()).toBe(true);
    await save(a);
    await expect(lumaIn(a)).toContainText('Mine');
    await expect(openDialog(a).getByText('This text changed while you were editing')).toBeVisible();
    await expect(openDialog(a).getByText('saved a newer version while you were editing')).toBeVisible();
    await save(a);
    await openDialog(a).getByRole('button', { name: 'Keep yours' }).click();
    await expect.poll(async () => (await stored(a, id)).lumaDescription).toBe('Mine');
    await expect(lumaIn(a)).toHaveCount(0);
  } finally {
    await close();
  }
});

for (const theme of THEMES) {
  test(`side by side on a wide screen, below each other on a phone (${theme})`, async ({ page }, info) => {
    await devLoginSkipTour(page, 'coordinator');
    const ev = await makeEvent(page, { name: 'Founder stories', description: NOTES, lumaDescription: PUBLIC });
    const width = page.viewportSize()!.width;
    const shot = async (name: string) => {
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}-${width}-${theme}.png` });
    };
    /** The second box is at the side of the first one or below it, and neither runs off the page. */
    const placed = async (first: ReturnType<Page['locator']>, second: ReturnType<Page['locator']>) => {
      await second.scrollIntoViewIfNeeded();
      const [n, l] = [(await first.boundingBox())!, (await second.boundingBox())!];
      if (info.project.name === 'desktop') expect(l.x).toBeGreaterThanOrEqual(n.x + n.width);
      if (info.project.name === 'phone') expect(l.y).toBeGreaterThanOrEqual(n.y + n.height);
      expect(l.x + l.width).toBeLessThanOrEqual(width);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    };
    try {
      await onPlan(page, ev.id, { plan: 'plus' });
      await useTheme(page, theme);
      await page.goto(`/events?id=${ev.id}`);
      await settle(page);
      await placed(page.locator('[data-event-notes]'), page.locator('[data-event-luma-text]'));
      await shot('page');
      await page.goto(`/events?edit=${ev.id}`);
      await expect(lumaIn(page)).toHaveAttribute('contenteditable', 'true');
      await placed(notesIn(page), lumaIn(page));
      await shot('editor');
    } finally {
      await page.request.delete(`/api/events/${ev.id}`);
    }
  });
}
