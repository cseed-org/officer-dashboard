import { useState } from 'preact/hooks';
import { api, ApiCallError, type ResponseOf } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate } from '../../../lib/format';
import { useAsk } from '../../components/ask';
import { LoadFailed } from '../../components/forms';
import { Notice } from '../../components/states';
import { STATUS } from './labels';
import { MissingPart } from './StepDialog';

type Row = ResponseOf<'formerMeetingNotes'>['items'][number];

export function FormerMeetingNotes({ onChanged }: { onChanged: () => void }) {
  const list = useApi('formerMeetingNotes');
  const ask = useAsk((id) => list.data?.items.find((row) => row.id === id));
  const [done, setDone] = useState<ResponseOf<'formerMeetingDelete'> | null>(null);
  const remove = ({ id, recorder, date, status }: Row) =>
    ask({
      of: id,
      title: 'Delete these notes?',
      body: `${recorder} · ${fmtDate(date)} · ${STATUS[status].label}\n\nThese notes will be gone for everyone. What they added to events will be taken out, including any edits.`,
      confirm: 'Delete notes',
      danger: true,
      audited: true,
      run: async () => {
        try {
          setDone(await api('formerMeetingDelete', { params: { id } }));
        } catch (e) {
          if (e instanceof ApiCallError && e.status === 404) {
            list.reload();
            throw new Error('These notes are gone or the writer’s account is active again.');
          }
          throw e;
        }
        list.set(({ items }) => ({ items: items.filter((row) => row.id !== id) }));
        onChanged();
      },
    });
  return (
    <>
      {done && <Notice tone="positive">Notes deleted.</Notice>}
      {done?.missing && (done.events.length ? done.events.map((event) => <MissingPart key={event.id} event={event} />) : <MissingPart />)}
      {list.status === 'error' && <LoadFailed error={list.error} onRetry={list.reload} />}
      {!!list.data?.items.length && (
        <details class="tidy-card meeting-former">
          <summary>Notes of former officers</summary>
          {list.data.items.map((row) => (
            <div class="meeting-former-row" key={row.id}>
              <span>{row.recorder} · <time dateTime={row.date}>{fmtDate(row.date)}</time> · {STATUS[row.status].label}</span>
              <button type="button" class="btn btn--small" onClick={() => void remove(row)}>Delete notes</button>
            </div>
          ))}
        </details>
      )}
    </>
  );
}
