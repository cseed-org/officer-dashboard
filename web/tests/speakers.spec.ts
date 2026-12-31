import { expect, test, type Page } from '@playwright/test';
import { devLogin, escapeSaved, openDialog, overflow, question, settle, useTheme, watchErrors } from './helpers';
import { drawn } from './settings-helpers';

/**
 * External Contacts against the real API: an officer adds a contact, edits it, logs outreach
 * through the nested dialog (and comes back to the contact with focus restored), sees
 * "Last reached out by" follow the latest *dated* entry, filters the directory, keeps drafts
 * when a save fails, and deletes the contact. Each run creates contacts with a unique marker.
 */
/** The directory row for a contact (a table row on desktop, a list row on phones). */
const entry = (page: Page, name: string) =>
  page.locator('main [data-contact-row]').filter({ visible: true, hasText: name });

/** The page's Add contact button (the Add drawer's submit button has the same name). */
const addButton = (page: Page) => page.locator('.page-actions').getByRole('button', { name: 'Add contact', exact: true });

/** Switch the open contact drawer to one of its tabs. */
const tab = (page: Page, name: 'Overview' | 'Outreach') =>
  openDialog(page).getByRole('tab', { name: new RegExp('^' + name) }).click();
const history = (page: Page) => openDialog(page).getByRole('button', { name: /^History with us/ }).click();

/** Overview's Edit button opens the form. */
const edit = (page: Page) => page.locator('#contact').getByRole('button', { name: 'Edit', exact: true }).click();

async function deleteOpen(page: Page) {
  await page.locator('#contact').getByRole('button', { name: /^More actions for/ }).click();
  await page.getByRole('menuitem', { name: 'Delete contact' }).click();
  await question(page).getByRole('button', { name: 'Confirm delete contact and outreach history' }).click();
}

async function editContact(page: Page) {
  await edit(page);
  await expect(openDialog(page).getByRole('heading', { name: 'Edit contact', exact: true })).toBeFocused();
}

async function addContact(page: Page, c: { name: string; org?: string; types?: string[]; topics?: string; email?: string; spoken?: boolean }) {
  await addButton(page).click();
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Add contact' })).toBeFocused();
  await d.getByLabel('Name').fill(c.name);
  if (c.org) await d.getByLabel('Organization').fill(c.org);
  if (c.types) for (const type of ['Speaker', 'Mentor']) await d.getByRole('checkbox', { name: type, exact: true }).setChecked(c.types.includes(type));
  if (c.topics) await d.getByLabel('Topics').fill(c.topics);
  if (c.email) await d.getByLabel('Email').fill(c.email);
  if (c.spoken) {
    await d.getByRole('button', { name: /^History with us/ }).click();
    await d.getByLabel('Has spoken for CSEED before').check();
  }
  await d.getByRole('button', { name: 'Add contact' }).click();
  await expect(page).toHaveURL(/\/contacts\?person=/);
  await expect(openDialog(page).getByRole('heading', { level: 2, name: c.name })).toBeVisible();
}

test('M-141: contacts loads the event picker only when an editor opens', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'request-count regression runs once');
  await devLogin(page, 'officer');
  let eventReads = 0;
  page.on('request', (request) => {
    if (request.method() === 'GET' && new URL(request.url()).pathname === '/api/events') eventReads++;
  });
  await page.goto('/contacts');
  await settle(page);
  expect(eventReads, 'directory visit').toBe(0);
  const addRead = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/events');
  await addButton(page).click();
  expect((await addRead).ok()).toBe(true);
  expect(eventReads).toBe(1);
  await page.keyboard.press('Escape');

  const made = await page.request.post('/api/contacts', { data: { name: `Read only ${Date.now()}`, types: ['speaker'] } });
  const { contact } = await made.json();
  try {
    eventReads = 0;
    await page.goto(`/contacts?person=${contact.id}`);
    await settle(page);
    expect(eventReads, 'read-only deep link').toBe(0);
    const manageRead = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/events');
    await editContact(page);
    expect((await manageRead).ok()).toBe(true);
    expect(eventReads).toBe(1);
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('contacts: field-named validation error, error styling, add draft kept on close, detail heading focused after create', async ({ page }) => {
  const errors = watchErrors(page);
  const name = `Draft ${Date.now().toString(36)}`;
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  await settle(page);

  // The form rejects a whitespace-only name: the alert names the field.
  await addButton(page).click();
  let d = openDialog(page);
  await d.getByLabel('Name').fill('   ');
  await d.getByRole('button', { name: 'Add contact' }).click();
  const alert = d.getByRole('alert');
  await expect(alert).toContainText(/Name:/);
  await expect(alert).not.toHaveText('Validation failed');
  // Styled as an error, not body text.
  await expect(alert).toHaveClass(/field-error/);
  const [alertColor, bodyColor] = await Promise.all([
    alert.evaluate((el) => getComputedStyle(el).color),
    d.getByLabel('Name').evaluate((el) => getComputedStyle(el).color),
  ]);
  expect(alertColor).not.toBe(bodyColor);

  // Escape checks before discarding. Keep draft closes the editor and preserves the fields.
  await d.getByLabel('Name').fill(name);
  await d.getByLabel('Organization').fill('Draft Org');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'Keep editing' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(d.getByLabel('Organization')).toHaveValue('Draft Org');
  await d.getByRole('button', { name: 'Keep draft' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await addButton(page).click();
  d = openDialog(page);
  await expect(d.getByLabel('Name')).toHaveValue(name);
  await expect(d.getByLabel('Organization')).toHaveValue('Draft Org');

  // After a successful create the detail heading takes focus, and the next Add starts blank.
  await d.getByRole('button', { name: 'Add contact' }).click();
  await expect(page).toHaveURL(/\/contacts\?person=/);
  d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await addButton(page).click();
  await expect(openDialog(page).getByLabel('Name')).toHaveValue('');
  await page.keyboard.press('Escape');

  // Clean up.
  const row = entry(page, name);
  await row.getByRole('button', { name, exact: true }).click();
  d = openDialog(page);
  await deleteOpen(page);
  await expect(row).toHaveCount(0);
  expect(errors.filter((e) => !/\/api\/contacts → 400$/.test(e))).toEqual([]);
});

test('contacts: add, edit, nested outreach, latest outreach, filters, errors, delete', async ({ page }, info) => {
  const errors = watchErrors(page);
  const m = `qa${Date.now().toString(36)}`;
  const name = `Priya ${m}`;
  await page.clock.setFixedTime(new Date('2026-12-09T18:00:00Z'));
  await devLogin(page, 'officer');
  const { user } = await (await page.request.get('/api/me')).json();
  await page.goto('/contacts');
  await settle(page);
  expect(await overflow(page)).toEqual([]);

  // The required name stays focused until the form can save.
  await addButton(page).click();
  let d = openDialog(page);
  await d.getByRole('button', { name: 'Add contact' }).click();
  await expect(d.getByLabel('Name')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);

  await addContact(page, { name, org: 'North Shore', types: ['Speaker', 'Mentor'], topics: `Fundraising, ${m}-topic`, email: `priya.${m}@example.com`, spoken: true });
  await expect(openDialog(page).getByRole('status').filter({ hasText: 'Contact added.' })).toBeVisible();
  d = openDialog(page);
  // The message lines up with the header as a panel, a pop-up and a full page.
  for (const look of ['', 'is-popup', 'drawer--page']) {
    const [head, message] = await d.evaluate((el, look) => {
      if (look) el.classList.add(look);
      const sides = ['.person-hero', '.person-notice'].map((part) => {
        const box = el.querySelector(part)!;
        const [r, s] = [box.getBoundingClientRect(), getComputedStyle(box)];
        return [r.left + parseFloat(s.paddingLeft), r.right - parseFloat(s.paddingRight)];
      });
      if (look) el.classList.remove(look);
      return sides;
    }, look);
    expect(message, look || 'panel').toEqual(head);
  }
  await expect(d.locator('[data-person-stats]')).toContainText('Outreach logged');
  await tab(page, 'Outreach');
  await expect(d.getByText('No outreach yet.')).toBeVisible();
  await editContact(page);
  await d.getByRole('button', { name: /^History with us/ }).click();
  await expect(d.getByLabel('Has spoken for CSEED before')).toBeChecked();

  // Edit with a failing save: the error shows and the draft is kept, then the retry saves it.
  await d.getByLabel('Role').fill('Partner');
  await d.getByLabel('General notes').fill('Prefers a small Q&A.');
  await page.route('**/api/contacts/*', (r) => (r.request().method() === 'PATCH' ? r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }) : r.fallback()));
  await d.getByRole('button', { name: 'Save contact' }).click();
  await expect(d.getByRole('alert')).toBeVisible();
  await expect(d.getByLabel('Role')).toHaveValue('Partner');
  await expect(d.getByLabel('General notes')).toHaveText('Prefers a small Q&A.');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await d.getByRole('button', { name: 'Save contact' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
  await expect(d.getByRole('alert')).toHaveCount(0);

  // An unsaved edit survives the nested outreach round trip.
  await d.getByLabel('Organization').fill('North Shore Ventures');

  // Nested outreach: the contact drawer gives way to the outreach dialog; Escape returns to
  // the contact with focus on "Log outreach".
  await d.getByRole('button', { name: 'Log outreach' }).click();
  d = openDialog(page);
  await expect(page.locator('dialog[open]')).toHaveCount(1);
  await expect(d.getByRole('heading', { level: 2, name: 'Log outreach' })).toBeFocused();
  await expect(d.getByText(name)).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  await page.keyboard.press('Escape');
  d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Edit contact' })).toBeVisible();
  await expect(d.getByRole('button', { name: 'Log outreach' })).toBeFocused();
  await expect(d.getByLabel('Organization')).toHaveValue('North Shore Ventures');

  // The Close button does the same. Wait for the outreach heading first so dialog[open] is
  // not resolved against the parent drawer while it closes.
  await d.getByRole('button', { name: 'Log outreach' }).click();
  await expect(page.locator('#outreach-title')).toBeFocused();
  await openDialog(page).getByRole('button', { name: 'Close' }).click();
  d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Edit contact' })).toBeVisible();
  await expect(d.getByRole('button', { name: 'Log outreach' })).toBeFocused();

  // Outreach save fails: the error shows inside the outreach dialog and the note is kept.
  await d.getByRole('button', { name: 'Log outreach' }).click();
  d = openDialog(page);
  await d.getByLabel('When').fill('2026-10-30T10:00');
  await d.getByLabel('Channel', { exact: true }).selectOption('linkedin');
  await d.getByLabel('Outcome', { exact: true }).selectOption('interested');
  await d.getByLabel('Notes').fill('Follow up Nov 5');
  await page.route('**/api/contacts/*/outreach', (r) => r.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"unavailable"}' }));
  await d.getByRole('button', { name: 'Save outreach' }).click();
  await expect(d.getByRole('alert')).toBeVisible();
  await expect(d.getByLabel('Notes')).toHaveText('Follow up Nov 5');
  await expect(d.getByLabel('Channel', { exact: true })).toHaveValue('linkedin');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await d.getByRole('button', { name: 'Save outreach' }).click();
  d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Edit contact' })).toBeVisible();
  await expect(d.getByRole('button', { name: 'Log outreach' })).toBeFocused();
  await expect(d.getByLabel('Organization')).toHaveValue('North Shore Ventures');

  // An older entry logged later does not replace "Last reached out by".
  await d.getByRole('button', { name: 'Log outreach' }).click();
  d = openDialog(page);
  await d.getByLabel('When').fill('2026-10-01T09:00');
  await d.getByLabel('Channel', { exact: true }).selectOption('email');
  await d.getByLabel('Outcome', { exact: true }).selectOption('awaiting_reply');
  await d.getByRole('button', { name: 'Save outreach' }).click();
  d = openDialog(page);
  await d.getByRole('button', { name: 'Save contact' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
  await escapeSaved(page, '#contact-edit');
  await expect(d.getByRole('heading', { level: 2, name })).toBeVisible();
  await tab(page, 'Outreach');
  await expect(d.locator('.timeline li')).toHaveCount(2);
  await expect(d.locator('.timeline')).toContainText('LinkedIn · Interested');
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/contacts$/);
  const row = entry(page, name);
  await expect(row).toContainText(new RegExp(`${user.name.split(' ')[0]}(?: \\p{L}\\.)?, Oct 30 · Interested`, 'u'));
  // The cell is short; the full name and the year are in its title.
  await expect(row.locator(`td[title="${user.name} · Oct 30, 2026 · LinkedIn · Interested"]`)).toBeAttached();
  await expect(row).toContainText('North Shore Ventures');
  await expect(row).toContainText('Has spoken'); // ticked, with no past event linked

  // Filters: a mentor with another topic, then type/topic/search narrowing.
  const mentor = `Sofia ${m}`;
  await addContact(page, { name: mentor, types: ['Mentor'], topics: `Climate ${m}` });
  await page.keyboard.press('Escape');
  await page.getByLabel('Find a contact').fill(m);
  await expect(entry(page, name)).toHaveCount(1);
  await expect(entry(page, mentor)).toHaveCount(1);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Filters', exact: true }).click();
  await page.getByLabel('Speaking history').selectOption('true');
  await expect(entry(page, name)).toHaveCount(1);
  await expect(entry(page, mentor)).toHaveCount(0);
  await page.getByLabel('Speaking history').selectOption('false');
  await expect(entry(page, name)).toHaveCount(0);
  await expect(entry(page, mentor)).toHaveCount(1);
  await expect(entry(page, mentor)).toContainText('None yet');
  await page.getByLabel('Speaking history').selectOption('');
  await page.getByRole('tab', { name: /^Speaker/ }).click();
  await expect(entry(page, name)).toHaveCount(1); // also a mentor
  await expect(entry(page, mentor)).toHaveCount(0);
  await page.getByRole('tab', { name: /^Everyone/ }).click();
  await page.getByLabel('Topic', { exact: true }).selectOption(`Climate ${m}`);
  await expect(entry(page, name)).toHaveCount(0);
  await expect(entry(page, mentor)).toHaveCount(1);
  expect(await overflow(page)).toEqual([]);
  await page.getByLabel('Find a contact').fill(`${m}-nobody`);
  await expect(page.getByText('No contacts match.')).toBeVisible();
  await page.locator('#contact-filters').getByRole('button', { name: 'Clear filters' }).click();
  await expect(page.getByLabel('Find a contact')).toHaveValue('');
  await expect(entry(page, name)).toHaveCount(1);
  await page.getByLabel('Find a contact').fill(m);

  // Delete both (two-step confirm).
  for (const n of [name, mentor]) {
    await entry(page, n).getByRole('button', { name: n, exact: true }).click();
    d = openDialog(page);
    await expect(d.getByRole('heading', { level: 2, name: n })).toBeVisible();
    const fact = (label: string) => d.locator('.person-facts > div').filter({ has: page.getByText(label, { exact: true }) }).locator('dd');
    await expect(fact('Has spoken for us')).toHaveText(n === mentor ? 'Not yet' : 'Yes');
    if (n === name) await expect(fact('Last reached out by')).toHaveText(`${user.name} · Oct 30, 2026`);
    await deleteOpen(page);
    await expect(openDialog(page)).toHaveCount(0);
    await expect(entry(page, n)).toHaveCount(0);
  }

  expect(errors.filter((e) => !/→ 50[03]$/.test(e))).toEqual([]);
});

test('contacts: two officers with one first name are told apart by the last one', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-12-09T18:00:00Z'));
  await devLogin(page, 'officer');
  const { user } = await (await page.request.get('/api/me')).json();
  const [firstName, ...surname] = (user.name as string).split(' ');
  await page.route('**/api/officers', async (route) => {
    const response = await route.fetch();
    const data = await response.json();
    const original = data.officers.find((officer: { name: string }) => officer.name === user.name);
    data.officers.push({ ...original, id: 'duplicate-first-name', name: `${firstName} Example` });
    await route.fulfill({ response, json: data });
  });
  const name = `Same name ${Date.now().toString(36)}`;
  const { contact } = await (await page.request.post('/api/contacts', { data: { name, types: ['speaker'] } })).json();
  try {
    const logged = await page.request.post(`/api/contacts/${contact.id}/outreach`, { data: { date: '2026-10-30T10:00:00-07:00', channel: 'linkedin', outcome: 'interested' } });
    expect(logged.ok()).toBe(true);
    await page.goto('/contacts');
    await settle(page);
    await expect(entry(page, name)).toContainText(`${firstName} ${surname.at(-1)![0]}., Oct 30 · Interested`);
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('contacts: a contact that loads late does not pull the focus back to its heading', async ({ page }) => {
  await devLogin(page, 'officer');
  const { contact } = await (await page.request.post('/api/contacts', { data: { name: `Late ${Date.now().toString(36)}`, types: ['speaker'] } })).json();
  try {
    let answer = () => {};
    const held = new Promise<void>((done) => (answer = done));
    await page.route(`**/api/contacts/${contact.id}`, async (route) => {
      await held;
      await route.fallback();
    });
    await page.goto(`/contacts?person=${contact.id}`);
    const d = openDialog(page);
    await expect(d.locator('#contact-title')).toBeFocused();
    const close = d.getByRole('button', { name: 'Close', exact: true });
    await close.focus();
    answer();
    await expect(d.locator('[data-person-stats]')).toContainText('Outreach logged');
    await drawn(page);
    await expect(close).toBeFocused();
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('contacts: the list, the edit form and the outreach form fit in dark', async ({ page }) => {
  await useTheme(page, 'dark');
  await devLogin(page, 'officer');
  const { contact } = await (await page.request.post('/api/contacts', { data: { name: `Dark ${Date.now().toString(36)}`, types: ['speaker', 'mentor'] } })).json();
  try {
    await page.goto('/contacts');
    await settle(page);
    expect(await overflow(page)).toEqual([]);
    await page.goto(`/contacts?person=${contact.id}`);
    await editContact(page);
    expect(await overflow(page)).toEqual([]);
    await openDialog(page).getByRole('button', { name: 'Log outreach' }).click();
    await expect(page.locator('#outreach-title')).toBeFocused();
    expect(await overflow(page)).toEqual([]);
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('contacts: Has spoken for CSEED before is saved both ways', async ({ page }) => {
  await devLogin(page, 'officer');
  const response = await page.request.post('/api/contacts', { data: { name: 'Has spoken', types: ['speaker'] } });
  const { contact } = await response.json();
  await page.goto(`/contacts?person=${contact.id}`);
  await editContact(page);
  await history(page);
  await expect(openDialog(page).getByLabel('Has spoken for CSEED before')).not.toBeChecked();
  await openDialog(page).getByLabel('Has spoken for CSEED before').check();
  await openDialog(page).getByRole('button', { name: 'Save contact', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
  await page.reload();
  await editContact(page);
  await history(page);
  await expect(openDialog(page).getByLabel('Has spoken for CSEED before')).toBeChecked();
  await openDialog(page).getByLabel('Has spoken for CSEED before').uncheck();
  await openDialog(page).getByRole('button', { name: 'Save contact', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
  await page.reload();
  await editContact(page);
  await history(page);
  await expect(openDialog(page).getByLabel('Has spoken for CSEED before')).not.toBeChecked();
  await page.request.delete(`/api/contacts/${contact.id}`);
});

test('contacts: marking a contact as club support tags it, filters it and lists it under Officers', async ({ page }) => {
  const name = `Support ${Date.now().toString(36)}`;
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  await settle(page);
  await addButton(page).click();
  let d = openDialog(page);
  await d.getByLabel('Name').fill(name);
  await d.getByRole('checkbox', { name: 'Club Support' }).check();
  await d.getByRole('button', { name: 'Add contact' }).click();
  await expect(page).toHaveURL(/\/contacts\?person=/);
  const id = new URL(page.url()).searchParams.get('person')!;
  try {
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name })).toBeVisible();
    await escapeSaved(page, '#contact');
    await entry(page, name).getByRole('button', { name, exact: true }).click();
    await expect(openDialog(page).getByText('Club Support', { exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await page.getByRole('tab', { name: /^Club Support/ }).click();
    await expect(entry(page, name)).toHaveCount(1);
    await expect(page.locator('main [data-contact-row]').filter({ visible: true })).not.toHaveCount(0);
    await page.goto('/officers');
    await settle(page);
    await expect(page.locator('[data-section="club-support"]')).toContainText(name);
    // Un-tagging removes it from Officers.
    await page.goto(`/contacts?id=${id}`);
    d = openDialog(page);
    await editContact(page);
    await d.getByRole('checkbox', { name: 'Club Support' }).uncheck();
    await d.getByRole('button', { name: 'Save contact' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await page.goto('/officers');
    await settle(page);
    await expect(page.locator('[data-section="club-support"]')).not.toContainText(name);
  } finally {
    await page.request.delete(`/api/contacts/${id}`);
  }
});
