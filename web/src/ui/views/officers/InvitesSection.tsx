import { useRef, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { Invite, Officer, Team } from '../../../lib/contracts';
import { PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_LABEL, signInUsesText } from '../../../lib/accessEmail';
import { AccessChip } from '../../settings/panels/AccessSyncPanel';
import { copyText } from '../../../lib/clipboard';
import { can, type CurrentUser } from '../../../lib/session';
import { PersonFacts } from '../../components/PersonDrawer';
import { PersonCell } from '../../components/PeopleTable';
import { fmtDate, fmtDateTime, fmtShort } from '../../../lib/format';
import type { Ask } from '../../components/ask';
import { RowMenu } from '../../components/people';
import { Dash, DataTable, type Column } from '../../components/kit';
import { Drawer } from '../../components/Drawer';
import { teamNames } from '../../components/TeamPicker';
import { restoreQuestion } from './SignInIssues';
import { errText } from './errors';
import { InviteLink } from './InviteDialog';
import { InviteEditDialog } from './InviteEditDialog';

export function inviteStatus(i: Invite) {
  if (i.status === 'expired') return <span class="badge badge--neutral">Expired</span>;
  if (i.status === 'accepted') return <span class="badge badge--attention">Accepted · setting up</span>;
  if (i.status === 'onboarded') return <span class="badge badge--positive">Accepted</span>;
  if (i.dmError && i.method === 'dm') return <span class="badge badge--negative">DM failed</span>;
  return <span class="badge badge--attention">Awaiting sign-in</span>;
}

function delivery(i: Invite) {
  if (i.dmSentAt) return <span class="badge badge--positive">DM sent ✓ {fmtDateTime(i.dmSentAt)}</span>;
  if (i.dmError)
    return (
      <>
        <span class="badge badge--negative">DM failed</span>
        <span class="cell-sub">{i.dmError}</span>
      </>
    );
  return <>Link</>;
}

export const recentInvites = (invites: Invite[]) => invites.filter((i) => i.status !== 'onboarded' || Date.now() - Date.parse(i.onboardedAt ?? i.createdAt) < 14 * 864e5);

const INVITE_RULE = 'A link works once, for 7 days, and only for that Discord account.';

export function InvitesSection({
  invites,
  dmConfigured,
  onChanged,
  onResend,
  ask,
  subteams,
  officers,
  me,
}: {
  invites: Invite[];
  officers: Officer[];
  dmConfigured: boolean;
  onChanged: () => void;
  onResend: (i: Invite) => void;
  ask: Ask;
  subteams: Team[];
  me: CurrentUser;
}) {
  const [note, setNote] = useState<string | null>(null);
  const [editing, setEditing] = useState<Invite | null>(null);
  const [viewing, setViewing] = useState<string | null>(null);
  const pendingInvites = useRef(new Set<string>());
  const [pendingIds, setPendingIds] = useState<Set<string>>(new Set());
  const [freshLink, setFreshLink] = useState<{ id: string; link: string } | null>(null);
  const recent = recentInvites(invites);
  const counts = { pending: 0, expired: 0, accepted: 0 };
  for (const i of recent) counts[i.status === 'pending' ? 'pending' : i.status === 'expired' ? 'expired' : 'accepted']++;

  const reissue = async (i: Invite, method: 'dm' | 'link') => {
    if (pendingInvites.current.has(i.id)) return;
    pendingInvites.current.add(i.id);
    setPendingIds(new Set(pendingInvites.current));
    setNote(null);
    try {
      // An invite from before the school email was required has none, and cannot be resent without it.
      if (!i.schoolEmail) {
        setNote(`${i.name}’s invite has no school email. Add one with Edit details, then resend.`);
        return;
      }
      // No teams: a reissue only rotates the link and keeps the teams the invite has now.
      const r = await api('inviteCreate', { body: { name: i.name, discordId: i.discordId, method } });
      if (method === 'link') {
        setFreshLink({ id: i.id, link: r.link });
        const ok = await copyText(r.link);
        setNote(ok ? `New link for ${i.name} copied ✓. Earlier links for this invite stopped working.` : `New link for ${i.name} is below. Earlier links stopped working.`);
      } else setNote(r.dm.status === 'sent' ? `DM sent ✓ to ${i.name}, ${fmtDateTime(r.dm.sentAt)}.` : `${r.dm.message ?? 'Discord couldn’t deliver the invite.'} Use Copy link instead.`);
      onChanged();
    } catch (e) {
      setNote(errText(e, 'That didn’t work.'));
    } finally {
      pendingInvites.current.delete(i.id);
      setPendingIds(new Set(pendingInvites.current));
    }
  };

  const invite = recent.find((i) => i.id === viewing);
  const revoke = (i: Invite) => ask({
    title: i.status === 'expired' ? 'Remove invite' : 'Revoke invite',
    body: i.name + '’s invite link will stop working, and their Discord account won’t be able to sign up.',
    confirm: i.status === 'expired' ? 'Remove' : 'Revoke',
    danger: true,
    audited: true,
    run: async () => {
      await api('inviteRevoke', { params: { id: i.id } });
      onChanged();
    },
  });
  const restore = (email: string) => ask(restoreQuestion(email, () => api('accessSyncRestore', { body: { accessEmail: email } }).then(onChanged)));
  const columns: Column<Invite>[] = [
    { key: 'person', label: 'Person', primary: true, width: '24%', title: (i) => i.name, render: (i) => (
      <PersonCell id={i.id} name={i.name} sub={[teamNames(i.subteams), 'sent ' + fmtShort(i.createdAt)].filter(Boolean).join(' · ')} onOpen={() => setViewing(i.id)} />
    ) },
    { key: 'teams', label: 'Teams', width: '17%', hideUnder: 620, title: (i) => teamNames(i.subteams), render: (i) => teamNames(i.subteams) || <Dash /> },
    { key: 'sent', label: 'Sent', width: '12%', title: (i) => fmtDateTime(i.createdAt), render: (i) => fmtDate(i.createdAt) },
    { key: 'how', label: 'How', width: '14%', hideUnder: 1000, title: (i) => i.dmError || undefined, render: (i) => (
      i.dmSentAt ? 'Discord message' : i.dmError ? <span class="badge badge--negative">DM failed</span> : 'Link'
    ) },
    { key: 'status', label: 'Status', width: '17%', phone: 'status', render: (i) => <>{inviteStatus(i)} {i.expiresAt && !i.acceptedAt && <span class="muted small invite-expires">{i.status === 'expired' ? 'on' : 'until'} {fmtShort(i.expiresAt)}</span>}</> },
    {
      key: 'actions', label: 'Actions', width: '16%', phone: 'figure', render: (i) => {
        const pending = i.status === 'pending';
        const expired = i.status === 'expired';
        const disabled = pendingIds.has(i.id);
        return <div class="tidy-invite-actions">
          {pending && <button type="button" class="btn btn--small" disabled={disabled} title="Creates a fresh link" onClick={() => reissue(i, 'link')}>Copy link</button>}
          {expired && <button type="button" class="btn btn--small" disabled={disabled} onClick={() => onResend(i)}>Resend</button>}
          {i.status !== 'onboarded' && <RowMenu floating label={'More for ' + i.name} items={[
            { label: 'View details', onSelect: () => setViewing(i.id) },
            { label: 'Edit details', disabled, onSelect: () => setEditing(i) },
            ...(pending && dmConfigured ? [{ label: i.dmError ? 'Retry DM' : 'Resend DM', disabled, onSelect: () => reissue(i, 'dm') }] : []),
            ...(pending || expired ? [{ label: expired ? 'Remove' : 'Revoke', disabled, danger: true, onSelect: () => revoke(i) }] : []),
          ]} />}
        </div>;
      },
    },
  ];
  return (
    <section class="tidy-people-card" data-invites aria-label="Invites">
      {note && <p class="notice" role="status" data-invite-note>{note}</p>}
      {freshLink && <InviteLink link={freshLink.link} />}
      {recent.length ? (
        <DataTable compact="people" rows={recent} columns={columns} caption="Officer invites"
          rowKey={(i) => i.id} rowData={(i) => ({ 'data-invite': i.discordId })} onOpen={(i) => setViewing(i.id)}
        />
      ) : (
        <div class="state people-empty">
          <p class="state-title">No invites yet</p>
          <p class="muted">{INVITE_RULE}</p>
        </div>
      )}
      {recent.length > 0 && (
        <div class="list-foot">
          <span>{INVITE_RULE}</span>
          <span>{counts.pending} pending · {counts.expired} expired · {counts.accepted} accepted</span>
        </div>
      )}
      <Drawer open={!!invite} onClose={() => setViewing(null)} id="invite-details" title={invite?.name ?? 'Invite details'}>
        {invite && <div class="stack tidy-invite-info">
          <PersonFacts facts={[
            ['Teams', teamNames(invite.subteams)],
            ['Discord user ID', <span class="mono">{invite.discordId}</span>],
            [SCHOOL_EMAIL_LABEL, invite.schoolEmail && <span data-invite-school-email>{invite.schoolEmail}</span>],
            [PERSONAL_EMAIL_LABEL, invite.personalEmail && <span data-invite-personal-email>{invite.personalEmail}</span>],
            ['Sign-in', invite.accessEmail && <span data-invite-sign-in-uses>{signInUsesText(invite.usePersonalEmail ? 'personal' : 'school')}</span>],
            ['Cloudflare', invite.access?.state !== 'sync_off' && invite.access && <span data-invite-access-state={invite.access.state}>
              <AccessChip access={invite.access} />
              {(invite.access.state === 'has_access' || invite.access.state === 'adding') && ' Granted by this invite, before anyone has signed in'}
            </span>],
            ['Sent', fmtDateTime(invite.createdAt)],
            ['Accepted', invite.acceptedAt && fmtDateTime(invite.acceptedAt)],
            ['Expires', invite.expiresAt && fmtDateTime(invite.expiresAt)],
            ['How', delivery(invite)],
            ['Status', inviteStatus(invite)],
          ]} />
          {invite.access?.state === 'removed_by_hand' && invite.accessEmail && can(me, 'approve_sign_in_changes') && <button type="button" class="btn" data-invite-restore onClick={() => restore(invite.accessEmail!)}>Restore access</button>}
          {invite.status !== 'onboarded' && <button type="button" class="btn" data-invite-edit onClick={() => {
            setViewing(null);
            setEditing(invite);
          }}>Edit details</button>}
        </div>}
      </Drawer>
      <InviteEditDialog
        me={me}
        invite={editing}
        subteams={subteams}
        officers={officers}
        onClose={() => setEditing(null)}
        onSaved={(i) => {
          setEditing(null);
          setNote(`Saved ${i.name}’s details${i.status === 'accepted' ? '. Their setup shows the change now.' : '.'}`);
          onChanged();
        }}
      />
    </section>
  );
}
