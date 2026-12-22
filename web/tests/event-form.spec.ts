import { expect, test, type Page } from '@playwright/test';
import { devLogin, fillWhen, isPhone, openDialog, openFold, overflow, settle, watchErrors } from './helpers';

/** The event form (Tidy): the essentials first, the rest folded away, and the line handle. */
const editor = (page: Page) => page.locator('dialog#editor');

async function make(page: Page, data: Record<string, unknown> = {}) {
  const r = await page.request.post('/api/events', {
    data: { name: `E2E form ${Date.now().toString(36)}`, hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00', ...data },
  });
  expect(r.ok(), `POST /api/events → ${r.status()}`).toBe(true);
  return (await r.json()).event as { id: string; name: string };
}
const read = async (page: Page, id: string) => (await (await page.request.get(`/api/events/${id}`)).json()).event;
const remove = (page: Page, id: string) => page.request.delete(`/api/events/${id}`);
async function edit(page: Page, id: string) {
  await page.goto(`/events?edit=${id}`);
  await settle(page);
  await expect(editor(page).getByLabel('Event name')).toBeVisible();
  // The text editor loads after the form.
  await expect(editor(page).locator('.rt-doc')).toHaveAttribute('contenteditable', 'true');
}

test('the essentials come first and the sections start folded, saying what is inside', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?new=1');
  await settle(page);
  const form = editor(page);
  await expect(form.getByLabel('Event name')).toBeVisible();
  const order = await form.locator('.drawer-body').evaluate((body) =>
    ['#ev-name', '#ev-date', '#ev-starts', '#ev-ends', '#ev-tentative', '#ev-location', '#ev-host', '#ev-teams', '#fold-details', '#fold-budget', '#fold-design', '#ev-description'].map((s) => {
      const el = body.querySelector(s);
      if (!el) return `${s} missing`;
      const all = [...body.querySelectorAll('*')];
      return all.indexOf(el);
    }),
  );
  expect(order.filter((x) => typeof x === 'string')).toEqual([]);
  expect(order).toEqual([...order].sort((a, b) => Number(a) - Number(b)));

  for (const name of [/^Details/, /^Budget/, /^Design request/]) await expect(form.getByRole('button', { name })).toHaveAttribute('aria-expanded', 'false');
  await expect(form.getByLabel('Capacity')).toBeHidden();
  // A closed section is out of the tab order.
  await form.getByRole('button', { name: /^Details/ }).focus();
  await page.keyboard.press('Tab');
  await expect(form.getByRole('button', { name: /^Budget/ })).toBeFocused();

  await openFold(form, /^Details/);
  await form.getByLabel('Capacity').fill('80');
  await form.getByRole('button', { name: /^Details/ }).click();
  await expect(form.getByRole('button', { name: /^Details/ })).toHaveAccessibleName(/80 people/);
  await expect(form.getByLabel('Capacity')).toBeHidden();
  await openFold(form, /^Design request/);
  await form.getByLabel('Needs design').uncheck();
  await expect(form.getByRole('button', { name: /^Design request/ })).toHaveAccessibleName(/Not needed/);
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('a section with a mistake opens itself and the first mistake takes focus', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events?new=1');
  await settle(page);
  const form = editor(page);
  await openFold(form, /^Details/);
  await form.getByLabel('Capacity').fill('0');
  await form.getByRole('button', { name: /^Details/ }).click();
  await form.getByRole('button', { name: 'Save draft' }).click();
  await expect(form.getByText('Give the event a name.')).toBeVisible();
  await expect(form.getByLabel('Event name')).toBeFocused();
  await expect(form.getByText('Capacity is between 1 and 100,000.')).toBeVisible();

  await form.getByLabel('Event name').fill('Only the capacity is wrong');
  await fillWhen(form, '2027-03-11', '18:00');
  await form.locator('#ev-teams').getByLabel('Events').check();
  await form.getByRole('button', { name: /^Details/ }).click();
  await form.getByRole('button', { name: 'Save draft' }).click();
  await expect(form.getByLabel('Capacity')).toBeFocused();
});

test('an end before the start is the next day; another day has its own date', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events?new=1');
  await settle(page);
  const form = editor(page);
  let id = '';
  try {
    await form.getByLabel('Event name').fill(`E2E late ${Date.now().toString(36)}`);
    await fillWhen(form, '2027-03-12', '21:00', '00:30');
    await expect(form.getByText('Ends the next day, Mar 13')).toBeVisible();
    await form.locator('#ev-teams').getByLabel('Events').check();
    await form.getByRole('button', { name: 'Save draft' }).click();
    await expect(form.locator('#ev-saved')).toContainText('Draft saved');
    id = new URL(page.url()).searchParams.get('edit')!;
    expect(new Date((await read(page, id)).endsAt).toISOString()).toBe('2027-03-13T08:30:00.000Z');
    // It reads back as a next-day end, with no extra field.
    await expect(form.getByLabel('Ends', { exact: true })).toHaveValue('00:30');
    await expect(form.getByLabel('End date')).toHaveCount(0);

    await form.getByLabel('Ends on another day').check();
    await form.getByLabel('End date').fill('2027-03-10');
    await form.getByRole('button', { name: 'Save changes' }).click();
    await expect(form.getByText('The event ends before it starts.')).toBeVisible();
    await form.getByLabel('End date').fill('2027-03-14');
    await form.getByLabel('Ends', { exact: true }).fill('12:00');
    await form.getByRole('button', { name: 'Save changes' }).click();
    await expect(form.locator('#ev-saved')).toContainText('Changes saved');
    expect(new Date((await read(page, id)).endsAt).toISOString()).toBe('2027-03-14T19:00:00.000Z');
    await edit(page, id);
    await expect(form.getByLabel('End date')).toHaveValue('2027-03-14');
  } finally {
    if (id) await remove(page, id);
  }
});

test('Budget shows the event’s requests and their total, and starts a new one for it', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?new=1');
  await settle(page);
  await openFold(editor(page), /^Budget/);
  await expect(editor(page).locator('#fold-budget').getByText('Save the event first')).toBeVisible();
  await expect(editor(page).getByRole('link', { name: 'New request' })).toHaveCount(0);

  // A seeded event with purchase requests.
  const all = (await (await page.request.get('/api/requests?scope=all&limit=100')).json()).items as { eventId: string | null }[];
  const eventId = all.find((r) => r.eventId)!.eventId!;
  const detail = await (await page.request.get(`/api/events/${eventId}`)).json();
  const counted = (detail.requests as { totalCents: number; status: string }[]).filter((r) => r.status !== 'denied' && r.status !== 'cancelled');
  const total = `$${(counted.reduce((n, r) => n + r.totalCents, 0) / 100).toLocaleString('en-US', { minimumFractionDigits: 2 })}`;
  await edit(page, eventId);
  const section = editor(page).getByRole('button', { name: /^Budget/ });
  await expect(section).toContainText(total);
  await section.click();
  await expect(editor(page).locator('[data-event-request]')).toHaveCount(detail.requests.length);
  await expect(editor(page).locator('[data-budget-total]')).toContainText(total);

  // Leaving with changes asks; discarding carries on to the request form with this event chosen.
  await editor(page).getByLabel('Location').fill('Somewhere new');
  await editor(page).getByRole('link', { name: 'New request' }).click();
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  await ask.getByRole('button', { name: 'Keep editing' }).click();
  await expect(editor(page).getByLabel('Location')).toHaveValue('Somewhere new');
  await editor(page).getByRole('link', { name: 'New request' }).click();
  await ask.getByRole('button', { name: 'Discard changes' }).click();
  await expect(page).toHaveURL(new RegExp(`/finance\\?new=1&eventId=${eventId}$`));
  await settle(page);
  await expect(openDialog(page).getByLabel(/event/i).first()).toHaveValue(eventId);
  expect(errors).toEqual([]);
});

test('Design request links to the event’s request, or to the form that makes one', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  let requestId = '';
  try {
    await edit(page, ev.id);
    await openFold(editor(page), /^Design request/);
    await expect(editor(page).locator('#fold-design').getByRole('link', { name: 'Request design' })).toHaveAttribute('href', `/design?new=1&eventId=${ev.id}`);
    const made = await page.request.post('/api/design-requests', { data: { title: 'Poster for the form test', type: 'poster', brief: 'A poster.', eventId: ev.id } });
    expect(made.ok(), `POST /api/design-requests → ${made.status()}`).toBe(true);
    requestId = (await made.json()).request.id;
    await edit(page, ev.id);
    await openFold(editor(page), /^Design request/);
    await expect(editor(page).locator('#fold-design').getByRole('link', { name: /Poster for the form test/ })).toHaveAttribute('href', `/design?id=${requestId}`);
  } finally {
    if (requestId) await page.request.delete(`/api/design-requests/${requestId}`);
    await remove(page, ev.id);
  }
});

test('a saved event keeps its other actions in the More menu', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
    const more = editor(page).getByRole('button', { name: 'More actions' });
    await more.click();
    await expect(page.getByRole('menuitem')).toHaveText(['Open event', 'Open handoff kit', 'Request design', 'Delete event']);
    await page.keyboard.press('Escape');
    await expect(more).toBeFocused();
    await expect(editor(page)).toBeVisible();
    await more.click();
    await page.getByRole('menuitem', { name: 'Delete event' }).click();
    await page.locator('[data-confirm-delete]').click();
    await expect(page.locator('#delete-note')).toBeVisible();
    expect((await page.request.get(`/api/events/${ev.id}`)).status()).toBe(404);
  } finally {
    await remove(page, ev.id);
  }
});

const THREE = 'First line\n\nSecond line\n\nThird line';
const lines = (page: Page) => editor(page).locator('.rt-doc').evaluate((d) => [...d.children].map((c) => `${c.tagName.toLowerCase()}:${c.textContent}`));
const grip = (page: Page) => editor(page).getByRole('button', { name: 'Line options' });

test('the line handle: a menu to move, copy, change or delete a line, and Alt+arrows', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: THREE });
  try {
    await edit(page, ev.id);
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
    expect((await read(page, ev.id)).description).toBe('## First line\n\nSecond line\n\nThird line');
    expect(errors).toEqual([]);
  } finally {
    await remove(page, ev.id);
  }
});

test('the line menu follows its handle when the form scrolls or the window changes, and closes once the handle is out of view', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: Array.from({ length: 70 }, (_, i) => `Line number ${i + 1}`).join('\n\n') });
  try {
    await edit(page, ev.id);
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
    await remove(page, ev.id);
  }
});

test('dragging the handle moves a line, and a list item keeps its list', async ({ page }) => {
  test.skip(isPhone(page), 'Dragging is checked with a mouse.');
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: 'Intro\n\n- one\n- two\n- three\n\nOutro' });
  try {
    await edit(page, ev.id);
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
    await remove(page, ev.id);
  }
});

test('"Changes saved." shows only while nothing is unsaved', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
    const note = editor(page).locator('#ev-saved');
    const place = editor(page).getByLabel('Location');
    await place.fill('Hall A');
    await editor(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(note).toContainText('Changes saved.');
    await place.fill('Hall B');
    await expect(note).not.toContainText('Changes saved.');
    // A failure stays until the next save.
    await page.route(`**/api/events/${ev.id}`, (r) => (r.request().method() === 'PATCH' ? r.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'Try again soon.' } } }) : r.fallback()));
    await editor(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(note).toHaveClass(/notice--negative/);
    await place.fill('Hall C');
    await expect(note).toHaveClass(/notice--negative/);
  } finally {
    await remove(page, ev.id);
  }
});

test('the status is named on the closed Details line, and the footer leads to it', async ({ page }) => {
  await devLogin(page, 'coordinator');
  // Not on Luma: publishing is choosing the status here.
  const ev = await make(page, { capacity: 80, noLuma: true });
  try {
    await edit(page, ev.id);
    const details = editor(page).getByRole('button', { name: /^Details/ });
    await expect(details).toContainText('Draft, 80 people');
    await expect(details).toHaveAttribute('aria-expanded', 'false');
    const lead = editor(page).locator('#ev-saved').getByRole('button', { name: 'Show status' });
    if (isPhone(page)) {
      // Phones have no note beside the buttons; the line above says it.
      await expect(lead).toBeHidden();
      await details.click();
    } else {
      await lead.click();
      await expect(details).toHaveAttribute('aria-expanded', 'true');
      await expect(editor(page).getByLabel('Status')).toBeFocused();
    }
    await editor(page).getByLabel('Status').selectOption('published');
    await expect(details).toContainText('Published, 80 people');
  } finally {
    await remove(page, ev.id);
  }
});

test('a draft that goes to Luma leads from the footer to its handoff kit, not to the status', async ({ page }) => {
  test.skip(isPhone(page), 'Phones have no note beside the buttons; the menu has the kit.');
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
    const note = editor(page).locator('#ev-saved');
    await expect(note).toContainText('Draft. Only saved here until you publish in Luma.');
    await expect(note.getByRole('button')).toHaveText('Open handoff kit');
    await note.getByRole('button').click();
    await expect(page.locator('dialog#handoff')).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`kit=${ev.id}`));
  } finally {
    await remove(page, ev.id);
  }
});

test('dragged as narrow as it goes at the side, the form keeps its dates inside', async ({ page }) => {
  test.skip(test.info().project.name !== 'desktop', 'only a wide screen has the side view');
  await page.addInitScript(() => {
    localStorage.setItem('cseed-record-view', 'side');
    localStorage.setItem('cseed-drawer-w:editor', '380');
  });
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
    const box = (await editor(page).boundingBox())!;
    expect(box.width).toBeLessThan(420);
    const at = async (name: string) => (await editor(page).getByLabel(name, { exact: true }).boundingBox())!;
    const [date, starts, ends] = [await at('Date'), await at('Starts'), await at('Ends')];
    for (const b of [date, starts, ends]) expect(b.x + b.width).toBeLessThanOrEqual(box.x + box.width - 16);
    expect(starts.y).toBeGreaterThan(date.y + date.height);
    expect(ends.y).toBe(starts.y);
    expect(await editor(page).locator('.drawer-body').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  } finally {
    await remove(page, ev.id);
  }
});

test('in the notes, the link keys link the selected text and do not open search', async ({ page }) => {
  test.skip(test.info().project.name !== 'desktop', 'a keyboard shortcut');
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: 'Snacks' });
  try {
    await edit(page, ev.id);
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
    await remove(page, ev.id);
  }
});

test('a pasted table becomes a line per row, with its cells apart', async ({ page }) => {
  test.skip(test.info().project.name !== 'desktop', 'the same code at every size');
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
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
    await remove(page, ev.id);
  }
});

test('on a phone the whole line menu shows without scrolling', async ({ page }) => {
  test.skip(!isPhone(page), 'Phones only.');
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: 'One\n\nTwo\n\nThree' });
  try {
    await edit(page, ev.id);
    await editor(page).locator('.rt-doc p').nth(1).click();
    await grip(page).click();
    const menu = page.getByRole('menu', { name: 'Line options' });
    await expect(menu).toBeVisible();
    for (const name of ['Quote', 'Code']) await expect(menu.getByRole('menuitem', { name: new RegExp(`^${name}`) })).toBeInViewport({ ratio: 1 });
    expect(await menu.evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
  } finally {
    await remove(page, ev.id);
  }
});

test('while a first save runs the form neither closes nor takes typing that would be lost', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  const form = editor(page);
  await form.getByLabel('Event name').fill(`E2E first save ${Date.now().toString(36)}`);
  await fillWhen(form, '2027-03-12', '18:00', '20:00');
  await form.locator('#ev-teams').getByLabel('Events').check();
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/events', async (r) => {
    if (r.request().method() === 'POST') await held;
    await r.fallback();
  });
  let id = '';
  try {
    await form.getByRole('button', { name: 'Save draft' }).click();
    await expect(form.getByRole('button', { name: 'Saving…' })).toBeVisible();
    await expect(form.locator('.drawer-body')).toHaveAttribute('inert', '');
    await expect(form.getByRole('button', { name: 'Close', exact: true })).toBeDisabled();
    await expect(form.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await page.goBack();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    await expect(form).toBeVisible();
    await expect(page).toHaveURL(/[?&]new=1/);
    release();
    await expect(form.locator('#ev-saved')).toContainText('Draft saved');
    id = new URL(page.url()).searchParams.get('edit')!;
    expect(id).toBeTruthy();
    await expect(form.locator('.drawer-body')).not.toHaveAttribute('inert');
    await form.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(form).toBeHidden();
  } finally {
    release();
    if (id) await remove(page, id);
  }
});

test('a failed reload after a save keeps the form and what was typed since', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  try {
    await edit(page, ev.id);
    let release = () => {};
    const held = new Promise<void>((r) => (release = r));
    let reloads = 0;
    await page.route(`**/api/events/${ev.id}`, async (r) => {
      if (r.request().method() !== 'GET') return r.fallback();
      reloads++;
      await held;
      await r.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'Try again soon.' } } });
    });
    await editor(page).getByLabel('Location').fill('Hall A');
    await editor(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(editor(page).locator('#ev-saved')).toContainText('Changes saved.');
    await editor(page).getByLabel('Location').fill('Typed after the save');
    await expect.poll(() => reloads).toBeGreaterThan(0);
    const failed = page.waitForResponse((r) => r.url().endsWith(`/api/events/${ev.id}`) && r.status() === 503);
    release();
    await failed;
    await page.evaluate(() => new Promise((r) => setTimeout(r, 200)));
    await expect(editor(page).getByLabel('Location')).toHaveValue('Typed after the save');
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await editor(page).getByRole('button', { name: 'Save changes' }).click();
    await expect.poll(async () => (await read(page, ev.id)).location).toBe('Typed after the save');
  } finally {
    await remove(page, ev.id);
  }
});

test('deleting an event with unsaved changes asks only whether to delete it', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page);
  await edit(page, ev.id);
  await editor(page).getByLabel('Location').fill('Not saved');
  await editor(page).getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Delete event' }).click();
  await page.locator('[data-confirm-delete]').click();
  await expect(page.locator('#delete-note')).toBeVisible();
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
  await expect(editor(page)).toBeHidden();
});

test('a line action is one step to undo', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ev = await make(page, { description: THREE });
  try {
    await edit(page, ev.id);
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
    await remove(page, ev.id);
  }
});
