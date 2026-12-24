import { createContext } from 'preact';
import { useContext } from 'preact/hooks';

/** What a link or the search asked for inside the open panel. */
export interface PanelPlace {
  /** The setting's label, as the search found it, or `#id` for a place without one. */
  word?: string;
  /** The id of the element an old address names. */
  anchor?: string;
  create?: boolean;
}
export const PlaceContext = createContext<PanelPlace>({});
/** For a panel with parts that aren't drawn until chosen (tabs, a form): which one to start on. */
export const usePlace = () => useContext(PlaceContext);

const LABELS = '.field-label, .choice-title, .sr b, .sl-m > b, .sl-l, .fold-title, .sh > span, legend, .segment, .sth-l, .team-permission .cell-title, h3, h4, label, .btn';
const BOX = '.field, .team-permission, .sr, .choice, .sl li, .fold, .sh, .sseg, .sth-row, fieldset';

function find(root: HTMLElement, { word, anchor }: PanelPlace): HTMLElement | null {
  const id = anchor ?? (word!.startsWith('#') ? word!.slice(1) : null);
  if (id) {
    const el = document.getElementById(id);
    return el && root.contains(el) ? el : null;
  }
  const want = word!.toLowerCase();
  const labels = Array.from(root.querySelectorAll<HTMLElement>(LABELS)).map((el) => [el, (el.textContent ?? '').trim().replace(/^\d+\. /, '').toLowerCase()] as const);
  const hit = labels.find(([, t]) => t === want) ?? labels.find(([, t]) => t.startsWith(want));
  return hit ? hit[0].closest<HTMLElement>(BOX) ?? hit[0] : null;
}

/**
 * Bring a setting into view and mark it, opening the closed section it is in. Panels load their
 * data after they open, so it keeps looking (and keeps the setting in view while things above it
 * grow) until the person scrolls or types, or four seconds pass. Returns the stop.
 */
export function reveal(root: HTMLElement, place: PanelPlace): () => void {
  if (!place.word && !place.anchor) return () => {};
  let marked: HTMLElement | null = null;
  const look = () => {
    const el = find(root, place);
    if (!el) return;
    for (let s = el.closest<HTMLElement>('.fold:not(.is-open)'); s; s = s.parentElement?.closest<HTMLElement>('.fold:not(.is-open)') ?? null) s.querySelector<HTMLElement>('.fold-btn')?.click();
    for (let d = el.closest('details:not([open])'); d; d = d.parentElement?.closest('details:not([open])') ?? null) (d as HTMLDetailsElement).open = true;
    // On a phone the audit log's filters wait behind their button.
    el.closest('.tools-filters[data-expanded="false"]')?.parentElement?.querySelector<HTMLElement>('.tools-filter-toggle')?.click();
    if (marked !== el) marked?.removeAttribute('data-found');
    marked = el;
    el.setAttribute('data-found', '');
    el.scrollIntoView({ block: place.anchor ? 'start' : 'center' });
  };
  const changed = new MutationObserver(look);
  const grew = new ResizeObserver(look);
  const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const;
  const stop = () => {
    clearTimeout(timer);
    changed.disconnect();
    grew.disconnect();
    for (const name of events) root.removeEventListener(name, stop);
  };
  const timer = setTimeout(stop, 4000);
  look();
  changed.observe(root, { childList: true, subtree: true });
  for (const child of Array.from(root.children)) grew.observe(child);
  for (const name of events) root.addEventListener(name, stop, { passive: true });
  return () => {
    stop();
    marked?.removeAttribute('data-found');
  };
}
