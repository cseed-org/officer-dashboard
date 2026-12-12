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
