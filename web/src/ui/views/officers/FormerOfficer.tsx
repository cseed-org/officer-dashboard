import { api, ApiCallError } from '../../../lib/api/client';
import type { useApi } from '../../../lib/api/useApi';
import { stopsBotsText } from '../../../lib/bots';
import type { Officer, Team } from '../../../lib/contracts';
import { fmtDate } from '../../../lib/format';
import type { CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import type { Ask } from '../../components/ask';
import { TeamPicker, teamNames } from '../../components/TeamPicker';
import type { OfficerEdit } from './useOfficerEdit';

const several = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;

/** "2 open design requests and 1 open purchase stay theirs": who has the work isn't changed. */
function openWork(stats: { openDesign: number; openPurchases: number } | undefined) {
  if (!stats) return 'Open design requests and purchases stay theirs.';
  const work = [
    ...(stats.openDesign ? [several(stats.openDesign, 'open design request')] : []),
    ...(stats.openPurchases ? [several(stats.openPurchases, 'open purchase')] : []),
  ];
  if (!work.length) return 'They have no open design requests or purchases.';
  return `${work.join(' and ')} ${stats.openDesign + stats.openPurchases === 1 ? 'stays' : 'stay'} theirs. Nothing is reassigned.`;
}

export type Activity = ReturnType<typeof useApi<'officerActivity'>>;

/** The button that asks, then makes someone a former officer. */
export function MakeFormerButton({ officer: o, ask, onChanged, activity, edit }: {
  officer: Officer;
  ask: Ask;
  onChanged: () => void;
  activity: Activity;
  edit: OfficerEdit;
}) {
  const question = () =>
    ask({
      audited: true,
      title: `Make ${o.name} a former officer?`,
      body: [
        `${o.subteams.length ? `They leave ${teamNames(o.subteams)}. ` : ''}${o.active ? 'Their account is turned off: they are signed out everywhere, and their connected agents and service tokens stop working.' : 'Their account stays off.'}`,
        ...(o.isOwner ? ['They stop being an owner. Making them an officer again doesn’t bring that back.'] : []),
        ...[stopsBotsText(activity.data?.stopsBots, o.name, true)].filter(Boolean),
        openWork(activity.data?.stats),
        'An officer with the right permissions can bring them back with at least one team.',
        ...(edit.typedElse ? ['What you typed in the other fields isn’t saved with this. It stays there until you save it.'] : []),
      ].join('\n\n'),
      confirm: 'Make former officer',
      danger: true,
      run: async () => {
        try {
          // What this page showed: the server refuses when it is no longer so.
          await api('officerMakeFormer', { params: { id: o.id }, body: { subteamIds: o.subteams.map((t) => t.id), active: o.active, isOwner: o.isOwner } });
        } catch (e) {
          if (e instanceof ApiCallError && e.status === 409) onChanged();
          throw e;
        }
        onChanged();
      },
    });
  // The question names the open work, so it waits for the counts.
  return (
    <button type="button" class="btn btn--danger" disabled={edit.busy || (!activity.data && !activity.error)} onClick={() => void question()} data-make-former>
      Make former officer
    </button>
  );
}

/** On the Manage tab of a former officer: since when, and the way back, which needs a team. */
export function MakeAgainSection({ officer: o, former, me, subteams, edit, ask, onChanged, allowed }: {
  officer: Officer;
  former: NonNullable<Officer['former']>;
  me: CurrentUser;
  subteams: Team[];
  edit: OfficerEdit;
  ask: Ask;
  onChanged: () => void;
  /** They hold Deactivate accounts too. */
  allowed: boolean;
}) {
  const blocked = (team: Team) => teamAssignmentReason(me, team);
  // The teams they had are ticked to begin with, but only those this person may give.
  const teams = edit.typed.team.filter((id) => subteams.some((t) => t.id === id && !blocked(t)));
  // Both, as the server asks: a school email on record, and a sign-in email someone confirmed.
  const ready = !!o.schoolEmail && !!o.accessEmail;
  const chosen = subteams.filter((t) => teams.includes(t.id));
  return (
    <section class="fields" data-former-officer>
      <h3>Former officer</h3>
      <p class="small">
        Since {fmtDate(former.since)}{former.by ? `, by ${former.by.name}` : ''}.{former.subteams.length ? ` They were on ${teamNames(former.subteams)}.` : ''}
      </p>
      {allowed ? (
        <>
          <TeamPicker chips id="pd-again" label="Teams to give them" teams={subteams} value={teams} blockedReason={blocked} onChange={(team) => edit.type({ team })} hint={teams.length ? undefined : 'Choose at least one team.'} />
          {!ready && <p class="field-hint">{o.schoolEmail ? 'Confirm their sign-in email under Sign-in first: it is where their one-time code goes.' : 'Save a school email under Sign-in first.'}</p>}
          <div class="action-row">
            <button
              type="button"
              class="btn btn--primary"
              disabled={edit.busy || !teams.length || !ready}
              data-make-again
              onClick={() =>
                void ask({
                  audited: true,
                  title: `Make ${o.name} an officer again?`,
                  body: `They join ${teamNames(chosen)} and can sign in again with their Discord account.\n\nOwnership, connected agents and service tokens don’t come back.`,
                  confirm: 'Make officer again',
                  run: async () => {
                    await api('officerMakeAgain', { params: { id: o.id }, body: { subteamIds: teams } });
                    onChanged();
                  },
                })
              }
            >
              Make officer again
            </button>
          </div>
        </>
      ) : (
        <p class="field-hint">Making them an officer again also needs the “Deactivate accounts” permission.</p>
      )}
    </section>
  );
}
