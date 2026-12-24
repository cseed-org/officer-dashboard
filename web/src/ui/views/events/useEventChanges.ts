import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { EventsListItem } from '../../../lib/contracts';
import { type EventGroup, GROUP_NAME, groupOf } from './groups';
import type { LoadedEvents } from './useEveryEvent';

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
    // A search can leave the group out.
    requestAnimationFrame(() => (document.getElementById(id) ?? document.getElementById('period'))?.focus());
  };
  requestAnimationFrame(step);
}

/** Where an event went. `undo` is the event as it was, when the change can be taken back here. */
export interface MovedNote {
  id: string;
  text: string;
  undo?: EventsListItem;
}
const NOTES = 3;

/** Whether Luma Plus would publish the event, which it doesn't have yet, when No Luma is taken back. */
async function wouldPublish(id: string) {
  const { luma, lumaId } = (await api('eventDetail', { params: { id } })).event;
  return luma.plan === 'plus' && !luma.lumaEventId && !lumaId;
}

interface Options {
  /** Every event, as last loaded. */
  all?: LoadedEvents;
  /** The events the page shows: all of them, or those a search found. */
  shown?: LoadedEvents;
  /** Loads the events again and returns the number of that load. */
  reload: () => number;
  /** Whether to follow events: only the list has groups. */
  follows: boolean;
  /** A panel is open over the list. */
  panelOpen: boolean;
}

/**
 * What the officer changes here, until the loaded events have it: a saved "No guest list" counts at
 * once, and an event changed in a panel is followed to its new group, because its row, and with it
 * the focus, is gone from the old one.
 */
export function useEventChanges({ all, shown, reload, follows, panelOpen }: Options) {
  const [marks, setMarks] = useState<Record<string, { guestData: EventsListItem['guestData']; load: number }>>({});
  const [followed, setFollowed] = useState<{ id: string; from: EventGroup; load: number }[]>([]);
  const [notes, setNotes] = useState<MovedNote[]>([]);
  const [saving, setSaving] = useState<string[]>([]);
  const [error, setError] = useState<unknown>(null);
  /** Before the next render, a second press would still find its button. */
  const writing = useRef(new Set<string>());

  const items = useMemo(
    () => shown?.items.map((e) => (marks[e.id] && marks[e.id]!.load > shown.load ? { ...e, guestData: marks[e.id]!.guestData } : e)),
    [shown, marks],
  );

  const moved = (e: EventsListItem, to: EventGroup, undo?: EventsListItem) => {
    setNotes((list) => [...list.filter((n) => n.id !== e.id), { id: e.id, text: `${e.name} is now under ${GROUP_NAME[to]}.`, undo }].slice(-NOTES));
    focusAfterDialogs(GROUP_HEADING[to]);
  };

  useEffect(() => {
    if (panelOpen || !all || !shown) return;
    const due = followed.filter((f) => f.load <= Math.min(all.load, shown.load));
    if (!due.length) return;
    setFollowed((list) => list.filter((f) => !due.includes(f)));
    for (const { id, from } of due) {
      const e = all.items.find((x) => x.id === id);
      const to = e && groupOf(e, Date.now());
      if (to && to !== from) moved(e, to);
    }
  }, [followed, panelOpen, all, shown]);

  /** `id` was changed in a panel. */
  const changed = (id: string) => {
    setNotes((list) => list.filter((n) => n.undo));
    const load = reload();
    const e = items?.find((x) => x.id === id);
    if (!follows || !e) return;
    const from = groupOf(e, Date.now());
    // Changed twice in one panel: it still left the group it was in at first.
    setFollowed((list) => [...list.filter((f) => f.id !== id), { id, from: list.find((f) => f.id === id)?.from ?? from, load }]);
  };

  const setNoLuma = async (e: EventsListItem, noLuma: boolean) => {
    if (writing.current.has(e.id)) return;
    writing.current.add(e.id);
    setSaving([...writing.current]);
    setError(null);
    try {
      const publishes = wouldPublish(e.id).catch(() => null);
      if (!noLuma) {
        // The plan can have changed since Undo was offered.
        const now = await publishes;
        if (now !== false) throw new Error(now ? `${e.name} stays without a guest list, because Luma Plus would publish it as a new event.` : `${e.name} stays without a guest list, because its Luma status could not be checked. Try again.`);
      }
      await api('eventUpdate', { params: { id: e.id }, body: { noLuma } });
      const undo = noLuma && (await publishes) === false ? e : undefined;
      const guestData = noLuma ? 'notNeeded' : e.guestData;
      const load = reload();
      setMarks((m) => ({ ...m, [e.id]: { guestData, load } }));
      moved(e, groupOf({ ...e, guestData }, Date.now()), undo);
    } catch (problem) {
      setError(problem);
    } finally {
      writing.current.delete(e.id);
      setSaving([...writing.current]);
    }
  };

  return { items, notes, saving, error, changed, setNoLuma, forget: (id: string) => setNotes((list) => list.filter((n) => n.undo && n.id !== id)) };
}
