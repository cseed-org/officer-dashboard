import type { MeetingItem, MeetingItemKind, MeetingNote } from '../../../lib/contracts';
import { fmtDateTime } from '../../../lib/format';
import type { usePresence } from '../../../lib/live';
import { href } from '../../../lib/routes';
import { Badge } from '../../components/kit';
import { PersonFacts } from '../../components/PersonDrawer';
import { Notice } from '../../components/states';
import { RichTextView } from '../../richtext/RichTextView';
import { CERTAINTY_LABEL, deletesSoon, KIND_LABEL, meetingWhen, recordingText, STATUS } from './labels';

const GROUPS: [MeetingItemKind, string][] = [['decision', 'Decisions'], ['update', 'Updates'], ['task', 'Tasks']];

function Item({ item }: { item: MeetingItem }) {
  const said = [item.owner, item.due].filter(Boolean).join(', ');
  return (
    <li class={item.done ? 'is-done' : undefined}>
      <span class="meeting-item-text">{item.text}{said && <span class="muted"> ({said})</span>}</span>
      <span class="meeting-item-about small muted">
        {item.done && <span>Done</span>}
        {item.certainty !== 'decided' && <span>{CERTAINTY_LABEL[item.certainty]}</span>}
        {item.events.map((e) => <a key={e.id} href={href.event(e.id)}>{e.name}</a>)}
        {item.projects.map((p) => <a key={p.id} href={`/buildspace/projects/${encodeURIComponent(p.id)}`}>{p.name}</a>)}
      </span>
    </li>
  );
}

export function MeetingStatus({ m }: { m: MeetingNote }) {
  const soon = deletesSoon(m);
  const dobby = recordingText(m);
  return (
    <>
      <p class="meeting-status"><Badge tone="neutral" hue={STATUS[m.status].hue}>{STATUS[m.status].label}</Badge> <span class="muted">{STATUS[m.status].who}</span></p>
      {soon && <Notice tone="attention">{soon}.</Notice>}
      {dobby && <Notice tone={m.recording === 'failed' ? 'attention' : 'info'}>{dobby}</Notice>}
      {m.status === 'draft' && m.restricted && <Notice tone="attention">Some officers may not be able to read the Discord channel this comes from. Mark it private unless everyone may know.</Notice>}
    </>
  );
}

export function MeetingRead({ m, presence }: { m: MeetingNote; presence: ReturnType<typeof usePresence> }) {
  return (
    <div class="stack meeting-read">
      <MeetingStatus m={m} />
      <PersonFacts facts={[
        ['When', meetingWhen(m)],
        ['Kind', KIND_LABEL[m.kind]],
        ['Written by', m.recorder.name],
        ['Who was there', m.attendees.map((a) => a.name).join(', ')],
        ...(m.event ? [['Event', <a href={href.event(m.event.id)}>{m.event.name}</a>] as [string, preact.ComponentChildren]] : []),
      ]} />
      <section>
        <h3>Summary</h3>
        <RichTextView value={m.summary} presence={presence} empty={<p class="muted">No summary</p>} />
      </section>
      {GROUPS.map(([kind, title]) => {
        const items = m.items.filter((i) => i.kind === kind);
        return items.length > 0 && (
          <section key={kind} data-meeting-items={kind}>
            <h3>{title}</h3>
            <ul class="meeting-items">{items.map((i) => <Item key={i.id} item={i} />)}</ul>
          </section>
        );
      })}
      {!m.items.length && <p class="muted">No decisions, updates or tasks yet.</p>}
      {m.gaps.length > 0 && (
        <section>
          <h3>Gaps</h3>
          <ul class="meeting-gaps">{m.gaps.map((g, i) => <li key={i}>{g}</li>)}</ul>
        </section>
      )}
      <p class="muted small">Last changed {fmtDateTime(m.updatedAt)}{m.updatedBy && ` by ${m.updatedBy.name}`}</p>
    </div>
  );
}
