import type { ComponentChildren, JSX } from 'preact';
import { useRef, useState } from 'preact/hooks';
import { Icon } from './Icon';

/**
 * The one row of controls above a list (spec.md § Tidy): search, then filters and view
 * switches, then a note at the right. Every control in it is 32px high (40px on phones). Phones
 * fold `filters` behind a Filters button, which says how many are `on`. `clear` is given while there
 * is something to clear, and offers it in one press. `fold` keeps the phone filters open when a filter
 * reloads the page part this row is in. `end` is a view switch.
 */
export function Toolbar({ children, note, filters, end }: {
  children?: ComponentChildren;
  note?: ComponentChildren;
  filters?: { id: string; controls: ComponentChildren; on?: number; clear?: () => void; fold?: { open: boolean; set: (open: boolean) => void } };
  end?: ComponentChildren;
}) {
  const own = useState(false);
  const [expanded, setExpanded] = filters?.fold ? [filters.fold.open, filters.fold.set] : own;
  const toggle = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const clear = () => {
    filters!.clear!();
    // The button goes with what it cleared, so the focus moves on.
    if (toggle.current?.getClientRects().length) toggle.current.focus();
    else panel.current?.querySelector<HTMLElement>('button, select')?.focus();
  };
  return (
    <div class="tools" onKeyDown={filters && ((e) => {
      if (e.defaultPrevented || e.key !== 'Escape' || !expanded || !toggle.current?.getClientRects().length) return;
      e.preventDefault();
      setExpanded(false);
      toggle.current.focus();
    })}>
      {children}
      {filters && <>
        <button ref={toggle} type="button" class="btn tools-filter-toggle" aria-controls={filters.id} aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          <Icon name="sliders" size={16} /> Filters
          {!!filters.on && (
            <span class="tools-filter-n">
              {filters.on}
              <span class="visually-hidden"> on</span>
            </span>
          )}
        </button>
        <div ref={panel} id={filters.id} class="tools-filters" data-expanded={expanded}>
          {filters.controls}
          {filters.clear && (
            <button type="button" class="linkish tools-clear" onClick={clear}>
              Clear filters
            </button>
          )}
        </div>
      </>}
      {end}
      {note && <span class="tools-note">{note}</span>}
    </div>
  );
}

/** A native select with the toolbar's chevron and the browser's keyboard behavior. `wide`: its choices need a phone's whole row. */
export function ToolbarSelect({ children, wide, ...props }: JSX.IntrinsicElements['select'] & { wide?: boolean }) {
  return (
    <div class={`tools-select${wide ? ' tools-select--wide' : ''}`}>
      <select {...props} class="select">{children}</select>
    </div>
  );
}

/** A toolbar's search box. The label is for screen readers; the placeholder says what it looks through. */
export function ToolbarSearch({ id, label, placeholder, value, onInput, data }: { id: string; label: string; placeholder: string; value: string; onInput: (q: string) => void; data?: Record<string, string> }) {
  return (
    <div class="tools-search">
      <label class="visually-hidden" for={id}>
        {label}
      </label>
      <Icon name="search" size={14} />
      <input {...data} id={id} class="input" type="search" placeholder={placeholder} value={value} onInput={(e) => onInput(e.currentTarget.value)} />
    </div>
  );
}
