import { useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { copyText } from '../../../lib/clipboard';
import type { InviteGroup } from '../../../lib/contracts';
import { fmtDate, fmtShort } from '../../../lib/format';
import { type Column, DataTable } from '../../components/kit';
import { teamNames } from '../../components/TeamPicker';
import { errText } from './errors';
import { groupUntil, joinedOf, waitingOf } from './groups';

function status(g: InviteGroup) {
  if (g.status === 'open') return <span class="badge badge--attention">Open until {fmtShort(g.expiresAt)}</span>;
  return <span class="badge badge--neutral">{g.status === 'expired' ? 'Expired' : 'Turned off'}</span>;
}

/** The group invites on the Invites tab: open ones, and those that ended in the last 7 days. */
export function InviteGroupsSection({ groups, onOpen }: { groups: InviteGroup[]; onOpen: (id: string) => void }) {
  const [note, setNote] = useState<string | null>(null);
  if (!groups.length) return null;
  const copy = async (g: InviteGroup) => {
    try {
      const { link } = await api('inviteGroupLink', { params: { id: g.id } });
      if (await copyText(link)) setNote(`Link for ${teamNames(g.subteams)} copied ✓`);
      else onOpen(g.id); // it is shown there, to select
    } catch (e) {
      setNote(errText(e, 'The link could not be copied.'));
    }
  };
  const count = (g: InviteGroup) => `${joinedOf(g).length} of ${g.people.length + g.neverJoined} joined`;
  const columns: Column<InviteGroup>[] = [
    { key: 'group', label: 'Group', primary: true, width: '30%', title: (g) => teamNames(g.subteams), render: (g) => (
      <button type="button" class="linkish group-name" onClick={() => onOpen(g.id)}>{teamNames(g.subteams, 'No team')}</button>
    ) },
    { key: 'joined', label: 'Joined', width: '16%', render: count },
    { key: 'waiting', label: 'Waiting', width: '12%', hideUnder: 620, render: (g) => waitingOf(g).length },
    { key: 'made', label: 'Made', width: '14%', hideUnder: 1000, render: (g) => fmtDate(g.createdAt) },
    { key: 'status', label: 'Status', width: '16%', phone: 'status', title: groupUntil, render: status },
    { key: 'actions', label: 'Actions', width: '12%', phone: 'figure', render: (g) => (
      <div class="tidy-invite-actions">
        {g.status === 'open' && <button type="button" class="btn btn--small" onClick={() => void copy(g)} aria-label={`Copy link for ${teamNames(g.subteams)}`}>Copy link</button>}
      </div>
    ) },
  ];
  return (
    <section class="tidy-card" data-invite-groups aria-labelledby="invite-groups-h">
      <div class="support-head"><h2 id="invite-groups-h">Groups <span class="tab-count">{groups.length}</span></h2></div>
      {note && <p class="notice" role="status" data-group-note>{note}</p>}
      <DataTable compact="people" rows={groups} columns={columns} caption="Group invites" rowKey={(g) => g.id}
        rowData={(g) => ({ 'data-invite-group': g.id })} phoneLine={count} onOpen={(g) => onOpen(g.id)} />
    </section>
  );
}
