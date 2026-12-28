import { useState, type Dispatch, type StateUpdater } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { MeetingItemKind, MeetingNote } from '../../../lib/contracts';
import type { Presence } from '../../../lib/live';
import { effectiveTimezone, zoneName } from '../../../lib/timezone';
import { DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { FootError } from '../../components/FormNote';
import { useFirstMistake } from '../../components/forms';
import { describe, Field } from '../../components/kit';
import { errorMessage, Notice } from '../../components/states';
import { TeamPicker } from '../../components/TeamPicker';
import { RichText } from '../../richtext/RichText';
import { bodyOf, draftOf, merge, mistakes, newItem, same, type Draft } from './draft';
import { ItemFields } from './ItemFields';
import { ITEM_LABEL, KIND_LABEL } from './labels';

/** Why the server said no, for a 409 with a reason. */
export const refusal = (e: unknown) => (e instanceof ApiCallError && e.status === 409 ? (e.details as { reason?: string } | undefined)?.reason : undefined);

/**
 * New notes, or a change of `meeting`. Someone else may save the same notes meanwhile, and Dobby may add its
 * own: their changes are then put together with what is typed here, and the officer saves again.
 */
export function MeetingForm({ meeting, start, presence, onSaved, onCancel }: {
  meeting: MeetingNote | null;
  start: Draft;
  presence: Presence | null;
  onSaved: (m: MeetingNote) => void;
  onCancel?: () => void;
}) {
  const [draft, setDraft] = useState(start);
  /** The notes this form started from, or were last put together with. */
  const [was, setWas] = useState(meeting);
  const [base, setBase] = useState(start);
  const [joined, setJoined] = useState<{ both: string[]; n: number } | null>(null);
  const [wrong, setWrong] = useState<Record<string, string>>({});
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const { form, refuse } = useFirstMistake();
  const { close } = useDrawerForm(!same(draft, base) || !!joined, busy);

  const putTogether = async () => {
    const theirs = (await api('meetingNote', { params: { id: was!.id } })).meeting;
    const { draft: next, both } = merge(base, draft, draftOf(theirs));
    setDraft(next);
    setBase(draftOf(theirs));
    setWas(theirs);
    setJoined((j) => ({ both, n: (j?.n ?? 0) + 1 }));
  };
  const save = async (e: SubmitEvent) => {
    e.preventDefault();
    if (busy) return;
    const found = mistakes(draft);
    setWrong(found);
    setError('');
    if (Object.keys(found).length) return refuse();
    setBusy(true);
    try {
      const body = bodyOf(draft, was);
      const { meeting: saved } = was
        ? await api('meetingNoteSave', { params: { id: was.id }, body: { ...body, version: was.version } })
        : await api('meetingNoteCreate', { body });
      presence?.saved(saved.summary);
      onSaved(saved);
    } catch (err) {
      try {
        if (refusal(err) !== 'changed') throw err;
        await putTogether();
      } catch (failed) {
        setError(errorMessage(failed));
      }
      setBusy(false);
    }
  };
  return (
    <form class="drawer-form" ref={form} onSubmit={save} noValidate>
      <DrawerBody inert={busy}>
        <div class="fields meeting-form">
          {joined && (
            <Notice tone="attention">
              These notes changed while you were writing. Both changes are put together below: check them and save again.
              {joined.both.length > 0 && ` You both changed ${joined.both.join(', ')}. Yours is kept here, so saving replaces theirs.`}
            </Notice>
          )}
          <Fields key={joined?.n ?? 0} {...{ draft, setDraft, wrong, presence }} meeting={was} base={base.summary} />
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note">{was?.status === 'shared' ? 'Every officer sees what you save.' : was?.status === 'private' ? 'Only the people who were there see this.' : 'This is a draft that only you can see.'}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onCancel && same(draft, base) ? onCancel : close}>Cancel</button>
        <button type="submit" class="btn btn--primary" disabled={busy}>{busy ? 'Saving…' : was ? 'Save' : 'Save draft'}</button>
      </DrawerFoot>
    </form>
  );
}

function Fields({ meeting, draft, setDraft, wrong, presence, base }: {
  meeting: MeetingNote | null;
  draft: Draft;
  setDraft: Dispatch<StateUpdater<Draft>>;
  wrong: Record<string, string>;
  presence: Presence | null;
  base: string;
}) {
  const lookups = useApi('lookups');
  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  const events = lookups.data?.events ?? [];
  // Someone who was there and isn't an officer any more stays on the list.
  const officers = [...new Map([...(lookups.data?.hosts ?? []), ...(meeting?.attendees ?? [])].map((o) => [o.id, { id: o.id, name: o.name }])).values()];
  const fixedReaders = meeting?.status === 'private' && !meeting.mine;
  const add = (kind: MeetingItemKind) => {
    const item = newItem(kind);
    setDraft((d) => ({ ...d, items: [...d.items, item] }));
    requestAnimationFrame(() => document.getElementById(`item-${item.key}`)?.focus());
  };
  return (
    <>
      <Field id="meeting-title" label="Title" error={wrong.title}>
        <input class="input" maxLength={200} value={draft.title} onInput={(e) => set({ title: e.currentTarget.value })} {...describe('meeting-title', wrong.title)} />
      </Field>
      <div class="fields-2 meeting-pair">
        <Field id="meeting-starts" label={`Started · ${zoneName(effectiveTimezone())}`} error={wrong.starts}>
          <input class="input" type="datetime-local" value={draft.starts} onInput={(e) => set({ starts: e.currentTarget.value })} {...describe('meeting-starts', wrong.starts)} />
        </Field>
        <Field id="meeting-ends" label="Ended" optional error={wrong.ends}>
          <input class="input" type="datetime-local" value={draft.ends} onInput={(e) => set({ ends: e.currentTarget.value })} {...describe('meeting-ends', wrong.ends)} />
        </Field>
      </div>
      {meeting?.kind !== 'discord' && (
        <Field id="meeting-kind" label="Kind">
          <select class="select" id="meeting-kind" value={draft.kind} onChange={(e) => set({ kind: e.currentTarget.value as Draft['kind'] })}>
            {(['written', 'in_person'] as const).map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}
          </select>
        </Field>
      )}
      {lookups.status === 'error' && (
        <Notice tone="negative">
          The officers and events didn’t load. What is already chosen stays. <button type="button" class="linkish" onClick={lookups.reload}>Try again</button>
        </Notice>
      )}
      <TeamPicker chips id="meeting-attendees" label="Who was there" teams={officers} value={draft.attendeeIds} disabled={fixedReaders} onChange={(attendeeIds) => set({ attendeeIds })}
        hint={fixedReaders ? 'These people can read the notes, so only whoever wrote them can change this list.' : meeting?.status === 'private' ? 'Only these people and you can read the notes.' : undefined} />
      <label class="field">
        <span class="field-label">Summary</span>
        <RichText maxLength={4000} value={draft.summary} base={base} onChange={(summary) => set({ summary })} presence={presence} />
      </label>
      <fieldset class="fieldset meeting-items-form">
        <legend class="field-label">Decisions, updates and tasks</legend>
        <p class="field-hint">When you share the notes, each one is added to the notes of its events.</p>
        {meeting?.status === 'shared' && <p class="field-hint">Events keep the text they already got: a change here doesn’t change it there.</p>}
        <ul>
          {draft.items.map((item) => (
            <ItemFields key={item.key} item={item} error={wrong[item.key]} events={events}
              onChange={(next) => setDraft((d) => ({ ...d, items: d.items.map((i) => (i.key === next.key ? next : i)) }))}
              onRemove={() => setDraft((d) => ({ ...d, items: d.items.filter((i) => i.key !== item.key) }))} />
          ))}
        </ul>
        <div class="action-row">
          {(['decision', 'update', 'task'] as const).map((kind) => <button type="button" class="btn btn--small" key={kind} onClick={() => add(kind)}>Add {ITEM_LABEL[kind].toLowerCase()}</button>)}
        </div>
      </fieldset>
      {draft.gaps.length > 0 && (
        <fieldset class="fieldset">
          <legend class="field-label">Gaps</legend>
          <ul class="meeting-gaps">
            {draft.gaps.map((g, i) => <li key={i}>{g} <button type="button" class="linkish" aria-label={`Remove the gap ${g}`} onClick={() => set({ gaps: draft.gaps.filter((_, n) => n !== i) })}>Remove</button></li>)}
          </ul>
        </fieldset>
      )}
    </>
  );
}
