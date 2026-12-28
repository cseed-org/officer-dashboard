import { flattenError } from 'zod';
import type { ComponentChildren } from 'preact';
import { useMemo, useState } from 'preact/hooks';
import { AdminUserCreateRequest, type AdminUser } from '../../../lib/contracts';
import { api, fieldErrors } from '../../../lib/api/client';
import { stopsBotsText } from '../../../lib/bots';
import { can, type CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import { useApi } from '../../../lib/api/useApi';
import { PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_HELP, SCHOOL_EMAIL_LABEL, normalizeAccessEmail } from '../../../lib/accessEmail';
import { copyText } from '../../../lib/clipboard';
import { fmtDateTime, relative } from '../../../lib/format';
import { type Ask, useAsk } from '../../components/ask';
import { Drawer, useDrawerForm } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import { describe, Field } from '../../components/kit';
import { focusTeamPicker, TeamPicker } from '../../components/TeamPicker';
import { Avatar, RowMenu } from '../../components/people';
import { Async, Empty, ErrorState, errorMessage, Loading, Notice } from '../../components/states';
import { usePlace } from '../place';

/** Settings > Accounts: who has an account, what an owner or someone with Deactivate accounts may do to it, and the add-officer form. */
export default function AdminUsersView({ me }: { me: CurrentUser }) {
  const canInvite = can(me, 'invite_officers');
  const { create } = usePlace();
  const [adding, setAdding] = useState(!!create);
  const onCloseAdd = () => setAdding(false);
  const addButton = canInvite && (
    <button type="button" class="btn btn--primary" data-admin-create onClick={() => setAdding(true)}>
      <Icon name="plus" size={16} /> Add officer
    </button>
  );
  const canDeactivate = can(me, 'deactivate_accounts');
  const canList = canDeactivate || can(me, 'edit_officers');
  const state = useApi('adminUsers', {}, null, canList);
  const sync = useApi('accessSyncStatus', {}, null, can(me, 'approve_sign_in_changes'));
  const [notice, setNotice] = useState<{ tone: 'positive' | 'negative'; text: string; n: number; carried?: string } | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [q, setQ] = useState('');
  const [showInactive, setShowInactive] = useState(false);
  const ask = useAsk((of) => {
    const u = state.data?.users.find((x) => x.id === of);
    return [me.isOwner, canDeactivate, can(me, 'edit_officers'), u?.name, u?.active, u?.isOwner];
  });

  const patch = async (u: AdminUser, body: { active?: boolean }, msg: string) => {
    if (state.status !== 'ready' || busyId !== null) return;
    setBusyId(u.id);
    setNotice(null);
    try {
      const { user } = await api('adminUserUpdate', { params: { id: u.id }, body });
      state.set((d) => ({ users: d.users.map((x) => (x.id === user.id ? user : x)) }));
      setNotice({ tone: 'positive', text: msg, n: Date.now() });
    } catch (e) {
      setNotice({ tone: 'negative', text: errorMessage(e), n: Date.now() });
    } finally {
      setBusyId(null);
    }
  };

  const copyId = (u: AdminUser) => {
    const said = (text: string, tone: 'positive' | 'negative') => setNotice({ tone, text, n: Date.now() });
    // No clipboard (an http address, a refused permission): the ID itself, to copy by hand.
    const failed = () => said(`That couldn’t be copied. ${u.name}’s Discord ID is ${u.discordId}.`, 'negative');
    void copyText(u.discordId).then((ok) => (ok ? said(`Copied ${u.name}’s Discord ID.`, 'positive') : failed()));
  };

  // Only the Officers page turns a former officer's account on, because it also gives them a team.
  const sayFormer = (u: AdminUser) =>
    setNotice({ tone: 'negative', text: `${u.name} is a former officer, so their account can’t be turned on here. Someone with Edit officers and Deactivate accounts can choose “Make officer again” on their page in Officers.`, n: Date.now() });

  const ownership = async (u: AdminUser, action: 'add' | 'remove' | 'transfer') => {
    const [title, body, button] = action === 'transfer'
      ? [`Transfer ownership to ${u.name}?`, 'They become an owner and you stop being one; your teams then determine your permissions. Other co-owners keep their access.', 'Transfer ownership']
      : action === 'add'
        ? [`Make ${u.name} a co-owner?`, 'Owners receive every permission, can transfer ownership and manage other owners. They stay signed in; their open pages switch on their next action.', 'Make co-owner']
        : [`Remove owner access from ${u.name}?`, 'Their teams then determine their permissions. The last owner cannot be removed.', 'Remove owner'];
    if (!(await ask({ of: u.id, title: title!, body, confirm: button!, danger: action === 'remove' }))) return;
    setBusyId(u.id); setNotice(null);
    try {
      if (action === 'transfer') await api('ownerTransfer', { body: { toUserId: u.id } });
      else await api(action === 'add' ? 'ownerAdd' : 'ownerRemove', { params: { userId: u.id } });
      state.reload();
    } catch (e) { setNotice({ tone: 'negative', text: errorMessage(e), n: Date.now() }); }
    finally { setBusyId(null); }
  };

  return (
    <div data-accounts>
      {!canList && <div class="sadd sadd--end">{addButton}</div>}
      {notice && (
        <Notice tone={notice.tone} key={notice.n}>
          {notice.text}
          {notice.carried && (
            <span data-access-email-carried>
              {' '}Their school email, {notice.carried}, came from their expired invite. Change it from their page in the directory if it’s wrong.
            </span>
          )}
        </Notice>
      )}
      {canList && <Async state={state} loading={<Loading rows={5} label="Loading officers" />}>
        {(d) => (
          <UserList
            addButton={addButton}
            users={d.users}
            meId={me.id}
            canDeactivate={canDeactivate}
            canSeeBots={canDeactivate && can(me, 'edit_officers')}
            isOwner={me.isOwner}
            ownership={ownership}
            ask={ask}
            busyId={busyId}
            patch={patch}
            sayFormer={sayFormer}
            copyId={copyId}
            q={q}
            setQ={setQ}
            showInactive={showInactive}
            setShowInactive={setShowInactive}
          />
        )}
      </Async>}

      <Drawer id="add-officer" open={adding && canInvite} onClose={onCloseAdd} title="Add an officer">
        <AddUser
          me={me}
          onAdded={(u, typedAccess) => {
            if (state.status === 'ready') state.set({ users: [...state.data.users, u] });
            // The server keeps an expired invite's email when the form left the field empty.
            const carried = !typedAccess && u.schoolEmail ? u.schoolEmail : undefined;
            // Whether Cloudflare will send them a code yet depends on the sign-in list sync.
            const s = sync.status === 'ready' ? sync.data : null;
            const code = !s ? '' : !s.configured
              ? ' Add their school email to the Officers group in Cloudflare by hand, or they get no sign-in code.'
              : !s.started
                ? ' They get no sign-in code until someone with Approve sign-in changes approves the first sync.'
                : s.paused
                  ? ' They get no sign-in code until someone with Approve sign-in changes resumes the paused sync.'
                  : '';
            setNotice({ tone: 'positive', text: `${u.name} can now sign in with Discord. They’ll set up their profile first.${code}`, n: Date.now(), carried });
            onCloseAdd();
          }}
        />
      </Drawer>
    </div>
  );
}

function UserList({
  addButton,
  users,
  meId,
  canDeactivate,
  canSeeBots,
  isOwner,
  ownership,
  ask,
  busyId: savingId,
  patch,
  sayFormer,
  copyId,
  q,
  setQ,
  showInactive,
  setShowInactive,
}: {
  addButton: ComponentChildren;
  users: AdminUser[];
  meId: string;
  canDeactivate: boolean;
  canSeeBots: boolean;
  isOwner: boolean;
  ownership: (u: AdminUser, action: 'add' | 'remove' | 'transfer') => void;
  ask: Ask;
  busyId: string | null;
  patch: (u: AdminUser, body: { active?: boolean }, msg: string) => void;
  sayFormer: (u: AdminUser) => void;
  copyId: (u: AdminUser) => void;
  q: string;
  setQ: (s: string) => void;
  showInactive: boolean;
  setShowInactive: (b: boolean) => void;
}) {
  const [checking, setChecking] = useState<string | null>(null);
  const busyId = savingId ?? checking;
  const checkBots = async (id: string) => {
    setChecking(id);
    try {
      return await api('officerActivity', { params: { id }, signal: AbortSignal.timeout(10_000) });
    } catch { return undefined; }
    finally { setChecking(null); }
  };
  const inactive = users.filter((u) => !u.active).length;
  const term = q.trim().toLowerCase();
  const rows = useMemo(
    () =>
      [...users]
        .filter((u) => showInactive || u.active)
        .filter((u) => !term || [u.name, u.title ?? '', u.discordId].some((s) => s.toLowerCase().includes(term)))
        .sort((a, b) => Number(b.active) - Number(a.active) || a.name.localeCompare(b.name)),
    [users, showInactive, term],
  );
  const active = users.length - inactive;
  // The server refuses removing the last owner, so the menu doesn't offer it.
  const lastOwner = users.filter((u) => u.isOwner && u.active).length <= 1;

  return (
    <>
      <div class="sadd">
        <label class="st-search">
          <span class="visually-hidden">Search accounts</span>
          <Icon name="search" size={14} />
          <input id="officer-search" class="input" type="search" placeholder="Name, title or ID" value={q} onInput={(e) => setQ(e.currentTarget.value)} />
        </label>
        {inactive > 0 && (
          <label class="check">
            <input type="checkbox" checked={showInactive} onChange={(e) => setShowInactive(e.currentTarget.checked)} />
            <span>Show deactivated</span>
          </label>
        )}
        {addButton}
      </div>
      <p class="snote" data-officer-count>
        {active} active officer{active === 1 ? '' : 's'}
        {inactive > 0 && `, ${inactive} deactivated`}
      </p>

      {users.length <= 1 && <Empty title="Only you so far">Add officers by their Discord user ID. They can sign in with Discord right away.</Empty>}
      {rows.length === 0 && users.length > 1 ? (
        <Empty title="No officers match">Nothing matches “{q.trim()}”.</Empty>
      ) : (
        rows.length > 0 && (
          <ul class="sl" aria-label="Officers" data-officers>
            {rows.map((u) => (
              <li key={u.id} class={u.active ? undefined : 'is-inactive'} data-officer={u.name}>
                <Avatar name={u.name} id={u.id} />
                <span class="sl-m">
                  <b>
                    {u.name}
                    {u.isOwner && <em>Owner</em>}
                    {u.id === meId && <em>You</em>}
                    {!u.active && <em>{u.former ? 'Former officer' : 'Deactivated'}</em>}
                  </b>
                  {u.title && <span class="people-title">{u.title}</span>}
                  {checking === u.id && <span role="status">Checking for bots using their keys…</span>}
                </span>
                <span class="sl-t" title={u.lastLoginAt ? fmtDateTime(u.lastLoginAt) : undefined}>
                  {u.lastLoginAt ? relative(u.lastLoginAt) : 'Never signed in'}
                </span>
                <span class="sl-x">
                  <RowMenu
                    label={`Actions for ${u.name}`}
                    items={[
                    { label: 'Copy Discord ID', onSelect: () => copyId(u) },
                    ...(isOwner && u.active && !(u.isOwner && lastOwner) ? [
                      { label: u.isOwner ? 'Remove owner' : 'Make co-owner', disabled: busyId !== null, onSelect: () => ownership(u, u.isOwner ? 'remove' : 'add') },
                      ...(u.id !== meId ? [{ label: 'Transfer ownership', disabled: busyId !== null, onSelect: () => ownership(u, 'transfer') }] : []),
                    ] : []),
                    ...((u.id === meId || (u.isOwner && !isOwner) || !canDeactivate)
                      ? []
                      : [
                          u.active
                            ? {
                                label: 'Deactivate',
                                danger: true,
                                onSelect: async () => {
                                  const activity = canSeeBots ? await checkBots(u.id) : undefined;
                                  const body = [
                                    "They are signed out everywhere and can't sign in until you reactivate them. Their service tokens stop working.",
                                    stopsBotsText(activity?.stopsBots, u.name, canSeeBots),
                                  ].filter(Boolean).join('\n\n');
                                  if (!(await ask({ of: u.id, title: `Deactivate ${u.name}?`, body, confirm: 'Deactivate', danger: true }))) return;
                                  void patch(u, { active: false }, `${u.name} is deactivated and signed out.`);
                                },
                              }
                            : {
                                label: 'Reactivate',
                                onSelect: async () => {
                                  if (u.former) return sayFormer(u);
                                  if (!(await ask({ of: u.id, title: `Reactivate ${u.name}?`, body: 'They can sign in with Discord again.', confirm: 'Reactivate' }))) return;
                                  void patch(u, { active: true }, `${u.name} is active again.`);
                                },
                              },
                        ]).map((item) => ({ ...item, disabled: busyId !== null }))
                    ]}
                  />
                </span>
              </li>
            ))}
          </ul>
        )
      )}
    </>
  );
}

function AddUser({ me, onAdded }: { me: CurrentUser; onAdded: (u: AdminUser, typedAccess: boolean) => void }) {
  const empty = { discordId: '', name: '', subteamIds: [] as string[], title: '', email: '', schoolEmail: '', personalEmail: '' };
  const lookups = useApi('subteamsList');
  const subteams = lookups.status === 'ready' ? lookups.data.subteams : [];
  const [f, setF] = useState(empty);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (k: Exclude<keyof typeof f, 'subteamIds'>, v: string) => setF((s) => ({ ...s, [k]: v }));
  const { close } = useDrawerForm(Object.values(f).some((v) => v.length > 0), busy);
  if (lookups.status === 'error') return <ErrorState error={lookups.error} onRetry={lookups.reload} />;
  if (lookups.status === 'loading') return <Loading label="Loading teams" />;
  const focusFirst = (wrong: Record<string, string>) => {
    const first = (['discordId', 'name', 'subteamIds', 'title', 'email', 'schoolEmail', 'personalEmail'] as const).find((k) => wrong[k]);
    if (first === 'subteamIds') focusTeamPicker('au-subteam');
    else if (first) document.getElementById(`au-${first === 'discordId' ? 'discord' : first === 'schoolEmail' ? 'school' : first === 'personalEmail' ? 'personal' : first}`)?.focus();
  };

  return (
    <form
      class="form form--stack"
      noValidate
      onSubmit={async (e) => {
        e.preventDefault();
        setError(null);
        if (subteams.some((team) => f.subteamIds.includes(team.id) && teamAssignmentReason(me, team))) {
          setErrors({ subteamIds: 'Choose teams whose permissions you hold.' });
          focusTeamPicker('au-subteam');
          return;
        }
        const parsed = AdminUserCreateRequest.safeParse({
          discordId: f.discordId.trim(),
          name: f.name,
          subteamIds: f.subteamIds,
          title: f.title.trim() || null,
          email: f.email.trim() || null,
          // Required. Left out when empty: the server then keeps an expired invite's emails for
          // this Discord ID, and refuses (a field error below) when there is none to keep.
          ...(normalizeAccessEmail(f.schoolEmail) ? { schoolEmail: normalizeAccessEmail(f.schoolEmail) } : {}),
          ...(normalizeAccessEmail(f.personalEmail) ? { personalEmail: normalizeAccessEmail(f.personalEmail) } : {}),
        });
        if (!parsed.success) {
          const fe = flattenError(parsed.error).fieldErrors as Record<string, string[] | undefined>;
          const next = Object.fromEntries(Object.entries(fe).map(([k, v]) => [k, k === 'name' ? 'Enter their name.' : k === 'email' || k === 'schoolEmail' || k === 'personalEmail' ? 'That is not an email address.' : k === 'subteamIds' ? 'Choose at least one team.' : v![0]!]));
          setErrors(next);
          focusFirst(next);
          return;
        }
        setErrors({});
        setBusy(true);
        try {
          const { user } = await api('adminUserCreate', { body: parsed.data });
          onAdded(user, !!normalizeAccessEmail(f.schoolEmail));
          setF(empty);
        } catch (err) {
          const fe = fieldErrors(err);
          setErrors(fe);
          focusFirst(fe);
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <Field id="au-discord" label={<>Discord user ID <span class="field-req">(required)</span></>} error={errors.discordId} hint="In Discord: Settings → Advanced → Developer Mode, then right-click the person → Copy User ID.">
        <input class="input mono" inputMode="numeric" autoComplete="off" {...describe('au-discord', errors.discordId, true)} value={f.discordId} onInput={(e) => set('discordId', e.currentTarget.value)} />
      </Field>
      <Field id="au-name" label={<>Name <span class="field-req">(required)</span></>} error={errors.name}>
        <input class="input" autoComplete="off" {...describe('au-name', errors.name)} value={f.name} onInput={(e) => set('name', e.currentTarget.value)} />
      </Field>
      <TeamPicker
        id="au-subteam"
        label={<>Teams <span class="field-req">(required)</span></>}
        teams={subteams}
        blockedReason={(team) => teamAssignmentReason(me, team)}
        value={f.subteamIds}
        error={errors.subteamIds}
        hint="They confirm them during setup, before the rest of the dashboard opens."
        onChange={(ids) => setF((s) => ({ ...s, subteamIds: ids }))}
      />
      <Field id="au-title" label="Title" error={errors.title}>
        <input class="input" placeholder="e.g. VP Events" {...describe('au-title', errors.title)} value={f.title} onInput={(e) => set('title', e.currentTarget.value)} />
      </Field>
      <Field id="au-email" label="Email" error={errors.email} hint="Where their calendar invitations go. They can choose another address later.">
        <input class="input" type="email" autoComplete="off" {...describe('au-email', errors.email, true)} value={f.email} onInput={(e) => set('email', e.currentTarget.value)} />
      </Field>
      <Field id="au-school" label={<>{SCHOOL_EMAIL_LABEL} <span class="field-req">(required)</span></>} error={errors.schoolEmail} hint={SCHOOL_EMAIL_HELP}>
        <input class="input" type="email" required aria-required="true" autoComplete="off" {...describe('au-school', errors.schoolEmail, true)} value={f.schoolEmail} onInput={(e) => set('schoolEmail', e.currentTarget.value)} data-school-email />
      </Field>
      <Field id="au-personal" label={PERSONAL_EMAIL_LABEL} error={errors.personalEmail}>
        <input class="input" type="email" autoComplete="off" {...describe('au-personal', errors.personalEmail)} value={f.personalEmail} onInput={(e) => set('personalEmail', e.currentTarget.value)} data-personal-email />
      </Field>
      {error && <Notice tone="negative">{error}</Notice>}
      <div class="form-actions">
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'Adding…' : 'Add officer'}
        </button>
        <button type="button" class="btn btn--text" onClick={close} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}
