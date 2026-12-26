import type { Officer } from '../../../lib/contracts';
import { signInStatus } from '../../../lib/accessEmail';
import { AccessChip } from '../../settings/panels/AccessSyncPanel';
import type { Hue } from '../../../lib/colors';
import type { CurrentUser } from '../../../lib/session';
import { ContactLinks, PeopleChip, PersonCell, sortBy, type sortHeaders, type Sort } from '../../components/PeopleTable';
import { safeUrl } from '../../../lib/format';
import { Dash, type Column } from '../../components/kit';
import { teamNames } from '../../components/TeamPicker';

export const statusOf = (o: Officer): [string, Hue | null] =>
  o.former ? ['Former officer', null] : !o.active ? ['Deactivated', null] : o.onboarding === 'pending' ? ['Setting up', 'amber'] : !o.profileComplete ? ['Profile incomplete', 'amber'] : ['Active', 'green'];

const displayName = (o: Officer) => (o.preferredName && o.preferredName !== o.name.split(' ')[0] ? `${o.name} (${o.preferredName})` : o.name);

export type OfficerSort = 'name' | 'since';
/** "Fall 2026" → 2026.75 so terms sort in calendar order; anything else sorts as text. */
const termValue = (t: string | null) => {
  const m = /^(winter|spring|summer|fall|autumn)\s+(\d{4})$/i.exec(t?.trim() ?? '');
  if (!m) return t ?? null;
  return Number(m[2]) + ({ winter: 0, spring: 0.25, summer: 0.5, fall: 0.75, autumn: 0.75 } as Record<string, number>)[m[1]!.toLowerCase()]!;
};
export const sinceOf = (o: Officer) => termValue(o.startTerm);
export const sortOfficers = (rows: Officer[], sort: Sort<OfficerSort> | null) =>
  sortBy(rows, sort, (o, k) => (k === 'name' ? o.name : sinceOf(o)));

const officerEmail = (o: Officer) => o.schoolEmail || o.personalEmail;
const markOf = (o: Officer, me: CurrentUser) => (o.isOwner ? 'Owner' : o.id === me.id ? 'You' : null);
/** The line under the name, on phones only. */
const officerSummary = (o: Officer, me: CurrentUser) => [markOf(o, me), o.title, teamNames(o.subteams), o.active && !o.profileComplete ? statusOf(o)[0] : null].filter(Boolean).join(' · ');
const needsAccessChip = (o: Officer) => o.access && !['has_access', 'none', 'sync_off', 'no_email'].includes(o.access.state);

function DirectorySignIn({ o }: { o: Officer }) {
  const status = signInStatus(o.access, !!o.accessEmail);
  return (
    <span data-cell="sign-in" data-sign-in={status.kind} title={status.text}>
      {needsAccessChip(o) ? <AccessChip access={o.access} /> :
        !o.active ? <span class="muted">Access ended</span> :
        !o.accessEmail ? <PeopleChip hue="amber">No sign-in email</PeopleChip> :
        <span class="muted">{status.kind === 'on' ? 'Can sign in' : 'Managed by hand'}</span>}
    </span>
  );
}

export function officerColumns({ me, canManage, sortHeader, open }: {
  me: CurrentUser;
  canManage: boolean;
  sortHeader: ReturnType<typeof sortHeaders<OfficerSort>>;
  open: (id: string) => void;
}): Column<Officer>[] {
  return [
    { key: 'name', ...sortHeader('name', 'Name'), width: '22%', primary: true, title: displayName, render: (o) => (
      <span class="tidy-person-name">
        <PersonCell id={o.id} name={displayName(o)} avatarUrl={o.avatarUrl} sub={officerSummary(o, me)} onOpen={() => open(o.id)} />
        {markOf(o, me) && <span class="muted small">{markOf(o, me)}</span>}
      </span>
    ) },
    { key: 'title', label: 'Title', width: '13%', title: (o) => o.title ?? undefined, render: (o) => o.title || <Dash /> },
    { key: 'teams', label: 'Teams', width: '14%', hideUnder: 760, title: (o) => teamNames(o.subteams), render: (o) => <span data-cell="teams">{teamNames(o.subteams) || <Dash />}</span> },
    ...(canManage ? [
      { key: 'email', label: 'Email', width: '18%', hideUnder: 620 as const, title: (o: Officer) => officerEmail(o) || undefined, render: (o: Officer) => {
        const email = officerEmail(o);
        return email ? <a class="tt-email" href={'mailto:' + email}>{email}</a> : <span class="muted">No school email</span>;
      } },
      { key: 'sign-in', label: 'Sign-in', width: '146px', phone: 'status' as const, render: (o: Officer) => <DirectorySignIn o={o} /> },
    ] : []),
    { key: 'since', ...sortHeader('since', 'Since'), width: '9%', hideUnder: 1000, render: (o) => o.startTerm ?? <Dash /> },
    { key: 'contact', label: 'Contact', width: '12%', render: (o) => <ContactLinks email={officerEmail(o)} discordId={o.discordId} linkedin={safeUrl(o.linkedin)} /> },
  ];
}
