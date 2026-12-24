import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';

/** True at phone width, where cards become bottom sheets and the grids become an agenda. */
export function useNarrow(query = '(max-width: 767px)'): boolean {
  const [narrow, setNarrow] = useState(() => typeof matchMedia !== 'undefined' && matchMedia(query).matches);
  useEffect(() => {
    const mq = matchMedia(query);
    const on = () => setNarrow(mq.matches);
    on();
    mq.addEventListener('change', on);
    return () => mq.removeEventListener('change', on);
  }, [query]);
  return narrow;
}

const GAP = 8;

/**
 * A compact card beside the thing it describes (Google Calendar style). It is a non-modal
 * <dialog>: Escape closes it, and so does a press outside it when `outsideClose` is on. The
 * title (`[data-pop-title]`) takes focus on open and focus goes back to the opener on close. At
 * phone width CSS turns it into a bottom sheet over a scrim, so the position is ignored there.
 */
export function AnchoredCard({
  id,
  anchor,
  onClose,
  outsideClose = true,
  className,
  watch,
  children,
}: {
  id: string;
  /** The element to sit beside; read on open, on resize and when the grid scrolls. */
  anchor: () => HTMLElement | null;
  onClose: () => void;
  outsideClose?: boolean;
  className?: string;
  /** Re-place the card when this changes (the item shown, the size of its content). */
  watch?: unknown;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const anchorRef = useRef(anchor);
  anchorRef.current = anchor;
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);

  const place = () => {
    const card = ref.current;
    if (!card) return;
    if (matchMedia('(max-width: 767px)').matches) return setPos(null);
    const a = anchorRef.current()?.getBoundingClientRect();
    const w = card.offsetWidth;
    const h = card.offsetHeight;
    const vw = document.documentElement.clientWidth;
    const vh = window.innerHeight;
    if (!a || (a.width === 0 && a.height === 0)) return setPos({ top: Math.max(GAP, (vh - h) / 2), left: Math.max(GAP, (vw - w) / 2) });
    const clampTop = (t: number) => Math.min(Math.max(t, GAP), Math.max(GAP, vh - h - GAP));
    const clampLeft = (l: number) => Math.max(GAP, Math.min(l, vw - w - GAP));
    // Beside the item (right, then left); else below or above it; else wherever it fits.
    if (a.right + GAP + w <= vw - GAP) return setPos({ top: Math.round(clampTop(a.top)), left: Math.round(a.right + GAP) });
    if (a.left - GAP - w >= GAP) return setPos({ top: Math.round(clampTop(a.top)), left: Math.round(a.left - GAP - w) });
    const left = Math.round(clampLeft(a.left));
    if (a.bottom + GAP + h <= vh - GAP) return setPos({ top: Math.round(a.bottom + GAP), left });
    if (a.top - GAP - h >= GAP) return setPos({ top: Math.round(a.top - GAP - h), left });
    setPos({ top: Math.round(clampTop(a.top)), left });
  };

  useLayoutEffect(place, [watch]);
  const placed = !!pos;
  const opener = useRef<HTMLElement | null>(null);
  // At once: later it would take the focus from a field already in use. From tablet up the card can't take it until it is placed.
  useLayoutEffect(() => {
    opener.current ??= document.activeElement as HTMLElement | null;
    if (!ref.current?.contains(document.activeElement)) ref.current?.querySelector<HTMLElement>('[data-pop-title]')?.focus({ preventScroll: true });
  }, [placed]);
  useEffect(() => {
    const again = () => place();
    window.addEventListener('resize', again);
    // The grid scrolls inside its own region: keep the card with its anchor.
    document.addEventListener('scroll', again, true);
    const card = ref.current;
    const ro = card && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(again) : null;
    if (card) ro?.observe(card);
    return () => {
      window.removeEventListener('resize', again);
      document.removeEventListener('scroll', again, true);
      ro?.disconnect();
    };
  }, []);

  // At once, like the focus: a later listener would miss an Escape pressed as soon as the card has it.
  useLayoutEffect(() => {
    const key = (e: KeyboardEvent) => {
      // A card that guards typed input (the editor) closes only from its own Close or Cancel.
      if (e.key === 'Escape' && outsideClose && !e.defaultPrevented && !document.querySelector('dialog[open]:modal')) {
        e.preventDefault();
        closeRef.current();
      }
    };
    const press = (e: PointerEvent) => {
      const t = e.target as Element | null;
      if (!outsideClose || !t || ref.current?.contains(t) || t.closest('dialog:modal')) return;
      // Another event or day opens its own card from its click; don't fight it.
      closeRef.current();
    };
    document.addEventListener('keydown', key);
    document.addEventListener('pointerdown', press, true);
    return () => {
      document.removeEventListener('keydown', key);
      document.removeEventListener('pointerdown', press, true);
    };
  }, [outsideClose]);
  // A passive effect's cleanup is skipped when the card closes before it is painted. This one runs with the card still in the page, so it waits for it to go.
  useLayoutEffect(
    () => () => queueMicrotask(() => {
      const target = opener.current?.isConnected && opener.current !== document.body ? opener.current : anchorRef.current();
      if (target?.isConnected && !document.querySelector('dialog[open]')) target.focus({ preventScroll: true });
    }),
    [],
  );

  return (
    <>
      <div class="oc-scrim" onClick={() => outsideClose && closeRef.current()} aria-hidden="true" />
      <dialog
        ref={ref}
        open
        id={id}
        class={`oc-pop${className ? ` ${className}` : ''}`}
        aria-labelledby={`${id}-title`}
        style={pos ? { top: `${pos.top}px`, left: `${pos.left}px` } : undefined}
        data-placed={pos ? 'true' : undefined}
      >
        {children}
      </dialog>
    </>
  );
}
