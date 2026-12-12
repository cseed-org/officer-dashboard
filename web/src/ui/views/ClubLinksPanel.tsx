import { useEffect, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import type { ClubSettings } from '../../lib/contracts';
import { errorMessage, ErrorState, Loading } from '../components/states';
import { useSettingsForm } from '../settings/form';

const LINKS = [['websiteUrl', 'Club website', 'Blank goes back to the club website.'], ['notionUrl', 'Notion', ''], ['driveUrl', 'Google Drive', '']] as const;
type Urls = Pick<ClubSettings, (typeof LINKS)[number][0]>;
const urls = ({ websiteUrl, notionUrl, driveUrl }: ClubSettings): Urls => ({ websiteUrl, notionUrl, driveUrl });

/** Settings > Club links: the Links card everyone has on Home. */
export function ClubLinksPanel() {
  const [saved, setSaved] = useState<Urls | null>(null);
  const [draft, setDraft] = useState<Urls | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const show = (c: ClubSettings) => { setSaved(urls(c)); setDraft(urls(c)); };
  const load = () => { setLoadError(null); api('clubSettingsGet').then(show, setLoadError); };
  useEffect(load, []);
  const dirty = !!saved && !!draft && LINKS.some(([k]) => saved[k] !== draft[k]);
  const { props } = useSettingsForm(dirty, busy);
  async function save(e: Event) {
    e.preventDefault(); if (!draft) return;
    setBusy(true); setError('');
    try {
      // Re-read unrelated club settings so editing links does not revert a timezone change.
      // The organization name is left out: the server keeps it, and a new install has none yet.
      const { orgName: _kept, ...latest } = await api('clubSettingsGet');
      show(await api('clubSettingsPut', { body: { ...latest, ...draft } }));
    } catch (e) { setError(errorMessage(e)); } finally { setBusy(false); }
  }
  if (loadError) return <ErrorState error={loadError} onRetry={load} />;
  if (!draft) return <Loading rows={3} label="Loading club links" />;
  return <form class="form" {...props} onSubmit={save}>
    {LINKS.map(([key, label, hint]) => <div class="field" key={key}>
      <label class="field-label" for={`link-${key}`}>{label}</label>
      <input id={`link-${key}`} class="input" type="url" placeholder="https://" value={draft[key]} maxLength={2048} disabled={busy} aria-describedby={hint ? `link-${key}-hint` : undefined} onInput={(e) => setDraft({ ...draft, [key]: e.currentTarget.value })} />
      {hint && <p class="field-hint" id={`link-${key}-hint`}>{hint}</p>}
    </div>)}
    {error && <p class="notice notice--negative" role="alert">{error}</p>}
  </form>;
}
