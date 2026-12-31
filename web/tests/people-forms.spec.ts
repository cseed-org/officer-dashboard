import { expect, test, type Locator, type Page, type Route } from '@playwright/test';
import { devLogin, discordId, keepDesignDraft, openDialog, question, settle } from './helpers';

/**
 * The forms on Officers and External Contacts never lose typed text unasked: not to a search
 * result, not to Back, and not while the save that creates the record is running. Also here:
 * what the sign-in notice says, and where a phone finds the rest of it.
 */
const ask = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });
const addButton = (page: Page) => page.locator('.page-actions').getByRole('button', { name: 'Add contact', exact: true });
// A press on a panel still sliding in can land beside the button it was meant for.
test.use({ contextOptions: { reducedMotion: 'reduce' } });
const unique = (prefix: string) => `${prefix} ${Date.now().toString(36)}${Math.floor(Math.random() * 1e4)}`;

/** Ctrl+K, the record's name, and its result. */
async function jumpTo(page: Page, name: string) {
  await page.keyboard.press('Control+k');
  await page.locator('.palette-input').fill(name);
  await page.locator('.palette').getByRole('option').filter({ hasText: name }).first().click();
}

async function makeContact(page: Page, name: string, data: Record<string, unknown> = {}) {
  const r = await page.request.post('/api/contacts', { data: { name, types: ['speaker'], ...data } });
  expect(r.ok()).toBe(true);
  return (await r.json()).contact as { id: string; name: string };
}
const removeContact = (page: Page, id: string) => page.request.delete(`/api/contacts/${id}`);
const contactsNamed = async (page: Page, name: string) =>
  ((await (await page.request.get('/api/contacts')).json()).items as { id: string; name: string }[]).filter((c) => c.name === name);

/** Holds the next request to `url` with `method`; `release` lets it through. */
async function holdRequest(page: Page, url: string, method: string) {
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  let count = 0;
  await page.route(url, async (route: Route) => {
    if (route.request().method() !== method) return route.fallback();
    count++;
    await held;
    await route.fallback();
  });
  return { release: () => release(), count: () => count };
}

test('adding a contact, then a search result: asks first, and never copies the other contact', async ({ page }) => {
  await devLogin(page, 'officer');
  const other = await makeContact(page, unique('Other'), { org: 'Other Org' });
  const name = unique('Typed');
  try {
    await page.goto('/contacts');
    await settle(page);
    await addButton(page).click();
    const form = page.locator('#contact-new');
    await form.getByLabel('Name').fill(name);
    await form.getByLabel('Organization').fill('Typed Org');

    await jumpTo(page, other.name);
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(form.getByLabel('Name')).toHaveValue(name);
    await expect(form.getByLabel('Organization')).toHaveValue('Typed Org');

    // Back asks too, and keeps the form.
    await page.goBack();
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(form.getByLabel('Name')).toHaveValue(name);

    // Discard goes where the person was going, and what they threw away stays gone.
    await jumpTo(page, other.name);
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: other.name })).toBeVisible();
    await expect(page.locator('dialog[open]')).toHaveCount(1);
    await page.keyboard.press('Escape');
    await addButton(page).click();
    await expect(form.getByLabel('Name')).toHaveValue('');
    expect(await contactsNamed(page, other.name)).toHaveLength(1);
  } finally {
    await removeContact(page, other.id);
  }
});

test('Keep draft keeps the typed contact while others are opened, and after a reload', async ({ page }) => {
  await devLogin(page, 'officer');
  const other = await makeContact(page, unique('Other'));
  const name = unique('Kept');
  try {
    await page.goto('/contacts');
    await settle(page);
    await addButton(page).click();
    const form = page.locator('#contact-new');
    await form.getByLabel('Name').fill(name);
    await form.getByRole('button', { name: 'Keep draft' }).click();
    await expect(openDialog(page)).toHaveCount(0);
    await expect(addButton(page)).toBeFocused();

    await jumpTo(page, other.name);
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: other.name })).toBeVisible();
    await page.reload();
    await settle(page);
    await page.keyboard.press('Escape');
    await addButton(page).click();
    await expect(form.getByLabel('Name')).toHaveValue(name);

    // Closing without changing anything more still has text to lose, so it asks.
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(openDialog(page)).toHaveCount(0);
    await expect(page).toHaveURL(/\/contacts$/);
    await page.reload();
    await settle(page);
    await addButton(page).click();
    await expect(form.getByLabel('Name')).toHaveValue('');
  } finally {
    await removeContact(page, other.id);
  }
});

test('while a new contact saves, Escape, Back and a search result wait for it, and one contact is made', async ({ page }) => {
  await devLogin(page, 'officer');
  const other = await makeContact(page, unique('Other'));
  const name = unique('Saving');
  try {
    await page.goto('/contacts');
    await settle(page);
    await addButton(page).click();
    const form = page.locator('#contact-new');
    await form.getByLabel('Name').fill(name);
    const post = await holdRequest(page, '**/api/contacts', 'POST');
    await form.getByRole('button', { name: 'Add contact' }).click();
    await expect.poll(post.count).toBe(1);
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await page.goBack();
    await jumpTo(page, other.name);
    await expect(ask(page)).toHaveCount(0);
    await expect(form).toBeVisible();
    post.release();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name })).toBeVisible();
    expect(await contactsNamed(page, name)).toHaveLength(1);
  } finally {
    await removeContact(page, other.id);
    for (const c of await contactsNamed(page, name)) await removeContact(page, c.id);
  }
});

test('outreach notes, and contact edits waiting under them, are not lost to a search result', async ({ page }) => {
  await devLogin(page, 'officer');
  const here = await makeContact(page, unique('Here'));
  const other = await makeContact(page, unique('Other'));
  try {
    await page.goto('/contacts');
    await settle(page);
    await page.locator(`[data-contact-row="${here.id}"] .person-name`).click();
    await page.locator('#contact [data-person-action="log-outreach"]').click();
    const log = page.locator('#outreach');
    await log.getByLabel('Notes').fill('Asked about March.');
    // From the list, not the notes: the notes editor keeps Escape for itself.
    const escape = () => log.getByLabel('Channel', { exact: true }).press('Escape');
    for (const leave of [escape, () => jumpTo(page, other.name), () => page.goBack()]) {
      await leave();
      await expect(ask(page)).toBeVisible();
      await page.getByRole('button', { name: 'Keep editing' }).click();
      await expect(log.getByLabel('Notes')).toHaveText('Asked about March.');
    }
    await log.getByRole('button', { name: 'Cancel' }).click();
    await page.getByRole('button', { name: 'Discard changes' }).click();

    // Cancel with nothing typed goes straight back to the contact.
    await page.locator('#contact [data-person-action="log-outreach"]').click();
    await log.getByRole('button', { name: 'Cancel' }).click();
    await expect(ask(page)).toHaveCount(0);

    // An edit that waits under an untouched outreach form comes back, with the question over it.
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    const edit = page.locator('#contact-edit');
    await edit.getByLabel('Organization').fill('Unsaved Org');
    await edit.getByRole('button', { name: 'Log outreach' }).click();
    await expect(log).toBeVisible();
    await jumpTo(page, other.name);
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(edit.getByLabel('Organization')).toHaveValue('Unsaved Org');
    await jumpTo(page, other.name);
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: other.name })).toBeVisible();

    // With notes typed over the edit, each form asks about its own: one Discard never drops both.
    await page.goto(`/contacts?person=${here.id}`);
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    await edit.getByLabel('Organization').fill('Unsaved Org');
    await edit.getByRole('button', { name: 'Log outreach' }).click();
    await log.getByLabel('Notes').fill('Asked about April.');
    await jumpTo(page, other.name);
    await expect(log.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(log).toBeHidden();
    await expect(edit.getByRole('alertdialog')).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(edit.getByLabel('Organization')).toHaveValue('Unsaved Org');
    await expect(page).toHaveURL(new RegExp(`person=${here.id}`));
    await jumpTo(page, other.name);
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: other.name })).toBeVisible();
  } finally {
    await removeContact(page, here.id);
    await removeContact(page, other.id);
  }
});

test('saving a contact says so inside the form', async ({ page }) => {
  await devLogin(page, 'officer');
  const c = await makeContact(page, unique('Saved'));
  try {
    await page.goto(`/contacts?person=${c.id}`);
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    const edit = page.locator('#contact-edit');
    await edit.getByLabel('Role').fill('Adviser');
    await edit.getByRole('button', { name: 'Save contact' }).click();
    await expect(edit.getByRole('status')).toHaveText('Contact saved.');
    await expect(edit.getByRole('status')).toBeInViewport();
    await edit.getByLabel('Role').fill('Adviser and friend');
    await expect(edit.getByRole('status')).not.toHaveText('Contact saved.');
  } finally {
    await removeContact(page, c.id);
  }
});

test('saving a contact keeps what another officer saved meanwhile', async ({ page }) => {
  await devLogin(page, 'officer');
  const c = await makeContact(page, unique('Shared'), { org: 'Old org', role: 'Old role' });
  try {
    await page.goto(`/contacts?person=${c.id}`);
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    const edit = page.locator('#contact-edit');
    await edit.getByLabel('Organization').fill('New org');
    expect((await page.request.patch(`/api/contacts/${c.id}`, { data: { role: 'Their role', topics: ['Theirs'] } })).ok()).toBe(true);
    await edit.getByRole('button', { name: 'Save contact' }).click();
    await expect(edit.getByRole('status')).toHaveText('Contact saved.');
    await expect(edit.getByLabel('Role')).toHaveValue('Their role');
    const { contact } = await (await page.request.get(`/api/contacts/${c.id}`)).json();
    expect(contact).toMatchObject({ org: 'New org', role: 'Their role', topics: ['Theirs'] });

    // The same with outreach logged in between: from the edit form, and before it opens.
    const theySave = async (role: string) => expect((await page.request.patch(`/api/contacts/${c.id}`, { data: { role } })).ok()).toBe(true);
    const logOutreach = async (from: Locator) => {
      await from.locator('[data-person-action="log-outreach"]').click();
      await page.locator('#outreach').getByRole('button', { name: 'Save outreach' }).click();
      await expect(page.locator('#outreach')).toBeHidden();
    };
    const savedAs = async (org: string, role: string) => {
      await edit.getByRole('button', { name: 'Save contact' }).click();
      await expect(edit.getByRole('status')).toHaveText('Contact saved.');
      expect((await (await page.request.get(`/api/contacts/${c.id}`)).json()).contact).toMatchObject({ org, role });
    };
    await edit.getByLabel('Organization').fill('Org 2');
    await theySave('Role 2');
    await logOutreach(edit);
    await savedAs('Org 2', 'Role 2');
    await page.goto(`/contacts?person=${c.id}`);
    await expect(page.locator('#contact').getByRole('button', { name: 'Edit' })).toBeVisible();
    await theySave('Role 3');
    await logOutreach(page.locator('#contact'));
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    await edit.getByLabel('Organization').fill('Org 3');
    await savedAs('Org 3', 'Role 3');
  } finally {
    await removeContact(page, c.id);
  }
});

test('the first notes on a contact stay in view for a colleague, and are not their unsaved change', async ({ browser }, info) => {
  test.skip(info.project.name !== 'desktop', 'Two browser contexts, once, at desktop size.');
  const [first, second] = [await (await browser.newContext()).newPage(), await (await browser.newContext()).newPage()];
  await devLogin(first, 'coordinator');
  await devLogin(second, 'officer');
  const c = await makeContact(first, unique('First notes'));
  const view = (page: Page) => page.locator('#contact [data-rich-text-view]');
  const form = (page: Page) => page.locator('#contact-edit');
  const notes = (page: Page) => form(page).getByRole('textbox', { name: 'General notes' });
  const edit = async (page: Page) => {
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    await expect(notes(page)).toHaveAttribute('contenteditable', 'true');
  };
  const close = (page: Page) => form(page).getByRole('button', { name: 'Close', exact: true }).click();
  const save = async (page: Page, text: string) => {
    await notes(page).fill(text);
    await form(page).getByRole('button', { name: 'Save contact' }).click();
    await expect(form(page).getByRole('status').filter({ hasText: 'Contact saved.' })).toBeVisible();
    await close(page);
    await expect(form(page)).toBeHidden();
  };
  try {
    // A save made before the colleague's page has joined the record is not sent to it.
    const joined = second.waitForResponse((r) => r.ok() && r.request().method() === 'POST' && r.url().endsWith('/api/live') &&
      r.request().postDataJSON().op === 'join' && r.request().postDataJSON().record === `contact:${c.id}`);
    for (const page of [first, second]) {
      await page.goto(`/contacts?person=${c.id}`);
      await expect(page.locator('#contact').getByRole('heading', { name: 'Spoke at' })).toBeVisible();
      await expect(view(page)).toHaveCount(0);
    }
    await joined;
    await edit(first);
    await save(first, 'Prefers mornings');
    // Nobody is in the field any more: what stays is the saved text.
    await expect(second.locator('#contact [data-rt-peers]')).toHaveCount(0);
    await expect(view(second)).toHaveText('Prefers mornings');

    // Taken into the form, it is nothing to ask about; an edit on top of it is.
    await edit(second);
    await expect(notes(second)).toHaveText('Prefers mornings');
    await close(second);
    await expect(form(second)).toBeHidden();
    await edit(second);
    await notes(second).fill('Prefers mornings, brings a mic');
    await close(second);
    await expect(ask(second)).toBeVisible();
    await ask(second).getByRole('button', { name: 'Keep editing' }).click();
    await save(second, 'Prefers mornings, brings a mic');
    for (const page of [first, second]) await expect(view(page)).toHaveText('Prefers mornings, brings a mic');
    expect((await (await first.request.get(`/api/contacts/${c.id}`)).json()).contact.notes).toBe('Prefers mornings, brings a mic');

    // Cleared by a colleague, the section goes.
    await edit(first);
    await save(first, '');
    await expect(view(second)).toHaveCount(0);
  } finally {
    await removeContact(first, c.id);
    for (const page of [first, second]) await page.context().close();
  }
});

test('Load more events keeps the events already listed, while loading and after a failure', async ({ page }) => {
  await devLogin(page, 'officer');
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  let failed = false;
  await page.route((url) => url.pathname === '/api/events', async (route) => {
    const more = new URL(route.request().url()).searchParams.has('cursor');
    if (more && !failed) {
      await held;
      failed = true;
      return route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server had a problem.' } } });
    }
    const data = await (await route.fetch({ url: route.request().url().replace(/&cursor=[^&]*/, '') })).json();
    const event = { ...data.items[0], id: more ? 'ev-page-2' : 'ev-page-1', name: more ? 'Second page' : 'First page' };
    return route.fulfill({ json: { ...data, items: [event], nextCursor: more ? null : 'next' } });
  });
  await page.goto('/contacts?new=1');
  const form = page.locator('#contact-new');
  await form.getByRole('button', { name: /^History with us/ }).click();
  const first = form.getByRole('checkbox', { name: /^First page/ });
  await first.check();
  const more = form.getByRole('button', { name: 'Load more events' });
  await more.click();
  await expect(form.getByText('Loading events…')).toBeVisible();
  await expect(first).toBeChecked();
  await expect(more).toBeFocused();
  release();
  await expect(form.getByText('The server had a problem.')).toBeVisible();
  await expect(first).toBeChecked();
  await form.getByRole('button', { name: 'Try again' }).click();
  await expect(form.getByRole('checkbox', { name: /^Second page/ })).toBeVisible();
  await expect(first).toBeChecked();
});

test('a contact that fails to load can be tried again', async ({ page }) => {
  await devLogin(page, 'officer');
  const c = await makeContact(page, unique('Retry'));
  try {
    await broken(page, `**/api/contacts/${c.id}`, 'GET');
    await page.goto(`/contacts?person=${c.id}`);
    const again = page.locator('#contact').getByRole('button', { name: 'Try again' });
    await expect(again).toBeVisible();
    await page.unroute(`**/api/contacts/${c.id}`);
    await again.click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: c.name })).toBeVisible();
  } finally {
    await removeContact(page, c.id);
  }
});

test('an officer invite asks before a search result takes it, and waits while it is sent', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  await page.locator('[data-open-invite]').click();
  const form = page.locator('#invite');
  await form.getByLabel('Full name').fill('Robin Sample');
  for (const leave of [() => jumpTo(page, 'Ava Romero'), () => page.goBack()]) {
    await leave();
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(form.getByLabel('Full name')).toHaveValue('Robin Sample');
  }
  const id = discordId();
  await form.getByLabel('Discord user ID').fill(id);
  await form.getByLabel('School email').fill(`robin.${id}@example.org`);
  await form.locator('#inv-team input[type=checkbox]').first().check();
  const post = await holdRequest(page, '**/api/invites', 'POST');
  await form.locator('[data-send-invite]').click();
  await expect.poll(post.count).toBe(1);
  await page.keyboard.press('Escape');
  await page.goBack();
  await jumpTo(page, 'Ava Romero');
  await expect(ask(page)).toHaveCount(0);
  await expect(form).toBeVisible();
  post.release();
  await expect(form.locator('[data-invite-link] code')).toContainText('/login?invite=');
  await form.getByRole('button', { name: 'Done' }).click();
  await expect(openDialog(page)).toHaveCount(0);

  // Send again opens the same form with the invite's details, from the Invites tab.
  await expect(page.getByRole('tab', { name: /^Invites/ })).toHaveText(/Invites\s*\d+/);
});

/** Officers with one person per reason the notice knows, over the seed's real people. */
async function mockSignIn(page: Page, kinds: ('missing' | 'conflict' | 'unconfirmed' | 'removed')[]) {
  const who = { missing: 'user-riley', conflict: 'user-director', unconfirmed: 'user-marcus', removed: 'user-ava' };
  await page.route('**/api/officers', async (r) => {
    const response = await r.fetch();
    const json = await response.json();
    for (const o of json.officers) if (o.access) {
      o.accessEmail = `${o.id}@example.org`;
      o.access = { email: o.accessEmail, state: kinds.includes('removed') && o.id === who.removed ? 'removed_by_hand' : 'has_access' };
    }
    const blank = { email: null, heldBy: null, heldByName: null, source: null };
    const all = {
      missing: { userId: who.missing, name: 'Riley Park', kind: 'missing', ...blank },
      conflict: { userId: who.conflict, name: 'Jordan Lee', kind: 'conflict', email: 'shared@example.org', heldBy: 'user', heldByName: 'Priya Shah', source: 'cloudflare_access' },
      unconfirmed: { userId: who.unconfirmed, name: 'Marcus Chen', kind: 'unconfirmed', ...blank, email: 'marcus.typed@example.org' },
    };
    if (json.signInAttention) json.signInAttention = kinds.filter((k) => k !== 'removed').map((k) => all[k as keyof typeof all]);
    await r.fulfill({ response, json });
  });
}

test('the sign-in notice says "no code" only of people who get none', async ({ page }) => {
  await mockSignIn(page, ['missing', 'conflict', 'unconfirmed', 'removed']);
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const notice = page.locator('[data-sign-in-attention]');
  const blocked = notice.locator('[data-sign-in-group="blocked"]');
  await expect(blocked).toContainText("2 officers can't get a sign-in code.");
  await expect(blocked).toContainText('No sign-in email: Riley Park.');
  await expect(blocked).toContainText('Removed in Cloudflare: Ava Romero.');
  await expect(blocked).not.toContainText('Jordan Lee');
  const check = notice.locator('[data-sign-in-group="check"]');
  await expect(check).toContainText("2 officers' sign-in emails need a look.");
  await expect(check).toContainText('Email conflict: Jordan Lee.');
  await expect(check).toContainText('Not confirmed yet: Marcus Chen.');
});

test('a person’s panel says what is wrong with their sign-in email, and who else has it', async ({ page }) => {
  await mockSignIn(page, ['missing', 'conflict', 'unconfirmed', 'removed']);
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const says = {
    'Jordan Lee': 'Signed in to Cloudflare as shared@example.org, already the sign-in email of Priya Shah.',
    'Riley Park': 'No sign-in email, so they get no sign-in code.',
    'Marcus Chen': 'Typed marcus.typed@example.org themself',
    'Ava Romero': 'Someone removed this person’s sign-in email in Cloudflare by hand',
  };
  for (const [name, text] of Object.entries(says)) {
    await page.locator('[data-sign-in-attention]').getByRole('button', { name }).click();
    const issue = page.locator('#profile [data-sign-in-issue]');
    await expect(issue).toContainText(text);
    // Signed in as Jordan Lee: only an owner can change their own sign-in email.
    if (name === 'Jordan Lee') await expect(issue).toContainText('Ask another admin to change it.');
    else await expect(issue).toContainText('under Manage');
    await expect(issue).toBeInViewport();
    if (name === 'Riley Park') {
      await openDialog(page).getByRole('tab', { name: 'Manage' }).click();
      await expect(issue).toContainText('Add their school email below.');
    }
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
  }
});

test('a former officer’s sign-in column says access ended, not a warning chip', async ({ page }) => {
  await page.route('**/api/officers', async (r) => {
    const response = await r.fetch();
    const json = await response.json();
    const o = json.officers.find((p: { id: string }) => p.id === 'user-marcus');
    if (o.access) Object.assign(o, { active: false, accessEmail: 'marcus@example.org', access: { email: 'marcus@example.org', state: 'none' } });
    json.formerPeople?.push({ accounts: [o.id], memberId: null, name: o.name, preferredName: null, email: null, reason: 'account_off' });
    await r.fulfill({ response, json });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const cell = page.locator('[data-section="ex-officers"] [data-officer="user-marcus"] [data-cell="sign-in"]');
  await expect(cell).toHaveText('Access ended');
  await expect(cell.locator('.people-chip')).toHaveCount(0);
});

test('editing an invite asks before closing, and only when something changed', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const digits = discordId();
  const made = await page.request.post('/api/invites', { data: { name: 'Edited Invite', discordId: digits, schoolEmail: `edit.${digits}@example.org`, subteamIds: ['team-events'], method: 'link' } });
  expect(made.ok()).toBe(true);
  await page.goto('/officers?tab=invites');
  await settle(page);
  const form = page.locator('#invite-edit');
  const open = async () => {
    await page.locator(`[data-invite="${digits}"] .person-name`).click();
    await page.locator('#invite-details [data-invite-edit]').click();
    await expect(form.locator('#inv-edit-name')).toHaveValue('Edited Invite');
  };
  await open();
  // Its labels read like the invite form's: what is missing is said on saving.
  for (const [id, label] of [['school', 'School email'], ['personal', 'Personal email']]) await expect(form.locator(`label[for="inv-edit-${id}"]`)).toHaveText(label!);
  await page.keyboard.press('Escape');
  await expect(form).toBeHidden();
  await expect(ask(page)).toHaveCount(0);

  await open();
  await form.locator('#inv-edit-name').fill('Edited Invitee');
  for (const leave of [() => page.keyboard.press('Escape'), () => form.getByRole('button', { name: 'Cancel' }).click(), () => jumpTo(page, 'Ava Romero')]) {
    await leave();
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(form.locator('#inv-edit-name')).toHaveValue('Edited Invitee');
  }
  await form.locator('[data-invite-edit-save]').click();
  await expect(form).toBeHidden();
  await expect(ask(page)).toHaveCount(0);
  await expect(page.locator(`[data-invite="${digits}"]`)).toContainText('Edited Invitee');
});

test('after a search result and Keep editing, typing goes on where it was', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const digits = discordId();
  const made = await page.request.post('/api/invites', { data: { name: 'Typed Invite', discordId: digits, schoolEmail: `typed.${digits}@example.org`, subteamIds: ['team-events'], method: 'link' } });
  expect(made.ok()).toBe(true);
  const other = await makeContact(page, unique('Other'));
  const people = page.getByRole('table', { name: 'Officers directory' });
  const forms: [string, string, () => Promise<unknown>, () => Locator][] = [
    ['Invite', '/officers', () => page.locator('[data-open-invite]').click(), () => page.locator('#inv-name')],
    ['Edit invite', '/officers?tab=invites', async () => {
      await page.locator(`[data-invite="${digits}"] .person-name`).click();
      await page.locator('#invite-details [data-invite-edit]').click();
      await expect(page.locator('#inv-edit-name')).toHaveValue('Typed Invite');
    }, () => page.locator('#inv-edit-name')],
    ['Manage', '/officers?person=user-riley', () => page.locator('#profile').getByRole('tab', { name: 'Manage' }).click(), () => page.locator('#profile').getByLabel('Title', { exact: true })],
    ['My profile', '/officers', async () => {
      await people.getByRole('button', { name: 'Jordan Lee' }).click();
      await page.getByRole('button', { name: 'Edit my profile' }).click();
    }, () => page.locator('#own-profile').getByLabel('Pronouns', { exact: true })],
    ['Add contact', '/contacts', () => addButton(page).click(), () => page.locator('#contact-new').getByLabel('Name')],
  ];
  for (const [form, path, open, at] of forms) {
    await page.goto(path);
    await settle(page);
    await open();
    const field = at();
    // An opening form focuses its heading, and again in the next frame, before anybody can see the form.
    if (form !== 'Manage') await expect(page.locator('dialog[open] h2:focus')).toHaveCount(1);
    await page.evaluate(() => new Promise(requestAnimationFrame));
    await field.fill('');
    await field.pressSequentially('One three');
    for (let i = 0; i < 'three'.length; i++) await page.keyboard.press('ArrowLeft');
    await jumpTo(page, form === 'Add contact' ? other.name : 'Ava Romero');
    await expect(ask(page), form).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(ask(page), form).toHaveCount(0);
    await page.keyboard.type('two ');
    await expect(field, form).toHaveValue('One two three');
    // Closing the search with a press beside it leaves the cursor there too.
    await page.keyboard.press('Control+k');
    await expect(page.locator('.palette')).toBeVisible();
    await page.mouse.click(4, page.viewportSize()!.height - 4);
    await expect(page.locator('.palette')).toBeHidden();
    await page.keyboard.type('and ');
    await expect(field, form).toHaveValue('One two and three');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(ask(page)).toHaveCount(0);
  }
  await removeContact(page, other.id);
});

const broken = (page: Page, url: string, method: string) =>
  page.route(url, (route) => (route.request().method() === method ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server had a problem.' } } }) : route.fallback()));

test('a contact that fails to save says so in view, keeps the text and still asks', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/contacts?new=1');
  const form = page.locator('#contact-new');
  const name = unique('Failing');
  await form.getByLabel('Name').fill(name);
  await broken(page, '**/api/contacts', 'POST');
  await form.getByRole('button', { name: 'Add contact' }).click();
  await expect(form.locator('.drawer-foot').getByRole('alert')).toBeInViewport({ ratio: 1 });
  await expect(form.getByLabel('Name')).toHaveValue(name);
  await page.keyboard.press('Escape');
  await expect(ask(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await expect(form.getByLabel('Name')).toHaveValue(name);
});

test('Manage says beside each button how its save went, and keeps the other half as typed', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/officers?person=user-riley');
  const panel = page.locator('#profile');
  await panel.getByRole('tab', { name: 'Manage' }).click();
  const title = panel.getByLabel('Title', { exact: true });
  const school = panel.getByLabel('School email', { exact: true });
  const before = await title.inputValue();
  const typed = `riley.${Date.now()}@example.org`;
  const save = panel.getByRole('button', { name: 'Save changes' });
  await title.fill('Design Lead (acting)');
  await broken(page, '**/api/officers/*', 'PATCH');
  await save.click();
  const role = panel.locator('[data-officer-edit]');
  await expect(role.getByRole('alert')).toBeInViewport({ ratio: 1 });
  await expect(title).toHaveValue('Design Lead (acting)');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  try {
    await school.fill(typed);
    await save.click();
    await expect(role.getByRole('status')).toHaveText('Saved ✓');
    await expect(role.getByRole('status')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('[data-officer="user-riley"]')).toContainText('Design Lead (acting)');
    await expect(school).toHaveValue(typed);
    await page.keyboard.press('Escape');
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(openDialog(page)).toHaveCount(0);
  } finally {
    await page.goto('/officers?person=user-riley');
    await panel.getByRole('tab', { name: 'Manage' }).click();
    await title.fill(before);
    await save.click();
    await expect(role.getByRole('status')).toHaveText('Saved ✓');
    // Saved: nothing to ask about. The panel ignores Escape until the save has settled.
    await expect(async () => {
      await page.keyboard.press('Escape');
      await expect(openDialog(page)).toHaveCount(0, { timeout: 500 });
    }).toPass();
    await expect(ask(page)).toHaveCount(0);
  }
});

for (const which of ['Manage', 'My profile'] as const) {
  test(`${which} asks before typed text is dropped, from any tab`, async ({ page }) => {
    await devLogin(page, 'coordinator');
    await page.goto('/officers');
    await settle(page);
    const mine = which === 'My profile';
    const panel = page.locator(mine ? '#own-profile' : '#profile');
    const field = panel.getByLabel(mine ? 'Pronouns' : 'Title', { exact: true });
    const who = mine ? 'Jordan Lee' : 'Riley Park';
    await page.getByRole('table', { name: 'Officers directory' }).getByRole('button', { name: who }).click();
    if (mine) await page.getByRole('button', { name: 'Edit my profile' }).click();
    else await panel.getByRole('tab', { name: 'Manage' }).click();
    const typed = 'typed and not saved';
    await field.fill(typed);
    const ways: [string, () => Promise<unknown>][] = [
      ['Escape', () => page.keyboard.press('Escape')],
      ['X', () => panel.getByRole('button', { name: 'Close', exact: true }).click()],
      ['Back', () => page.goBack()],
      ['a search result', () => jumpTo(page, 'Ava Romero')],
    ];
    if (page.viewportSize()!.width >= 768) ways.push(['outside', () => page.mouse.click(4, 4)]);
    for (const [way, leave] of ways) {
      await leave();
      await expect(ask(page), way).toBeVisible();
      await page.getByRole('button', { name: 'Keep editing' }).click();
      await expect(field, way).toHaveValue(typed);
    }
    if (!mine) {
      await panel.getByRole('tab', { name: 'Overview' }).click();
      await page.keyboard.press('Escape');
      await expect(ask(page)).toBeVisible();
      await page.getByRole('button', { name: 'Keep editing' }).click();
      await panel.getByRole('tab', { name: 'Manage' }).click();
      await expect(field).toHaveValue(typed);
    }
    // A reload is the browser's own question.
    const question = page.waitForEvent('dialog');
    void page.reload().catch(() => {});
    const dialog = await question;
    expect(dialog.type()).toBe('beforeunload');
    await dialog.dismiss();
    await expect(field).toHaveValue(typed);
    // Leaving for someone else takes the form away.
    await jumpTo(page, 'Ava Romero');
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page.locator('#profile').getByRole('heading', { level: 2, name: 'Ava Romero' })).toBeVisible();
    if (mine) await expect(panel).toBeHidden();
  });
}

test('an email someone else has is a warning with a link, not a refusal', async ({ page }) => {
  await devLogin(page, 'officer');
  const email = `shared.${Date.now()}@example.org`;
  const first = await makeContact(page, unique('First'), { email });
  const name = unique('Second');
  try {
    await page.goto('/contacts?new=1');
    const form = page.locator('#contact-new');
    await form.getByLabel('Name').fill(name);
    await form.getByLabel('Email').fill(email.toUpperCase());
    const warning = form.locator('.email-in-use');
    await expect(warning).toContainText(`${first.name} already has this as their email.`);
    await warning.getByRole('link', { name: first.name }).click();
    await expect(ask(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await form.getByRole('button', { name: 'Add contact' }).click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name })).toBeVisible();
    // Their own address is not a clash.
    await page.goto(`/contacts?person=${first.id}`);
    await page.locator('#contact').getByRole('button', { name: 'Edit' }).click();
    await expect(page.locator('#contact-edit .email-in-use')).toContainText(name);
    await expect(page.locator('#contact-edit .email-in-use')).not.toContainText(first.name);
  } finally {
    for (const c of [first, ...(await contactsNamed(page, name))]) await removeContact(page, c.id);
  }
});

test('inviting with an officer’s personal email says whose it is', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  const { officers } = await (await page.request.get('/api/officers')).json();
  const taken = (officers as { name: string; personalEmail: string | null }[]).find((o) => o.personalEmail)!;
  await page.goto('/officers?invite=new');
  const form = page.locator('#invite');
  await form.locator('[data-invite-school-email]').fill(taken.personalEmail!);
  await expect(form.locator('.email-in-use')).toContainText(`${taken.name} already has this as their personal email.`);
  await expect(form.locator('.email-in-use')).toHaveCSS('border-left-width', '2px');
  await expect(form.locator('[data-send-invite]')).toBeEnabled();
  // A phone has one field to a row.
  const [first, second] = [await form.locator('#inv-name').boundingBox(), await form.locator('#inv-discord').boundingBox()];
  if (info.project.name === 'phone') expect(second!.y).toBeGreaterThan(first!.y + first!.height);
  else expect(second!.x).toBeGreaterThan(first!.x + first!.width);
});

test('a contact is deleted from the More menu, which asks first and says when it can’t', async ({ page }) => {
  await devLogin(page, 'officer');
  const { id, name } = await makeContact(page, unique('Deleted'));
  try {
    await page.goto('/contacts');
    await settle(page);
    await page.locator(`[data-contact-row="${id}"]`).getByRole('button', { name }).click();
    const panel = page.locator('#contact');
    // Nothing final among the buttons, nor in the editor.
    await expect(panel.getByRole('button', { name: /^Delete/ })).toHaveCount(0);
    await panel.getByRole('button', { name: 'Edit' }).click();
    await expect(page.locator('#contact-edit').getByLabel('Organization')).toBeVisible();
    await expect(page.locator('#contact-edit').getByRole('button', { name: /^Delete/ })).toHaveCount(0);
    await page.keyboard.press('Escape');
    const more = panel.getByRole('button', { name: `More actions for ${name}` });
    await more.press('Enter');
    await expect(page.getByRole('menuitem', { name: 'Delete contact' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(question(page)).toContainText('If this contact has a Launchpad portal account, it is deleted too. That needs the Manage Launchpad permission.');
    await question(page).getByRole('button', { name: 'Keep contact' }).click();
    await expect(question(page)).toHaveCount(0);
    await expect(more).toBeFocused();
    await page.route(`**/api/contacts/${id}`, (r) => (r.request().method() === 'DELETE' ? r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no' } } }) : r.fallback()));
    await more.press('Enter');
    await page.keyboard.press('Enter');
    const go = question(page).getByRole('button', { name: 'Confirm delete contact and outreach history' });
    await go.click();
    await expect(question(page)).toContainText('The server said no');
    await page.unroute(`**/api/contacts/${id}`);
    await go.click();
    await expect(openDialog(page)).toHaveCount(0);
    await expect(page.getByText('Contact deleted.')).toBeVisible();
    await expect(page).toHaveURL(/\/contacts$/);
    await expect(page.locator(`[data-contact-row="${id}"]`)).toHaveCount(0);
  } finally {
    await removeContact(page, id);
  }
});

test('an officer sees their own phone, and only their own', async ({ page }) => {
  await devLogin(page, 'officer');
  const me = (await (await page.request.get('/api/me')).json()).user.id as string;
  const phone = (await (await page.request.get('/api/me/profile')).json()).profile.phone as string;
  await page.goto(`/officers?person=${me}`);
  await expect(page.locator('#profile [data-phone]')).toHaveText(phone);
  await page.goto('/officers?person=user-riley');
  await expect(page.locator('#profile')).toContainText('Visible to people with the “Edit officers” permission');
  await expect(page.locator('#profile [data-phone]')).toHaveCount(0);
});

test('saving a start term keeps the title another officer set meanwhile', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const riley = async () => (await (await page.request.get('/api/officers/user-riley')).json()).officer as { title: string | null; startTerm: string | null };
  const before = await riley();
  try {
    await page.goto('/officers?person=user-riley');
    await page.locator('#profile').getByRole('tab', { name: 'Manage' }).click();
    await page.locator('#pd-term').fill('Spring 2025');
    expect((await page.request.patch('/api/officers/user-riley', { data: { title: 'Set meanwhile' } })).ok()).toBe(true);
    await page.locator('[data-officer-edit]').getByRole('button', { name: 'Save changes' }).click();
    await expect(page.locator('[data-officer-edit]')).toContainText('Saved ✓');
    expect(await riley()).toMatchObject({ title: 'Set meanwhile', startTerm: 'Spring 2025' });
  } finally {
    await page.request.patch('/api/officers/user-riley', { data: { title: before.title, startTerm: before.startTerm } });
  }
});

test('confirming a change to an officer stays open until it is known how it went', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await broken(page, '**/api/admin/users/user-riley', 'PATCH');
  const patch = await holdRequest(page, '**/api/admin/users/user-riley', 'PATCH');
  await page.goto('/officers?person=user-riley');
  await page.locator('#profile').getByRole('tab', { name: 'Manage' }).click();
  await page.locator('#profile').getByRole('button', { name: 'Deactivate officer' }).click();
  const dialog = question(page);
  await dialog.locator('[data-confirm-go]').click();
  await expect.poll(patch.count).toBe(1);
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  for (let n = 0; n < 4; n++) await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  patch.release();
  await expect(dialog.getByRole('alert')).toContainText('The server had a problem.');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});

test('signing out forgets a contact and a design request kept as drafts', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  await addButton(page).click();
  await page.locator('#contact-new').getByLabel('Name').fill(unique('Kept'));
  await page.getByRole('button', { name: 'Keep draft' }).click();
  const kept = () => page.evaluate(() => Object.keys(sessionStorage).filter((k) => k.startsWith('cseed-contact-draft')).length);
  expect(await kept()).toBe(1);
  const design = await keepDesignDraft(page);
  await page.goto('/settings');
  await settle(page);
  await page.locator('[data-sign-out]').click();
  await expect(page).toHaveURL(/\/login/);
  expect(await kept()).toBe(0);
  expect(await design()).toBeNull();
});

test('reloading the invite form still ticks Discord message when the bot is set up', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.route('**/api/invites', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    await new Promise((r) => setTimeout(r, 600)); // after the officers have loaded
    await route.fulfill({ response, json: { ...body, dmConfigured: true } });
  });
  await page.goto('/officers?invite=new');
  const form = page.locator('#invite');
  await expect(form.locator('[data-invite-dm]')).toBeChecked();
  await page.keyboard.press('Escape');
  await expect(form).toBeHidden(); // nothing was typed, so nothing to ask about
  await expect(page).not.toHaveURL(/invite=/);
});
