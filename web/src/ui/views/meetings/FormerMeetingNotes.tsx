import { useState } from 'preact/hooks';
import { api, ApiCallError, type ResponseOf } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate } from '../../../lib/format';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { LoadFailed } from '../../components/forms';
import { errorMessage, Notice } from '../../components/states';
import { STATUS } from './labels';
import { MissingPart } from './StepDialog';

type Row = ResponseOf<'formerMeetingNotes'>['items'][number];
const question = 'Delete these notes?';

export function FormerMeetingNotes({ onChanged }: { onChanged: () => void }) {
  const list = useApi('formerMeetingNotes');
  const [selected, select] = useState<Row | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [done, setDone] = useState<ResponseOf<'formerMeetingDelete'> | null>(null);
  const remove = async () => {
    if (!selected || busy) return;
    setBusy(true);
    try {
      const result = await api('formerMeetingDelete', { params: { id: selected.id } });
      list.set(({ items }) => ({ items: items.filter((row) => row.id !== selected.id) }));
      setDone(result);
      onChanged();
    } catch (e) {
      setError(e instanceof ApiCallError && e.status === 404 ? 'These notes are gone or the writer’s account is active again.' : errorMessage(e));
      list.reload();
    } finally {
      select(null);
      setBusy(false);
    }
  };
  return (
    <>
      {error && <Notice tone="negative">{error}</Notice>}
      {done && <Notice tone="positive">Notes deleted.</Notice>}
      {done?.missing && (done.events.length ? done.events.map((event) => <MissingPart key={event.id} event={event} />) : <MissingPart />)}
      {list.status === 'error' && <LoadFailed error={list.error} onRetry={list.reload} />}
      {!!list.data?.items.length && (
        <details class="tidy-card meeting-former">
          <summary>Notes of former officers</summary>
          {list.data.items.map((row) => (
            <div class="meeting-former-row" key={row.id}>
              <span>{row.recorder} · <time dateTime={row.date}>{fmtDate(row.date)}</time> · {STATUS[row.status].label}</span>
              <button type="button" class="btn btn--small" onClick={() => {
                setDone(null);
                setError('');
                select(row);
              }}>Delete notes</button>
            </div>
          ))}
        </details>
      )}
      {selected && (
        <ConfirmDialog label={question} title={question} busy={busy} onClose={() => select(null)}>
          <DrawerBody>
            <p class="meeting-title">{selected.recorder} · {fmtDate(selected.date)} · {STATUS[selected.status].label}</p>
            <p>These notes will be gone for everyone. What they added to events will be taken out, including any edits.</p>
          </DrawerBody>
          <DrawerFoot>
            <button type="button" class="btn" disabled={busy} onClick={() => select(null)}>Cancel</button>
            <button type="button" class="btn btn--danger" disabled={busy} onClick={() => void remove()}>Delete notes</button>
          </DrawerFoot>
        </ConfirmDialog>
      )}
    </>
  );
}
