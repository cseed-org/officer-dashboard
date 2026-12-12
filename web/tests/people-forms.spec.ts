import { expect, test, type Page, type Route } from '@playwright/test';
import { devLogin, openDialog, settle } from './helpers';

/**
 * The forms on Officers and External Contacts never lose typed text unasked: not to a search
 * result, not to Back, and not while the save that creates the record is running. Also here:
 * what the sign-in notice says, and where a phone finds the rest of it.
 */
const ask = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });
const addButton = (page: Page) => page.locator('.page-actions').getByRole('button', { name: 'Add contact', exact: true });
const unique = (prefix: string) => `${prefix} ${Date.now().toString(36)}${Math.floor(Math.random() * 1e4)}`;

/** Ctrl+K, the record's name, and its result. */
async function jumpTo(page: Page, name: string) {
  await page.keyboard.press('Control+k');
  await page.locator('.palette-input').fill(name);
  await page.locator('.palette').getByRole('option').filter({ hasText: name }).first().click();
}

async function makeContact(page: Page, name: string, data: Record<string, unknown> = {}) {
  const r = await page.request.post('/api/contacts', { data: { name, type: 'speaker', ...data } });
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
    await page.locator('#contact').getByRole('tab', { name: 'Edit' }).click();
    await page.getByRole('button', { name: 'Edit contact', exact: true }).click();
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
    await page.locator('#contact').getByRole('tab', { name: 'Edit' }).click();
    await page.getByRole('button', { name: 'Edit contact', exact: true }).click();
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
    await page.locator('#contact').getByRole('tab', { name: 'Edit' }).click();
    await page.getByRole('button', { name: 'Edit contact', exact: true }).click();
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
  const id = `9${String(Date.now()).padStart(13, '0')}${Math.floor(Math.random() * 1e4).toString().padStart(4, '0')}`;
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
  const digits = `9${Date.now()}${String(Math.floor(Math.random() * 1e4)).padStart(4, '0')}`;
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

test('signing out forgets a contact kept as a draft', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  await addButton(page).click();
  await page.locator('#contact-new').getByLabel('Name').fill(unique('Kept'));
  await page.getByRole('button', { name: 'Keep draft' }).click();
  const kept = () => page.evaluate(() => Object.keys(sessionStorage).filter((k) => k.startsWith('cseed-contact-draft')).length);
  expect(await kept()).toBe(1);
  await page.goto('/settings');
  await settle(page);
  await page.locator('[data-sign-out]').click();
  await expect(page).toHaveURL(/\/login/);
  expect(await kept()).toBe(0);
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
