import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import type { BackupSettings, SetupStatus } from '../../lib/contracts';
import { errorMessage } from '../components/states';

const recoveryWindow = { hourly: '1 hour', '6h': '6 hours', daily: '24 hours' };

/**
 * `driveState`: the Google Drive integration's state from the setup status (connected, configured,
 * missing: no account or no root folder yet, error: needs attention); undefined while unknown.
 */
export function BackupScheduleForm({ saved, onSaved, driveState }: { saved: BackupSettings; onSaved: (settings: BackupSettings) => void; driveState?: SetupStatus['integrations'][number]['state'] }) {
  const hour = String(saved.d1UtcHour).padStart(2, '0') + ':00 UTC';
  const [d1, setD1] = useState(saved.d1Schedule);
  const [drive, setDrive] = useState(saved.driveSchedule);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [confirmed, setConfirmed] = useState(false);
  const changed = d1 !== saved.d1Schedule || drive !== saved.driveSchedule;

  async function save(event: Event) {
    event.preventDefault();
    if (!changed || busy) return;
    setBusy(true);
    setError('');
    setConfirmed(false);
    try {
      const result = await api('backupSettingsPut', { body: { d1Schedule: d1, driveSchedule: drive } });
      setD1(result.d1Schedule);
      setDrive(result.driveSchedule);
      onSaved(result);
      setConfirmed(true);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return <form class="form" onSubmit={save} onChange={() => { setConfirmed(false); setError(''); }}>
    <div class="grid-fields">
      <label class="field">Cloudflare D1 backups
        <select class="select" value={d1} disabled={busy} aria-describedby="backup-d1-hint"
          onChange={e => setD1(e.currentTarget.value as BackupSettings['d1Schedule'])}>
          <option value="hourly">Hourly</option><option value="6h">Every 6 hours</option><option value="daily">Daily at {hour}</option>
        </select>
      </label>
      <p id="backup-d1-hint" class="field-hint">Cloudflare keeps an encrypted database backup. Up to {recoveryWindow[d1]} of changes could be lost between successful backups.{d1 === 'daily' && ` The daily backup runs at ${hour}.`}</p>
      <label class="field">Google Drive copies
        <select class="select" value={drive} disabled={busy} aria-describedby="backup-drive-hint"
          onChange={e => setDrive(e.currentTarget.value as BackupSettings['driveSchedule'])}>
          <option value="off">Off</option><option value="weekly">Weekly</option><option value="monthly">Monthly</option>
        </select>
      </label>
      <p id="backup-drive-hint" class="field-hint">{drive === 'off' ? 'Scheduled Drive copies are off.' : 'An encrypted copy goes to the connected Drive account ' + drive + '.'}</p>
      {drive !== 'off' && driveState === 'missing' && <p class="notice notice--attention" role="status" data-backup-drive-missing>
        Google Drive is not set up (an account and a root folder), so no Drive copies are made until it is. <a href="#drive">Set up Google Drive</a>
      </p>}
      {drive !== 'off' && driveState === 'error' && <p class="notice notice--attention" role="status" data-backup-drive-missing>
        Google Drive needs attention, so Drive copies may not be made. <a href="#drive">Check Google Drive</a>
      </p>}
    </div>
    <div><button class="btn btn--primary" type="submit" disabled={busy || !changed}>{busy ? 'Saving…' : 'Save backup schedule'}</button></div>
    {error && <p role="alert" class="field-error">{error}</p>}
    {confirmed && <p role="status">Backup schedule saved.</p>}
  </form>;
}
