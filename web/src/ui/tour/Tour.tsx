import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { syncScrollLock } from '../components/scrollLock';
import { TOUR_STOPS, type TourViewer } from './steps';
import { findTarget } from './target';
import './tour.css';

type Box = { x: number; y: number; width: number; height: number };
const PAD = 8;
/** How often the spotlight checks that its control is still where it was. */
const FOLLOW_MS = 300;
/** A page that is quick to load shows no "Opening" card first. */
const QUICK_MS = 500;

interface Props {
  at: number;
  /** The stops this tour can show, `at` among them. */
  stops: number[];
  viewer: TourViewer;
  hasBack: boolean;
  hasNext: boolean;
  /** On the way to another stop. Skip still works. */
  moving: boolean;
  /** How long to wait for the stop's control. */
  patience: number;
  onMove: (dir: 1 | -1) => void;
  /** The control never came. */
  onMissing: () => void;
  onEnd: () => void;
}

/**
 * One stop of the tour: a modal card beside the control it is about, with the rest of the page
 * dimmed. While the control is still loading the page isn't dimmed, and the card says what it is
 * waiting for. Arrow keys move, Escape leaves, and the focus stays in the card until the tour ends.
 */
export default function Tour({ at, stops, viewer, hasBack, hasNext, moving, patience, onMove, onMissing, onEnd }: Props) {
  const stop = TOUR_STOPS[at]!;
  const dialog = useRef<HTMLDialogElement>(null);
  const card = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [box, setBox] = useState<Box | null>(null);
  const [found, setFound] = useState(false);
  const [slow, setSlow] = useState(false);
  const [position, setPosition] = useState<{ left: number; top: number } | null>(null);
  const missing = useRef(onMissing);
  missing.current = onMissing;
  /** Being taken down, so its close event isn't the person closing it. */
  const gone = useRef(false);

  useLayoutEffect(() => {
    const before = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
    const d = dialog.current!;
    d.showModal();
    syncScrollLock();
    heading.current?.focus({ preventScroll: true });
    return () => {
      gone.current = true;
      d.close();
      syncScrollLock(d);
      const back = before?.isConnected && before.getClientRects().length ? before : document.getElementById('main');
      back?.focus({ preventScroll: true });
    };
  }, []);

  useEffect(() => {
    if (found) return;
    const t = setTimeout(() => setSlow(true), QUICK_MS);
    const give = setTimeout(() => missing.current(), patience);
    return () => {
      clearTimeout(t);
      clearTimeout(give);
    };
  }, [found]);

  // Where the control is, and the card beside it. It may load late, move, or be drawn anew.
  useLayoutEffect(() => {
    let target: HTMLElement | null = null;
    let frame = 0;
    const measure = () => {
      const el = findTarget(stop);
      if (el !== target) {
        target?.classList.remove('is-tour-target');
        el?.classList.add('is-tour-target');
        target = el;
        if (el) {
          setFound(true);
          const r = el.getBoundingClientRect();
          // The menu and the phone's top bar stay put: scrolling wouldn't move them.
          if (!el.closest('.sidebar, .topbar') && (r.top < 72 || r.bottom > innerHeight - 24)) el.scrollIntoView({ block: 'center', behavior: 'instant' });
        }
      }
      const cw = card.current?.offsetWidth ?? 380;
      const ch = card.current?.offsetHeight ?? 240;
      const place = (left: number, top: number) => {
        const p = { left: Math.round(Math.max(16, Math.min(left, innerWidth - cw - 16))), top: Math.round(Math.max(14, Math.min(top, innerHeight - ch - 14))) };
        setPosition((old) => (old?.left === p.left && old.top === p.top ? old : p));
      };
      if (!el) {
        setBox(null);
        return place((innerWidth - cw) / 2, (innerHeight - ch) / 2);
      }
      const r = el.getBoundingClientRect();
      const x = Math.max(4, r.left - PAD);
      const y = Math.max(4, r.top - PAD);
      const b = { x, y, width: Math.min(innerWidth - 4, r.right + PAD) - x, height: Math.min(innerHeight - 4, r.bottom + PAD) - y };
      setBox((old) => (old && old.x === b.x && old.y === b.y && old.width === b.width && old.height === b.height ? old : b));
      if (viewer.phone) return place((innerWidth - cw) / 2, y + b.height / 2 < innerHeight / 2 ? innerHeight - ch - 14 : 14);
      // Under the control when there is room, else over it, else beside it.
      const under = y + b.height + 14;
      if (under + ch <= innerHeight - 14) return place(x + b.width / 2 < innerWidth / 2 ? x : x + b.width - cw, under);
      if (y - ch - 14 >= 14) return place(x + b.width / 2 < innerWidth / 2 ? x : x + b.width - cw, y - ch - 14);
      return place(x + b.width + 14 + cw <= innerWidth - 16 ? x + b.width + 14 : x - cw - 14, y);
    };
    const update = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    };
    measure();
    const follow = setInterval(update, FOLLOW_MS);
    const size = new ResizeObserver(update);
    if (card.current) size.observe(card.current);
    addEventListener('resize', update);
    addEventListener('scroll', update, true);
    return () => {
      cancelAnimationFrame(frame);
      clearInterval(follow);
      size.disconnect();
      target?.classList.remove('is-tour-target');
      removeEventListener('resize', update);
      removeEventListener('scroll', update, true);
    };
  }, [viewer.phone]);

  const onKey = (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey) {
      // The search and Settings shortcuts would open over the tour.
      if (e.key.toLowerCase() === 'k' || e.key === ',') {
        e.preventDefault();
        e.stopPropagation();
      }
      return;
    }
    if (e.altKey) return;
    if (e.key === 'ArrowRight' && hasNext && !moving) onMove(1);
    else if (e.key === 'ArrowLeft' && hasBack && !moving) onMove(-1);
    else if (e.key === 'Tab') {
      const buttons = Array.from(card.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []);
      const last = e.shiftKey ? buttons[0] : buttons.at(-1);
      const inside = card.current?.contains(document.activeElement);
      if (inside && document.activeElement !== last && !(e.shiftKey && document.activeElement === heading.current)) return;
      e.preventDefault();
      (e.shiftKey ? buttons.at(-1) : buttons[0])?.focus();
    }
  };

  return (
    <dialog
      ref={dialog}
      class="tour"
      tabIndex={-1}
      aria-labelledby="tour-title"
      aria-describedby="tour-text"
      data-tour-dialog
      onKeyDown={onKey}
      onCancel={(e) => {
        e.preventDefault();
        onEnd();
      }}
      // A second Escape can close it without asking.
      onClose={() => !gone.current && onEnd()}
    >
      {box && (
        <svg class="tour-shade" aria-hidden="true" width="100%" height="100%">
          <defs>
            <mask id="tour-mask">
              <rect width="100%" height="100%" fill="white" />
              <rect {...box} rx="12" fill="black" data-tour-hole />
            </mask>
          </defs>
          <rect width="100%" height="100%" fill="rgb(0 0 0 / .62)" mask="url(#tour-mask)" />
          <rect {...box} rx="12" fill="none" stroke="var(--c-blue)" stroke-width="3" />
        </svg>
      )}
      <div
        ref={card}
        class={`tour-card${found || slow ? ' is-shown' : ''}`}
        style={position ? { left: `${position.left}px`, top: `${position.top}px` } : undefined}
        data-tour-step={at + 1}
        data-tour-id={stop.id}
        data-tour-ready={found ? '' : undefined}
      >
        <p class="tour-count small">
          {stops.indexOf(at) + 1} of {stops.length}
        </p>
        <h2 ref={heading} tabIndex={-1} id="tour-title">
          {stop.title}
        </h2>
        <p id="tour-text">{found ? stop.text(viewer) : 'Opening this page…'}</p>
        <ol class="tour-dots" aria-hidden="true">
          {stops.map((i) => (
            <li key={i} class={i < at ? 'is-done' : ''} aria-current={i === at ? 'step' : undefined} />
          ))}
        </ol>
        <div class="tour-actions">
          {(hasNext || !found) && (
            <button class="btn btn--text tour-skip" type="button" onClick={onEnd}>
              Skip tour
            </button>
          )}
          <button class="btn tour-back" type="button" disabled={moving || !hasBack} onClick={() => onMove(-1)}>
            Back
          </button>
          <button class="btn btn--primary" type="button" disabled={moving} onClick={() => (hasNext ? onMove(1) : onEnd())}>
            {moving ? 'Opening…' : hasNext ? 'Next' : 'Finish'}
          </button>
        </div>
      </div>
    </dialog>
  );
}
