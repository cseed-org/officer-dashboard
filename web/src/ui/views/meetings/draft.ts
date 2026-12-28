import type { BodyOf } from '../../../lib/api/client';
import { fromLocalInput, toLocalInput } from '../../../lib/calendar';
import type { MeetingItem, MeetingItemKind, MeetingNote, MeetingRef } from '../../../lib/contracts';

/** An item in the form. `key` is its ID, or a made-up one until it is saved. */
export interface DraftItem extends Pick<MeetingItem, 'kind' | 'certainty' | 'text' | 'done'> {
  key: string;
  id?: string;
  owner: string;
  due: string;
  events: MeetingRef[];
  projects: MeetingRef[];
}
export interface Draft {
  title: string;
  /** Local times, as a datetime-local field has them. */
  starts: string;
  ends: string;
  kind: MeetingNote['kind'];
  attendeeIds: string[];
  summary: string;
  gaps: string[];
  items: DraftItem[];
}

let made = 0;
export const newItem = (kind: MeetingItemKind): DraftItem => ({ key: `new-${++made}`, kind, certainty: 'decided', text: '', owner: '', due: '', done: false, events: [], projects: [] });

export const blankDraft = (me: string): Draft => ({ title: '', starts: toLocalInput(new Date().toISOString()), ends: '', kind: 'written', attendeeIds: [me], summary: '', gaps: [], items: [] });

export const draftOf = (m: MeetingNote): Draft => ({
  title: m.title,
  starts: toLocalInput(m.startsAt),
  ends: toLocalInput(m.endsAt),
  kind: m.kind,
  attendeeIds: m.attendees.map((a) => a.id),
  summary: m.summary,
  gaps: m.gaps,
  items: m.items.map((i) => ({ ...i, key: i.id, owner: i.owner ?? '', due: i.due ?? '' })),
});

/** Equal in everything a save sends. */
export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** What is wrong with the form, by field; an item's by its key. */
export function mistakes(d: Draft): Record<string, string> {
  const out: Record<string, string> = {};
  if (!d.title.trim()) out.title = 'Enter a title.';
  const from = fromLocalInput(d.starts);
  const to = d.ends ? fromLocalInput(d.ends) : null;
  if (!from) out.starts = 'Choose when it started.';
  if (d.ends && !to) out.ends = 'Choose a valid time.';
  else if (from && to && to < from) out.ends = 'It can’t end before it started.';
  else if (from && to && Date.parse(to) - Date.parse(from) > 86_400_000) out.ends = 'It can last 24 hours at most.';
  for (const i of d.items) if (!i.text.trim()) out[i.key] = 'Write what was said, or remove this.';
  return out;
}

/** The request for a form without mistakes. A time that wasn't touched goes back as it came: the field has no seconds. */
export function bodyOf(d: Draft, was: MeetingNote | null): BodyOf<'meetingNoteCreate'> {
  const time = (local: string, iso: string | null | undefined) => (iso && toLocalInput(iso) === local ? iso : fromLocalInput(local));
  return {
    title: d.title.trim(),
    startsAt: time(d.starts, was?.startsAt)!,
    endsAt: d.ends ? time(d.ends, was?.endsAt) : null,
    kind: d.kind,
    attendeeIds: d.attendeeIds,
    eventId: was?.event?.id ?? null,
    summary: d.summary,
    gaps: d.gaps,
    items: d.items.map((i) => ({
      id: i.id, kind: i.kind, certainty: i.certainty, text: i.text.trim(), owner: i.owner.trim() || null, due: i.due.trim() || null, done: i.kind === 'task' && i.done,
      eventIds: i.events.map((e) => e.id), projectIds: i.projects.map((p) => p.id),
    })),
  };
}

const FIELD_NAMES = { title: 'the title', starts: 'the start', ends: 'the end', kind: 'the kind', attendeeIds: 'who was there', summary: 'the summary', gaps: 'the gaps' } as const;

/**
 * Two people's changes to the same notes, put together: `mine` and `theirs` both came from `base`. What only one
 * of them changed is taken. What both changed stays mine, and is named in `both`, so nobody's text goes unseen.
 */
export function merge(base: Draft, mine: Draft, theirs: Draft): { draft: Draft; both: string[] } {
  const both: string[] = [];
  const pick = <T,>(b: T, m: T, t: T, name: string): T => {
    if (same(m, b)) return t;
    if (!same(t, b) && !same(t, m)) both.push(name);
    return m;
  };
  const draft = { ...mine };
  for (const key of Object.keys(FIELD_NAMES) as (keyof typeof FIELD_NAMES)[]) Object.assign(draft, { [key]: pick(base[key], mine[key], theirs[key], FIELD_NAMES[key]) });
  const find = (d: Draft, key: string) => d.items.find((i) => i.key === key);
  const items: DraftItem[] = [];
  for (const m of mine.items) {
    const b = find(base, m.key);
    const t = find(theirs, m.key);
    if (!b) items.push(m); // new here
    else if (t) items.push(pick(b, m, t, `“${m.text.slice(0, 60)}”`));
    else if (!same(m, b)) {
      both.push(`“${m.text.slice(0, 60)}”, which they removed`);
      items.push({ ...m, id: undefined });
    }
  }
  for (const t of theirs.items) if (!find(base, t.key)) items.push(t); // new there
  return { draft: { ...draft, items }, both };
}
