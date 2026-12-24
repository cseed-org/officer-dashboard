import { useApi } from '../../../lib/api/useApi';
import type { Team } from '../../../lib/contracts';
import { zoneName } from '../../../lib/timezone';
import { StepSection } from '../../components/SetupShell';
import { SignInListSetup } from '../../settings/panels/AccessSyncPanel';
import { OwnerInstall } from './InstallSteps';
import { STEPS, type Loaded } from './steps';

/** The saved Discord and Google keys, as the review lists them. Owners only (the API refuses anyone else). */
function ConnectionsSummary() {
  const st = useApi('connectionsList');
  if (st.status === 'loading') return <p class="onb-sec-note">Loading connections…</p>;
  if (st.status === 'error') return <p class="onb-sec-note">The connections could not be loaded. They are listed on the Connections step.</p>;
  return (
    <dl class="review-list" data-org-summary-connections>
      {st.data.connections.map((c) => (
        <div key={c.name} style={{ display: 'contents' }}>
          <dt>{c.label}</dt>
          <dd>
            <span class={`badge ${c.state === 'active' ? 'badge--positive' : c.state === 'incomplete' ? 'badge--attention' : 'badge--off'}`}>
              {c.state === 'active' ? 'Active' : c.state === 'incomplete' ? 'Incomplete' : 'Not set'}
            </span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

export function ReviewStep({ data, teams, completed, busy, onEdit }: { data: Loaded; teams: Team[]; completed: boolean; busy: boolean; onEdit: (step: number) => void }) {
  const { club } = data;
  const editAction = (to: number, label: string) =>
    completed ? null : (
      <button class="linkish" type="button" onClick={() => onEdit(to)} disabled={busy} aria-label={`Edit ${label}`} data-org-edit={STEPS[to]!.key}>
        Edit
      </button>
    );
  // Settings opens only after the owner's own profile is complete, so the read-only review says so.
  const settingsLink = (href: string, label: string) =>
    !completed ? null : data.onboarding ? null : (
      <a href={href} data-org-settings-link>
        {label}
      </a>
    );
  return (
    <>
      <StepSection title="Organization" action={editAction(0, 'organization details') ?? settingsLink('/settings#organization', 'Change in Settings')} data-org-summary="organization">
        <dl class="review-list">
          <dt>Organization name</dt>
          <dd>{club.orgName || <span class="review-empty">Not set</span>}</dd>
          <dt>Location</dt>
          <dd>{club.orgName ? club.location : <span class="review-empty">Not set</span>}</dd>
          <dt>Time zone</dt>
          <dd>{zoneName(club.clubTimezone)}</dd>
          <dt>Your school email</dt>
          <dd data-org-summary-sign-in>{data.signIn.email ?? <span class="review-empty">Not set</span>}</dd>
        </dl>
      </StepSection>
      <StepSection title={<>Teams <span class="onb-count">({teams.length})</span></>} action={editAction(1, 'teams') ?? settingsLink('/settings#teams', 'Change in Settings')} data-org-summary="teams">
        {teams.length ? (
          <dl class="review-list">
            {teams.map((t) => (
              <div key={t.id} style={{ display: 'contents' }}>
                <dt>{t.name}</dt>
                <dd>{t.handlesDesign ? 'Handles design requests' : 'Does not handle design requests'}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p class="onb-sec-note">No teams yet. At least one is required.</p>
        )}
      </StepSection>
      <StepSection title="Connections" action={editAction(2, 'connections') ?? settingsLink('/settings#connections', 'Change in Settings')} data-org-summary="connections">
        <ConnectionsSummary />
      </StepSection>
      <StepSection
        title="Install checklist"
        note={
          <>
            This reports on the server installation. Nothing here has to be done before finishing. The same checklist, the Google accounts and the keys are also in{' '}
            <a href="/settings#install-steps" data-org-setup-link>
              Settings
            </a>
            , which you can open at any time.
          </>
        }
        data-org-install
      >
        <OwnerInstall part="steps" />
      </StepSection>
      <div class="onb-sec" data-org-sign-in-sync>
        <SignInListSetup />
      </div>
      {completed && data.onboarding && (
        <p class="notice notice--info" role="status" data-org-settings-later>
          Settings opens after your own profile is complete, which follows the next step.
        </p>
      )}
    </>
  );
}
