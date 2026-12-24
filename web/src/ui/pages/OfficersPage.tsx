import { useState } from 'preact/hooks';
import OfficersView from '../views/officers/OfficersView';
import { Gate } from '../shell/Gate';
import { Tabs } from '../components/kit';
import { setParams, useSearch } from '../../lib/nav';
import { can, type CurrentUser } from '../../lib/session';

/** Directory and Invites. Accounts, Service tokens and the Audit log are in Settings; their old `?tab=` links go there (pages/officers.astro). */
function People({ me }: { me: CurrentUser }) {
  const search = useSearch();
  const [inviteCount, setInviteCount] = useState<number>();
  const tabs = [
    { key: 'directory', label: 'Directory' },
    ...(can(me, 'invite_officers') ? [{ key: 'invites', label: 'Invites', count: inviteCount }] : []),
  ];
  const tab = tabs.find((t) => t.key === search.get('tab'))?.key ?? 'directory';

  return (
    <div class="stack officers-page">
      <div class="toolbar">
        <Tabs
          label="Officers" idPrefix="people" active={tab} tabs={tabs}
          onChange={(key) => setParams({ tab: key === 'directory' ? null : key }, { replace: true })}
        />
      </div>
      <div key={tab} id="people-panel" role="tabpanel" aria-labelledby={`people-tab-${tab}`} class="tab-panel">
        <OfficersView me={me} section={tab === 'invites' ? 'invites' : 'directory'} onInviteCount={setInviteCount} />
      </div>
    </div>
  );
}

export default function OfficersPage() {
  return <Gate label="officers">{(me) => <People me={me} />}</Gate>;
}
