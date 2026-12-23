/**
 * The one question before something that is hard to take back:
 *
 *   const ask = useAsk();
 *   if (!(await ask({ title: 'Delete this draft?', confirm: 'Delete draft', danger: true }))) return;
 *
 * It opens over whatever is open: a pop-up, a record's full page or Settings.
 */
import { render } from 'preact';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { holdHistory } from '../../lib/nav';
import { useHeldOpen } from './Drawer';
import { Icon } from './Icon';
import { reducedMotion } from './motion';
import { syncScrollLock } from './scrollLock';
import { errorMessage, Notice } from './states';

export interface Question {
  title: string;
  /** What will happen. A blank line starts a new paragraph. */
  body?: string;
  /** The button that goes ahead: it names the action. */
  confirm: string;
  /** The button that doesn't. Name it when "Cancel" could be read as the action. */
  cancel?: string;
  danger?: boolean;
  /** Say that the change goes in the audit log. */
  audited?: boolean;
  /** The record it is about, for a `useAsk` that several records share. */
  of?: string;
  /** Runs with the question still open, so a failure shows in it and can be tried again. */
  run?: () => Promise<unknown>;
}
/** True once the person went ahead (and `run`, if any, succeeded). */
export type Ask = (question: Question) => Promise<boolean>;

interface Open {
  decline: () => void;
  outdate: () => void;
}
/** One question at a time, on the whole page. */
let current: Open | null = null;
let count = 0;

/**
 * `about` is what the answer rests on, such as a request's status and amount. In a list it is a
 * function of the question's `of`, so another row's change doesn't matter. When it changes
 * under an open question, the question can no longer be answered with yes. A question whose
 * component leaves the page is declined.
 */
export function useAsk(about: (of: string) => unknown): Ask;
export function useAsk(about?: unknown): Ask;
export function useAsk(about?: unknown): Ask {
  const mine = useRef<Open | null>(null);
  const gone = useRef(false);
  const latest = useRef(about);
  latest.current = about;
  const restsOn = (of = '') => JSON.stringify(typeof latest.current === 'function' ? latest.current(of) : latest.current);
  const asked = useRef<{ of?: string; basis?: string }>({});
  useLayoutEffect(() => {
    if (mine.current && restsOn(asked.current.of) !== asked.current.basis) mine.current.outdate();
  });
  useLayoutEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
      mine.current?.decline();
    };
  }, []);
  const ask = useRef<Ask>(async (question) => {
    if (current || gone.current) return false;
    asked.current = { of: question.of, basis: restsOn(question.of) };
    const { open, answer } = openQuestion(question);
    mine.current = open;
    const yes = await answer;
    if (mine.current === open) mine.current = null;
    return yes;
  });
  return ask.current;
}

const canFocus = (el: Element | null): el is HTMLElement =>
  el instanceof HTMLElement && el !== document.body && el.isConnected && !el.matches(':disabled') && el.checkVisibility();

function openQuestion(question: Question): { open: Open; answer: Promise<boolean> } {
  const opener = document.activeElement;
  const modals = document.querySelectorAll('dialog:modal');
  // Inside the dialog on top: outside it everything is inert, and Settings looks for its own pop-ups in itself.
  const host = opener?.closest('dialog:modal') ?? modals[modals.length - 1] ?? document.body;
  const box = document.createElement('div');
  box.className = 'ask-host';
  host.append(box);
  const id = `ask-${++count}`;
  let resolve!: (yes: boolean) => void;
  const answer = new Promise<boolean>((r) => (resolve = r));
  let settled = false;
  const settle = (yes: boolean) => {
    if (settled) return;
    settled = true;
    current = null;
    release();
    const d = box.querySelector('dialog')!;
    d.inert = true; // it still fades out
    d.close();
    syncScrollLock();
    ignoreHeldKey();
    const top = document.activeElement?.closest('dialog:modal');
    if (!top || top === host || host.contains(top)) {
      const page = document.querySelector('dialog.drawer--page[open]');
      const back = [opener, (host === document.body ? page : host)?.querySelector('[tabindex="-1"]') ?? null, document.getElementById('main')].find(canFocus);
      back?.focus({ preventScroll: true });
    }
    setTimeout(() => {
      render(null, box);
      box.remove();
    }, reducedMotion() ? 0 : 200);
    resolve(yes);
  };
  const draw = (outdated: boolean) => render(<AskDialog id={id} q={question} outdated={outdated} settle={settle} />, box);
  const here = location.href;
  const entry = history.state;
  // Back to an earlier entry of this page only declines the question.
  const release = holdHistory(() => {
    history.pushState(entry, '', here);
    box.querySelector('dialog')?.dispatchEvent(new Event('cancel', { cancelable: true }));
    return true;
  });
  const open: Open = { decline: () => settle(false), outdate: () => !settled && draw(true) };
  current = open;
  draw(false);
  return { open, answer };
}

/** A key still held down after it answered would go on to act on what is underneath. */
function ignoreHeldKey() {
  const off = () => {
    removeEventListener('keydown', held, true);
    removeEventListener('keyup', off, true);
  };
  const held = (e: KeyboardEvent) => {
    if (!e.repeat) return off();
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  addEventListener('keydown', held, true);
  addEventListener('keyup', off, true);
}

function AskDialog({ id, q, outdated, settle }: { id: string; q: Question; outdated: boolean; settle: (yes: boolean) => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const safe = useRef<HTMLButtonElement>(null);
  const running = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const held = useHeldOpen(ref, busy);
  const stale = outdated && !busy;
  useLayoutEffect(() => {
    ref.current!.showModal();
    syncScrollLock();
  }, []);
  // On opening, and again when the button that had the focus went off or away.
  useLayoutEffect(() => {
    if (!busy) safe.current?.focus();
  }, [busy, stale]);
  const decline = () => {
    if (!running.current) settle(false);
  };
  const goAhead = async () => {
    if (running.current) return;
    if (!q.run) return settle(true);
    running.current = true;
    setBusy(true);
    setError(null);
    try {
      await q.run();
      settle(true);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      running.current = false;
      setBusy(false);
    }
  };
  /** The second half of the double click that opened the question must not answer it. */
  const once = (go: () => void) => (e: MouseEvent) => {
    if (e.detail < 2) go();
  };
  return (
    <dialog
      ref={ref}
      class="dialog"
      role="alertdialog"
      tabIndex={-1}
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-text`}
      data-ask
      // Inside another dialog: its Escape, shortcuts and click handling must not hear these.
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === 'Escape' && !e.isComposing) {
          e.preventDefault();
          if (!e.repeat) decline();
        } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) e.preventDefault();
        else if (e.repeat && (e.key === 'Enter' || e.key === ' ')) e.preventDefault(); // held since it opened the question
      }}
      onCancel={(e) => {
        e.preventDefault();
        decline();
      }}
      onClose={() => {
        // Settled while `run` works, when its component leaves: it stays closed.
        if (!ref.current?.inert && !held.reopen()) decline();
      }}
      onClick={(e) => {
        e.stopPropagation();
        if (e.target === ref.current) once(decline)(e);
      }}
    >
      <div class="dialog-inner">
        <header class="dialog-head">
          <div class="dialog-heading">
            <h2 id={`${id}-title`} tabIndex={-1}>
              {q.title}
            </h2>
          </div>
          <button type="button" class="icon-btn" aria-label="Close" disabled={busy} onClick={once(decline)}>
            <Icon name="close" />
          </button>
        </header>
        <div class="dialog-body">
          <div class="stack">
            <div class="ask-text" id={`${id}-text`}>
              {q.body?.split('\n\n').map((text) => <p key={text}>{text}</p>)}
              {q.audited && <p class="field-hint">This change is recorded in the workspace audit log with your name and the time.</p>}
            </div>
            {error && <Notice tone="negative">{error}</Notice>}
            {stale && <Notice tone="attention">This changed while you were deciding. Close this and look again.</Notice>}
            <div class="action-row">
              {!stale && (
                <button type="button" class={`btn ${q.danger ? 'btn--danger' : 'btn--primary'}`} disabled={busy} data-confirm-go onClick={once(() => void goAhead())}>
                  {q.confirm}
                </button>
              )}
              <button type="button" class="btn" ref={safe} disabled={busy} data-confirm-no onClick={once(decline)}>
                {stale ? 'Close' : (q.cancel ?? 'Cancel')}
              </button>
            </div>
          </div>
        </div>
      </div>
    </dialog>
  );
}
