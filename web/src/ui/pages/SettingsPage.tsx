import { AdvancedSettings } from './SetupPage';
import SettingsView from '../views/SettingsView';
import { Gate } from '../shell/Gate';
import type { HelloMedia } from '../onboarding/WelcomeIntro';

/**
 * While organization setup is unfinished the owner may stay on /settings (lib/session.ts), and
 * only Advanced shows, pinned open: the Google accounts and install steps, linking back.
 * `helloMedia`: the hello screen's video and poster, for Advanced › Replay welcome intro (settings.astro). */
export default function SettingsPage({ helloMedia }: { helloMedia?: HelloMedia }) {
  return <Gate label="settings">{(me) => me.isOwner && me.orgSetupRequired ? <AdvancedSettings me={me} pinned /> : <SettingsView me={me} helloMedia={helloMedia} />}</Gate>;
}
