import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { ErrorState, Loading } from '../components/states';

export function OfficerCalendarsPanel() {
  const state = useApi('officerCalendars');
  const [busy,setBusy] = useState<string|null>(null);
  const [error,setError] = useState<string|null>(null);
  const repair = async(id:string) => {
    setBusy(id);setError(null);
    try { await api('repairOfficerCalendar',{params:{id}});state.reload(); }
    catch(e) {setError(e instanceof Error ? e.message : 'Could not repair calendar.');}
    finally {setBusy(null);}
  };
  if(state.status==='loading') return <Loading rows={3} label="Loading officer calendars" />;
  if(state.status==='error') return <ErrorState error={state.error} onRetry={state.reload} />;
  return <div class="stack" data-officer-calendars>
    <p class="small muted">Calendars are shared with See all event details access. Offboarding removes access, then deletes the calendar after 30 days.</p>
    {error && <p class="notice notice--negative" role="alert">{error}</p>}
    <div class="table-wrap"><table class="dt"><caption class="visually-hidden">Officer calendar delivery</caption>
      <thead><tr><th scope="col">Officer</th><th scope="col">Delivery</th><th scope="col">Calendar state</th><th scope="col">Action</th></tr></thead>
      <tbody>{state.data.officers.map(o=><tr key={o.userId}>
        <td data-label="Officer">{o.name}<span class="cell-sub">{o.email ?? 'No email'}{!o.active && ' · Offboarded'}</span></td>
        <td data-label="Delivery">{o.mode==='calendar'?'CSEED calendar':'Invites'}</td>
        <td data-label="Calendar state">{o.mode==='invites'&&!o.googleCalendarId?'—':o.state==='ready'?'Ready':o.state==='creating'?'Creating':o.state==='offboarded'?'Unshared':o.state==='deleted'?'Deleted':'Problem'}</td>
        <td data-label="Action">{((o.active&&o.mode==='calendar')||o.googleCalendarId!==null)&&<button type="button" class="btn btn--small" disabled={busy!==null} onClick={()=>void repair(o.userId)} aria-label={`Repair calendar for ${o.name}`}>{busy===o.userId?'Repairing…':'Repair'}</button>}</td>
      </tr>)}</tbody>
    </table></div>
    <button type="button" class="btn btn--small" onClick={state.reload}>Refresh calendars</button>
  </div>;
}
