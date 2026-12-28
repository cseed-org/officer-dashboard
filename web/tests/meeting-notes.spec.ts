import { expect, test, type Page } from '@playwright/test';
import type { MeetingNote } from '../src/lib/contracts';
import { merge, type Draft, type DraftItem } from '../src/ui/views/meetings/draft';
import { answer, devLogin, makeEvent, moreMenu, officer, openDialog, overflow, ownerLoginAvailable, question, settle, THEMES, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';

/** Meeting notes (docs/meeting-notes.md): who sees a draft, what Share adds to an event, and taking it back. */
const SHOTS = shotsDir('meeting-notes');
const tag = () => Date.now().toString(36);
const shot = async (page: Page, name: string, info: { project: { name: string } }) => {
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}-${info.project.name}.png`, animations: 'disabled' });
};
test.beforeEach(({}, info) => test.skip(info.project.name === 'tablet', 'Phone and desktop.'));

const at = '2026-12-20T18:00:00-08:00';
async function draft(page: Page, data: Record<string, unknown> = {}) {
  const r = await page.request.post('/api/meeting-notes', { data: { title: `Weekly ${tag()}`, startsAt: at, kind: 'written', attendeeIds: [], items: [], ...data } });
  expect(r.ok(), `POST /api/meeting-notes → ${r.status()} ${await r.text()}`).toBe(true);
  return (await r.json()).meeting as MeetingNote;
}
const eventNotes = async (page: Page, id: string) => ((await (await page.request.get(`/api/events/${id}`)).json()).event.description ?? '') as string;
const step = (page: Page) => page.getByRole('dialog', { name: /these notes/ });

const formerLabel = 'Notes of former officers';
for (const role of ['officer', 'coordinator'] as const)
  test(`a non-owner (${role}) never requests the former officers list`, async ({ page }) => {
    await devLogin(page, role);
    const requests: string[] = [];
    page.on('request', (r) => { if (r.url().includes('/meeting-notes/former')) requests.push(r.url()); });
    await page.goto('/meeting-notes');
    await settle(page);
    await expect(page.getByText(formerLabel)).toHaveCount(0);
    expect(requests).toEqual([]);
  });

for (const theme of THEMES)
  test(`owners delete from the date, writer and status alone in ${theme}`, async ({ page }, info) => {
    test.skip(!ownerLoginAvailable, 'Needs owner sign-in.');
    await useTheme(page, theme);
    await devLogin(page, 'owner');
    const items = [
      { id: 'former-private', recorder: 'Former writer', date: '2026-12-20', status: 'private' },
      { id: 'former-shared', recorder: 'Second writer', date: '2026-12-19', status: 'shared' },
    ];
    const requests: string[] = [];
    await page.route('**/api/meeting-notes/former', (route) => route.fulfill({ json: { items } }));
    await page.route('**/api/meeting-notes/former/*', (route) => {
      const id = route.request().url().split('/').pop();
      requests.push(`${route.request().method()} ${id}`);
      if (requests.length === 1) return route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Please try again.' } } });
      const events = id === 'former-shared' ? [{ id: 'event-test', name: 'Club social' }] : [];
      return route.fulfill({ json: { missing: true, events } });
    });
    await page.goto('/meeting-notes');
    const summary = page.getByText(formerLabel);
    await summary.click();
    const list = page.locator('details').filter({ has: summary });
    await expect(list).toContainText('Former writer · Dec 20, 2026 · Private');
    expect(await overflow(page)).toEqual([]);
    await shot(page, `former-${theme}`, info);
    const remove = list.getByRole('button', { name: 'Delete notes' }).first();
    await remove.click();
    await expect(page.getByRole('alertdialog', { name: 'Delete these notes?' })).toBeVisible();
    const said = await answer(page, false);
    for (const part of ['Former writer · Dec 20, 2026 · Private', 'gone for everyone', 'added to events will be taken out', 'audit log with your name and the time']) expect(said).toContain(part);
    expect(requests).toEqual([]);
    await remove.click();
    const confirm = question(page).getByRole('button', { name: 'Delete notes', exact: true });
    await expect(confirm).toBeInViewport();
    await confirm.click();
    await expect(question(page)).toContainText('Please try again.');
    await expect(list).toContainText('Former writer');
    await answer(page);
    await expect(page.getByText(/Someone changed the notes of an event/)).toBeVisible();
    await expect(list).not.toContainText('Former writer');
    await remove.click();
    expect(await answer(page)).toContain('Second writer · Dec 19, 2026 · Shared');
    await expect(page.getByRole('link', { name: 'Club social', exact: true })).toBeVisible();
    await expect(summary).toHaveCount(0);
    expect(requests).toEqual(['DELETE former-private', 'DELETE former-private', 'DELETE former-shared']);
    expect(await overflow(page)).toEqual([]);
    items.length = 0;
    const empty = page.waitForResponse('**/api/meeting-notes/former');
    await page.reload();
    await empty;
    await settle(page);
    await expect(summary).toHaveCount(0);
  });

test('an officer writes notes, sees what each event gets, shares them, and takes them back', async ({ browser }) => {
  const a = await officer(browser, 'officer');
  const b = await officer(browser, 'coordinator');
  try {
    const errors = watchErrors(a.page);
    const event = await makeEvent(b.page, { name: `Hackathon ${tag()}`, description: 'Bring a charger.' });
    const title = `Weekly officer meeting ${tag()}`;
    await a.page.goto('/meeting-notes');
    await settle(a.page);
    await a.page.getByRole('button', { name: 'Write notes' }).first().click();
    const form = a.page.locator('dialog#meeting-new');
    await form.getByRole('button', { name: 'Save draft' }).click();
    await expect(form.getByText('Enter a title.')).toBeVisible();
    await form.getByLabel('Title').fill(title);
    await form.getByRole('button', { name: 'Add decision' }).click();
    await form.getByRole('textbox', { name: 'Decision' }).fill('Moved to Friday 6 pm');
    await form.getByLabel('Add an event to this decision').selectOption(event.id);
    await form.getByRole('button', { name: 'Add task' }).click();
    await form.getByRole('textbox', { name: 'Task' }).fill('Book a room');
    await form.getByLabel('Who does it').fill('Sam');
    await form.getByRole('button', { name: 'Save draft' }).click();

    const notes = a.page.locator('dialog#meeting-note');
    await expect(notes.getByText('Only you can see this.')).toBeVisible();
    const id = new URL(a.page.url()).searchParams.get('id')!;
    expect((await b.page.request.get(`/api/meeting-notes/${id}`)).status()).toBe(404);
    await b.page.goto('/meeting-notes');
    await settle(b.page);
    await expect(b.page.getByText(title)).toHaveCount(0);

    await notes.getByRole('button', { name: 'Share', exact: true }).click();
    const part = step(a.page).locator(`[data-meeting-part="${event.id}"]`);
    await expect(part).toContainText('Moved to Friday 6 pm');
    await expect(part).not.toContainText('Book a room');
    expect(await eventNotes(a.page, event.id)).toBe('Bring a charger.');
    await step(a.page).getByRole('button', { name: 'Share', exact: true }).click();
    await expect(notes.getByText('Notes shared.')).toBeVisible();
    const landed = await eventNotes(a.page, event.id);
    expect(landed).toMatch(/^## Updates\n\n### \w{3} \d/);
    expect(landed).toContain('Moved to Friday 6 pm');
    expect(landed.endsWith('Bring a charger.')).toBe(true);

    // Every officer sees them now, and the event in the other list.
    await b.page.goto('/meeting-notes?tab=events');
    await expect(b.page.locator(`[data-event-updates="${event.id}"]`)).toContainText('Moved to Friday 6 pm');
    await b.page.goto(`/meeting-notes/${id}`);
    await expect(b.page.getByRole('heading', { name: title })).toBeVisible();
    await expect(b.page.getByRole('button', { name: 'Make private' })).toHaveCount(0);

    await notes.getByRole('button', { name: 'Make private' }).click();
    await expect(step(a.page)).toContainText(event.name);
    await expect(step(a.page)).toContainText('Only you will be able to read them.');
    await step(a.page).getByRole('button', { name: 'Make private' }).click();
    await expect(notes.getByText('Notes are private now.')).toBeVisible();
    expect(await eventNotes(a.page, event.id)).toBe('Bring a charger.');
    expect((await b.page.request.get(`/api/meeting-notes/${id}`)).status()).toBe(404);

    await (await moreMenu(a.page, 'Delete notes')).click();
    await step(a.page).getByRole('button', { name: 'Delete notes' }).click();
    await expect(notes).toBeHidden();
    await expect(a.page.getByText('Notes deleted.')).toBeVisible();
    await expect(a.page.locator(`[data-meeting-row="${id}"]`)).toHaveCount(0);
    expect(errors).toEqual([]);
  } finally {
    await a.ctx.close();
    await b.ctx.close();
  }
});

/** Dobby's address, and a stand-in for its recorder page. */
async function withDobby(page: Page) {
  await page.route((url) => url.pathname === '/api/me', async (route) => {
    const real = await (await route.fetch()).json();
    await route.fulfill({ json: { ...real, dobbyUrl: 'https://dobby.example.org' } });
  });
  await page.context().route('https://dobby.example.org/**', (route) => route.fulfill({ contentType: 'text/html', body: `<title>Recorder</title><p>opener: <script>document.write(String(window.opener))</script></p>` }));
}
const recordButton = (page: Page) => page.getByRole('button', { name: 'Record', exact: true });
const recorderLink = (page: Page) => page.locator('dialog#meeting-note').getByRole('link', { name: 'Open Dobby’s recorder' });

test('Record makes one in-person draft and opens Dobby’s recorder for it', async ({ browser }, info) => {
  const { page, ctx } = await officer(browser, 'officer');
  try {
    // Without Dobby's address there is no button, and no link in a draft.
    const plain = await draft(page, { kind: 'in_person' });
    await page.goto(`/meeting-notes?id=${plain.id}`);
    await expect(page.locator('dialog#meeting-note').getByRole('heading', { name: plain.title })).toBeVisible();
    await expect(recorderLink(page)).toHaveCount(0);
    await expect(recordButton(page)).toHaveCount(0);

    await withDobby(page);
    await page.reload();
    await expect(recorderLink(page)).toHaveAttribute('href', `https://dobby.example.org/recorder?meeting=${plain.id}`);
    const written = await draft(page);
    await page.goto(`/meeting-notes?id=${written.id}`);
    await expect(page.locator('dialog#meeting-note').getByRole('heading', { name: written.title })).toBeVisible();
    await expect(recorderLink(page)).toHaveCount(0);

    const errors = watchErrors(page);
    await page.goto('/meeting-notes');
    await settle(page);
    await expect(recordButton(page)).toBeVisible();
    expect(await overflow(page)).toEqual([]);
    await shot(page, 'record', info);
    let made = 0;
    page.on('request', (r) => { if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/meeting-notes') made++; });
    const opened = page.waitForEvent('popup');
    await recordButton(page).click();
    const recorder = await opened;
    await recorder.waitForURL('https://dobby.example.org/recorder?meeting=*');
    const id = new URL(recorder.url()).searchParams.get('meeting')!;
    await expect(recorder.getByText('opener: null')).toBeVisible();
    const notes = page.locator('dialog#meeting-note');
    await expect(notes.getByText('Dobby’s recorder is open in a new tab.')).toBeVisible();
    await expect(notes.getByText('In person')).toBeVisible();
    await expect(recorderLink(page)).toHaveAttribute('href', recorder.url());
    expect(new URL(page.url()).searchParams.get('id')).toBe(id);
    expect(made).toBe(1);
    const saved = (await (await page.request.get(`/api/meeting-notes/${id}`)).json()).meeting as MeetingNote;
    expect(saved).toMatchObject({ kind: 'in_person', status: 'draft', mine: true, recording: null });
    expect(saved.title).toMatch(/^Meeting on \w{3} \d{1,2}, \d{4}$/);
    expect(await overflow(page)).toEqual([]);
    await shot(page, 'record-draft', info);
    expect(errors).toEqual([]);
  } finally {
    await ctx.close();
  }
});

test('Record without a new tab leaves the link, and a failed request opens nothing', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Once.');
  const { page, ctx } = await officer(browser, 'officer');
  try {
    await withDobby(page);
    await page.goto('/meeting-notes');
    await settle(page);
    let refused = 0;
    await page.route((url) => url.pathname === '/api/meeting-notes', (route) => {
      if (route.request().method() !== 'POST' || refused++) return route.fallback();
      return route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Please try again.' } } });
    });
    const opened = page.waitForEvent('popup');
    await recordButton(page).click();
    const tab = await opened;
    await expect(page.getByText('The recording wasn’t started. Please try again.')).toBeVisible();
    await expect.poll(() => tab.isClosed()).toBe(true);

    await page.evaluate(() => { window.open = () => null; });
    await recordButton(page).click();
    await expect(page.locator('dialog#meeting-note').getByText('Draft saved. Open Dobby’s recorder to start.')).toBeVisible();
    await expect(recorderLink(page)).toBeVisible();
    await expect(page.getByText('The recording wasn’t started.')).toHaveCount(0);
  } finally {
    await ctx.close();
  }
});

test('a draft that waits for its recording stays open through a lost connection, and a slow Record closes no form', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Once.');
  const { page, ctx } = await officer(browser, 'officer');
  try {
    await withDobby(page);
    const m = await draft(page, { kind: 'in_person' });
    await page.clock.install();
    await page.goto(`/meeting-notes?id=${m.id}`);
    const title = page.locator('dialog#meeting-note').getByRole('heading', { name: m.title });
    await expect(recorderLink(page)).toBeVisible();
    let mode: 'lost' | 'gone' = 'lost';
    let asked = 0;
    await page.route((url) => url.pathname === `/api/meeting-notes/${m.id}`, (route) => {
      asked++;
      return mode === 'lost' ? route.abort() : route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Not found.' } } });
    });
    await page.clock.runFor(21_000);
    await expect.poll(() => asked).toBeGreaterThan(0);
    await page.clock.runFor(1_000);
    await expect(title).toBeVisible();
    // Not even for a moment, while the next one asks again.
    await title.evaluate((el) => el.setAttribute('data-kept', ''));
    const before = asked;
    await page.clock.runFor(21_000);
    await expect.poll(() => asked).toBeGreaterThan(before);
    await expect(page.locator('dialog#meeting-note [data-kept]')).toBeVisible();
    // It goes on asking, and a refusal closes the notes.
    mode = 'gone';
    await page.clock.runFor(21_000);
    await expect(title).toHaveCount(0);

    await page.goto('/meeting-notes');
    await settle(page);
    let answerNow = () => {};
    const held = new Promise<void>((resolve) => { answerNow = resolve; });
    await page.route((url) => url.pathname === '/api/meeting-notes', async (route) => {
      if (route.request().method() === 'POST') await held;
      await route.fallback();
    });
    const created = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/meeting-notes');
    await recordButton(page).click();
    await page.getByRole('button', { name: 'Write notes' }).first().click();
    const field = page.locator('dialog#meeting-new').getByLabel('Title');
    await field.fill('Typed meanwhile');
    answerNow();
    await created;
    await expect(recordButton(page)).toBeEnabled();
    await expect(field).toHaveValue('Typed meanwhile');
  } finally {
    await ctx.close();
  }
});

test('sharing while somebody writes in the event’s notes loses neither text', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Once.');
  const a = await officer(browser, 'officer');
  const b = await officer(browser, 'coordinator');
  try {
    const event = await makeEvent(b.page, { name: `Hackathon ${tag()}`, description: 'Bring a charger.' });
    const m = await draft(a.page, { items: [{ kind: 'decision', certainty: 'decided', text: 'Moved to Friday 6 pm', eventIds: [event.id] }] });
    await b.page.goto(`/events?edit=${event.id}`);
    const form = openDialog(b.page);
    const field = form.getByRole('textbox', { name: /^Notes/ });
    await expect(field).toHaveAttribute('contenteditable', 'true');
    await field.fill('Bring two chargers.');

    const seen = await (await a.page.request.get(`/api/meeting-notes/${m.id}/parts`)).json();
    const shared = await a.page.request.post(`/api/meeting-notes/${m.id}/share`, { data: { version: seen.version, preview: seen.preview } });
    expect(shared.ok(), await shared.text()).toBe(true);
    const landed = await eventNotes(a.page, event.id);

    // The form keeps what was typed and asks before it saves over the new part.
    await expect(form.getByText('saved a newer version while you were editing')).toBeVisible();
    await expect(field).toContainText('Bring two chargers.');
    await form.getByRole('button', { name: 'Save changes' }).click();
    await form.getByRole('button', { name: 'Take theirs' }).click();
    await expect(field).toContainText('Moved to Friday 6 pm');
    expect(await eventNotes(a.page, event.id)).toBe(landed);
  } finally {
    await a.ctx.close();
    await b.ctx.close();
  }
});

for (const typed of [true, false])
  test(`an event form that is open while notes turn private doesn’t put their part back (${typed ? 'with changes' : 'untouched'})`, async ({ browser }, info) => {
    test.skip(info.project.name !== 'desktop', 'Once.');
    const a = await officer(browser, 'officer');
    const b = await officer(browser, 'coordinator');
    try {
      const event = await makeEvent(b.page, { name: `Hackathon ${tag()}`, description: 'Bring a charger.' });
      const m = await draft(a.page, { items: [{ kind: 'decision', certainty: 'decided', text: 'Moved to Friday 6 pm', eventIds: [event.id] }] });
      const move = async (what: 'share' | 'private') => {
        const seen = await (await a.page.request.get(`/api/meeting-notes/${m.id}/parts`)).json();
        const r = await a.page.request.post(`/api/meeting-notes/${m.id}/${what}`, { data: { version: seen.version, preview: seen.preview } });
        expect(r.ok(), await r.text()).toBe(true);
      };
      await move('share');
      await b.page.goto(`/events?edit=${event.id}`);
      const form = openDialog(b.page);
      const field = form.getByRole('textbox', { name: /^Notes/ });
      await expect(field).toHaveAttribute('contenteditable', 'true');
      await expect(field).toContainText('Moved to Friday 6 pm');
      if (typed) {
        await field.click();
        await b.page.keyboard.press('ControlOrMeta+End');
        await b.page.keyboard.type(' And a cable.');
        await expect(field).toContainText('Bring a charger. And a cable.');
      }

      await move('private');
      expect(await eventNotes(a.page, event.id)).toBe('Bring a charger.');
      const save = form.getByRole('button', { name: 'Save changes' });
      if (typed) {
        await expect(form.getByText('saved a newer version while you were editing')).toBeVisible();
        await save.click();
        await expect(form.getByRole('button', { name: 'Keep yours' })).toBeVisible();
        expect(await eventNotes(a.page, event.id)).toBe('Bring a charger.');
        await form.getByRole('button', { name: 'Take theirs' }).click();
      }
      await expect(field).not.toContainText('Moved to Friday 6 pm');
      await expect(field).toContainText('Bring a charger.');
      const name = `Renamed ${tag()}`;
      await form.getByLabel('Event name').fill(name);
      await save.click();
      await expect.poll(async () => (await (await a.page.request.get(`/api/events/${event.id}`)).json()).event.name).toBe(name);
      expect(await eventNotes(a.page, event.id)).toBe('Bring a charger.');
    } finally {
      await a.ctx.close();
      await b.ctx.close();
    }
  });

test('notes saved by someone else while a form is open are put together, and nothing typed is lost', async ({ page }) => {
  await devLogin(page, 'officer');
  const m = await draft(page, { items: [{ kind: 'update', certainty: 'decided', text: 'As it was' }] });
  await page.goto(`/meeting-notes?id=${m.id}`);
  await openDialog(page).getByRole('button', { name: 'Edit', exact: true }).click();
  await openDialog(page).getByLabel('Title').fill('My title');
  const { title, startsAt, kind, version, items } = m;
  const theirs = await page.request.put(`/api/meeting-notes/${m.id}`, {
    data: { title, startsAt, kind, version, attendeeIds: [], summary: 'Their summary', items: [{ id: items[0]!.id, kind: 'update', certainty: 'decided', text: 'As it was' }, { kind: 'task', certainty: 'decided', text: 'From someone else' }] },
  });
  expect(theirs.ok()).toBe(true);
  await openDialog(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(openDialog(page).getByText('These notes changed while you were writing.')).toBeVisible();
  await expect(openDialog(page).getByLabel('Title')).toHaveValue('My title');
  await expect(openDialog(page).getByRole('textbox', { name: 'Task' })).toHaveValue('From someone else');
  await openDialog(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(openDialog(page).getByText('Saved.')).toBeVisible();
  const now = (await (await page.request.get(`/api/meeting-notes/${m.id}`)).json()).meeting as MeetingNote;
  expect([now.title, now.summary, now.items.length]).toEqual(['My title', 'Their summary', 2]);
});

test('before notes turn private or go, the question names who still reads them and the events to check by hand', async ({ browser }) => {
  const a = await officer(browser, 'officer');
  const b = await officer(browser, 'coordinator');
  try {
    const { user } = (await (await b.page.request.get('/api/me')).json()) as { user: { id: string; name: string } };
    const event = await makeEvent(b.page, { name: `Hackathon ${tag()}`, description: 'Bring a charger.' });
    const m = await draft(a.page, { items: [{ kind: 'decision', certainty: 'decided', text: 'Moved to Friday 6 pm', eventIds: [event.id] }] });
    const seen = await (await a.page.request.get(`/api/meeting-notes/${m.id}/parts`)).json();
    expect((await a.page.request.post(`/api/meeting-notes/${m.id}/share`, { data: { version: seen.version, preview: seen.preview } })).ok()).toBe(true);

    await a.page.goto(`/meeting-notes?id=${m.id}`);
    const notes = a.page.locator('dialog#meeting-note');
    await notes.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(notes.getByText('Events keep the text they already got')).toBeVisible();
    await notes.getByRole('button', { name: 'Cancel', exact: true }).click();

    // Somebody else adds themselves and takes the link out of the part's heading, while the notes are open here.
    const now = (await (await b.page.request.get(`/api/meeting-notes/${m.id}`)).json()).meeting as MeetingNote;
    const { title, startsAt, kind, version, items } = now;
    expect((await b.page.request.put(`/api/meeting-notes/${m.id}`, { data: { title, startsAt, kind, version, attendeeIds: [user.id], items: items.map((i) => ({ id: i.id, kind: i.kind, certainty: i.certainty, text: i.text, eventIds: i.events.map((e) => e.id) })) } })).ok()).toBe(true);
    const unlinked = (await eventNotes(b.page, event.id)).replace(/\[(.*?)\]\([^)]*\)/, '$1');
    expect((await b.page.request.patch(`/api/events/${event.id}`, { data: { description: unlinked } })).ok()).toBe(true);

    await notes.getByRole('button', { name: 'Make private' }).click();
    await expect(step(a.page)).toContainText(`Only you and these people will be able to read them: ${user.name}.`);
    await expect(step(a.page)).toContainText(`Someone changed the notes of ${event.name}, so this part can’t be found. Check them yourself.`);
    await expect(step(a.page).getByRole('link', { name: event.name })).toHaveAttribute('href', new RegExp(event.id));
    await step(a.page).getByRole('button', { name: 'Make private' }).click();
    await expect(notes.getByText('Notes are private now.')).toBeVisible();
    expect(await eventNotes(a.page, event.id)).toBe(unlinked);
  } finally {
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('the list says that a draft goes soon or that Dobby failed, also when it has events', async ({ page }) => {
  await devLogin(page, 'officer');
  const event = await makeEvent(page, { name: `Hackathon ${tag()}` });
  const m = await draft(page, { items: [{ kind: 'update', certainty: 'decided', text: 'A room is free', eventIds: [event.id] }] });
  await page.route(/\/api\/meeting-notes(\?.*)?$/, async (route) => {
    const r = await route.fetch();
    const body = await r.json();
    const deletesAt = new Date(Date.now() + 3.5 * 86_400_000).toISOString();
    await route.fulfill({ response: r, json: { ...body, items: body.items.map((x: { id: string }) => (x.id === m.id ? { ...x, recording: 'failed', deletesAt } : x)) } });
  });
  await page.goto('/meeting-notes');
  await settle(page);
  const said = page.locator(`[data-meeting-row="${m.id}"]`).getByText(/Dobby couldn’t write the notes\. Deleted in 3 days/).filter({ visible: true });
  await expect(said).toHaveCount(1);
  await expect(said).toBeInViewport();
});

test('notes from Dobby say how far they are, and private comes first when the channel is not open to all', async ({ page }) => {
  await devLogin(page, 'officer');
  const m = await draft(page);
  let change: Partial<MeetingNote> = { kind: 'discord', recording: 'processing' };
  await page.route(`**/api/meeting-notes/${m.id}`, async (route) => {
    const r = await route.fetch();
    await route.fulfill({ response: r, json: { meeting: { ...(await r.json()).meeting, ...change } } });
  });
  await page.goto(`/meeting-notes?id=${m.id}`);
  await expect(openDialog(page).getByText('Dobby is writing the notes.')).toBeVisible();
  await openDialog(page).getByRole('button', { name: 'Share', exact: true }).click();
  const go = step(page).getByRole('button', { name: 'Share', exact: true });
  await expect(step(page).getByText('no event is on any item')).toBeVisible();
  await expect(go).toBeDisabled();
  await step(page).getByLabel(/Go on without Dobby/).check();
  await expect(go).toBeEnabled();

  change = { kind: 'discord', recording: 'failed', recordingReason: 'No sound', restricted: true, deletesAt: new Date(Date.now() + 3.5 * 86_400_000).toISOString() };
  await page.reload();
  await expect(openDialog(page).getByText('Dobby couldn’t write the notes: No sound')).toBeVisible();
  await expect(openDialog(page).getByText(/^Deleted in 3 days/)).toBeVisible();
  await expect(openDialog(page).getByRole('button', { name: 'Mark private' })).toHaveClass(/btn--primary/);
  await openDialog(page).getByRole('button', { name: 'Share', exact: true }).click();
  await expect(go).toBeDisabled();
  await step(page).getByLabel('Every officer may know this').check();
  await expect(go).toBeEnabled();
});

for (const theme of THEMES)
  test(`the lists, the notes, the form and the share question fit in ${theme}`, async ({ page }, info) => {
    await useTheme(page, theme);
    await devLogin(page, 'officer');
    const event = await makeEvent(page, { name: `Hackathon ${tag()}`, description: 'Bring a charger.' });
    const other = await makeEvent(page, { name: `Spring mixer ${tag()}` });
    const items = [
      { kind: 'decision', certainty: 'decided', text: 'The hackathon moves to Friday 6 pm.', eventIds: [event.id] },
      { kind: 'update', certainty: 'unclear', text: 'The library may be free that evening, but nobody has asked yet.', eventIds: [event.id, other.id] },
      { kind: 'task', certainty: 'decided', text: 'Book a room for the mixer.', owner: 'Sam', due: 'Friday', eventIds: [other.id] },
    ];
    const summary = '## In short\n\nThe hackathon has a new time, and the mixer still needs a room.';
    const m = await draft(page, { title: 'Weekly officer meeting', items, summary });
    const shared = await draft(page, { title: 'Hackathon planning', startsAt: '2026-12-13T18:00:00-08:00', items });
    const parts = await (await page.request.get(`/api/meeting-notes/${shared.id}/parts`)).json();
    expect((await page.request.post(`/api/meeting-notes/${shared.id}/share`, { data: { version: parts.version, preview: parts.preview } })).ok()).toBe(true);
    const fits = async (name: string) => {
      expect(await overflow(page), name).toEqual([]);
      // A pop-up clips what is too wide, so the page itself never shows it.
      expect(await page.locator('dialog[open] .drawer-body').evaluateAll((els) => els.map((el) => el.scrollWidth - el.clientWidth).filter((over) => over > 1)), name).toEqual([]);
      await shot(page, `${name}-${theme}`, info);
    };
    await page.goto('/meeting-notes');
    await settle(page);
    await expect(page.locator(`[data-meeting-row="${m.id}"]`)).toContainText('Draft');
    await fits('meetings');
    await page.goto('/meeting-notes?tab=events');
    await expect(page.locator(`[data-event-updates="${event.id}"]`)).toBeVisible();
    await fits('events');
    await page.goto(`/meeting-notes?id=${m.id}`);
    await expect(openDialog(page).getByRole('heading', { name: 'Decisions' })).toBeVisible();
    await fits('notes');
    await openDialog(page).getByRole('button', { name: 'Share', exact: true }).click();
    await expect(step(page).locator('[data-meeting-part]')).toHaveCount(2);
    await fits('share');
    await step(page).getByRole('button', { name: 'Change events' }).click();
    await expect(openDialog(page).getByRole('textbox', { name: 'Decision' })).toBeVisible();
    await openDialog(page).getByText('Decisions, updates and tasks').scrollIntoViewIfNeeded();
    await fits('form');
  });

test('two changes to the same notes are put together', async ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'No page: once is enough.');
  const item = (key: string, text: string): DraftItem => ({ key, id: key, kind: 'update', certainty: 'decided', text, owner: '', due: '', done: false, events: [], projects: [] });
  const base: Draft = { title: 'T', starts: '2026-12-20T18:00', ends: '', kind: 'written', attendeeIds: ['a'], summary: 'S', gaps: [], items: [item('1', 'one'), item('2', 'two'), item('3', 'three')] };
  expect(merge(base, base, { ...base, title: 'Theirs' })).toEqual({ draft: { ...base, title: 'Theirs' }, both: [] });
  const mine = { ...base, title: 'Mine', items: [item('1', 'mine'), item('3', 'three!'), { ...item('new', 'added'), id: undefined }] };
  const theirs = { ...base, title: 'Theirs', summary: 'S2', items: [item('1', 'one'), item('2', 'two'), item('4', 'four')] };
  const { draft, both } = merge(base, mine, theirs);
  expect([draft.title, draft.summary]).toEqual(['Mine', 'S2']);
  // Mine changed 1, removed 2 and changed 3, which they removed; 4 is theirs.
  expect(draft.items.map((i) => [i.text, i.id])).toEqual([['mine', '1'], ['three!', undefined], ['added', undefined], ['four', '4']]);
  expect(both).toEqual(['the title', '“three!”, which they removed']);
});
