import { Gate } from '../shell/Gate';
import ContactsView from '../views/contacts/ContactsView';

export default function ExternalContactsPage() {
  return <Gate label="external contacts">{(me) => <ContactsView me={me} />}</Gate>;
}
