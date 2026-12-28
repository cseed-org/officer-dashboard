import type { ComponentChildren } from 'preact';
import { api } from '../../../lib/api/client';
import { stopsBotsText } from '../../../lib/bots';
import type { Officer, Team } from '../../../lib/contracts';
import { PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_LABEL, USE_PERSONAL_HELP, USE_PERSONAL_LABEL, accessEmailHint, signInUsesText } from '../../../lib/accessEmail';
import { AccessChip } from '../../settings/panels/AccessSyncPanel';
import { can, type CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import type { Ask } from '../../components/ask';
import { SaveNote } from '../../components/FormNote';
import { TeamPicker } from '../../components/TeamPicker';
import { MakeAgainSection, MakeFormerButton, type Activity } from './FormerOfficer';
import type { OfficerEdit } from './useOfficerEdit';

/** What this person may change on the officer's Manage tab. */
export function manageRights(o: Officer, me: CurrentUser) {
  const self = o.id === me.id;
  const ownerLocked = o.isOwner && !me.isOwner;
  const canEditTeam = can(me, 'edit_officers') && !ownerLocked;
  const canDeactivate = can(me, 'deactivate_accounts') && !ownerLocked;
  const hasManage = canEditTeam || (canDeactivate && !self) || (me.isOwner && !self && o.active);
  const canMakeFormer = canEditTeam && canDeactivate && !self && !o.former;
  return { self, ownerLocked, canEditTeam, canDeactivate, canMakeFormer, hasManage };
}

export function OfficerManage({ officer: o, me, subteams, edit, activity, syncOn, ask, onChanged, children }: {
  officer: Officer;
  me: CurrentUser;
  subteams: Team[];
  edit: OfficerEdit;
  activity: Activity;
  syncOn: boolean;
  ask: Ask;
  onChanged: () => void;
  /** What is wrong with their sign-in. */
  children: ComponentChildren;
}) {
  const { self, canEditTeam, canDeactivate, canMakeFormer } = manageRights(o, me);
  return (
    <div class="officer-manage" data-officer-manage>
      {children}
      {canEditTeam && o.former && <MakeAgainSection officer={o} former={o.former} me={me} subteams={subteams} edit={edit} ask={ask} onChanged={onChanged} allowed={canDeactivate} />}
      {canEditTeam && o.profileComplete && <TeamsSection officer={o} me={me} subteams={subteams} edit={edit} activity={activity} ask={ask} onChanged={onChanged} />}
      {canEditTeam && <SignInSection officer={o} me={me} edit={edit} syncOn={syncOn} />}
      {canDeactivate && !self && !o.former && <AccessSection officer={o} edit={edit} activity={activity} ask={ask} onChanged={onChanged} canMakeFormer={canMakeFormer} />}
      {me.isOwner && !self && o.active && <OwnerSection officer={o} ask={ask} onChanged={onChanged} />}
    </div>
  );
}

function TeamsSection({ officer: o, me, subteams, activity, ask, onChanged, edit }: { officer: Officer; me: CurrentUser; subteams: Team[]; edit: OfficerEdit; activity: Activity; ask: Ask; onChanged: () => void }) {
  const { typed: { team, title, term }, type, busy, note, roleChanged, saveTeam } = edit;
  // Without their last team they are a former officer, which is asked first.
  const leaving = team.length === 0 && o.subteams.length > 0;
  const { self, canDeactivate, canMakeFormer } = manageRights(o, me);
  const offer = leaving && canMakeFormer;
  const noTeam = leaving && !self && !canDeactivate
    ? 'Choose at least one team. Making someone a former officer also needs the “Deactivate accounts” permission.'
    : 'Choose at least one team';
  return (
    <section class="fields" data-officer-edit>
      <h3>{o.former ? 'Title and start term' : 'Teams, title and start term'}</h3>
      <div class="fields-2">
        <div class="field">
          <label class="field-label" for="pd-title">
            Title
          </label>
          <input class="input" id="pd-title" value={title} maxLength={100} onInput={(e) => type({ title: (e.target as HTMLInputElement).value })} />
        </div>
        <div class="field">
          <label class="field-label" for="pd-term">
            Start term
          </label>
          <input class="input" id="pd-term" value={term} maxLength={40} placeholder="Fall 2026" onInput={(e) => type({ term: (e.target as HTMLInputElement).value })} />
          <p class="field-hint">Set automatically at first sign-in. Changing it requires the “Edit officers” permission.</p>
        </div>
      </div>
      {!o.former && <TeamPicker chips id="pd-team" teams={subteams} value={team} blockedReason={(team) => o.subteams.some(({ id }) => id === team.id) ? undefined : teamAssignmentReason(me, team)} onChange={(team) => type({ team })} error={team.length || offer ? undefined : noTeam} hint={offer ? 'Without a team they become a former officer. Tick a team to keep them.' : undefined} />}
      <div class="action-row">
        {offer ? <MakeFormerButton officer={o} ask={ask} onChanged={onChanged} activity={activity} edit={edit} /> : (
          <button class="btn btn--primary" onClick={saveTeam} disabled={busy || (!o.former && team.length === 0) || !roleChanged}>
            Save changes
          </button>
        )}
        <SaveNote note={note} />
      </div>
    </section>
  );
}

function SignInSection({ officer: o, me, syncOn, edit }: { officer: Officer; me: CurrentUser; syncOn: boolean; edit: OfficerEdit }) {
  const { typed: { schoolEmail, personalEmail, usePersonal }, type, busy, accessNote, emailsChanged, saveAccess, confirmAccess, restoreAccess } = edit;
  const self = o.id === me.id;
  const canRestoreAccess = can(me, 'approve_sign_in_changes');
  return (
    <section class="fields" data-access-email>
      <h3>Sign-in</h3>
      <p class="small" data-drawer-sign-in-uses={o.signInUses ?? ''}>
        {signInUsesText(o.signInUses, o.active)}
        {o.accessEmail ? <> (<span class="mono">{o.accessEmail}</span>)</> : null}.
      </p>
      {o.access && o.access.state !== 'sync_off' && (
        <div class="stack" data-access-drawer-state={o.access.state}>
          <p class="small">
            Cloudflare access: <AccessChip access={o.access} />
          </p>
          {o.access.detail && <p class="small muted">{o.access.detail}</p>}
          {o.access.state === 'removed_by_hand' && canRestoreAccess && (
            <div class="action-row">
              <button class="btn" onClick={restoreAccess} disabled={busy} data-access-restore>
                Restore access
              </button>
            </div>
          )}
        </div>
      )}
      <div class="fields-2">
        <div class="field">
          <label class="field-label" for="pd-school">
            {SCHOOL_EMAIL_LABEL}
          </label>
          <input
            class="input"
            id="pd-school"
            type="email"
            autocomplete="off"
            value={schoolEmail}
            maxLength={254}
            aria-describedby="pd-access-hint"
            onInput={(e) => type({ schoolEmail: (e.target as HTMLInputElement).value })}
            data-drawer-school-email
          />
        </div>
        <div class="field">
          <label class="field-label" for="pd-personal">
            {PERSONAL_EMAIL_LABEL}
          </label>
          <input
            class="input"
            id="pd-personal"
            type="email"
            autocomplete="off"
            value={personalEmail}
            maxLength={254}
            onInput={(e) => type({ personalEmail: (e.target as HTMLInputElement).value })}
            data-drawer-personal-email
          />
        </div>
      </div>
      <div class="field">
        <label class="choice">
          <input
            type="checkbox"
            checked={usePersonal}
            disabled={self && !me.isOwner}
            aria-describedby="pd-use-personal-hint"
            onChange={(e) => type({ usePersonal: (e.target as HTMLInputElement).checked })}
            data-use-personal-email
          />
          <span class="choice-title">{USE_PERSONAL_LABEL}</span>
        </label>
        <p class="field-hint" id="pd-use-personal-hint">
          {self && !me.isOwner ? 'You can’t change your own sign-in email. Ask another admin.' : USE_PERSONAL_HELP}
        </p>
      </div>
      <p class="field-hint" id="pd-access-hint">
        {accessEmailHint(syncOn)}
      </p>
      <div class="action-row">
        <button class="btn btn--primary" onClick={saveAccess} disabled={busy || !emailsChanged} data-access-email-save>
          Save sign-in
        </button>
        {!o.accessEmail && !!o.schoolEmail && schoolEmail === o.schoolEmail && !emailsChanged && !(self && !me.isOwner) && (
          <button class="btn" onClick={confirmAccess} disabled={busy} data-access-email-confirm>
            Confirm {o.schoolEmail} for sign-in
          </button>
        )}
        <SaveNote note={accessNote} />
      </div>
    </section>
  );
}

function AccessSection({ officer: o, edit, activity, ask, onChanged, canMakeFormer }: { officer: Officer; edit: OfficerEdit; activity: Activity; ask: Ask; onChanged: () => void; canMakeFormer: boolean }) {
  return (
    <section class="fields" data-access>
      <h3>Workspace access</h3>
      <div class="action-row">
        <button
          class={`btn${o.active ? ' btn--danger' : ''}`}
          disabled={o.active && canMakeFormer && activity.status === 'loading'}
          onClick={() =>
            void ask({
              audited: true,
              title: o.active ? 'Deactivate officer' : 'Reactivate officer',
              body: o.active
                ? [
                    `${o.name} is signed out and can't sign in until reactivated. Their profile and history stay. Their service tokens stop working.`,
                    stopsBotsText(activity.data?.stopsBots, o.name, canMakeFormer),
                  ].filter(Boolean).join('\n\n')
                : `${o.name} can sign in again with their Discord account.`,
              confirm: o.active ? 'Deactivate' : 'Reactivate',
              danger: o.active,
              run: async () => {
                await api('adminUserUpdate', { params: { id: o.id }, body: { active: !o.active } });
                onChanged();
              },
            })
          }
        >
          {o.active ? 'Deactivate officer' : 'Reactivate officer'}
        </button>
        {canMakeFormer && <MakeFormerButton officer={o} ask={ask} onChanged={onChanged} activity={activity} edit={edit} />}
      </div>
      {canMakeFormer && <p class="field-hint">Deactivating keeps their teams. A former officer has none, and needs one to come back.</p>}
    </section>
  );
}

function OwnerSection({ officer: o, ask, onChanged }: { officer: Officer; ask: Ask; onChanged: () => void }) {
  return (
    <section class="fields" data-owner-controls>
      <h3>Owner controls</h3>
      <p class="small muted">Owners can add co-owners and transfer ownership. At least one owner must remain.</p>
      <div class="action-row">
        {!o.isOwner ? (
          <>
            <button
              class="btn"
              onClick={() =>
                void ask({
                  audited: true,
                  title: 'Make co-owner',
                  body: `${o.name} becomes an owner and receives every permission.`,
                  confirm: 'Make co-owner',
                  run: async () => {
                    await api('ownerAdd', { params: { userId: o.id } });
                    onChanged();
                  },
                })
              }
            >
              Make co-owner
            </button>
            <button
              class="btn"
              onClick={() =>
                void ask({
                  audited: true,
                  title: 'Transfer ownership',
                  body: `${o.name} becomes an owner and you stop being one. Your teams determine your permissions.`,
                  confirm: 'Transfer ownership',
                  danger: true,
                  run: async () => {
                    await api('ownerTransfer', { body: { toUserId: o.id } });
                    location.reload();
                  },
                })
              }
            >
              Transfer ownership
            </button>
          </>
        ) : (
          <button
            class="btn btn--danger"
            onClick={() =>
              void ask({
                audited: true,
                title: 'Remove owner status',
                body: `${o.name} loses owner access. Their teams determine their permissions.`,
                confirm: 'Remove owner status',
                danger: true,
                run: async () => {
                  await api('ownerRemove', { params: { userId: o.id } });
                  onChanged();
                },
              })
            }
          >
            Remove owner status
          </button>
        )}
      </div>
    </section>
  );
}
