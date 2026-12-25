import type { ComponentChildren } from 'preact';
import type { useApi } from '../../../lib/api/useApi';
import type { Officer, Team } from '../../../lib/contracts';
import { signInStatus, signInUsesText } from '../../../lib/accessEmail';
import { TEAM_PERMISSIONS, TEAM_PERMISSION_KEYS } from '../../../lib/teamPermissions';
import { ActivityList, PersonFacts, PersonSection } from '../../components/PersonDrawer';
import { fmtDateTime, safeUrl } from '../../../lib/format';
import { Dash } from '../../components/kit';
import { ErrorState, Loading } from '../../components/states';
import { teamNames } from '../../components/TeamPicker';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const birthday = (md: string | null) => {
  if (!md) return '—';
  const [m, d] = md.split('-');
  return `${MONTHS[+m! - 1]} ${+d!}`;
};

export function OfficerOverview({ officer: o, subteams, self, ownerLocked, ownPhone, activity: { data: activity, error: activityError, reload: reloadActivity }, children }: {
  officer: Officer;
  subteams: Team[];
  self: boolean;
  ownerLocked: boolean;
  /** Undefined until it is known. */
  ownPhone: string | null | undefined;
  activity: ReturnType<typeof useApi<'officerActivity'>>;
  /** What is wrong with their sign-in. */
  children: ComponentChildren;
}) {
  const linkedin = safeUrl(o.linkedin);
  return (
    <div class="stack" data-officer-profile={o.id}>
      {children}
      {!o.profileComplete && !o.former && <p class="notice">{o.onboarding === 'pending' ? `${o.name} is still going through setup.` : `${o.name} hasn’t filled in their profile yet.`}</p>}
      <PersonSection title="Contact">
        <PersonFacts
          facts={[
            ['School email', <span data-school-email>{o.schoolEmail ? <a href={`mailto:${o.schoolEmail}`}>{o.schoolEmail}</a> : <Dash />}</span>],
            ['Personal email', o.personalEmail && <a data-personal-email href={`mailto:${o.personalEmail}`}>{o.personalEmail}</a>],
            ['Phone', o.phone !== undefined ? <span data-phone>{o.phone}</span>
              : !self ? <span class="muted">Visible to people with the “Edit officers” permission</span>
              : ownPhone === undefined ? <span class="muted">Shown in My profile</span>
              : ownPhone && <span data-phone>{ownPhone}</span>],
            ['Discord', <span class="mono">{o.discordId}</span>],
            ['LinkedIn', linkedin && (
              <a href={linkedin} target="_blank" rel="noopener noreferrer">
                {linkedin.replace(/^https:\/\/(www\.)?/, '')}
              </a>
            )],
            ['Birthday', o.birthday ? birthday(o.birthday) : null],
          ]}
        />
      </PersonSection>
      {o.access !== undefined && <PersonSection title="Sign-in">
        <PersonFacts facts={[
          ['Sign-in email', <span data-sign-in-uses={o.signInUses ?? ''}>{signInUsesText(o.signInUses, o.active)}</span>],
          ['Status', <span data-sign-in-status>{signInStatus(o.access, !!o.accessEmail).text}</span>],
        ]} />
      </PersonSection>}
      <PersonSection title="Teams and profile">
        <PersonFacts
          facts={[
            ['Teams', teamNames(o.subteams)],
            ['Title', o.title],
            ['Officer since', o.startTerm],
            ['Preferred name', o.preferredName],
            ['Graduation', o.gradDate],
            ...(o.lastLoginAt !== undefined ? [['Last sign-in', o.lastLoginAt ? fmtDateTime(o.lastLoginAt) : 'Never'] as [string, string]] : []),
          ]}
        />
      </PersonSection>
      <PersonSection title="What this person can do">
        {o.isOwner ? (
          <>
            <p>Owner: every permission</p>
            {ownerLocked && <p class="small muted" data-owner-locked>Only an owner can manage another owner.</p>}
          </>
        ) : (() => {
          const memberships = subteams.filter((team) => o.subteams.some(({ id }) => id === team.id));
          const facts = TEAM_PERMISSION_KEYS.flatMap((permission) => {
            const sources = memberships.filter((team) => team.permissions.includes(permission));
            return sources.length ? [[TEAM_PERMISSIONS[permission][0], teamNames(sources)] as [string, string]] : [];
          });
          return facts.length ? <PersonFacts facts={facts} /> : <p>No team permissions.</p>;
        })()}
      </PersonSection>
      <PersonSection title="Recent activity">
        {activity ? <ActivityList items={activity.items.slice(0, 3)} /> : activityError ? <ErrorState error={activityError} onRetry={reloadActivity} /> : <Loading rows={2} label="Loading activity" />}
      </PersonSection>
    </div>
  );
}
