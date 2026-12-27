import { expect, test, type Page } from '@playwright/test';
import { makeEvent, officer, openDialog, watchErrors } from './helpers';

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
