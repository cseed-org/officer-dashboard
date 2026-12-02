import { markGreetingSignedOut } from './home/browserGreeting';
import { ClubLinksPanel } from './ClubLinksPanel';
import { TimezonePanel } from './TimezonePanel';
import { TeamsPanel } from './TeamsPanel';
import { DiscordPanel } from './DiscordPanel';
import { h } from 'preact';
import { useState } from 'preact/hooks';
import { type Density, getDensity, getTheme, setDensity, setTheme, type ThemePref } from '../../lib/prefs';
import { can, clearCachedSession, initials, type CurrentUser } from '../../lib/session';
import { Section } from '../components/kit';
import { StatRow } from '../components/StatRow';
import { fmtDate } from '../../lib/format';
import { href } from '../../lib/routes';
import { useApi } from '../../lib/api/useApi';
import { ErrorState, Loading } from '../components/states';
import { ProfileForm } from './ProfileForm';
import { CalendarPanel } from './CalendarPanel';
import { AgentsPanel } from './AgentsPanel';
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

      <p class="settings-group">Account</p>
      <Section title="your profile" id="profile">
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
              <dt>title</dt>
              <dd>{me.title ?? '—'}</dd>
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

      <p class="settings-group">Preferences</p>
      <Section title="appearance" id="appearance">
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

      <TimezonePanel me={me} between={<p class="settings-group">Club</p>} />
      <Section title="Teams" id="teams">
        <p class="small muted">The teams officers belong to and what each team’s members may do. People with Manage teams add, rename and remove teams; removing a team moves its people, invites and events to one you choose.</p>
        <TeamsPanel me={me} />
      </Section>
      <ClubLinksPanel me={me} />

      <p class="settings-group">Calendar &amp; dashboard</p>
      <Section title="calendar" id="calendar">
        <CalendarPanel next="/settings" removable />
      </Section>
      {can(me, 'manage_connections') && (
        <Section title="Discord" id="discord">
          <DiscordPanel />
        </Section>
      )}
      {me.isOwner && (
        <Section title="Connections" id="connections">
          <p>Replace the Discord bot token, the notification webhook and the Google keys the dashboard uses.</p>
          <a class="btn" href="/setup#connections" data-open-connections>Manage connections</a>
        </Section>
      )}
      {can(me, 'manage_connections') && (
        <Section title="Integration setup" id="integrations">
          <p>Connect Google accounts and check host configuration on the Setup page.</p>
          <a class="btn" href="/setup">Open Setup</a>
        </Section>
      )}

      <p class="settings-group">AI agents</p>
      <AgentsPanel />

      <Section title="dashboard" id="dashboard">
        <div><a class="btn" href="/?tutorial=1" data-replay-tour onClick={(e) => { e.preventDefault(); startTour(); }}>Replay dashboard tour</a></div>
      </Section>

      <p class="settings-group">Advanced</p>
      <Section title="welcome intro" id="advanced">
        <p class="field-hint">Watch the hello screen from your first sign-in again. It only plays: your account and setup stay as they are.</p>
        <div>
          <button type="button" class="btn" data-replay-intro onClick={openReplay}>
            Replay welcome intro
          </button>
        </div>
        {replayError && <p class="field-error" role="alert">The intro couldn’t load. Check your connection and try again.</p>}
        {replay && h(replay, { media: helloMedia, onClose: () => setReplay(null) })}
      </Section>

      <Section title="session" id="session">
        <form
          method="post"
          action="/auth/logout"
          onSubmit={() => {
            markGreetingSignedOut(me.id);
            clearCachedSession();
          }}
        >
          <button type="submit" class="btn btn--danger" data-sign-out>
            sign out
          </button>
        </form>
      </Section>
    </div>
  );
}
