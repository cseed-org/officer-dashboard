/**
 * <RichText>: a Notion-style editor for long text, saved as Markdown. A drop-in for a
 * <textarea>: controlled (`value` + `onChange`) or uncontrolled (`name` + `defaultValue`, read
 * from FormData through a hidden input). The editor core loads lazily on first render.
 *
 * With a `presence` handle it shows who else is in the field and sends this draft live. If
 * someone else saves while this copy has unsaved changes, submitting the form asks first.
 */
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { usePeers, type Presence } from '../../lib/live';
import type { LineTarget, RichEditor, SlashState } from './editor';
import { LineMenu } from './LineMenu';
import { PeerBar } from './Presence';
import { Rendered } from './RichTextView';
import './richtext.css';

let loading: Promise<typeof import('./editor')> | null = null;
// A failed chunk load is forgotten, so the next field to mount tries again.
const loadEditor = () =>
  (loading ??= import('./editor').catch((e) => {
    loading = null;
    throw e;
  }));

export const PLACEHOLDER = 'Write something, or type / for commands';

/** A wrapping label's own words (its .field-label, or its direct text), not the editor's. */
function labelText(label: HTMLLabelElement): string {
  const own = label.querySelector(':scope > .field-label')?.textContent;
  if (own) return own.trim();
  return [...label.childNodes]
    .filter((n) => n.nodeType === 3)
    .map((n) => n.textContent)
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim();
}

export interface RichTextProps {
  value?: string;
  defaultValue?: string | null;
  onChange?: (markdown: string) => void;
  /** Uncontrolled forms: the Markdown is posted under this name. */
  name?: string;
  required?: boolean;
  maxLength?: number;
  placeholder?: string;
  id?: string;
  'aria-describedby'?: string;
  'aria-invalid'?: boolean | 'true' | 'false';
  'aria-label'?: string;
  disabled?: boolean;
  presence?: Presence | null;
  /** "page": an open section that fills the rest of the page (event descriptions). */
  size?: 'short' | 'normal' | 'page';
  /** "menu": the tidy line handle (lines.ts), with a menu to move, copy, change or delete a line. */
  handle?: 'drag' | 'menu';
  /** Someone else saved this field, taken here or not: what the form counts as saved changes with it. */
  onAdopt?: (value: string) => void;
  /** What the record holds, when `value` can be unsaved text from before this editor opened. */
  base?: string;
}

/** Where the slash menu sits, relative to the field: below the caret, or above it (`bottom`). */
type Menu = { s: SlashState; left: number; top?: number; bottom?: number; max: number };

// When the pointer last went down: focus that follows it is a click, anything else came from
// the keyboard (Tab, a skip link, a label shortcut). Text fields always match :focus-visible,
// so the editor tells the two apart itself.
let pointerAt = 0;
if (typeof document !== 'undefined') document.addEventListener('pointerdown', () => (pointerAt = Date.now()), true);
const byKeyboard = () => Date.now() - pointerAt > 600;

const MENU_MAX = 300;
const MENU_GAP = 4;

/** The part of the viewport `el` can show: the window, cut by every scrolling or clipping ancestor. */
function visibleBand(el: HTMLElement): { top: number; bottom: number } {
  let top = 0;
  let bottom = window.visualViewport?.height ?? window.innerHeight;
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (!/auto|scroll|hidden|clip/.test(getComputedStyle(p).overflowY)) continue;
    const r = p.getBoundingClientRect();
    top = Math.max(top, r.top);
    bottom = Math.min(bottom, r.bottom);
  }
  return { top, bottom };
}

/** Below the caret when the menu fits there; otherwise on whichever side has more room, capped to it. */
function placeMenu(s: SlashState, caret: { top: number; bottom: number; left: number }, root: HTMLElement): Menu {
  const box = root.getBoundingClientRect();
  const band = visibleBand(root);
  const below = band.bottom - caret.bottom - MENU_GAP * 2;
  const above = caret.top - band.top - MENU_GAP * 2;
  const left = Math.max(0, Math.min(caret.left - box.left, box.width - 260));
  if (below >= MENU_MAX || below >= above) return { s, left, top: caret.bottom - box.top + MENU_GAP, max: Math.max(96, Math.min(MENU_MAX, below)) };
  return { s, left, bottom: box.bottom - caret.top + MENU_GAP, max: Math.min(MENU_MAX, above) };
}

export function RichText(props: RichTextProps) {
  const { presence, maxLength } = props;
  const controlled = props.value !== undefined;
  const initial = props.value ?? props.defaultValue ?? '';
  const [own, setOwn] = useState(initial);
  const value = controlled ? props.value! : own;
  const root = useRef<HTMLDivElement>(null);
  const mount = useRef<HTMLDivElement>(null);
  const ed = useRef<RichEditor | null>(null);
  const latest = useRef(value);
  const baseline = useRef(props.base ?? value);
  const conflictRef = useRef<{ name: string; text: string } | null>(null);
  const handledSave = useRef<number>(0);
  const cb = useRef(props.onChange);
  cb.current = props.onChange;
  // The editor's callbacks outlive renders: they read the current handle and focus from refs.
  const live = useRef(presence);
  live.current = presence;
  const focusedRef = useRef(false);
  const mod = useRef<typeof import('./editor') | null>(null);
  const keepBtn = useRef<HTMLButtonElement>(null);
  const [ready, setReady] = useState(false);
  const [focused, setFocused] = useState(false);
  const [keyFocus, setKeyFocus] = useState(false);
  const [menu, setMenu] = useState<Menu | null>(null);
  const [lineMenu, setLineMenu] = useState<LineTarget | null>(null);
  const [conflict, setConflict] = useState<{ name: string; text: string } | null>(null);
  const [asking, setAsking] = useState(false);
  const [adopted, setAdopted] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [len, setLen] = useState(value.length);
  const peers = usePeers(presence);
  const menuId = useId();
  const menuEl = useRef<HTMLDivElement>(null);
  // Keep the picked item in view as the arrows move through a menu taller than its room.
  useLayoutEffect(() => {
    const list = menuEl.current;
    const item = list?.children[menu?.s.index ?? -1] as HTMLElement | undefined;
    if (!list || !item) return;
    if (item.offsetTop < list.scrollTop) list.scrollTop = item.offsetTop - 4;
    else if (item.offsetTop + item.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = item.offsetTop + item.offsetHeight - list.clientHeight + 4;
  }, [menu?.s.index, !!menu]);
  const submitter = useRef<HTMLElement | null>(null);

  // Values this editor sent up that the parent has not echoed back yet. A render can carry an
  // older one while typing runs ahead of it; that is an echo, not a new value to load.
  const echoes = useRef<string[]>([]);
  const emit = (md: string) => {
    latest.current = md;
    if (controlled) echoes.current.push(md);
    setLen(md.length);
    if (!controlled) setOwn(md);
    cb.current?.(md);
  };
  const replace = (md: string) => {
    ed.current?.setValue(md);
    emit(md);
  };
  const setConflictBoth = (c: { name: string; text: string } | null) => {
    conflictRef.current = c;
    if (saved) saved.asks = c;
    setConflict(c);
    if (!c) setAsking(false);
  };

  const attrs = (): Record<string, string> => {
    const a: Record<string, string> = {};
    if (props.id) a.id = props.id;
    if (props['aria-describedby']) a['aria-describedby'] = props['aria-describedby'];
    if (props['aria-invalid'] === true || props['aria-invalid'] === 'true' || problem) a['aria-invalid'] = 'true';
    if (props['aria-label']) a['aria-label'] = props['aria-label'];
    if (props.required) a['aria-required'] = 'true';
    // A <label for> names the editor; a wrapping <label> lends its own text.
    const forLabel = props.id ? document.querySelector<HTMLLabelElement>(`label[for="${CSS.escape(props.id)}"]`) : null;
    const wrap = root.current?.closest('label');
    if (!props['aria-label'] && forLabel) {
      forLabel.id ||= `${props.id}-label`;
      a['aria-labelledby'] = forLabel.id;
    } else if (!props['aria-label'] && wrap) a['aria-label'] = labelText(wrap);
    a['aria-placeholder'] = props.placeholder ?? PLACEHOLDER;
    return a;
  };

  // Create the editor once its code has loaded.
  useEffect(() => {
    let gone = false;
    loadEditor().then((m) => {
      if (gone || !mount.current) return;
      mod.current = m;
      ed.current = m.createEditor(mount.current, {
        value: latest.current,
        placeholder: props.placeholder ?? PLACEHOLDER,
        attributes: attrs(),
        editable: !props.disabled,
        maxLength,
        onChange: (md) => {
          emit(md);
          setProblem(null);
          setAdopted(null);
          live.current?.typing(md);
        },
        onState: (view) => {
          const s = m.slashKey.getState(view.state);
          if (!s?.active || !root.current) return setMenu(null);
          setMenu(placeMenu(s, view.coordsAtPos(s.from), root.current));
        },
        onFocus: (on) => {
          setFocused(on);
          setKeyFocus(on && byKeyboard());
          focusedRef.current = on;
          live.current?.editing(on, latest.current);
          if (!on) setMenu(null);
        },
        onLineMenu: props.handle === 'menu' ? (target) => setLineMenu((open) => (open ? null : target)) : undefined,
      });
      setReady(true);
      // If the editor code cannot load, the field keeps showing its text; a remount retries.
    }, () => {});
    return () => {
      gone = true;
      if (focusedRef.current) live.current?.editing(false);
      ed.current?.destroy();
      ed.current = null;
    };
  }, []);

  // Clicking the field's label focuses the editor, as it would a textarea. A wrapping <label>
  // must not pass clicks on to a checkbox or button inside the editor either.
  useEffect(() => {
    if (!ready) return;
    const forLabel = props.id ? document.querySelector<HTMLLabelElement>(`label[for="${CSS.escape(props.id)}"]`) : null;
    const labels = [forLabel, root.current?.closest('label') ?? null].filter((l): l is HTMLLabelElement => !!l);
    const go = (e: MouseEvent) => {
      e.preventDefault();
      if (!root.current?.contains(e.target as Node)) ed.current?.focus();
    };
    labels.forEach((l) => l.addEventListener('click', go));
    return () => labels.forEach((l) => l.removeEventListener('click', go));
  }, [ready, props.id]);

  useLayoutEffect(() => {
    if (!ready || !ed.current) return;
    const a = attrs();
    if (menu) {
      a['aria-expanded'] = 'true';
      a['aria-controls'] = menuId;
      a['aria-activedescendant'] = `${menuId}-${menu.s.index}`;
    }
    ed.current.setAttributes(a);
    ed.current.setEditable(!props.disabled);
  }, [ready, props.id, props['aria-describedby'], props['aria-invalid'], props.disabled, problem, menu?.s.index, !!menu]);

  // The parent replaced the value (loaded a record, or cleared the field after a save).
  useLayoutEffect(() => {
    if (!controlled) return;
    if (props.value === latest.current) {
      echoes.current = [];
      return;
    }
    if (echoes.current.includes(props.value!)) return;
    echoes.current = [];
    latest.current = props.value!;
    baseline.current = props.value!;
    setLen(props.value!.length);
    setConflictBoth(null);
    ed.current?.setValue(props.value!);
  }, [props.value]);

  // Someone else saved this field.
  const saved = presence?.lastSaved();
  useEffect(() => {
    if (!saved || saved.at === handledSave.current) return;
    handledSave.current = saved.at;
    // Still open from before this editor did: the form closed and came back.
    const asked = saved.asks;
    setConflictBoth(null);
    props.onAdopt?.(saved.text);
    if (saved.text === latest.current) baseline.current = saved.text;
    if (saved.text === baseline.current && (!asked || saved.text === latest.current)) return;
    if (latest.current === baseline.current) {
      // Nothing changed here: take their version, so saving this form keeps it.
      baseline.current = saved.text;
      replace(saved.text);
      setAdopted(saved.user.name);
    } else setConflictBoth({ name: saved.user.name, text: saved.text });
  }, [saved?.at]);

  // This tab's form saved the field (it calls presence.saved after the write succeeds).
  const mySave = presence?.ownSave();
  useEffect(() => {
    if (!mySave || mySave.at < handledSave.current) return;
    baseline.current = mySave.text;
    setConflictBoth(mySave.asks ?? null);
  }, [mySave?.at]);

  // "Updated with …" fades after a while (a local edit clears it at once).
  useEffect(() => {
    if (!adopted) return;
    const t = setTimeout(() => setAdopted(null), 8000);
    return () => clearTimeout(t);
  }, [adopted]);

  // Before the form saves: required, length, and the overwrite question.
  useEffect(() => {
    const form = root.current?.closest('form');
    if (!form) return;
    const doc = form.ownerDocument;
    const onSubmit = (e: SubmitEvent) => {
      if (e.target !== form) return;
      const md = latest.current;
      const stop = () => {
        e.preventDefault();
        e.stopImmediatePropagation();
      };
      if (props.required && !md.trim()) {
        stop();
        setProblem('Fill in this field.');
        ed.current?.focus();
        return;
      }
      if (maxLength && md.length > maxLength) {
        stop();
        setProblem(`Shorten this to ${maxLength.toLocaleString()} characters or fewer.`);
        ed.current?.focus();
        return;
      }
      if (conflictRef.current) {
        stop();
        submitter.current = (e.submitter as HTMLElement | null) ?? null;
        setAsking(true);
        return;
      }
    };
    const onReset = (e: Event) => {
      if (e.target !== form || controlled) return;
      setTimeout(() => replace(props.defaultValue ?? ''));
    };
    // Capture on the document runs before the form's own submit handler.
    doc.addEventListener('submit', onSubmit, true);
    doc.addEventListener('reset', onReset, true);
    return () => {
      doc.removeEventListener('submit', onSubmit, true);
      doc.removeEventListener('reset', onReset, true);
    };
  }, [props.required, maxLength]);

  useEffect(() => {
    if (asking) keepBtn.current?.focus();
  }, [asking]);

  const keepMine = () => {
    const form = root.current?.closest('form');
    // Answered: only other text asks again, also when this save fails.
    baseline.current = conflictRef.current?.text ?? baseline.current;
    setConflictBoth(null);
    if (form) form.requestSubmit(submitter.current && form.contains(submitter.current) ? (submitter.current as HTMLButtonElement) : undefined);
  };
  const takeTheirs = () => {
    const c = conflictRef.current;
    if (!c) return;
    baseline.current = c.text;
    replace(c.text);
    props.onAdopt?.(c.text);
    setConflictBoth(null);
    ed.current?.focus();
  };

  const others = peers.filter((p) => p.editing);
  const draft = others.find((p) => p.text !== null && p.text !== latest.current);
  const size = props.size ?? 'normal';
  const near = maxLength && len > maxLength * 0.9;
  return (
    <div
      ref={root}
      class={`rt rt-field rt-field--${size}${focused ? ' is-focused' : ''}${keyFocus ? ' is-key-focus' : ''}${props.disabled ? ' is-disabled' : ''}`}
      data-rich-text={props.name ?? props.id ?? ''}
      data-state={ready ? 'ready' : 'loading'}
    >
      <PeerBar peers={peers} also={others.length > 0 && (focused || latest.current !== baseline.current)} />
      <div class="rt-editor" ref={mount}>
        {!ready && (value ? <div class="rt-doc rt-doc--static"><Rendered value={value} /></div> : <div class="rt-doc rt-doc--static rt-placeholder-static">{props.placeholder ?? PLACEHOLDER}</div>)}
      </div>
      {props.name && <input type="hidden" name={props.name} value={value} />}
      {menu && (
        <div
          ref={menuEl}
          class={`rt-slash${menu.bottom !== undefined ? ' is-above' : ''}`}
          id={menuId}
          role="listbox"
          aria-label="Turn into"
          style={{ left: `${menu.left}px`, maxHeight: `${menu.max}px`, ...(menu.bottom !== undefined ? { bottom: `${menu.bottom}px` } : { top: `${menu.top}px` }) }}
          onMouseDown={(e) => e.preventDefault()}>
          {menu.s.items.length ? (
            menu.s.items.map((it, i) => (
              <div
                key={it.id}
                id={`${menuId}-${i}`}
                role="option"
                aria-selected={i === menu.s.index}
                class="rt-slash-item"
                data-slash={it.id}
                // Not mouseenter: the menu opening or scrolling under a pointer at rest fires that too.
                onMouseMove={() => {
                  const v = ed.current?.view;
                  if (i !== menu.s.index && v && mod.current) v.dispatch(v.state.tr.setMeta(mod.current.slashKey, mod.current.pickMeta(i)));
                }}
                onClick={() => ed.current?.runSlash(it)}
              >
                <span class="rt-slash-glyph" aria-hidden="true">
                  {it.glyph}
                </span>
                <span class="rt-slash-text">
                  <span class="rt-slash-title">{it.title}</span>
                  <span class="rt-slash-hint">{it.hint}</span>
                </span>
              </div>
            ))
          ) : (
            <div class="rt-slash-empty">No matching block</div>
          )}
        </div>
      )}
      {lineMenu && ed.current && (
        <LineMenu
          handle={lineMenu.handle}
          actions={{
            ...ed.current.line(lineMenu.line),
            run: (what) => {
              setLineMenu(null);
              ed.current?.runLine(lineMenu.line, what);
            },
          }}
          onClose={(refocus) => {
            setLineMenu(null);
            if (refocus) lineMenu.handle.focus();
          }}
        />
      )}
      {draft && (
        <details class="rt-peer-draft">
          <summary>See {draft.user.name.split(/\s+/)[0]}’s draft</summary>
          <div class="rt-doc">
            <Rendered value={draft.text!} />
          </div>
        </details>
      )}
      {adopted && !conflict && (
        <p class="field-hint rt-note" role="status">
          Updated with {adopted}’s saved changes.
        </p>
      )}
      {conflict && !asking && (
        <p class="field-hint rt-note" role="status">
          {conflict.name} saved a newer version while you were editing. Saving will ask first.
        </p>
      )}
      {conflict && asking && (
        <div class="notice notice--attention rt-conflict" role="alertdialog" aria-label="Overwrite their changes?" data-rt-conflict>
          <p>{conflict.name} changed this while you were editing.</p>
          <div class="action-row">
            {/* aria-label: inside a field's wrapping <label>, the label would name these buttons. */}
            <button type="button" class="btn btn--primary btn--small" onClick={keepMine} ref={keepBtn} aria-label="Keep yours">
              Keep yours
            </button>
            <button type="button" class="btn btn--small" onClick={takeTheirs} aria-label="Take theirs">
              Take theirs
            </button>
          </div>
        </div>
      )}
      {problem && (
        <p class="field-error" role="alert">
          {problem}
        </p>
      )}
      {near && (
        <p class={`field-hint rt-count${maxLength && len > maxLength ? ' is-over' : ''}`}>
          {len.toLocaleString()} / {maxLength!.toLocaleString()}
        </p>
      )}
    </div>
  );
}
