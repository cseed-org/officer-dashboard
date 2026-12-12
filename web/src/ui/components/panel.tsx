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

/** Why a save failed. Put it by the button that was pressed; it scrolls itself into view. */
export function Failed({ children }: { children: ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.scrollIntoView({ block: 'nearest' }), [children]);
  return (
    // Clear of the top bar when the record is a full page.
    <div ref={ref} data-failed style={{ scrollMargin: '72px 0 24px' }}>
      <Notice tone="negative">{children}</Notice>
    </div>
  );
}
