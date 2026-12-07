import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { addDays, longDay, pacificParts, timeRange } from '../../../lib/calendar';
import type { CalendarFeedItem, CalendarFeedSource, OrgCalendar, OrgCalendarEvent, OrgInvitee } from '../../../lib/contracts';
import { canRSVP, occurrenceKey, rangeText, reminderText, repeatText } from '../../../lib/orgcal';
import { internalPath } from '../../../lib/url';
import { effectiveTimezone } from '../../../lib/timezone';
import { errorMessage, Notice } from '../../components/states';
import { InviteesField, SendInvitesCheck, useInviteeNames, usePendingEmail, withPendingEmail } from './InviteesField';
import { usePresence } from '../../../lib/live';
import { RichTextView } from '../../richtext/RichTextView';

type Item = { kind: 'org'; event: OrgCalendarEvent; calendar: OrgCalendar } | { kind: 'feed'; items: CalendarFeedItem[]; source: CalendarFeedSource | undefined };

const isDate = (s: string | null | undefined) => !!s && /^\d{4}-\d{2}-\d{2}$/.test(s);

function Fact({ label, children }: { label: string; children: ComponentChildren }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

/** "Thursday-style" when line for any org item: timed, all-day, or tentative range. */
export function whenText(e: Pick<OrgCalendarEvent, 'startsAt' | 'endsAt' | 'allDay' | 'tentativeFrom' | 'tentativeTo'>): string {
  if (e.startsAt === null) return `Tentative · sometime ${rangeText(e.tentativeFrom ?? '', e.tentativeTo ?? e.tentativeFrom ?? '')}`;
  if (e.allDay || isDate(e.startsAt)) {
    const last = e.endsAt && isDate(e.endsAt) ? addDays(e.endsAt, -1) : e.startsAt;
    return last > e.startsAt ? `All day · ${rangeText(e.startsAt, last)}` : `All day · ${longDay(e.startsAt)}`;
  }
  return `${longDay(pacificParts(e.startsAt).date)} · ${timeRange(e.startsAt, e.endsAt)} · ${effectiveTimezone()}`;
}

/**
 * The card a calendar item opens. Meetings offer Edit and Delete; Weekly Programs and Events are
 * locked (the dashboard writes them) and link to their source; overlays link to their record.
 */
export function ItemCard({
  item,
  onEdit,
  onDelete,
  onChanged,
}: {
  item: Item;
  onEdit: (e: OrgCalendarEvent) => void;
  onDelete: (e: OrgCalendarEvent) => void;
  /** An Event's or program's invitees were saved from the card. */
  onChanged?: (e: OrgCalendarEvent) => void;
}) {
  const [audience, setAudience] = useState(false);
  const descLive = usePresence(item.kind !== 'feed' && item.event.origin !== 'inbound' ? `meeting:${item.event.id}` : null, 'description');
  if (item.kind === 'feed') {
    const first = item.items[0]!;
    const when = first.startsAt ? `${longDay(pacificParts(first.startsAt).date)} · ${timeRange(first.startsAt, first.endsAt)}` : longDay(first.date);
    if (item.items.length > 1) {
      return (
        <div class="stack orgcal-card" data-item-kind="overlay">
          <p class="muted small">
            {when} · {item.source?.label ?? 'Dashboard'}. A dashboard overlay, shown on this page only.
          </p>
          <ul class="orgcal-overlay-list">
            {item.items.map((it) => {
              const link = internalPath(it.href);
              return <li key={it.id}>{link ? <a href={link}>{it.title}</a> : it.title}</li>;
            })}
          </ul>
        </div>
      );
    }
    const link = internalPath(first.href);
    return (
      <div class="stack orgcal-card" data-item-kind="overlay">
        <dl class="facts">
          <Fact label="When">{when}</Fact>
          {first.detail && <Fact label="Details">{first.detail}</Fact>}
          {first.location && <Fact label="Location">{first.location}</Fact>}
        </dl>
        <p class="muted small">A dashboard overlay from {item.source?.label ?? 'the dashboard'}, shown on this page only.</p>
        {link && (
          <div class="action-row">
            <a class="btn" href={link}>
              Open →
            </a>
          </div>
        )}
      </div>
    );
  }
  const e = item.event;
  if (e.origin === 'inbound') return <InboundCard event={e} audience={audience} setAudience={setAudience} onChanged={onChanged} />;
  const locked = e.sourceKind !== 'manual' || item.calendar.locked;
  const source = e.sourceHref ? internalPath(e.sourceHref) : null;
  const repeat = repeatText(e.rrule, e.startsAt);
  return (
    <div class="stack orgcal-card" data-item-kind={locked ? 'locked' : 'meeting'}>
      {e.startsAt === null && <span class="orgcal-tentative-tag">Tentative · no set date yet</span>}
      <dl class="facts">
        <Fact label="When">{whenText(e)}</Fact>
        {repeat && <Fact label="Repeats">{repeat}</Fact>}
        {e.location && <Fact label="Location">{e.location}</Fact>}
        <Fact label="Invites">{e.invitees.length === 0 ? 'Nobody invited' : <Invitees list={e.invitees} />}</Fact>
        <Answers event={e} />
        {!locked && e.reminders.length > 0 && <Fact label="Reminders">{e.reminders.map((r) => `${reminderText(r.minutes)} (${r.method === 'email' ? 'email' : 'notification'})`).join(', ')}</Fact>}
        <Fact label="Email invitations">{e.sendInvites ? 'On: Google emails guests' : 'Off: guests are added silently'}</Fact>
      </dl>
      <RichTextView class="orgcal-desc" value={e.description} presence={descLive} />
      {canRSVP(e) && <RSVPButtons key={occurrenceKey(e)} event={e} onChanged={onChanged} />}
      {locked ? (
        <>
          <Notice tone="info">
            {e.calendarKey === 'programs'
              ? 'Weekly Programs is locked. Change sessions from the Buildspace Programs tab; who is invited is set here.'
              : 'The Events calendar is locked. Change this from the Events page; who is invited is set here. Drafts and tentative Events invite nobody until they are published with a date.'}
          </Notice>
          {audience ? (
            <AudienceForm event={e} onCancel={() => setAudience(false)} onSaved={(saved) => (setAudience(false), onChanged?.(saved))} />
          ) : (
            <div class="action-row">
              <button type="button" class="btn" onClick={() => setAudience(true)} data-edit-audience>
                Change who's invited
              </button>
              {source && (
                <a class="btn" href={source} data-source-link>
                  {e.calendarKey === 'programs' ? 'Open program →' : 'Open event →'}
                </a>
              )}
            </div>
          )}
        </>
      ) : (
        <div class="action-row">
          <button type="button" class="btn btn--primary" onClick={() => onEdit(e)}>
            Edit
          </button>
          <button type="button" class="btn btn--danger" onClick={() => onDelete(e)}>
            Delete
          </button>
        </div>
      )}
    </div>
  );
}

const ANSWER: Record<OrgCalendarEvent['attendees'][number]['status'], { label: string; tone: string }> = {
  accepted: { label: 'Going', tone: 'positive' },
  tentative: { label: 'Maybe', tone: 'attention' },
  declined: { label: 'Not going', tone: 'negative' },
  needsAction: { label: 'No reply', tone: 'info' },
};
const ANSWER_ORDER = ['accepted', 'tentative', 'declined', 'needsAction'] as const;

/** Guests' answers from Google, and the viewer's own (they answer in Google Calendar). */
function Answers({ event: e }: { event: OrgCalendarEvent }) {
  if (e.attendees.length === 0) return null;
  const count = (k: (typeof ANSWER_ORDER)[number]) => e.attendees.filter((a) => a.status === k).length;
  return (
    <>
      {e.myStatus && (
        <Fact label="You">
          <span class={`badge badge--${ANSWER[e.myStatus].tone}`} data-my-status={e.myStatus}>
            {ANSWER[e.myStatus].label}
          </span>{' '}
          {e.origin === 'inbound' && <span class="muted small">Answer from the invitation in your calendar.</span>}
        </Fact>
      )}
      <Fact label="Answers">
        <span class="orgcal-answers" data-answers>
          {ANSWER_ORDER.filter((k) => count(k) > 0).map((k) => (
            <span class={`badge badge--${ANSWER[k].tone}`} key={k} data-rsvp={k}>
              {ANSWER[k].label} {count(k)}
            </span>
          ))}
        </span>
        <details class="orgcal-answer-list">
          <summary>Everyone invited ({e.attendees.length})</summary>
          <ul>
            {e.attendees.map((a) => (
              <li key={a.email}>
                {a.name ?? a.email} <span class={`badge badge--${ANSWER[a.status].tone}`}>{ANSWER[a.status].label}</span>
              </li>
            ))}
          </ul>
        </details>
      </Fact>
    </>
  );
}

function RSVPButtons({event:e,onChanged}:{event:OrgCalendarEvent;onChanged?: (e:OrgCalendarEvent)=>void}) {
  const [busy,setBusy]=useState(false);
  const [status,setStatus]=useState(e.myStatus);
  useEffect(()=>setStatus(e.myStatus),[e.myStatus]); // a pull can change the answer while the card is open
  const [error,setError]=useState<string|null>(null);
  const answer=async(status:'accepted'|'declined'|'tentative')=>{
    setBusy(true);setError(null);
    try{await api('orgRSVP',{params:{id:e.id},body:{status}});setStatus(status);onChanged?.({...e,myStatus:status});}
    catch(err){setError(errorMessage(err));}finally{setBusy(false);}
  };
  return <div class="stack stack--tight" data-rsvp-buttons>
    <p class="field-label">Your answer</p><div class="action-row">{([['accepted','Going'],['declined','Not going'],['tentative','Maybe']] as const).map(([value,label])=><button type="button" class="btn" aria-pressed={status===value} disabled={busy} onClick={()=>void answer(value)}>{label}</button>)}</div>
    {error&&<Notice tone="negative">{error}</Notice>}
  </div>;
}

function Invitees({ list }: { list: OrgInvitee[] }) {
  const { nameOf } = useInviteeNames();
  return <span>{list.map(nameOf).join(', ')}</span>;
}

/**
 * An invitation someone else sent the org account. Its details are the organizer's; here it
 * can be filed under Internal or External, and officers added when the organizer allows it.
 */
function InboundCard({
  event: e,
  audience,
  setAudience,
  onChanged,
}: {
  event: OrgCalendarEvent;
  audience: boolean;
  setAudience: (v: boolean) => void;
  onChanged?: (e: OrgCalendarEvent) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const repeat = repeatText(e.rrule, e.startsAt);
  const other = e.calendarKey === 'internal' ? 'external' : 'internal';
  const refile = async () => {
    setBusy(true);
    setMessage(null);
    try {
      const saved = await api('orgEventUpdate', { params: { id: e.id }, body: { calendarKey: other } });
      onChanged?.(saved.event);
    } catch (err) {
      setMessage(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="stack orgcal-card" data-item-kind="inbound">
      <dl class="facts">
        <Fact label="When">{whenText(e)}</Fact>
        {repeat && <Fact label="Repeats">{repeat}</Fact>}
        {e.location && <Fact label="Location">{e.location}</Fact>}
        <Fact label="Organizer">{e.organizerEmail ?? 'Someone outside the club'}</Fact>
        <Fact label="Guests">{e.invitees.length === 0 ? 'Only the club' : <Invitees list={e.invitees} />}</Fact>
        <Answers event={e} />
      </dl>
      {e.description && <p class="orgcal-desc">{e.description}</p>}
      <Notice tone="info">
        An invitation to the club’s Google account. Its time, place and guests belong to the organizer: change them in Google, or ask them.
        {!e.guestsCanInvite && ' The organizer doesn’t let guests add people.'}
      </Notice>
      {message && <Notice tone="negative">{message}</Notice>}
      {audience ? (
        <AudienceForm event={e} addOnly onCancel={() => setAudience(false)} onSaved={(saved) => (setAudience(false), onChanged?.(saved))} />
      ) : (
        <div class="action-row">
          <button type="button" class="btn" onClick={() => setAudience(true)} disabled={!e.guestsCanInvite} data-edit-audience>
            Add officers
          </button>
          <button type="button" class="btn" onClick={refile} disabled={busy} data-refile>
            {other === 'internal' ? 'File under Internal' : 'File under External'}
          </button>
        </div>
      )}
    </div>
  );
}

/**
 * Who an Event or Weekly Program invites: the only part of a locked item edited here. With
 * addOnly (an invitation from outside), the organizer's guests stay and only additions go.
 */
function AudienceForm({ event, addOnly, onCancel, onSaved }: { event: OrgCalendarEvent; addOnly?: boolean; onCancel: () => void; onSaved: (e: OrgCalendarEvent) => void }) {
  const [invitees, setInvitees] = useState<OrgInvitee[]>(() => event.invitees.map((i) => ({ ...i })));
  const [send, setSend] = useState(event.sendInvites);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const pending = usePendingEmail();
  async function save(ev: Event) {
    ev.preventDefault();
    const list = withPendingEmail(invitees, pending.pendingEmail);
    if (list === 'invalid') {
      pending.onEmailError('Enter an email address like name@example.org, or clear the field.');
      return;
    }
    setBusy(true);
    setMessage(null);
    try {
      const saved = await api('orgEventUpdate', { params: { id: event.id }, body: addOnly ? { invitees: list } : { invitees: list, sendInvites: send } });
      onSaved(saved.event);
    } catch (err) {
      setMessage(errorMessage(err));
      setBusy(false);
    }
  }
  return (
    <form class="stack" onSubmit={save} noValidate data-audience-form>
      <fieldset class="fieldset">
        <legend class="field-label">Who's invited</legend>
        <InviteesField id="aud" invitees={invitees} onChange={setInvitees} fixed={addOnly ? event.invitees : undefined} {...pending} />
        {addOnly ? <p class="field-hint">Google emails the people you add.</p> : <SendInvitesCheck checked={send} onChange={setSend} />}
      </fieldset>
      {message && <Notice tone="negative">{message}</Notice>}
      <div class="action-row">
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'Saving…' : 'Save invitees'}
        </button>
        <button type="button" class="btn" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}
