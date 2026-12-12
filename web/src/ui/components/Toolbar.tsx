import type { ComponentChildren } from 'preact';
import { Icon } from './Icon';

/**
 * The one row of controls above a list (spec.md § Tidy): search, then filters and view
 * switches, then a note at the right. Every control in it is 32px high (40px on phones).
 */
export function Toolbar({ children, note }: { children: ComponentChildren; note?: ComponentChildren }) {
  return (
    <div class="tools">
      {children}
      {note && <span class="tools-note">{note}</span>}
    </div>
  );
}

/** A toolbar's search box. The label is for screen readers; the placeholder says what it looks through. */
export function ToolbarSearch({ id, label, placeholder, value, onInput }: { id: string; label: string; placeholder: string; value: string; onInput: (q: string) => void }) {
  return (
    <div class="tools-search">
      <label class="visually-hidden" for={id}>
        {label}
      </label>
      <Icon name="search" size={14} />
      <input id={id} class="input" type="search" placeholder={placeholder} value={value} onInput={(e) => onInput(e.currentTarget.value)} />
    </div>
  );
}
