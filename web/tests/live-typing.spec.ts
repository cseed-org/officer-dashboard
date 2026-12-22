import { expect, test, type Browser, type Page, type Request } from '@playwright/test';
import { __test } from '../src/lib/live';
import { create, remove } from './design-helpers';
import { devLogin, devSignIn, editEvent, isPhone, makeEvent, openDialog, watchErrors } from './helpers';

/**
 * The Notion-style editor in a real browser, and live typing between two officers in two
 * browser contexts: an event description and a contact's notes. The line handle, in the event form, comes last.
 * See docs/live-typing.md.
 */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop' && !info.tags.includes(`@${info.project.name}`), 'Once, at desktop size, unless tagged.'));

const tag = () => Date.now().toString(36);

async function officer(browser: Browser, as: 'coordinator' | 'officer') {
  const ctx = await browser.newContext({ baseURL: test.info().project.use.baseURL, locale: 'en-US', timezoneId: 'America/Los_Angeles' });
  const page = await ctx.newPage();
  await devSignIn(page, { as });
  await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
  return { ctx, page };
}

/** The ready editor inside a field (it loads lazily; until then the field shows plain text). */
const editorIn = (scope: ReturnType<Page['locator']>, label: RegExp | string) => scope.getByRole('textbox', { name: label });

async function newContact(page: Page) {
  const r = await page.request.post('/api/contacts', { data: { name: `Live typing ${tag()}`, type: 'speaker' } });
  expect(r.ok(), `create contact → ${r.status()}`).toBe(true);
  return (await r.json()).contact as { id: string };
}

/** The saves this page tells peers about, from now on. */
function savesSent(page: Page) {
  const saves: unknown[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/live' && r.postDataJSON()?.saved) saves.push(r.postDataJSON());
  });
  return saves;
}

async function openContactEditor(page: Page) {
  await openDialog(page).getByRole('tab', { name: 'Edit', exact: true }).click();
}

test('the editor turns Markdown shortcuts, the slash menu and pasted Markdown into blocks, and saves Markdown', async ({ browser }) => {
  const a = await officer(browser, 'officer');
  const c = await newContact(a.page);
  try {
    await a.page.goto(`/contacts?person=${c.id}`);
    await openContactEditor(a.page);
    const notes = editorIn(openDialog(a.page), 'General notes');
    await expect(notes).toHaveAttribute('contenteditable', 'true');
    await expect(notes.locator('p.rt-placeholder')).toHaveAttribute('data-placeholder', 'Write something, or type / for commands');
    await notes.click();
    const k = a.page.keyboard;
    await k.type('## Talk ideas');
    await k.press('Enter');
    await k.type('- AI tools');
    await k.press('Enter');
    await k.type('Hiring');
    await k.press('Enter');
    await k.press('Enter');
    await k.type('[] Send the date');
    await k.press('Enter');
    await k.press('Enter');
    // The slash menu: filtered by what follows "/", picked with the keyboard.
    await k.type('/quo');
    const menu = a.page.getByRole('listbox');
    await expect(menu.getByRole('option')).toHaveText([/Quote/]);
    await k.press('Enter');
    await expect(menu).toHaveCount(0);
    await k.type('Be brief.');
    await expect(notes.locator('h2')).toHaveText('Talk ideas');
    await expect(notes.locator('ul > li')).toHaveCount(3);
    await expect(notes.locator('blockquote')).toHaveText('Be brief.');

    // Pasting Markdown formats it.
    await k.press('Enter');
    await k.press('Enter');
    await notes.evaluate((el) => {
      const dt = new DataTransfer();
      dt.setData('text/plain', '**Bold** and [site](https://example.com)\n\n1. one\n2. two');
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    });
    await expect(notes.locator('strong')).toHaveText('Bold');
    await expect(notes.locator('ol > li')).toHaveCount(2);

    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    const saved = (await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes as string;
    expect(saved).toBe(
      ['## Talk ideas', '- AI tools\n- Hiring', '* [ ] Send the date', '> Be brief.', '**Bold** and [site](https://example.com)', '1. one\n2. two'].join('\n\n'),
    );

    // Read-only: the same Markdown, rendered as elements, with safe links.
    await a.page.locator('#contact-edit').getByRole('button', { name: 'Close', exact: true }).click();
    await openDialog(a.page).getByRole('tab', { name: 'Overview', exact: true }).click();
    const view = openDialog(a.page).locator('[data-rich-text-view]');
    await expect(view.locator('h2')).toHaveText('Talk ideas');
    await expect(view.getByRole('link', { name: 'site' })).toHaveAttribute('rel', 'noopener noreferrer');
  } finally {
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
  }
});

test('a draft typed while the record join is pending reaches the other officer', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const errors = watchErrors(a.page);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => { release = resolve; });
  const isJoin = (r: Request) =>
    r.method() === 'POST' && r.url().endsWith('/api/live') &&
    r.postDataJSON().op === 'join' && r.postDataJSON().record === `event:${ev.id}`;
  try {
    const watching = b.page.waitForResponse((r) => isJoin(r.request()) && r.ok());
    await b.page.goto(`/events?id=${ev.id}`);
    await watching;
    await a.page.route('**/api/live', async (route) => {
      if (isJoin(route.request())) await gate;
      await route.continue();
    });
    const joining = a.page.waitForRequest(isJoin);
    await a.page.goto(`/events?edit=${ev.id}`);
    await joining;
    const desc = editorIn(openDialog(a.page), /^Description/);
    await desc.fill('Draft during join');
    release();
    await expect(b.page.locator('[data-event-description]')).toContainText('Draft during join');
    expect(errors).toEqual([]);
  } finally {
    release();
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('two officers see each other type in an event description and in contact notes, and the later save asks first', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const c = await newContact(a.page);
  try {
    // 1. Event description: A edits, B reads the event page.
    await b.page.goto(`/events?id=${ev.id}`);
    const shown = b.page.locator('[data-event-description]');
    await expect(shown).toContainText('No description yet');
    await a.page.goto(`/events?edit=${ev.id}`);
    const desc = editorIn(openDialog(a.page), /^Description/);
    await expect(desc).toHaveAttribute('contenteditable', 'true');
    await desc.click();
    await a.page.keyboard.type('# Agenda');
    await a.page.keyboard.press('Enter');
    await a.page.keyboard.type('Doors at six');
    await expect(shown.getByRole('heading', { name: 'Agenda' })).toBeVisible();
    await expect(shown).toContainText('Doors at six');
    await expect(shown.locator('[data-rich-text-view]')).toHaveAttribute('data-live', 'draft');
    await expect(shown.locator('[data-rt-peers]')).toContainText(/is (typing…|editing)/);
    await openDialog(a.page).getByRole('button', { name: 'Save changes' }).click();
    await expect(a.page.locator('#ev-saved')).toHaveClass(/notice--positive/);
    await b.page.reload();
    await expect(b.page.locator('[data-event-description]').getByRole('heading', { name: 'Agenda' })).toBeVisible();

    // 2. Contact notes: B writes the first notes; A sees them arrive on the read-only page.
    await a.page.goto(`/contacts?person=${c.id}`);
    await b.page.goto(`/contacts?person=${c.id}`);
    await openContactEditor(b.page);
    const bNotes = editorIn(openDialog(b.page), 'General notes');
    await expect(bNotes).toHaveAttribute('contenteditable', 'true');
    await bNotes.click();
    await b.page.keyboard.type('Prefers mornings');
    const aView = openDialog(a.page).locator('[data-rich-text-view]');
    await expect(aView).toContainText('Prefers mornings');
    await expect(openDialog(a.page).locator('[data-rt-peers]')).toContainText(/is (typing…|editing)/);

    // 3. Both edit the same field: a gentle warning, then the later save asks before it overwrites.
    await openContactEditor(a.page);
    const aNotes = editorIn(openDialog(a.page), 'General notes');
    await expect(aNotes).toHaveAttribute('contenteditable', 'true');
    await aNotes.click();
    await a.page.keyboard.type('Bring a mic.');
    await expect(openDialog(a.page).locator('[data-rt-peers]')).toContainText('You are both editing');
    await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
    await expect(b.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await expect(openDialog(a.page)).toContainText('saved a newer version while you were editing');
    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    const ask = openDialog(a.page).getByRole('alertdialog');
    await expect(ask).toContainText('changed this while you were editing');
    await expect(ask.getByRole('button', { name: 'Keep yours' })).toBeFocused();
    await ask.getByRole('button', { name: 'Keep yours' }).click();
    await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    const notes = (await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes;
    expect(notes).toBe('Bring a mic.');
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('your own newer save stays, in the view and on reopening the editor, after a colleague’s older one', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  let fail!: () => void;
  const held = new Promise<void>((resolve) => { fail = resolve; });
  try {
    const save = async (p: Page, text: string) => {
      const notes = editorIn(openDialog(p), 'General notes');
      await expect(notes).toHaveAttribute('contenteditable', 'true');
      await notes.fill(text);
      await openDialog(p).getByRole('button', { name: 'Save contact' }).click();
      await expect(p.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    };
    for (const p of [a.page, b.page]) {
      await p.goto(`/contacts?person=${c.id}`);
      await openContactEditor(p);
    }
    const bNotes = editorIn(openDialog(b.page), 'General notes');
    await expect(bNotes).toHaveAttribute('contenteditable', 'true');
    await save(a.page, 'First version');
    await expect(bNotes).toHaveText('First version');
    // What the record holds stays unknown to B: the read after the save hangs, then fails.
    await b.page.route(`**/api/contacts/${c.id}`, async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      await held;
      await route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Down' } } });
    });
    await save(b.page, 'Second version');

    // Read-only, then the editor again: B's version both times.
    await b.page.locator('#contact-edit').getByRole('button', { name: 'Close', exact: true }).click();
    await openDialog(b.page).getByRole('tab', { name: 'Overview', exact: true }).click();
    await expect(openDialog(b.page).locator('[data-rich-text-view]')).toContainText('Second version');
    await openContactEditor(b.page);
    await expect(bNotes).toHaveAttribute('contenteditable', 'true');
    await expect(bNotes).toHaveText('Second version');
    const failed = b.page.waitForResponse((r) => r.url().endsWith(`/api/contacts/${c.id}`) && r.status() === 503);
    fail();
    await failed;
    await expect(openDialog(b.page).getByText(/Updated with .+ saved changes\./)).toHaveCount(0);
    await expect(bNotes).toHaveText('Second version');
  } finally {
    fail();
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('a colleague who saves the same text as yours and then restores the old one is not overwritten silently', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  try {
    expect((await a.page.request.patch(`/api/contacts/${c.id}`, { data: { notes: 'Old text' } })).ok()).toBe(true);
    for (const p of [a.page, b.page]) {
      await p.goto(`/contacts?person=${c.id}`);
      await openContactEditor(p);
      await expect(editorIn(openDialog(p), 'General notes')).toHaveAttribute('contenteditable', 'true');
    }
    const aNotes = editorIn(openDialog(a.page), 'General notes');
    const bSaves = async (text: string) => {
      const read = a.page.waitForResponse((r) => r.url().endsWith(`/api/contacts/${c.id}`) && r.request().method() === 'GET');
      await editorIn(openDialog(b.page), 'General notes').fill(text);
      await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
      await (await read).finished();
      // A match shows nothing to wait for.
      await a.page.waitForTimeout(200);
    };
    await aNotes.fill('New text');
    await bSaves('New text');
    await bSaves('Old text');
    // A's text was the saved one, so the form follows the record.
    await expect(aNotes).toHaveText('Old text');
    await expect(openDialog(a.page)).toContainText(/Updated with .+ saved changes\./);

    // Typed on since the match: A's text stays, and saving will ask.
    await aNotes.fill('New text');
    await bSaves('New text');
    await aNotes.fill('Newer text');
    await bSaves('Old text');
    await expect(aNotes).toHaveText('Newer text');
    await expect(openDialog(a.page)).toContainText('saved a newer version while you were editing');

    // Back to the text A's form loaded: Keep yours saves that too.
    await bSaves('Their text');
    await aNotes.fill('Old text');
    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    await openDialog(a.page).getByRole('button', { name: 'Keep yours' }).click();
    await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    expect((await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes).toBe('Old text');
  } finally {
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('a colleague’s newer save that arrives before your own write is answered is there on reopening the editor', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => { release = resolve; });
  try {
    for (const p of [a.page, b.page]) {
      await p.goto(`/contacts?person=${c.id}`);
      await openContactEditor(p);
      await expect(editorIn(openDialog(p), 'General notes')).toHaveAttribute('contenteditable', 'true');
    }
    // A's write is stored at once; its answer waits.
    let stored!: () => void;
    const written = new Promise<void>((resolve) => { stored = resolve; });
    await a.page.route(`**/api/contacts/${c.id}`, async (route) => {
      if (route.request().method() !== 'PATCH') return route.continue();
      const response = await route.fetch();
      stored();
      await gate;
      await route.fulfill({ response });
    });
    const aNotes = editorIn(openDialog(a.page), 'General notes');
    await aNotes.fill('First version');
    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    await written;
    await editorIn(openDialog(b.page), 'General notes').fill('Second version');
    await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
    await expect(b.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await expect(openDialog(a.page)).toContainText('saved a newer version while you were editing');

    release();
    await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    // B's text replaces A's in the open form, with nothing left to ask about.
    await expect(aNotes).toHaveText('Second version');
    await expect(openDialog(a.page)).not.toContainText('saved a newer version');
    await a.page.locator('#contact-edit').getByRole('button', { name: 'Close', exact: true }).click();
    await openDialog(a.page).getByRole('tab', { name: 'Overview', exact: true }).click();
    await expect(openDialog(a.page).locator('[data-rich-text-view]')).toContainText('Second version');
    await openContactEditor(a.page);
    await expect(aNotes).toHaveText('Second version');
  } finally {
    release();
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

for (const [newest, then] of [['yours', ''], ['theirs', ''], ['theirs', 'yours kept'], ['theirs', 'theirs taken'], ['yours', 'theirs taken']])
  test(`a save that crosses a colleague’s asks before the next one until the record tells: ${newest} is newest${then && `, ${then}`}`, async ({ browser }) => {
    const a = await officer(browser, 'coordinator');
    const b = await officer(browser, 'officer');
    const c = await newContact(a.page);
    let release!: () => void;
    const gate = new Promise<void>((resolve) => { release = resolve; });
    let fail!: () => void;
    const held = new Promise<void>((resolve) => { fail = resolve; });
    try {
      for (const p of [a.page, b.page]) {
        await p.goto(`/contacts?person=${c.id}`);
        await openContactEditor(p);
        await expect(editorIn(openDialog(p), 'General notes')).toHaveAttribute('contenteditable', 'true');
      }
      let sent!: () => void;
      const written = new Promise<void>((resolve) => { sent = resolve; });
      let down = false;
      await a.page.route(`**/api/contacts/${c.id}`, async (route) => {
        if (route.request().method() === 'PATCH') {
          // Theirs is newest: A's write is stored before B's and only its answer waits.
          const response = newest === 'theirs' ? await route.fetch() : undefined;
          sent();
          await gate;
          return response ? route.fulfill({ response }) : route.continue();
        }
        if (!down) return route.continue();
        await held;
        await route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Down' } } });
      });
      const aNotes = editorIn(openDialog(a.page), 'General notes');
      const save = openDialog(a.page).getByRole('button', { name: 'Save contact' });
      const ask = openDialog(a.page).getByRole('alertdialog');
      await aNotes.fill('First version');
      await save.click();
      await written;
      await editorIn(openDialog(b.page), 'General notes').fill('Second version');
      await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
      await expect(openDialog(a.page)).toContainText('saved a newer version while you were editing');

      down = true;
      release();
      await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
      await save.click();
      await expect(ask).toContainText('changed this while you were editing');
      await expect(aNotes).toHaveText('First version');

      // The read fails: the same on reopening the editor, with A's own text in the view.
      fail();
      await a.page.locator('#contact-edit').getByRole('button', { name: 'Close', exact: true }).click();
      await openDialog(a.page).getByRole('tab', { name: 'Overview', exact: true }).click();
      await expect(openDialog(a.page).locator('[data-rich-text-view]')).toContainText('First version');
      await openContactEditor(a.page);
      await expect(aNotes).toHaveAttribute('contenteditable', 'true');
      await save.click();
      await expect(ask).toBeVisible();
      const stored = async () => (await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes;
      if (then === 'yours kept') {
        await ask.getByRole('button', { name: 'Keep yours' }).click();
        await expect.poll(stored).toBe('First version');
      } else if (then) {
        await ask.getByRole('button', { name: 'Take theirs' }).click();
        if (newest === 'theirs') {
          // The record holds theirs: nothing to send.
          const patch = a.page.waitForRequest((r) => r.method() === 'PATCH');
          await save.click();
          expect((await patch).postDataJSON()).not.toHaveProperty('notes');
        } else {
          // Once read, the record holds A's own text: theirs has to be sent.
          const read = a.page.waitForResponse((r) => r.url().endsWith(`/api/contacts/${c.id}`) && r.request().method() === 'GET' && r.ok());
          down = false;
          await (await read).finished();
          await a.page.waitForTimeout(200);
          await save.click();
          await expect.poll(stored).toBe('Second version');
        }
      }

      down = false;
      await expect(ask).toHaveCount(0);
      await expect(aNotes).toHaveText(`${then || newest}`.startsWith('yours') ? 'First version' : 'Second version');
      await expect(openDialog(a.page)).not.toContainText('saved a newer version');
    } finally {
      release();
      fail();
      await a.page.request.delete(`/api/contacts/${c.id}`);
      await a.ctx.close();
      await b.ctx.close();
    }
  });

for (const when of ['before', 'during', 'before and during', 'before and after'] as const)
  test(`notes typed before Log outreach stay, and ask about a save made ${when} it`, async ({ browser }) => {
    const a = await officer(browser, 'coordinator');
    const b = await officer(browser, 'officer');
    const c = await newContact(a.page);
    try {
      await a.page.goto(`/contacts?person=${c.id}`);
      await openContactEditor(a.page);
      const edit = a.page.locator('#contact-edit');
      const notes = editorIn(edit, 'General notes');
      await notes.fill('Typed, not saved');
      const theirs = async () => {
        await b.page.goto(`/contacts?person=${c.id}`);
        await openContactEditor(b.page);
        await editorIn(openDialog(b.page), 'General notes').fill('Saved meanwhile');
        await save();
      };
      const save = async () => {
        const read = a.page.waitForResponse((r) => r.url().endsWith(`/api/contacts/${c.id}`) && r.request().method() === 'GET');
        await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
        await (await read).finished();
        await a.page.waitForTimeout(200); // for what A's page makes of it
      };
      const again = async () => {
        await openDialog(b.page).getByLabel('Organization').fill('Another field');
        await save();
      };
      if (when !== 'during') {
        await theirs();
        await expect(edit).toContainText('saved a newer version while you were editing');
      }
      await edit.getByRole('button', { name: 'Log outreach' }).click();
      if (when === 'during') await theirs();
      if (when === 'before and during') await again();
      await a.page.locator('#outreach').getByRole('button', { name: 'Cancel' }).click();

      await expect(edit).toContainText('saved a newer version while you were editing');
      if (when === 'before and after') {
        await again();
        await expect(edit).toContainText('saved a newer version while you were editing');
      }
      await expect(notes).toHaveText('Typed, not saved');
      await edit.getByRole('button', { name: 'Save contact' }).click();
      await edit.getByRole('button', { name: 'Keep yours' }).click();
      await expect.poll(async () => (await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes).toBe('Typed, not saved');
    } finally {
      await a.page.request.delete(`/api/contacts/${c.id}`);
      await a.ctx.close();
      await b.ctx.close();
    }
  });

test('a failed save tells no one; a peer takes the text only once the write succeeds', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  try {
    for (const p of [a.page, b.page]) {
      await p.goto(`/contacts?person=${c.id}`);
      await openContactEditor(p);
    }
    const bNotes = editorIn(openDialog(b.page), 'General notes');
    await expect(bNotes).toHaveAttribute('contenteditable', 'true');
    const saves = savesSent(a.page);
    const aNotes = editorIn(openDialog(a.page), 'General notes');
    await expect(aNotes).toHaveAttribute('contenteditable', 'true');
    await aNotes.click();
    await a.page.keyboard.type('Vegetarian');
    await expect(openDialog(b.page).locator('[data-rt-peers]')).toContainText(/is (typing…|editing)/);

    // The write fails: nothing is announced, and B's untouched field keeps the stored text.
    const contactUrl = `**/api/contacts/${c.id}`;
    await a.page.route(contactUrl, (r) => (r.request().method() === 'PATCH' ? r.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"unavailable"}' }) : r.continue()));
    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    await expect(openDialog(a.page).locator('.drawer-foot [role=alert]')).toBeVisible();
    // What A types next reaches B after anything the save announced.
    await aNotes.press('End');
    await a.page.keyboard.type(', no nuts');
    await expect(openDialog(b.page).locator('.rt-peer-draft')).toContainText('Vegetarian, no nuts');
    expect(saves).toEqual([]);
    await expect(bNotes).toHaveText('');
    await expect(openDialog(b.page).getByText(/saved changes/)).toHaveCount(0);

    // The write succeeds: now B's field takes the saved text.
    await a.page.unroute(contactUrl);
    await openDialog(a.page).getByRole('button', { name: 'Save contact' }).click();
    await expect(a.page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await expect.poll(() => saves.length).toBe(1);
    await expect(bNotes).toHaveText('Vegetarian, no nuts');
    await expect(openDialog(b.page).getByText(/Updated with .+ saved changes\./)).toBeVisible();
  } finally {
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('create-only fields show who is typing, but saving one never asks or replaces the other', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  try {
    const open = async (p: Page) => {
      await p.goto(`/contacts?person=${c.id}`);
      await openDialog(p).getByRole('button', { name: 'Log outreach' }).click();
      const note = editorIn(openDialog(p), /^Notes$/);
      await expect(note).toHaveAttribute('contenteditable', 'true');
      return note;
    };
    const aNote = await open(a.page);
    const bNote = await open(b.page);
    await aNote.click();
    await a.page.keyboard.type('Emailed about the spring panel');
    await bNote.click();
    await b.page.keyboard.type('Called; she prefers mornings');
    await expect(openDialog(b.page).locator('[data-rt-peers]')).toContainText('You are both editing');

    const saves = savesSent(a.page);
    await openDialog(a.page).getByRole('button', { name: 'Save outreach' }).click();
    await expect(a.page.getByRole('status').filter({ hasText: 'Outreach logged.' })).toBeAttached();
    // A's next draft reaches B after anything the save announced.
    await openDialog(a.page).getByRole('button', { name: 'Log outreach' }).click();
    await expect(aNote).toHaveText('');
    await aNote.click();
    await a.page.keyboard.type('Second call');
    await expect(openDialog(b.page).locator('.rt-peer-draft')).toContainText('Second call');
    expect(saves).toEqual([]);
    await expect(openDialog(b.page)).not.toContainText('saved a newer version');
    await expect(bNote).toHaveText('Called; she prefers mornings');
    await openDialog(b.page).getByRole('button', { name: 'Save outreach' }).click();
    await expect(b.page.getByRole('alertdialog')).toHaveCount(0);
    await expect(b.page.getByRole('status').filter({ hasText: 'Outreach logged.' })).toBeAttached();

    const outreach = (await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.outreach as { note: string }[];
    expect(outreach.map((o) => o.note).sort()).toEqual(['Called; she prefers mornings', 'Emailed about the spring panel']);
  } finally {
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('near the bottom of the screen the slash menu opens above the caret, fits, and keeps the pick in view', { tag: '@phone' }, async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const ev = await makeEvent(a.page);
  try {
    await a.page.goto(`/events?edit=${ev.id}`);
    const desc = editorIn(openDialog(a.page), /^Description/);
    await expect(desc).toHaveAttribute('contenteditable', 'true');
    await desc.click();
    // Enough lines for the pop-up to reach its full height and scroll.
    for (const line of ['Doors at six', 'Talks at seven', 'Pizza after', ...Array.from({ length: 12 }, (_, i) => `Table ${i + 1}`)]) {
      await a.page.keyboard.type(line);
      await a.page.keyboard.press('Enter');
    }
    // Put the caret's line at the very bottom of the viewport, then open the menu there.
    await desc.locator('p').last().evaluate((p) => p.scrollIntoView({ block: 'end' }));
    const caret = (await desc.locator('p').last().boundingBox())!;
    const view = a.page.viewportSize()!;
    expect(view.height - (caret.y + caret.height)).toBeLessThan(120);
    await a.page.keyboard.type('/');
    const menu = a.page.getByRole('listbox', { name: 'Turn into' });
    await expect(menu).toBeVisible();
    await expect(menu).toHaveClass(/is-above/);
    const box = (await menu.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(0);
    expect(box.y + box.height).toBeLessThanOrEqual(caret.y + 1);
    // ArrowUp wraps to the last item, below the menu's fold: it scrolls into view.
    await a.page.keyboard.press('ArrowUp');
    const picked = menu.getByRole('option', { selected: true });
    await expect(picked).toContainText('Code');
    const item = (await picked.boundingBox())!;
    expect(item.y).toBeGreaterThanOrEqual(box.y);
    expect(item.y + item.height).toBeLessThanOrEqual(box.y + box.height + 1);
    await a.page.keyboard.press('Enter');
    await expect(desc.locator('pre')).toBeVisible();
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
  }
});

test('a colleague’s saved description leaves an untouched form with nothing to ask about', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  try {
    for (const p of [a.page, b.page]) {
      await p.goto(`/events?edit=${ev.id}`);
      await expect(editorIn(openDialog(p), /^Description/)).toHaveAttribute('contenteditable', 'true');
    }
    await editorIn(openDialog(b.page), /^Description/).click();
    await b.page.keyboard.type('Doors at six');
    await openDialog(b.page).getByRole('button', { name: 'Save changes' }).click();
    await expect(editorIn(openDialog(a.page), /^Description/)).toContainText('Doors at six');
    await a.page.locator('dialog#editor').getByRole('button', { name: 'Close', exact: true }).click();
    await expect(a.page.getByRole('alertdialog')).toHaveCount(0);
    await expect(a.page.locator('dialog#editor')).toBeHidden();
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('a warning about a colleague’s save goes once a newer save settles it, and stays while it is open', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const c = await newContact(a.page);
  try {
    for (const p of [a.page, b.page]) {
      await p.goto(`/contacts?person=${c.id}`);
      await openContactEditor(p);
      await expect(editorIn(openDialog(p), 'General notes')).toHaveAttribute('contenteditable', 'true');
    }
    const aNotes = editorIn(openDialog(a.page), 'General notes');
    const warning = openDialog(a.page).getByText('saved a newer version while you were editing');
    const aSave = openDialog(a.page).getByRole('button', { name: 'Save contact' });
    const bSaves = async (text: string) => {
      const read = a.page.waitForResponse((r) => r.url().endsWith(`/api/contacts/${c.id}`) && r.request().method() === 'GET');
      await editorIn(openDialog(b.page), 'General notes').fill(text);
      await openDialog(b.page).getByRole('button', { name: 'Save contact' }).click();
      await (await read).finished();
    };
    await aNotes.fill('Bring a mic');
    await bSaves('Bring a lamp');
    await expect(warning).toBeVisible();
    // Another save that still differs: the warning and A's text stay.
    await bSaves('Bring a chair');
    await a.page.waitForTimeout(200);
    await expect(warning).toBeVisible();
    await expect(aNotes).toHaveText('Bring a mic');
    // The same text as A's: nothing left to ask.
    await bSaves('Bring a mic');
    await expect(warning).toHaveCount(0);
    await expect(aNotes).toHaveText('Bring a mic');

    // Open again: saving asks, about the newest save, and neither text is lost.
    await aNotes.fill('Bring two mics');
    await bSaves('Bring a lamp');
    await bSaves('Bring a chair');
    await a.page.waitForTimeout(200);
    await expect(warning).toBeVisible();
    await aSave.click();
    await expect(openDialog(a.page).getByRole('alertdialog')).toBeVisible();
    expect((await (await a.page.request.get(`/api/contacts/${c.id}`)).json()).contact.notes).toBe('Bring a chair');
    await expect(aNotes).toHaveText('Bring two mics');
    await openDialog(a.page).getByRole('button', { name: 'Take theirs' }).click();
    await expect(aNotes).toHaveText('Bring a chair');
  } finally {
    await a.page.request.delete(`/api/contacts/${c.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('no stream opens, or stays open, once the last field is gone; one in use opens once', async () => {
  let opened = 0;
  let open = 0;
  let answer = () => Promise.resolve(new Response(null, { status: 503 }));
  const realFetch = globalThis.fetch;
  globalThis.fetch = (async (_url: string, init?: RequestInit) => {
    if (init?.method === 'POST') return new Response(null, { status: 204 });
    opened++;
    open++;
    init?.signal?.addEventListener('abort', () => open--);
    return answer();
  }) as typeof fetch;
  const client = new __test.LiveClient('/test/live');
  try {
    // The stream failed, and the field goes before the retry (about a second).
    const failed = client.subscribe('event:1', () => {});
    await expect.poll(() => client['retryTimer']).toBeTruthy();
    open = 0;
    failed();
    await new Promise((r) => setTimeout(r, 1500));
    expect(opened).toBe(1);

    // The field goes while the stream is opening.
    answer = () => new Promise(() => {});
    client.subscribe('event:1', () => {})();
    expect([opened, open]).toEqual([2, 1]);
    await expect.poll(() => open, { timeout: 12_000 }).toBe(0);

    // Two fields share one stream, and it outlasts the first to go.
    const first = client.subscribe('event:1', () => {});
    const second = client.subscribe('event:2', () => {});
    first();
    await new Promise((r) => setTimeout(r, 11_000));
    expect([opened, open]).toEqual([3, 1]);
    second();
    client.close();
    expect(open).toBe(0);
  } finally {
    globalThis.fetch = realFetch;
  }
});

const editor = (page: Page) => page.locator('dialog#editor');
const THREE = 'First line\n\nSecond line\n\nThird line';
const lines = (page: Page) => editor(page).locator('.rt-doc').evaluate((d) => [...d.children].map((c) => `${c.tagName.toLowerCase()}:${c.textContent}`));
const grip = (page: Page) => editor(page).getByRole('button', { name: 'Line options' });

test('the line handle: a menu to move, copy, change or delete a line, and Alt+arrows', { tag: ['@phone', '@tablet'] }, async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: THREE });
  try {
    await editEvent(page, ev.id);
    const second = editor(page).locator('.rt-doc p', { hasText: 'Second line' });
    await second.click();
    await page.keyboard.press('Alt+ArrowUp');
    expect(await lines(page)).toEqual(['p:Second line', 'p:First line', 'p:Third line']);
    await page.keyboard.press('Alt+ArrowDown');
    expect(await lines(page)).toEqual(['p:First line', 'p:Second line', 'p:Third line']);

    // Tab goes from the text to the handle of the line the cursor is on.
    await page.keyboard.press('Tab');
    await expect(grip(page)).toBeFocused();
    await page.keyboard.press('Enter');
    const menu = page.getByRole('menu', { name: 'Line options' });
    await expect(menu.getByRole('menuitem').first()).toBeFocused();
    await menu.getByRole('menuitem', { name: 'Duplicate' }).click();
    expect(await lines(page)).toEqual(['p:First line', 'p:Second line', 'p:Second line', 'p:Third line']);

    const pick = async (line: string, item: string) => {
      await editor(page).locator('.rt-doc > *', { hasText: line }).last().click();
      await grip(page).click();
      await menu.getByRole('menuitem', { name: item, exact: true }).click();
    };
    await pick('Second line', 'Delete');
    expect(await lines(page)).toEqual(['p:First line', 'p:Second line', 'p:Third line']);
    await pick('First line', 'Heading 2');
    await pick('Third line', 'Bulleted list');
    expect(await lines(page)).toEqual(['h2:First line', 'p:Second line', 'ul:Third line']);
    await pick('Third line', 'Text');
    expect(await lines(page)).toEqual(['h2:First line', 'p:Second line', 'p:Third line']);

    // Escape closes the menu, not the form.
    await second.click();
    await grip(page).click();
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(editor(page)).toBeVisible();

    await editor(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(editor(page).locator('#ev-saved')).toContainText('Changes saved');
    expect((await (await page.request.get(`/api/events/${ev.id}`)).json()).event.description).toBe('## First line\n\nSecond line\n\nThird line');
    expect(errors).toEqual([]);
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('comments, meeting notes and the portal have the line menu, whole on the screen; a locked field has none', { tag: ['@phone', '@tablet'] }, async ({ page }) => {
  const addBelow = async (field: ReturnType<Page['locator']>) => {
    await expect(field).toHaveAttribute('contenteditable', 'true');
    await field.click();
    await page.keyboard.type('First line');
    await page.keyboard.press('Tab');
    const handle = field.locator('..').getByRole('button', { name: 'Line options' });
    await expect(handle).toBeFocused();
    await handle.press('Enter');
    const menu = page.getByRole('menu', { name: 'Line options' });
    const add = menu.getByRole('menuitem', { name: 'Add a line below' });
    await expect(add).toBeFocused();
    for (const item of [add, menu.getByRole('menuitem', { name: 'Delete' })]) await expect(item).toBeInViewport({ ratio: 1 });
    await add.press('Enter');
    await page.getByRole('listbox', { name: 'Turn into' }).getByRole('option', { name: /^Heading 2/ }).click();
    await page.keyboard.type('Below');
    await expect(field.locator('h2')).toHaveText('Below');
    return handle;
  };
  await devLogin(page, 'coordinator');
  const id = await create(page, `Line menu ${tag()}`);
  try {
    await page.goto(`/design?id=${id}`);
    const handle = await addBelow(openDialog(page).getByRole('textbox', { name: 'Add a comment' }));
    let post!: () => void;
    const held = new Promise<void>((r) => (post = r));
    await page.route('**/comments', async (route) => (await held, route.continue()));
    await openDialog(page).getByRole('button', { name: 'Post comment' }).click();
    await expect(openDialog(page).getByRole('button', { name: 'Posting…' })).toBeVisible();
    await expect(handle).toHaveCount(0);
    post();
    await expect(handle).toHaveCount(1);
  } finally {
    await remove(page, id);
  }
  await page.goto('/calendar?new=2027-03-10T14:00');
  await addBelow(openDialog(page).getByRole('textbox', { name: 'Description' }));
  await devSignIn(page, { as: 'builder' }, '/launchpad');
  await addBelow(page.locator('[data-entry-form="weekly"]').getByRole('textbox', { name: 'Your update' }));
});

test('the line menu follows its handle when the form scrolls or the window changes, and closes once the handle is out of view', { tag: ['@phone', '@tablet'] }, async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: Array.from({ length: 70 }, (_, i) => `Line number ${i + 1}`).join('\n\n') });
  try {
    await editEvent(page, ev.id);
    const body = editor(page).locator('.drawer-body');
    const line = editor(page).locator('.rt-doc p', { hasText: 'Line number 8' });
    await line.evaluate((p) => p.scrollIntoView({ block: 'center' }));
    await line.click();
    await grip(page).click();
    const menu = page.getByRole('menu', { name: 'Line options' });
    await expect(menu).toBeVisible();
    // A phone scrolls a little after a tap, and its keyboard going away resizes the window.
    const before = (await grip(page).boundingBox())!;
    await body.evaluate((b) => b.scrollBy(0, 12));
    await expect.poll(async () => Math.round((await grip(page).boundingBox())!.y)).toBe(Math.round(before.y) - 12);
    await page.evaluate(() => dispatchEvent(new Event('resize')));
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    await expect(menu).toBeVisible();
    const box = (await menu.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(0);
    expect(box.y + box.height).toBeLessThanOrEqual(page.viewportSize()!.height);
    await body.evaluate((b) => b.scrollTo(0, b.scrollHeight));
    await expect(menu).toHaveCount(0);
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('dragging the handle moves a line, and a list item keeps its list', { tag: '@tablet' }, async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: 'Intro\n\n- one\n- two\n- three\n\nOutro' });
  try {
    await editEvent(page, ev.id);
    const doc = editor(page).locator('.rt-doc');
    await doc.locator('li', { hasText: 'three' }).hover();
    const from = (await grip(page).boundingBox())!;
    const to = (await doc.locator('li', { hasText: 'one' }).boundingBox())!;
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(to.x + 40, to.y + 2, { steps: 8 });
    await expect(editor(page).locator('.rt-drop')).toBeVisible();
    await expect(page.locator('.rt-ghost')).toContainText('three');
    await page.mouse.up();
    await expect(page.locator('.rt-ghost')).toHaveCount(0);
    await expect(doc.locator('li')).toHaveText(['three', 'one', 'two']);

    // Escape while dragging puts it back.
    await doc.locator('p', { hasText: 'Outro' }).hover();
    const outro = (await grip(page).boundingBox())!;
    await page.mouse.move(outro.x + 4, outro.y + 8);
    await page.mouse.down();
    await page.mouse.move(outro.x + 60, outro.y - 120, { steps: 6 });
    await page.keyboard.press('Escape');
    await page.mouse.up();
    expect(await lines(page)).toEqual(['p:Intro', 'ul:threeonetwo', 'p:Outro']);
    await expect(editor(page)).toBeVisible();
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('in the notes, the link keys link the selected text and do not open search', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: 'Snacks' });
  try {
    await editEvent(page, ev.id);
    const asked: string[] = [];
    page.on('dialog', (d) => { asked.push(d.type()); void d.accept('https://example.org/menu'); });
    const notes = editor(page).locator('.rt-doc');
    await notes.click();
    await page.keyboard.press('Control+a');
    await page.keyboard.press('Control+k');
    await expect(notes.getByRole('link', { name: 'Snacks' })).toHaveAttribute('href', 'https://example.org/menu');
    expect(asked).toEqual(['prompt']);
    await expect(page.getByRole('combobox', { name: /^Search requests/ })).toBeHidden();
    // With nothing selected they are the page's search keys, as everywhere.
    await page.keyboard.press('End');
    await page.keyboard.press('Control+k');
    await expect(page.getByRole('combobox', { name: /^Search requests/ })).toBeVisible();
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('a pasted table becomes a line per row, with its cells apart', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page);
  try {
    await editEvent(page, ev.id);
    await editor(page).locator('.rt-doc').click();
    await editor(page).locator('.rt-doc').evaluate((el) => {
      const data = new DataTransfer();
      data.setData('text/html', '<table><tr><th>Item</th><th>Cost</th></tr><tr><td><p>Pizza</p></td><td><b>$40</b></td></tr></table><p>After</p>');
      data.setData('text/plain', 'Item Cost Pizza $40 After');
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    });
    expect((await lines(page)).filter((l) => l !== 'p:').map((l) => l.replace(/\s+/g, ' ').trim())).toEqual(['p:Item | Cost', 'p:Pizza | $40', 'p:After']);
    await expect(editor(page).locator('.rt-doc strong')).toHaveText('$40');
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('on a phone the whole line menu shows without scrolling', { tag: '@phone' }, async ({ page }) => {
  test.skip(!isPhone(page), 'Phones only.');
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: 'One\n\nTwo\n\nThree' });
  try {
    await editEvent(page, ev.id);
    await editor(page).locator('.rt-doc p').nth(1).click();
    await grip(page).click();
    const menu = page.getByRole('menu', { name: 'Line options' });
    await expect(menu).toBeVisible();
    for (const name of ['Quote', 'Code']) await expect(menu.getByRole('menuitem', { name: new RegExp(`^${name}`) })).toBeInViewport({ ratio: 1 });
    expect(await menu.evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});

test('a line action is one step to undo', { tag: ['@phone', '@tablet'] }, async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await makeEvent(page, { description: THREE });
  try {
    await editEvent(page, ev.id);
    const was = ['p:First line', 'p:Second line', 'p:Third line'];
    const menu = page.getByRole('menu', { name: 'Line options' });
    for (const item of ['Move up', 'Duplicate', 'Delete', 'Heading 2', 'Bulleted list', 'Code']) {
      await editor(page).locator('.rt-doc p', { hasText: 'Second line' }).click();
      await grip(page).click();
      await menu.getByRole('menuitem', { name: item }).first().click();
      await expect.poll(() => lines(page), item).not.toEqual(was);
      await page.keyboard.press('Control+z');
      await expect.poll(() => lines(page), item).toEqual(was);
    }
  } finally {
    await page.request.delete(`/api/events/${ev.id}`);
  }
});
