import { createContext, type ComponentChildren } from 'preact';
import { createPortal } from 'preact/compat';
import { TimezonePendingNotice } from './TimezonePendingNotice';
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { Icon } from './Icon';
import { LeaveQuestion } from './LeaveQuestion';
import { reducedMotion } from './motion';
import { copyText } from '../../lib/clipboard';
import { holdHistory, navigate, plainClick, useSearch } from '../../lib/nav';
import { listUrl, pageOf, recordAt, recordHref, routeFor } from '../../lib/records';
import { useUnsavedEdits } from '../../lib/unsaved';

/** Side panels: drag or arrow-key width, from 380px to 85% of the window. Past that a record opens as a page. */
const DRAWER_MIN = 380;
const DRAWER_MAX = 0.85;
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

/** Where record pop-ups open: one choice for every kind of record, kept in this browser. */
type RecordView = 'center' | 'side';
const VIEW_KEY = 'cseed-record-view';
function savedView(): RecordView {
  try {
    return localStorage.getItem(VIEW_KEY) === 'side' ? 'side' : 'center';
  } catch {
    return 'center';
  }
}

interface DrawerControl {
  /** Both ask first when there are unsaved changes: close the panel, or do something else that leaves the form. */
  close: () => void;
  leave: (go: () => void) => void;
  /** Each form speaks for itself: the panel is free once none has unsaved changes, and none is saving. */
  setDirty: (form: object, dirty: boolean) => void;
  setSaving: (form: object, saving: boolean) => void;
  /** The header's slot for the record's own actions. */
  tools: HTMLElement | null;
}
const ControlContext = createContext<DrawerControl | null>(null);

/**
 * For a form inside a Drawer: report unsaved changes, and get `close` and `leave`. While there
 * are some, Close, Escape, a click outside, Back and `leave` all ask first. While `saving`, none of
 * them does anything: for a save that cannot be taken back, such as the one that creates the record.
 */
export function useDrawerForm(dirty: boolean, saving = false): Pick<DrawerControl, 'close' | 'leave'> {
  const c = useContext(ControlContext);
  const form = useRef({}).current;
  useUnsavedEdits(dirty);
  useLayoutEffect(() => {
    c?.setDirty(form, dirty);
    return () => c?.setDirty(form, false);
  }, [c, form, dirty]);
  useLayoutEffect(() => {
    c?.setSaving(form, saving);
    return () => c?.setSaving(form, false);
  }, [c, form, saving]);
  return c ?? { close: () => {}, leave: (go) => go() };
}

/** Puts a record's actions (a RowMenu) in the Drawer's header, beside the view buttons. */
export function DrawerTools({ children }: { children: ComponentChildren }) {
  const tools = useContext(ControlContext)?.tools;
  return tools ? createPortal(children, tools) : null;
}

/** The scrolling part of a `flush` Drawer. `inert` while what is typed there could not be kept. */
export function DrawerBody({ children, inert }: { children: ComponentChildren; inert?: boolean }) {
  return (
    <div class="drawer-body" inert={inert}>
      <TimezonePendingNotice />
      {children}
    </div>
  );
}

/** A `flush` Drawer's buttons: always in view, under the part that scrolls. */
export function DrawerFoot({ children }: { children: ComponentChildren }) {
  return <footer class="drawer-foot">{children}</footer>;
}

/** A drawer's full-page link and its controls; null outside a drawer or without a record. */
const PageContext = createContext<{ href: string; page: boolean; expand: () => void; collapse: () => void } | null>(null);

/** Where a pop-up is, and its two buttons' action; null for a panel that is not one. */
const ViewContext = createContext<{ view: RecordView; choose: (v: RecordView) => void } | null>(null);

/** In the centre or at the side. Drawer's header has them; a `bare` pop-up's own header places them (PersonDrawer). */
export function DrawerViewButtons() {
  const c = useContext(ViewContext);
  if (!c) return null;
  return (
    <div class="drawer-view" role="group" aria-label="View">
      <button type="button" class="icon-btn" aria-label="In the centre" title="In the centre" aria-pressed={c.view === 'center'} onClick={() => c.choose('center')}>
        <Icon name="panel-center" size={16} />
      </button>
      <button type="button" class="icon-btn" aria-label="At the side" title="At the side" aria-pressed={c.view === 'side'} onClick={() => c.choose('side')}>
        <Icon name="panel-right" size={16} />
      </button>
    </div>
  );
}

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
  /** What Copy link did, for the record on this page. */
  const [copied, setCopied] = useState<{ url: string; ok: boolean } | null>(null);
  const said = copied && c?.href === copied.url ? copied : null;
  useEffect(() => {
    if (!copied?.ok) return;
    const t = setTimeout(() => setCopied(null), 1600);
    return () => clearTimeout(t);
  }, [copied]);
  if (!c) return null;
  if (!c.page) {
    return (
      <button type="button" class="icon-btn" data-drawer-expand aria-label="Open as full page" title="Open as full page (Ctrl+Enter)" aria-keyshortcuts="Control+Enter Meta+Enter" onClick={c.expand}>
        <Icon name="expand" />
      </button>
    );
  }
  const link = new URL(c.href, location.origin).href;
  const copy = () => {
    const url = c.href;
    void copyText(link).then((ok) => setCopied({ url, ok }));
  };
  return (
    <>
      <span class={said && !said.ok ? 'record-link small' : 'visually-hidden'} role="status">
        {said && (said.ok ? 'Link copied' : `Couldn’t copy. The link is ${link}`)}
      </span>
      <PageButton icon={said?.ok ? 'check' : 'link'} label={said?.ok ? 'Link copied' : 'Copy link'} data="data-drawer-copy-link" onClick={copy} />
      <PageButton icon="panel-right" label="Open in side panel" data="data-drawer-collapse" onClick={c.collapse} />
    </>
  );
}

/**
 * Keeps a modal dialog open while `held` (a write is running), so its outcome is always seen.
 * Preventing `cancel` isn't enough: disabling the pressed button drops the focus, and the browser
 * closes the dialog on the next Escape whatever the page says. So Escape is stopped before the
 * dialog sees it, and the focus goes to the dialog. `reopen` in onClose covers any other way out.
 * A dialog opened over it keeps its own Escape.
 */
export function useHeldOpen(ref: { current: HTMLDialogElement | null }, held: boolean) {
  // Right with what is on screen: an effect's cleanup runs a moment after the outcome shows.
  const now = useRef(held);
  now.current = held;
  useLayoutEffect(() => {
    const d = ref.current;
    if (!held || !d?.open) return;
    const stop = (e: KeyboardEvent) => {
      const over = e.target instanceof Element ? e.target.closest('dialog:modal') : null;
      if (now.current && e.key === 'Escape' && (!over || over === d)) e.preventDefault();
    };
    document.addEventListener('keydown', stop, true);
    if (!d.contains(document.activeElement) || (document.activeElement as HTMLButtonElement).disabled) d.querySelector<HTMLElement>('[tabindex="-1"]')?.focus({ preventScroll: true });
    return () => document.removeEventListener('keydown', stop, true);
  }, [ref, held]);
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
 * A closing dialog shows a still copy of what was in it while it fades out. The live content leaves
 * at once, so nothing in it goes on acting. Copied during render, while the old content is there.
 */
function useStillWhileClosing(ref: { current: HTMLDialogElement | null }, open: boolean) {
  const was = useRef(open);
  const still = useRef<HTMLElement | null>(null);
  if (was.current !== open) {
    was.current = open;
    still.current = null;
    const inner = ref.current?.firstElementChild;
    // A record's full page doesn't fade.
    if (!open && inner && !reducedMotion() && !ref.current!.hasAttribute('data-record-page')) {
      const copy = inner.cloneNode(true) as HTMLElement;
      const scrolled = [...inner.querySelectorAll('*')].map((el) => el.scrollTop);
      copy.querySelectorAll('[id]').forEach((el) => el.removeAttribute('id'));
      copy.setAttribute('aria-hidden', 'true');
      copy.inert = true;
      still.current = copy;
      scrolls.set(copy, scrolled);
    }
  }
  useLayoutEffect(() => {
    const d = ref.current;
    const copy = still.current;
    still.current = null;
    if (open || !d || !copy) return;
    const inner = d.firstElementChild as HTMLElement;
    inner.hidden = true;
    d.append(copy);
    [...copy.querySelectorAll('*')].forEach((el, i) => {
      const top = scrolls.get(copy)?.[i];
      if (top) el.scrollTop = top;
    });
    const end = () => {
      copy.remove();
      inner.hidden = false;
    };
    const timer = setTimeout(end, 180);
    return () => {
      clearTimeout(timer);
      end();
    };
  }, [ref, open]);
}
const scrolls = new WeakMap<HTMLElement, number[]>();

/**
 * Slide-over panel on a native modal <dialog>: focus is trapped while open, Escape and the
 * backdrop close it, the heading takes focus on open and focus returns to the opener.
 *
 * Side panels (`kind="drawer"`) resize from their left edge (drag, or the arrow keys on the
 * handle) and remember the width per panel `id` in this browser; phones keep full-screen sheets.
 * With `record`, the URL parameter that names the panel's record, the panel also opens as a
 * full page at the record's own link (lib/records.ts): the header button, Ctrl/Cmd+Enter, or a
 * drag past 85%. On that link the same dialog shows in the page, non-modal, and the list is hidden.
 *
 * `popup` makes it the record pop-up (spec.md § Tidy): it opens in the centre, has buttons to
 * move it to the side (today's panel, resize handle included) and back, and remembers the
 * choice. Phones have one full-screen sheet. Forms inside use `useDrawerForm`.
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
  popup = false,
  flush = false,
  record,
  ownPage = false,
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
  /** The record pop-up: centred by default, or at the side (kept in this browser). */
  popup?: boolean;
  /** The children draw DrawerBody and DrawerFoot themselves, so a form can hold both. */
  flush?: boolean;
  /** The query parameter naming this panel's record (`id`, `person`): gives it a full page. */
  record?: string;
  /** That full page is a page of its own (a member's profile), so going there leaves this form. */
  ownPage?: boolean;
  className?: string;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  /** Set while switching between panel and page: the close() that switch makes is not a close. */
  const switching = useRef(false);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useStillWhileClosing(ref, open);

  // The record's full-page link, and whether this is it.
  const search = useSearch();
  const path = typeof location === 'undefined' ? '' : location.pathname;
  const route = kind === 'drawer' && record && path ? routeFor(pageOf(path), record) : undefined;
  const recordId = route ? search.get(route.param) : null;
  const href = route && recordId ? recordHref(route, recordId) : null;
  const here = path ? recordAt(path) : null;
  const page = open && !ownPage && !!href && here?.route === route && here?.id === recordId;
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

  // In the centre or at the side. Read when it opens, so every pop-up follows the last choice.
  const [view, setView] = useState<RecordView>('center');
  useLayoutEffect(() => {
    if (open && popup) setView(savedView());
  }, [open, popup]);
  const chooseView = (v: RecordView) => {
    setView(v);
    try {
      localStorage.setItem(VIEW_KEY, v);
    } catch {
      /* private mode: this visit only */
    }
  };
  const centred = popup && !page && view === 'center';

  // Unsaved changes: leaving asks first (useDrawerForm).
  const dirty = useRef(new Set<object>());
  const [guarded, setGuarded] = useState(false);
  const [asking, setAsking] = useState<{ go: () => void } | null>(null);
  const [tools, setTools] = useState<HTMLElement | null>(null);
  const saving = useRef(new Set<object>());
  const [held, setHeld] = useState(false);
  // Not as a page: that dialog isn't modal, and opening it again would make it one.
  const lock = useHeldOpen(ref, open && !page && (!dismissible || held));
  const leave = (go: () => void) => {
    if (saving.current.size) return;
    if (dirty.current.size) setAsking({ go });
    else go();
  };
  const close = () => leave(() => ref.current?.close());
  const discard = () => {
    const go = asking?.go;
    dirty.current.clear();
    setGuarded(false);
    setAsking(null);
    go?.();
  };
  const control = useMemo<DrawerControl>(
    () => ({
      close,
      leave,
      setDirty: (form, d) => {
        dirty.current[d ? 'add' : 'delete'](form);
        setGuarded(dirty.current.size > 0);
      },
      setSaving: (form, s) => {
        saving.current[s ? 'add' : 'delete'](form);
        setHeld(saving.current.size > 0);
      },
      tools,
    }),
    [tools],
  );
  // A layout effect: one that waits for a paint leaves the first change unguarded for a moment.
  useLayoutEffect(() => {
    if (!open || !(guarded || held)) return;
    const onUnload = (e: BeforeUnloadEvent) => {
      if (dirty.current.size) e.preventDefault();
    };
    const here = location.href;
    // What a page keeps with the entry, such as how many of its own are under it (buildspace/history.ts).
    const entry = history.state;
    const release = holdHistory(() => {
      // Back from a panel opened over the form lands on the form's own address: nothing is left.
      if (!(dirty.current.size || saving.current.size) || location.href === here) return false;
      history.pushState(entry, '', here);
      close();
      return true;
    }, (to, go) => {
      // A link that keeps what the form's own address says (its record, opened as a page, or a
      // panel over it) leaves the form where it is.
      const kept = listUrl(to).searchParams;
      const leaves = ownPage && recordAt(to.pathname)?.route === route;
      if (!(dirty.current.size || saving.current.size) || (!leaves && [...listUrl(new URL(here)).searchParams].every(([k, v]) => kept.get(k) === v))) return false;
      leave(go);
      return true;
    });
    addEventListener('beforeunload', onUnload);
    return () => {
      release();
      removeEventListener('beforeunload', onUnload);
    };
  }, [open, guarded, held]);
  useEffect(() => {
    if (!open) setAsking(null);
  }, [open]);

  // Remembered width (desktop and tablet).
  const resizable = kind === 'drawer' && !centred;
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
  // The rendered width can differ from the saved one: CSS clamps it in a smaller window, and moving
  // the panel from the centre to the side changes it.
  useEffect(() => {
    if (!open || !resizable || !ref.current) return;
    const size = new ResizeObserver(measure);
    size.observe(ref.current);
    addEventListener('resize', measure);
    return () => {
      size.disconnect();
      removeEventListener('resize', measure);
    };
  }, [open, resizable]);
  // Before the effect that opens it, which measures the width.
  useLayoutEffect(() => setWidth(resizable ? savedWidth(id) : null), [id, resizable]);
  const commitWidth = (w: number | null) => {
    setWidth(w);
    saveWidth(id, w);
    measure();
  };

  // With the content, not a paint later: opened again while it fades out, the new content already takes typing.
  useLayoutEffect(() => {
    const d = ref.current;
    if (!d) return;
    // At once: a frame later it would take the focus from a field already in use.
    const focusTitle = () => d.querySelector<HTMLElement>(`#${id}-title`)?.focus();
    const modal = d.matches(':modal');
    if (open && !page && !modal) {
      if (d.open) {
        switching.current = true; // leaving the page
        d.close();
      } else opener.current = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
      d.showModal();
      focusTitle();
      measure();
    } else if (open && page && (modal || !d.open)) {
      if (d.open) {
        switching.current = true;
        d.close();
      }
      d.show();
      scrollTo(0, 0);
      focusTitle();
    } else if (!open && d.open) {
      d.close();
    }
  }, [open, page, id]);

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
    let dragging = false;
    const move = (ev: PointerEvent) => {
      if (!dragging && Math.abs(ev.clientX - e.clientX) < 4) return; // a click may slip a little
      dragging = true;
      const want = innerWidth - ev.clientX;
      past = !!href && want > maxWidth() + 24;
      w = clampWidth(want);
      setDrag({ w, snap: past });
    };
    const up = (ev: PointerEvent) => {
      handle.removeEventListener('pointermove', move);
      handle.removeEventListener('pointerup', up);
      handle.removeEventListener('pointercancel', up);
      setDrag(null);
      if (!dragging || ev.type === 'pointercancel') return;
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
    <button type="button" class="icon-btn" aria-label="Close" disabled={!dismissible || held} onClick={close}>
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
            if (!plainClick(e)) return;
            e.preventDefault();
            navigate(back());
          }}
        >
          <Icon name="chevron-down" size={16} />
          Back to {route.label}
        </a>
        <div class="record-bar-tools">
          {popup && !bare && <span class="drawer-slot" ref={setTools} />}
          <DrawerPageButtons />
        </div>
      </nav>
    ) : null;
  const ctx = href && route && recordId ? { href, page, expand, collapse } : null;

  return (
    <ControlContext.Provider value={control}>
    <PageContext.Provider value={ctx}>
    <ViewContext.Provider value={popup ? { view, choose: chooseView } : null}>
      <dialog
        ref={ref}
        id={id}
        class={`${kind} ${kind}--${size}${page ? ` ${kind}--page` : ''}${popup ? ' is-popup' : ''}${centred ? ' drawer--center' : ''}${sized ? ' is-sized' : ''}${drag ? ' is-resizing' : ''}${drag?.snap ? ' is-snap' : ''}${className ? ` ${className}` : ''}`}
        style={sized ? { '--drawer-w': `${shownWidth}px` } : undefined}
        aria-labelledby={`${id}-title`}
        data-record-page={page ? '' : undefined}
        onClose={() => {
          if (switching.current) {
            switching.current = false;
            return;
          }
          if (open && lock.reopen()) return;
          if (opener.current?.isConnected) opener.current.focus();
          opener.current = null;
          closeRef.current();
        }}
        onCancel={(e) => {
          // A file picker's cancel bubbles up here: only the dialog's own closes it.
          if (e.target !== ref.current) return;
          if (!dismissible) e.preventDefault();
          else if (dirty.current.size || saving.current.size) {
            e.preventDefault();
            close();
          }
        }}
        onClick={(e) => {
          if (dismissible && !page && e.target === ref.current) close();
        }}
        onKeyDown={(e) => {
          // Ahead of the dialog's own Escape: browsers let a second one through without asking.
          if (e.key === 'Escape' && !e.defaultPrevented && (dirty.current.size || saving.current.size) && !page) {
            e.preventDefault();
            if (dismissible) close();
            return;
          }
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
                  {popup && <span class="drawer-slot" ref={setTools} />}
                  <DrawerPageButtons />
                  <DrawerViewButtons />
                  {closeButton}
                </div>
              ) : (
                closeButton
              )}
            </header>
            {flush ? (
              open ? children : null
            ) : (
              <div class={`${kind}-body`}>
                {open && <TimezonePendingNotice />}
                {open ? children : null}
              </div>
            )}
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
          />
        )}
        {drag?.snap && (
          <span class="drawer-snap-hint" aria-hidden="true">
            Release to open as a page
          </span>
        )}
        {asking && <LeaveQuestion onStay={() => setAsking(null)} onLeave={discard} />}
      </dialog>
    </ViewContext.Provider>
    </PageContext.Provider>
    </ControlContext.Provider>
  );
}
