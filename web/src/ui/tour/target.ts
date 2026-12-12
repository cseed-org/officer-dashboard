import type { TourStop } from './steps';

const visible = (el: Element) => {
  const r = el.getBoundingClientRect();
  return r.width > 0 && r.height > 0 && r.right > 0 && r.left < innerWidth;
};
/** The control a stop points at, or null while it isn't on the screen. */
export function findTarget(stop: TourStop): HTMLElement | null {
  for (const s of stop.targets) {
    const el = Array.from(document.querySelectorAll<HTMLElement>(s)).find(visible);
    if (el) return el;
  }
  return null;
}
