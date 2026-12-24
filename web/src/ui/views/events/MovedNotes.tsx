import type { EventsListItem } from '../../../lib/contracts';
import type { MovedNote } from './useEventChanges';

/** Says where the events that were just changed went. */
export const MovedNotes = ({ notes, saving, onUndo }: { notes: MovedNote[]; saving: string[]; onUndo: (e: EventsListItem) => void }) =>
  notes.length ? (
    <div class="notice notice--positive ev-notes" role="status" id="moved-note">
      {notes.map(({ id, text, undo }) => (
        <p key={id}>
          {text}
          {undo && (
            <>
              {' '}
              <button type="button" class="linkish" aria-label={`Undo for ${undo.name}`} disabled={saving.includes(id)} onClick={() => onUndo(undo)}>
                Undo
              </button>
            </>
          )}
        </p>
      ))}
    </div>
  ) : null;
