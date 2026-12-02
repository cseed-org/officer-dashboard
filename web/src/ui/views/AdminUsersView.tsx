import { flattenError } from 'zod';
import { useMemo, useState } from 'preact/hooks';
import { AdminUserCreateRequest, type AdminUser } from '../../lib/contracts';
import { api, fieldErrors } from '../../lib/api/client';
import { can, type CurrentUser } from '../../lib/session';
import { teamAssignmentReason } from '../../lib/teamPermissions';
import { useApi } from '../../lib/api/useApi';
import { PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_HELP, SCHOOL_EMAIL_LABEL, normalizeAccessEmail } from '../../lib/accessEmail';
import { fmtDateTime, relative } from '../../lib/format';
import { Drawer } from '../components/Drawer';
import { describe, Field } from '../components/kit';
import { focusTeamPicker, TeamPicker } from '../components/TeamPicker';
import { Avatar, CopyText, RowMenu } from '../components/people';
import { Async, Empty, ErrorState, errorMessage, Loading, Notice } from '../components/states';

/** Officer account access and the add-officer form. */
export default function AdminUsersView({ me, adding, onCloseAdd }: { me: CurrentUser; adding: boolean; onCloseAdd: () => void }) {
  const canDeactivate = can(me, 'deactivate_accounts');
  const canList = canDeactivate || can(me, 'edit_officers');
  const state = useApi('adminUsers', {}, null, canList);
  const sync = useApi('accessSyncStatus', {}, null, can(me, 'approve_sign_in_changes'));
  const [notice, setNotice] = useState<{ tone: 'positive' | 'negative'; text: string; n: number; carried?: string } | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [q, setQ] = useState('');
  const [showInactive, setShowInactive] = useState(false);

  const patch = async (u: AdminUser, body: { active?: boolean }, msg: string) => {
    if (state.status !== 'ready' || busyId !== null) return;
    setBusyId(u.id);
    setNotice(null);
    try {
      const { user } = await api('adminUserUpdate', { params: { id: u.id }, body });
      state.set({ users: state.data.users.map((x) => (x.id === user.id ? user : x)) });
      setNotice({ tone: 'positive', text: msg, n: Date.now() });
    } catch (e) {
      setNotice({ tone: 'negative', text: errorMessage(e), n: Date.now() });
    } finally {
      setBusyId(null);
    }
  };

  const ownership = async (u: AdminUser, action: 'add' | 'remove' | 'transfer') => {
    const message = action === 'transfer'
      ? `Transfer ownership to ${u.name}? They become an owner and you stop being one; your teams then determine your permissions. Other co-owners keep their access.`
      : action === 'add' ? `Make ${u.name} a co-owner? Owners receive every permission, can transfer ownership and manage other owners. They stay signed in; their open pages switch on their next action.` : `Remove owner access from ${u.name}? Their teams then determine their permissions. The last owner cannot be removed.`;
    if (!confirm(message)) return;
    setBusyId(u.id); setNotice(null);
    try {
      if (action === 'transfer') await api('ownerTransfer', { body: { toUserId: u.id } });
      else await api(action === 'add' ? 'ownerAdd' : 'ownerRemove', { params: { userId: u.id } });
      state.reload();
    } catch (e) { setNotice({ tone: 'negative', text: errorMessage(e), n: Date.now() }); }
    finally { setBusyId(null); }
  };

  return (
    <div class="stack stack--tight">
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
          <div class="list-block">
          <UserList
            users={d.users}
            meId={me.id}
            canDeactivate={canDeactivate}
            isOwner={me.isOwner}
            ownership={ownership}
            busyId={busyId}
            patch={patch}
            q={q}
            setQ={setQ}
            showInactive={showInactive}
            setShowInactive={setShowInactive}
          />
          </div>
        )}
      </Async>}

      <Drawer id="add-officer" open={adding && can(me, 'invite_officers')} onClose={onCloseAdd} title="add an officer">
        <AddUser
          me={me}
          onCancel={onCloseAdd}
          onAdded={(u, typedAccess) => {
            if (state.status === 'ready') state.set({ users: [...state.data.users, u] });
            // The server keeps an expired invite's email when the form left the field empty.
            const carried = !typedAccess && u.schoolEmail ? u.schoolEmail : undefined;
            // Whether Cloudflare will send them a code yet depends on the sign-in list sync.
            const s = sync.status === 'ready' ? sync.data : null;
            const code = !s ? '' : !s.configured
              ? ' The dashboard isn’t managing the Cloudflare sign-in list on this server, so they will not get a sign-in code until you add their school email to the Officers group in Cloudflare by hand.'
              : !s.started
                ? ' They will not get a sign-in code until someone with Approve sign-in changes approves the first sync of the sign-in list (Officers page, Cloudflare access).'
                : s.paused
                  ? ' They will not get a sign-in code until someone with Approve sign-in changes resumes the sign-in list sync.'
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
  users,
  meId,
  canDeactivate,
  isOwner,
  ownership,
  busyId,
  patch,
  q,
  setQ,
  showInactive,
  setShowInactive,
}: {
  users: AdminUser[];
  meId: string;
  canDeactivate: boolean;
  isOwner: boolean;
  ownership: (u: AdminUser, action: 'add' | 'remove' | 'transfer') => void;
  busyId: string | null;
  patch: (u: AdminUser, body: { active?: boolean }, msg: string) => void;
  q: string;
  setQ: (s: string) => void;
  showInactive: boolean;
  setShowInactive: (b: boolean) => void;
}) {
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
      <div class="toolbar list-toolbar">
        <span class="toolbar-count" data-officer-count>
          {active} active officer{active === 1 ? '' : 's'}
          {inactive > 0 && <span class="muted"> · {inactive} deactivated</span>}
        </span>
        <div class="toolbar-actions">
          {inactive > 0 && (
            <label class="toggle">
              <input type="checkbox" checked={showInactive} onChange={(e) => setShowInactive(e.currentTarget.checked)} />
              show deactivated
            </label>
          )}
          <div class="toolbar-search">
            <label class="visually-hidden" for="officer-search">
              Search officers
            </label>
            <input id="officer-search" class="input" type="search" placeholder="search name, title or id" value={q} onInput={(e) => setQ(e.currentTarget.value)} />
          </div>
        </div>
      </div>

      {users.length <= 1 && <Empty title="Only you so far">Add officers by their Discord user id. They can sign in with Discord right away.</Empty>}
      {rows.length === 0 && users.length > 1 ? (
        <Empty title="No officers match">Nothing matches “{q.trim()}”.</Empty>
      ) : (
        rows.length > 0 && (
          <div class="table-wrap">
            <table class="dt dt--people" data-officers>
              <caption class="visually-hidden">Officers</caption>
              <thead>
                <tr>
                  <th scope="col">officer</th>
                  <th scope="col" class="people-seen">last sign-in</th>
                  <th scope="col" class="people-menu">
                    <span class="visually-hidden">actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((u) => (
                  <tr key={u.id} class={u.active ? undefined : 'is-inactive'} data-officer={u.name}>
                    <td class="people-who-cell">
                      <span class="people-who">
                      <Avatar name={u.name} id={u.id} />
                      <span class="people-text">
                        <span class="cell-title">
                          {u.name}
                          {u.isOwner && <span class="tag">Owner</span>}
                          {u.id === meId && <span class="muted small"> (you)</span>}
                          {!u.active && <span class="tag">deactivated</span>}
                        </span>
                        <span class="cell-sub">
                          {u.title && <span class="people-title">{u.title}</span>}
                          <CopyText text={u.discordId} label="Discord id" />
                        </span>
                      </span>
                      </span>
                    </td>
                    <td class="people-seen">
                      <span class="small muted" title={u.lastLoginAt ? fmtDateTime(u.lastLoginAt) : undefined}>
                        {u.lastLoginAt ? relative(u.lastLoginAt) : 'never signed in'}
                      </span>
                    </td>
                    <td class="people-menu">
                      <RowMenu
                        label={`Actions for ${u.name}`}
                        items={[
                          ...(isOwner && u.active && !(u.isOwner && lastOwner) ? [
                            { label: u.isOwner ? 'Remove owner' : 'Make co-owner', disabled: busyId !== null, onSelect: () => ownership(u, u.isOwner ? 'remove' : 'add') },
                            ...(u.id !== meId ? [{ label: 'Transfer ownership', disabled: busyId !== null, onSelect: () => ownership(u, 'transfer') }] : []),
                          ] : []),
                          ...((u.id === meId || (u.isOwner && !isOwner) || !canDeactivate)
                            ? []
                            : [
                                u.active
                                  ? {
                                      label: 'deactivate',
                                      danger: true,
                                      onSelect: () => {
                                        if (!confirm(`Deactivate ${u.name}? They are signed out everywhere and can't sign in until you reactivate them.`)) return;
                                        patch(u, { active: false }, `${u.name} is deactivated and signed out.`);
                                      },
                                    }
                                  : {
                                      label: 'reactivate',
                                      onSelect: () => {
                                        if (!confirm(`Reactivate ${u.name}? They can sign in with Discord again.`)) return;
                                        patch(u, { active: true }, `${u.name} is active again.`);
                                      },
                                    },
                              ]).map((item) => ({ ...item, disabled: busyId !== null }))
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
      )}
    </>
  );
}

function AddUser({ me, onAdded, onCancel }: { me: CurrentUser; onAdded: (u: AdminUser, typedAccess: boolean) => void; onCancel: () => void }) {
  const empty = { discordId: '', name: '', subteamIds: [] as string[], title: '', email: '', schoolEmail: '', personalEmail: '' };
  const lookups = useApi('subteamsList');
  const subteams = lookups.status === 'ready' ? lookups.data.subteams : [];
  const [f, setF] = useState(empty);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (k: Exclude<keyof typeof f, 'subteamIds'>, v: string) => setF((s) => ({ ...s, [k]: v }));
  if (lookups.status === 'error') return <ErrorState error={lookups.error} onRetry={lookups.reload} />;
  if (lookups.status === 'loading') return <Loading label="Loading teams" />;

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
          const first = ['discordId', 'name', 'subteamIds', 'title', 'email', 'schoolEmail', 'personalEmail'].find((k) => next[k]);
          if (first === 'subteamIds') focusTeamPicker('au-subteam');
          else if (first) document.getElementById(`au-${first === 'discordId' ? 'discord' : first === 'schoolEmail' ? 'school' : first === 'personalEmail' ? 'personal' : first}`)?.focus();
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
          if (fe.accessEmail && !fe.schoolEmail) fe.schoolEmail = fe.accessEmail;
          setErrors(fe);
          if (fe.schoolEmail) document.getElementById('au-school')?.focus();
          else if (fe.personalEmail) document.getElementById('au-personal')?.focus();
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <Field id="au-discord" label="Discord user id" error={errors.discordId} hint="In Discord: Settings → Advanced → Developer Mode, then right-click the person → Copy User ID.">
        <input class="input input--money" inputMode="numeric" autoComplete="off" {...describe('au-discord', errors.discordId, true)} value={f.discordId} onInput={(e) => set('discordId', e.currentTarget.value)} />
      </Field>
      <Field id="au-name" label="name" error={errors.name}>
        <input class="input" autoComplete="off" {...describe('au-name', errors.name)} value={f.name} onInput={(e) => set('name', e.currentTarget.value)} />
      </Field>
      <TeamPicker
        id="au-subteam"
        label="Teams"
        teams={subteams}
        blockedReason={(team) => teamAssignmentReason(me, team)}
        value={f.subteamIds}
        error={errors.subteamIds ?? errors.subteamId}
        hint="They confirm them during setup, before the rest of the dashboard opens."
        onChange={(ids) => setF((s) => ({ ...s, subteamIds: ids }))}
      />
      <Field id="au-title" label="title" optional error={errors.title}>
        <input class="input" placeholder="e.g. VP Events" {...describe('au-title', errors.title)} value={f.title} onInput={(e) => set('title', e.currentTarget.value)} />
      </Field>
      <Field id="au-email" label="email" optional error={errors.email}>
        <input class="input" type="email" autoComplete="off" {...describe('au-email', errors.email)} value={f.email} onInput={(e) => set('email', e.currentTarget.value)} />
      </Field>
      <Field id="au-school" label={<>{SCHOOL_EMAIL_LABEL} <span class="field-optional">(required)</span></>} error={errors.schoolEmail} hint={SCHOOL_EMAIL_HELP}>
        <input class="input" type="email" required aria-required="true" autoComplete="off" {...describe('au-school', errors.schoolEmail, true)} value={f.schoolEmail} onInput={(e) => set('schoolEmail', e.currentTarget.value)} data-school-email />
      </Field>
      <Field id="au-personal" label={PERSONAL_EMAIL_LABEL} optional error={errors.personalEmail}>
        <input class="input" type="email" autoComplete="off" {...describe('au-personal', errors.personalEmail)} value={f.personalEmail} onInput={(e) => set('personalEmail', e.currentTarget.value)} data-personal-email />
      </Field>
      {error && <Notice tone="negative">{error}</Notice>}
      <div class="form-actions">
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'adding…' : 'add officer'}
        </button>
        <button type="button" class="btn btn--text" onClick={onCancel}>
          cancel
        </button>
      </div>
    </form>
  );
}
