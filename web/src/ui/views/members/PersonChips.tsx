import type { PersonProfile } from '../../../lib/contracts';
import { PeopleChip } from '../../components/PeopleTable';

const REMOVED_CHIP = { removed: 'Removed', removing: 'Removal not confirmed', restored: 'Undo not finished' } as const;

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
      {p.officer ? <PeopleChip hue="blue">Officer</PeopleChip> : !!p.member?.has_been_cseed_officer && <PeopleChip>Former officer</PeopleChip>}
      {p.potentialAlum && <PeopleChip hue="violet">Potential alum</PeopleChip>}
    </>
  );
}
