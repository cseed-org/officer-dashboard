import { expect, test, type Browser, type Page } from '@playwright/test';
import { answer, makeEvent, moreMenu, officer, openDialog, question, watchErrors } from './helpers';

/**
 * Notes on events and Buildspace projects, against the real server: entries that land while an officer
 * types, saves that would lose a colleague's text, and what shows of long notes. See docs/api.md, Notes.
 */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'Once, at desktop size.'));

const add = async (page: Page, path: string, key: string, body: string) => {
  const r = await page.request.post(`${path}/entries`, { data: { key, body, date: '2027-01-05' } });
  expect(r.ok(), `add an entry → ${r.status()} ${await r.text()}`).toBe(true);
};
const stored = async (page: Page, path: string) => (await (await page.request.get(path)).json()).notes.body as string;
const section = (page: Page) => openDialog(page).locator('[data-notes]');

/** The Notes editor, open and ready. */
async function edit(page: Page) {
  await section(page).getByRole('button', { name: /^(Edit|Add) notes$/ }).click();
  const editor = section(page).getByRole('textbox', { name: 'Notes' });
  await expect(editor).toHaveAttribute('contenteditable', 'true');
  await editor.click();
  return editor;
}

/**
 * Press keys that move the cursor. For 200 ms after it gets the focus, prosemirror-view puts a cursor that jumps to
 * the very start back (it takes the jump for the browser's own), and it reads each move a moment later.
 */
async function move(page: Page, ...keys: string[]) {
  await page.waitForTimeout(300);
  for (const key of keys) {
    await page.keyboard.press(key);
    await page.waitForTimeout(100);
  }
}
const saveNotes = (page: Page) => section(page).getByRole('button', { name: 'Save notes' }).click();
const editorOf = (page: Page) => section(page).getByRole('textbox', { name: 'Notes' });
const leaving = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });

/** An officer on the page of a new project of their own. */
async function onProject(browser: Browser, notes = '') {
  const a = await officer(browser, 'coordinator');
  const id = `notes-${Date.now().toString(36)}`;
  const api = `/api/buildspace-launchpad/projects/${id}`;
  const r = await a.page.request.put(api, { data: { name: `Noted ${id}`, description: '', track: 'Software', stage: 'Ideating', links: [], mentorIds: [] } });
  expect(r.ok(), await r.text()).toBe(true);
  if (notes) expect((await a.page.request.put(`${api}/notes`, { data: { body: notes, base: '' } })).ok()).toBe(true);
  return { ...a, id, api, path: `${api}/notes`, url: `/buildspace-launchpad?tab=projects&project=${id}`, end: async () => {
    await a.page.request.delete(api);
    await a.page.request.post(`${api}/archive`);
    await a.ctx.close();
  } };
}

test('an entry that lands while an officer types goes on top, and what they type stays under the cursor', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const path = `/api/events/${ev.id}/notes`;
  const errors = watchErrors(a.page);
  try {
    await b.page.goto(`/events?id=${ev.id}`);
    await expect(section(b.page)).toContainText('No notes yet.');
    await a.page.goto(`/events?id=${ev.id}`);
    const editor = await edit(a.page);
    const k = a.page.keyboard;
    await k.type('Ask about ');
    await expect(section(b.page)).toContainText('Ask about');
    // The entry arrives in the middle of a sentence, while more is typed.
    await Promise.all([add(b.page, path, 'one', 'The room moved'), k.type('parking and the ', { delay: 40 })]);
    await expect(editor.locator('h3')).toHaveText('Discussed Jan 5, 2027');
    await k.type('projector');
    await expect(editor.locator('p').last()).toHaveText('Ask about parking and the projector');
    await add(b.page, path, 'two', 'Doors at six');
    await expect(editor.locator('h3')).toHaveCount(2);
    await k.type('.');
    // Undo is for this officer's own typing.
    await k.press('ControlOrMeta+z');
    await expect(editor.locator('h3')).toHaveCount(2);
    await k.press('ControlOrMeta+Shift+z');
    await section(a.page).getByRole('button', { name: 'Save notes' }).click();
    await expect(section(a.page)).toContainText('Notes saved.');
    await expect(section(a.page).getByRole('button', { name: 'Edit notes' })).toBeFocused();
    expect(await stored(a.page, path)).toBe(
      '### Discussed Jan 5, 2027\n\nDoors at six\n\n### Discussed Jan 5, 2027\n\nThe room moved\n\nAsk about parking and the projector.',
    );

    // Reading: the latest entry only, until asked for the rest.
    const read = section(b.page);
    await expect(read).toContainText('Doors at six');
    await expect(read).not.toContainText('The room moved');
    await read.getByRole('button', { name: 'Show all notes' }).click();
    await expect(read).toContainText('Ask about parking and the projector.');
    await read.getByRole('button', { name: 'Show less' }).click();
    await expect(read).not.toContainText('The room moved');
    expect(errors).toEqual([]);
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('without live typing, a save keeps an entry this tab never heard of, and asks before replacing a colleague’s text', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const path = `/api/events/${ev.id}/notes`;
  try {
    await a.page.route('**/api/live', (route) => route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Off' } } }));
    await a.page.goto(`/events?id=${ev.id}`);
    await edit(a.page);
    await a.page.keyboard.type('Mine');
    await add(b.page, path, 'one', 'The room moved');
    await section(a.page).getByRole('button', { name: 'Save notes' }).click();
    await expect(section(a.page)).toContainText('Notes saved.');
    const both = '### Discussed Jan 5, 2027\n\nThe room moved\n\nMine';
    expect(await stored(a.page, path)).toBe(both);

    await edit(a.page);
    await a.page.keyboard.press('ControlOrMeta+End');
    await a.page.keyboard.type(' too');
    expect((await b.page.request.put(path, { data: { body: 'Theirs', base: both } })).ok()).toBe(true);
    const save = section(a.page).getByRole('button', { name: 'Save notes' });
    await save.click();
    await expect(section(a.page)).toContainText('saved a newer version while you were editing');
    expect(await stored(a.page, path)).toBe('Theirs');
    await save.click();
    await section(a.page).getByRole('button', { name: 'Keep yours' }).click();
    await expect(section(a.page)).toContainText('Notes saved.');
    expect(await stored(a.page, path)).toBe(`${both} too`);
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('project notes ask before another tab drops them, and an archived project’s can only be read', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const id = `notes-${Date.now().toString(36)}`;
  const path = `/api/buildspace-launchpad/projects/${id}/notes`;
  try {
    const r = await a.page.request.put(`/api/buildspace-launchpad/projects/${id}`, { data: { name: 'Noted project', description: '', track: 'Software', stage: 'Ideating', links: [], mentorIds: [] } });
    expect(r.ok(), await r.text()).toBe(true);
    await a.page.goto(`/buildspace-launchpad?tab=projects&project=${id}`);
    await edit(a.page);
    await a.page.keyboard.type('Needs a mentor');
    await openDialog(a.page).getByRole('tab', { name: 'Timeline' }).click();
    const ask = a.page.getByRole('alertdialog');
    await expect(ask).toBeVisible();
    await ask.getByRole('button', { name: /keep/i }).click();
    await section(a.page).getByRole('button', { name: 'Save notes' }).click();
    await expect(section(a.page)).toContainText('Notes saved.');
    expect(await stored(a.page, path)).toBe('Needs a mentor');
    expect((await a.page.request.post(`/api/buildspace-launchpad/projects/${id}/archive`)).ok()).toBe(true);
    await a.page.goto(`/buildspace-launchpad?tab=projects&archived=1&project=${id}`);
    await expect(section(a.page)).toContainText('Needs a mentor');
    await expect(section(a.page).getByRole('button', { name: 'Edit notes' })).toHaveCount(0);
  } finally {
    await a.page.request.post(`/api/buildspace-launchpad/projects/${id}/archive`);
    await a.ctx.close();
  }
});

test('a save whose answer is lost is not doubled when an entry lands after it', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const path = `/api/events/${ev.id}/notes`;
  try {
    await a.page.goto(`/events?id=${ev.id}`);
    const editor = await edit(a.page);
    await a.page.keyboard.type('Only once');
    // It is stored, then the connection drops; what the record holds can't be read either.
    await a.page.route(`**${path}`, async (route) => {
      if (route.request().method() === 'PUT') await route.fetch();
      await route.abort();
    });
    const save = section(a.page).getByRole('button', { name: 'Save notes' });
    await save.click();
    await expect.poll(() => stored(b.page, path)).toBe('Only once');
    await add(b.page, path, 'one', 'The room moved');
    await a.page.unroute(`**${path}`);
    await expect(editor.locator('h3')).toHaveCount(1);
    await save.click();
    await expect(section(a.page)).toContainText('Notes saved.');
    expect(await stored(b.page, path)).toBe('### Discussed Jan 5, 2027\n\nThe room moved\n\nOnly once');
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('every way out of a project asks before notes being typed are lost', async ({ browser }) => {
  const a = await onProject(browser);
  const { page } = a;
  try {
    await page.goto(a.url);
    await edit(page);
    await page.keyboard.type('Needs a mentor');
    const ways: [string, () => Promise<unknown>][] = [
      ['Archive project', () => page.locator('[data-lifecycle="archive"]').click()],
      ['Delete project', async () => (await moreMenu(page, 'Delete project')).click()],
      ['Edit project', () => page.getByRole('button', { name: 'Edit project' }).click()],
      ['another tab', () => page.getByRole('tab', { name: 'Requests' }).click()],
      ['Close', () => openDialog(page).getByRole('button', { name: 'Close', exact: true }).first().click()],
      // In the text the editor keeps Escape to itself and nothing closes: ask from a button.
      ['Escape', () => section(page).getByRole('button', { name: 'Save notes' }).press('Escape')],
    ];
    for (const [name, go] of ways) {
      await go();
      await expect(leaving(page), name).toBeVisible();
      await leaving(page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(editorOf(page), name).toHaveText('Needs a mentor');
    }
    // Given up for the question that follows: a No there does not leave an unguarded draft behind.
    const giveUp = async () => {
      await page.locator('[data-lifecycle="archive"]').click();
      await leaving(page).getByRole('button', { name: 'Discard changes' }).click();
      await expect(question(page)).toContainText('Archive Noted');
      await answer(page, false);
      await expect(section(page).getByRole('button', { name: 'Add notes' })).toBeVisible();
      expect(await stored(page, a.path)).toBe('');
    };
    await giveUp();
    // As a full page it is the same form, and is still guarded.
    await edit(page);
    await page.keyboard.type('Needs a mentor');
    await page.getByRole('button', { name: 'Open as full page' }).click();
    await expect(page).toHaveURL(new RegExp(`/${a.id}`));
    await expect(editorOf(page)).toHaveText('Needs a mentor');
    await page.locator('[data-record-back]').click();
    await expect(leaving(page)).toBeVisible();
    await leaving(page).getByRole('button', { name: 'Keep editing' }).click();
    await giveUp();
  } finally {
    await a.end();
  }
});

test('an event as a full page still asks before notes being typed are lost', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const ev = await makeEvent(a.page);
  try {
    await a.page.goto(`/events?id=${ev.id}`);
    await edit(a.page);
    await a.page.keyboard.type('Bring badges');
    await a.page.getByRole('button', { name: 'Open as full page' }).click();
    await expect(a.page).toHaveURL(new RegExp(`/events/${ev.id}`));
    for (const go of [() => a.page.locator('[data-record-back]').click(), () => a.page.locator('[data-edit-event]').click(), async () => (await moreMenu(a.page, 'Delete event')).click()]) {
      await go();
      await expect(leaving(a.page)).toBeVisible();
      await leaving(a.page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(editorOf(a.page)).toHaveText('Bring badges');
    }
    await (await moreMenu(a.page, 'Delete event')).click();
    await leaving(a.page).getByRole('button', { name: 'Discard changes' }).click();
    await expect(a.page.locator('[data-delete-dialog]')).toContainText('Its guest list, reflections and notes go with it.');
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
  }
});

for (const [what, archived] of [['moved to another cohort', false], ['archived', true]] as const)
  test(`notes being typed stay when the list comes back without the project: ${what}`, async ({ browser }) => {
    const a = await onProject(browser);
    const { page } = a;
    try {
      // The list has one more page of activity, and by then a colleague has taken the project out of it.
      await page.route(/\/api\/buildspace-launchpad(\?|$)/, async (route) => {
        const older = new URL(route.request().url()).searchParams.has('activityCursor');
        const url = new URL(route.request().url());
        url.searchParams.delete('activityCursor');
        const list = await (await route.fetch({ url: url.href })).json();
        await route.fulfill({ json: { ...list, projects: older ? list.projects.filter((p: { id: string }) => p.id !== a.id) : list.projects, activityNextCursor: older ? null : 'older' } });
      });
      await page.goto(a.url);
      await edit(page);
      await page.keyboard.type('Half a thought');
      if (archived) expect((await page.request.post(`${a.api}/archive`)).ok()).toBe(true);
      await openDialog(page).getByRole('button', { name: 'Load older activity' }).click();
      await expect(openDialog(page)).toContainText('no longer in this list');
      await expect(editorOf(page)).toHaveText('Half a thought');
      await saveNotes(page);
      if (archived) {
        await expect(section(page).getByRole('alert')).toContainText('archived');
        await expect(editorOf(page)).toHaveText('Half a thought');
        return;
      }
      await expect.poll(() => stored(page, a.path)).toBe('Half a thought');
      // Nothing is unsaved any more: the panel follows the list.
      await expect(openDialog(page)).toContainText('This record could not be found');
    } finally {
      await a.end();
    }
  });

for (const [name, before, entry] of [
  ['empty notes', '', false],
  ['typed above older notes', 'Old line', false],
  ['and an entry from a colleague', '', true],
  ['above older notes, and an entry', 'Old line', true],
] as const)
  test(`typing on after a save whose answer is lost keeps one copy: ${name}`, async ({ browser }) => {
    const a = await officer(browser, 'coordinator');
    const b = await officer(browser, 'officer');
    const ev = await makeEvent(a.page);
    const path = `/api/events/${ev.id}/notes`;
    const { page } = a;
    try {
      if (before) expect((await b.page.request.put(path, { data: { body: before, base: '' } })).ok()).toBe(true);
      await page.goto(`/events?id=${ev.id}`);
      const editor = await edit(page);
      await move(page, 'ControlOrMeta+Home');
      await page.keyboard.type('Room is booked');
      if (before) await page.keyboard.press('Enter');
      const first = ['Room is booked', before].filter(Boolean).join('\n\n');
      await page.route(`**${path}`, async (route) => {
        if (route.request().method() === 'PUT') await route.fetch();
        await route.abort();
      });
      await saveNotes(page);
      await expect.poll(() => stored(b.page, path)).toBe(first);
      await expect(section(page).getByRole('alert')).toBeVisible();
      await editor.click();
      await move(page, 'ControlOrMeta+Home', 'End');
      await page.keyboard.type(' until nine');
      if (entry) await add(b.page, path, 'one', 'The room moved');
      const read = page.waitForResponse((r) => r.url().endsWith(path) && r.request().method() === 'GET');
      await page.unroute(`**${path}`);
      await read;
      if (entry) await expect(editor.locator('h3')).toHaveCount(1);
      await saveNotes(page);
      await expect(section(page)).toContainText('Notes saved.');
      expect(await stored(b.page, path)).toBe([entry && '### Discussed Jan 5, 2027\n\nThe room moved', 'Room is booked until nine', before].filter(Boolean).join('\n\n'));
    } finally {
      await page.request.delete(`/api/events/${ev.id}`);
      await a.ctx.close();
      await b.ctx.close();
    }
  });

test('saving notes while a CSV import runs keeps Close off until the import answers', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const ev = await makeEvent(a.page);
  const { page } = a;
  let refuse = () => {};
  const held = new Promise<void>((r) => (refuse = r));
  try {
    await page.route('**/api/events/import', async (route) => {
      await held;
      await route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The import stopped halfway.' } } });
    });
    await page.goto(`/events?id=${ev.id}`);
    await edit(page);
    await page.keyboard.type('Bring badges');
    const form = openDialog(page).locator('form.import-form');
    await form.locator('input[type="file"]').setInputFiles({ name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from('name,email\n') });
    await form.getByRole('button', { name: 'Import', exact: true }).click();
    const close = openDialog(page).getByRole('button', { name: 'Close', exact: true });
    await expect(form.getByRole('button', { name: 'Importing…' })).toBeVisible();
    await expect(close).toBeDisabled();
    await saveNotes(page);
    await expect(section(page)).toContainText('Notes saved.');
    await expect(form.getByRole('button', { name: 'Importing…' })).toBeVisible();
    await expect(close).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(form).toBeVisible();
    refuse();
    await expect(form.getByRole('alert')).toContainText('The import stopped halfway.');
    await expect(close).toBeEnabled();
  } finally {
    refuse();
    await page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
  }
});

test('an entry that arrives on another tab of the project shows when the officer comes back', async ({ browser }) => {
  const a = await onProject(browser, 'Before');
  const b = await officer(browser, 'officer');
  try {
    await a.page.goto(a.url);
    await expect(section(a.page)).toContainText('Before');
    await openDialog(a.page).getByRole('tab', { name: 'Add entry' }).click();
    await expect(openDialog(a.page).locator('[data-rich-text="body"]')).toHaveAttribute('data-state', 'ready');
    const heard = a.page.waitForResponse((r) => r.url().endsWith(a.path) && r.request().method() === 'GET');
    await add(b.page, a.path, 'one', 'The room moved');
    await heard;
    await openDialog(a.page).getByRole('tab', { name: 'Overview' }).click();
    await expect(section(a.page)).toContainText('The room moved');
    await expect(section(a.page).getByRole('button', { name: 'Edit notes' })).toBeVisible();
  } finally {
    await a.end();
    await b.ctx.close();
  }
});

test('a year of weekly entries: typing, live typing, undo and saving work, and little room is announced', async ({ browser }) => {
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const ev = await makeEvent(a.page);
  const path = `/api/events/${ev.id}/notes`;
  const year = Array.from({ length: 66 }, (_, i) => `### Discussed Jan ${(i % 28) + 1}\n\n- **Decided** ${i}: ${'the room, the budget and who brings what '.repeat(19).trim()}\n- [Source](https://example.org/thread/${i})`).join('\n\n');
  expect(year.length).toBeGreaterThan(56_000);
  expect(year.length).toBeLessThan(58_000);
  try {
    expect((await a.page.request.put(path, { data: { body: year, base: '' } })).ok()).toBe(true);
    await b.page.goto(`/events?id=${ev.id}`);
    await expect(section(b.page)).toContainText('Discussed Jan 1');
    await a.page.goto(`/events?id=${ev.id}`);
    const editor = await edit(a.page);
    await move(a.page, 'ControlOrMeta+Home', 'Enter', 'ArrowUp', 'Backspace'); // the heading that Enter left is plain text now
    const words = 'Everyone says the new room is better than the old one. ';
    const from = Date.now();
    await a.page.keyboard.type(words + words);
    const each = (Date.now() - from) / (2 * words.length);
    console.log(`notes of ${year.length} characters: ${each.toFixed(1)} ms for each key`);
    expect(each, 'ms for each key').toBeLessThan(100);
    // A colleague sees a draft this long, and undo still works on it.
    await expect(section(b.page)).toContainText('better than the old one. Everyone says');
    await a.page.keyboard.type('Oops');
    await expect(editor).toContainText('Oops');
    await expect(async () => {
      await a.page.keyboard.press('ControlOrMeta+z');
      await expect(editor).not.toContainText('Oops', { timeout: 200 });
    }).toPass();
    await a.page.keyboard.press('ControlOrMeta+Shift+z');
    await expect(editor).toContainText('Oops');
    await saveNotes(a.page);
    await expect(section(a.page)).toContainText('Notes saved.');
    const now = await stored(a.page, path);
    expect(now.endsWith(year)).toBe(true);

    const full = `${'x'.repeat(58_800)}`;
    expect((await b.page.request.put(path, { data: { body: full, base: now } })).ok()).toBe(true);
    await a.page.reload();
    await expect(section(a.page).locator('[data-notes-left]')).toContainText('Only 1,200 characters are left');
    const r = await b.page.request.post(`${path}/entries`, { data: { key: 'full', body: 'y'.repeat(1400) } });
    expect([r.status(), (await r.json()).error.code]).toEqual([409, 'notes_full']);
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});
