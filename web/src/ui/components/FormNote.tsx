import type { ComponentChildren } from 'preact';
import { useEffect, useRef } from 'preact/hooks';

/** Why a save failed, in a pop-up's footer (DrawerFoot): in view however long the form is. */
export function FootError({ children }: { children: ComponentChildren }) {
  return (
    <p class="notice notice--negative" role="alert">
      {children}
    </p>
  );
}

/** How a save went, beside its own button. Scrolls just enough to be seen. */
export function SaveNote({ note }: { note: { ok: boolean; text: string } | null }) {
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => ref.current?.scrollIntoView({ block: 'nearest' }), [note]);
  if (!note) return null;
  return (
    <p ref={ref} class={`notice save-note notice--${note.ok ? 'positive' : 'negative'}`} role={note.ok ? 'status' : 'alert'}>
      {note.text}
    </p>
  );
}
