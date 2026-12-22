import type { Attention } from '../../lib/advancedAttention';
import type { useApi } from '../../lib/api/useApi';
import { can, type CurrentUser } from '../../lib/session';
import type { PanelId } from '../../lib/settingsPanels';
import { SignInListPanel } from '../views/AccessSyncPanel';
import AdminTokensView from '../views/AdminTokensView';
import AdminUsersView from '../views/AdminUsersView';
import { AgentsPanel } from '../views/AgentsPanel';
import AuditLog from '../views/AuditLog';
import { CalendarInvitesPanel } from '../views/CalendarInvitesPanel';
import { ClubLinksPanel } from '../views/ClubLinksPanel';
import { DiscordPanel } from '../views/DiscordPanel';
import { LumaSettingsPanel } from '../views/events/luma/LumaSettingsPanel';
import { OfficerCalendarsPanel } from '../views/OfficerCalendarsPanel';
import { TeamsPanel } from '../views/TeamsPanel';
import { ClubDetailsPanel, TimezonePanel } from '../views/TimezonePanel';
import { WelcomePicturesPanel } from '../views/WelcomePicturesPanel';
import { BackupsSettings, ConnectionsSettings, GoogleAccountsSettings, InstallStepsSettings } from './install';
import { AppearancePanel, ProfilePanel, TourPanel } from './own';

interface Props {
  id: PanelId;
  me: CurrentUser;
  status: ReturnType<typeof useApi<'setupStatus'>>;
  sync: ReturnType<typeof useApi<'accessSyncStatus'>>;
  attention: Attention;
  onReplayIntro: () => Promise<void>;
  /** Close Settings (unless something isn't saved), then do this. */
  onLeave: (go: () => void) => void;
}

/** The open panel. Who has which is settingsPanels.ts's business; this only draws it. */
export function SettingsPanelBody({ id, me, status, sync, attention, onReplayIntro, onLeave }: Props) {
  switch (id) {
    case 'profile': return <ProfilePanel me={me} />;
    case 'time-zone': return <TimezonePanel />;
    case 'agents': return <AgentsPanel />;
    case 'tour': return <TourPanel onReplayIntro={onReplayIntro} onLeave={onLeave} />;
    case 'appearance': return <AppearancePanel />;
    case 'calendar': return <CalendarInvitesPanel />;
    case 'organization': return <ClubDetailsPanel />;
    case 'teams': return <TeamsPanel me={me} />;
    case 'club-links': return <ClubLinksPanel />;
    case 'welcome-pictures': return <WelcomePicturesPanel />;
    case 'discord': return <DiscordPanel />;
    case 'luma': return <LumaSettingsPanel isOwner={me.isOwner} />;
    case 'officer-calendars': return <OfficerCalendarsPanel />;
    case 'accounts': return <AdminUsersView me={me} />;
    // The sync's install step changes with it, for someone who has both panels.
    case 'sign-in-list': return <SignInListPanel isOwner={me.isOwner} sync={sync} onChanged={() => can(me, 'manage_connections') && status.reload()} />;
    case 'service-tokens': return <AdminTokensView />;
    case 'audit-log': return <AuditLog />;
    case 'connections': return <ConnectionsSettings me={me} status={status} sync={sync} attention={attention} />;
    case 'google-accounts': return <GoogleAccountsSettings status={status} />;
    case 'backups': return <BackupsSettings status={status} />;
    case 'install-steps': return <InstallStepsSettings status={status} sync={sync} />;
  }
}
