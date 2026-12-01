import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { TeamUsage, type Team } from '../../lib/contracts';
import { Switch } from '../components/SetupShell';
import { ErrorState, Loading } from '../components/states';

const NAME_MAX = 60;

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

/** What a team in use still holds, in words: "2 people, 1 invite and 3 events". */
function usageText(u: TeamUsage): string {
  const parts = [
    u.profiles && plural(u.profiles, 'person', 'people'),
    u.invites && plural(u.invites, 'invite'),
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

/**
 * Teams (the subteams officers belong to): add, rename, remove, and say which handle design
 * requests. Leadership only; the server enforces it. Shared by organization setup and Settings.
 * `onChange` reports the list after every load and change. `keepLast`: the last remaining team
 * can't be removed (true once organization setup is complete). `ruled`: the two parts are
 * ruled sections with second-level headings, as in the setup wizard; otherwise they sit
 * under the page's own section heading.
 *
 * The list is a ledger table: one row per team, the design switch with its state in words,
 * and Rename / Remove opening a panel under the row.
 */
export function TeamsPanel({ onChange, keepLast = true, ruled = false }: { onChange?: (teams: Team[]) => void; keepLast?: boolean; ruled?: boolean }) {
  const [teams, setTeams] = useState<Team[] | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState('');
  const [newDesign, setNewDesign] = useState(false);
  const [addError, setAddError] = useState('');
  const [editing, setEditing] = useState<Editing | null>(null);
  const [removing, setRemoving] = useState<Removing | null>(null);
  // The switch being saved: it shows what was chosen until the list comes back.
  const [switching, setSwitching] = useState<{ id: string; on: boolean } | null>(null);
  const [note, setNote] = useState('');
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
      await api('subteamCreate', { body: { name: value, ...(newDesign ? { handlesDesign: true } : {}) } });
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

  const setDesign = async (team: Team, on: boolean) => {
    setSwitching({ id: team.id, on });
    setBusy(true);
    setNote('');
    try {
      await api('subteamRename', { params: { id: team.id }, body: { handlesDesign: on } });
      setNote(on ? `${team.name} now handles design requests.` : `${team.name} no longer handles design requests.`);
      await load();
    } catch (err) {
      setNote(teamErrorText(err));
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
      if (usage?.success) setRemoving({ id: team.id, usage: usage.data, to: to || (teams.find((t) => t.id !== team.id)?.id ?? '') });
      else setRemoving({ id: team.id, to, error: teamErrorText(err) });
    } finally {
      setBusy(false);
    }
  };

  const H = ruled ? 'h2' : 'h3';
  const sec = ruled ? 'onb-sec' : 'ledger-sec';
  return (
    <div class="teams" data-teams>
      <section class={sec}>
        <H>
          Teams added <span class="onb-count">({teams.length})</span>
        </H>
        {teams.length === 0 ? (
          <p class="teams-empty" data-teams-empty>
            No teams yet. Add the first team below.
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
                <th scope="col">Handles design requests</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {teams.map((team) => {
                const edit = editing?.id === team.id ? editing : null;
                const rm = removing?.id === team.id ? removing : null;
                const on = switching?.id === team.id ? switching.on : team.handlesDesign;
                const open = !!edit || !!rm;
                return [
                  <tr key={team.id} class={open ? 'is-open' : undefined} data-team={team.name} data-team-design={team.handlesDesign ? 'on' : 'off'}>
                    <th scope="row">
                      <span class="cell-title">{team.name}</span>
                    </th>
                    <td class="num" data-label="Members">
                      <span>{team.members}</span>
                    </td>
                    <td data-label="Handles design requests">
                      <Switch checked={on} disabled={busy} label={`${team.name} handles design requests`} describedBy={`team-design-${team.id}`} onChange={(v) => void setDesign(team, v)} data-team-design-switch />
                      <span class="cell-sub" id={`team-design-${team.id}`}>
                        {on ? 'Members of this team can take and move design requests.' : 'Members of this team do not handle design requests.'}
                      </span>
                    </td>
                    <td data-label="Actions">
                      <span class="row-actions">
                        <button class="linkish" type="button" disabled={busy} aria-expanded={!!edit} onClick={() => { setRemoving(null); setEditing(edit ? null : { id: team.id, name: team.name }); }} aria-label={`Rename ${team.name}`}>
                          Rename
                        </button>
                        <button
                          class="linkish linkish--danger"
                          type="button"
                          disabled={busy || last}
                          title={last ? 'Keep at least one team' : undefined}
                          aria-expanded={!!rm}
                          onClick={() => { setEditing(null); setRemoving(rm ? null : { id: team.id, to: '' }); }}
                          aria-label={`Remove ${team.name}`}
                        >
                          Remove
                        </button>
                      </span>
                    </td>
                  </tr>,
                  edit && (
                    <tr key={`${team.id}-edit`}>
                      <td class="dt-panel" colSpan={4}>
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
                      </td>
                    </tr>
                  ),
                  rm && (
                    <tr key={`${team.id}-remove`}>
                      <td class="dt-panel" colSpan={4}>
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
                                  {teams
                                    .filter((t) => t.id !== team.id)
                                    .map((t) => (
                                      <option key={t.id} value={t.id}>
                                        {t.name}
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
                      </td>
                    </tr>
                  ),
                ];
              })}
            </tbody>
          </table>
        )}
        <p class="field-hint" role="status" data-teams-note>
          {note}
        </p>
      </section>
      <section class={sec}>
        <H>Add a team</H>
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
            <input type="checkbox" checked={newDesign} disabled={busy} onChange={(e) => setNewDesign(e.currentTarget.checked)} data-team-new-design />
            <span>This team handles design requests</span>
          </label>
        </form>
      </section>
    </div>
  );
}
