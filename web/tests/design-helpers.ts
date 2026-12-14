import { expect, type Page } from '@playwright/test';

export type Lane = 'todo' | 'doing' | 'review' | 'done';
/** A board lane (To do / Doing / Review / Done); the phone tab with the same data-lane is a button. */
export const lane = (page: Page, l: Lane) => page.locator(`.lane[data-lane="${l}"]`);

export async function create(page: Page, title: string, data: Record<string, unknown> = {}) {
  const res = await page.request.post('/api/design-requests', { data: { title, type: 'poster', brief: 'A clear brief for the design team.', ...data } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request.id as string;
}
export const remove = (page: Page, id: string) => page.request.delete(`/api/design-requests/${id}`).catch(() => {});
