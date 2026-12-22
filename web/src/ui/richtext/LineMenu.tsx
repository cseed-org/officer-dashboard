import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon, type IconName } from '../components/Icon';
import type { SlashItem } from './slash';

export interface LineActions {
  up: boolean;
  down: boolean;
  kinds: SlashItem[];
  run: (what: 'add' | 'up' | 'down' | 'duplicate' | 'delete' | SlashItem) => void;
}

/** The line handle's menu: add below, move, duplicate, delete, then what the line can turn into. */
export function LineMenu({ handle, actions, onClose }: { handle: HTMLElement; actions: LineActions; onClose: (refocus: boolean) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [place, setPlace] = useState<Record<string, string>>({ opacity: '0' });
  /** Puts the menu beside its handle; false once the handle has scrolled out of view. */
  const follow = () => {
    const menu = ref.current!;
    const h = handle.getBoundingClientRect();
    const pane = handle.closest('.drawer-body')?.getBoundingClientRect();
    if (h.bottom <= Math.max(0, pane?.top ?? 0) || h.top >= Math.min(innerHeight, pane?.bottom ?? innerHeight)) return false;
    const { offsetWidth: w, offsetHeight: tall } = menu;
    const left = Math.max(8, Math.min(h.left, innerWidth - w - 8));
    const top = h.bottom + 4 + tall <= innerHeight - 8 ? h.bottom + 4 : Math.max(8, Math.min(h.top - 4 - tall, innerHeight - tall - 8));
    setPlace({ left: `${left}px`, top: `${top}px` });
    return true;
  };
  useLayoutEffect(() => void follow(), [handle]);
  // A layout effect: its listeners go with the menu, not a frame later.
  useLayoutEffect(() => {
    const menu = ref.current!;
    menu.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true });
    handle.setAttribute('aria-expanded', 'true');
    const away = (e: Event) => {
      if (!menu.contains(e.target as Node) && !handle.contains(e.target as Node)) onClose(false);
    };
    document.addEventListener('pointerdown', away, true);
    // A tap can scroll the form a little, and a phone's keyboard going away resizes the window:
    // the menu moves with its handle instead of closing at once.
    const moved = (e: Event) => {
      if (e.target instanceof Node && menu.contains(e.target)) return;
      if (!follow()) onClose(false);
    };
    addEventListener('resize', moved);
    document.addEventListener('scroll', moved, true);
    return () => {
      handle.setAttribute('aria-expanded', 'false');
      document.removeEventListener('pointerdown', away, true);
      removeEventListener('resize', moved);
      document.removeEventListener('scroll', moved, true);
    };
  }, [handle]);
  const onKey = (e: KeyboardEvent) => {
    const items = [...ref.current!.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    const i = items.indexOf(document.activeElement as HTMLElement);
    const to = { ArrowDown: (i + 1) % items.length, ArrowUp: (i - 1 + items.length) % items.length, Home: 0, End: items.length - 1 }[e.key];
    if (to !== undefined) {
      e.preventDefault();
      items[to]?.focus();
    } else if (e.key === 'Escape' || e.key === 'Tab') {
      e.preventDefault();
      e.stopPropagation();
      onClose(true);
    }
  };
  const item = (label: string, run: () => void, icon?: IconName, keys?: string) => (
    <button type="button" role="menuitem" tabIndex={-1} class="rt-line-item" onClick={run} key={label}>
      {icon && <Icon name={icon} size={14} />}
      {label}
      {keys && <kbd aria-hidden="true">{keys}</kbd>}
    </button>
  );
  return (
    <div class="rt-line-menu" role="menu" aria-label="Line options" ref={ref} style={place} onKeyDown={onKey}>
      {item('Add a line below', () => actions.run('add'), 'plus')}
      {actions.up && item('Move up', () => actions.run('up'), 'arrow-up', 'Alt ↑')}
      {actions.down && item('Move down', () => actions.run('down'), 'arrow-down', 'Alt ↓')}
      {item('Duplicate', () => actions.run('duplicate'), 'copy')}
      {item('Delete', () => actions.run('delete'), 'trash')}
      <div class="rt-line-group" role="group" aria-label="Turn into">
        <span class="rt-line-label" aria-hidden="true">
          Turn into
        </span>
        {actions.kinds.map((k) => item(k.title, () => actions.run(k)))}
      </div>
    </div>
  );
}
