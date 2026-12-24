import type { ComponentChildren } from 'preact';
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ClubLinkName } from '../../../core/constants';
import { findLinkIcons, isLinkIcon, linkIconLabel } from '../../../lib/linkIcons';
import { pictureProblem, PICTURE_TYPES } from '../../../lib/pictures';
import { Icon } from '../../components/Icon';
import { BuiltInIcon, LinkIcon } from '../../components/LinkIcon';
import './link-icon-picker.css';

/** '' for none, a built-in name, 'upload:<when>' for the picture it has, or a file to upload. */
export type IconChoice = string | File;

const ACCEPT = [...PICTURE_TYPES, 'image/svg+xml'];

/** A picked file before it is saved. `onUnread`: it can't be shown, so the server would refuse it too. */
export function FileImage({ file, class: cls, onUnread }: { file: File; class: string; onUnread: () => void }) {
  const url = useMemo(() => URL.createObjectURL(file), [file]);
  useEffect(() => () => URL.revokeObjectURL(url), [url]);
  return <img class={cls} src={url} alt="" onError={onUnread} />;
}

/**
 * The icon of a club link: a button showing it, which opens a searchable list (a popover, a bottom
 * sheet on phones) with "Default" first and an upload below.
 *
 * Keyboard: typing searches, the arrows, Home and End move, Enter picks, and Escape closes and goes
 * back to the button. `usual` is how the link looks without an icon. After a file that can't be shown
 * (`onUnread`) the icon is the one from before it.
 */
export function LinkIconPicker({ link, name, value, usual, disabled, onChange, onUnread }: { link: ClubLinkName; name: string; value: IconChoice; usual: ComponentChildren; disabled: boolean; onChange: (icon: IconChoice) => void; onUnread: (file: File) => void }) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const [problem, setProblem] = useState('');
  const before = useRef<IconChoice>('');
  const btn = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const scrim = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const id = useId();
  // "" is Default: how the link looks without an icon.
  const shown: string[] = q.trim() ? findLinkIcons(q) : ['', ...findLinkIcons('')];
  const at = Math.min(active, Math.max(shown.length - 1, 0));
  const label = value instanceof File ? `${value.name}, not saved yet` : value.startsWith('upload:') ? 'Your own picture' : isLinkIcon(value) ? linkIconLabel(value) : 'Default';

  // Before the next key press, so none is lost between opening and the search box.
  useLayoutEffect(() => {
    if (!open) return;
    setQ('');
    setProblem('');
    setActive(Math.max(0, typeof value === 'string' ? ['', ...findLinkIcons('')].indexOf(value) : 0));
    search.current?.focus({ preventScroll: true });
    pop.current?.scrollIntoView({ block: 'nearest' });
    // The sheet's scrim closes it on its own click, so that click lands on nothing under it.
    const onDoc = (e: MouseEvent) => {
      const t = e.target as Node;
      if (!pop.current?.contains(t) && !btn.current?.contains(t) && !scrim.current?.contains(t)) setOpen(false);
    };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [open]);
  useEffect(() => {
    if (open) list.current?.children[at]?.scrollIntoView({ block: 'nearest' });
  }, [open, at, q]);

  const close = () => {
    setOpen(false);
    btn.current?.focus();
  };
  const pick = (icon: IconChoice | undefined) => {
    if (icon === undefined) return;
    before.current = value;
    onChange(icon);
    close();
  };
  const upload = (e: { currentTarget: HTMLInputElement }) => {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!file) return;
    const wrong = pictureProblem(file, ACCEPT);
    if (wrong) setProblem(wrong);
    else pick(file);
  };
  const option = (n: number) => `${id}-${n}`;
  return (
    <div class={`lip${open ? ' is-open' : ''}`}>
      <button
        ref={btn}
        type="button"
        class="lip-btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={`Icon for ${name}: ${label}`}
        title="Change icon"
        disabled={disabled}
        onClick={() => (open ? close() : setOpen(true))}
        data-icon-picker={link}
      >
        {value instanceof File ? <FileImage file={value} class="link-icon" onUnread={() => { onChange(before.current); onUnread(value); }} /> : <LinkIcon link={link} icon={value}>{usual}</LinkIcon>}
        <Icon name="chevronDown" size={10} />
      </button>
      {open && (
        <>
          <div class="lip-scrim" aria-hidden="true" ref={scrim} onClick={close} />
          <div
            ref={pop}
            class="lip-pop"
            role="dialog"
            aria-label={`Icon for ${name}`}
            data-icon-picker-pop
            onKeyDown={(e) => {
              if (e.key !== 'Escape') return;
              e.preventDefault();
              e.stopPropagation();
              close();
            }}
            onFocusOut={(e) => {
              // Tabbing past the end closes it, leaving focus where it went.
              const to = e.relatedTarget as Node | null;
              if (to && !pop.current?.contains(to) && !btn.current?.contains(to)) setOpen(false);
            }}
          >
            <div class="lip-head">
              <strong>Icon for {name}</strong>
              <button type="button" class="btn btn--small" onClick={close}>Done</button>
            </div>
            {/* form="": neither the search nor the file is part of the settings form. */}
            <input
              ref={search}
              class="input"
              type="search"
              form=""
              role="combobox"
              list={undefined}
              aria-label="Search icons"
              aria-expanded="true"
              aria-controls={`${id}-list`}
              aria-autocomplete="list"
              aria-activedescendant={shown.length ? option(at) : undefined}
              placeholder="Search icons"
              value={q}
              onInput={(e) => {
                setQ(e.currentTarget.value);
                setActive(0);
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  pick(shown[at]);
                  return;
                }
                const last = shown.length - 1;
                // Home and End move in the list only from an empty search box.
                const to = { ArrowDown: Math.min(at + 1, last), ArrowUp: Math.max(at - 1, 0), ...(q ? {} : { Home: 0, End: last }) }[e.key];
                if (to === undefined || last < 0) return;
                e.preventDefault();
                setActive(to);
              }}
            />
            <ul ref={list} class="lip-list" tabIndex={-1} id={`${id}-list`} role="listbox" aria-label="Icons">
              {shown.map((icon, i) => (
                <li
                  key={icon}
                  id={option(i)}
                  role="option"
                  class={i === at ? 'is-active' : undefined}
                  aria-selected={icon === value}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => pick(icon)}
                  data-icon-option={icon || 'default'}
                >
                  <span class="lip-icon" aria-hidden="true">{isLinkIcon(icon) ? <BuiltInIcon name={icon} /> : usual}</span>
                  <span>{isLinkIcon(icon) ? linkIconLabel(icon) : 'Default'}</span>
                  {icon === value && <Icon name="check" size={14} />}
                </li>
              ))}
              {!shown.length && <li class="lip-none" role="presentation">No icons match. Try another word, or upload one.</li>}
            </ul>
            <label class="btn lip-upload">
              <Icon name="upload" size={14} />
              Upload a picture
              <input type="file" form="" accept={ACCEPT.join(',')} onChange={upload} aria-describedby={`${id}-hint`} data-icon-upload />
            </label>
            {problem ? <p class="field-error" id={`${id}-hint`} role="alert">{problem}</p> : <p class="field-hint" id={`${id}-hint`}>PNG, JPG or WebP up to 5 MB, or SVG up to 200 KB.</p>}
          </div>
        </>
      )}
    </div>
  );
}
