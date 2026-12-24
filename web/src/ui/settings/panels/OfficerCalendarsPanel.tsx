import { useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { ResponseOf } from '../../../lib/api/client';
import { timezoneSnapshot } from '../../../lib/timezone';
import { ErrorState, Loading } from '../../components/states';

type Officer = ResponseOf<'officerCalendars'>['officers'][number];
const state = (o: Officer): [badge: string, word: string] =>
  o.mode === 'invites' && !o.googleCalendarId ? ['', '']
    : o.state === 'ready' ? ['badge--positive', 'Ready']
    : o.state === 'creating' ? ['badge--neutral', 'Creating']
    : o.state === 'offboarded' ? ['badge--off', 'Unshared']
    : o.state === 'deleted' ? ['badge--off', 'Deleted']
    : ['badge--negative', 'Problem'];

/** Settings > Officer calendars: how each officer gets meetings, and the calendars the club keeps for them. */
export function OfficerCalendarsPanel() {
  const list = useApi('officerCalendars');
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const orgName = timezoneSnapshot().club?.orgName.trim();
  const repair = async (id: string) => {
    setBusy(id); setError(null);
    try { await api('repairOfficerCalendar', { params: { id } }); list.reload(); }
    catch (e) { setError(e instanceof Error ? e.message : 'Could not repair calendar.'); }
    finally { setBusy(null); }
  };
  if (list.status === 'loading') return <Loading rows={3} label="Loading officer calendars" />;
  if (list.status === 'error') return <ErrorState error={list.error} onRetry={list.reload} />;
  return (
    <div data-officer-calendars>
      {error && <p class="notice notice--negative" role="alert">{error}</p>}
      <ul class="sl" aria-label="Officer calendar delivery">
        {list.data.officers.map((o) => {
          const [badge, word] = state(o);
          return (
            <li key={o.userId} data-officer-calendar={o.userId}>
              <span class="sl-m">
                <b>{o.name}</b>
                <span>{o.email ?? 'No email'}{!o.active && ', offboarded'}. {o.mode === 'calendar' ? orgName ? `${orgName} calendar` : 'Their own calendar' : 'Email invitations'}</span>
              </span>
              {word && <span class={`badge ${badge}`}>{word}</span>}
              {((o.active && o.mode === 'calendar') || o.googleCalendarId !== null) && (
                <button type="button" class="btn btn--small" disabled={busy !== null} onClick={() => void repair(o.userId)} aria-label={`Repair calendar for ${o.name}`}>
                  {busy === o.userId ? 'Repairing…' : 'Repair'}
                </button>
              )}
            </li>
          );
        })}
      </ul>
      <p class="snote">Shared calendars show all event details to their officer.</p>
      <div class="sbtns">
        <button type="button" class="btn btn--small" onClick={list.reload}>Refresh calendars</button>
      </div>
    </div>
  );
}
