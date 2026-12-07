/**
 * Read-only rich text: the same Markdown, blocks and styles as the editor. While someone edits
 * the field (presence), their draft shows here live, under their name.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { usePeers, type Presence } from '../../lib/live';
import { PeerBar } from './Presence';
import './richtext.css';

type Render = (md: string) => ComponentChildren;
let renderer: Render | null = null;
let loading: Promise<Render> | null = null;
// A failed chunk load is forgotten, so the next view to mount tries again.
const loadRender = () =>
  (loading ??= import('./render').then(
    (m) => (renderer = m.renderMarkdown),
    (e) => {
      loading = null;
      throw e;
    },
  ));

/** Markdown rendered as blocks; plain text with line breaks until the renderer has loaded. */
export function Rendered({ value }: { value: string }) {
  const [render, setRender] = useState<Render | null>(() => renderer);
  useEffect(() => {
    // Until it loads (or if it cannot), the text stays readable as plain text.
    if (!render) loadRender().then((r) => setRender(() => r), () => {});
  }, []);
  return render ? <>{render(value)}</> : <p class="rt-pending">{value}</p>;
}

export function RichTextView({ value, presence, empty, class: cls }: { value: string | null | undefined; presence?: Presence | null; empty?: ComponentChildren; class?: string }) {
  const peers = usePeers(presence);
  // Someone typing here shows their draft; a save shows the saved text until the page reloads.
  const live = peers.filter((p) => p.editing && p.text !== null).sort((a, b) => b.typedAt - a.typedAt)[0];
  const saved = presence?.lastSaved();
  const text = live?.text ?? saved?.text ?? value ?? '';
  return (
    <div class={`rt rt-view${cls ? ` ${cls}` : ''}`} data-rich-text-view data-live={live ? 'draft' : saved ? 'saved' : undefined}>
      <PeerBar peers={peers} />
      {text.trim() ? <div class="rt-doc">{<Rendered value={text} />}</div> : empty ?? null}
    </div>
  );
}
