import { Gate } from '../shell/Gate';
import MembersView from '../views/members/MembersView';

export default function MembersPage() {
  // The list's four boxes. A profile's address hides them (members.css).
  return <Gate label="members" tiles={4}>{(me) => <MembersView me={me} />}</Gate>;
}
