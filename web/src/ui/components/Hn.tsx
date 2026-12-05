import { h, type ComponentChildren } from 'preact';

/** A heading at `level` (capped at h6), for a part shown under different headings in different places. */
export function Hn({ level, class: cls, id, children }: { level: number; class?: string; id?: string; children: ComponentChildren }) {
  return h(`h${Math.min(6, Math.max(2, level))}`, { class: cls, id }, children);
}
