import { useMemo, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { longDay } from '../../../lib/calendar';
import type { OrgCalendar, OrgCalendarEvent, OrgEventWriteRequest } from '../../../lib/contracts';
import { InviteesField, SendInvitesCheck, withPendingEmail } from './InviteesField';
import { check, draftOf, isDate, meetingBody, type Draft, type Key, type Reminder } from './meeting';
import { MANUAL_KEYS, REMINDER_MINUTES, REPEAT_LABEL, reminderText, type Repeat } from '../../../lib/orgcal';
import { effectiveTimezone } from '../../../lib/timezone';
import { describe, Field } from '../../components/kit';
import { errorMessage, Notice } from '../../components/states';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';

export function MeetingForm({
  event,
  newParam,
  calendars,
  defaultKey,
  onSaved,
  onCancel,
  onDelete,
  compact = false,
}: {
  event: OrgCalendarEvent | null;
  /** `?new=` value: a date or date+time from the grid, or `1`. */
  newParam: string;
  calendars: OrgCalendar[];
  defaultKey: Key;
  onSaved: (e: OrgCalendarEvent, created: boolean) => void;
  onCancel: () => void;
  onDelete: (e: OrgCalendarEvent) => void;
  /** A new meeting's draft card: guests and reminders start folded under "Add guests and reminders". */
  compact?: boolean;
}) {
  const base = useMemo(() => draftOf(event, newParam, defaultKey), [event?.id, newParam]);
  const [d, setD] = useState<Draft>(base);
  const descLive = usePresence(event ? `meeting:${event.id}` : null, 'description');
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [message, setMessage] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [email, setEmail] = useState('');
  const [emailError, setEmailError] = useState<string | null>(null);

  const set =
    <K extends keyof Draft>(k: K) =>
    (ev: Event) => {
      const el = ev.currentTarget as HTMLInputElement;
      const v = (el.type === 'checkbox' ? el.checked : el.value) as Draft[K];
      setD((x) => ({ ...x, [k]: v }));
    };
  const recurring = event?.rrule != null;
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
  const tz = effectiveTimezone();
  const calName = (k: Key) => calendars.find((c) => c.key === k)?.name ?? (k === 'internal' ? 'Internal Meetings' : 'External Meetings');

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
    } finally {
      setBusy(false);
    }
  }

  return (
    <form class="stack orgcal-form" onSubmit={save} noValidate data-meeting-form={event?.id ?? 'new'}>
      {recurring && seriesDate && (
        <Notice tone="info">
          This meeting repeats. Changes apply to every occurrence (series starts {longDay(seriesDate)}).
          {moveStart && ' Moving the series start: the first meeting moves to the new date, and occurrences before it are removed.'}
        </Notice>
      )}
      <div class="grid-fields">
        <Field id="mt-title" label="Title" error={errors.title}>
          <input class="input orgcal-title-input" type="text" maxLength={200} placeholder="Add a title" value={d.title} onInput={set('title')} {...describe('mt-title', errors.title)} />
        </Field>
        <Field id="mt-cal" label="Calendar" hint={event && d.calendarKey !== event.calendarKey ? 'Moves the meeting to the other calendar in Google too. Guests keep their invitation.' : undefined}>
          <select
            class="select"
            value={d.calendarKey}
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
        </Field>
      </div>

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
        {d.mode === 'tentative' ? (
          <>
            <p class="field-hint">Shown as a tentative all-day range until you pick the real date and time.</p>
            <div class="grid-fields">
              <Field id="mt-tfrom" label="Earliest day" error={errors.tentFrom}>
                <input class="input" type="date" value={d.tentFrom} onInput={set('tentFrom')} {...describe('mt-tfrom', errors.tentFrom)} />
              </Field>
              <Field id="mt-tto" label="Latest day" error={errors.tentTo}>
                <input class="input" type="date" value={d.tentTo} onInput={set('tentTo')} {...describe('mt-tto', errors.tentTo)} />
              </Field>
            </div>
          </>
        ) : (
          <>
            <label class="check">
              <input type="checkbox" checked={d.allDay} onChange={set('allDay')} />
              <span>All day</span>
            </label>
            {d.allDay ? (
              <div class="grid-fields">
                <Field id="mt-date" label="First day" error={errors.date} hint={dateHint}>
                  <input class="input" type="date" value={d.date} onInput={set('date')} disabled={dateLocked} {...describe('mt-date', errors.date, !!dateHint)} />
                </Field>
                <Field id="mt-enddate" label="Last day" error={errors.endDate}>
                  <input class="input" type="date" value={d.endDate} onInput={set('endDate')} {...describe('mt-enddate', errors.endDate)} />
                </Field>
              </div>
            ) : (
              <div class="grid-fields grid-fields--3">
                <Field id="mt-date" label="Date" error={errors.date} hint={dateHint}>
                  <input class="input" type="date" value={d.date} onInput={set('date')} disabled={dateLocked} {...describe('mt-date', errors.date, !!dateHint)} />
                </Field>
                <Field id="mt-start" label={`Starts · ${tz}`} error={errors.start}>
                  <input class="input" type="time" step={300} value={d.start} onInput={set('start')} {...describe('mt-start', errors.start)} />
                </Field>
                <Field id="mt-end" label="Ends" error={errors.end}>
                  <input class="input" type="time" step={300} value={d.end} onInput={set('end')} {...describe('mt-end', errors.end)} />
                </Field>
              </div>
            )}
            <div class="grid-fields">
              <Field id="mt-repeat" label="Repeat">
                <select class="select" value={d.repeat} onChange={set('repeat')} id="mt-repeat">
                  {(['none', 'daily', 'weekly', 'biweekly', 'monthly'] as Repeat[]).concat(d.repeat === 'custom' ? ['custom'] : []).map((r) => (
                    <option value={r} key={r}>
                      {REPEAT_LABEL[r]}
                    </option>
                  ))}
                </select>
              </Field>
              {d.repeat !== 'none' && d.repeat !== 'custom' && (
                <Field id="mt-until" label="Until" error={errors.until} optional>
                  <input class="input" type="date" value={d.until} onInput={set('until')} {...describe('mt-until', errors.until)} />
                </Field>
              )}
            </div>
          </>
        )}
      </fieldset>

      <details class="orgcal-more" open={!compact || d.invitees.length > 0 || !!email}>
      <summary>Add guests and reminders</summary>
      <fieldset class="fieldset">
        <legend class="field-label">Invitees</legend>
        <InviteesField
          id="mt"
          invitees={d.invitees}
          onChange={(invitees) => setD((x) => ({ ...x, invitees }))}
          pendingEmail={email}
          onPendingEmail={setEmail}
          emailError={emailError}
          onEmailError={setEmailError}
        />
        <SendInvitesCheck checked={d.sendInvites} onChange={(sendInvites) => setD((x) => ({ ...x, sendInvites }))} />
      </fieldset>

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
              ×
            </button>
          </div>
        ))}
        {d.reminders.length < 5 && (
          <button type="button" class="btn btn--small orgcal-add" onClick={() => setD((x) => ({ ...x, reminders: [...x.reminders, { method: 'popup', minutes: 30 }] }))}>
            + Add reminder
          </button>
        )}
      </fieldset>

      </details>

      <Field id="mt-location" label="Location" optional>
        <input class="input" type="text" maxLength={500} value={d.location} onInput={set('location')} id="mt-location" />
      </Field>
      <Field id="mt-description" label="Description" optional>
        <RichText maxLength={10000} value={d.description} onChange={(description) => setD((x) => ({ ...x, description }))} id="mt-description" presence={descLive} />
      </Field>

      {message && <Notice tone="negative">{message}</Notice>}
      <div class="action-row">
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'Saving…' : event ? 'Save changes' : 'Create meeting'}
        </button>
        <button type="button" class="btn" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
        {event && (
          <button type="button" class="btn btn--danger orgcal-delete" onClick={() => onDelete(event)} disabled={busy}>
            Delete
          </button>
        )}
      </div>
    </form>
  );
}
