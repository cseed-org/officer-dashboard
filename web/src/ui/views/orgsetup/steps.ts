import type { ClubSettings, CurrentUser, OrgSetupStep, SignInEmailResponse } from '../../../lib/contracts';
import { browserTimezone } from '../../../lib/timezone';
import type { StepItem } from '../../components/SetupShell';

export const STEPS: (StepItem & { key: Exclude<OrgSetupStep, 'done'> })[] = [
  { key: 'organization', name: 'Organization' },
  { key: 'teams', name: 'Teams' },
  { key: 'connections', name: 'Connections' },
  { key: 'review', name: 'Review' },
  { key: 'invite', name: 'Invite officers' },
];
export type StepKey = (typeof STEPS)[number]['key'];
export const indexOf = (key: string) => STEPS.findIndex((s) => s.key === key);
export const REVIEW = indexOf('review');
export const INVITE = indexOf('invite');

export type Loaded = { user: CurrentUser; onboarding: boolean; club: ClubSettings; signIn: SignInEmailResponse };

/** The time zone step 1 starts from: a new install has no name yet and only a placeholder zone, so this device's. */
export const startZone = (club: ClubSettings) => (!club.orgName && browserTimezone()) || club.clubTimezone;

/** The step named in the URL, when there is one. */
export function urlStep(): { step: number; back: boolean } {
  const q = new URLSearchParams(location.search);
  return { step: indexOf(q.get('step') ?? ''), back: q.get('return') === 'review' };
}
export const stepUrl = (i: number, back: boolean) => `${location.pathname}?step=${STEPS[i]!.key}${back ? '&return=review' : ''}`;

export function stepHead(key: StepKey, completed: boolean, orgLabel: string) {
  const head: Record<StepKey, { title: string; lede: string; required: string }> = {
    organization: {
      title: 'Organization',
      lede: 'These details identify your organization across the dashboard. The name appears on invitations, and the time zone is used for every date and time. All of them can be changed later in Settings.',
      required: 'organization name, location, time zone and your school email.',
    },
    teams: {
      title: 'Teams',
      lede: 'Teams are the groups that officers belong to. Each officer is assigned to one or more teams when they are invited. Teams can be renamed or removed later in Settings.',
      required: 'at least one team.',
    },
    connections: {
      title: 'Connections',
      lede: 'The dashboard sends Discord messages and uses Google services once their keys are saved. Each connection can be added now or later in Settings.',
      required: 'nothing on this step. Setup can be finished without any connection.',
    },
    review: completed
      ? {
          title: 'Review',
          lede: 'Setup is finished. These are the details it was finished with. They can be changed in Settings.',
          required: 'nothing. This step is now read-only.',
        }
      : {
          title: 'Review',
          lede: 'Check the details below before finishing. Select Edit to change a section; you return here afterwards. Officers can be invited once setup is finished.',
          required: 'an organization name, at least one team and your school email. The install checklist does not prevent finishing.',
        },
    invite: {
      title: 'Invite officers',
      lede: `${orgLabel} is set up. Each invitation is a sign-in link for one Discord account and is valid for 7 days. Invitations can also be sent later from the Officers page.`,
      required: 'nothing on this step. It can be skipped.',
    },
  };
  return head[key];
}
