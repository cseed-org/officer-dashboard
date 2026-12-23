import { useLayoutEffect, useRef } from 'preact/hooks';
import { syncScrollLock } from './scrollLock';

/** The field last typed in or picked from: Close and Cancel take the focus before they ask. */
let lastField: HTMLElement | null = null;
const isField = (el: EventTarget | null): el is HTMLElement =>
  el instanceof HTMLElement && (el.isContentEditable || el.matches('textarea, select, input:not([type=button], [type=submit], [type=reset])'));
if (typeof document !== 'undefined')
  document.addEventListener('focusin', (e) => {
    if (isField(e.target)) lastField = e.target;
  });

/**
 * "Leave without saving?", over a Drawer whose form has unsaved changes. Keep editing has the
 * focus and is what Escape does, so nothing is lost by pressing a key twice.
 */
export function LeaveQuestion({ onStay, onLeave }: { onStay: () => void; onLeave: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const stay = useRef<HTMLButtonElement>(null);
  // A layout effect: another is undone only once the dialog has left the page, too late for close().
  useLayoutEffect(() => {
    const d = ref.current;
    const form = d?.parentElement?.closest('dialog');
    d?.showModal();
    syncScrollLock();
    stay.current?.focus();
    return () => {
      // close() gives the focus back to where it was: the field, or the button that asked.
      d?.close();
      syncScrollLock(d);
      if (!isField(document.activeElement) && lastField && form?.contains(lastField)) lastField.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      class="leave-question"
      role="alertdialog"
      aria-labelledby="leave-q"
      aria-describedby="leave-d"
      // Inside the form's dialog: its Escape and click handling must not hear these.
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key !== 'Escape') return;
        e.preventDefault();
        onStay();
      }}
      onCancel={(e) => {
        e.preventDefault();
        onStay();
      }}
      // A press would move the cursor out of the field, and close() gives back only the focus: the
      // field would look ready and take no typing.
      onMouseDown={(e) => e.preventDefault()}
      onClick={(e) => {
        e.stopPropagation();
        if (e.target === ref.current) onStay();
      }}
    >
      <div class="leave-question-inner">
        <h2 id="leave-q">Leave without saving?</h2>
        <p id="leave-d">What you changed here will be lost.</p>
        <div class="leave-question-actions">
          <button type="button" class="btn" ref={stay} onClick={onStay}>
            Keep editing
          </button>
          <button type="button" class="btn btn--primary" onClick={onLeave}>
            Discard changes
          </button>
        </div>
      </div>
    </dialog>
  );
}
