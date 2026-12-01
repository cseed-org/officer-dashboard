import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { TeamUsage, type Team } from '../../lib/contracts';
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
 * can't be removed (true once organization setup is complete).
 */
export function TeamsPanel({ onChange, keepLast = true }: { onChange?: (teams: Team[]) => void; keepLast?: boolean }) {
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

  return (
    <div class="teams" data-teams>
      <ul class="teams-list">
        {teams.map((team) => {
          const edit = editing?.id === team.id ? editing : null;
          const rm = removing?.id === team.id ? removing : null;
          return (
            <li class="teams-row" key={team.id} data-team={team.name} data-team-design={team.handlesDesign ? 'on' : 'off'}>
              {edit ? (
                <form class="teams-edit" onSubmit={rename} noValidate>
                  <label class="visually-hidden" for={`team-name-${team.id}`}>
                    New name for {team.name}
                  </label>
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
                  <button class="btn btn--small btn--primary" type="submit" disabled={busy}>
                    Save
                  </button>
                  <button class="btn btn--small" type="button" disabled={busy} onClick={() => setEditing(null)}>
                    Cancel
                  </button>
                  {edit.error && (
                    <p class="field-error" id={`team-name-${team.id}-error`} role="alert">
                      {edit.error}
                    </p>
                  )}
                </form>
              ) : (
                <div class="teams-line">
                  <span class="teams-name">
                    <strong>{team.name}</strong>
                    <span class="teams-sub">
                      {plural(team.members, 'member')}
                      {team.handlesDesign && ' · handles design requests'}
                    </span>
                  </span>
                  <span class="action-row">
                      <button class="btn btn--small" type="button" disabled={busy} onClick={() => { setRemoving(null); setEditing({ id: team.id, name: team.name }); }} aria-label={`Rename ${team.name}`}>
                        Rename
                      </button>
                      <button
                        class="btn btn--small btn--danger"
                        type="button"
                        disabled={busy || last}
                        title={last ? 'Keep at least one team' : undefined}
                        onClick={() => { setEditing(null); setRemoving({ id: team.id, to: '' }); }}
                        aria-label={`Remove ${team.name}`}
                      >
                        Remove
                      </button>
                  </span>
                </div>
              )}
              {!edit && (
                <label class="check teams-design">
                  <input type="checkbox" role="switch" checked={switching?.id === team.id ? switching.on : team.handlesDesign} disabled={busy} onChange={(e) => void setDesign(team, e.currentTarget.checked)} data-team-design-switch />
                  <span>
                    Handles design requests
                    <span class="muted small check-sub">Members can take and move design requests.</span>
                  </span>
                </label>
              )}
              {rm && (
                <div class="teams-remove notice notice--attention" role="group" aria-label={`Remove ${team.name}`}>
                  {rm.usage ? (
                    <>
                      <p>
                        {team.name} still has {usageText(rm.usage)}. People and invites with another team just lose this one. Choose the team that takes its events and anyone left with no team.
                      </p>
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
                    </>
                  ) : (
                    <p>Remove {team.name}?</p>
                  )}
                  {rm.error && (
                    <p class="field-error" role="alert">
                      {rm.error}
                    </p>
                  )}
                  <div class="action-row">
                    <button class="btn btn--small btn--danger" type="button" disabled={busy || (!!rm.usage && !rm.to)} onClick={() => void remove(team, rm.usage ? rm.to : '')} data-team-remove-confirm>
                      {rm.usage ? 'Move and remove' : 'Remove team'}
                    </button>
                    <button class="btn btn--small" type="button" disabled={busy} onClick={() => setRemoving(null)}>
                      Cancel
                    </button>
                  </div>
                </div>
              )}
            </li>
          );
        })}
      </ul>
      <form class="teams-add" onSubmit={add} noValidate>
        <div class="field">
          <label class="field-label" for="team-new">
            Add a team
          </label>
          <div class="teams-add-row">
            <input
              class="input"
              id="team-new"
              ref={addInput}
              value={name}
              maxLength={NAME_MAX}
              autocomplete="off"
              placeholder="Operations, Events, Outreach…"
              aria-invalid={addError ? true : undefined}
              aria-describedby={addError ? 'team-new-error' : undefined}
              onInput={(e) => { setName(e.currentTarget.value); setAddError(''); }}
            />
            <button class="btn" type="submit" disabled={busy} data-team-add>
              Add team
            </button>
          </div>
          {addError && (
            <p class="field-error" id="team-new-error" role="alert">
              {addError}
            </p>
          )}
          <label class="check teams-design">
            <input type="checkbox" checked={newDesign} disabled={busy} onChange={(e) => setNewDesign(e.currentTarget.checked)} data-team-new-design />
            <span>This team handles design requests</span>
          </label>
        </div>
      </form>
      <p class="field-hint" role="status" data-teams-note>
        {note}
      </p>
    </div>
  );
}
