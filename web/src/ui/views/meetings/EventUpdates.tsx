import { useApi } from '../../../lib/api/useApi';
import type { EventMeetingLine, EventMeetings } from '../../../lib/contracts';
import { fmtDate, fmtShort, plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { Async, Empty } from '../../components/states';
import { CERTAINTY_LABEL } from './labels';

/** One thing said about an event, and the meeting it is from. */
function Line({ line }: { line: EventMeetingLine }) {
  const said = [line.owner, line.due].filter(Boolean).join(', ');
  return (
    <li>
      <span>{line.text}{said && <span class="muted"> ({said})</span>}{line.certainty !== 'decided' && <span class="muted"> · {CERTAINTY_LABEL[line.certainty]}</span>}</span>{' '}
      <a class="muted small" href={`/meeting-notes?id=${encodeURIComponent(line.meetingId)}`} title={line.title} aria-label={`${line.title}, ${fmtDate(line.at)}`}>{fmtShort(line.at)}</a>
    </li>
  );
}

function Lines({ title, lines, none }: { title: string; lines: EventMeetingLine[]; none: string }) {
  return (
    <div class="meeting-event-col">
      <h3>{title}</h3>
      {lines.length ? <ul>{lines.map((l, i) => <Line key={i} line={l} />)}</ul> : <p class="muted">{none}</p>}
    </div>
  );
}

function EventCard({ e }: { e: EventMeetings }) {
  const hidden = e.openTaskCount - e.openTasks.length;
  return (
    <article class="tidy-card meeting-event" data-event-updates={e.event.id}>
      <header>
        <h2><a href={href.event(e.event.id)}>{e.event.name}</a></h2>
        {e.startsAt && <span class="muted small">{fmtDate(e.startsAt)}</span>}
      </header>
      <div class="meeting-event-cols">
        <Lines title="Latest updates" lines={e.updates} none="No updates yet" />
        <Lines title="Last decision" lines={e.decision ? [e.decision] : []} none="Nothing decided yet" />
        <Lines title={`Open tasks: ${e.openTaskCount}`} lines={e.openTasks} none="No open tasks" />
      </div>
      {hidden > 0 && <p class="muted small">And {plural(hidden, 'more open task')} in the notes.</p>}
    </article>
  );
}

export function EventUpdates() {
  const list = useApi('meetingNoteEvents');
  return (
    <Async state={list}>
      {({ events }) => events.length ? (
        <div class="stack">
          {events.map((e) => <EventCard key={e.event.id} e={e} />)}
          <p class="muted small">From shared notes only. Drafts and private notes never show up here.</p>
        </div>
      ) : (
        <Empty title="No event has updates yet">Put an event on something in your notes and share them.</Empty>
      )}
    </Async>
  );
}
