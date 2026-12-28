import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate } from '../../../lib/format';
import { usePresence } from '../../../lib/live';
import { currentParams, setParams, useSearch } from '../../../lib/nav';
import { useMe } from '../../../lib/session';
import { Drawer, DrawerBody, DrawerFoot, DrawerTools } from '../../components/Drawer';
import { LoadFailed, Waiting } from '../../components/forms';
import { Icon } from '../../components/Icon';
import { PageActions, Tabs } from '../../components/kit';
import { RowMenu } from '../../components/people';
import { errorMessage, Notice } from '../../components/states';
import { blankDraft, bodyOf, draftOf } from './draft';
import { EventUpdates } from './EventUpdates';
import { FormerMeetingNotes } from './FormerMeetingNotes';
import { canRecord, dobbyWorks, recorderUrl } from './labels';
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
  const dobbyUrl = session.status === 'ready' ? session.user.dobbyUrl ?? null : null;
  const tab = search.get('tab') === 'events' ? 'events' : 'meetings';
  const id = search.get('id');
  const adding = search.get('new') === '1' && !id;
  const list = useApi('meetingNotes');
  const [said, setSaid] = useState('');
  const [starting, setStarting] = useState(false);
  const [failed, setFailed] = useState('');
  const add = () => {
    setSaid('');
    setFailed('');
    setParams({ new: 1, id: null });
  };
  /** Makes the draft that Dobby's notes go into, then opens Dobby's recorder for it in a tab of its own. */
  const record = async () => {
    if (!dobbyUrl || starting) return;
    setSaid('');
    setFailed('');
    setStarting(true);
    // Opened during the click: after the request, a browser would block it. The draft has the link too.
    const recorder = window.open('', '_blank');
    if (recorder) recorder.opener = null;
    try {
      const { meeting } = await api('meetingNoteCreate', { body: bodyOf({ ...blankDraft(me), title: `Meeting on ${fmtDate(new Date().toISOString())}`, kind: 'in_person' }, null) });
      if (recorder) recorder.location.replace(recorderUrl(dobbyUrl, meeting.id));
      list.reload();
      // Whatever was opened meanwhile stays: it may hold something typed. The draft is in the list.
      const now = currentParams();
      if (!now.has('new') && !now.has('id')) {
        setSaid(recorder ? 'Dobby’s recorder is open in a new tab.' : 'Draft saved. Open Dobby’s recorder to start.');
        setParams({ id: meeting.id });
      }
    } catch (e) {
      recorder?.close();
      setFailed(errorMessage(e));
    }
    setStarting(false);
  };
  return (
    <>
      <PageActions>
        {dobbyUrl && <button type="button" class="btn" disabled={starting} onClick={record}><Icon name="mic" size={16} /><span>Record</span></button>}
        <button type="button" class="btn btn--primary" onClick={add}><Icon name="plus" size={16} /><span>Write notes</span></button>
      </PageActions>
      <div class="tidy meetings-page">
        {failed && <Notice tone="negative">The recording wasn’t started. {failed}</Notice>}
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
        {id && <OpenMeeting key={id} id={id} dobbyUrl={dobbyUrl} said={said} onSay={setSaid} onChanged={list.reload} />}
      </Drawer>
    </>
  );
}

function OpenMeeting({ id, dobbyUrl, said, onSay, onChanged }: { id: string; dobbyUrl: string | null; said: string; onSay: (text: string) => void; onChanged: () => void }) {
  const read = useApi('meetingNote', { params: { id } });
  const { reload } = read;
  const [editing, setEditing] = useState(false);
  const [step, setStep] = useState<Step | null>(null);
  // A reload by the timer that got no answer keeps what is open; the next one tries again. A refusal closes it.
  const byTimer = useRef(false);
  const last = useRef(read.data?.meeting);
  const refused = read.error instanceof ApiCallError && read.error.status >= 400 && read.error.status < 500;
  if (read.data || (read.error && (refused || !byTimer.current))) last.current = read.data?.meeting;
  const m = last.current;
  const presence = usePresence(m ? `note:${m.id}` : null, 'summary');
  const recorder = dobbyUrl && m && canRecord(m) ? recorderUrl(dobbyUrl, m.id) : null;
  // A recording and Dobby's notes come in by themselves; a form that is open keeps what it has.
  const waiting = !!m && (dobbyWorks(m) || !!recorder) && !editing;
  useEffect(() => {
    if (!waiting) return;
    const timer = setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      byTimer.current = true;
      reload();
    }, 20_000);
    return () => clearInterval(timer);
  }, [waiting, reload]);
  if (read.status === 'error' && !m) return <LoadFailed error={read.error} onRetry={read.reload} />;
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
        {recorder && <p><a class="btn btn--small" href={recorder} target="_blank" rel="noopener noreferrer"><Icon name="mic" size={16} /><span>Open Dobby’s recorder</span></a></p>}
        <MeetingRead m={m} presence={presence} />
      </DrawerBody>
      <DrawerFoot>
        <p class="drawer-foot-note" role="status">{said}</p>
        {m.readOnly ? <span class="muted">Read-only while the writer’s account is off.</span> : <button type="button" class="btn" onClick={edit}>Edit</button>}
        {m.mine && m.status !== 'private' && <button type="button" class={privateFirst ? 'btn btn--primary' : 'btn'} onClick={() => ask('private')}>{m.status === 'draft' ? 'Mark private' : 'Make private'}</button>}
        {m.mine && <button type="button" class={m.status !== 'draft' || privateFirst ? 'btn' : 'btn btn--primary'} onClick={() => ask('share')}>{m.status === 'shared' ? 'Add to events' : 'Share'}</button>}
      </DrawerFoot>
      {m.mine && <DrawerTools><RowMenu label="More actions" items={[{ label: 'Delete notes', danger: true, onSelect: () => ask('delete') }]} /></DrawerTools>}
      {step && <StepDialog step={step} meeting={m} onClose={() => setStep(null)} onEdit={edit} onStale={read.reload} onDone={() => {
        setStep(null);
        onSay(DONE[step]);
        onChanged();
        if (step === 'delete') setParams({ id: null }, { replace: true });
        else {
          byTimer.current = false;
          read.reload();
        }
      }} />}
    </>
  );
}
