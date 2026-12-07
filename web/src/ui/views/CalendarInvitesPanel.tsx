import { useEffect, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import type { CalendarSettings } from '../../lib/contracts';
import { describe, Field } from '../components/kit';

const DISMISS_KEY = 'cseed-calendar-retired-notice';

function dismissed(at: string): boolean {
  try {
    return localStorage.getItem(DISMISS_KEY) === at;
  } catch {
    return false;
  }
}

/**
 * Calendar invites: the address the org calendar invites this officer at (the account email
 * unless they choose another). Replaces the personal Google sync and .ics delivery (0.21).
 */
export function CalendarInvitesPanel({ onState }: { onState?: (s: CalendarSettings) => void }) {
  const [st, setSt] = useState<CalendarSettings | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [fieldError, setFieldError] = useState<string | undefined>();
  const [note, setNote] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [hideRetired, setHideRetired] = useState(false);
  const [retiredLink] = useState(() => typeof location !== 'undefined' && new URLSearchParams(location.search).get('google') === 'retired');

  const apply = (s: CalendarSettings) => {
    setSt(s);
    onState?.(s);
  };
  const load = () => api('calendarGet').then(apply, (e) => setError(e instanceof Error ? e.message : 'Could not load calendar settings.'));
  useEffect(() => {
    load();
  }, []);

  if (error)
    return (
      <p class="notice notice--negative" role="alert">
        {error}{' '}
        <button type="button" class="btn btn--small" onClick={() => (setError(null), load())}>
          Try again
        </button>
      </p>
    );
  if (!st) return <div class="skel skel--row" aria-busy="true" />;

  const save = async (calendarEmail: string | null) => {
    setBusy(true);
    setFieldError(undefined);
    setNote(null);
    try {
      const next = await api('calendarPut', { body: { calendarEmail } });
      apply(next);
      setEditing(false);
      setNote(calendarEmail ? `Invitations now go to ${next.effectiveEmail}.` : 'Invitations go to your account email again.');
    } catch (e) {
      const f = fieldErrors(e).calendarEmail;
      if (f) setFieldError(f);
      else setNote(e instanceof ApiCallError ? e.message : 'Could not save the address.');
    } finally {
      setBusy(false);
    }
  };

  const retired = st.retiredGoogle && !hideRetired && !dismissed(st.retiredGoogle.retiredAt) ? st.retiredGoogle : null;
  const dismiss = () => {
    try {
      if (st.retiredGoogle) localStorage.setItem(DISMISS_KEY, st.retiredGoogle.retiredAt);
    } catch {
      /* private mode: hidden for this page only */
    }
    setHideRetired(true);
  };

  return (
    <div class="stack" data-calendar-invites>
      {(retired || (retiredLink && !st.retiredGoogle)) && (
        <div class="notice notice--info" role="status" data-calendar-retired>
          <p>
            {retired
              ? `Personal Google Calendar sync has been replaced, so the dashboard disconnected ${retired.accountEmail ?? 'your Google account'}. `
              : 'Personal Google Calendar sync has been replaced. '}
            Club meetings and events now arrive as invitations from the club’s Google calendar. Copies of upcoming events from the old sync may show twice
            until those dates pass; you can delete the old copies.
          </p>
          {retired && (
            <button type="button" class="btn btn--small" onClick={dismiss}>
              Dismiss
            </button>
          )}
        </div>
      )}
      <p data-calendar-effective>
        {st.effectiveEmail ? (
          <>
            Meetings and events come as Google Calendar invitations to <strong>{st.effectiveEmail}</strong>. Answer them in your calendar; the dashboard
            shows who’s going.
          </>
        ) : (
          'Your account has no email address, so you can’t be invited yet. Add a different address below.'
        )}
      </p>
      {editing ? (
        <form
          class="stack stack--tight"
          onSubmit={(ev) => {
            ev.preventDefault();
            save(draft.trim() || null);
          }}
        >
          <Field id="cal-email" label="Send invitations to" error={fieldError} hint="Any address with a calendar: Google, Outlook or Apple.">
            <input
              class="input"
              type="email"
              autocomplete="email"
              value={draft}
              onInput={(e) => setDraft((e.target as HTMLInputElement).value)}
              {...describe('cal-email', fieldError, true)}
            />
          </Field>
          <div class="action-row">
            <button type="submit" class="btn btn--primary" disabled={busy || !draft.trim()}>
              Save address
            </button>
            <button type="button" class="btn" disabled={busy} onClick={() => (setEditing(false), setFieldError(undefined))}>
              Cancel
            </button>
          </div>
        </form>
      ) : (
        <div class="action-row">
          <button type="button" class="btn" disabled={busy} onClick={() => (setDraft(st.calendarEmail ?? ''), setEditing(true), setNote(null))} data-calendar-change>
            Use a different address
          </button>
          {st.calendarEmail && st.accountEmail && (
            <button type="button" class="btn" disabled={busy} onClick={() => save(null)} data-calendar-reset>
              Use my account email
            </button>
          )}
        </div>
      )}
      {note && (
        <p class="small muted" role="status" data-calendar-note>
          {note}
        </p>
      )}
    </div>
  );
}
