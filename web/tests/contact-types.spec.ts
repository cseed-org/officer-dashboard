import { expect, test, type Page } from '@playwright/test';
import { devLogin, openDialog, overflow, question, settle, THEMES, useTheme } from './helpers';

/** Contact types on External Contacts, against the real API. Each test names its own records and removes them. */
const stamp = () => `${Date.now().toString(36)}${Math.floor(Math.random() * 1296).toString(36)}`;
const row = (page: Page, name: string) => page.locator('main [data-contact-row]').filter({ visible: true, hasText: name });
const tab = (page: Page, name: string) => page.getByRole('tablist', { name: 'Contacts' }).getByRole('tab', { name: new RegExp(`^${name}\\s*\\d`) });
const editor = (page: Page) => page.locator('#contact-type');

async function makeType(page: Page, name: string, hue = 'pink') {
  const r = await page.request.post('/api/contact-types', { data: { name, hue } });
  expect(r.ok()).toBe(true);
  return (await r.json()).type as { id: string };
}
async function makeContact(page: Page, name: string, types: string[]) {
  const r = await page.request.post('/api/contacts', { data: { name, types } });
  expect(r.ok()).toBe(true);
  return (await r.json()).contact as { id: string };
}
const contactTypes = async (page: Page, id: string) => (await (await page.request.get(`/api/contacts/${id}`)).json()).contact.types as string[];
/** What a test made, by name, whatever step it stopped at. */
async function tidyUp(page: Page, mark: string) {
  for (const path of ['/api/contacts', '/api/contact-types']) {
    for (const item of (await (await page.request.get(path)).json()).items as { id: string; name: string }[]) {
      if (item.name.includes(mark)) await page.request.delete(`${path}/${item.id}`);
    }
  }
}

test('a type is added from the bar, tagged, filtered, renamed, recolored and deleted', async ({ page }) => {
  const mark = stamp();
  const [first, renamed, person] = [`Donor ${mark}`, `Sponsor ${mark}`, `Dana ${mark}`];
  await devLogin(page, 'officer');
  try {
    await page.goto('/contacts');
    await settle(page);
    // Add it. A taken name is refused, whatever its case.
    await page.getByRole('button', { name: 'Add type' }).click();
    await expect(editor(page).getByRole('heading', { name: 'New contact type' })).toBeFocused();
    await editor(page).getByLabel('Name').fill('speaker');
    await editor(page).getByRole('button', { name: 'Create type' }).click();
    await expect(editor(page).getByLabel('Name')).toBeFocused();
    await expect(editor(page)).toContainText('Another type already has this name.');
    await editor(page).getByLabel('Name').fill(` ${first} `);
    // The swatches are named radio buttons, for the keyboard too.
    await editor(page).getByRole('radio', { name: 'Green' }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(editor(page).getByRole('radio', { name: 'Pink' })).toBeChecked();
    await expect(editor(page).getByRole('radio')).toHaveCount(10);
    await editor(page).getByRole('button', { name: 'Create type' }).click();
    await expect(editor(page)).toBeHidden();
    await expect(tab(page, first)).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText(`No ${first} contacts yet`)).toBeVisible();

    // A new contact starts as a speaker; give it the new type too.
    await page.locator('.page-actions').getByRole('button', { name: 'Add contact', exact: true }).click();
    const form = openDialog(page);
    await form.getByLabel('Name').fill(person);
    await expect(form.getByRole('checkbox', { name: 'Speaker' })).toBeChecked();
    await expect(form.getByRole('checkbox', { name: 'Mentor' })).not.toBeChecked();
    await form.getByRole('checkbox', { name: first }).check();
    await form.getByRole('button', { name: 'Add contact' }).click();
    await expect(page.locator('#contact').getByRole('heading', { level: 2, name: person })).toBeVisible();
    await expect(page.locator('#contact .people-chip')).toHaveText(['Speaker', first]);
    await page.keyboard.press('Escape');

    // It is in both tabs and in no other.
    for (const [name, count] of [[first, 1], ['Speaker', 1], ['Mentor', 0], ['Club Support', 0], ['Everyone', 1]] as const) {
      await tab(page, name).click();
      await expect(tab(page, name)).toHaveAttribute('aria-selected', 'true');
      await expect(row(page, person), name).toHaveCount(count);
    }

    // Rename and recolor it from its tab.
    await tab(page, first).click();
    await page.getByRole('button', { name: `Edit type ${first}` }).click();
    await editor(page).getByLabel('Name').fill(renamed);
    await editor(page).getByRole('radio', { name: 'Olive' }).check();
    await editor(page).getByRole('button', { name: 'Save type' }).click();
    await expect(editor(page)).toBeHidden();
    await expect(tab(page, renamed)).toHaveAttribute('aria-selected', 'true');
    await expect(row(page, person)).toHaveCount(1);
    await row(page, person).getByRole('button', { name: person }).click();
    await expect(page.locator('#contact .people-chip', { hasText: renamed })).toHaveAttribute('data-hue', 'olive');
    await page.keyboard.press('Escape');

    // Deleting says how many have it, and keeps them.
    await page.getByRole('button', { name: `Edit type ${renamed}` }).click();
    await editor(page).getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(question(page)).toContainText('1 contact has this type.');
    await question(page).getByRole('button', { name: 'Keep type' }).click();
    await expect(editor(page)).toBeVisible();
    await editor(page).getByRole('button', { name: 'Delete', exact: true }).click();
    await question(page).getByRole('button', { name: 'Delete type' }).click();
    await expect(editor(page)).toBeHidden();
    await expect(tab(page, renamed)).toHaveCount(0);
    await expect(tab(page, 'Everyone')).toBeFocused();
    await expect(row(page, person)).toHaveCount(1);
  } finally {
    await tidyUp(page, mark);
  }
});

test('the contact form makes a type without losing what was typed', async ({ page }) => {
  const mark = stamp();
  await devLogin(page, 'officer');
  try {
    await page.goto('/contacts?new=1');
    await settle(page);
    const form = page.locator('#contact-new');
    await form.getByLabel('Name').fill(`Vera ${mark}`);
    await form.getByRole('checkbox', { name: 'Speaker' }).uncheck();
    await form.getByRole('button', { name: 'Create type' }).click();
    await editor(page).getByLabel('Name').fill(`Vendor ${mark}`);
    await editor(page).getByRole('button', { name: 'Create type' }).click();
    await expect(editor(page)).toBeHidden();
    await expect(form.getByLabel('Name')).toHaveValue(`Vera ${mark}`);
    await expect(form.getByRole('checkbox', { name: `Vendor ${mark}` })).toBeChecked();
    await expect(form.getByRole('button', { name: 'Create type' })).toBeFocused();
    await form.getByRole('button', { name: 'Add contact' }).click();
    await expect(page.locator('#contact .people-chip')).toHaveText([`Vendor ${mark}`]);
  } finally {
    await tidyUp(page, mark);
  }
});

test('a built-in type is renamed but not deleted, and Officers still lists club support by its id', async ({ page }) => {
  const mark = stamp();
  await devLogin(page, 'officer');
  try {
    const helper = await makeContact(page, `Helper ${mark}`, ['mentor', 'club_support']);
    await makeContact(page, `Plain ${mark}`, ['speaker']);
    // Renamed for this page only: other tests read the real one at the same time. The server's part is in contact_types_test.go.
    let name = 'Club Support';
    await page.route('**/api/contact-types', async (route) => {
      const response = await route.fetch();
      const { items } = await response.json();
      await route.fulfill({ response, json: { items: items.map((t: { id: string }) => (t.id === 'club_support' ? { ...t, name } : t)) } });
    });
    await page.route('**/api/contact-types/club_support', async (route) => {
      name = route.request().postDataJSON().name;
      await route.fulfill({ json: { type: { id: 'club_support', name, hue: 'amber', builtin: true, contacts: 1 } } });
    });
    await page.goto('/contacts?tab=support');
    await settle(page);
    await page.getByRole('button', { name: 'Edit type Club Support' }).click();
    await expect(editor(page).getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);
    await expect(editor(page)).toContainText('built-in type');
    await editor(page).getByLabel('Name').fill(`Advisor ${mark}`);
    await editor(page).getByRole('button', { name: 'Save type' }).click();
    await expect(tab(page, `Advisor ${mark}`)).toHaveAttribute('aria-selected', 'true');
    await page.goto('/officers');
    await settle(page);
    const support = page.locator('[data-section="club-support"]');
    await expect(support.getByRole('heading', { name: new RegExp(`^Advisor ${mark} contacts \\d+$`) })).toBeVisible();
    await expect(support).toContainText(`Helper ${mark}`);
    await expect(support).not.toContainText(`Plain ${mark}`);
    await support.getByRole('button', { name: `Helper ${mark}` }).click();
    await expect(openDialog(page).locator('.people-chip')).toHaveText(['Mentor', `Advisor ${mark}`]);
    expect(await contactTypes(page, helper.id)).toEqual(['mentor', 'club_support']);
  } finally {
    await tidyUp(page, mark);
  }
});

test('old tab links open the built-in types, and a deleted type opens Everyone', async ({ page }) => {
  await devLogin(page, 'officer');
  for (const [query, name] of [['speakers', 'Speaker'], ['mentors', 'Mentor'], ['support', 'Club Support'], ['club_support', 'Club Support'], ['deleted-type', 'Everyone']] as const) {
    await page.goto(`/contacts?tab=${query}`);
    await expect(tab(page, name), query).toHaveAttribute('aria-selected', 'true');
  }
});

test('a draft kept before contacts had several types still opens', async ({ page }) => {
  await devLogin(page, 'officer');
  const me = (await (await page.request.get('/api/me')).json()).user as { id: string };
  await page.evaluate((id) => sessionStorage.setItem(`cseed-contact-draft:${id}`, JSON.stringify({ name: 'Kept draft', type: 'both', clubSupport: true, hasSpokenForUs: false, topics: 'AI', eventIds: [] })), me.id);
  await page.goto('/contacts?new=1');
  const form = page.locator('#contact-new');
  await expect(form.getByLabel('Name')).toHaveValue('Kept draft');
  for (const name of ['Speaker', 'Mentor', 'Club Support']) await expect(form.getByRole('checkbox', { name })).toBeChecked();
});

test('a type deleted elsewhere while the form is open does not block the save', async ({ page }) => {
  const mark = stamp();
  await devLogin(page, 'officer');
  try {
    const type = await makeType(page, `Gone ${mark}`);
    const contact = await makeContact(page, `Stale ${mark}`, ['speaker']);
    await page.goto(`/contacts?person=${contact.id}`);
    await page.locator('#contact').getByRole('button', { name: 'Edit', exact: true }).click();
    const form = page.locator('#contact-edit');
    await form.getByRole('checkbox', { name: `Gone ${mark}` }).check();
    await form.getByRole('checkbox', { name: 'Mentor' }).check();
    await page.request.delete(`/api/contact-types/${type.id}`);
    await form.getByRole('button', { name: 'Save contact' }).click();
    await expect(form).toContainText('Contact type not found');
    await expect(form.getByRole('checkbox', { name: `Gone ${mark}` })).toHaveCount(0);
    await form.getByRole('button', { name: 'Save contact' }).click();
    await expect(form.getByText('Contact saved.')).toBeVisible();
    expect(await contactTypes(page, contact.id)).toEqual(['speaker', 'mentor']);
  } finally {
    await tidyUp(page, mark);
  }
});

/** What another officer does between this page's reads. */
const LATE = {
  'before the contact is opened': 'open',
  'before the contact is opened, and the types cannot be read again': 'offline',
  'after the contact is opened': 'late',
} as const;
for (const [when, step] of Object.entries(LATE)) {
  test(`editing a contact's types keeps a type another officer made: ${when}`, async ({ page }) => {
    const mark = stamp();
    await devLogin(page, 'officer');
    try {
      const contact = await makeContact(page, `Ada ${mark}`, ['speaker']);
      await page.goto('/contacts');
      await settle(page);
      await expect(row(page, `Ada ${mark}`)).toHaveCount(1);
      let donor = '';
      const other = async () => {
        donor = (await makeType(page, `Donor ${mark}`)).id;
        expect((await page.request.patch(`/api/contacts/${contact.id}`, { data: { types: ['speaker', donor] } })).ok()).toBe(true);
      };
      if (step !== 'late') await other();
      if (step === 'offline') await page.route('**/api/contact-types', (route) => route.abort());
      await row(page, `Ada ${mark}`).getByRole('button', { name: `Ada ${mark}` }).click();
      const panel = page.locator('#contact');
      await expect(panel.locator('.people-chip')).toHaveText(step === 'open' ? ['Speaker', `Donor ${mark}`] : ['Speaker']);
      await panel.getByRole('button', { name: 'Edit', exact: true }).click();
      if (step === 'late') await other();
      const form = page.locator('#contact-edit');
      await form.getByRole('checkbox', { name: 'Mentor' }).check();
      await form.getByRole('checkbox', { name: 'Speaker' }).uncheck();
      await form.getByRole('button', { name: 'Save contact' }).click();
      await expect(form.getByText('Contact saved.')).toBeVisible();
      expect(await contactTypes(page, contact.id)).toEqual(['mentor', donor]);
    } finally {
      await tidyUp(page, mark);
    }
  });
}

for (const action of ['saving', 'deleting', 'confirming the delete of'] as const) {
  test(`${action} a type that someone else deleted closes the editor and says so`, async ({ page }) => {
    const mark = stamp();
    const name = `Gone ${mark}`;
    await devLogin(page, 'officer');
    try {
      const type = await makeType(page, name);
      await page.goto(`/contacts?tab=${type.id}`);
      await settle(page);
      await page.getByRole('button', { name: `Edit type ${name}` }).click();
      const gone = async () => expect((await page.request.delete(`/api/contact-types/${type.id}`)).ok()).toBe(true);
      if (action === 'confirming the delete of') {
        await editor(page).getByRole('button', { name: 'Delete', exact: true }).click();
        await expect(question(page)).toBeVisible();
        await gone();
        await question(page).getByRole('button', { name: 'Delete type' }).click();
      } else {
        await gone();
        if (action === 'saving') await editor(page).getByLabel('Name').fill(`Kept ${mark}`);
        await editor(page).getByRole('button', { name: action === 'saving' ? 'Save type' : 'Delete', exact: true }).click();
      }
      await expect(editor(page)).toBeHidden();
      await expect(page.getByText(`Someone else already deleted the type ${name}.`)).toBeVisible();
      await expect(tab(page, name)).toHaveCount(0);
      await expect(tab(page, 'Everyone')).toHaveAttribute('aria-selected', 'true');
    } finally {
      await tidyUp(page, mark);
    }
  });
}

test('the Type column shows whole chips and counts the others', async ({ page }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 1200, 'the column shows on a wide screen');
  const mark = stamp();
  await devLogin(page, 'officer');
  try {
    const long = `${mark} is as long as a type can ever be here`.slice(0, 40); // the mark first: tidyUp looks for it
    const { id } = await makeType(page, long);
    const people: [string, string[]][] = [
      ['Two', ['speaker', 'mentor']],
      ['All', ['speaker', 'mentor', 'club_support', id]],
      ['Help', ['mentor', 'club_support']],
      ['Support', ['club_support', id]],
      ['Long', [id]],
    ];
    for (const [name, types] of people) await makeContact(page, `${name} ${mark}`, types);
    await page.goto('/contacts');
    await settle(page);
    for (const [name, types] of people) {
      const all = types.map((t) => ({ speaker: 'Speaker', mentor: 'Mentor', club_support: 'Club Support' })[t] ?? long);
      const cell = row(page, `${name} ${mark}`).locator('.contact-type-line');
      await expect(cell).toBeVisible();
      const drawn = await cell.evaluate((el) => {
        const chips = [...el.querySelectorAll('.people-chip:not([data-over])')];
        const rest = el.querySelector('[data-type-rest]');
        const right = Math.max(...[...chips, ...(rest ? [rest] : [])].map((c) => c.getBoundingClientRect().right));
        return {
          names: chips.map((c) => c.textContent),
          cut: chips.map((c) => c.lastElementChild!.scrollWidth > c.lastElementChild!.clientWidth),
          rest: rest?.querySelector('[aria-hidden]')?.textContent ?? '',
          restNames: rest?.querySelector('.visually-hidden')?.textContent ?? '',
          inside: right <= el.getBoundingClientRect().right + 0.5,
        };
      });
      // How many fit depends on the font; whatever it is, the names are whole and the others are counted.
      const shown = drawn.names.length;
      const rest = all.slice(shown);
      expect(shown, name).toBeGreaterThan(0);
      expect(drawn, name).toEqual({
        names: all.slice(0, shown),
        cut: all.slice(0, shown).map((n) => n === long),
        rest: rest.length ? `+${rest.length}` : '',
        restNames: rest.join(', '),
        inside: true,
      });
      if (name === 'Two') expect(shown).toBe(2);
      if (name === 'All' || name === 'Support') expect(rest).toContain(long);
      await expect(row(page, `${name} ${mark}`).locator('td').filter({ has: page.locator('.contact-type-line') })).toHaveAttribute('title', all.join(', '));
    }
  } finally {
    await tidyUp(page, mark);
  }
});

for (const theme of THEMES) {
  test(`many long types scroll in the bar and never widen the page (${theme})`, async ({ page }) => {
    const mark = stamp();
    await useTheme(page, theme);
    await devLogin(page, 'officer');
    try {
      const ids: string[] = [];
      for (const [i, hue] of ['pink', 'brown', 'olive', 'slate', 'coral'].entries()) ids.push((await makeType(page, `Longer type name ${i} ${mark}`, hue)).id);
      await makeContact(page, `Many ${mark}`, ['speaker', ...ids]);
      await page.goto(`/contacts?tab=${ids.at(-1)}`);
      await settle(page);
      await expect(tab(page, `Longer type name 4 ${mark}`)).toBeInViewport({ ratio: 0.99 });
      await expect(page.getByRole('button', { name: 'Add type' })).toBeInViewport({ ratio: 0.99 });
      expect(await overflow(page)).toEqual([]);
      await page.getByRole('button', { name: `Edit type Longer type name 4 ${mark}` }).click();
      await expect(editor(page).getByRole('radio', { name: 'Coral' })).toBeChecked();
      expect(await overflow(page)).toEqual([]);
      await page.goto('/contacts?new=1');
      await expect(page.locator('#contact-new').getByRole('checkbox', { name: 'Speaker' })).toBeChecked();
      expect(await overflow(page)).toEqual([]);
    } finally {
      await tidyUp(page, mark);
    }
  });
}
