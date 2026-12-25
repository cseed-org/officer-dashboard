/** For record panels made of several parts (a decision, a date, files), each with its own buttons. */
import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { Notice } from './states';

/**
 * Tell the panel about one of its parts while `on`: something typed there, or a save that is
 * running. A Drawer listens to one useDrawerForm, so the panel calls that once for all its parts.
 */
export function useTell(on: boolean, tell: (on: boolean) => void) {
  useLayoutEffect(() => {
    if (!on) return;
    tell(true);
    return () => tell(false);
  }, [on]);
}

/** Scroll a message into view, clear of the top bar when the record is a full page. */
function see(el: HTMLElement | null) {
  if (!el) return;
  el.style.scrollMargin = '72px 0 24px';
  el.scrollIntoView({ block: 'nearest' });
}
/** Scroll a field's error into view when it appears: it can be under the fold. */
export function useSeen(id: string, error: string | undefined) {
  useEffect(() => {
    if (error) see(document.getElementById(id));
  }, [error]);
}

/**
 * Put the focus back in a field whose save failed. Saving turns the field and its button off, which
 * drops the focus. Anyone who has gone on to something else keeps their place.
 */
export function useFieldBack(id: string, failed: boolean) {
  useEffect(() => {
    if (failed && nowhere()) document.getElementById(id)?.focus({ preventScroll: true });
  }, [failed]);
}
/** The focus is on nothing in particular: lost to a button that went off, or kept by the dialog's heading while it saved. */
export function nowhere() {
  const at = document.activeElement;
  return !at || at === document.body || at instanceof HTMLDialogElement || at.matches('dialog h2[tabindex="-1"]');
}

/** Why a save failed. Put it by the button that was pressed; it scrolls itself into view. */
export function Failed({ children }: { children: ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => see(ref.current), [children]);
  return (
    <div ref={ref} data-failed>
      <Notice tone="negative">{children}</Notice>
    </div>
  );
}

/** The answered buttons are gone: on to the next question, or the heading when it was the last. */
export function focusNext(list: HTMLElement | null, answered: string) {
  const heading = list?.closest('section, dialog')?.querySelector<HTMLElement>('[tabindex="-1"]');
  // As they are now: the list may be read again, without the answered one, before the focus moves.
  const rows = [...(list?.querySelectorAll<HTMLElement>('[data-match]') ?? [])];
  const at = rows.findIndex((row) => row.dataset.match === answered);
  requestAnimationFrame(() => requestAnimationFrame(() => {
    if (!nowhere()) return;
    const next = [...rows.slice(at + 1), ...rows.slice(0, Math.max(at, 0))].filter((row) => row.isConnected).map((row) => row.querySelector<HTMLElement>('button:enabled')).find(Boolean);
    const target = next ?? (heading?.isConnected ? heading : document.getElementById('main'));
    target?.focus({ preventScroll: !next });
  }));
}
