import type { ComponentChildren } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import { useHeldOpen } from './Drawer';
import './confirm-dialog.css';

/**
 * A question in a modal, over a drawer too. With `title` it has the record pop-up's header, with
 * `under` below the title, and the children draw DrawerBody and DrawerFoot.
 */
export function ConfirmDialog({ label, title, under, children, onClose, busy }: { label: string; title?: string; under?: ComponentChildren; busy: boolean; children: ComponentChildren; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const gone = useRef(false);
  const held = useHeldOpen(ref, busy);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    const opener = document.activeElement as HTMLElement | null;
    d.showModal();
    d.querySelector<HTMLElement>('h2, h3')?.focus();
    return () => {
      gone.current = true; // its close event comes later, when another dialog can be open
      d.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      class={title ? 'dialog is-popup member-dialog' : 'dialog'}
      aria-label={label}
      onCancel={(event) => {
        if (busy) event.preventDefault();
        else onClose();
      }}
      onClose={() => {
        if (!gone.current && !held.reopen()) onClose();
      }}
    >
      <div class="dialog-inner">
        {title ? (
          <>
            <header class="drawer-head">
              <div class="drawer-heading">
                <h2 tabIndex={-1}>{title}</h2>
                {under}
              </div>
            </header>
            {children}
          </>
        ) : (
          <div class="dialog-body">{children}</div>
        )}
      </div>
    </dialog>
  );
}
