/** Page parts on their own, for tests/page-parts.spec.ts. */
import { render, type ComponentType } from 'preact';
import { useState } from 'preact/hooks';
import type { OrgInvitee } from '../src/lib/contracts';
import type { ProfileSection } from '../src/ui/views/ProfileForm';
import { BuilderHome } from '../src/ui/portal/Builder';
import { JoinPage } from '../src/ui/portal/Join';
import { MentorHome } from '../src/ui/portal/Mentor';
import { MemberPicker } from '../src/ui/views/buildspace/Forms';
import { Nothing } from '../src/ui/views/buildspace/Nothing';
import { AgendaView } from '../src/ui/views/calendar/AgendaView';
import CalendarView from '../src/ui/views/calendar/CalendarView';
import { InviteesField } from '../src/ui/views/calendar/InviteesField';
import { CalendarInvitesPanel } from '../src/ui/settings/panels/CalendarInvitesPanel';
import { Growth } from '../src/ui/views/analytics/Growth';
import AuditLog from '../src/ui/settings/panels/AuditLog';
import { ProfileForm } from '../src/ui/views/ProfileForm';
import { TeamsPanel } from '../src/ui/settings/panels/TeamsPanel';
import { CalendarChip } from '../src/ui/widgets/calendar/CalendarChip';
import '../src/styles/tokens.css';
import '../src/styles/base.css';
import '../src/styles/components.css';
import '../src/styles/tidy.css';
import '../src/styles/calendar.css';
import '../src/styles/org-calendar.css';
import '../src/styles/settings.css';
import '../src/styles/buildspace.css';
import '../src/styles/portal.css';
import '../src/ui/widgets/calendar/calendar.css';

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

/** Its form counts how often it was sent. */
function Picker() {
  const [sent, setSent] = useState(0);
  return <form data-sent={sent} onSubmit={(e) => { e.preventDefault(); setSent((n) => n + 1); }}><MemberPicker initial={null} /><button>Save</button></form>;
}
const Chip = (props: any) => <div style="height:3000px"><CalendarChip index={0} {...props} /><button type="button">After</button></div>;

const parts: Record<string, ComponentType<any>> = { Invitees, Stages, Agenda, Members, Builder, Mentor: MentorHome, Join: JoinPage, Address: CalendarInvitesPanel, Audit: AuditLog, Teams: TeamsPanel, Calendar: CalendarView, Picker, Chip, Nothing };
export const mount = (name: string, props: Record<string, unknown>) => {
  const Part = parts[name]!;
  render(<main id="main" tabIndex={-1}><Part {...props} /></main>, document.getElementById('fixture')!);
};
