import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import { TeamUsage, type Permission, type Team } from '../../../lib/contracts';
import { plural } from '../../../lib/format';
import { can, type CurrentUser } from '../../../lib/session';
import { TEAM_PERMISSIONS, TEAM_PERMISSION_KEYS, teamAssignmentReason } from '../../../lib/teamPermissions';
import { Switch } from '../../components/SetupShell';
import { ErrorState, Loading } from '../../components/states';
import { SettingFold } from '../parts';
import './teams-panel.css';

const NAME_MAX = 60;

/** What a team in use still holds, in words: "2 people, 1 invite and 3 events". */
function usageText(u: TeamUsage): string {
  const parts = [
    u.profiles && plural(u.profiles, 'person', 'people'), u.invites && plural(u.invites, 'invite'),
    u.events && plural(u.events, 'event'),
    u.calendarInvitees && plural(u.calendarInvitees, 'calendar invitation'),
  ].filter(Boolean) as string[];
  if (parts.length <= 1) return parts[0] ?? 'nothing';
  return `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`;
}

/** The server's reason, in the panel's own words where it has better ones. */
function teamErrorText(e: unknown): string {
  if (e instanceof ApiCallError) {
    if (e.code === 'team_name_taken') return 'Another team already has that name.';
    if (e.code === 'last_team') return 'Keep at least one team.';
    if (e.code === 'bad_request') return `Use 1 to ${NAME_MAX} characters.`;
  }
  return e instanceof Error ? e.message : 'That didn’t work. Try again.';
}

type Editing = { id: string; name: string; error?: string };
type Removing = { id: string; usage?: TeamUsage; to: string; error?: string };

/** Team management and permission editing, shared by organization setup and Settings. */
export function TeamsPanel({ me, onChange, keepLast = true, ruled = false }: { me: CurrentUser; onChange?: (teams: Team[]) => void; keepLast?: boolean; ruled?: boolean }) {
  const [teams, setTeams] = useState<Team[] | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState('');
  const [newDesign, setNewDesign] = useState(false);
  const [addError, setAddError] = useState('');
  const [editing, setEditing] = useState<Editing | null>(null);
  const [removing, setRemoving] = useState<Removing | null>(null);
  // The switch being saved: it shows what was chosen until the list comes back.
  const [switching, setSwitching] = useState<{ id: string; permission: Permission; on: boolean } | null>(null);
  const [note, setNote] = useState('');
  const [refused, setRefused] = useState<{ id: string; permission: Permission; text: string } | null>(null);
  const addInput = useRef<HTMLInputElement>(null);
  const report = useRef(onChange);
  report.current = onChange;

  const apply = (list: Team[]) => {
    setTeams(list);
    report.current?.(list);
  };
  const load = () => {
    setLoadError(null);
    return api('subteamsList').then((r) => apply(r.subteams), setLoadError);
  };
  useEffect(() => void load(), []);

  if (loadError) return <ErrorState error={loadError} onRetry={() => void load()} />;
  if (!teams) return <Loading rows={3} label="Loading teams" />;

  const canManage = can(me, 'manage_teams');
  const permissionReason = (permission: Permission) => !can(me, 'admin')
    ? 'Requires Admin.'
    : !can(me, permission) ? 'You must hold this permission to change it.' : undefined;
  const last = keepLast && teams.length <= 1;

  const add = async (e: Event) => {
    e.preventDefault();
    const value = name.trim();
    if (!value) {
      setAddError('Enter a team name.');
      addInput.current?.focus();
      return;
    }
    setBusy(true);
    setAddError('');
    setNote('');
    try {
      await api('subteamCreate', { body: { name: value, ...(newDesign && !permissionReason('handles_design') ? { handlesDesign: true } : {}) } });
      setName('');
      setNewDesign(false);
      setNote(`Added ${value}.`);
      await load();
    } catch (err) {
      setAddError(teamErrorText(err));
    } finally {
      setBusy(false);
      addInput.current?.focus();
    }
  };

  const rename = async (e: Event) => {
    e.preventDefault();
    if (!editing) return;
    const value = editing.name.trim();
    if (!value) return setEditing({ ...editing, error: 'Enter a team name.' });
    setBusy(true);
    setNote('');
    try {
      await api('subteamRename', { params: { id: editing.id }, body: { name: value } });
      setEditing(null);
      setNote(`Renamed to ${value}.`);
      await load();
    } catch (err) {
      setEditing({ ...editing, error: teamErrorText(err) });
    } finally {
      setBusy(false);
    }
  };

  const setPermission = async (team: Team, permission: Permission, on: boolean) => {
    setSwitching({ id: team.id, permission, on });
    setRefused(null);
    setBusy(true);
    setNote('');
    try {
      await api(on ? 'teamPermissionGrant' : 'teamPermissionRevoke', { params: { id: team.id, permission } });
      setNote([on ? 'Granted' : 'Revoked', TEAM_PERMISSIONS[permission][0], on ? 'for' : 'from', team.name + '.'].join(' '));
      await load();
    } catch (err) {
      setRefused({ id: team.id, permission, text: teamErrorText(err) });
    } finally {
      setSwitching(null);
      setBusy(false);
    }
  };

  const remove = async (team: Team, to: string) => {
    setBusy(true);
    setNote('');
    try {
      await api('subteamDelete', { params: { id: team.id }, query: to ? { reassignTo: to } : {} });
      setRemoving(null);
      const target = teams.find((t) => t.id === to);
      setNote(target ? `Removed ${team.name}. Its events, and anyone with no other team, moved to ${target.name}.` : `Removed ${team.name}.`);
      await load();
    } catch (err) {
      // In use: the server says what still points at the team, and we ask where it should go.
      const usage = err instanceof ApiCallError && err.code === 'team_in_use' ? TeamUsage.safeParse(err.details) : null;
      if (usage?.success) setRemoving({ id: team.id, usage: usage.data, to: to || (teams.find((t) => t.id !== team.id && !teamAssignmentReason(me, t))?.id ?? '') });
      else setRemoving({ id: team.id, to, error: teamErrorText(err) });
    } finally {
      setBusy(false);
    }
  };

  const permissionList = (team: Team) => (
    <ul class="team-permission-list">
      {TEAM_PERMISSION_KEYS.map((permission) => {
        const [label, description] = TEAM_PERMISSIONS[permission];
        const on = switching?.id === team.id && switching.permission === permission
          ? switching.on : team.permissions.includes(permission);
        const reason = permissionReason(permission);
        const detailId = ['team', team.id, permission].join('-');
        return (
          <li key={permission} class="team-permission">
            <div>
              <span class="cell-title">{label}</span>
              <span class="cell-sub" id={detailId}>{description}{reason && <> {reason}</>}</span>
              {refused?.id === team.id && refused.permission === permission && <span class="field-error" role="alert">{refused.text}</span>}
            </div>
            <div class="team-permission-state">
              <Switch checked={on} disabled={busy || !!reason} label={`${team.name}: ${label}`} describedBy={detailId} onChange={(value) => void setPermission(team, permission, value)} />
              <span class={on ? 'badge badge--positive' : 'badge'}>{on ? 'Granted' : 'Off'}</span>
            </div>
          </li>
        );
      })}
    </ul>
  );
  const renameForm = (team: Team, edit: Editing) => (
    <form class="ledger-panel" onSubmit={rename} noValidate>
      <div class="field">
        <label class="field-label" for={`team-name-${team.id}`}>
          New name for {team.name}
        </label>
        <div class="teams-edit">
          <input
            class="input"
            id={`team-name-${team.id}`}
            value={edit.name}
            maxLength={NAME_MAX}
            autocomplete="off"
            disabled={busy}
            aria-invalid={edit.error ? true : undefined}
            aria-describedby={edit.error ? `team-name-${team.id}-error` : undefined}
            onInput={(e) => setEditing({ id: team.id, name: e.currentTarget.value })}
            ref={(el) => {
              // Focus once, when Rename opens the field.
              if (el && !el.dataset.focused) {
                el.dataset.focused = '1';
                el.focus();
              }
            }}
          />
          <button class="btn btn--primary" type="submit" disabled={busy}>
            Save
          </button>
          <button class="btn btn--text" type="button" disabled={busy} onClick={() => setEditing(null)}>
            Cancel
          </button>
          {edit.error && (
            <p class="field-error" id={`team-name-${team.id}-error`} role="alert">
              {edit.error}
            </p>
          )}
        </div>
      </div>
    </form>
  );
  const removeBox = (team: Team, rm: Removing) => (
    <div class="ledger-panel teams-remove" role="group" aria-label={`Remove ${team.name}`}>
      {rm.usage ? (
        <>
          <p>
            {team.name} still has {usageText(rm.usage)}. People and invites with another team just lose this one. Choose the team that takes its events and anyone left with no team.
          </p>
          <div class="field">
            <label class="field-label" for={`team-move-${team.id}`}>
              Move them to
            </label>
            <select class="select" id={`team-move-${team.id}`} value={rm.to} disabled={busy} onChange={(e) => setRemoving({ ...rm, to: e.currentTarget.value })}>
              <option value="">Choose a team</option>
              {teams
                .filter((t) => t.id !== team.id)
                .map((t) => (
                  <option key={t.id} value={t.id} disabled={!!teamAssignmentReason(me, t)}>
                    {t.name}{teamAssignmentReason(me, t) ? ' (requires permissions you do not hold)' : ''}
                  </option>
                ))}
            </select>
          </div>
        </>
      ) : (
        <p>Remove {team.name}? This cannot be undone.</p>
      )}
      {rm.error && (
        <p class="field-error" role="alert">
          {rm.error}
        </p>
      )}
      <div class="action-row">
        <button class="btn btn--danger" type="button" disabled={busy || (!!rm.usage && !rm.to)} onClick={() => void remove(team, rm.usage ? rm.to : '')} data-team-remove-confirm>
          {rm.usage ? 'Move and remove' : 'Remove team'}
        </button>
        <button class="btn btn--text" type="button" disabled={busy} onClick={() => setRemoving(null)}>
          Cancel
        </button>
      </div>
    </div>
  );
  const actions = (team: Team, cls: string) => (
    <>
      <button class={cls} type="button" disabled={busy} aria-expanded={editing?.id === team.id} onClick={() => { setRemoving(null); setEditing(editing?.id === team.id ? null : { id: team.id, name: team.name }); }} aria-label={`Rename ${team.name}`}>
        Rename
      </button>
      <button
        class={`${cls} ${cls === 'linkish' ? 'linkish--danger' : 'btn--danger'}`}
        type="button"
        disabled={busy || last}
        title={last ? 'Keep at least one team' : undefined}
        aria-expanded={removing?.id === team.id}
        onClick={() => { setEditing(null); setRemoving(removing?.id === team.id ? null : { id: team.id, to: '' }); }}
        aria-label={`Remove ${team.name}`}
      >
        Remove
      </button>
    </>
  );
  const said = (
    <p class="field-hint" role="status" data-teams-note>
      {note}
    </p>
  );
  const addForm = (
    <form class="teams-add" onSubmit={add} noValidate>
      <div class="field">
        <label class="field-label" for="team-new">
          Team name
        </label>
        <div class="teams-add-row">
          <input
            class="input"
            id="team-new"
            ref={addInput}
            value={name}
            maxLength={NAME_MAX}
            autocomplete="off"
            placeholder="For example, Outreach"
            aria-invalid={addError ? true : undefined}
            aria-describedby={addError ? 'team-new-error' : 'team-new-hint'}
            onInput={(e) => { setName(e.currentTarget.value); setAddError(''); }}
          />
          <button class="btn" type="submit" disabled={busy} data-team-add>
            Add team
          </button>
        </div>
        {addError ? (
          <p class="field-error" id="team-new-error" role="alert">
            {addError}
          </p>
        ) : (
          <p class="field-hint" id="team-new-hint">
            Use the name officers already use for the group. Names must be unique, up to {NAME_MAX} characters.
          </p>
        )}
      </div>
      <label class="check">
        <input type="checkbox" checked={newDesign} disabled={busy || !!permissionReason('handles_design')} onChange={(e) => setNewDesign(e.currentTarget.checked)} data-team-new-design />
        <span>This team handles design requests{permissionReason('handles_design') && <span class="check-sub muted small">{permissionReason('handles_design')}</span>}</span>
      </label>
    </form>
  );

  // Settings: one closed section a team. Organization setup (`ruled`) keeps its table below.
  if (!ruled)
    return (
      <div class="teams" data-teams>
        {canManage && addForm}
        {said}
        {teams.length === 0 ? (
          <p class="st-empty" data-teams-empty>No teams yet.{canManage && ' Add the first team above.'}</p>
        ) : (
          <div class="folds">
            {teams.map((team) => {
              const edit = editing?.id === team.id ? editing : null;
              const rm = removing?.id === team.id ? removing : null;
              const held = team.permissions.length;
              return (
                <SettingFold key={team.id} level={3} title={team.name} aside={`${plural(team.members, 'person', 'people')}, ${held ? plural(held, 'permission') : 'no extra permissions'}`} data-team={team.name} data-team-design={team.handlesDesign ? 'on' : 'off'}>
                  {permissionList(team)}
                  {canManage && <div class="sbtns">{actions(team, 'btn btn--small')}</div>}
                  {edit && renameForm(team, edit)}
                  {rm && removeBox(team, rm)}
                </SettingFold>
              );
            })}
          </div>
        )}
      </div>
    );

  return (
    <div class="teams" data-teams>
      <section class="onb-sec">
        <h2>
          Teams added <span class="onb-count">({teams.length})</span>
        </h2>
        {teams.length === 0 ? (
          <p class="teams-empty" data-teams-empty>
            No teams yet.{canManage && ' Add the first team below.'}
          </p>
        ) : (
          <table class="dt dt--ledger teams-table">
            <caption class="visually-hidden">Teams added so far</caption>
            <thead>
              <tr>
                <th scope="col">Team</th>
                <th scope="col" class="num">
                  Members
                </th>
                <th scope="col">Permissions</th>
                {canManage && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {teams.map((team) => {
                const edit = editing?.id === team.id ? editing : null;
                const rm = removing?.id === team.id ? removing : null;
                const open = !!edit || !!rm;
                return [
                  <tr key={team.id} class={open ? 'is-open' : undefined} data-team={team.name} data-team-design={team.handlesDesign ? 'on' : 'off'}>
                    <th scope="row">
                      <span class="cell-title">{team.name}</span>
                    </th>
                    <td class="num" data-label="Members">
                      <span>{team.members}</span>
                    </td>
                    <td data-label="Permissions">
                      <details class="team-permissions">
                        <summary>{team.name} permissions</summary>
                        {permissionList(team)}
                      </details>
                      <span class="cell-sub">{team.permissions.map((permission) => TEAM_PERMISSIONS[permission][0]).join(', ') || 'No permissions granted'}</span>
                    </td>
                    {canManage && <td data-label="Actions">
                      <span class="row-actions">
                        {actions(team, 'linkish')}
                      </span>
                    </td>}
                  </tr>,
                  edit && (
                    <tr key={`${team.id}-edit`}>
                      <td class="dt-panel" colSpan={4}>
                        {renameForm(team, edit)}
                      </td>
                    </tr>
                  ),
                  rm && (
                    <tr key={`${team.id}-remove`}>
                      <td class="dt-panel" colSpan={4}>
                        {removeBox(team, rm)}
                      </td>
                    </tr>
                  ),
                ];
              })}
            </tbody>
          </table>
        )}
        {said}
      </section>
      {canManage && <section class="onb-sec">
        <h2>Add a team</h2>
        {addForm}
      </section>}
    </div>
  );
}
