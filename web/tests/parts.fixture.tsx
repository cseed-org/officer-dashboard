/** Shared parts on their own page, for tests/parts.spec.ts. */
import { render, type ComponentType } from 'preact';
import { useState } from 'preact/hooks';
import { AnchoredCard } from '../src/ui/components/calendar/AnchoredCard';
import { CsvImportForm } from '../src/ui/components/CsvImportForm';
import { LineChart } from '../src/ui/components/charts';
import { Drawer } from '../src/ui/components/Drawer';
import { CountUp } from '../src/ui/components/kit';
import { LeaveQuestion } from '../src/ui/components/LeaveQuestion';
import { LoadHistory } from '../src/ui/components/LoadHistory';
import { NameMatches } from '../src/ui/components/PeopleReviews';
import { Avatar, RowMenu } from '../src/ui/components/people';
import { Toolbar, ToolbarSearch, ToolbarSelect } from '../src/ui/components/Toolbar';
import CommandPalette from '../src/ui/shell/CommandPalette';
import { CohortBar } from '../src/ui/views/buildspace/Cohorts';
import { InvitesPanel } from '../src/ui/views/buildspace/Invites';
import { MonthView } from '../src/ui/views/events/EventCalendar';
import '../src/styles/tokens.css';
import '../src/styles/base.css';
import '../src/styles/components.css';
import '../src/styles/v03.css';
import '../src/styles/tidy.css';
import '../src/styles/calendar.css';
import '../src/styles/org-calendar.css';
import '../src/styles/launchpad.css';

function Menu({ allOff }: { allOff?: boolean }) {
  const why = 'Only designers can move it';
  return <RowMenu label="More" items={[{ label: allOff ? why : 'First', disabled: allOff, onSelect: () => {} }, { label: allOff ? 'Also off' : why, disabled: true, onSelect: () => {} }, { label: 'Last', disabled: allOff, onSelect: () => {} }]} />;
}
function Import({ eventId = 'ev-1' }: { eventId?: string }) {
  const [open, setOpen] = useState(true);
  return <Drawer popup id="host" open={open} title="Import" onClose={() => setOpen(false)}><CsvImportForm eventId={eventId} /></Drawer>;
}
function History({ pages }: { pages: number }) {
  const [page, setPage] = useState(1);
  return <section><h2 tabIndex={-1}>Activity</h2><p>Page {page}</p>{page < pages && <LoadHistory key={page} load={async () => setPage(page + 1)} />}</section>;
}
function Panel() {
  const [open, setOpen] = useState(true);
  return <><button type="button" onClick={() => setOpen(true)}>Open</button><Drawer popup id="host" open={open} title="Record" onClose={() => setOpen(false)}><p>What was in it</p></Drawer></>;
}
const Matches = (props: any) => <section><h2 tabIndex={-1}>Needs review</h2><NameMatches {...props} /></section>;
const Entering = (props: any) => <div class="is-entering"><CountUp {...props} /></div>;
const Month = (props: any) => <MonthView onOpen={() => {}} {...props} />;

/** A page taller than the window, with a calendar card on it or the question on leaving a form. */
const Long = ({ card, leave }: { card?: boolean; leave?: boolean }) => (
  <div style="height:4000px">
    <button type="button" id="day" style="margin-top:300px">A day</button>
    {card && <AnchoredCard id="card" anchor={() => document.getElementById('day')} onClose={() => {}}><h2 id="card-title" tabIndex={-1} data-pop-title>A meeting</h2></AnchoredCard>}
    {leave && <LeaveQuestion onStay={() => {}} onLeave={() => {}} />}
    <CommandPalette />
  </div>
);
const Invites = (props: any) => <InvitesPanel links={{}} addLinks={() => {}} reload={() => {}} setNotice={() => {}} readOnly={false} {...props} />;

const Tools = () => (
  <Toolbar filters={{ id: 'filters', on: 0, fold: { open: true, set: () => {} }, controls: <><ToolbarSelect aria-label="Team"><option>All</option></ToolbarSelect><input class="input" type="date" aria-label="Since" /></> }}>
    <ToolbarSearch id="q" label="Search" placeholder="Name" value="" onInput={() => {}} />
    <ToolbarSelect aria-label="Kind"><option>Everything</option></ToolbarSelect>
  </Toolbar>
);

const parts: Record<string, ComponentType<any>> = { Menu, Import, History, Panel, Matches, Entering, Month, Avatar, LineChart, CommandPalette, CohortBar, Long, Invites, Tools };
export const mount = (name: string, props: Record<string, unknown>) => {
  const Part = parts[name]!;
  render(<main id="main" tabIndex={-1}><Part {...props} /></main>, document.getElementById('fixture')!);
};
