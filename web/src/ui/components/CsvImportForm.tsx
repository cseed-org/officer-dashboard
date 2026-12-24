import { effectiveTimezone, zoneName } from '../../lib/timezone';
import { href } from '../../lib/routes';
import { useState } from 'preact/hooks';
import type { CsvImportResponse } from '../../lib/contracts';
import { CSV_MAX_BYTES } from '../../lib/contracts';
import { api, fieldErrors } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { bytes, fmtDate, fmtEventDate, pacificIso, pct, plural } from '../../lib/format';
import { type Question, useAsk } from './ask';
import { useDrawerForm } from './Drawer';
import { useFirstMistake } from './forms';
import { Icon } from './Icon';
import { describe, Field } from './kit';
import { HoldQuestion, NameMatches, waitingText } from './PeopleReviews';
import { errorMessage, ErrorState, Notice } from './states';
import './csv-import.css';

type Kind = 'luma_guests' | 'reflections';

/**
 * Upload a Luma guest export or the reflection survey export (POST /api/events/import).
 * "Check file" runs a dry run first so officers see row errors, and who each guest is, before
 * anything is written.
 */
export function CsvImportForm({ eventId, choose, compact, onImported }: { /** The only event it imports into. */ eventId?: string; /** The event chosen at first. */ choose?: string; compact?: boolean; onImported?: (r: CsvImportResponse) => void }) {
  const [kind, setKind] = useState<Kind>('luma_guests');
  const [target, setTarget] = useState<string>(eventId ?? choose ?? '');
  const [newName, setNewName] = useState('');
  const [newLuma, setNewLuma] = useState('');
  const [newDate, setNewDate] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [busy, setBusy] = useState<'check' | 'import' | null>(null);
  const [result, setResult] = useState<CsvImportResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  // The event a Luma event no longer goes into, until the next check or import.
  const [removed, setRemoved] = useState<string | null>(null);
  const [errors, setErrors] = useState<Record<string, string>>({});
  /** A field that is changed is no longer wrong; the others still are. */
  const fixed = (...fields: string[]) => setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => !fields.includes(k))));
  const ask = useAsk();
  const idp = eventId ? `imp-${eventId}` : 'imp';
  const creating = !eventId && target === '__new';
  const lookups = useApi('lookups', {}, null, !eventId);
  const { form: formRef, refuse } = useFirstMistake();
  // Answers given in the result are writes too. A check is not, so it can be left.
  const [answering, setAnswering] = useState(0);
  const onSaving = (on: boolean) => setAnswering((n) => n + (on ? 1 : -1));
  useDrawerForm(false, busy === 'import' || answering > 0);

  const validate = () => {
    const e: Record<string, string> = {};
    if (!file) e.file = 'Choose a CSV file.';
    else if (file.size > CSV_MAX_BYTES) e.file = `That file is ${bytes(file.size)}; the limit is ${bytes(CSV_MAX_BYTES)}.`;
    else if (!/\.csv$/i.test(file.name) && file.type !== 'text/csv') e.file = 'That is not a .csv file.';
    if (!eventId && !target) e.eventId = 'Pick the event this export belongs to.';
    if (creating && !newName.trim()) e.eventName = 'Name the new event.';
    if (creating && !newLuma.trim()) e.lumaEventId = 'Enter the Luma event ID (from the event URL).';
    if (creating && !/^\d{4}-\d{2}-\d{2}$/.test(newDate)) e.eventStartsAt = 'Pick the event date.';
    return e;
  };

  /** The same file again saves no guests, but it says that this is still the list. */
  const saved = (r: CsvImportResponse) => {
    if (r.status === 'imported' || r.status === 'already_imported') onImported?.(r);
  };

  /** into: the event a preview found that looks like the same one. */
  const run = async (dryRun: boolean, into?: string) => {
    const e = validate();
    setErrors(e);
    setError(null);
    setRemoved(null);
    if (Object.keys(e).length) return refuse();
    const form = new FormData();
    form.set('kind', kind);
    form.set('dryRun', String(dryRun));
    if (creating) {
      form.set('eventName', newName.trim());
      form.set('lumaEventId', newLuma.trim());
      // The date is a selected wall time (6 pm), not the browser's zone.
      form.set('eventStartsAt', pacificIso(newDate, '18:00'));
      if (into) form.set('eventId', into);
    } else form.set('eventId', into ?? eventId ?? target);
    form.set('file', file!);
    setBusy(dryRun ? 'check' : 'import');
    try {
      const r = await api('eventsImport', { body: form });
      setResult(r);
      if (!dryRun) saved(r);
    } catch (err) {
      setResult(null);
      const fields = fieldErrors(err);
      setErrors(fields);
      if (Object.keys(fields).length) refuse();
      setError(errorMessage(err));
    } finally {
      setBusy(null);
    }
  };

  return (
    <form
      ref={formRef}
      class="fields import-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        void run(false);
      }}
      aria-describedby={`${idp}-help`}
    >
      <p class="muted small" id={`${idp}-help`}>
        {kind === 'luma_guests'
          ? 'In Luma: Manage event → Guests → Download as CSV. Re-importing updates guests by email.'
          : 'Export the reflection survey responses as CSV. Responses are matched to checked-in guests by email.'}
      </p>
      {/* A preview is of these values only: changing one drops it, and none changes while one is on its way. */}
      <fieldset class="form-contents" disabled={!!busy} onInput={() => setResult(null)}>
        <fieldset class="fieldset">
          <legend class={compact ? 'visually-hidden' : 'field-label'}>What are you importing?</legend>
          <div class="team-chips">
            <label class="team-chip">
              <input type="radio" name={`${idp}-kind`} value="luma_guests" checked={kind === 'luma_guests'} onChange={() => setKind('luma_guests')} />
              <span>Luma guest list</span>
            </label>
            <label class="team-chip">
              <input type="radio" name={`${idp}-kind`} value="reflections" checked={kind === 'reflections'} onChange={() => setKind('reflections')} />
              <span>Reflection survey</span>
            </label>
          </div>
        </fieldset>

        {!eventId && (
          <div class="fields-2">
            <Field id={`${idp}-event`} label="Event" error={errors.eventId}>
              <select class="select" {...describe(`${idp}-event`, errors.eventId)} value={target} onChange={(e) => {
                setTarget(e.currentTarget.value);
                fixed('eventId', 'eventName', 'lumaEventId', 'eventStartsAt');
              }}>
                <option value="">Choose an event…</option>
                {lookups.status === 'ready' && lookups.data.events.map((ev) => (
                  <option value={ev.id} key={ev.id}>{ev.name} — {fmtEventDate(ev)}</option>
                ))}
                <option value="__new">A new event from this export</option>
              </select>
              {lookups.status === 'error' && <ErrorState error={lookups.error} onRetry={lookups.reload} title="Couldn’t load the events" />}
            </Field>
            {creating && (
              <>
                <Field id={`${idp}-name`} label="Event name" error={errors.eventName}>
                  <input class="input" {...describe(`${idp}-name`, errors.eventName)} value={newName} onInput={(e) => {
                    setNewName(e.currentTarget.value);
                    fixed('eventName');
                  }} />
                </Field>
                <Field id={`${idp}-luma`} label="Luma event ID" error={errors.lumaEventId} hint="From the event URL, like evt-abc123">
                  <input class="input" {...describe(`${idp}-luma`, errors.lumaEventId, true)} value={newLuma} onInput={(e) => {
                    setNewLuma(e.currentTarget.value);
                    fixed('lumaEventId');
                  }} />
                </Field>
                <Field id={`${idp}-date`} label="Date" error={errors.eventStartsAt} hint={`Imported as 6 PM that day, ${zoneName(effectiveTimezone())}`}>
                  <input class="input" type="date" {...describe(`${idp}-date`, errors.eventStartsAt, true)} value={newDate} onInput={(e) => {
                    setNewDate(e.currentTarget.value);
                    fixed('eventStartsAt');
                  }} />
                </Field>
              </>
            )}
          </div>
        )}

        <Field id={`${idp}-file`} label="CSV file" error={errors.file} hint={`.csv in UTF-8, up to ${bytes(CSV_MAX_BYTES)} and 5,000 rows`}>
          <span class="file-pick">
            <Icon name="upload" size={14} />
            <span>{file ? `${file.name} · ${bytes(file.size)}` : 'Choose a file'}</span>
            <input
              type="file"
              accept=".csv,text/csv"
              {...describe(`${idp}-file`, errors.file, true)}
              onChange={(e) => {
                setFile(e.currentTarget.files?.[0] ?? null);
                setRemoved(null);
                fixed('file');
              }}
            />
          </span>
        </Field>
      </fieldset>

      {removed && <Notice>Choice removed. Later imports for this Luma event no longer go into “{removed}”.</Notice>}
      {error && <Notice tone="negative">{error}</Notice>}
      {result && (
        <ImportResult
          r={result}
          busy={!!busy}
          onBusy={(on) => setBusy(on ? 'check' : null)}
          onSaving={onSaving}
          onImportInto={async (e) => {
            if (await ask(importIntoQuestion(e.name, newName.trim()))) void run(false, e.id);
          }}
          onForgotten={(event) => {
            void run(true);
            setRemoved(event);
          }}
          onResolved={(r) => {
            setResult(r);
            saved(r);
          }}
        />
      )}

      <div class="form-actions">
        <button type="button" class="btn" disabled={!!busy} onClick={() => void run(true)}>
          {busy === 'check' ? 'Checking…' : 'Check file'}
        </button>
        <button type="submit" class="btn btn--primary" disabled={!!busy}>
          {busy === 'import' ? 'Importing…' : 'Import'}
        </button>
      </div>
    </form>
  );
}

const importIntoQuestion = (into: string, name: string): Question => ({
  title: `Import this file into “${into}”?`,
  body: `Every later import for this Luma event (“${name}”) will go into “${into}” too. To change that, check one of its files again and choose Different event.`,
  confirm: 'Import into that event',
});

function ImportResult({
  r,
  busy,
  onBusy,
  onSaving,
  onResolved,
  onImportInto,
  onForgotten,
}: {
  r: CsvImportResponse;
  busy: boolean;
  onBusy: (on: boolean) => void;
  onSaving: (on: boolean) => void;
  onResolved: (r: CsvImportResponse) => void;
  onImportInto: (event: { id: string; name: string }) => void;
  onForgotten: (event: string) => void;
}) {
  const m = r.metrics;
  if (r.status === 'held' && r.hold)
    return (
      <div class="notice notice--info" role="status" data-import-result>
        <HoldQuestion hold={r.hold} onResolved={onResolved} onSaving={onSaving} />
        <RowErrors r={r} />
      </div>
    );
  if (r.status === 'discarded')
    return (
      <div class="notice notice--info" role="status" data-import-result>
        <strong>Discarded.</strong> Nothing was imported and the file is gone.
      </div>
    );
  if (r.status === 'already_imported' && r.previousImport) {
    const rows = r.rows - r.skipped;
    return (
      <div class="notice notice--info" role="status" data-import-result>
        <strong>Nothing changed. </strong>
        Already imported{r.event && ` into “${r.event.name}”`} on {fmtDate(r.previousImport.at)}
        {r.previousImport.by && ` by ${r.previousImport.by}`}: {plural(rows, 'row')} {rows === 1 ? 'was' : 'were'} in that import
        {r.skipped > 0 && `, and ${plural(r.skipped, 'row')} can't be read`}.{' '}
        {r.chosen && r.event && `The choice is saved: later imports for this Luma event go into “${r.event.name}” too. `}
        {r.eventId && <a href={href.event(r.eventId)}>Open the event</a>}
        <RowErrors r={r} />
      </div>
    );
  }
  // Skipped rows are worth a look, not a failure: red stays for imports that did not happen.
  return (
    <div class={`notice ${r.errors.length ? 'notice--info' : 'notice--positive'}`} role="status" data-import-result>
      <strong>{r.dryRun ? 'Checked — nothing saved yet. ' : `Imported${r.event ? ` into “${r.event.name}”` : ''}. `}</strong>
      {r.dryRun && r.event && !r.chosen && `Goes into “${r.event.name}”. `}
      {r.previousImport && `Already imported on ${fmtDate(r.previousImport.at)}${r.previousImport.by ? ` by ${r.previousImport.by}` : ''}. `}
      {plural(r.rows, 'row')}: {r.created} new, {r.updated} updated, {r.skipped} skipped.{' '}
      {r.waiting && `${waitingText(r.waiting)} `}
      {r.kind === 'luma_guests'
        ? `${m.registered} registered, ${m.checkedIn} checked in (${pct(m.checkInRate)}).`
        : `${m.matchedReflections} of ${m.checkedIn} checked-in guests reflected (${pct(m.reflectionRate)}).`}
      {m.unmatchedReflections > 0 &&
        ` ${plural(m.unmatchedReflections, 'response')} ${m.unmatchedReflections === 1 ? "doesn't" : "don't"} match a checked-in email.`}
      {!r.dryRun && r.eventId && (
        <>
          {' '}
          <a href={href.event(r.eventId)}>Open the event</a>
        </>
      )}
      {r.people && (
        <dl class="import-groups" data-import-groups>
          <div><dt>Matched to members</dt><dd>{r.people.members}</dd></div>
          <div><dt>Name matches to review</dt><dd>{r.people.reviews}</dd></div>
          <div>
            <dt>Attendees</dt>
            <dd>{r.people.attendeesNew + r.people.attendeesKnown}</dd>
            <dd class="muted small">{r.people.attendeesNew} new · {r.people.attendeesKnown} known</dd>
          </div>
          <div><dt>Already imported</dt><dd>{r.people.alreadyImported}</dd></div>
          {r.people.erased && <div><dt>Left out, deleted for good</dt><dd>{r.people.erased}</dd></div>}
        </dl>
      )}
      {r.dryRun && r.event && r.chosen && <ChosenEvent event={r.event} chosen={r.chosen} busy={busy} onBusy={onBusy} onSaving={onSaving} onForgotten={onForgotten} />}
      {r.hold && <HoldQuestion hold={r.hold} />}
      {r.similarEvent && (
        <div class="guest-review-row" data-similar-event>
          <div class="guest-review-text">
            <strong>
              {r.similarEvent.shared} of {r.similarEvent.people} people in this file are already at “{r.similarEvent.name}” on {fmtDate(r.similarEvent.startsAt)}.
            </strong>
            <span class="muted small">If it is the same event under another name, import into that one, and its later imports go there too. Otherwise, import as usual.</span>
          </div>
          <button type="button" class="btn btn--small" disabled={busy} onClick={() => onImportInto(r.similarEvent!)}>
            Import into that event
          </button>
        </div>
      )}
      {r.nameMatches.length > 0 && (
        <>
          <p class="muted small">
            Same name as a member, other email. They count as attendees until an officer answers{r.dryRun ? ', after the import,' : ''} here or in Members.
          </p>
          <NameMatches matches={r.nameMatches} onSaving={onSaving} />
        </>
      )}
      {r.sharedNames.length > 0 && (
        <ul class="small" data-shared-names>
          {r.sharedNames.map((s) => (
            <li key={s.email}>
              {s.guestName} · {s.email}: kept as an attendee, because {s.members === 2 ? 'two' : s.members} members have this name.
            </li>
          ))}
        </ul>
      )}
      <RowErrors r={r} />
    </div>
  );
}

/** The file goes into an event because an officer said so, once. That answer can be taken back. */
function ChosenEvent({ event, chosen, busy, onBusy, onSaving, onForgotten }: { event: { name: string }; chosen: NonNullable<CsvImportResponse['chosen']>; busy: boolean; onBusy: (on: boolean) => void; onSaving: (on: boolean) => void; onForgotten: (event: string) => void }) {
  const [error, setError] = useState<string | null>(null);
  const ask = useAsk(chosen.id);
  const forget = async () => {
    if (!(await ask({ title: 'Is this a different event?', body: `Later imports for this Luma event will no longer go into “${event.name}”. Guests and answers imported before stay there.`, confirm: 'Different event' }))) return;
    onBusy(true);
    onSaving(true);
    setError(null);
    try {
      await api('eventHoldResolve', { params: { id: chosen.id }, body: { decision: 'forget' } });
      onForgotten(event.name); // checks again, so the form stays busy
    } catch (err) {
      setError(errorMessage(err));
      onBusy(false);
    } finally {
      onSaving(false);
    }
  };
  return (
    <div class="guest-review-row" data-chosen-event>
      <div class="guest-review-text">
        <strong>
          Goes into “{event.name}”, as chosen on {fmtDate(chosen.at)}
          {chosen.by && ` by ${chosen.by}`}.
        </strong>
        <span class="muted small">An officer said this Luma event is that one.</span>
      </div>
      <button type="button" class="btn btn--small" disabled={busy} onClick={() => void forget()}>
        Different event
      </button>
      {error && <Notice tone="negative">{error}</Notice>}
    </div>
  );
}

function RowErrors({ r }: { r: CsvImportResponse }) {
  if (!r.errors.length) return null;
  return (
    <ul class="small">
      {r.errors.slice(0, 8).map((e) => (
        <li key={e.row}>
          Row {e.row}: {e.message}
        </li>
      ))}
      {r.errors.length > 8 && <li>…and {r.errors.length - 8} more</li>}
    </ul>
  );
}
