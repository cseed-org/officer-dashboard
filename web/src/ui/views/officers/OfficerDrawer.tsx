import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { Officer, Team } from '../../../lib/contracts';
import type { CurrentUser } from '../../../lib/session';
import { ActivityList, PersonDrawer, useCopied, type PersonTab } from '../../components/PersonDrawer';
import { PeopleChip } from '../../components/PeopleTable';
import { safeUrl } from '../../../lib/format';
import type { Ask } from '../../components/ask';
import { Icon } from '../../components/Icon';
import { ErrorState, Loading } from '../../components/states';
import { teamNames } from '../../components/TeamPicker';
import { statusOf } from './columns';
import { type SignInIssue, signInIssueText } from './SignInIssues';
import { useOfficerEdit } from './useOfficerEdit';
import { OfficerOverview } from './OfficerOverview';
import { manageRights, OfficerManage } from './OfficerManage';

export function OfficerDrawer({
  officer,
  me,
  subteams,
  onClose,
  onChanged,
  ask,
  onEditMine,
  syncOn,
  syncPhase,
  issues,
}: {
  officer: Officer | null;
  /** What the sign-in notice says about this person, in full. */
  issues: SignInIssue[];
  me: CurrentUser;
  subteams: Team[];
  onClose: () => void;
  onChanged: () => void;
  ask: Ask;
  onEditMine: () => void;
  syncOn: boolean;
  syncPhase: 'off' | 'paused' | 'not_started' | 'held' | 'running';
}) {
  const activityState = useApi('officerActivity', { params: { id: officer?.id ?? '' } }, null, !!officer);
  const { data: activity, error: activityError, reload: reloadActivity } = activityState;
  const [copied, copyText] = useCopied();
  const edit = useOfficerEdit(officer, { syncOn, syncPhase, ask, onChanged });
  // Someone without Edit officers gets nobody's phone in the list: their own comes from their profile.
  const [ownPhone, setOwnPhone] = useState<string | null>();
  const needsOwnPhone = officer && officer.id === me.id && officer.phone === undefined ? officer : null;
  useEffect(() => {
    if (!needsOwnPhone) return;
    const ctrl = new AbortController();
    api('profileGet', { signal: ctrl.signal }).then(
      (r) => !ctrl.signal.aborted && setOwnPhone(r.profile?.phone ?? null),
      () => {}, // My profile shows it, and says when it can't
    );
    return () => ctrl.abort();
  }, [needsOwnPhone]);

  const o = officer;
  if (!o) return <PersonDrawer open={false} onClose={onClose} personKey="" name="" tabs={[]} />;
  const { self, ownerLocked, canEditTeam, hasManage } = manageRights(o, me);
  const email = o.schoolEmail || o.personalEmail;
  const [statusText, statusHue] = statusOf(o);
  const linkedin = safeUrl(o.linkedin);
  const issueNotice = (where: string) => issues.length > 0 && (
    <div class="notice notice--attention officer-sign-in-notice" data-sign-in-issue>
      <Icon name="flag" size={16} />
      <div>
        {issues.map((issue) => {
          const { problem, fix } = signInIssueText(issue, where);
          return <p key={issue.kind}>{problem} {canEditTeam && self && !me.isOwner ? 'Ask another admin to change it.' : canEditTeam ? fix : ownerLocked ? 'Only an owner can change it.' : 'Someone with the “Edit officers” permission can change it.'}</p>;
        })}
      </div>
    </div>
  );
  const num = (n: number | undefined) => (activity ? n : activityError ? '—' : '…');
  type Tab = 'overview' | 'activity' | 'manage';
  const tabs: PersonTab<Tab>[] = [
    {
      key: 'overview',
      label: 'Overview',
      render: () => (
        <OfficerOverview officer={o} subteams={subteams} self={self} ownerLocked={ownerLocked} ownPhone={ownPhone} activity={activityState}>
          {issueNotice('under Manage')}
        </OfficerOverview>
      ),
    },
    {
      key: 'activity',
      label: 'Activity',
      render: () => (activity ? <ActivityList items={activity.items} /> : activityError ? <ErrorState error={activityError} onRetry={reloadActivity} /> : <Loading rows={4} label="Loading activity" />),
    },
    ...(hasManage
      ? [
          {
            key: 'manage' as const,
            label: 'Manage',
            render: () => (
              <OfficerManage officer={o} me={me} subteams={subteams} edit={edit} activity={activityState} syncOn={syncOn} ask={ask} onChanged={onChanged}>
                {issueNotice('below')}
              </OfficerManage>
            ),
          },
        ]
      : []),
  ];

  return (
    <PersonDrawer
      open
      compact
      dirty={edit.dirty}
      saving={edit.busy}
      onClose={onClose}
      id="profile"
      personKey={o.id}
      name={o.name}
      avatarUrl={o.avatarUrl}
      eyebrow={o.active ? 'officer' : 'ex-officer'}
      subtitle={[o.title, teamNames(o.subteams), o.pronouns].filter(Boolean).join(' · ') || 'No profile yet'}
      chips={
        <>
          {o.isOwner && <PeopleChip ghost>Owner</PeopleChip>}
          <PeopleChip hue={statusHue}>{statusText}</PeopleChip>
        </>
      }
      actions={[
        ...(email ? [{ label: 'Email', icon: 'mail' as const, href: `mailto:${email}`, primary: true }] : []),
        { label: copied === 'discord' ? 'Copied ✓' : 'Copy Discord ID', icon: 'message' as const, onClick: () => copyText('discord', o.discordId), data: 'copy-discord' },
        ...(linkedin ? [{ label: 'LinkedIn', icon: 'link' as const, href: linkedin, external: true }] : []),
        ...(self ? [{ label: 'Edit my profile', icon: 'pen' as const, onClick: onEditMine, data: 'edit-own' }] : []),
      ]}
      stats={[
        { label: 'Events hosted', value: num(activity?.stats.eventsHosted) },
        { label: 'Open design requests', value: num(activity?.stats.openDesign) },
        { label: 'Open purchases', value: num(activity?.stats.openPurchases) },
      ]}
      tabs={tabs}
    />
  );
}
