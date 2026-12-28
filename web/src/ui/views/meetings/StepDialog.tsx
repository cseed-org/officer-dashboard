import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { MeetingNote, MeetingPart } from '../../../lib/contracts';
import { href } from '../../../lib/routes';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { FootError } from '../../components/FormNote';
import { Async, errorMessage, Notice } from '../../components/states';
import { RichTextView } from '../../richtext/RichTextView';
import { dobbyWorks } from './labels';
import { refusal } from './MeetingForm';

export type Step = 'share' | 'private' | 'delete';
const TITLE: Record<Step, string> = { share: 'Share these notes?', private: 'Make these notes private?', delete: 'Delete these notes?' };
const GO: Record<Step, string> = { share: 'Share', private: 'Make private', delete: 'Delete notes' };
const CALL = { share: 'meetingNoteShare', private: 'meetingNotePrivate', delete: 'meetingNoteDelete' } as const;
const names = (parts: MeetingPart[]) => parts.map((p) => p.event.name).join(', ');

/** Who can still read private notes: by name, since any officer could change who was there while they were shared. */
function readersAfter(m: MeetingNote) {
  const others = m.attendees.filter((a) => a.id !== m.recorder.id).map((a) => a.name);
  return others.length ? `Only you and these people will be able to read them: ${others.join(', ')}.` : 'Only you will be able to read them.';
}

/** What will happen, before it does: each event's part exactly as it will land, or what is taken out again. */
export function StepDialog({ step, meeting, onStale, onDone, onClose, onEdit }: { step: Step; meeting: MeetingNote; onStale: () => void; onDone: () => void; onClose: () => void; onEdit: () => void }) {
  const read = useApi('meetingNoteParts', { params: { id: meeting.id } });
  const [edited, setEdited] = useState<'remove' | 'keep' | null>(null);
  const [withoutDobby, setWithoutDobby] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const parts = read.data?.parts ?? [];
  // The names and states here are `meeting`'s, so it has to be the version that the step is sent for.
  const seen = read.data?.version;
  const stale = seen !== undefined && seen !== meeting.version;
  const reloadParts = read.reload;
  useEffect(() => {
    if (!stale) return;
    onStale();
    reloadParts();
  }, [stale, seen, meeting.version, onStale, reloadParts]);
  const waits = step !== 'delete' && dobbyWorks(meeting);
  const restricted = step === 'share' && meeting.restricted && meeting.status !== 'shared';
  const asksEdited = step !== 'share' && parts.some((p) => p.state === 'edited');
  const full = step === 'share' ? parts.filter((p) => p.state === 'new' && p.full) : [];
  const ready = read.status === 'ready' && !stale && !full.length && !(waits && !withoutDobby) && !(restricted && !confirmed) && !(asksEdited && !edited);
  const go = async () => {
    if (busy || !read.data) return;
    setBusy(true);
    setError('');
    try {
      await api(CALL[step], {
        params: { id: meeting.id },
        body: { version: read.data.version, preview: read.data.preview, edited: edited ?? undefined, withoutDobby: withoutDobby || undefined, confirmRestricted: confirmed || undefined },
      });
      onDone();
    } catch (e) {
      setError(refusal(e) === 'changed' ? 'Something changed since you opened this, so nothing happened yet. Look again at what is above.' : errorMessage(e));
      if (refusal(e)) read.reload();
      setBusy(false);
    }
  };
  return (
    <ConfirmDialog label={TITLE[step]} title={TITLE[step]} busy={busy} onClose={onClose}>
      <DrawerBody inert={busy}>
        <div class="stack meeting-step">
          <p>{step === 'share' ? 'Every officer will be able to read and change these notes.'
            : step === 'private' ? readersAfter(meeting)
            : 'They are gone for everyone, and can’t be brought back.'}</p>
          {restricted && (
            <Notice tone="attention">Some officers may not be able to read the Discord channel this comes from.</Notice>
          )}
          <Async state={read}>{() => <Parts step={step} parts={parts} />}</Async>
          {full.length > 0 && (
            <Notice tone="negative">
              The notes of {names(full)} are full, so nothing can be shared yet. Shorten them ({full.map((p, i) => <>{i > 0 && ', '}<a href={href.event(p.event.id)}>{p.event.name}</a></>)}), or take the event off these items.
            </Notice>
          )}
          {asksEdited && (
            <fieldset class="fieldset">
              <legend class="field-label">Someone changed the part in {names(parts.filter((p) => p.state === 'edited'))}. What should happen to it?</legend>
              <label class="check"><input type="radio" name="edited" checked={edited === 'keep'} onChange={() => setEdited('keep')} /><span>Leave it in the event’s notes</span></label>
              <label class="check"><input type="radio" name="edited" checked={edited === 'remove'} onChange={() => setEdited('remove')} /><span>Take it out, with their changes</span></label>
            </fieldset>
          )}
          {restricted && <label class="check"><input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.currentTarget.checked)} /><span>Every officer may know this</span></label>}
          {waits && <label class="check"><input type="checkbox" checked={withoutDobby} onChange={(e) => setWithoutDobby(e.currentTarget.checked)} /><span>Go on without Dobby’s notes. They won’t be added later.</span></label>}
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note" />}
        {step === 'share' && <button type="button" class="btn" disabled={busy} onClick={onEdit}>Change events</button>}
        <button type="button" class="btn" disabled={busy} onClick={onClose}>Cancel</button>
        <button type="button" class={`btn ${step === 'delete' ? 'btn--danger' : 'btn--primary'}`} disabled={busy || !ready} data-step-go onClick={() => void go()}>{GO[step]}</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}

export function MissingPart({ event }: { event?: MeetingPart['event'] }) {
  return (
    <Notice tone="attention">
      Someone changed the notes of {event ? <a href={href.event(event.id)}>{event.name}</a> : 'an event'}, so this part can’t be found. Check them yourself.
    </Notice>
  );
}

function Parts({ step, parts }: { step: Step; parts: MeetingPart[] }) {
  if (step !== 'share') {
    const there = parts.filter((p) => p.state === 'added' || p.state === 'edited');
    const lost = parts.filter((p) => p.state === 'gone');
    return (
      <>
        {there.length > 0 && <p>What these notes added is taken out of the notes of: {names(there)}.</p>}
        {lost.map((p) => <MissingPart key={p.event.id} event={p.event} />)}
        {!there.length && !lost.length && <p>No event’s notes have a part of these notes to take out, so nothing changes there.</p>}
      </>
    );
  }
  const next = parts.filter((p) => p.state === 'new');
  const before = parts.filter((p) => p.state !== 'new');
  return (
    <>
      {next.length ? <p>This is added to the notes of {next.length === 1 ? 'one event' : `${next.length} events`}, exactly as you see it:</p> : <p>Nothing is added to an event’s notes{before.length ? '.' : ', because no event is on any item.'}</p>}
      {next.map((p) => (
        <section class="meeting-part" key={p.event.id} data-meeting-part={p.event.id}>
          <h3>{p.event.name}</h3>
          <RichTextView value={p.text} />
        </section>
      ))}
      {before.length > 0 && <p class="muted small">Added before, and not added again: {names(before)}.</p>}
    </>
  );
}
