/** Is nothing in the way of the tour: no pop-up, menu or intro, nothing typed, and the page in view? */
const POPUPS = 'dialog[open]:not([data-tour-dialog]), [aria-modal="true"], [role="menu"], html.nav-open, .blocks.is-editing';
const TYPING = 'input:not([type="checkbox"], [type="radio"], [type="hidden"], [type="button"], [type="submit"], [type="reset"], [type="range"], [type="color"]), textarea, [contenteditable="true"]';
const shown = (el: Element) => el.getClientRects().length > 0;
const typed = (el: Element) => !!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement ? el.value : el.textContent).trim();

export function calm(): boolean {
  if (document.hidden) return false;
  if (Array.from(document.querySelectorAll(POPUPS)).some(shown)) return false;
  return !Array.from(document.querySelectorAll(TYPING)).some((el) => shown(el) && (el === document.activeElement || typed(el)));
}
