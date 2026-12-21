import { useEffect, useLayoutEffect, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import type { CalendarSettings } from '../../lib/contracts';
import { describe, Field } from '../components/kit';
import { useSettingsForm } from '../settings/form';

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
export function CalendarInvitesPanel({ onState, onTyped }: {
  onState?: (s: CalendarSettings) => void;
  /** Whether an address is typed here and not saved, for a panel that asks before it closes. */
  onTyped?: (typed: boolean) => void;
}) {
  const [orgName, setOrgName] = useState('');
  const team = orgName || 'your organization';
  const [st, setSt] = useState<CalendarSettings | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [fieldError, setFieldError] = useState<string | undefined>();
  const [note, setNote] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [hideRetired, setHideRetired] = useState(false);
  const [retiredLink] = useState(() => {
    if (typeof location === 'undefined') return false;
    const url = new URL(location.href);
    if (url.searchParams.get('google') !== 'retired') return false;
    // Say it once: a reload or a shared link must not repeat it.
    url.searchParams.delete('google');
    history.replaceState(history.state, '', url.pathname + url.search + url.hash);
    return true;
  });
  // In Settings the bar saves and discards the address; elsewhere the form has its own buttons.
  const typed = editing && draft.trim() !== (st?.calendarEmail ?? '');
  const { bar, props: formProps } = useSettingsForm(typed, busy);

  useLayoutEffect(() => {
    onTyped?.(typed);
    return () => onTyped?.(false);
  }, [typed]);

  const apply = (s: CalendarSettings) => {
    setSt(s);
    onState?.(s);
  };
  const load = () => Promise.all([api('calendarGet'), api('clubSettingsGet').catch(() => null)]).then(
    ([settings, club]) => {
      setOrgName(club?.orgName.trim() ?? '');
      apply(settings);
    },
    (e) => setError(e instanceof Error ? e.message : 'Could not load calendar settings.'),
  );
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
  const setMode = async (mode: CalendarSettings['mode']) => {
    const before = st;
    apply({...st, mode, calendarState: mode === 'calendar' ? 'creating' : st.calendarState});
    setBusy(true); setNote(null);
    try { apply(await api('calendarPut', {body:{mode}})); setNote('Calendar choice saved. Upcoming meetings will move with your answer.'); }
    catch(e) { apply(before); setNote(e instanceof Error ? e.message : 'Could not save calendar choice.'); }
    finally { setBusy(false); }
  };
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
      {(st.calendarModeAvailable || st.mode === 'calendar') && <fieldset class="fieldset" disabled={busy}>
        <legend>How you get meetings from {team}</legend>
        <div class="choice-row">
          {([
            ['invites', 'Email invites', 'Get email invitations and RSVP in Gmail or your calendar.'],
            ['calendar', orgName ? `Your own ${team} calendar` : `Your own calendar for ${team}`, `A calendar ${team} keeps for you, shared with your address. It shows in Google Calendar under Other calendars. No invite emails; answer in the dashboard.`],
          ] as const).map(([mode,title,sub]) => <label class="choice" key={mode}>
            <input type="radio" name="calendar-mode" value={mode} checked={st.mode === mode} onChange={() => void setMode(mode)} />
            <span class="choice-title">{title}</span><span class="choice-sub">{sub}</span>
          </label>)}
        </div>
      </fieldset>}
      {st.mode === 'calendar' && <p role="status">Calendar for {team}: <strong>{st.calendarState === 'ready' ? 'Ready' : st.calendarState === 'creating' ? 'Creating' : 'Problem'}</strong>. Sharing address: {st.effectiveEmail ?? 'no address yet'}. Access: See all event details. <button type="button" class="linkish" onClick={() => void load()} disabled={busy}>Refresh status</button></p>}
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
      <p id="invitation-address" data-calendar-effective>
        {st.mode === 'calendar' ? `Your calendar is managed by ${team}. Choose Going, Maybe or Not going on a meeting in the dashboard.` : st.effectiveEmail ? (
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
          {...formProps}
          onSubmit={(ev) => {
            ev.preventDefault();
            if (bar && !typed) return setEditing(false);
            if (!draft.trim()) return setFieldError('Enter an address.');
            save(draft.trim());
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
          {!(bar && typed) && (
            <div class="action-row">
              {!bar && (
                <button type="submit" class="btn btn--primary" disabled={busy || !draft.trim()}>
                  Save address
                </button>
              )}
              <button type="button" class="btn" disabled={busy} onClick={() => (setEditing(false), setFieldError(undefined))}>
                Cancel
              </button>
            </div>
          )}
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
