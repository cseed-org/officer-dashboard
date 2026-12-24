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
 * hidden. With `open` and `onToggle` the caller keeps whether it is open.
 */
export function Fold({
  id,
  title,
  count,
  level = 3,
  summary,
  openOn,
  open: shown,
  onToggle,
  buttonId,
  children,
}: {
  id: string;
  title: string;
  /** How many there are inside, after the title. */
  count?: number;
  level?: 2 | 3;
  summary: ComponentChildren;
  openOn?: object | null;
  open?: boolean;
  onToggle?: () => void;
  buttonId?: string;
  children: ComponentChildren;
}) {
  const [own, setOpen] = useState(false);
  const open = shown ?? own;
  const Heading = level === 2 ? 'h2' : 'h3';
  useEffect(() => {
    if (openOn) setOpen(true);
  }, [openOn]);
  return (
    <section class={`fold${open ? ' is-open' : ''}`} id={id}>
      <Heading class="fold-head">
        <button type="button" id={buttonId} class="fold-btn" aria-expanded={open} aria-controls={`${id}-body`} onClick={onToggle ?? (() => setOpen(!open))}>
          <Icon name="chevronRight" size={14} />
          <span class="fold-title">
            {title}
            {count !== undefined && <span class="fold-count"> · {count}</span>}
          </span>
          <span class="fold-summary">{summary}</span>
        </button>
      </Heading>
      <div class="fold-wrap" id={`${id}-body`} inert={!open}>
        <div class="fold-body">
          <div class="fold-content">{children}</div>
        </div>
      </div>
    </section>
  );
}
