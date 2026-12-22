import { expect, type Page } from '@playwright/test';

export type Lane = 'todo' | 'doing' | 'review' | 'done';
/** A board lane (To do / Doing / Review / Done); the phone tab with the same data-lane is a button. */
export const lane = (page: Page, l: Lane) => page.locator(`.lane[data-lane="${l}"]`);

export async function create(page: Page, title: string, data: Record<string, unknown> = {}) {
  const res = await page.request.post('/api/design-requests', { data: { title, type: 'poster', brief: 'A clear brief for the design team.', ...data } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request.id as string;
}
export const remove = (page: Page, id: string) => page.request.delete(`/api/design-requests/${id}`);
/** On phones only the chosen lane shows: open its tab first. */
export async function showLane(page: Page, l: Lane) {
  const tab = page.locator(`.board-tab[data-lane="${l}"]`);
  if (await tab.isVisible()) await tab.click();
}
/** The stage the server has it in. */
export const stage = async (page: Page, id: string) => (await (await page.request.get(`/api/design-requests/${id}`)).json()).request.stage as string;
