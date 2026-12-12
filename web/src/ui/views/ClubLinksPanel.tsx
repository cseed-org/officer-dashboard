import { useEffect, useRef, useState } from 'preact/hooks';
import type { ClubLinkName } from '../../core/constants';
import { api } from '../../lib/api/client';
import type { ClubLinkIcon, ClubSettings } from '../../lib/contracts';
import { unreadable } from '../../lib/pictures';
import { refreshTimezone } from '../../lib/timezone';
import { Sapling } from '../brand/Sapling';
import { errorMessage, ErrorState, Loading } from '../components/states';
import { useSettingsForm } from '../settings/form';
import { type IconChoice, LinkIconPicker } from './LinkIconPicker';

const LINKS = [
  { link: 'website', name: 'Club website', hint: 'Blank goes back to the club website.', usual: <Sapling /> },
  { link: 'notion', name: 'Notion', hint: '', usual: 'N' },
  { link: 'drive', name: 'Google Drive', hint: '', usual: 'D' },
] as const;
type Draft = Record<ClubLinkName, { url: string; icon: IconChoice }>;
const read = (c: ClubSettings): Draft => ({
  website: { url: c.websiteUrl, icon: c.websiteIcon },
  notion: { url: c.notionUrl, icon: c.notionIcon },
  drive: { url: c.driveUrl, icon: c.driveIcon },
});

/** Settings > Club links: the Links card everyone has on Home. */
export function ClubLinksPanel() {
  const [saved, setSaved] = useState<Draft | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [error, setError] = useState('');
  const [unread, setUnread] = useState<Partial<Record<ClubLinkName, string>>>({});
  const [busy, setBusy] = useState(false);
  const failed = useRef<HTMLParagraphElement>(null);
  const show = (c: ClubSettings) => { setSaved(read(c)); setDraft(read(c)); };
  const load = () => { setLoadError(null); api('clubSettingsGet').then(show, setLoadError); };
  useEffect(load, []);
  useEffect(() => { if (error) failed.current?.scrollIntoView({ block: 'nearest' }); }, [error]);
  const changed = (link: ClubLinkName, key: 'url' | 'icon') => saved![link][key] !== draft![link][key];
  const dirty = !!saved && !!draft && LINKS.some(({ link }) => changed(link, 'url') || changed(link, 'icon'));
  const { props } = useSettingsForm(dirty, busy);
  const set = (link: ClubLinkName, part: Partial<Draft[ClubLinkName]>) => setDraft((d) => d && { ...d, [link]: { ...d[link], ...part } });
  async function save(e: Event) {
    e.preventDefault(); if (!draft) return;
    setBusy(true); setError('');
    let at = '';
    try {
      // Re-read unrelated club settings so editing links does not revert a timezone change.
      // The organization name is left out: the server keeps it, and a new install has none yet.
      const { location, clubTimezone } = await api('clubSettingsGet');
      const icons = Object.fromEntries(LINKS.filter(({ link }) => changed(link, 'icon') && !(draft[link].icon instanceof File)).map(({ link }) => [`${link}Icon`, draft[link].icon as ClubLinkIcon]));
      let now = await api('clubSettingsPut', { body: { location, clubTimezone, websiteUrl: draft.website.url, notionUrl: draft.notion.url, driveUrl: draft.drive.url, ...icons } });
      setSaved(read(now));
      for (const { link, name } of LINKS) {
        const { icon } = draft[link];
        if (!(icon instanceof File)) continue;
        // If this fails the rest is saved and the picture stays chosen, for another try.
        at = `The icon for ${name} wasn’t saved. `;
        const body = new FormData();
        body.set('file', icon);
        now = await api('linkIconPut', { params: { link }, body });
        setSaved(read(now));
        set(link, { icon: read(now)[link].icon });
      }
      show(now);
    } catch (e) { setError(at + errorMessage(e)); } finally { setBusy(false); }
    // Home's card reads the club settings kept with the time zone.
    void refreshTimezone().catch(() => {});
  }
  if (loadError) return <ErrorState error={loadError} onRetry={load} />;
  if (!draft) return <Loading rows={3} label="Loading club links" />;
  return <form class="form" {...props} onSubmit={save}>
    {LINKS.map(({ link, name, hint, usual }) => {
      const id = `link-${link}Url`;
      return <div class="field" key={link}>
        <label class="field-label" for={id}>{name}</label>
        <div class="lip-row">
          <LinkIconPicker link={link} name={name} value={draft[link].icon} usual={usual} disabled={busy} 
            onChange={(icon) => { set(link, { icon }); setUnread((u) => ({ ...u, [link]: undefined })); }}
            onUnread={(file) => setUnread((u) => ({ ...u, [link]: unreadable(file) }))} />
          <input id={id} class="input" type="url" placeholder="https://" value={draft[link].url} maxLength={2048} disabled={busy} aria-describedby={hint ? `${id}-hint` : undefined} onInput={(e) => set(link, { url: e.currentTarget.value })} />
        </div>
        {unread[link] && <p class="field-error" role="alert">{unread[link]}</p>}
        {hint && <p class="field-hint" id={`${id}-hint`}>{hint}</p>}
      </div>;
    })}
    {error && <p class="notice notice--negative" role="alert" ref={failed}>{error}</p>}
  </form>;
}
