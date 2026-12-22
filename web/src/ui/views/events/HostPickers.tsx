import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { LookupsResponse } from '../../../lib/contracts';
import { Icon } from '../../components/Icon';
import { Avatar } from '../../components/people';

type Host = LookupsResponse['hosts'][number];

/** Avatars shown on the closed field before "+N". */
const FACES = 4;

/**
 * Co-hosts (optional): a field showing the picked officers, faces and names, that opens a
 * searchable list (a popover, a bottom sheet on phones). The list shows the officers on the
 * host teams, or everyone when no team is chosen or "Show all officers" is on; picked
 * officers always show. The lead is always a host, so their row stays checked and locked.
 *
 * Keyboard: typing searches, Enter toggles the highlighted officer and ArrowDown enters the
 * list, where arrows, Home and End move and Space or Enter toggles. ArrowUp from the top goes
 * back to the search box. Escape closes and returns to the field.
 */
export function OfficerPicker({
  hosts,
  teamIds,
  value,
  lead,
  onChange,
  error,
}: {
  hosts: Host[];
  teamIds: string[];
  value: string[];
  lead: string;
  onChange: (ids: string[]) => void;
  error?: string;
}) {
  const [open, setOpen] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const btn = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const scrim = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const uid = useId();
  const id = 'ev-hosts';
  const listId = `${id}-list-${uid}`;

  const picked = value.filter((v) => v !== lead).map((v) => hosts.find((h) => h.id === v)).filter((h): h is Host => !!h);
  const filtered = teamIds.length > 0 && !showAll;
  const term = q.trim().toLowerCase();
  // A search looks through everyone; otherwise the team filter applies. The lead comes first.
  const shown = hosts
    .filter((h) => (term ? h.name.toLowerCase().includes(term) : !filtered || h.id === lead || value.includes(h.id) || h.teamIds.some((t) => teamIds.includes(t))))
    .sort((a, b) => Number(b.id === lead) - Number(a.id === lead));
  const at = Math.min(active, Math.max(shown.length - 1, 0));

  useLayoutEffect(() => {
    // However it closes (outside click, Tab, Escape), it reopens with an empty search.
    if (!open) {
      setQ('');
      return;
    }
    search.current?.focus();
    // The phone sheet's scrim closes it on its own click: closing on its mousedown would remove
    // it, and the click would land on the editor drawer's backdrop and close the drawer too.
    const onDoc = (e: MouseEvent) => {
      const t = e.target as Node;
      if (!pop.current?.contains(t) && !btn.current?.contains(t) && !scrim.current?.contains(t)) setOpen(false);
    };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [open]);

  useEffect(() => {
    if (open) list.current?.querySelector(`#${CSS.escape(`${listId}-${at}`)}`)?.scrollIntoView({ block: 'nearest' });
  }, [open, at, listId]);

  const close = () => {
    setOpen(false);
    btn.current?.focus();
  };
  const toggle = (h?: Host) => {
    if (!h || h.id === lead) return;
    onChange(value.includes(h.id) ? value.filter((x) => x !== h.id) : [...value, h.id]);
  };
  const move = (e: KeyboardEvent, inList: boolean) => {
    // From the search box, ArrowDown enters the list at the highlighted officer.
    if (!inList) {
      if (e.key !== 'ArrowDown' || !shown.length) return false;
      e.preventDefault();
      list.current?.focus();
      return true;
    }
    const last = shown.length - 1;
    const next = { ArrowDown: Math.min(at + 1, last), ArrowUp: at - 1, Home: 0, End: last }[e.key];
    if (next === undefined) return false;
    e.preventDefault();
    if (next < 0) search.current?.focus();
    else setActive(next);
    return true;
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
    }
  };

  const names = picked.map((h) => h.name).join(', ');
  const activeId = shown.length ? `${listId}-${at}` : undefined;
  return (
    <div class={`field officer-pick${error ? ' field--error' : ''}${open ? ' is-open' : ''}`} data-officer-picker>
      <span class="field-label" id={`${id}-label`}>
        Co-hosts
      </span>
      <button
        ref={btn}
        type="button"
        id={id}
        class="officer-pick-btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? `${id}-pop` : undefined}
        aria-labelledby={`${id}-label ${id}-value`}
        aria-describedby={error ? `${id}-error` : undefined}
        aria-invalid={error ? true : undefined}
        onClick={() => (open ? close() : (setActive(0), setOpen(true)))}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' && !open) {
            e.preventDefault();
            setActive(0);
            setOpen(true);
          } else if (open) {
            onKey(e);
          }
        }}
        data-officer-picker-btn
      >
        {picked.length ? (
          <span class="officer-pick-faces" aria-hidden="true">
            {picked.slice(0, FACES).map((h) => (
              <Avatar key={h.id} name={h.name} id={h.id} src={h.avatarUrl} />
            ))}
            {picked.length > FACES && <span class="officer-pick-more">+{picked.length - FACES}</span>}
            <span class="officer-pick-names">{names}</span>
          </span>
        ) : (
          <span class="officer-pick-empty" aria-hidden="true">
            Add officers
          </span>
        )}
        <span class="visually-hidden" id={`${id}-value`}>
          {picked.length ? `${picked.length} picked: ${names}` : 'none picked'}
        </span>
        <span class="officer-pick-chev" aria-hidden="true">
          <Icon name="chevronDown" size={12} />
        </span>
      </button>
      {error && (
        <p class="field-error" id={`${id}-error`}>
          {error}
        </p>
      )}
      {open && (
        <>
          <div class="officer-pick-scrim" aria-hidden="true" ref={scrim} onClick={close} />
          <div class="officer-pick-pop" id={`${id}-pop`} role="dialog" aria-label="Co-hosts" 
            ref={pop}
            onKeyDown={onKey}
            onFocusOut={(e) => {
              // Tabbing past the list closes it, leaving focus where it went.
              const to = e.relatedTarget as Node | null;
              if (to && !pop.current?.contains(to) && !btn.current?.contains(to)) setOpen(false);
            }}
            data-officer-picker-pop
          >
            <div class="officer-pick-head">
              <strong>Co-hosts</strong>
              <button type="button" class="btn btn--small" onClick={close} data-officer-picker-done>
                Done
              </button>
            </div>
            <input
              ref={search}
              class="input officer-pick-search"
              type="search"
              role="combobox"
              list={undefined}
              aria-label="Search officers"
              aria-expanded="true"
              aria-controls={listId}
              aria-autocomplete="list"
              aria-activedescendant={activeId}
              placeholder="Search officers"
              value={q}
              onInput={(e) => {
                setQ(e.currentTarget.value);
                setActive(0);
              }}
              onKeyDown={(e) => {
                if (move(e, false)) return;
                if (e.key === 'Enter') {
                  e.preventDefault();
                  toggle(shown[at]);
                }
              }}
            />
            <ul
              ref={list}
              class="officer-pick-list"
              id={listId}
              role="listbox"
              aria-label="Officers"
              aria-multiselectable="true"
              aria-activedescendant={activeId}
              tabIndex={0}
              onKeyDown={(e) => {
                if (move(e, true)) return;
                if (e.key === ' ' || e.key === 'Enter') {
                  e.preventDefault();
                  toggle(shown[at]);
                } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
                  // Typing in the list goes on in the search box, keeping this character.
                  e.preventDefault();
                  setQ((s) => s + e.key);
                  setActive(0);
                  search.current?.focus();
                }
              }}
            >
              {shown.map((h, i) => {
                const isLead = h.id === lead;
                const on = isLead || value.includes(h.id);
                return (
                  <li
                    key={h.id}
                    id={`${listId}-${i}`}
                    role="option"
                    class={`officer-pick-option${i === at ? ' is-active' : ''}`}
                    aria-selected={on}
                    aria-disabled={isLead ? 'true' : undefined}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => {
                      setActive(i);
                      toggle(h);
                    }}
                    data-host-option={h.name}
                  >
                    <span class={`officer-pick-box${on ? ' is-on' : ''}`} aria-hidden="true">
                      {on ? '✓' : ''}
                    </span>
                    <Avatar name={h.name} id={h.id} src={h.avatarUrl} size="sm" />
                    <span class="officer-pick-name">{h.name}</span>
                    {isLead && <span class="muted small">lead</span>}
                  </li>
                );
              })}
              {!shown.length && (
                <li class="officer-pick-none muted" role="presentation">
                  No officers match.
                </li>
              )}
            </ul>
            <p class="field-hint officer-pick-hint">
              {term ? 'Searching all officers' : filtered ? 'Showing host team officers' : 'Showing all officers'}
              {teamIds.length > 0 && !term && ' · '}
              {teamIds.length > 0 && !term && (
                <button type="button" class="linkish" aria-pressed={showAll} onClick={() => setShowAll(!showAll)} data-show-all-officers>
                  {showAll ? 'Show host team officers' : 'Show all officers'}
                </button>
              )}
            </p>
          </div>
        </>
      )}
    </div>
  );
}
