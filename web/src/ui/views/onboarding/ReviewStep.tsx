import type { CalendarSettings, OnboardingState, ProfileResponse } from '../../../lib/contracts';
import { onboardingChoices } from '../../widgets/catalog';
import { StepSection } from '../../components/SetupShell';
import { teamNames } from '../../components/TeamPicker';
import { ownSignInText } from '../../../lib/accessEmail';

const MONTH_NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
/** "03-14" → "March 14". */
const birthdayText = (v: string | null | undefined) => {
  const [m, d] = (v ?? '').split('-');
  return m && d && MONTH_NAMES[+m - 1] ? `${MONTH_NAMES[+m - 1]} ${+d}` : '';
};

export function ReviewStep({ onboarding: ob, profile, picked, calendar: calendarChoice, orgName, busy, onEdit }: {
  onboarding: OnboardingState;
  profile: ProfileResponse;
  picked: Set<string>;
  calendar: CalendarSettings | null;
  orgName: string;
  busy: boolean;
  onEdit: (step: number) => void;
}) {
  const team = orgName || 'your organization';
  const p = profile.profile;
  const fact = (v: string | null | undefined) => (v && v.trim() ? v : <span class="review-empty">Not provided</span>);
  const editAction = (to: number, label: string) => (
    <button class="linkish" type="button" onClick={() => onEdit(to)} disabled={busy} aria-label={`Edit ${label}`} data-onb-edit={to}>
      Edit
    </button>
  );
  return (
    <>
      <StepSection title="Your details" action={editAction(1, 'your details')} data-onb-summary="required">
        <dl class="review-list">
          <dt>Name</dt>
          <dd>{ob.name}</dd>
          <dt>Phone</dt>
          <dd>{fact(p?.phone)}</dd>
          <dt>Birthday</dt>
          <dd>{fact(birthdayText(p?.birthday))}</dd>
          <dt>Teams</dt>
          <dd>{fact(teamNames(p?.subteams.length ? p.subteams : ob.subteams))}</dd>
        </dl>
      </StepSection>
      <StepSection title="About you" action={editAction(2, 'about you')} data-onb-summary="about">
        <dl class="review-list">
          <dt>Preferred name</dt>
          <dd>{fact(p?.preferredName)}</dd>
          <dt>Pronouns</dt>
          <dd>{fact(p?.pronouns)}</dd>
          <dt>School email</dt>
          <dd>{fact(profile.emails?.schoolEmail ?? p?.schoolEmail)}</dd>
          <dt>Personal email</dt>
          <dd>{fact(profile.emails?.personalEmail ?? p?.personalEmail)}</dd>
          <dt>Sign-in</dt>
          <dd data-onb-summary-sign-in>{ownSignInText(profile.emails?.signInUses)}</dd>
        </dl>
      </StepSection>
      <StepSection title="Your role" action={editAction(3, 'your role')} data-onb-summary="role">
        <dl class="review-list">
          <dt>Title</dt>
          <dd>{fact(p?.title)}</dd>
          <dt>Graduation date</dt>
          <dd>{fact(p?.gradDate)}</dd>
          <dt>LinkedIn</dt>
          <dd>{fact(p?.linkedin)}</dd>
          <dt>Start term</dt>
          <dd>{p?.startTerm ?? ob.startTerm}</dd>
        </dl>
      </StepSection>
      <StepSection title={<>Calendar and widgets <span class="onb-count">({picked.size})</span></>} action={editAction(4, 'calendar and widgets')} data-onb-summary="widgets">
        {calendarChoice?.calendarModeAvailable && <p class="onb-sec-note">Calendar: {calendarChoice?.mode === 'calendar' ? (orgName ? `Your own ${team} calendar` : `Your own calendar for ${team}`) : 'Email invites'}. You can change it later in Settings.</p>}
        <p class="onb-sec-note" style={{ color: 'var(--text)' }}>
          {picked.size ? onboardingChoices.filter((w) => picked.has(w.id)).map((w) => w.title).join(', ') : <span class="review-empty">None selected</span>}
        </p>
      </StepSection>
    </>
  );
}
