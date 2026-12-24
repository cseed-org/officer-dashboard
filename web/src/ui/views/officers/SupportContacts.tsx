import type { Contact } from '../../../lib/contracts';
import { CONTACT_TYPE_HUE } from '../../../lib/colors';
import { PersonDrawer, PersonFacts, PersonSection } from '../../components/PersonDrawer';
import { ContactLinks, PeopleChip, PersonCell } from '../../components/PeopleTable';
import { CONTACT_TYPE_LABEL, safeUrl } from '../../../lib/format';
import { Dash, type Column } from '../../components/kit';

/** Beside the officers only the name and the contact links have a column; the role and organization then sit under the name. */
export const supportColumns = (open: (id: string) => void): Column<Contact>[] => [
  { key: 'name', label: 'Name', primary: true, title: (c) => c.name, render: (c) => <PersonCell id={c.id} name={c.name} sub={[c.role, c.org].filter(Boolean).join(' · ')} onOpen={() => open(c.id)} /> },
  { key: 'role', label: 'Role', width: '24%', hideUnder: 620, title: (c) => c.role || undefined, render: (c) => c.role || <Dash /> },
  { key: 'org', label: 'Organization', width: '28%', hideUnder: 620, title: (c) => c.org || undefined, render: (c) => c.org || <Dash /> },
  { key: 'contact', label: 'Contact', width: '92px', render: (c) => <ContactLinks email={c.email} linkedin={safeUrl(c.linkedin)} /> },
];

/** A Club Support Contact opened from Officers: read-only here, edited on Contacts. */
export function SupportDrawer({ contact, onClose }: { contact: Contact | null; onClose: () => void }) {
  if (!contact) return <PersonDrawer open={false} onClose={onClose} personKey="" name="" tabs={[]} />;
  const c = contact;
  const linkedin = safeUrl(c.linkedin);
  return (
    <PersonDrawer
      open
      compact
      onClose={onClose}
      personKey={c.id}
      name={c.name}
      eyebrow="club support contact"
      subtitle={[c.role, c.org].filter(Boolean).join(' · ') || undefined}
      chips={<PeopleChip hue={CONTACT_TYPE_HUE[c.type]}>{CONTACT_TYPE_LABEL[c.type]}</PeopleChip>}
      actions={[
        ...(c.email ? [{ label: 'Email', icon: 'mail' as const, href: `mailto:${c.email}`, primary: true }] : []),
        ...(linkedin ? [{ label: 'LinkedIn', icon: 'link' as const, href: linkedin, external: true }] : []),
        { label: 'Manage in Contacts', icon: 'arrow-right' as const, href: `/contacts?person=${encodeURIComponent(c.id)}`, data: 'manage-contact' },
      ]}
      tabs={[
        {
          key: 'overview',
          label: 'Overview',
          render: () => (
            <PersonSection title="Contact">
              <PersonFacts
                facts={[
                  ['Email', c.email && <a href={`mailto:${c.email}`}>{c.email}</a>],
                  ['LinkedIn', linkedin && <a href={linkedin} target="_blank" rel="noopener noreferrer">{linkedin.replace(/^https:\/\/(www\.)?/, '')}</a>],
                  ['Organization', c.org],
                  ['Role', c.role],
                  ['Topics', c.topics.join(' · ')],
                ]}
              />
            </PersonSection>
          ),
        },
      ]}
    />
  );
}
