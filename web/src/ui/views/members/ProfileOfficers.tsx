import { useState } from 'preact/hooks';
import type { PersonOfficer } from '../../../lib/contracts';
import { hostedLeaves, linkedBy, ownersOnly, UnlinkOfficer } from '../../components/OfficerLink';

/** How an account is this member's, and what Remove does to it. */
function matchText({ byEmail, email, link, remove }: NonNullable<PersonOfficer['match']>) {
  const how = [byEmail && `Matched by ${email ?? 'an old sign-in email'}.`, link && `${byEmail ? 'Also linked' : 'Linked'} ${linkedBy(link)}.`];
  const then = remove === 'turns_off' ? 'Remove turns it off.' : remove === 'shared' ? 'Another member record has the same email, so Remove leaves it on.' : byEmail ? 'That email isn’t on the member record itself, so Remove leaves it on.' : 'No email is exactly the same, so Remove leaves it on.';
  return [...how, then].filter(Boolean).join(' ');
}

/** The officer accounts of a member, under About. Whoever may link sees how each matches, and Unlink. */
export function ProfileOfficers({ officers, off, owner, onUnlinked, onStale }: { officers: PersonOfficer[]; off: PersonOfficer[]; owner: boolean; onUnlinked: (message: string) => void; onStale: () => void }) {
  const [asking, setAsking] = useState<PersonOfficer | null>(null);
  return (
    <section class="profile-merges" aria-labelledby="profile-officers">
      <h3 id="profile-officers">{officers.length + off.length > 1 ? 'Officer accounts' : 'Officer account'}</h3>
      <ul class="profile-list">
        {[...officers, ...off].map((o) => (
          <li key={o.id} data-officer-account={o.id}>
            <span>
              <a class="profile-account" href={`/officers?person=${encodeURIComponent(o.id)}`}>{[o.name, o.title].filter(Boolean).join(', ')}</a>
              {o.match && <span class="muted small">{off.includes(o) ? `This account is off. Linked ${linkedBy(o.match.link!)}.` : matchText(o.match)}{o.match.link && o.isOwner && !owner && ` ${ownersOnly('unlink it')}`}</span>}
            </span>
            {o.match?.link && (owner || !o.isOwner) && (
              <button type="button" class="btn btn--small" aria-label={`Unlink: ${o.name}`} onClick={() => setAsking(o)}>Unlink…</button>
            )}
          </li>
        ))}
      </ul>
      {asking?.match?.link && (
        <UnlinkOfficer
          officer={asking}
          revision={asking.match.link.revision}
          onClose={() => setAsking(null)}
          onStale={onStale}
          onDone={() => {
            setAsking(null);
            onUnlinked(`${asking.name} is unlinked.`);
          }}
        >
          {off.includes(asking) ? (
            <li>{asking.match.byEmail ? 'The events they hosted as an officer stay on this profile, because the account has an email of this member.' : hostedLeaves(asking.match.hostedEvents)}</li>
          ) : asking.match.byEmail ? (
            <li>They stay one line in Members, because the officer has an email of this member.</li>
          ) : (
            <>
              <li>The officer account and the member record are two lines in Members again.</li>
              <li>{hostedLeaves(asking.match.hostedEvents)}</li>
              <li>If they have the same name or UW NetID, the pair may be suggested again in Needs review, until somebody links it or answers “Not the same person”.</li>
            </>
          )}
        </UnlinkOfficer>
      )}
    </section>
  );
}
