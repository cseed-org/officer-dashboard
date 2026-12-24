import { expect, test, type Locator, type Page } from '@playwright/test';
import { devLogin, discordId, isPhone, openDialog, openFold, overflow, settle, watchErrors } from './helpers';

/**
 * The record pop-up (Drawer `popup`): centred by default, moved to the side with a toggle this
 * browser remembers, a full sheet on phones. Closing it with unsaved changes asks first.
 */
const popup = (page: Page) => page.locator('dialog#editor');
const ask = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });

async function openNew(page: Page) {
  await page.goto('/events');
  await settle(page);
  await page.locator('[data-new-event]').click();
  await expect(popup(page)).toBeVisible();
  await expect(popup(page).getByLabel('Event name')).toBeVisible();
  await expect.poll(() => popup(page).evaluate((d) => d.getAnimations().length)).toBe(0);
}
const box = async (page: Page) => (await popup(page).boundingBox())!;

test('a record opens in the centre; At the side is remembered; switching keeps what was typed', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await openNew(page);
  const view = page.viewportSize()!;
  if (isPhone(page)) {
    expect(await box(page)).toMatchObject({ x: 0, y: 0, width: view.width, height: view.height });
    await expect(popup(page).getByRole('button', { name: 'At the side' })).toBeHidden();
    return;
  }
  const centre = await box(page);
  expect(Math.round(centre.width)).toBe(680);
  expect(Math.abs(centre.x - (view.width - centre.x - centre.width))).toBeLessThanOrEqual(1);
  expect(Math.abs(centre.y - (view.height - centre.y - centre.height))).toBeLessThanOrEqual(1);
  expect(centre.height).toBeLessThanOrEqual(Math.min(860, view.height - 48));

  await popup(page).getByLabel('Event name').fill('Kept while moving');
  const side = popup(page).getByRole('button', { name: 'At the side' });
  await expect(side).toHaveAttribute('aria-pressed', 'false');
  await side.click();
  await expect(side).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(async () => { const b = await box(page); return [b.x + b.width, b.y, b.height, b.width]; }).toEqual([view.width, 0, view.height, 560]);
  await expect(popup(page).getByLabel('Event name')).toHaveValue('Kept while moving');

  // Remembered for the next record, after a reload.
  await page.reload();
  await settle(page);
  await expect.poll(async () => (await box(page)).height).toBe(view.height);
  await popup(page).getByRole('button', { name: 'In the centre' }).click();
  await expect.poll(async () => Math.round((await box(page)).width)).toBe(680);
  expect(errors).toEqual([]);
});

test('closing with nothing typed closes at once and gives focus back', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  await page.keyboard.press('Escape');
  await expect(popup(page)).toBeHidden();
  await expect(page.locator('[data-new-event]')).toBeFocused();
  await expect(page).toHaveURL(/\/events$/);
});

test('Close, Escape, Cancel, a click outside and Back all ask before losing changes', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await openNew(page);
  const name = popup(page).getByLabel('Event name');
  await name.fill('Not saved yet');

  const ways: Record<string, () => Promise<unknown>> = {
    Close: () => popup(page).getByRole('button', { name: 'Close', exact: true }).click(),
    Cancel: () => popup(page).getByRole('button', { name: 'Cancel', exact: true }).click(),
    Escape: () => page.keyboard.press('Escape'),
    Back: () => page.goBack(),
    ...(isPhone(page) ? {} : { outside: () => page.mouse.click(4, 4) }),
  };
  for (const [way, go] of Object.entries(ways)) {
    await go();
    await expect(ask(page), way).toBeVisible();
    await expect(ask(page).getByRole('button', { name: 'Keep editing' }), way).toBeFocused();
    // Escape on the question means "keep editing", however many times it is pressed.
    await page.keyboard.press('Escape');
    await expect(ask(page), way).toBeHidden();
    await expect(popup(page), way).toBeVisible();
    await expect(name, way).toHaveValue('Not saved yet');
  }
  await expect(page).toHaveURL(/[?&]new=1/);

  await page.keyboard.press('Escape');
  await ask(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/events$/);
  await expect(page.locator('html')).not.toHaveCSS('overflow', 'hidden');

  // The next one starts empty.
  await page.locator('[data-new-event]').click();
  await expect(name).toHaveValue('');
  expect(errors).toEqual([]);
});

test('Back closes a question over the form, and the unsaved form stays', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events?q=hack+night');
  await settle(page);
  await page.locator('[data-event-link="event-hack-night"]').first().click();
  await page.locator('dialog#event-panel [data-edit-event]').click();
  const name = popup(page).getByLabel('Event name');
  await name.fill('Not saved yet');
  await popup(page).getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Delete event' }).click();
  const del = page.locator('dialog#delete');
  await expect(del).toBeVisible();
  await page.goBack();
  await expect(del).toBeHidden();
  await expect(ask(page)).toBeHidden();
  await expect(name).toHaveValue('Not saved yet');
  // One more Back would leave the form, so it asks.
  await page.goBack();
  await expect(ask(page)).toBeVisible();
  await expect(page).toHaveURL(/edit=event-hack-night/);
});

test('a search result asks before it closes an unsaved form', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await openNew(page);
  const name = popup(page).getByLabel('Event name');
  await name.fill('Not saved yet');
  const pick = async () => {
    await page.keyboard.press('Control+k');
    await page.getByRole('combobox', { name: /search/i }).fill('Import a Luma');
    await page.getByRole('option', { name: /Import a Luma CSV/ }).click();
  };
  await pick();
  await expect(ask(page)).toBeVisible();
  await expect(ask(page).getByRole('button', { name: 'Keep editing' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(ask(page)).toBeHidden();
  await expect(name).toHaveValue('Not saved yet');
  await expect(page).toHaveURL(/[?&]new=1/);

  // Discarding carries on to what was picked.
  await pick();
  await ask(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(page.locator('dialog#import-dialog')).toBeVisible();
  await expect(popup(page)).toBeHidden();
  await expect(page).toHaveURL(/[?&]import=1/);
  expect(errors).toEqual([]);
});

test('Escape keeps asking when nothing in the form has the focus', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  await popup(page).getByLabel('Event name').fill('Not saved yet');
  for (let i = 0; i < 3; i++) {
    await page.evaluate(() => (document.activeElement as HTMLElement).blur());
    await page.keyboard.press('Escape');
    await expect(ask(page), `Escape ${i + 1}`).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(ask(page)).toBeHidden();
    await expect(popup(page)).toBeVisible();
  }
});

/** The text editor reads where the cursor went a moment after the key, sooner than anyone presses Back. */
const editorCaughtUp = (page: Page) => page.waitForTimeout(100);

test('after Keep editing the focus is back in the field it came from', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  const name = popup(page).getByLabel('Event name');
  await name.fill('Not saved yet');
  const notes = popup(page).locator('[contenteditable="true"]').first();
  for (const field of [name, notes]) {
    for (const stay of ['the button', 'Escape'] as const) {
      await field.click();
      // Back, as Escape in the description belongs to the text editor.
      await page.goBack();
      await expect(ask(page)).toBeVisible();
      if (stay === 'Escape') await page.keyboard.press('Escape');
      else await ask(page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(ask(page)).toHaveCount(0);
      await expect(field, stay).toBeFocused();
    }
  }
  // Typing goes on where it was, in the middle of a line.
  await notes.click();
  await page.keyboard.type('One three');
  for (let i = 0; i < 'three'.length; i++) await page.keyboard.press('ArrowLeft');
  await editorCaughtUp(page);
  await page.goBack();
  await ask(page).getByRole('button', { name: 'Keep editing' }).click();
  await expect(ask(page)).toHaveCount(0);
  await page.keyboard.type('two ');
  await expect(notes).toHaveText('One two three');
});

/** Types in the middle of what is there, after the question was answered with a press. */
async function typesOn(page: Page, field: Locator, how: 'click' | 'tap' | 'outside') {
  for (let i = 0; i < 'three'.length; i++) await page.keyboard.press('ArrowLeft');
  await editorCaughtUp(page);
  await page.goBack();
  await expect(ask(page)).toBeVisible();
  if (how === 'outside') await page.mouse.click(5, 5);
  else await ask(page).getByRole('button', { name: 'Keep editing' })[how]();
  await expect(ask(page)).toHaveCount(0);
  await expect(field).toBeFocused();
  await page.keyboard.type('two ');
}

for (const how of ['click', 'tap', 'outside'] as const) {
  test(`after a press on Keep editing (${how}) typing goes on where it was`, async ({ page }, info) => {
    test.skip(how === 'tap' && !info.project.use.hasTouch, 'Needs a touch screen');
    await devLogin(page, 'coordinator');
    await openNew(page);
    const name = popup(page).getByLabel('Event name');
    await name.click();
    await page.keyboard.type('One three');
    await typesOn(page, name, how);
    await expect(name).toHaveValue('One two three');

    const notes = popup(page).locator('[contenteditable="true"]').first();
    await notes.click();
    await page.keyboard.type('One three');
    await typesOn(page, notes, how);
    await expect(notes).toHaveText('One two three');

    // No form here has a plain text area yet; the question is the same for one.
    await name.evaluate((el) => el.insertAdjacentHTML('afterend', '<textarea id="plain" aria-label="Plain"></textarea>'));
    const area = popup(page).locator('#plain');
    await area.click();
    await page.keyboard.type('One three');
    await typesOn(page, area, how);
    await expect(area).toHaveValue('One two three');
  });
}

test('after Close or Cancel, Keep editing goes back to the field too', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  const name = popup(page).getByLabel('Event name');
  const notes = popup(page).locator('[contenteditable="true"]').first();
  for (const out of ['Close', 'Cancel']) {
    for (const stay of ['click', 'Escape'] as const) {
      for (const field of [name, notes]) {
        await field.click();
        await page.keyboard.press('Control+a');
        await page.keyboard.type('One three');
        for (let i = 0; i < 'three'.length; i++) await page.keyboard.press('ArrowLeft');
        await editorCaughtUp(page);
        await popup(page).getByRole('button', { name: out, exact: true }).click();
        await expect(ask(page)).toBeVisible();
        if (stay === 'click') await ask(page).getByRole('button', { name: 'Keep editing' }).click();
        else await page.keyboard.press('Escape');
        await expect(ask(page)).toHaveCount(0);
        await expect(field, `${out}, ${stay}`).toBeFocused();
        await page.keyboard.type('two ');
        if (field === name) await expect(field, `${out}, ${stay}`).toHaveValue('One two three');
        else await expect(field, `${out}, ${stay}`).toHaveText('One two three');
      }
    }
  }
});

test('cancelling the file picker does not ask about leaving', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  await popup(page).getByLabel('Event name').fill('Not saved yet');
  await openFold(popup(page), /^Details/);
  // What a browser sends when the picker closes with nothing chosen: it bubbles.
  await popup(page).locator('#ev-cover').evaluate((el) => el.dispatchEvent(new Event('cancel', { bubbles: true })));
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  await expect(ask(page)).toHaveCount(0);
  await expect(popup(page)).toBeVisible();
});

test('closing the tab with unsaved changes asks in the browser’s own words', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  const name = popup(page).getByLabel('Event name');
  await name.click();
  await page.keyboard.type('Not saved yet');
  const question = page.waitForEvent('dialog');
  await page.close({ runBeforeUnload: true });
  const d = await question;
  expect(d.type()).toBe('beforeunload');
  await d.dismiss();
  await expect(name).toHaveValue('Not saved yet');
});

test('the first change is guarded before the next paint', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  const asks = await popup(page).getByLabel('Event name').evaluate(async (el: HTMLInputElement) => {
    el.value = 'N';
    el.dispatchEvent(new Event('input', { bubbles: true }));
    for (let i = 0; i < 20; i++) await null; // the form renders, and nothing is painted yet
    return !dispatchEvent(new Event('beforeunload', { cancelable: true }));
  });
  expect(asks).toBe(true);
});

test('typing a change and undoing it leaves nothing to ask about', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events?edit=event-hack-night');
  await settle(page);
  const name = popup(page).getByLabel('Event name');
  const was = await name.inputValue();
  await name.fill('Something else');
  await name.fill(was);
  await popup(page).getByRole('button', { name: 'Close', exact: true }).click();
  await expect(openDialog(page)).toHaveCount(0);
});

test('focus stays inside, the buttons stay in view while the form scrolls', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await openNew(page);
  await expect(popup(page).locator('#editor-title')).toBeFocused();
  const save = popup(page).getByRole('button', { name: 'Save draft' });
  await expect(save).toBeInViewport({ ratio: 1 });
  await popup(page).locator('.drawer-body').evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await expect(save).toBeInViewport({ ratio: 1 });
  expect(await overflow(page)).toEqual([]);
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press('Tab');
    const inside = await page.evaluate(() => document.activeElement === document.body || !!document.activeElement?.closest('dialog#editor'));
    expect(inside, `after ${i + 1} tabs`).toBe(true);
  }
});

test('an event opens in the centre too, and still opens as a full page', async ({ page }) => {
  test.skip(isPhone(page), 'Phones have one sheet.');
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?q=hack+night');
  await settle(page);
  await page.locator('[data-event-link="event-hack-night"]').first().click();
  const event = page.locator('dialog#event-panel');
  await expect(event).toHaveClass(/drawer--center/);
  await event.getByRole('button', { name: 'Open as full page' }).click();
  await expect(page).toHaveURL(/\/events\/event-hack-night\?q=hack\+night$/);
  await expect(page.locator('dialog.drawer--page[open]')).toBeVisible();
  await page.goBack();
  await expect(event).toHaveClass(/drawer--center/);
  expect(errors).toEqual([]);
});

test('My profile, an invite’s details and the Luma kit open in the centre, and closing gives the focus back', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const digits = discordId();
  const made = await page.request.post('/api/invites', { data: { name: 'Centred Invite', discordId: digits, schoolEmail: `centred.${digits}@example.org`, subteamIds: ['team-events'], method: 'link' } });
  expect(made.ok()).toBe(true);
  const opens = async (id: string) => {
    const panel = page.locator(`dialog#${id}`);
    await expect(panel).toHaveClass(/drawer--center/);
    await expect(panel.locator(`#${id}-title`)).toBeFocused();
    await expect(panel.getByRole('button', { name: 'At the side' })).toBeVisible({ visible: !isPhone(page) });
    return panel;
  };

  await page.goto('/officers?tab=invites');
  await settle(page);
  const name = page.locator(`[data-invite="${digits}"] .person-name`);
  await name.click();
  const invite = await opens('invite-details');
  await page.keyboard.press('Escape');
  await expect(invite).toBeHidden();
  await expect(name).toBeFocused();

  await page.goto('/officers?profile=me');
  const profile = await opens('own-profile');
  await profile.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(profile).toBeHidden();

  await page.goto('/events?id=event-hack-night');
  await settle(page);
  await openDialog(page).getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Open handoff kit' }).click();
  const kit = await opens('handoff');
  await page.goBack();
  await expect(kit).toBeHidden();
});

test('the pop-up moves in, and appears without moving under reduced motion', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const motion = () => popup(page).evaluate((d) => ({ name: getComputedStyle(d).animationName, ms: parseFloat(getComputedStyle(d).animationDuration) * 1000 }));
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await openNew(page);
  const moving = await motion();
  // Phones have a full sheet, which does not move (web/design/spec.md § Tidy).
  if (isPhone(page)) expect(moving.name).toBe('none');
  else {
    expect(moving.name).toBe('popup-in');
    expect(moving.ms).toBeGreaterThan(50);
  }
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await openNew(page);
  expect((await motion()).name).toBe('none');
});
