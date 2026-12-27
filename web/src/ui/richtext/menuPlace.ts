import type { SlashState } from './editor';

/** Where the slash menu sits, relative to the field: below the caret, or above it (`bottom`). */
export type Menu = { s: SlashState; left: number; top?: number; bottom?: number; max: number };

const MENU_MAX = 300;
const MENU_GAP = 4;

/** The part of the viewport `el` can show: the window, cut by every scrolling or clipping ancestor. */
function visibleBand(el: HTMLElement): { top: number; bottom: number } {
  let top = 0;
  let bottom = window.visualViewport?.height ?? window.innerHeight;
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (!/auto|scroll|hidden|clip/.test(getComputedStyle(p).overflowY)) continue;
    const r = p.getBoundingClientRect();
    top = Math.max(top, r.top);
    bottom = Math.min(bottom, r.bottom);
  }
  return { top, bottom };
}

/** Below the caret when the menu fits there; otherwise on whichever side has more room, capped to it. */
export function placeMenu(s: SlashState, caret: { top: number; bottom: number; left: number }, root: HTMLElement): Menu {
  const box = root.getBoundingClientRect();
  const band = visibleBand(root);
  const below = band.bottom - caret.bottom - MENU_GAP * 2;
  const above = caret.top - band.top - MENU_GAP * 2;
  const left = Math.max(0, Math.min(caret.left - box.left, box.width - 260));
  if (below >= MENU_MAX || below >= above) return { s, left, top: caret.bottom - box.top + MENU_GAP, max: Math.max(96, Math.min(MENU_MAX, below)) };
  return { s, left, bottom: box.bottom - caret.top + MENU_GAP, max: Math.min(MENU_MAX, above) };
}
