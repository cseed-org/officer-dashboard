import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { addDays, longDay, pacificParts, timeRange } from '../../../lib/calendar';
import type { CalendarFeedItem, CalendarFeedSource, OrgCalendar, OrgCalendarEvent, OrgInvitee } from '../../../lib/contracts';
import { rangeText, reminderText, repeatText } from '../../../lib/orgcal';
import { internalPath } from '../../../lib/url';
import { effectiveTimezone } from '../../../lib/timezone';
import { errorMessage, Notice } from '../../components/states';
import { InviteesField, SendInvitesCheck, useInviteeNames, usePendingEmail, withPendingEmail } from './InviteesField';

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
        {!locked && e.reminders.length > 0 && <Fact label="Reminders">{e.reminders.map((r) => `${reminderText(r.minutes)} (${r.method === 'email' ? 'email' : 'notification'})`).join(', ')}</Fact>}
        <Fact label="Email invitations">{e.sendInvites ? 'On: Google emails guests' : 'Off: guests are added silently'}</Fact>
      </dl>
      {e.description && <p class="orgcal-desc">{e.description}</p>}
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

function Invitees({ list }: { list: OrgInvitee[] }) {
  const { nameOf } = useInviteeNames();
  return <span>{list.map(nameOf).join(', ')}</span>;
}

/** Who an Event or Weekly Program invites: the only part of a locked item edited here. */
function AudienceForm({ event, onCancel, onSaved }: { event: OrgCalendarEvent; onCancel: () => void; onSaved: (e: OrgCalendarEvent) => void }) {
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
      const saved = await api('orgEventUpdate', { params: { id: event.id }, body: { invitees: list, sendInvites: send } });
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
        <InviteesField id="aud" invitees={invitees} onChange={setInvitees} {...pending} />
        <SendInvitesCheck checked={send} onChange={setSend} />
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
