import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { Icon } from './Icon';

/** The fold-away sections of a form: hairlines between rows (spec.md § Tidy). */
export function Folds({ children }: { children: ComponentChildren }) {
  return <div class="folds">{children}</div>;
}

/**
 * One fold-away section: a full-width button that says, at its right, what is inside. Closed,
 * its fields keep their values but leave the tab order. `openOn` opens it whenever it changes
 * to a new object: pass the form's errors while one of them is in here, so a mistake is never
 * hidden.
 */
export function Fold({ id, title, summary, openOn, children }: { id: string; title: string; summary: ComponentChildren; openOn?: object | null; children: ComponentChildren }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (openOn) setOpen(true);
  }, [openOn]);
  return (
    <section class={`fold${open ? ' is-open' : ''}`} id={id}>
      <h3 class="fold-head">
        <button type="button" class="fold-btn" aria-expanded={open} aria-controls={`${id}-body`} onClick={() => setOpen(!open)}>
          <Icon name="chevronRight" size={14} />
          <span class="fold-title">{title}</span>
          <span class="fold-summary">{summary}</span>
        </button>
      </h3>
      <div class="fold-wrap" id={`${id}-body`} inert={!open}>
        <div class="fold-body">
          <div class="fold-content">{children}</div>
        </div>
      </div>
    </section>
  );
}
