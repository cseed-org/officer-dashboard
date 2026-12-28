import { Gate } from '../shell/Gate';
import MeetingNotesView from '../views/meetings/MeetingNotesView';

export default function MeetingNotesPage() {
  return <Gate label="meeting notes">{() => <MeetingNotesView />}</Gate>;
}
