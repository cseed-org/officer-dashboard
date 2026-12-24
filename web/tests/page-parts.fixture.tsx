/** Page parts on their own, for tests/page-parts.spec.ts. */
import { render, type ComponentType } from 'preact';
import { useState } from 'preact/hooks';
import type { OrgInvitee } from '../src/lib/contracts';
import type { ProfileSection } from '../src/ui/views/ProfileForm';
import { BuilderHome } from '../src/ui/portal/Builder';
import { JoinPage } from '../src/ui/portal/Join';
import { MentorHome } from '../src/ui/portal/Mentor';
import { AgendaView } from '../src/ui/views/calendar/AgendaView';
import { InviteesField } from '../src/ui/views/calendar/InviteesField';
import { CalendarInvitesPanel } from '../src/ui/views/CalendarInvitesPanel';
import { Growth } from '../src/ui/views/analytics/Growth';
import AuditLog from '../src/ui/views/AuditLog';
import { ProfileForm } from '../src/ui/views/ProfileForm';
import { TeamsPanel } from '../src/ui/views/TeamsPanel';
import '../src/styles/tokens.css';
import '../src/styles/base.css';
import '../src/styles/components.css';
import '../src/styles/tidy.css';
import '../src/styles/calendar.css';
import '../src/styles/org-calendar.css';
import '../src/styles/settings.css';
import '../src/styles/buildspace.css';
import '../src/styles/portal.css';

function Invitees() {
  const [invitees, setInvitees] = useState<OrgInvitee[]>([{ kind: 'user', ref: 'u-2' }]);
  const [email, setEmail] = useState('');
  return <InviteesField id="who" invitees={invitees} onChange={setInvitees} emailError={null} onEmailError={() => {}} pendingEmail={email} onPendingEmail={setEmail} />;
}
function Stages(props: any) {
  const [section, setSection] = useState<ProfileSection>('role');
  return <><p data-stage>{section}</p><ProfileForm {...props} section={section} onSection={setSection} /></>;
}
const Agenda = (props: any) => <AgendaView onOpen={() => {}} onStep={() => {}} onDay={() => {}} selected={null} {...props} />;
const Members = ({ me }: any) => <Growth d={{ members: 0 } as never} me={me} search={new URLSearchParams()} />;
const Builder = (props: any) => <BuilderHome refreshMe={() => {}} {...props} />;

const parts: Record<string, ComponentType<any>> = { Invitees, Stages, Agenda, Members, Builder, Mentor: MentorHome, Join: JoinPage, Address: CalendarInvitesPanel, Audit: AuditLog, Teams: TeamsPanel };
export const mount = (name: string, props: Record<string, unknown>) => {
  const Part = parts[name]!;
  render(<main id="main" tabIndex={-1}><Part {...props} /></main>, document.getElementById('fixture')!);
};
