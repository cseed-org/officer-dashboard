/** The keys every open menu (role=menu) answers. */

const items = (menu: HTMLElement | null) => [...(menu?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

/** Focuses the first item that can be used, or the first one: its text may say why nothing can. */
export function enterMenu(menu: HTMLElement | null) {
  const all = items(menu);
  (all.find((el) => el.getAttribute('aria-disabled') !== 'true') ?? all[0])?.focus();
}

/** Arrows, Home and End move (over unusable items too, which say why); Escape and Tab close. */
export function onMenuKey(e: KeyboardEvent, menu: HTMLElement | null, close: (refocus: boolean) => void) {
  if (e.key === 'Tab') return close(false);
  if (!['Escape', 'ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
  e.preventDefault();
  if (e.key === 'Escape') return close(true);
  const all = items(menu);
  const at = all.indexOf(document.activeElement as HTMLElement);
  const to = e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : e.key === 'ArrowDown' ? at + 1 : Math.max(at, 0) - 1;
  all[(to + all.length) % all.length]?.focus();
}
