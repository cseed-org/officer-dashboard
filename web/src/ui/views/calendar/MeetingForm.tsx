import type { ComponentChildren } from 'preact';
import { useMemo, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { diffDays, isDate, longDay, pad, shortDay, weekdayShort } from '../../../lib/calendar';
import type { OrgCalendar, OrgCalendarEvent, OrgEventWriteRequest } from '../../../lib/contracts';
import { InviteesField, NamesFailed, useInviteeNames, withPendingEmail } from './InviteesField';
import { check, draftOf, endDay, meetingBody, type Draft, type ItemKind, type Key, type Reminder } from './meeting';
import { MANUAL_KEYS, REMINDER_MINUTES, REPEAT_LABEL, reminderText, zoneName, type Repeat } from '../../../lib/orgcal';
import { effectiveTimezone } from '../../../lib/timezone';
import { describe } from '../../components/kit';
import { hueStyle } from '../../components/calendar/layout';
import { Icon, type IconName } from '../../components/Icon';
import { errorMessage, Notice } from '../../components/states';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';

export function MeetingForm({
  event,
  newParam,
  kind = 'meeting',
  calendars,
  defaultKey,
  emails,
  onBusy,
  onSaved,
  onCancel,
  onDelete,
}: {
  event: OrgCalendarEvent | null;
  /** `?new=` value: a date or date+time from the grid, or `1`. */
  newParam: string;
  /** What a new item is (`?kind=`); an edit takes the item's own. */
  kind?: ItemKind;
  calendars: OrgCalendar[];
  defaultKey: Key;
  /** Why invitations may not reach people now, or null while Google Calendar works. */
  emails: string | null;
  /** The form is saving: what is around it must not close it. */
  onBusy: (busy: boolean) => void;
  onSaved: (e: OrgCalendarEvent, created: boolean) => void;
  onCancel: () => void;
  onDelete: (e: OrgCalendarEvent) => void;
}) {
  const base = useMemo(() => draftOf(event, newParam, defaultKey, kind), [event?.id, newParam, kind]);
  const deadline = base.kind === 'deadline';
  const [d, setD] = useState<Draft>(base);
  const descLive = usePresence(event ? `meeting:${event.id}` : null, 'description', { within: event?.startsAt?.slice(0, 10) ?? event?.tentativeFrom });
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [message, setMessage] = useState<string | null>(null);
  const [busy, setSaving] = useState(false);
  const setBusy = (b: boolean) => {
    setSaving(b);
    onBusy(b);
  };
  const [email, setEmail] = useState('');
  const [emailError, setEmailError] = useState<string | null>(null);
  // The common fields show; a range with no set date and reminders wait under More options.
  const [more, setMore] = useState(() => base.mode === 'tentative' || (!!event && base.reminders.length > 0));
  const [guests, setGuests] = useState(false);
  const { lookups, nameOf } = useInviteeNames();

  const set =
    <K extends keyof Draft>(k: K) =>
    (ev: Event) => {
      const el = ev.currentTarget as HTMLInputElement;
      const v = (el.type === 'checkbox' ? el.checked : el.value) as Draft[K];
      setD((x) => ({ ...x, [k]: v }));
    };
  const recurring = event?.seriesStartsAt != null;
  const seriesDate = recurring && base.mode === 'fixed' ? base.date : null;
  // A repeating meeting's first date only changes through the explicit Move series start action.
  const [moveStart, setMoveStart] = useState(false);
  const dateLocked = !!seriesDate && !moveStart;
  const dateHint = dateLocked ? (
    <>
      The series' first date.{' '}
      <button type="button" class="linkish" onClick={() => setMoveStart(true)}>
        Move series start
      </button>
    </>
  ) : undefined;
  const tz = zoneName(effectiveTimezone());
  const calName = (k: Key) => calendars.find((c) => c.key === k)?.name ?? (k === 'internal' ? 'Internal Meetings' : 'External Meetings');
  const calHue = calendars.find((c) => c.key === d.calendarKey)?.hue;
  const err = (id: string, msg: string | undefined) =>
    msg && (
      <p class="field-error" id={`${id}-error`}>
        {msg}
      </p>
    );

  async function save(ev: Event) {
    ev.preventDefault();
    // An address typed but not yet added with Add/Enter is added now, or stops the save.
    let draft = d;
    const invitees = withPendingEmail(d.invitees, email);
    if (invitees === 'invalid') {
      setEmailError('Enter an email address like name@example.org, or clear the field.');
      setMessage('Fix the highlighted fields, then save again.');
      return;
    }
    if (invitees !== d.invitees) {
      setEmailError(null);
      setEmail('');
      draft = { ...d, invitees };
      setD(draft);
    }
    const found = check(draft);
    setErrors(found);
    if (Object.keys(found).length) {
      setMessage('Fix the highlighted fields, then save again.');
      return;
    }
    const body = meetingBody(draft, event, event ? base : null, moveStart);
    const focused = document.activeElement as HTMLElement | null;
    setBusy(true);
    setMessage(null);
    try {
      if (event && Object.keys(body).length === 0) {
        onSaved(event, false);
        return;
      }
      const saved = event ? await api('orgEventUpdate', { params: { id: event.id }, body }) : await api('orgEventCreate', { body: body as OrgEventWriteRequest });
      descLive?.saved(saved.event.description ?? '');
      onSaved(saved.event, !event);
    } catch (err) {
      setMessage(errorMessage(err));
      // The fields were inert while saving, which took the focus from the one in use.
      requestAnimationFrame(() => focused?.isConnected && focused.focus());
    } finally {
      setBusy(false);
    }
  }

  return (
    <form class="stack orgcal-form oc-ed" onSubmit={save} noValidate aria-busy={busy} data-meeting-form={event?.id ?? 'new'} data-kind={base.kind}>
      <div class="stack oc-ed-fields" inert={busy}>
      {recurring && seriesDate && (
        <Notice tone="info">
          This meeting repeats. Changes apply to every occurrence (series starts {longDay(seriesDate)}).
          {moveStart && ' Moving the series start: the first meeting moves to the new date, and occurrences before it are removed.'}
        </Notice>
      )}
      <div class="oc-ed-title">
        <label class="visually-hidden" for="mt-title">
          Title
        </label>
        <input class="oc-ed-title-input" type="text" maxLength={200} placeholder={deadline ? 'What is due?' : 'Add a title'} value={d.title} onInput={set('title')} {...describe('mt-title', errors.title)} />
        {err('mt-title', errors.title)}
      </div>

      <Row icon={deadline ? 'flag' : 'clock'}>
        {deadline ? (
          <>
            <div class="oc-chips">
              <DateChip id="mt-date" label="Due" prefix="Due" value={d.date} onInput={set('date')} error={errors.date} />
            </div>
            <p class="oc-ed-hint">Shows on that day for everyone who can see the calendar.</p>
            {err('mt-date', errors.date)}
          </>
        ) : d.mode === 'tentative' ? (
          <>
            <div class="oc-chips">
              <DateChip id="mt-tfrom" label="Earliest day" value={d.tentFrom} onInput={set('tentFrom')} error={errors.tentFrom} />
              <span class="oc-chip-sep">–</span>
              <DateChip id="mt-tto" label="Latest day" value={d.tentTo} onInput={set('tentTo')} error={errors.tentTo} />
            </div>
            <p class="oc-ed-hint">No set date yet: a tentative all-day range until you pick the real date and time.</p>
            {err('mt-tfrom', errors.tentFrom)}
            {err('mt-tto', errors.tentTo)}
          </>
        ) : (
          <>
            <div class="oc-chips">
              <DateChip id="mt-date" label={d.allDay ? 'First day' : 'Date'} value={d.date} onInput={set('date')} disabled={dateLocked} error={errors.date} hint={!!dateHint} />
              {d.allDay ? (
                <>
                  <span class="oc-chip-sep">–</span>
                  <DateChip id="mt-enddate" label="Last day" value={d.endDate} onInput={set('endDate')} error={errors.endDate} />
                </>
              ) : (
                <>
                  <TimeChip id="mt-start" label={`Starts · ${tz}`} value={d.start} onInput={set('start')} error={errors.start} />
                  <span class="oc-chip-sep">–</span>
                  {d.endDays !== null && isDate(d.date) && (
                    <DateChip
                      id="mt-endday"
                      label="End date"
                      value={endDay(d)}
                      onInput={(ev) => {
                        const day = (ev.currentTarget as HTMLInputElement).value;
                        if (isDate(day)) setD((x) => ({ ...x, endDays: diffDays(x.date, day) }));
                      }}
                    />
                  )}
                  <TimeChip id="mt-end" label="Ends" value={d.end} onInput={set('end')} error={errors.end} />
                </>
              )}
            </div>
            {!d.allDay && d.endDays === null && d.end && d.end < d.start && isDate(d.date) && (
              <p class="oc-ed-hint" data-ends-next-day>
                Ends the next day, {weekdayShort(endDay(d))}, {shortDay(endDay(d))}
              </p>
            )}
            {dateHint && (
              <p class="oc-ed-hint" id="mt-date-hint">
                {dateHint}
              </p>
            )}
            {err('mt-date', errors.date)}
            {err('mt-enddate', errors.endDate)}
            {err('mt-start', errors.start)}
            {err('mt-end', errors.end)}
            <div class="oc-chips oc-chips--quiet">
              <span class="oc-chip oc-chip--select oc-chip--bare">
                <Icon name="repeat" size={14} />
                <select value={d.repeat} onChange={set('repeat')} id="mt-repeat" aria-label="Repeat">
                  {(['none', 'daily', 'weekly', 'biweekly', 'monthly'] as Repeat[]).concat(d.repeat === 'custom' ? ['custom'] : []).map((r) => (
                    <option value={r} key={r}>
                      {REPEAT_LABEL[r]}
                    </option>
                  ))}
                </select>
                <Icon name="chevronDown" size={12} />
              </span>
              {d.repeat !== 'none' && d.repeat !== 'custom' && <DateChip id="mt-until" label="Until" prefix="Until" value={d.until} onInput={set('until')} error={errors.until} empty="Until…" />}
              <label class="oc-ed-check">
                <input type="checkbox" checked={d.allDay} onChange={set('allDay')} />
                <span>All day</span>
              </label>
            </div>
            {err('mt-until', errors.until)}
          </>
        )}
      </Row>

      <Row icon="calendar">
        <span class="oc-chip oc-chip--select" style={hueStyle(calHue)}>
          <i class="oc-dot" aria-hidden="true" />
          <select
            value={d.calendarKey}
            aria-label="Calendar"
            onChange={(e) => {
              const k = (e.currentTarget as HTMLSelectElement).value as Key;
              setD((x) => ({ ...x, calendarKey: k }));
            }}
            {...describe('mt-cal', undefined, !!event && d.calendarKey !== event.calendarKey)}
          >
            {MANUAL_KEYS.map((k) => (
              <option value={k} key={k}>
                {calName(k as Key)}
              </option>
            ))}
          </select>
          <Icon name="chevronDown" size={12} />
        </span>
        {event && d.calendarKey !== event.calendarKey && (
          <p class="oc-ed-hint" id="mt-cal-hint">
            {deadline ? 'Moves the deadline to the other calendar.' : 'Moves the meeting to the other calendar in Google too. Guests keep their invitation.'}
          </p>
        )}
      </Row>

      <Row icon="users">
        {guests ? (
          <div class="oc-ed-guests">
            <InviteesField
              id="mt"
              invitees={d.invitees}
              onChange={(invitees) => setD((x) => ({ ...x, invitees }))}
              pendingEmail={email}
              onPendingEmail={setEmail}
              emailError={emailError}
              onEmailError={setEmailError}
            />
          </div>
        ) : (
          <>
            {lookups.status === 'error' && d.invitees.some((i) => i.kind === 'subteam' || i.kind === 'user') && <NamesFailed onRetry={lookups.reload} />}
            {d.invitees.length > 0 && (
              <ul class="orgcal-invitees" aria-label={deadline ? 'For' : 'Invited'}>
                {d.invitees.map((i) => (
                  <li class="orgcal-invitee" key={`${i.kind}:${i.ref}`} data-invitee-kind={i.kind}>
                    <span class="orgcal-invitee-name">{nameOf(i)}</span>
                    <button type="button" class="icon-btn icon-btn--small" aria-label={`Remove ${nameOf(i)}`} onClick={() => setD((x) => ({ ...x, invitees: x.invitees.filter((y) => !(y.kind === i.kind && y.ref === i.ref)) }))}>
                      <Icon name="close" size={12} />
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <button type="button" class="oc-ed-add" onClick={() => setGuests(true)}>
              {deadline ? 'Add someone this is for' : 'Add guests or a subteam'}
            </button>
          </>
        )}
      </Row>

      {!deadline && (
        <Row icon="pin">
          <input class="oc-ed-line" type="text" maxLength={500} value={d.location} onInput={set('location')} id="mt-location" aria-label="Location" placeholder="Add a place or a call link" />
        </Row>
      )}
      <Row icon="textLines">
        <label class="visually-hidden" for="mt-description">
          Description
        </label>
        {/* Imported notes over the limit stay as they are: only changed ones have to keep it. */}
        <RichText maxLength={d.description === base.description && base.description.length > 10000 ? undefined : 10000} value={d.description} onChange={(description) => setD((x) => ({ ...x, description }))} id="mt-description" presence={descLive} placeholder="Add notes" />
      </Row>

      {(!deadline || d.invitees.length > 0 || email.trim()) && (
        <Row icon="mail">
          <label class="oc-ed-switch">
            <span>
              {deadline ? 'Email invitations and changes' : 'Email invitations'}
              {!deadline && <span class="visually-hidden">: Google emails guests the invitation and real changes. Off: they are still added as guests, silently.</span>}
            </span>
            <input class="oc-switch" type="checkbox" role="switch" checked={d.sendInvites} onChange={(e) => setD((x) => ({ ...x, sendInvites: (e.currentTarget as HTMLInputElement).checked }))} data-send-invites />
          </label>
          {emails && <p class="oc-ed-hint" data-emails-held>{emails}</p>}
        </Row>
      )}

      {more && (
        <div class="oc-ed-more" id="mt-more">
          {!deadline && (
            <fieldset class="fieldset">
              <legend class="field-label">When</legend>
              <div class="segmented" role="group" aria-label="Fixed date or tentative range">
                <button type="button" class="segment" aria-pressed={d.mode === 'fixed'} onClick={() => setD((x) => ({ ...x, mode: 'fixed' }))}>
                  Date and time
                </button>
                <button
                  type="button"
                  class="segment"
                  aria-pressed={d.mode === 'tentative'}
                  onClick={() => setD((x) => ({ ...x, mode: 'tentative', tentFrom: isDate(x.tentFrom) ? x.tentFrom : x.date, tentTo: isDate(x.tentTo) ? x.tentTo : x.date }))}
                >
                  No set date yet
                </button>
              </div>
            </fieldset>
          )}
          <fieldset class="fieldset">
            <legend class="field-label">Reminders</legend>
            {d.reminders.length === 0 && <p class="field-hint">No reminders.</p>}
            {d.reminders.map((r, i) => (
              <div class="orgcal-reminder" key={i}>
                <select
                  class="select"
                  aria-label={`Reminder ${i + 1} method`}
                  value={r.method}
                  onChange={(e) => {
                    const method = (e.currentTarget as HTMLSelectElement).value as Reminder['method'];
                    setD((x) => ({ ...x, reminders: x.reminders.map((y, j) => (j === i ? { ...y, method } : y)) }));
                  }}
                >
                  <option value="popup">Notification</option>
                  <option value="email">Email</option>
                </select>
                <select
                  class="select"
                  aria-label={`Reminder ${i + 1} time`}
                  value={String(r.minutes)}
                  onChange={(e) => {
                    const minutes = Number((e.currentTarget as HTMLSelectElement).value);
                    setD((x) => ({ ...x, reminders: x.reminders.map((y, j) => (j === i ? { ...y, minutes } : y)) }));
                  }}
                >
                  {Array.from(new Set([...REMINDER_MINUTES, r.minutes])).sort((a, b) => a - b).map((m) => (
                    <option value={String(m)} key={m}>
                      {reminderText(m)}
                    </option>
                  ))}
                </select>
                <button type="button" class="icon-btn icon-btn--small" aria-label={`Remove reminder ${i + 1}`} onClick={() => setD((x) => ({ ...x, reminders: x.reminders.filter((_, j) => j !== i) }))}>
                  <Icon name="close" size={12} />
                </button>
              </div>
            ))}
            {d.reminders.length < 5 && (
              <button type="button" class="btn btn--small orgcal-add" onClick={() => setD((x) => ({ ...x, reminders: [...x.reminders, { method: 'popup', minutes: 30 }] }))}>
                <Icon name="plus" size={14} />
                Add reminder
              </button>
            )}
          </fieldset>
        </div>
      )}

      </div>

      {message && <Notice tone="negative">{message}</Notice>}
      <div class="oc-ed-foot">
        <button type="button" class="oc-ed-moreb" aria-expanded={more} aria-controls="mt-more" disabled={busy} onClick={() => setMore((m) => !m)}>
          {more ? 'Fewer options' : 'More options'}
        </button>
        {event && (
          <button type="button" class="oc-ed-moreb orgcal-delete" onClick={() => onDelete(event)} disabled={busy}>
            Delete
          </button>
        )}
        <span class="oc-ed-sp" />
        <button type="button" class="btn" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'Saving…' : 'Save'}
        </button>
      </div>
    </form>
  );
}

/** One editor row: a quiet icon, then its controls (A's editor). */
function Row({ icon, children }: { icon: IconName; children: ComponentChildren }) {
  return (
    <div class="oc-ed-row">
      <span class="oc-ed-ri" aria-hidden="true">
        <Icon name={icon} size={16} />
      </span>
      <div class="oc-ed-rb">{children}</div>
    </div>
  );
}

/** "13:30" → "1:30 PM" */
const timeText = (v: string) => {
  const m = /^(\d{1,2}):(\d{2})/.exec(v);
  if (!m) return 'Time';
  const h = +m[1]!;
  return `${h % 12 === 0 ? 12 : h % 12}:${pad(+m[2]!)} ${h < 12 ? 'AM' : 'PM'}`;
};

/**
 * A chip that reads "Thu, Dec 10" over a native date input: the input covers the chip (clear),
 * so a click, a tap or typing still uses the browser's own picker and validation.
 */
function DateChip(p: { id: string; label: string; value: string; onInput: (e: Event) => void; disabled?: boolean; error?: string; hint?: boolean; prefix?: string; empty?: string }) {
  const shown = isDate(p.value) ? `${p.prefix ? `${p.prefix} ` : ''}${weekdayShort(p.value)}, ${shortDay(p.value)}` : (p.empty ?? 'Pick a date');
  return (
    <span class={`oc-chip oc-chip--native${p.error ? ' is-invalid' : ''}${p.disabled ? ' is-disabled' : ''}`}>
      <span aria-hidden="true">{shown}</span>
      <input type="date" value={p.value} onInput={p.onInput} disabled={p.disabled} aria-label={p.label} onClick={(e) => (e.currentTarget as HTMLInputElement & { showPicker?: () => void }).showPicker?.()} {...describe(p.id, p.error, p.hint)} />
    </span>
  );
}

function TimeChip(p: { id: string; label: string; value: string; onInput: (e: Event) => void; error?: string }) {
  return (
    <span class={`oc-chip oc-chip--native${p.error ? ' is-invalid' : ''}`}>
      <span aria-hidden="true">{timeText(p.value)}</span>
      <input type="time" step={300} value={p.value} onInput={p.onInput} aria-label={p.label} onClick={(e) => (e.currentTarget as HTMLInputElement & { showPicker?: () => void }).showPicker?.()} {...describe(p.id, p.error)} />
    </span>
  );
}
