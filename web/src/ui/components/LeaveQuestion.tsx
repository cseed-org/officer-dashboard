import { useLayoutEffect, useRef } from 'preact/hooks';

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
    const selection = getSelection();
    const cursor = selection?.rangeCount ? selection.getRangeAt(0).cloneRange() : null;
    d?.showModal();
    stay.current?.focus();
    return () => {
      // close() gives the focus back to the field it came from. In a text editor the cursor has to
      // be put back too: a click on a button here moved it.
      d?.close();
      const field = document.activeElement;
      if (cursor && field instanceof HTMLElement && field.isContentEditable && field.contains(cursor.startContainer)) {
        selection?.removeAllRanges();
        selection?.addRange(cursor);
      }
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
