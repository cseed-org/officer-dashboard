import { expect, test, type Page } from '@playwright/test';
import { devLoginOwner, overflow } from './helpers';
import type { fakeD1 } from './fake-d1';

/**
 * The list of past events and Delete together, against the real server. Only Cloudflare D1 is a
 * stand-in. Runs with compose.e2e-d1.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
test.beforeAll(async () => {
  if (port) d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterAll(() => d1?.close());

/** Calls the real API as the signed-in page. A CSV goes as the import form does. */
const call = (page: Page, method: string, path: string, csv?: { rows: string; event: string; name: string; day: string }) =>
  page.evaluate(
    async ({ method, path, csv }) => {
      let body: FormData | undefined;
      if (csv) {
        body = new FormData();
        for (const [k, v] of Object.entries({ kind: 'luma_guests', lumaEventId: csv.event, eventName: csv.name, eventStartsAt: `${csv.day}T18:00:00-07:00` })) body.append(k, v);
        body.append('file', new File([csv.rows], 'guests.csv', { type: 'text/csv' }));
      }
      const res = await fetch(path, { method, body });
      const text = await res.text();
      if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text}`);
      return text;
    },
    { method, path, csv },
  );

/** Syncs the members. The stand-in has no analytics, so the answer is 502 although D1 was read. */
const sync = async (page: Page, id: string, listed: boolean) => {
  await call(page, 'POST', '/api/cloudflare/sync').catch((e: Error) => expect(e.message).toContain('Some Cloudflare sources could not sync'));
  expect((await call(page, 'GET', `/api/members?q=${id.split('-').pop()}`)).includes(id)).toBe(listed);
};

test('Delete erases the list the officer approved, and asks again when it changed', async ({ page }, info) => {
  const stamp = `${info.project.name}${Date.now().toString(36)}`;
  const [zelda, ben, last] = [`e2e-z-${stamp}`, `e2e-b-${stamp}`, `Quill${stamp}`];
  const mail = `zelda-${stamp}@uw.example`;
  d1.add(zelda, 'Zelda', last, mail);
  d1.add(ben, 'Ben', last, `ben-${stamp}@uw.example`);
  await devLoginOwner(page);
  await sync(page, zelda, true);
  const head = 'api_id,name,email,approval_status\n';
  const [one, two] = [`agent-e2e delete one ${stamp}`, `agent-e2e delete two ${stamp}`];
  const day = (n: number) => `2026-${info.project.name === 'phone' ? '07' : info.project.name === 'tablet' ? '08' : '09'}-${n}`;
  await call(page, 'POST', '/api/events/import', {
    event: `evt-a${stamp}`, name: one, day: day(11),
    rows: `${head}g1-${stamp},Zelda ${last},${mail},approved\ng2-${stamp},Ben ${last},ben-${stamp}@uw.example,approved\ng3-${stamp},Zelda ${last},other-${stamp}@mail.example,approved\n`,
  });

  await page.goto('/members');
  await page.getByLabel('Search members').fill(last);
  await expect(page.locator(`[data-person-row="${zelda}"]`)).toBeVisible();
  await page.getByRole('button', { name: `Actions for Zelda ${last}`, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Delete permanently…' }).click();
  const dialog = page.getByRole('dialog', { name: `Permanently delete Zelda ${last}` });
  const list = dialog.locator('[data-erased-visits]');
  await expect(list.getByRole('heading', { name: 'Erased from past events (1)' })).toBeVisible();
  await expect(list.getByRole('listitem').first()).toContainText(`Zelda ${last} · ${mail}`);
  await expect(list.locator('.members-kept')).toContainText(`Zelda ${last} · other-${stamp}@mail.example (1 row): a guest with the same name, and nobody has said if it is them.`);

  // Another event comes in while the officer reads the list.
  await call(page, 'POST', '/api/events/import', { event: `evt-b${stamp}`, name: two, day: day(12), rows: `${head}g4-${stamp},Zelda ${last},${mail},approved\n` });
  const typed = dialog.getByLabel(`Type “Zelda ${last}” to confirm`);
  const go = dialog.getByRole('button', { name: 'Delete permanently' });
  await typed.fill(`Zelda ${last}`);
  await go.click();
  await expect(dialog.getByRole('alert')).toContainText('Nothing was deleted: what Delete erases on past events has changed');
  await expect(list.getByRole('heading', { name: 'Erased from past events (2)' })).toBeVisible();
  await expect(list).toContainText(two);
  await expect(dialog.getByText(/changed/)).toHaveCount(1);
  await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 0.9 });
  await expect(typed).toHaveValue('');
  await expect(go).toBeDisabled();
  expect([d1.rows(zelda), d1.state.deletes]).toEqual([2, 0]);
  await page.screenshot({ path: info.outputPath('list-changed.png'), animations: 'disabled' });
  expect(await overflow(page)).toEqual([]);

  // D1 refuses: they stay in D1, and the same dialog can try again.
  d1.state.refuse = 'DELETE FROM';
  await typed.fill(`Zelda ${last}`);
  await go.click();
  await expect(dialog.getByRole('alert')).toContainText('Nothing is known to have changed');
  expect(d1.rows(zelda)).toBe(2);
  d1.state.refuse = '';
  await expect(go).toBeEnabled();
  await go.click();
  const result = page.locator('[data-member-outcome]');
  await expect(result).toContainText(`Zelda ${last} is permanently deleted.`);
  await expect(result).toContainText(`1 past event row under other-${stamp}@mail.example was left`);
  expect([d1.rows(zelda), d1.rows(ben)]).toEqual([0, 2]);

  // Gone here too, and a sync or the same guest list again doesn't bring them back.
  await sync(page, zelda, false);
  await call(page, 'POST', '/api/events/import', { event: `evt-b${stamp}`, name: two, day: day(12), rows: `${head}g4-${stamp},Zelda ${last},${mail},approved\ng5-${stamp},Ben ${last},ben-${stamp}@uw.example,approved\n` });
  const members = await call(page, 'GET', `/api/members?q=${last}`);
  expect(members).toContain(ben);
  expect(members).not.toContain(zelda);
  const reviews = await call(page, 'GET', '/api/people/reviews');
  expect(reviews).not.toContain(mail);
  expect(await call(page, 'GET', `/api/members?removed=yes&q=${zelda}`)).not.toContain(zelda);
});

test('Remove names the duplicates that are in the way, then takes every row and puts each one back', async ({ page }, info) => {
  const stamp = `${info.project.name}${Date.now().toString(36)}`;
  const [nora, twin, trio, last] = [`e2e-n-${stamp}`, `e2e-t-${stamp}`, `e2e-u-${stamp}`, `Fern${stamp}`];
  d1.add(nora, 'Nora', last, `nora-${stamp}@uw.example`);
  d1.add(twin, 'Nora', `${last} Twin`, `twin-${stamp}@uw.example`);
  d1.add(trio, 'Nora', `${last} Trio`, `trio-${stamp}@uw.example`);
  d1.duplicate(twin, nora);
  d1.duplicate(trio, nora);
  const emails = [`nora.alt-${stamp}@mail.example`, `nora.old-${stamp}@mail.example`];
  for (const email of emails) d1.contact(nora, email);
  await devLoginOwner(page);
  await sync(page, nora, true);

  await page.goto('/members');
  await page.getByLabel('Search members').fill(last);
  await expect(page.locator(`[data-person-row="${nora}"]`)).toBeVisible();
  await page.getByRole('button', { name: `Actions for Nora ${last}`, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Remove…' }).click();
  const dialog = page.getByRole('dialog', { name: `Remove Nora ${last}`, exact: true });
  const go = dialog.getByRole('button', { name: 'Remove', exact: true });
  await go.click();
  await expect(dialog.getByRole('alert')).toHaveText(
    `Nothing was changed: 2 other records are marked as duplicates of this member (Nora ${last} Twin, ID ${twin}; Nora ${last} Trio, ID ${trio}). Remove those first, or ask whoever runs the membership site to take the marks off.`,
  );
  await expect(dialog.getByRole('alert')).toBeInViewport({ ratio: 1 });
  await expect(go).toBeInViewport({ ratio: 1 });
  await page.screenshot({ path: info.outputPath('duplicates.png'), animations: 'disabled' });
  expect(await overflow(page)).toEqual([]);
  expect([d1.rows(nora), d1.contacts(nora)]).toEqual([2, emails]);

  // Once those are gone, the same dialog can try again, and the notice can undo it.
  const remove = (id: string) =>
    page.evaluate(async (id) => (await fetch(`/api/members/${id}/remove`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' })).status, id);
  expect([await remove(twin), await remove(trio)]).toEqual([200, 200]);
  await go.click();
  const result = page.locator('[data-member-outcome]');
  await expect(result).toContainText(`Nora ${last} is removed.`);
  expect([d1.rows(nora), d1.contacts(nora)]).toEqual([0, []]);
  await result.getByRole('button', { name: 'Undo' }).click();
  await expect(result).toContainText('is a member again');
  expect([d1.rows(nora), d1.contacts(nora)]).toEqual([2, emails]);
});
