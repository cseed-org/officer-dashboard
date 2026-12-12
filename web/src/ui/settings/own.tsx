/** The panels everyone has that lived in the old Settings page itself: Profile, Theme and spacing, Tour and intro. */
import { useEffect, useState } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import { fmtDate } from '../../lib/format';
import { type Density, getDensity, getTheme, setDensity, setTheme, type ThemePref } from '../../lib/prefs';
import { href } from '../../lib/routes';
import { initials, type CurrentUser } from '../../lib/session';
import { safeImageUrl } from '../../lib/url';
import { ErrorState, Loading } from '../components/states';
import { startTour } from '../tour/startTour';
import { ProfileForm } from '../views/ProfileForm';
import { PanelHeading, SettingRow } from './parts';

export function ProfilePanel({ me }: { me: CurrentUser }) {
  const profile = useApi('profileGet');
  const data = profile.status === 'ready' ? profile.data : null;
  const teams = data?.profile?.subteams.length ? data.profile.subteams : (data?.defaultSubteams ?? []);
  const photo = safeImageUrl(me.avatarUrl);
  return (
    <>
      <div class="sme" data-profile-me>
        {photo ? <img class="avatar" src={photo} alt="" width={48} height={48} /> : <span class="avatar" aria-hidden="true">{initials(me.name)}</span>}
        <div>
          <b>{me.name}</b>
          <span id="profile-teams">
            <span data-profile-role>{me.isOwner ? 'Owner' : 'Officer'}</span>
            {data?.profile?.title && ` · ${data.profile.title}`}
            {teams.length > 0 && ` · ${teams.map((t) => t.name).join(', ')}`}
          </span>
        </div>
      </div>
      <HostingStats />
      {profile.status === 'loading' ? (
        <Loading rows={5} label="Loading your profile" />
      ) : profile.status === 'error' ? (
        <ErrorState error={profile.error} onRetry={profile.reload} />
      ) : (
        <ProfileForm data={profile.data} onSaved={profile.set} />
      )}
      <PanelHeading>Set for you</PanelHeading>
      {data?.profile?.startTerm && <SettingRow title="Start term" sub="Set when you joined. Someone who can edit officers can change it." data-start-term><span>{data.profile.startTerm}</span></SettingRow>}
      <SettingRow title="Discord ID" sub="Your name and Discord come from your account."><span class="mono">{me.discordId}</span></SettingRow>
    </>
  );
}

function HostingStats() {
  const stats = useApi('meStats');
  if (stats.status === 'error')
    return (
      <p class="sstat" data-hosting-stats>
        <span>
          Could not load your hosting figures.{' '}
          <button type="button" class="linkish" onClick={stats.reload}>Retry</button>
        </span>
      </p>
    );
  const st = stats.status === 'ready' ? stats.data : null;
  const last = st?.lastEvent;
  return (
    <p class="sstat" id="hosting-stats" data-hosting-stats aria-busy={!st}>
      <span><b>{st ? st.eventsHosted : '–'}</b> {st?.eventsHosted === 1 ? 'event hosted' : 'events hosted'}</span>
      <span title="Checked in at your events"><b>{st ? st.attendees : '–'}</b> {st?.attendees === 1 ? 'check-in' : 'check-ins'}</span>
      {last ? (
        <span>Last hosted <a href={href.event(last.id)}>{last.name}</a>, {fmtDate(last.startsAt)}</span>
      ) : (
        st && <span>You have not hosted an event yet</span>
      )}
      <span>Discord messages: coming soon</span>
    </p>
  );
}

const THEMES: [ThemePref, string][] = [['light', 'Light'], ['dark', 'Dark'], ['system', 'Same as this device']];
const DENSITIES: [Density, string, string][] = [['comfortable', 'Comfortable', 'More room between rows.'], ['compact', 'Compact', 'More rows on the screen.']];

export function AppearancePanel() {
  const [theme, setThemeState] = useState<ThemePref>(getTheme);
  const [density, setDensityState] = useState<Density>(getDensity);
  return (
    <>
      <fieldset class="fieldset">
        <legend>Theme</legend>
        <div class="sthemes" data-setting="theme">
          {THEMES.map(([key, label]) => (
            <label class="sth-row" key={key}>
              <input type="radio" name="theme" value={key} checked={theme === key} onChange={() => { setTheme(key); setThemeState(key); }} />
              <span class={`sth sth--${key}`} aria-hidden="true"><i /><i /><i /></span>
              <span class="sth-l">{label}</span>
            </label>
          ))}
        </div>
      </fieldset>
      <fieldset class="fieldset">
        <legend>Spacing</legend>
        <div class="choice-row" data-setting="density">
          {DENSITIES.map(([key, label, sub]) => (
            <label class="choice" key={key}>
              <input type="radio" name="density" value={key} checked={density === key} onChange={() => { setDensity(key); setDensityState(key); }} />
              <span class="choice-title">{label}</span>
              <span class="choice-sub">{sub}</span>
            </label>
          ))}
        </div>
      </fieldset>
    </>
  );
}

export function TourPanel({ onReplayIntro, onLeave }: { onReplayIntro: () => Promise<void>; onLeave: (go: () => void) => void }) {
  const [failed, setFailed] = useState(false);
  const replay = () => {
    setFailed(false);
    onReplayIntro().catch(() => setFailed(true));
  };
  // The intro's code is fetched here, so Play starts it at once.
  useEffect(() => {
    void import('../onboarding/ReplayIntro').catch(() => {});
  }, []);
  return (
    <>
      <SettingRow title="Dashboard tour" sub="A short walk through the side menu and your home page.">
        <button type="button" class="btn" aria-label="Replay dashboard tour" data-replay-tour onClick={() => onLeave(startTour)}>Play</button>
      </SettingRow>
      <SettingRow title="Welcome intro" sub="The hello screen from your first sign-in.">
        <button type="button" class="btn" aria-label="Replay welcome intro" data-replay-intro onClick={replay}>Play</button>
      </SettingRow>
      {failed && <p class="field-error" role="alert">The intro couldn’t load. Check your connection and try again.</p>}
    </>
  );
}
