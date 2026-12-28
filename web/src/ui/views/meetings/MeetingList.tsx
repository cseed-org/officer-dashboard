import { useEffect, useState } from 'preact/hooks';
import { api, type ResponseOf } from '../../../lib/api/client';
import type { useApi } from '../../../lib/api/useApi';
import type { MeetingNoteListItem } from '../../../lib/contracts';
import { fmtDate, plural } from '../../../lib/format';
import { Badge, Dash, DataTable, type Column } from '../../components/kit';
import { Async, Empty, errorMessage, Notice } from '../../components/states';
import { deletesSoon, dobbyWorks, KIND_LABEL, STATUS } from './labels';

const events = (m: MeetingNoteListItem) => m.events.map((e) => e.name).join(', ');
/** What the officer has to know before anything else about the notes. */
const urgent = (m: MeetingNoteListItem) => [m.recording === 'failed' && 'Dobby couldn’t write the notes', deletesSoon(m)].filter(Boolean).join('. ');
const note = (m: MeetingNoteListItem) =>
  urgent(m) || (dobbyWorks(m) ? 'Dobby is working on it' : m.status === 'draft' ? 'Only you see this' : m.status === 'private' ? 'Only the people who were there' : '');

export function MeetingList({ list, onOpen, onAdd }: { list: ReturnType<typeof useApi<'meetingNotes'>>; onOpen: (id: string) => void; onAdd: () => void }) {
  return (
    <Async state={list}>
      {(first) => <Pages first={first} onOpen={onOpen} onAdd={onAdd} />}
    </Async>
  );
}

function Pages({ first, onOpen, onAdd }: { first: ResponseOf<'meetingNotes'>; onOpen: (id: string) => void; onAdd: () => void }) {
  const [more, setMore] = useState<ResponseOf<'meetingNotes'> | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  // The first page was read again: what followed the old one may have moved.
  useEffect(() => setMore(null), [first]);
  const rows = [...new Map([...first.items, ...(more?.items ?? [])].map((m) => [m.id, m])).values()];
  const cursor = (more ?? first).nextCursor;
  const load = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await api('meetingNotes', { query: { cursor: cursor! } });
      setMore((m) => ({ ...next, items: [...(m?.items ?? []), ...next.items] }));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  if (!rows.length)
    return (
      <Empty title="No meeting notes yet" action={<button type="button" class="btn btn--primary" onClick={onAdd}>Write notes</button>}>
        Notes start as a draft that only you can see.
      </Empty>
    );
  const columns: Column<MeetingNoteListItem>[] = [
    {
      key: 'title', label: 'Meeting', primary: true, width: '34%', title: (m) => m.title,
      render: (m) => <a class="tt-link" href={`/meeting-notes?id=${encodeURIComponent(m.id)}`}>{m.title}</a>,
    },
    { key: 'date', label: 'Date', width: '130px', render: (m) => <time dateTime={m.startsAt}>{fmtDate(m.startsAt)}</time> },
    { key: 'events', label: 'Events', width: '24%', hideUnder: 620, title: events, render: (m) => events(m) || <Dash /> },
    { key: 'kind', label: 'Kind', width: '130px', hideUnder: 1000, render: (m) => KIND_LABEL[m.kind] },
    { key: 'by', label: 'Written by', width: '16%', hideUnder: 760, render: (m) => m.recorder.name },
    { key: 'tasks', label: 'Open tasks', width: '100px', num: true, hideUnder: 760, render: (m) => m.openTasks || <Dash /> },
    { key: 'status', label: 'Status', width: '26%', phone: 'status', title: note, render: (m) => <><Badge tone="neutral" hue={STATUS[m.status].hue}>{STATUS[m.status].label}</Badge> <span class="muted small meeting-row-note">{note(m)}</span></> },
  ];
  return (
    <>
      <DataTable compact caption="Meetings, latest first" rows={rows} columns={columns} rowKey={(m) => m.id} onOpen={(m) => onOpen(m.id)} rowData={(m) => ({ 'data-meeting-row': m.id })}
        phoneLine={(m) => [urgent(m), fmtDate(m.startsAt), events(m) || (urgent(m) ? '' : note(m))].filter(Boolean).join(' · ')} />
      {!!error && <Notice tone="negative">{errorMessage(error)}</Notice>}
      <p class="list-foot">
        {cursor ? `The latest ${rows.length}` : plural(rows.length, 'meeting')}
        {cursor && <button type="button" class="btn btn--small" disabled={busy} onClick={() => void load()}>{busy ? 'Loading…' : 'Show older meetings'}</button>}
      </p>
    </>
  );
}
