import { useEffect, useState } from 'preact/hooks';
import { useApi } from '../../../lib/api/useApi';
import { usePresence } from '../../../lib/live';
import { setParams, useSearch } from '../../../lib/nav';
import { useMe } from '../../../lib/session';
import { Drawer, DrawerBody, DrawerFoot, DrawerTools } from '../../components/Drawer';
import { LoadFailed, Waiting } from '../../components/forms';
import { Icon } from '../../components/Icon';
import { PageActions, Tabs } from '../../components/kit';
import { RowMenu } from '../../components/people';
import { Notice } from '../../components/states';
import { blankDraft, draftOf } from './draft';
import { EventUpdates } from './EventUpdates';
import { FormerMeetingNotes } from './FormerMeetingNotes';
import { dobbyWorks } from './labels';
import { MeetingForm } from './MeetingForm';
import { MeetingList } from './MeetingList';
import { MeetingRead } from './MeetingRead';
import { StepDialog, type Step } from './StepDialog';
import './meetings.css';

const TABS = [{ key: 'meetings', label: 'Meetings' }, { key: 'events', label: 'Events' }] as const;
const DONE: Record<Step, string> = { share: 'Notes shared.', private: 'Notes are private now.', delete: 'Notes deleted.' };

export default function MeetingNotesView() {
  const search = useSearch();
  const session = useMe();
  const me = session.status === 'ready' ? session.user.id : '';
  const tab = search.get('tab') === 'events' ? 'events' : 'meetings';
  const id = search.get('id');
  const adding = search.get('new') === '1' && !id;
  const list = useApi('meetingNotes');
  const [said, setSaid] = useState('');
  const add = () => {
    setSaid('');
    setParams({ new: 1, id: null });
  };
  return (
    <>
      {/* Step 2 puts "Start recording" beside this button. */}
      <PageActions>
        <button type="button" class="btn btn--primary" onClick={add}><Icon name="plus" size={16} /><span>Write notes</span></button>
      </PageActions>
      <div class="tidy meetings-page">
        {said && !id && <Notice tone="positive">{said}</Notice>}
        <Tabs label="Meeting notes" idPrefix="meetings" active={tab} tabs={[...TABS]} onChange={(key) => setParams({ tab: key === 'events' ? key : null }, { replace: true })} />
        <div id="meetings-panel" role="tabpanel" aria-labelledby={`meetings-tab-${tab}`} class={tab === 'meetings' ? 'tidy-card' : undefined}>
          {tab === 'events' ? <EventUpdates /> : <MeetingList list={list} onAdd={add} onOpen={(open) => setParams({ id: open, new: null })} />}
        </div>
        {tab === 'meetings' && session.status === 'ready' && session.user.isOwner && <FormerMeetingNotes onChanged={list.reload} />}
      </div>
      <Drawer popup flush size="lg" id="meeting-new" title="Write notes" open={adding} onClose={() => adding && setParams({ new: null }, { replace: true })}>
        {adding && <MeetingForm meeting={null} start={blankDraft(me)} presence={null} onSaved={(m) => {
          list.reload();
          setSaid('Draft saved.');
          setParams({ new: null, id: m.id }, { replace: true });
        }} />}
      </Drawer>
      <Drawer popup flush size="lg" record="id" id="meeting-note" title="Meeting notes" open={!!id} onClose={() => setParams({ id: null })}>
        {id && <OpenMeeting key={id} id={id} said={said} onSay={setSaid} onChanged={list.reload} />}
      </Drawer>
    </>
  );
}

function OpenMeeting({ id, said, onSay, onChanged }: { id: string; said: string; onSay: (text: string) => void; onChanged: () => void }) {
  const read = useApi('meetingNote', { params: { id } });
  const { reload } = read;
  const [editing, setEditing] = useState(false);
  const [step, setStep] = useState<Step | null>(null);
  const m = read.data?.meeting;
  const presence = usePresence(m ? `note:${m.id}` : null, 'summary');
  // Dobby's notes come in by themselves; a form that is open keeps what it has.
  const waiting = !!m && dobbyWorks(m) && !editing;
  useEffect(() => {
    if (!waiting) return;
    const timer = setInterval(reload, 20_000);
    return () => clearInterval(timer);
  }, [waiting, reload]);
  if (read.status === 'error') return <LoadFailed error={read.error} onRetry={read.reload} />;
  if (!m) return <Waiting label="Loading the notes" />;
  if (editing && !m.readOnly)
    return <MeetingForm meeting={m} start={draftOf(m)} presence={presence} onCancel={() => setEditing(false)} onSaved={(saved) => {
      read.set({ meeting: saved });
      setEditing(false);
      onSay('Saved.');
      onChanged();
    }} />;
  const ask = (next: Step) => {
    onSay('');
    setStep(next);
  };
  const edit = () => {
    onSay('');
    setStep(null);
    setEditing(true);
  };
  // From a channel that not every officer can read: private is the first choice.
  const privateFirst = m.status === 'draft' && m.restricted;
  return (
    <>
      <DrawerBody>
        <h2 class="meeting-title">{m.title}</h2>
        <MeetingRead m={m} presence={presence} />
      </DrawerBody>
      <DrawerFoot>
        <p class="drawer-foot-note" role="status">{said}</p>
        {m.readOnly ? <span class="muted">Read-only while the writer's account is off.</span> : <button type="button" class="btn" onClick={edit}>Edit</button>}
        {m.mine && m.status !== 'private' && <button type="button" class={privateFirst ? 'btn btn--primary' : 'btn'} onClick={() => ask('private')}>{m.status === 'draft' ? 'Mark private' : 'Make private'}</button>}
        {m.mine && <button type="button" class={m.status !== 'draft' || privateFirst ? 'btn' : 'btn btn--primary'} onClick={() => ask('share')}>{m.status === 'shared' ? 'Add to events' : 'Share'}</button>}
      </DrawerFoot>
      {m.mine && <DrawerTools><RowMenu label="More actions" items={[{ label: 'Delete notes', danger: true, onSelect: () => ask('delete') }]} /></DrawerTools>}
      {step && <StepDialog step={step} meeting={m} onClose={() => setStep(null)} onEdit={edit} onStale={read.reload} onDone={() => {
        setStep(null);
        onSay(DONE[step]);
        onChanged();
        if (step === 'delete') setParams({ id: null }, { replace: true });
        else read.reload();
      }} />}
    </>
  );
}
