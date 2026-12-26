/** What Delete erases and what it leaves, for the officer to check before they confirm it. */
import type { ResponseOf } from '../../../lib/api/client';
import type { AttendanceKept, ErasedVisit } from '../../../lib/contracts';
import { fmtDate } from '../../../lib/format';

/** Why Delete leaves a past event row that may be somebody else's. */
export const KEPT_WHY: Record<AttendanceKept['reason'], string> = {
  in_use: 'someone else has that email now.',
  earlier_removal: 'another removed member has that email. If that is the same person, delete that one too.',
  other_name: 'another person’s name is on that email.',
  unanswered: 'a guest with the same name, and nobody has said if it is them.',
  same_name: 'their name, under an email the dashboard doesn’t know is theirs.',
  audit_log: 'their name, in an entry about someone else.',
};
/** What to do first when it is theirs after all. */
const KEPT_DO: Partial<Record<AttendanceKept['reason'], string>> = {
  unanswered: " If it is, cancel and answer “It's them” under Needs review first.",
  same_name: ' If it is, cancel and put that email on their record first.',
};
export const counted = (k: AttendanceKept, what = '') => (k.reason === 'audit_log' ? `${k.rows} audit log ${k.rows === 1 ? 'entry' : 'entries'}` : `${k.rows} ${what}${k.rows === 1 ? 'row' : 'rows'}`);
const VISIT_KIND: Record<ErasedVisit['kind'], string> = { guest: '', survey: 'Survey answer', host: 'Host on Luma', file: 'In a file that waits for an answer' };

/** The list an officer checks first: a row can be filed under the wrong person, and Delete is for good. */
export function ErasedVisits({ list: { state, error }, past }: { list: { state: ResponseOf<'memberDeletePreview'> | null; error: string }; past: boolean }) {
  if (error) return null;
  if (!state) return <p role="status">Looking up their past events…</p>;
  const { erased, kept, merged } = state;
  return (
    <section class="members-erased" aria-labelledby="member-erased-head" data-erased-visits>
      {merged.length > 0 && (
        <p class="notice notice--attention" data-erased-merged>
          <strong>Delete also erases {merged.length === 1 ? 'the record that was' : `${merged.length} records that were`} merged into this one</strong>
          {merged.some((m) => m.name) && ` (${merged.map((m) => m.name ?? `ID ${m.id}`).join(', ')})`}, with {merged.length === 1 ? 'its' : 'their'} history. The merge can’t be undone after that.
        </p>
      )}
      <h3 id="member-erased-head">Erased from past events ({erased.length})</h3>
      {erased.length ? (
        <>
          <p class="muted small">Check the names. If a row is someone else’s, cancel, take that email off this member’s record, then come back.</p>
          <ul tabIndex={0} aria-labelledby="member-erased-head">
            {erased.map((v, i) => (
              <li key={i}>
                <span>
                  <strong>{v.eventName || 'Unnamed event'}</strong>
                  <span class="muted small"> {[v.startsAt && fmtDate(v.startsAt), VISIT_KIND[v.kind]].filter(Boolean).join(' · ')}</span>
                </span>
                <span class="small">
                  {[v.names.join(', ') || 'No name', v.emails.join(', ')].filter(Boolean).join(' · ')}
                  {v.otherName && <span class="badge badge--attention">Different name</span>}
                </span>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p class="muted small">No past events are listed under their name or email.</p>
      )}
      {kept.length > 0 && (
        <>
          <h3>Left as they are</h3>
          <ul class="members-kept">
            {kept.map((k) => (
              <li key={`${k.email} ${k.reason}`} class="small">
                {k.names.join(', ') || 'No name'} · {k.email || 'No email'} ({counted(k)}): {KEPT_WHY[k.reason]}
                {KEPT_DO[k.reason]}
              </li>
            ))}
          </ul>
        </>
      )}
      {past && <p class="muted small members-unknown">Their name and emails are already erased here, so a guest, survey answer, host, waiting file or audit log entry that isn’t filed under them can’t be found or listed.</p>}
    </section>
  );
}
