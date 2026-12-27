/**
 * Officers' notes on an event or a Buildspace project (docs/api.md, Notes): one Markdown text in the
 * shared editor, with live typing. Entries can be added on top at any time, by Dobby or an agent. They
 * go above what is being typed here, and the server puts one this tab has not heard of on top of a save.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { NOTES_MAX } from '../../core/constants';
import type { RecordNotes } from '../../lib/contracts';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { usePeers, type Presence } from '../../lib/live';
import { useDrawerForm } from '../components/Drawer';
import { useSending } from '../components/forms';
import { Async, errorMessage, Loading, Notice } from '../components/states';
import { RichText } from '../richtext/RichText';
import { RichTextView } from '../richtext/RichTextView';
import { preview } from './preview';
import './notes.css';

const ENDPOINTS = {
  event: { read: 'eventNotes', save: 'eventNotesSave' },
  project: { read: 'buildspaceNotes', save: 'buildspaceNotesSave' },
} as const;

interface NotesProps {
  of: keyof typeof ENDPOINTS;
  id: string;
  presence: Presence | null;
  /** An archived project: its notes can be read. */
  locked?: boolean;
  heading?: 'h2' | 'h3';
}

export function Notes({ of, id, presence, locked = false, heading: H = 'h2' }: NotesProps) {
  const notes = useApi(ENDPOINTS[of].read, { params: { id } });
  const [editing, setEditing] = useState(false);
  const [all, setAll] = useState(false);
  const [message, setMessage] = useState('');
  const editButton = useRef<HTMLButtonElement>(null);
  const back = useRef(false);
  const headingId = useId();
  usePeers(presence); // draws again when a colleague saves
  const heard = presence?.lastSaved();
  const { set } = notes;
  // What live typing read is newer than what this page loaded.
  useEffect(() => {
    if (heard) set((d) => ({ notes: { ...d.notes, body: heard.text } }));
  }, [heard, set]);
  useLayoutEffect(() => {
    if (editing || !back.current) return;
    back.current = false;
    editButton.current?.focus();
  }, [editing]);
  const close = (saved?: RecordNotes, stored = !!saved) => {
    back.current = true;
    if (saved) set({ notes: saved });
    setMessage(stored ? 'Notes saved.' : '');
    setEditing(false);
  };
  const body = notes.data?.notes.body ?? '';
  const long = preview(body) !== body.trim();

  return (
    <section class="section notes" aria-labelledby={headingId} data-notes={of}>
      <div class="section-head">
        <H id={headingId}>Notes</H>
        {notes.data && !editing && !locked && (
          <button type="button" class="btn btn--small" ref={editButton} aria-label={body ? 'Edit notes' : 'Add notes'} onClick={() => (setMessage(''), setEditing(true))}>
            {body ? 'Edit' : 'Add notes'}
          </button>
        )}
      </div>
      <Async state={notes} loading={<Loading rows={2} label="Loading the notes" />}>
        {(d): ComponentChildren =>
          editing ? (
            <NotesForm of={of} id={id} stored={d.notes.body} presence={presence} onDone={close} />
          ) : (
            <>
              <RichTextView value={d.notes.body} presence={presence} shorten={all ? undefined : preview} empty={<p class="muted">No notes yet.</p>} />
              {long && (
                <button type="button" class="btn btn--small notes-more" aria-expanded={all} onClick={() => setAll(!all)}>
                  {all ? 'Show less' : 'Show all notes'}
                </button>
              )}
              {message && <p class="small muted" role="status">{message}</p>}
            </>
          )
        }
      </Async>
    </section>
  );
}

function NotesForm({ of, id, stored, presence, onDone }: { of: NotesProps['of']; id: string; stored: string; presence: Presence | null; onDone: (saved?: RecordNotes, stored?: boolean) => void }) {
  const [draft, setDraft] = useState(stored);
  // The stored text the draft goes with: a save tells the server, which refuses one that would lose anything else.
  const [base, setBase] = useState(stored);
  const [error, setError] = useState('');
  const field = useId();
  const { form, busy, send } = useSending(undefined, true);
  const { leave } = useDrawerForm(draft !== base, busy);
  const save = async () => {
    setError('');
    if (draft === base) return onDone(undefined, true); // nothing to send, or an earlier try got through
    try {
      const saved = (await api(ENDPOINTS[of].save, { params: { id }, body: { body: draft, base } })).notes;
      presence?.saved(saved.body);
      onDone(saved);
    } catch (err) {
      // Someone may have saved, or this save got through and its answer did not: the editor takes what is stored, or asks.
      presence?.refresh();
      setError(errorMessage(err));
    }
  };
  return (
    <form
      class="notes-form"
      ref={form}
      inert={busy}
      onSubmit={(e) => {
        e.preventDefault();
        void send(save);
      }}
    >
      <label class="visually-hidden" for={field}>
        Notes
      </label>
      <RichText id={field} value={draft} onChange={setDraft} onAdopt={setBase} presence={presence} maxLength={NOTES_MAX} mergeTop />
      {error && <Notice tone="negative">{error}</Notice>}
      <div class="action-row">
        <button type="submit" class="btn btn--primary btn--small">
          {busy ? 'Saving…' : 'Save notes'}
        </button>
        <button type="button" class="btn btn--small" onClick={() => leave(() => onDone())}>
          Cancel
        </button>
      </div>
    </form>
  );
}
