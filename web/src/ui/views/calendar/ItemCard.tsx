import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { addDays, longDay, pacificParts, timeRange } from '../../../lib/calendar';
import type { CalendarFeedItem, CalendarFeedSource, OrgCalendar, OrgCalendarEvent, OrgInvitee } from '../../../lib/contracts';
import { canRSVP, hueColor, overlayTitle, rangeText, repeatText, zoneName } from '../../../lib/orgcal';
import { internalPath } from '../../../lib/url';
import { effectiveTimezone } from '../../../lib/timezone';
import { Icon, type IconName } from '../../components/Icon';
import { errorMessage, Notice } from '../../components/states';
import { InviteesField, SendInvitesCheck, useInviteeNames, usePendingEmail, withPendingEmail } from './InviteesField';
import { usePeers, usePresence, type Presence } from '../../../lib/live';
import { RichTextView } from '../../richtext/RichTextView';

type Item = { kind: 'org'; event: OrgCalendarEvent; calendar: OrgCalendar } | { kind: 'feed'; items: CalendarFeedItem[]; source: CalendarFeedSource | undefined; hue?: string };

const isDate = (s: string | null | undefined) => !!s && /^\d{4}-\d{2}-\d{2}$/.test(s);

/** One property row: an icon (named for screen readers) and its value. */
function Prop({ icon, label, children }: { icon: IconName; label: string; children: ComponentChildren }) {
  return (
    <div>
      <dt>
        <Icon name={icon} size={15} />
        <span class="visually-hidden">{label}</span>
      </dt>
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

/** The event in Google Calendar: `eid` is base64url of "<event id> <calendar id>". */
export function googleLink(eventId: string | null, calendarId: string | null): string | null {
  if (!eventId || !calendarId) return null;
  try {
    const eid = btoa(`${eventId} ${calendarId}`).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
    return `https://calendar.google.com/calendar/event?eid=${eid}`;
  } catch {
    return null;
  }
}

/** The card's icon actions. Edit and Delete only come for meetings people write here. */
function Actions({ onEdit, onDelete, google, onClose }: { onEdit?: () => void; onDelete?: () => void; google?: string | null; onClose: () => void }) {
  const [copied, setCopied] = useState<string | null>(null);
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(null), 2500);
    return () => clearTimeout(t);
  }, [copied]);
  return (
    <div class="oc-pa" role="toolbar" aria-label="Item actions">
      {onEdit && (
        <button type="button" class="oc-ibtn" aria-label="Edit" title="Edit" onClick={onEdit} data-card-edit>
          <Icon name="pen" size={16} />
        </button>
      )}
      {onDelete && (
        <button type="button" class="oc-ibtn" aria-label="Delete" title="Delete" onClick={onDelete} data-card-delete>
          <Icon name="trash" size={16} />
        </button>
      )}
      <button
        type="button"
        class="oc-ibtn"
        aria-label="Copy link"
        title="Copy link"
        data-copy-link
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(location.href);
            setCopied('Link copied');
          } catch {
            setCopied('Copy the address bar to share it');
          }
        }}
      >
        <Icon name="link" size={16} />
      </button>
      {google && (
        <a class="oc-ibtn" href={google} target="_blank" rel="noopener noreferrer" aria-label="Open in Google Calendar" title="Open in Google Calendar" data-google-link>
          <Icon name="external" size={16} />
        </a>
      )}
      <span class="oc-pa-status" role="status">
        {copied}
      </span>
      <span class="oc-pa-sep" aria-hidden="true" />
      <button type="button" class="oc-ibtn" aria-label="Close" title="Close (Esc)" onClick={onClose} data-card-close>
        <Icon name="close" size={16} />
      </button>
    </div>
  );
}

function Title({ hue, flag, children }: { hue: string; flag?: boolean; children: ComponentChildren }) {
  return (
    <div class="oc-det-title" style={{ '--hue': hue }}>
      {flag ? (
        <span class="oc-flag oc-flag--lg" aria-hidden="true">
          <Icon name="flag" size={15} stroke={2.25} />
        </span>
      ) : (
        <i class="oc-sq" aria-hidden="true" />
      )}
      <h2 id="orgcal-item-title" tabIndex={-1} data-pop-title>
        {children}
      </h2>
    </div>
  );
}

/**
 * The card a calendar item opens: a compact popover (a bottom sheet on phones). Meetings offer
 * Edit and Delete; Weekly Programs and Events are locked (the dashboard writes them) and link to
 * their source; overlays link to their record. Invited people answer Going, Maybe or Not going.
 */
export function ItemCard({
  item,
  meId,
  onEdit,
  onDelete,
  onChanged,
  onAnswered,
  onClose,
}: {
  item: Item;
  meId?: string;
  onEdit: (e: OrgCalendarEvent) => void;
  onDelete: (e: OrgCalendarEvent) => void;
  /** An Event's or program's invitees were saved from the card. */
  onChanged?: (e: OrgCalendarEvent) => void;
  /** The viewer answered: reload so the guest list catches up. */
  onAnswered?: () => void;
  onClose: () => void;
}) {
  const [audience, setAudience] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const meeting = item.kind !== 'feed' && item.event.origin !== 'inbound' ? item.event : null;
  const descLive = usePresence(meeting ? `meeting:${meeting.id}` : null, 'description', { within: meeting?.startsAt?.slice(0, 10) ?? meeting?.tentativeFrom });
  if (item.kind === 'feed') {
    const first = item.items[0]!;
    const when = first.startsAt ? `${longDay(pacificParts(first.startsAt).date)} · ${timeRange(first.startsAt, first.endsAt)}` : longDay(first.date);
    const link = internalPath(first.href);
    return (
      <div class="oc-det" data-item-kind="overlay">
        <Actions onClose={onClose} />
        <Title hue={hueColor(item.hue ?? 'ink')}>{overlayTitle(item.items)}</Title>
        <dl class="oc-props">
          <Prop icon="clock" label="When">
            {when}
          </Prop>
          <Prop icon="calendar" label="From">
            {item.source?.label ?? 'Dashboard'} · shown on this page only
          </Prop>
          {item.items.length === 1 && first.detail && (
            <Prop icon="textLines" label="Details">
              {first.detail}
            </Prop>
          )}
          {item.items.length === 1 && first.location && (
            <Prop icon="pin" label="Location">
              {first.location}
            </Prop>
          )}
        </dl>
        {item.items.length > 1 ? (
          <ul class="orgcal-overlay-list">
            {item.items.map((it) => {
              const l = internalPath(it.href);
              const title = overlayTitle([it]);
              return <li key={it.id}>{l ? <a href={l}>{title}</a> : title}</li>;
            })}
          </ul>
        ) : (
          link && (
            <div class="oc-det-foot">
              <a class="btn btn--small" href={link}>
                Open →
              </a>
            </div>
          )
        )}
      </div>
    );
  }
  const e = item.event;
  const hue = hueColor(item.calendar.hue);
  const google = googleLink(e.googleEventId, item.calendar.googleCalendarId);
  if (e.origin === 'inbound') return <InboundCard event={e} hue={hue} calendar={item.calendar} audience={audience} setAudience={setAudience} onChanged={onChanged} onClose={onClose} meId={meId} />;
  const toggleDone = async () => {
    setBusy(true);
    setError(null);
    try {
      const saved = await api('orgEventUpdate', { params: { id: e.id }, body: { done: !e.done } });
      onChanged?.(saved.event);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  const locked = e.sourceKind !== 'manual' || item.calendar.locked;
  const source = e.sourceHref ? internalPath(e.sourceHref) : null;
  return (
    <div class="oc-det" data-item-kind={locked ? 'locked' : e.kind === 'deadline' ? 'deadline' : 'meeting'}>
      <Actions onEdit={locked ? undefined : () => onEdit(e)} onDelete={locked ? undefined : () => onDelete(e)} google={google} onClose={onClose} />
      <Title hue={hue} flag={e.kind === 'deadline'}>
        {e.done ? `Done · ${e.title}` : e.title}
      </Title>
      {e.startsAt === null && <span class="orgcal-tentative-tag">Tentative · no set date yet</span>}
      <Facts event={e} calendar={item.calendar} meId={meId} descLive={descLive} />
      {locked ? (
        <>
          <p class="oc-det-note">
            <Icon name="lock" size={13} />{' '}
            {e.calendarKey === 'programs'
              ? 'Weekly Programs is locked. Change sessions from the Buildspace Programs tab; who is invited is set here.'
              : 'The Events calendar is locked. Change this from the Events page; who is invited is set here. Drafts and tentative Events invite nobody until they are published with a date.'}
          </p>
          {e.invitees.length > 0 && !e.sendInvites && <p class="oc-det-note" data-emails-off>Invitation emails are off: guests get no email about changes or a cancellation.</p>}
          {audience ? (
            <AudienceForm event={e} onCancel={() => setAudience(false)} onSaved={(saved) => (setAudience(false), onChanged?.(saved))} />
          ) : (
            <div class="oc-det-foot">
              <button type="button" class="btn btn--small" onClick={() => setAudience(true)} data-edit-audience>
                Change who's invited
              </button>
              {source && (
                <a class="btn btn--small" href={source} data-source-link>
                  {e.calendarKey === 'programs' ? 'Open program →' : 'Open event →'}
                </a>
              )}
            </div>
          )}
        </>
      ) : null}
      {!locked && e.kind === 'deadline' && (
        <div class="oc-det-foot">
          <button type="button" class="btn btn--small" onClick={toggleDone} disabled={busy} aria-busy={busy}>
            {busy ? 'Saving…' : e.done ? 'Mark as not done' : 'Mark as done'}
          </button>
          {error && <Notice tone="negative">{error}</Notice>}
        </div>
      )}
      {e.kind !== 'deadline' && <Rsvp event={e} onAnswered={onAnswered} />}
    </div>
  );
}

/** When, calendar, place, the start of the notes, and who's coming. */
function Facts({ event: e, calendar, meId, organizer, descLive }: { event: OrgCalendarEvent; calendar: OrgCalendar; meId?: string; organizer?: string; descLive?: Presence | null }) {
  // The description row also shows while someone types one in (#213's live presence).
  const typing = usePeers(descLive).length > 0 || !!descLive?.lastSaved();
  const repeat = repeatText(e.rrule, e.startsAt);
  const tz = effectiveTimezone();
  const deadline = e.kind === 'deadline' && !!e.startsAt;
  const [day, ...rest] = (deadline ? `Due ${longDay(e.startsAt!.slice(0, 10))}` : whenText(e))
    .split(' · ')
    .map((part) => (part === tz ? zoneName(tz) : part));
  return (
    <>
      <dl class="oc-props">
        <Prop icon={deadline ? 'flag' : 'clock'} label={deadline ? 'Due' : 'When'}>
          {day}
          {(rest.length > 0 || repeat) && (
            <>
              <br />
              <span class="muted">{[...rest, repeat].filter(Boolean).join(' · ')}</span>
            </>
          )}
        </Prop>
        <Prop icon="calendar" label="Calendar">
          <i class="oc-dot" style={{ '--hue': hueColor(calendar.hue) }} aria-hidden="true" />
          {calendar.name}
        </Prop>
        {e.location && (
          <Prop icon="pin" label="Location">
            {e.location}
          </Prop>
        )}
        {organizer && (
          <Prop icon="mail" label="Organizer">
            {organizer}
          </Prop>
        )}
        {(e.description || typing) && (
          <Prop icon="textLines" label="Description">
            <RichTextView class="orgcal-desc oc-desc" value={e.description} presence={descLive} />
          </Prop>
        )}
        {(!deadline || e.invitees.length > 0 || e.attendees.length > 0) && (
          <Prop icon="users" label={deadline ? 'For' : 'Guests'}>
            <Guests event={e} />
          </Prop>
        )}
      </dl>
      <GuestList event={e} meId={meId} />
    </>
  );
}

const ANSWER: Record<OrgCalendarEvent['attendees'][number]['status'], { label: string; tone: string; mark: string }> = {
  accepted: { label: 'Going', tone: 'positive', mark: '✓' },
  tentative: { label: 'Maybe', tone: 'attention', mark: '?' },
  declined: { label: 'Not going', tone: 'negative', mark: '×' },
  needsAction: { label: 'No reply', tone: 'info', mark: '–' },
};
const ANSWER_ORDER = ['accepted', 'tentative', 'declined', 'needsAction'] as const;
const GUESTS_SHOWN = 6;

/** "6 invited" over the answer counts; invitee names when Google hasn't expanded them yet. */
function Guests({ event: e }: { event: OrgCalendarEvent }) {
  if (e.attendees.length === 0) return <>{e.invitees.length === 0 ? (e.origin === 'inbound' ? 'Only the club' : 'Nobody invited') : <Invitees list={e.invitees} />}</>;
  const count = (k: (typeof ANSWER_ORDER)[number]) => e.attendees.filter((a) => a.status === k).length;
  return (
    <>
      {e.attendees.length} invited
      <br />
      <span class="oc-answers muted" data-answers>
        {ANSWER_ORDER.filter((k) => count(k) > 0).map((k, i) => (
          <span key={k} data-rsvp={k}>
            {i > 0 ? ' · ' : ''}
            {count(k)} {ANSWER[k].label.toLowerCase()}
          </span>
        ))}
      </span>
    </>
  );
}

/** Who's coming: the first few guests by answer, then the rest behind a disclosure. */
function GuestList({ event: e, meId }: { event: OrgCalendarEvent; meId?: string }) {
  if (e.attendees.length === 0) return null;
  const sorted = [...e.attendees].sort((a, b) => ANSWER_ORDER.indexOf(a.status) - ANSWER_ORDER.indexOf(b.status));
  const row = (a: (typeof sorted)[number]) => {
    const name = a.name ?? a.email;
    return (
      <li class={`oc-g oc-g--${a.status}`} key={a.email}>
        <span class="oc-av" aria-hidden="true">
          {initials(name)}
          <span class="oc-gs">{ANSWER[a.status].mark}</span>
        </span>
        <span class="oc-g-n">
          {name}
          {meId && a.userId === meId && <small> · You</small>}
        </span>
        <span class="oc-g-st">{ANSWER[a.status].label}</span>
      </li>
    );
  };
  return (
    <>
      <ul class="oc-gl">{sorted.slice(0, GUESTS_SHOWN).map(row)}</ul>
      {sorted.length > GUESTS_SHOWN && (
        <details class="orgcal-answer-list">
          <summary>Everyone invited ({sorted.length})</summary>
          <ul class="oc-gl">{sorted.slice(GUESTS_SHOWN).map(row)}</ul>
        </details>
      )}
    </>
  );
}

const initials = (name: string) =>
  name
    .replace(/@.*/, '')
    .split(/[\s._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]!.toUpperCase())
    .join('');

type RsvpStatus = 'accepted' | 'tentative' | 'declined';
const RSVP: { status: RsvpStatus; label: string }[] = [
  { status: 'accepted', label: 'Going' },
  { status: 'tentative', label: 'Maybe' },
  { status: 'declined', label: 'Not going' },
];

/**
 * Going / Maybe / Not going for an invited viewer (`POST /api/orgcal/events/{id}/rsvp`, when
 * canRSVP allows it). Desktop shows three buttons; the phone sheet draws them as one segmented
 * pill. Invitations from outside the club are answered in Google. An answer shows as pressed
 * once it is saved; until then the label reads Saving… (role=status) and the button is
 * aria-busy with a spinner. The save outlives a reload (keepalive).
 */
function Rsvp({ event: e, onAnswered }: { event: OrgCalendarEvent; onAnswered?: () => void }) {
  const [mine, setMine] = useState(e.myStatus);
  const [pending, setPending] = useState<RsvpStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setMine(e.myStatus), [e.id, e.myStatus]);
  if (e.myStatus === null) return null;
  if (e.origin === 'inbound')
    return (
      <p class="oc-det-note" data-my-status={e.myStatus}>
        You: {ANSWER[e.myStatus].label}. Answer from the invitation in your calendar.
      </p>
    );
  // Draft and tentative Events invite nobody yet, so there is nothing to answer.
  if (!canRSVP(e)) return null;
  const answer = async (status: RsvpStatus) => {
    if (pending || status === mine) return;
    setPending(status);
    setError(null);
    try {
      await api('orgRSVP', { params: { id: e.id }, body: { status }, keepalive: true });
      setMine(status);
      onAnswered?.();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setPending(null);
    }
  };
  return (
    <div class="oc-rsvp-wrap" data-rsvp-buttons>
      <div class="oc-rsvp" role="group" aria-label="Your answer" data-my-status={mine}>
        <span class="oc-rsvp-q" role="status">
          {pending ? 'Saving…' : 'Going?'}
        </span>
        <span class="oc-rsvp-seg">
          {RSVP.map((r) => (
            <button type="button" key={r.status} class={`oc-rb-${r.status}`} aria-pressed={mine === r.status} aria-busy={pending === r.status || undefined} disabled={pending !== null} onClick={() => answer(r.status)} data-answer={r.status}>
              {pending === r.status && <span class="spinner" aria-hidden="true" />}
              {r.status === 'accepted' && mine === 'accepted' && <Icon name="check" size={14} />}
              {r.label}
            </button>
          ))}
        </span>
      </div>
      {error && (
        <p class="oc-rsvp-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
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
  hue,
  calendar,
  audience,
  setAudience,
  onChanged,
  onClose,
  meId,
}: {
  event: OrgCalendarEvent;
  hue: string;
  calendar: OrgCalendar;
  audience: boolean;
  setAudience: (v: boolean) => void;
  onChanged?: (e: OrgCalendarEvent) => void;
  onClose: () => void;
  meId?: string;
}) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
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
    <div class="oc-det" data-item-kind="inbound">
      <Actions onClose={onClose} />
      <Title hue={hue}>{e.title}</Title>
      <Facts event={e} calendar={calendar} meId={meId} organizer={e.organizerEmail ?? 'Someone outside the club'} />
      <p class="oc-det-note">
        An invitation to the club’s Google account. Its time, place and guests belong to the organizer: change them in Google, or ask them.
        {!e.guestsCanInvite && ' The organizer doesn’t let guests add people.'}
      </p>
      <Rsvp event={e} />
      {message && <Notice tone="negative">{message}</Notice>}
      {audience ? (
        <AudienceForm event={e} addOnly onCancel={() => setAudience(false)} onSaved={(saved) => (setAudience(false), onChanged?.(saved))} />
      ) : (
        <div class="oc-det-foot">
          <button type="button" class="btn btn--small" onClick={() => setAudience(true)} disabled={!e.guestsCanInvite} data-edit-audience>
            Add officers
          </button>
          <button type="button" class="btn btn--small" onClick={refile} disabled={busy} data-refile>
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
