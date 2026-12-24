import { useState } from 'preact/hooks';
import { DESIGN_STAGES, type CurrentUser, type DesignNeed, type DesignRequestItem, type DesignRequestsListResponse, type DesignUpcomingEvent } from '../../../lib/contracts';
import { byDue, INDICATOR_LABEL, indicatorDetail, myWork, railSummary, TYPE_LABEL } from '../../../lib/design';
import { firstName, fmtShort, fmtWeekday, plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { Icon } from '../../components/Icon';
import { type Column, DataTable } from '../../components/kit';
import { Avatar, RowMenu, type MenuItem } from '../../components/people';
import { ShownStatusBadge } from '../events/shared';
import type { Menu } from './Board';
import { Due, eventDay, forText, High, requestLink, StageBadge, trouble, TypeChip } from './parts';

type Open = (id: string) => void;

const columns = (data: DesignRequestsListResponse, menu: Menu, onOpen: Open): Column<DesignRequestItem>[] => [
  {
    key: 'title',
    label: 'Request',
    primary: true,
    width: '25%',
    title: (i) => i.title,
    render: (i) => (
      <span class="design-name">
        <TypeChip type={i.type} />
        <a class="cell-title" {...requestLink(i.id, onOpen)}>
          {i.title}
        </a>
        {i.urgency === 'high' && i.stage !== 'delivered' && <High />}
      </span>
    ),
  },
  { key: 'type', label: 'Type', width: '9%', hideUnder: 1000, render: (i) => TYPE_LABEL[i.type] },
  {
    key: 'for',
    label: 'For',
    width: '20%',
    hideUnder: 760,
    title: (i) => [forText(i), i.event && eventDay(i.event), trouble(i)].filter(Boolean).join(', ') || undefined,
    render: (i) => (
      <>
        {forText(i) || <span class="muted">—</span>}
        {trouble(i) ? <span class="tt-warn"> {trouble(i)}</span> : i.event && <span class="muted"> {eventDay(i.event)}</span>}
      </>
    ),
  },
  { key: 'stage', label: 'Stage', width: '12%', phone: 'figure', render: (i) => <StageBadge stage={i.stage} /> },
  { key: 'due', label: 'Due', width: '15%', phone: 'status', render: (i) => <Due item={i} /> },
  {
    key: 'designer',
    label: 'Designer',
    width: '15%',
    title: (i) => i.assignee?.name,
    render: (i) =>
      i.assignee ? (
        <span class="design-name">
          <Avatar name={i.assignee.name} id={i.assignee.id} src={i.assignee.avatarUrl} size="sm" />
          <span class="design-name-text">{i.assignee.name}</span>
        </span>
      ) : (
        <span class="muted">Nobody yet</span>
      ),
  },
  { key: 'sizes', label: 'Sizes', width: '18%', hideUnder: 1000, title: (i) => i.formats || undefined, render: (i) => i.formats || <span class="muted">—</span> },
  { key: 'actions', label: <span class="visually-hidden">Actions</span>, width: '48px', render: (i) => <RowMenu label={`Actions for ${i.title}`} items={menu(i, data)} floating /> },
];

/** "Winter Social · Riley": a row's second line on phones. */
const phoneLine = (i: DesignRequestItem) => [forText(i), i.assignee ? firstName(i.assignee.name) : 'No designer yet', trouble(i)].filter(Boolean).join(' · ');

type TableProps = { data: DesignRequestsListResponse; items: DesignRequestItem[]; menu: Menu; onOpen: Open };

function Requests({ data, items, menu, onOpen, caption }: TableProps & { caption: string }) {
  return <DataTable compact rows={items} columns={columns(data, menu, onOpen)} rowKey={(i) => i.id} caption={caption} phoneLine={phoneLine} onOpen={(i) => onOpen(i.id)} />;
}

/** Every request in one table: by stage, then soonest due. */
export function List(props: TableProps) {
  const rows = props.items.slice().sort((a, b) => DESIGN_STAGES.indexOf(a.stage) - DESIGN_STAGES.indexOf(b.stage) || byDue(a, b));
  return (
    <section class="design-table" data-state="ready">
      <Requests {...props} items={rows} caption="Design requests" />
      <p class="list-foot">{plural(rows.length, 'request')}</p>
    </section>
  );
}

/** My work: assigned to me, waiting on my approval, my open requests, and what nobody has taken. */
export function MyWork({ me, searching, ...props }: TableProps & { me: CurrentUser; searching: boolean }) {
  const { data, items } = props;
  const w = myWork(items, me.id);
  const groups: { key: string; title: string; items: DesignRequestItem[]; empty: string; show: boolean }[] = [
    { key: 'assigned', title: 'Assigned to you', items: w.assigned, empty: 'Nothing assigned to you. Pick something up below.', show: data.viewer.isDesigner || w.assigned.length > 0 },
    { key: 'approve', title: 'Waiting on your approval', items: w.approve, empty: 'No versions are waiting for you.', show: true },
    { key: 'requested', title: 'Your open requests', items: w.requested, empty: "You haven't requested anything that's still open.", show: true },
    { key: 'unassigned', title: 'Up for grabs', items: w.unassigned, empty: 'Every open request has a designer.', show: data.viewer.isDesigner || data.viewer.canAssign },
  ];
  return (
    <div class="design-table design-mine" data-mywork>
      {/* One set of column names for every group; each group's own table names them for screen readers. */}
      <div aria-hidden="true">
        <Requests {...props} items={[]} caption="My work" />
      </div>
      {groups
        .filter((g) => g.show)
        .map((g) => (
          <Group key={g.key} id={g.key} title={g.title} empty={searching ? 'No matches' : g.empty} {...props} items={g.items} />
        ))}
    </div>
  );
}

function Group({ id, title, empty, ...props }: TableProps & { id: string; title: string; empty: string }) {
  const [open, setOpen] = useState(true);
  return (
    <section class="design-group" aria-labelledby={`mywork-${id}`} data-mywork-section={id}>
      <h2 class="design-group-head" id={`mywork-${id}`}>
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name="chevronDown" size={14} />
          {title} <span class="design-group-n">{props.items.length}</span>
        </button>
      </h2>
      {open && (props.items.length ? <Requests {...props} caption={title} /> : <p class="design-group-empty">{empty}</p>)}
    </section>
  );
}

/** Events being planned in the next six weeks, each with its design state and what to do about it. */
export function UpcomingEvents({
  events,
  onRequest,
  onOpen,
  onSetNeed,
}: {
  events: DesignUpcomingEvent[];
  onRequest: (e: DesignUpcomingEvent) => void;
  onOpen: Open;
  onSetNeed: (e: DesignUpcomingEvent, need: DesignNeed) => Promise<void>;
}) {
  const sum = railSummary(events);
  const note = ['next six weeks', events.length > 0 && (sum.needs > 0 ? `${sum.needs} need${sum.needs === 1 ? 's' : ''} design` : 'nothing needs design'), sum.rest].filter(Boolean).join(' · ');
  const when = (e: DesignUpcomingEvent) => `${fmtWeekday(e.startsAt)}, ${fmtShort(e.startsAt)}`;
  const host = (e: DesignUpcomingEvent) => [e.hostSubteam?.name, e.host?.name].filter(Boolean).join(', ');
  const action = (e: DesignUpcomingEvent) => {
    const request = e.requests.find((r) => r.stage !== 'delivered') ?? e.requests[0];
    const more: MenuItem[] = [];
    if (e.indicator === 'needs-design' && e.canSetNotNeeded) more.push({ label: 'Mark not needed', onSelect: () => void onSetNeed(e, 'not_needed') });
    if (e.indicator === 'requested') more.push({ label: 'Request another', onSelect: () => onRequest(e) });
    return (
      <span class="design-up-do">
        {e.indicator === 'needs-design' ? (
          <button type="button" class="btn btn--small" onClick={() => onRequest(e)} data-rail-request>
            Request design
          </button>
        ) : e.indicator === 'not-needed' ? (
          <button type="button" class="linkish" onClick={() => void onSetNeed(e, 'needed')} data-rail-needed>
            Needs design
          </button>
        ) : (
          request && (
            <button type="button" class="linkish" onClick={() => onOpen(request.id)}>
              {e.indicator === 'done' ? 'See delivered files' : 'Open request'}
            </button>
          )
        )}
        {more.length > 0 ? <RowMenu label={`More for ${e.name}`} items={more} floating /> : <span class="design-up-gap" />}
      </span>
    );
  };
  return (
    <section class="tidy-list design-up" aria-labelledby="design-up-h" data-rail>
      <h2 class="tidy-h" id="design-up-h">
        Upcoming events <span class="design-up-note">{note}</span>
      </h2>
      {events.length === 0 ? (
        <p class="tidy-note">
          No draft or published events in the next six weeks. <a href={href.events()}>Plan one on Events</a>.
        </p>
      ) : (
        <DataTable
          compact
          caption="Upcoming events and their design status"
          rows={events}
          rowKey={(e) => e.id}
          phoneLine={(e) => `${when(e)} · ${INDICATOR_LABEL[e.indicator]}`}
          columns={[
            {
              key: 'name',
              label: 'Event',
              primary: true,
              width: '23%',
              title: (e) => e.name,
              render: (e) => (
                <a class="cell-title" href={href.event(e.id)} data-rail-event={e.id}>
                  {e.name}
                </a>
              ),
            },
            { key: 'when', label: 'When', width: '13%', render: when },
            { key: 'host', label: 'Host', width: '22%', hideUnder: 760, title: (e) => host(e) || undefined, render: (e) => host(e) || <span class="muted">No host yet</span> },
            { key: 'status', label: 'Status', width: '11%', hideUnder: 1000, render: (e) => <ShownStatusBadge status={e.status} /> },
            {
              key: 'design',
              label: 'Design',
              width: '27%',
              title: (e) => [INDICATOR_LABEL[e.indicator], indicatorDetail(e)].filter(Boolean).join(': '),
              render: (e) => (
                <>
                  <span class="design-need" data-need={e.indicator} data-indicator={e.indicator}>
                    {INDICATOR_LABEL[e.indicator]}
                  </span>
                  {indicatorDetail(e) && <span class="muted"> {indicatorDetail(e)}</span>}
                </>
              ),
            },
            { key: 'do', label: <span class="visually-hidden">Actions</span>, width: '20%', num: true, phone: 'figure', render: action },
          ]}
        />
      )}
    </section>
  );
}
