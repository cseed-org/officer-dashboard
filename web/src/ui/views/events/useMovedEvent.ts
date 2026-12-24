import { useEffect, useRef, useState } from 'preact/hooks';
import { type EventGroup, type EventGroups, groupOf } from './groups';

/** The heading each group is reached by. */
export const GROUP_HEADING: Record<EventGroup, string> = {
  upcoming: 'events-upcoming-h',
  wrapUp: 'events-wrap-up-h',
  completed: 'events-completed-btn',
  cancelled: 'events-cancelled-btn',
};

/** Focuses an element once every dialog has closed: each gives the focus back to its opener first. */
export function focusAfterDialogs(id: string) {
  let tries = 0;
  const step = () => {
    if (document.querySelector('dialog[open]') && tries++ < 60) return void requestAnimationFrame(step);
    requestAnimationFrame(() => document.getElementById(id)?.focus());
  };
  requestAnimationFrame(step);
}

/**
 * Follows a changed event to its new group: its row, and with it the focus, is gone from the old
 * one. Call `watch` before the list loads again. `onMoved` runs once no panel is open over the list.
 */
export function useMovedEvent(groups: EventGroups | null, panelOpen: boolean, onMoved: (id: string, to: EventGroup) => void) {
  const [watched, setWatched] = useState<{ id: string; from: EventGroup; seen: EventGroups } | null>(null);
  const moved = useRef(onMoved);
  moved.current = onMoved;
  useEffect(() => {
    if (!watched || panelOpen || !groups || groups === watched.seen) return;
    setWatched(null);
    const to = groupOf(groups, watched.id);
    if (!to || to === watched.from) return;
    moved.current(watched.id, to);
    focusAfterDialogs(GROUP_HEADING[to]);
  }, [watched, panelOpen, groups]);
  return (id: string) => {
    const from = groups && groupOf(groups, id);
    // Changed twice in one panel: it still left the group it was in at first.
    if (from) setWatched((w) => (w?.id === id ? w : { id, from, seen: groups }));
  };
}
