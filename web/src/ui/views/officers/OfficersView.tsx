import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useApi, useLastData } from '../../../lib/api/useApi';
import type { Contact, Officer } from '../../../lib/contracts';
import { AccessSyncAttentionLine } from '../../settings/panels/AccessSyncPanel';
import { can, type CurrentUser } from '../../../lib/session';
import { currentParams, navigate, setParams, useSearch } from '../../../lib/nav';
import { usePersonParam } from '../../components/PersonDrawer';
import { sortBy, sortHeaders, type Sort } from '../../components/PeopleTable';
import { useAsk } from '../../components/ask';
import { Icon } from '../../components/Icon';
import { DataTable, PageActions } from '../../components/kit';
import { Toolbar, ToolbarSearch, ToolbarSelect } from '../../components/Toolbar';
import { ErrorState, errorMessage, Loading, Notice } from '../../components/states';
import { type OfficerSort, sinceOf, sortOfficers, officerColumns } from './columns';
import { type DirectoryRow, directoryColumns, formerRows, officerRow } from './formerPeople';
import { type SignInIssue, SignInAttentionList } from './SignInIssues';
import { type InvitePrefill, InviteDialog } from './InviteDialog';
import { recentInvites, InvitesSection } from './InvitesSection';
import { InviteGroupDialog } from './InviteGroupDialog';
import { InviteGroupDrawer } from './InviteGroupDrawer';
import { InviteGroupsSection } from './InviteGroupsSection';
import { addedNote, type GroupOutcome } from './groups';
import { OfficerDrawer } from './OfficerDrawer';
import { supportColumns, SupportDrawer } from './SupportContacts';
import { MyProfileDrawer } from './MyProfileDrawer';
import './officers.css';
import './invite-groups.css';

export default function OfficersView({ me, section = 'directory', onInviteCount }: {
  me: CurrentUser;
  section?: 'directory' | 'invites';
  /** How many invites the Invites tab lists, for the tab's count. */
  onInviteCount?: (count: number) => void;
}) {
  const list = useApi('officersList');
  const teams = useApi('subteamsList');
  const canInvite = can(me, 'invite_officers');
  const canSync = can(me, 'approve_sign_in_changes');
  const invitesState = useApi('invitesList', {}, null, canInvite);
  const syncState = useApi('accessSyncStatus', {}, null, canSync);
  const sync = syncState.status === 'ready' ? syncState.data : null;
  const invites = invitesState.status === 'ready' ? invitesState.data : null;
  const groupsState = useApi('inviteGroupsList', {}, null, canInvite);
  const inviteGroups = useLastData(groupsState);
  const loadInvites = () => {
    invitesState.reload();
    groupsState.reload();
  };
  useEffect(() => {
    if (invites) onInviteCount?.(recentInvites(invites.invites).length + (inviteGroups?.groups.length ?? 0));
  }, [invites, inviteGroups]);
  const [q, setQ] = useState('');
  const [team, setTeam] = useState('');
  const [sort, setSort] = useState<Sort<OfficerSort> | null>({ key: 'name', dir: 'asc' });
  const person = usePersonParam();
  // `?invite=new`, or the id of an invite to send again: in the address, so a search result, a
  // link or Back asks before it takes the form away.
  const search = useSearch();
  const inviting = search.get('invite');
  const [prefill, setPrefill] = useState<InvitePrefill | null>(null);
  useEffect(() => {
    if (!inviting || inviting === 'new') return setPrefill(null);
    if (prefill?.id === inviting) return; // sending it changes the list, not the form
    const i = invites?.invites.find((invite) => invite.id === inviting);
    if (i) setPrefill({ id: i.id, name: i.name, discordId: i.discordId, subteamIds: i.subteams.map((t) => t.id), schoolEmail: i.schoolEmail, personalEmail: i.personalEmail });
  }, [inviting, invites]);
  // After a reload on the form, it waits to hear whether the Discord bot is set up: it ticks that
  // way of sending when it opens.
  const invitesAsked = useRef(false);
  if (invitesState.status !== 'loading') invitesAsked.current = true;
  const inviteOpen = inviting === 'new' ? !prefill && invitesAsked.current : !!inviting && prefill?.id === inviting;
  // `?group=new`, or the id of a group invite. What the last change to it did shows until it closes.
  const groupParam = search.get('group');
  const group = inviteGroups?.groups.find((g) => g.id === groupParam) ?? null;
  const [outcome, setOutcome] = useState<GroupOutcome | null>(null);
  const closeGroup = () => {
    setOutcome(null);
    if (groupParam) setParams({ group: null }, { replace: true });
  };
  // My profile is in the address too (`?profile=me`), over whatever panel it was opened from.
  const mine = search.get('profile') === 'me';
  const showMine = (show: boolean) => {
    if ((currentParams().get('profile') === 'me') === show) return; // the address already moved on
    const state = history.state; // the panel under it still closes with Back
    setParams({ profile: show ? 'me' : null }, { replace: true });
    history.replaceState(state, '', location.href);
  };
  const ask = useAsk();

  const supportList = useApi('contactsList', { query: { type: 'club_support' } });
  // Officers can rename the type; its id stays.
  const types = useApi('contactTypesList').data?.items ?? [];
  const supportName = types.find((t) => t.id === 'club_support')?.name ?? 'Club Support';
  const loaded = useLastData(list);
  const officers = loaded?.officers ?? [];
  const needle = q.trim().toLowerCase();
  const shown = (o: Officer) => {
    if (needle && ![o.name, o.preferredName ?? '', o.title ?? '', o.schoolEmail ?? '', o.personalEmail ?? ''].some((v) => v.toLowerCase().includes(needle))) return false;
    if (team && !o.subteams.some((t) => t.id === team)) return false;
    return true;
  };
  const filtered = useMemo(() => officers.filter(shown), [officers, needle, team]);
  const supportAll = supportList.status === 'ready' ? supportList.data.items : [];
  const support = sortBy(
    supportAll.filter((c) => !team && (!needle || [c.name, c.org, c.role, c.email].some((v) => v.toLowerCase().includes(needle)))),
    sort?.key === 'name' ? sort : null,
    (c) => c.name,
  );

  const failed = list.status === 'error' ? list : teams.status === 'error' ? teams : null;
  if (!loaded || !teams.data) return failed ? <ErrorState error={failed.error} onRetry={failed.reload} /> : <Loading rows={8} label="Loading officers" />;
  const { subteams } = teams.data;
  const { canManage, signInAttention = [] } = loaded;
  const removed = canSync ? officers.filter((o) => o.active && o.access?.state === 'removed_by_hand') : [];
  const signInIssues: SignInIssue[] = [...signInAttention, ...removed.map((o) => ({ kind: 'removed' as const, userId: o.id, name: o.name }))];
  const activeRows = sortOfficers(filtered.filter((o) => o.active), sort);
  const ex = sortBy(formerRows(loaded.formerPeople ?? [], officers, shown, needle, team), sort, (r, k) => (k === 'name' ? r.name : r.officer ? sinceOf(r.officer) : null));
  const active = officers.filter((o) => o.active).length;
  const current = officers.find((o) => o.id === person.personId) ?? null;
  const accessState = current?.access?.state;
  const syncOn = sync?.configured ?? (!!accessState && accessState !== 'sync_off');
  const syncPhase = !syncOn ? 'off'
    : sync?.paused || accessState === 'paused' ? 'paused'
    : (sync && !sync.started) || accessState === 'not_started' ? 'not_started'
    : sync?.held || accessState === 'held' ? 'held' : 'running';
  const currentSupport = current ? null : (supportAll.find((c) => c.id === person.personId) ?? null);
  const filtering = !!(q || team);
  const refresh = () => {
    list.reload();
    if (canInvite) loadInvites();
    if (canSync) syncState.reload();
  };
  const clearFilters = () => {
    setQ('');
    setTeam('');
  };
  // Somebody without an account opens as the member they are.
  const open = (r: DirectoryRow) => (r.officer ? person.open(r.officer.id) : navigate(`/members?person=${encodeURIComponent(r.id)}`));
  const columns = directoryColumns(officerColumns({ me, canManage, sortHeader: sortHeaders(sort, setSort), open: person.open }), open);
  const groups = [
    { id: 'officers', label: 'Officers', rows: activeRows.map(officerRow), empty: filtering ? 'No officers match.' : 'No officers yet.' },
    ...(canManage || ex.length ? [{ id: 'ex-officers', label: 'Former officers', rows: ex, empty: filtering ? 'No former officers match.' : 'No former officers.' }] : []),
  ];

  return (
    <div class="tidy tidy-people" data-officers>
      <PageActions>
        {canInvite && (
          <button type="button" class="btn btn--primary" data-open-invite onClick={() => setParams({ invite: 'new' })}>
            <Icon name="plus" size={16} /><span>Invite officer</span>
          </button>
        )}
        {canInvite && (
          <button type="button" class="btn" data-open-group onClick={() => setParams({ group: 'new' })}>
            <Icon name="users" size={16} /><span>Invite a group</span>
          </button>
        )}
      </PageActions>
      {failed && (
        <Notice tone="negative">
          The officers could not be loaded again, so this page may be out of date: {errorMessage(failed.error)}{' '}
          <button type="button" class="btn btn--small" onClick={refresh}>Try again</button>
        </Notice>
      )}
      {section === 'directory' && <SignInAttentionList items={signInIssues} onOpen={person.open} />}
      {canSync && section === 'directory' && <AccessSyncAttentionLine s={sync} />}
      {section === 'directory' && (
        <div class="officers-split-wrap">
          <div class="officers-split">
            <section class="tidy-card" data-people-card="officers" data-directory aria-label="Directory">
              <div class="tidy-card-tools">
                <Toolbar filters={{ id: 'officer-filters', on: Number(!!team), clear: filtering ? clearFilters : undefined, controls: <>
                  <ToolbarSelect wide aria-label="Team" data-filter-set={team || undefined} value={team} onChange={(e) => setTeam(e.currentTarget.value)}>
                    <option value="">All teams</option>
                    {subteams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                  </ToolbarSelect>
                </> }}>
                  <ToolbarSearch id="officer-search" label="Find a person" value={q} placeholder="Name, title or email" onInput={setQ} data={{ 'data-officer-search': '' }} />
                </Toolbar>
              </div>
              <DataTable<DirectoryRow> compact="people" caption="Officers directory" rows={[]} groups={groups}
                columns={columns} rowKey={(r) => r.id}
                rowData={(r) => ({ 'data-person-row': r.id, ...(r.officer ? { 'data-officer': r.id } : {}) })}
                onOpen={open}
              />
              <p class="list-foot" data-officer-count>
                <span>{active} active {active === 1 ? 'officer' : 'officers'} · {subteams.length} {subteams.length === 1 ? 'team' : 'teams'}</span>
              </p>
            </section>
            <section class="tidy-card" data-people-card="support" data-section="club-support" aria-labelledby="support-title">
              <div class="support-head">
                <h2 id="support-title">{supportName} contacts <span class="tab-count">{support.length}</span></h2>
                <a href="/contacts?tab=support">Manage in Contacts</a>
              </div>
              {support.length ? (
                <DataTable<Contact> compact="people" caption={`${supportName} contacts`} rows={support} columns={supportColumns(person.open)} rowKey={(c) => c.id}
                  rowData={(c) => ({ 'data-person-row': c.id, 'data-support': c.id })} onOpen={(c) => person.open(c.id)} />
              ) : supportList.status === 'loading' ? <Loading label="Loading support contacts" />
                : supportList.status === 'error' ? <ErrorState error={supportList.error} onRetry={supportList.reload} />
                : <p class="support-none">{filtering ? `No ${supportName} contacts match.` : <>Give a contact the type {supportName} in <a href="/contacts?tab=support">External Contacts</a>.</>}</p>}
            </section>
          </div>
        </div>
      )}

      {section === 'invites' && canInvite && invitesState.status === 'loading' && <Loading label="Loading invites" />}
      {section === 'invites' && canInvite && invitesState.status === 'error' && <ErrorState error={invitesState.error} onRetry={loadInvites} />}
      {section === 'invites' && canInvite && groupsState.status === 'error' && <ErrorState error={groupsState.error} onRetry={groupsState.reload} />}
      {section === 'invites' && canInvite && inviteGroups && <InviteGroupsSection groups={inviteGroups.groups} onOpen={(id) => setParams({ group: id })} />}
      {section === 'invites' && canInvite && invites && (
        <InvitesSection
          me={me}
          invites={invites.invites}
          dmConfigured={invites.dmConfigured}
          onChanged={refresh}
          ask={ask}
          subteams={subteams}
          officers={officers}
          onResend={(i) => setParams({ invite: i.id })}
        />
      )}

      {currentSupport ? (
        <SupportDrawer contact={currentSupport} types={types} typeName={supportName} onClose={person.close} />
      ) : (
        <OfficerDrawer
          officer={section === 'directory' ? current : null}
          issues={signInIssues.filter((issue) => issue.userId === current?.id)}
          me={me}
          subteams={subteams}
          onClose={person.close}
          onChanged={refresh}
          ask={ask}
          onEditMine={() => showMine(true)}
          syncOn={syncOn}
          syncPhase={syncPhase}
        />
      )}
      {canInvite && (
        <InviteDialog
          me={me}
          open={inviteOpen}
          onClose={() => inviting && setParams({ invite: null }, { replace: true })}
          subteams={subteams}
          dmConfigured={invites?.dmConfigured ?? null}
          prefill={prefill}
          officers={officers}
          onSent={refresh}
        />
      )}
      {canInvite && inviteGroups && (
        <>
          <InviteGroupDialog
            me={me}
            open={groupParam === 'new'}
            setup={inviteGroups}
            subteams={subteams}
            // It closes once the link is made too, and the address then names the group.
            onClose={() => currentParams().get('group') === 'new' && setParams({ group: null }, { replace: true })}
            onCreated={(r) => {
              const g = r.group!;
              groupsState.set((d) => ({ ...d, groups: [g, ...d.groups.filter((x) => x.id !== g.id)] }));
              setOutcome({ note: addedNote(g.people.length, r.access), skipped: r.skipped, access: r.access });
              setParams({ group: g.id }, { replace: true });
              refresh();
            }}
          />
          <InviteGroupDrawer me={me} group={group} syncOn={inviteGroups.accessSync} outcome={outcome} setOutcome={setOutcome} ask={ask} onClose={closeGroup} onChanged={refresh} />
        </>
      )}
      <MyProfileDrawer
        open={mine}
        onClose={() => showMine(false)}
        onSaved={list.reload}
      />
    </div>
  );
}
