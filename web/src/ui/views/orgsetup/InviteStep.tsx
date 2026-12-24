import type { CurrentUser, Invite, Team } from '../../../lib/contracts';
import { fmtDate } from '../../../lib/format';
import { signInUsesText } from '../../../lib/accessEmail';
import { StepSection } from '../../components/SetupShell';
import { teamNames } from '../../components/TeamPicker';
import { InviteDialog } from '../officers/InviteDialog';
import { inviteStatus } from '../officers/InvitesSection';

export function InviteStep({ me, teams, invites: { sent, dmConfigured, reload }, inviting, onInviting, busy }: {
  me: CurrentUser;
  teams: Team[];
  /** `sent`: since setup was finished. */
  invites: { sent: Invite[]; dmConfigured: boolean | null; reload: () => Promise<void> };
  /** The form is open. */
  inviting: boolean;
  onInviting: (open: boolean) => void;
  busy: boolean;
}) {
  const count = sent.length;
  return (
    <>
      <StepSection
        title="Invite an officer"
        note="Enter the officer’s name, Discord user ID, school email and teams. The same form is on the Officers page."
        action={
          <button class={`btn${count ? '' : ' btn--primary'}`} type="button" onClick={() => onInviting(true)} disabled={busy} data-org-invite>
            Invite an officer
          </button>
        }
      />
      <StepSection title={<>Invitations sent <span class="onb-count">({count})</span></>}>
        {count ? (
          <table class="dt dt--ledger" data-org-invites>
            <caption class="visually-hidden">Invitations sent so far</caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Teams</th>
                <th scope="col">Emails</th>
                <th scope="col">Status</th>
                <th scope="col">Valid until</th>
              </tr>
            </thead>
            <tbody>
              {sent.map((i) => (
                <tr key={i.id} data-org-invite-row={i.discordId}>
                  <th scope="row">
                    <span class="cell-title">{i.name}</span>
                    <span class="cell-sub mono">{i.discordId}</span>
                  </th>
                  <td data-label="Teams">
                    <span>{teamNames(i.subteams, 'None')}</span>
                  </td>
                  <td data-label="Emails">
                    <span style={{ overflowWrap: 'anywhere' }}>{i.schoolEmail ?? 'No school email'}</span>
                    {i.personalEmail && <span class="cell-sub" style={{ overflowWrap: 'anywhere' }}>{i.personalEmail}</span>}
                    <span class="cell-sub">{signInUsesText(i.usePersonalEmail ? 'personal' : i.schoolEmail ? 'school' : '')}</span>
                  </td>
                  <td data-label="Status">{inviteStatus(i)}</td>
                  <td data-label="Valid until">
                    <span class="nowrap">{i.expiresAt ? fmtDate(i.expiresAt) : 'No expiry'}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <p class="teams-empty" data-org-invites-empty>
            No invitations have been sent yet.
          </p>
        )}
        <p class="field-hint" role="status" data-org-invited>
          {count ? `${count} invitation${count === 1 ? '' : 's'} sent. Invite another officer, or continue.` : ''}
        </p>
      </StepSection>
      <InviteDialog me={me} open={inviting} onClose={() => onInviting(false)} subteams={teams} dmConfigured={dmConfigured} prefill={null} onSent={() => void reload()} />
    </>
  );
}
