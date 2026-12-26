import type { PersonProfile } from '../../../lib/contracts';
import { PeopleChip } from '../../components/PeopleTable';

const REMOVED_CHIP = { removed: 'Removed', removing: 'Removal not confirmed', restored: 'Undo not finished' } as const;

/** The words of the Officer chip: how many accounts a member has, when it is more than one. */
export const OfficerCount = ({ n }: { n: number }) => (
  <>
    Officer
    {n > 1 && (
      <>
        <span aria-hidden="true"> · {n}</span>
        <span class="visually-hidden">, {n} accounts</span>
      </>
    )}
  </>
);

/** The link to each of these accounts, named when there are several. */
export const officerLinks = (officers: { id: string; name: string; title: string | null }[]) =>
  officers.map((o) => ({
    label: officers.length > 1 ? `Officer profile: ${o.title || o.name}` : 'Officer profile',
    icon: 'user' as const,
    href: `/officers?person=${encodeURIComponent(o.id)}`,
  }));

/** What somebody is to the club, on their profile and in the quick panel. */
export function PersonChips({ p }: { p: PersonProfile }) {
  return (
    <>
      {p.kind === 'attendee' ? (
        <PeopleChip hue="amber">Attendee</PeopleChip>
      ) : p.kind === 'removed' || p.removal ? (
        <PeopleChip hue="coral">{p.removal ? REMOVED_CHIP[p.removal.state] : 'Removed'}</PeopleChip>
      ) : (
        <PeopleChip hue="green">Member</PeopleChip>
      )}
      {p.officers.length ? <PeopleChip hue="blue"><OfficerCount n={p.officers.length} /></PeopleChip> : !!p.member?.has_been_cseed_officer && <PeopleChip>Former officer</PeopleChip>}
      {p.merge && p.merge.state !== 'merged' && <PeopleChip hue="amber">{p.merge.state === 'undoing' ? 'Undo' : 'Merge'} not confirmed</PeopleChip>}
      {p.potentialAlum && <PeopleChip hue="violet">Potential alum</PeopleChip>}
    </>
  );
}
