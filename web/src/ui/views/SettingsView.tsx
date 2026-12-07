import { markGreetingSignedOut } from './home/browserGreeting';
import { ClubLinksPanel } from './ClubLinksPanel';
import { TimezonePanel } from './TimezonePanel';
import { TeamsPanel } from './TeamsPanel';
import { DiscordPanel, discordSummary } from './DiscordPanel';
import { h } from 'preact';
import { useState } from 'preact/hooks';
import { type Density, getDensity, getTheme, setDensity, setTheme, type ThemePref } from '../../lib/prefs';
import { can, clearCachedSession, initials, type CurrentUser } from '../../lib/session';
import { SettingsSection as Section } from '../components/SettingsSection';
import { AdvancedSettings } from '../pages/SetupPage';
import type { CalendarSettings, DiscordMessageSetting, LumaPlan, Team } from '../../lib/contracts';
import { StatRow } from '../components/StatRow';
import { fmtDate } from '../../lib/format';
import { href } from '../../lib/routes';
import { useApi } from '../../lib/api/useApi';
import { ErrorState, Loading } from '../components/states';
import { ProfileForm } from './ProfileForm';
import { CalendarInvitesPanel } from './CalendarInvitesPanel';
import { OfficerCalendarsPanel } from './OfficerCalendarsPanel';
import { AgentsPanel } from './AgentsPanel';
import { LumaSettingsPanel, lumaPlanLabel } from './events/luma/LumaSettingsPanel';
import { safeImageUrl } from '../../lib/url';
import { startTour } from '../tour/startTour';
import type { HelloMedia } from '../onboarding/WelcomeIntro';

type Replay = typeof import('../onboarding/ReplayIntro').ReplayIntro;

const THEMES: { key: ThemePref; label: string; sub: string }[] = [
  { key: 'light', label: 'Light', sub: 'the default' },
  { key: 'dark', label: 'Dark', sub: 'easier at night' },
  { key: 'system', label: 'System', sub: 'follow this device' },
];
const DENSITIES: { key: Density; label: string; sub: string }[] = [
  { key: 'comfortable', label: 'Comfortable', sub: 'more breathing room' },
  { key: 'compact', label: 'Compact', sub: 'more rows on screen' },
];

export default function SettingsView({ me, helloMedia }: { me: CurrentUser; helloMedia?: HelloMedia }) {
  // Advanced › Replay welcome intro (D-22): the intro's code loads only when asked for.
  const [replay, setReplay] = useState<Replay | null>(null);
  const [replayError, setReplayError] = useState(false);
  const openReplay = () => {
    if (replay) return;
    setReplayError(false);
    import('../onboarding/ReplayIntro').then(
      (m) => setReplay(() => m.ReplayIntro),
      () => setReplayError(true),
    );
  };
  const [theme, setThemeState] = useState<ThemePref>(getTheme);
  const [density, setDensityState] = useState<Density>(getDensity);
  // Section bodies mount when first opened, so the collapsed summaries load their own data;
  // once a panel is open, what it reports takes over.
  const [teamsLive, setTeams] = useState<Team[] | null>(null);
  const [calendarLive, setCalendar] = useState<CalendarSettings | null>(null);
  const teamList = useApi('subteamsList');
  const calendarState = useApi('calendarGet');
  const teams = teamsLive ?? teamList.data?.subteams ?? null;
  const calendar = calendarLive ?? calendarState.data ?? null;
  const discordManager = can(me, 'manage_connections');
  const [discordLive, setDiscord] = useState<DiscordMessageSetting[] | null>(null);
  const discordState = useApi('discordMessagesGet', {}, null, discordManager);
  const discord = discordLive ?? discordState.data?.messages ?? null;
  const [lumaLive, setLumaPlan] = useState<LumaPlan | null>(null);
  const lumaState = useApi('lumaSettingsGet', {}, null, discordManager);
  const lumaPlan = lumaLive ?? lumaState.data?.settings.plan ?? null;
  const profile = useApi('profileGet');
  const stats = useApi('meStats');
  const st = stats.status === 'ready' ? stats.data : null;
  const lastEvent = st?.lastEvent ?? null;
  const loading = stats.status === 'loading';
  const failed = stats.status === 'error';
  const retry = (
    <>
      Could not load.{' '}
      <button type="button" class="link-button" onClick={stats.reload}>
        Retry
      </button>
    </>
  );

  return (
    <div class="stack settings">
      <StatRow
        label="Your hosting stats"
        tiles={[
          { label: 'Events hosted', icon: 'ticket', hue: 'blue', value: st ? st.eventsHosted : '—', sub: failed ? retry : 'that you hosted', loading },
          { label: 'Attendees', icon: 'users', hue: 'violet', value: st ? st.attendees : '—', sub: failed ? retry : 'checked in at your events', loading },
          { label: 'Discord messages', icon: 'message', hue: 'teal', value: 'Coming soon', sub: 'sent in the club server' },
          lastEvent
            ? { label: 'Last event hosted', icon: 'calendar', hue: 'amber', value: lastEvent.name, sub: fmtDate(lastEvent.startsAt), href: href.event(lastEvent.id), plain: true, title: lastEvent.name }
            : { label: 'Last event hosted', icon: 'calendar', hue: 'amber', value: '—', sub: failed ? retry : 'You have not hosted an event yet', loading },
        ]}
      />

      <Section title="Your profile" id="profile" summary={me.name + (me.isOwner ? " · Owner" : " · Officer")} attention={profile.status === "error" ? "Profile unavailable" : undefined}>
        <div class="profile">
          {safeImageUrl(me.avatarUrl) ? <img class="avatar avatar--lg" src={safeImageUrl(me.avatarUrl)!} alt="" width={56} height={56} /> : <span class="avatar avatar--lg" aria-hidden="true">{initials(me.name)}</span>}
          <dl class="facts">
            <div>
              <dt>name</dt>
              <dd>{me.name}</dd>
            </div>
            <div>
              <dt>role</dt>
              <dd data-profile-role>{me.isOwner ? 'Owner' : 'Officer'}</dd>
            </div>
            <div>
              <dt>Discord id</dt>
              <dd class="mono">{me.discordId}</dd>
            </div>
          </dl>
        </div>
        {profile.status === 'loading' ? (
          <Loading rows={3} label="Loading your profile" />
        ) : profile.status === 'error' ? (
          <ErrorState error={profile.error} onRetry={profile.reload} />
        ) : (
          <ProfileForm data={profile.data} onSaved={profile.set} />
        )}
      </Section>

      <Section title="Appearance" id="appearance" summary={theme + " · " + density}>
        <fieldset class="fieldset">
          <legend>theme</legend>
          <div class="choice-row" data-setting="theme">
            {THEMES.map((t) => (
              <label class="choice" key={t.key}>
                <input
                  type="radio"
                  name="theme"
                  value={t.key}
                  checked={theme === t.key}
                  onChange={() => {
                    setTheme(t.key);
                    setThemeState(t.key);
                  }}
                />
                <span class="choice-title">{t.label}</span>
                <span class="choice-sub">{t.sub}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset class="fieldset">
          <legend>density</legend>
          <div class="choice-row" data-setting="density">
            {DENSITIES.map((d) => (
              <label class="choice" key={d.key}>
                <input
                  type="radio"
                  name="density"
                  value={d.key}
                  checked={density === d.key}
                  onChange={() => {
                    setDensity(d.key);
                    setDensityState(d.key);
                  }}
                />
                <span class="choice-title">{d.label}</span>
                <span class="choice-sub">{d.sub}</span>
              </label>
            ))}
          </div>
        </fieldset>
      </Section>

      <TimezonePanel me={me} />
      <Section title="Teams" id="teams" attention={!teams && teamList.status === "error" ? "Teams unavailable" : undefined} summary={teams ? `${teams.length} ${teams.length === 1 ? "team" : "teams"} · ${teams.reduce((n, t) => n + t.permissions.length, 0)} permission grants` : "Team membership and permissions"}>
        <p class="small muted">The teams officers belong to and what each team’s members may do. People with Manage teams add, rename and remove teams; removing a team moves its people, invites and events to one you choose.</p>
        <TeamsPanel me={me} onChange={setTeams} />
      </Section>
      <ClubLinksPanel me={me} />

      <Section title="Calendar" id="calendar" attention={!calendar && calendarState.status === "error" ? "Calendar settings unavailable" : undefined} summary={calendar?.mode === "calendar" ? `CSEED calendar - ${calendar.calendarState}` : calendar?.effectiveEmail ? `Invitations to ${calendar.effectiveEmail}` : "Calendar invitations"}>
        <CalendarInvitesPanel onState={setCalendar} />
      </Section>
      {can(me,'manage_connections') && calendar?.calendarModeAvailable && <Section title="Officer calendars" id="officer-calendars" summary="Delivery modes, calendar health and repair"><OfficerCalendarsPanel /></Section>}
      {discordManager && (
        <Section title="Discord" id="discord" attention={!discord && discordState.status === "error" ? "Discord settings unavailable" : undefined} summary={discord ? discordSummary(discord) : "Channel posts, direct messages and host alerts"}>
          <DiscordPanel onChange={setDiscord} />
        </Section>
      )}
      {can(me, 'manage_connections') && (
        <Section title="Luma" id="luma" summary={lumaPlan ? `${lumaPlanLabel(lumaPlan)} · integration` : 'Integration · plan, Plus API key and webhook'}>
          <LumaSettingsPanel onChange={(s) => setLumaPlan(s.plan)} />
        </Section>
      )}
      <AgentsPanel canManage={can(me, 'manage_connections')} />

      <AdvancedSettings me={me}>
        <div><a class="btn" href="/?tutorial=1" data-replay-tour onClick={(e) => { e.preventDefault(); startTour(); }}>Replay dashboard tour</a></div>

        <p class="field-hint">Watch the hello screen from your first sign-in again. It only plays: your account and setup stay as they are.</p>
        <div>
          <button type="button" class="btn" data-replay-intro onClick={openReplay}>
            Replay welcome intro
          </button>
        </div>
        {replayError && <p class="field-error" role="alert">The intro couldn’t load. Check your connection and try again.</p>}
        {replay && h(replay, { media: helloMedia, onClose: () => setReplay(null) })}
      </AdvancedSettings>

      {/* Outside every section: this is the app's only sign-out control, so it stays in view. */}
      <form
        id="session"
        class="settings-session"
        method="post"
        action="/auth/logout"
        onSubmit={() => {
          markGreetingSignedOut(me.id);
          clearCachedSession();
        }}
      >
        <button type="submit" class="btn btn--danger" data-sign-out>
          Sign out
        </button>
      </form>
    </div>
  );
}
