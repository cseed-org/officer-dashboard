import { useEffect, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import type { ClubSettings, CurrentUser } from '../../lib/contracts';
import { can } from '../../lib/session';
import { SettingsSection as Section } from '../components/SettingsSection';

const linkCount = (n: number) => `${n} club ${n === 1 ? 'link' : 'links'}`;

export function ClubLinksPanel({ me }: { me: CurrentUser }) {
  const [settings, setSettings] = useState<ClubSettings | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState('');
  const load = () => { setError(''); api('clubSettingsGet').then(setSettings, e => setError(e.message)); };
  useEffect(load, []);
  async function save(e: Event) {
    e.preventDefault(); if (!settings) return;
    setBusy(true); setError(''); setNote('');
    try {
      // Re-read unrelated club settings so editing links does not revert a timezone change.
      // The organization name is left out: the server keeps it, and a new install has none yet.
      const { orgName: _kept, ...latest } = await api('clubSettingsGet');
      setSettings(await api('clubSettingsPut', { body: { ...latest, websiteUrl: settings.websiteUrl, notionUrl: settings.notionUrl, driveUrl: settings.driveUrl } }));
      setNote('Club links saved.');
    } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
  }
  return <Section title="Club links" id="club-links" summary={settings ? linkCount([settings.websiteUrl, settings.notionUrl, settings.driveUrl].filter(Boolean).length) : "Shared links"} attention={error ? "Could not load or save links" : undefined}>
    <p class="small muted">Shared on everyone’s Links widget. People with the Organization settings permission manage these URLs. Leave Notion or Google Drive blank to remove its link; a blank website restores the club website.</p>
    {error && <p role="alert">{error} <button class="btn" onClick={load}>Retry</button></p>}
    {settings && (can(me, 'organization_settings') ? <form class="form" onSubmit={save}>
      {([['websiteUrl', 'Club website'], ['notionUrl', 'Notion'], ['driveUrl', 'Google Drive']] as const).map(([key, label]) => <label class="field" key={key}>{label}<input class="input" type="url" placeholder="https://… (optional)" value={settings[key]} maxLength={2048} disabled={busy} onInput={e => setSettings({ ...settings, [key]: e.currentTarget.value })} /></label>)}
      <button class="btn" disabled={busy}>{busy ? 'Saving…' : 'Save club links'}</button><p role="status">{note}</p>
    </form> : <p>Ask someone with the Organization settings permission to add or update a club link.</p>)}
  </Section>;
}
