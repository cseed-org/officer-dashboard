import type { ProfileResponse } from '../../../lib/contracts';
import type { ProfileSection } from '../ProfileForm';
import type { StepItem } from '../../components/SetupShell';

export const STEPS: StepItem[] = [
  { key: 'required', name: 'Details' },
  { key: 'about', name: 'About you' },
  { key: 'role', name: 'Your role' },
  { key: 'widgets', name: 'Calendar and widgets' },
  { key: 'review', name: 'Review' },
];
/** The stages the server saves a place for. */
export const TOTAL = 4;
/** The review, after the last saved stage. */
export const REVIEW = 5;
export const SECTIONS: Record<number, ProfileSection> = { 1: 'basics', 2: 'about', 3: 'role' };

export function stepHead(step: number, { returning, profile, team, isOwner }: { returning: boolean; profile: ProfileResponse; team: string; isOwner: boolean }) {
  const heads: { title: string; lede: string; required: string }[] = [
    {
      title: 'Your details',
      lede: returning
        ? `Some details have been added to officer profiles since you joined ${team}. Check what is recorded for you and complete what is missing.`
        : `These details let the other officers of ${team} reach you. They are saved to your profile and can be changed later in Settings.`,
      required: profile.subteamLocked ? 'a phone number and your birthday (month and day).' : 'a phone number, your birthday (month and day) and at least one team.',
    },
    {
      title: 'About you',
      lede: 'How you prefer to be addressed and other ways to reach you. Other officers see these on your profile.',
      // One of the two emails decides the sign-in address, so it is read-only here. An owner
      // changes their own on their record on the Officers page; anyone else asks an admin.
      required: !profile.emails
        ? 'nothing on this step. Every field is optional.'
        : isOwner
          ? 'nothing on this step. The email that decides your sign-in is read-only here: change it on your own record on the Officers page.'
          : 'nothing on this step. The email that decides your sign-in is shown read-only: only an admin can change it.',
    },
    { title: 'Your role', lede: 'Your title in the organization, when you expect to graduate and your LinkedIn. Your teams come from your invitation; someone who can edit officers can correct these later.', required: 'nothing on this step. Every field is optional.' },
    { title: 'Calendar and widgets', lede: `Choose how you get meetings from ${team} and what your Home page shows first. Change invitations later in Settings, and widgets with Edit home on Home.`, required: 'nothing on this step.' },
    { title: 'Review', lede: 'Check your details before finishing. Select Edit to change a section; you return here afterwards. Finishing opens the dashboard.', required: 'the required details in the first section. Everything else can be left as it is.' },
  ];
  return heads[step - 1]!;
}
