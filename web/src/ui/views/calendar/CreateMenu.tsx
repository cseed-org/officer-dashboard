import { useEffect, useId, useRef, useState } from 'preact/hooks';
import { Icon, type IconName } from '../../components/Icon';
import type { ItemKind } from './meeting';

const ITEMS: { kind: ItemKind; label: string; hint: string; icon: IconName }[] = [
  { kind: 'meeting', label: 'Meeting', hint: 'A meeting with a time and guests', icon: 'calendar' },
  { kind: 'deadline', label: 'Deadline / task', hint: 'Something due on a day', icon: 'flag' },
];

/**
 * The toolbar's Create button and its small menu: an event (a meeting) or a deadline / task.
 * Arrow keys move, Enter picks, Escape or a click outside closes and returns focus to the button.
 */
export function CreateMenu({ onPick }: { onPick: (kind: ItemKind) => void }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const id = useId();

  useEffect(() => {
    if (!open) return;
    menu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
    const outside = (e: PointerEvent) => {
      if (!menu.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('pointerdown', outside);
    return () => document.removeEventListener('pointerdown', outside);
  }, [open]);

  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) btn.current?.focus();
  };
  const onKey = (e: KeyboardEvent) => {
    const els = [...(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    const i = els.indexOf(document.activeElement as HTMLElement);
    if (e.key === 'Escape') {
      e.preventDefault();
      close(true);
    } else if (e.key === 'Tab') close(false);
    else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      els[(i + (e.key === 'ArrowDown' ? 1 : -1) + els.length) % els.length]?.focus();
    } else if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault();
      els[e.key === 'Home' ? 0 : els.length - 1]?.focus();
    }
  };

  return (
    <div class="oc-create">
      <button
        ref={btn}
        type="button"
        class="btn btn--primary oc-new"
        id="orgcal-new"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' && !open) {
            e.preventDefault();
            setOpen(true);
          }
        }}
      >
        <Icon name="plus" size={16} /> <span class="oc-new-l">Create</span>
        <span class="oc-new-chev" aria-hidden="true">
          <Icon name="chevronDown" size={14} />
        </span>
      </button>
      {open && (
        <div class="oc-cm" role="menu" id={id} aria-label="Create" ref={menu} onKeyDown={onKey}>
          {ITEMS.map((it) => (
            <button
              type="button"
              role="menuitem"
              class="oc-cm-i"
              key={it.kind}
              tabIndex={-1}
              data-create={it.kind}
              onClick={() => {
                close(false);
                onPick(it.kind);
              }}
            >
              <span class="oc-cm-ic" aria-hidden="true">
                <Icon name={it.icon} size={16} />
              </span>
              <span class="oc-cm-t">
                <span class="oc-cm-l">{it.label}</span>
                <span class="oc-cm-h">{it.hint}</span>
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
