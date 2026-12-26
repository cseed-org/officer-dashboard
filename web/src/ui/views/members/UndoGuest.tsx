/** Taking back "It's them": a guest who was made part of this member is a guest again. */
import { useState } from 'preact/hooks';
import { api, type ResponseOf } from '../../../lib/api/client';
import type { PersonMerge } from '../../../lib/contracts';
import { plural } from '../../../lib/format';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { errorMessage } from '../../components/states';

/** The guest, told apart from the member: often they have the same name. */
export const guestName = (g: PersonMerge, member: string) => (g.name && g.name.toLowerCase() !== member.toLowerCase() ? g.name : g.email);

export function UndoGuest({ name, merge: g, onClose, onDone, onStale }: { name: string; merge: PersonMerge; onClose: () => void; onDone: (r: ResponseOf<'mergeUndo'>) => void; onStale: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const undo = async () => {
    setBusy(true);
    setError('');
    try {
      onDone(await api('mergeUndo', { params: { id: g.id } }));
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
      // What is behind the dialog may be out of date: someone else undid it, or the answer was lost.
      onStale();
    }
  };
  const guest = guestName(g, name);
  return (
    <ConfirmDialog label="Undo It's them" title={`Not ${name}?`} busy={busy} onClose={onClose}>
      <DrawerBody>
        <ul class="members-consequences">
          <li>{g.events ? `${plural(g.events, 'event')} under ${g.email} ${g.events === 1 ? 'leaves' : 'leave'} ${name}’s timeline.` : `No events are under ${g.email} now.`}</li>
          <li>{g.email} is no longer saved as {name}’s email.</li>
          <li>{guest} is an attendee again, and you won’t be asked about this pair.</li>
        </ul>
      </DrawerBody>
      <DrawerFoot>
        {error && <p class="notice notice--negative" role="alert">{error}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onClose}>{error ? 'Close' : 'Cancel'}</button>
        <button type="button" class="btn btn--primary" disabled={busy} onClick={() => void undo()}>{busy ? 'Undoing…' : 'Undo'}</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}
