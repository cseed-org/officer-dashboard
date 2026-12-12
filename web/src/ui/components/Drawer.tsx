import { createContext, type ComponentChildren } from 'preact';
import { TimezonePendingNotice } from './TimezonePendingNotice';
import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from './Icon';
import { navigate, useSearch } from '../../lib/nav';
import { listUrl, pageOf, recordAt, recordHref, routeFor } from '../../lib/records';

/** Side panels: drag or arrow-key width, from 380px to 85% of the window. Past that a record opens as a page. */
export const DRAWER_MIN = 380;
export const DRAWER_MAX = 0.85;
const widthKey = (id: string) => `cseed-drawer-w:${id}`;
const maxWidth = () => Math.round(innerWidth * DRAWER_MAX);
const clampWidth = (w: number) => Math.max(DRAWER_MIN, Math.min(maxWidth(), Math.round(w)));
function savedWidth(id: string): number | null {
  try {
    const w = Number(localStorage.getItem(widthKey(id)));
    return w >= DRAWER_MIN ? w : null;
  } catch {
    return null;
  }
}
function saveWidth(id: string, w: number | null) {
  try {
    if (w === null) localStorage.removeItem(widthKey(id));
    else localStorage.setItem(widthKey(id), String(w));
  } catch {
    /* private mode: this visit only */
  }
}

/** A drawer's full-page link and its controls; null outside a drawer or without a record. */
const PageContext = createContext<{ href: string; page: boolean; expand: () => void; collapse: () => void } | null>(null);

/** The labelled page buttons (the label hides below 640px; the accessible name stays). */
function PageButton({ icon, label, data, onClick }: { icon: 'check' | 'link' | 'panel-right'; label: string; data: string; onClick: () => void }) {
  return (
    <button type="button" class="btn btn--text record-btn" aria-label={label} title={label} {...{ [data]: '' }} onClick={onClick}>
      <Icon name={icon} />
      <span class="record-btn-label" aria-hidden="true">
        {label}
      </span>
    </button>
  );
}

/**
 * Open as full page (in a panel), or Copy link and Open in side panel (on the page). Drawer's
 * header has them; a `bare` drawer's own header places them (PersonDrawer).
 */
export function DrawerPageButtons() {
  const c = useContext(PageContext);
  const [copied, setCopied] = useState(false);
  if (!c) return null;
  if (!c.page) {
    return (
      <button type="button" class="icon-btn" data-drawer-expand aria-label="Open as full page" title="Open as full page (Ctrl+Enter)" aria-keyshortcuts="Control+Enter Meta+Enter" onClick={c.expand}>
        <Icon name="expand" />
      </button>
    );
  }
  const copy = () => {
    const done = () => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    };
    navigator.clipboard?.writeText(new URL(c.href, location.origin).href).then(done, () => {});
  };
  return (
    <>
      <PageButton icon={copied ? 'check' : 'link'} label={copied ? 'Link copied' : 'Copy link'} data="data-drawer-copy-link" onClick={copy} />
      <PageButton icon="panel-right" label="Open in side panel" data="data-drawer-collapse" onClick={c.collapse} />
    </>
  );
}

/**
 * Keeps a modal dialog open while `held` (a write is running), so its outcome is always seen.
 * Preventing `cancel` isn't enough: disabling the pressed button drops the focus, and the browser
 * closes the dialog on the next Escape whatever the page says. So Escape is stopped before the
 * dialog sees it, and the focus goes to the dialog. `reopen` in onClose covers any other way out.
 */
export function useHeldOpen(ref: { current: HTMLDialogElement | null }, held: boolean) {
  // Right with what is on screen: an effect's cleanup runs a moment after the outcome shows.
  const now = useRef(held);
  now.current = held;
  useLayoutEffect(() => {
    const d = ref.current;
    if (!held || !d?.open) return;
    const stop = (e: KeyboardEvent) => now.current && e.key === 'Escape' && e.preventDefault();
    document.addEventListener('keydown', stop, true);
    if (!d.contains(document.activeElement) || (document.activeElement as HTMLButtonElement).disabled) d.querySelector<HTMLElement>('[tabindex="-1"]')?.focus();
    return () => document.removeEventListener('keydown', stop, true);
  }, [held]);
  return {
    /** True when the dialog closed while held, and is open again. */
    reopen() {
      const d = ref.current;
      if (!held || !d?.isConnected) return false;
      if (!d.open) d.showModal();
      return true;
    },
  };
}

/**
 * Slide-over panel on a native modal <dialog>: focus is trapped while open, Escape and the
 * backdrop close it, the heading takes focus on open and focus returns to the opener.
 *
 * Side panels (`kind="drawer"`) resize from their left edge (drag, or the arrow keys on the
 * handle) and remember the width per panel `id` in this browser; phones keep full-screen sheets.
 * With `record`, the URL parameter that names the panel's record, the panel also opens as a
 * full page at the record's own link (lib/records.ts): the header button, Ctrl/Cmd+Enter, or a
 * drag past 85%. On that link the same dialog shows in the page, non-modal, and the list is hidden.
 */
export function Drawer({
  open,
  onClose,
  title,
  eyebrow,
  id,
  size = 'md',
  kind = 'drawer',
  dismissible = true,
  bare = false,
  record,
  className,
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: ComponentChildren;
  eyebrow?: ComponentChildren;
  id: string;
  size?: 'md' | 'lg';
  /** `dialog` centres it (CSV import); `drawer` slides in from the right. */
  kind?: 'drawer' | 'dialog';
  dismissible?: boolean;
  /**
   * Render no header or body wrapper: the children draw their own (PersonDrawer's hero). They
   * must include the `#${id}-title` heading (tabIndex -1), which takes focus on open, and a
   * close button.
   */
  bare?: boolean;
  /** The query parameter naming this panel's record (`id`, `person`): gives it a full page. */
  record?: string;
  className?: string;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  /** Set while switching between panel and page: the close() that switch makes is not a close. */
  const switching = useRef(false);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const held = useHeldOpen(ref, open && !dismissible);

  // The record's full-page link, and whether this is it.
  const search = useSearch();
  const path = typeof location === 'undefined' ? '' : location.pathname;
  const route = kind === 'drawer' && record && path ? routeFor(pageOf(path), record) : undefined;
  const recordId = route ? search.get(route.param) : null;
  const href = route && recordId ? recordHref(route, recordId) : null;
  const here = path ? recordAt(path) : null;
  const page = open && !!href && here?.route === route && here?.id === recordId;
  const expand = () => href && navigate(recordHref(route!, recordId!, listUrl(new URL(location.href)).searchParams));
  const collapse = () => {
    const u = listUrl(new URL(location.href));
    navigate(u.pathname + u.search);
  };
  /** The list the page belongs to (Back to Events). */
  const back = () => {
    const u = listUrl(new URL(location.href));
    if (route) u.searchParams.delete(route.param);
    return u.pathname + u.search;
  };

  // Remembered width (desktop and tablet).
  const resizable = kind === 'drawer';
  const [width, setWidth] = useState<number | null>(null);
  /** While dragging: the width under the pointer, and whether letting go opens the page. */
  const [drag, setDrag] = useState<{ w: number; snap: boolean } | null>(null);
  /** The rendered width, for the handle's aria-valuenow. */
  const [shown, setShown] = useState<number | undefined>();
  const [max, setMax] = useState<number | undefined>();
  const measure = () =>
    requestAnimationFrame(() => {
      setMax(maxWidth());
      if (ref.current?.open) setShown(Math.round(ref.current.getBoundingClientRect().width));
    });
  // The saved width can exceed 85% of a smaller window (CSS clamps it): re-measure on resize.
  useEffect(() => {
    if (!open || !resizable) return;
    addEventListener('resize', measure);
    return () => removeEventListener('resize', measure);
  }, [open, resizable]);
  useEffect(() => setWidth(resizable ? savedWidth(id) : null), [id, resizable]);
  const commitWidth = (w: number | null) => {
    setWidth(w);
    saveWidth(id, w);
    measure();
  };

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    const html = document.documentElement;
    const focusTitle = () => requestAnimationFrame(() => d.querySelector<HTMLElement>(`#${id}-title`)?.focus());
    const modal = d.matches(':modal');
    if (open && !page && !modal) {
      if (d.open) {
        switching.current = true; // leaving the page
        d.close();
      } else opener.current = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
      d.showModal();
      html.classList.add('has-modal');
      focusTitle();
      measure();
    } else if (open && page && (modal || !d.open)) {
      if (d.open) {
        switching.current = true;
        d.close();
      }
      d.show();
      html.classList.toggle('has-modal', !!document.querySelector('dialog:modal'));
      scrollTo(0, 0);
      focusTitle();
    } else if (!open && d.open) {
      d.close();
    }
  }, [open, page, id]);

  useEffect(() => {
    const own = ref.current;
    return () => {
      document.documentElement.classList.toggle('has-modal', Array.from(document.querySelectorAll('dialog:modal')).some((d) => d !== own));
    };
  }, []);

  useEffect(() => {
    if (!page || typeof title !== 'string') return;
    const before = document.title;
    document.title = `${title} · CSEED officers`;
    return () => {
      document.title = before;
    };
  }, [page, title]);

  const onPointerDown = (e: PointerEvent) => {
    const d = ref.current;
    if (e.button !== 0 || !d) return;
    e.preventDefault();
    const handle = e.currentTarget as HTMLElement;
    handle.setPointerCapture(e.pointerId);
    let w = clampWidth(d.getBoundingClientRect().width);
    let past = false;
    const move = (ev: PointerEvent) => {
      const want = innerWidth - ev.clientX;
      past = !!href && want > maxWidth() + 24;
      w = clampWidth(want);
      setDrag({ w, snap: past });
    };
    const up = () => {
      handle.removeEventListener('pointermove', move);
      handle.removeEventListener('pointerup', up);
      handle.removeEventListener('pointercancel', up);
      setDrag(null);
      if (past) expand();
      else commitWidth(w);
    };
    handle.addEventListener('pointermove', move);
    handle.addEventListener('pointerup', up);
    handle.addEventListener('pointercancel', up);
  };
  const onResizeKey = (e: KeyboardEvent) => {
    const d = ref.current;
    if (!d) return;
    const now = Math.round(d.getBoundingClientRect().width);
    const step = e.shiftKey ? 64 : 16;
    let n: number | null = null;
    if (e.key === 'ArrowLeft') n = now + step;
    else if (e.key === 'ArrowRight') n = now - step;
    else if (e.key === 'Home') n = DRAWER_MIN;
    else if (e.key === 'End') n = maxWidth();
    if (n === null) return;
    e.preventDefault();
    commitWidth(clampWidth(n));
  };

  const shownWidth = drag?.w ?? width;
  const sized = resizable && !page && shownWidth !== null;
  const closeButton = (
    <button type="button" class="icon-btn" aria-label="Close" disabled={!dismissible} onClick={() => ref.current?.close()}>
      <Icon name="close" />
    </button>
  );
  // A full page's own bar: back to its list, Copy link and Open in side panel (no close button).
  const pageBar =
    page && route ? (
      <nav class="record-bar" aria-label="Page">
        <a
          class="record-back"
          href={back()}
          data-record-back
          onClick={(e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            navigate(back());
          }}
        >
          <Icon name="chevron-down" size={16} />
          Back to {route.label}
        </a>
        <div class="record-bar-tools">
          <DrawerPageButtons />
        </div>
      </nav>
    ) : null;
  const ctx = href && route && recordId ? { href, page, expand, collapse } : null;

  return (
    <PageContext.Provider value={ctx}>
      <dialog
        ref={ref}
        id={id}
        class={`${kind} ${kind}--${size}${page ? ` ${kind}--page` : ''}${sized ? ' is-sized' : ''}${drag ? ' is-resizing' : ''}${drag?.snap ? ' is-snap' : ''}${className ? ` ${className}` : ''}`}
        style={sized ? { '--drawer-w': `${shownWidth}px` } : undefined}
        aria-labelledby={`${id}-title`}
        data-record-page={page ? '' : undefined}
        onClose={() => {
          if (switching.current) {
            switching.current = false;
            return;
          }
          if (open && held.reopen()) return;
          if (!document.querySelector('dialog:modal')) document.documentElement.classList.remove('has-modal');
          if (opener.current?.isConnected) opener.current.focus();
          opener.current = null;
          closeRef.current();
        }}
        onCancel={(e) => {
          if (!dismissible) e.preventDefault();
        }}
        onClick={(e) => {
          if (dismissible && !page && e.target === ref.current) ref.current?.close();
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.defaultPrevented && ctx && !page) {
            e.preventDefault();
            expand();
          }
        }}
      >
        {bare ? (
          <div class={`${kind}-inner`}>
            {pageBar}
            {open ? children : null}
          </div>
        ) : (
          <div class={`${kind}-inner`}>
            {pageBar}
            <header class={`${kind}-head`}>
              <div class={`${kind}-heading`}>
                {eyebrow && <span class="eyebrow">{eyebrow}</span>}
                <h2 id={`${id}-title`} tabIndex={-1}>
                  {title}
                </h2>
              </div>
              {page ? null : kind === 'drawer' ? (
                <div class="drawer-tools">
                  <DrawerPageButtons />
                  {closeButton}
                </div>
              ) : (
                closeButton
              )}
            </header>
            <div class={`${kind}-body`}>
              {open && <TimezonePendingNotice />}
              {open ? children : null}
            </div>
          </div>
        )}
        {resizable && !page && (
          <div
            class="drawer-resize"
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize panel"
            aria-controls={id}
            aria-valuemin={DRAWER_MIN}
            aria-valuemax={max}
            aria-valuenow={drag?.w ?? shown}
            tabIndex={0}
            title={href ? 'Drag to resize · drag all the way to open as a page' : 'Drag to resize'}
            onPointerDown={onPointerDown}
            onKeyDown={onResizeKey}
            onDblClick={() => commitWidth(null)}
          >
          </div>
        )}
        {drag?.snap && (
          <span class="drawer-snap-hint" aria-hidden="true">
            Release to open as a page
          </span>
        )}
      </dialog>
    </PageContext.Provider>
  );
}
