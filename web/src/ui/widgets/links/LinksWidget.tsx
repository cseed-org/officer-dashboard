import { Sapling } from '../../brand/Sapling';
import { useEffect, useState } from 'preact/hooks';
import type { ClubSettings } from '../../../lib/contracts';
import { api } from '../../../lib/api/client';
import type { Loadable } from '../../../lib/api/useApi';
import { can } from '../../../lib/session';
import { refreshTimezone, timezoneSnapshot } from '../../../lib/timezone';
import { LinkIcon } from '../../components/LinkIcon';
import { isBrandIcon, isLinkIcon } from '../../../lib/linkIcons';
import WidgetCard, { WidgetEmpty, WidgetState } from '../shell/WidgetCard';
import type { WidgetProps } from '../registry';
import './links.css';

const domain = (url: string) => { try { const u = new URL(url); return (u.hostname.replace(/^www\./, '') + u.pathname).replace(/\/$/, ''); } catch { return url; } };

export default function LinksWidget({ me, size }: WidgetProps) {
  // The timezone gate already read the club settings for this page (and rereads them on focus);
  // fetch here only when that snapshot is missing.
  const cached = timezoneSnapshot().club;
  const [state, setState] = useState<Loadable<ClubSettings>>(cached ? { status: 'ready', data: cached } : { status: 'loading' });
  useEffect(() => {
    const changed = () => { const data = timezoneSnapshot().club; if (data) setState({ status: 'ready', data }); };
    window.addEventListener('cseed-timezone-snapshot', changed);
    return () => window.removeEventListener('cseed-timezone-snapshot', changed);
  }, []);
  useEffect(() => {
    if (cached) return;
    let live = true;
    api('clubSettingsGet').then(
      (data) => live && setState({ status: 'ready', data: timezoneSnapshot().club ?? data }),
      (error) => { const data = timezoneSnapshot().club; if (live) setState(data ? { status: 'ready', data } : { status: 'error', error }); },
    );
    return () => { live = false; };
  }, []);
  const canEditLinks = can(me, 'organization_settings');
  const layout = size === '2x1' ? 'row' : size === '2x2' ? 'grid' : 'list';
  const body = () => {
    if (state.status !== 'ready') return <WidgetState state={{ ...state, reload: () => void refreshTimezone().catch(() => {}) }} label="links" />;
    const s = state.data;
    const links = ([['website', 'C', 'Club website', s.websiteUrl, s.websiteIcon], ['notion', 'N', 'Notion', s.notionUrl, s.notionIcon], ['drive', 'D', 'Google Drive', s.driveUrl, s.driveIcon]] as const)
      .filter(([, , , url]) => url || canEditLinks);
    if (!links.length) return <WidgetEmpty icon="link" size={size}>No club links yet</WidgetEmpty>;
    return <ul class={`links links--${layout} club-links`}>
      {/* A brand's logo stands for a link that works. Until it has an address, it is the plain link icon. */}
      {links.map(([link, chip, label, url, icon]) => <li key={label}>
        <a class={`link-row${url ? '' : ' link-unset'}`} href={url || '/settings#club-links'} {...(url ? { target: '_blank', rel: 'noopener noreferrer' } : {})}>
          <span class="link-chip" aria-hidden="true"><LinkIcon link={link} icon={!url && isLinkIcon(icon) && isBrandIcon(icon) ? 'link' : icon}>{chip === 'C' ? <Sapling /> : chip}</LinkIcon></span>
          <span class="row-main"><span class="row-title">{label}<span class="visually-hidden">{url ? ' (opens in a new tab)' : ' (not set, add it in Settings)'}</span></span>
            {layout !== 'row' && <span class="row-meta" aria-hidden={url ? undefined : true}>{url ? domain(url) : layout === 'grid' ? 'Not set · add in Settings' : 'Add link'}</span>}</span>
          {!url && layout !== 'grid' && <span class="link-cue" aria-hidden="true">Not set</span>}
        </a>
      </li>)}
      {layout === 'grid' && canEditLinks && <li><a class="link-row link-unset" href="/settings#club-links"><span class="link-chip" aria-hidden="true">+</span><span class="row-main"><span class="row-title">Add a link</span><span class="row-meta">Organization settings</span></span></a></li>}
    </ul>;
  };
  return <WidgetCard id="links" me={me}>{body()}</WidgetCard>;
}
