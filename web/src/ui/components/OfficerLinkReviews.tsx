import { useState } from 'preact/hooks';
import type { OfficerReview } from '../../lib/contracts';
import { href } from '../../lib/routes';
import { useMe } from '../../lib/session';
import { fmtDate, fmtShort } from '../../lib/format';
import { LinkOfficer, linkedBy, ownersOnly, UnlinkOfficer } from './OfficerLink';

const FIELD = { school: 'school email', personal: 'personal email', sign_in: 'old sign-in email' };
type Claim = OfficerReview['claims'][number];
const emailOf = (c: Claim) => [FIELD[c.field], c.email].filter(Boolean).join(' ');
const Record = ({ to }: { to: { id: string; name: string } }) => <a href={href.person(to.id)}>{to.name || `ID ${to.id}`}</a>;
const titled = (o: OfficerReview) => [o.name, o.title].filter(Boolean).join(', ');
const OpenOfficer = ({ o }: { o: OfficerReview }) => (
  <a class="btn btn--small" href={`/officers?person=${encodeURIComponent(o.id)}`} aria-label={`Open officer: ${o.name}`}>Open officer</a>
);

/** Officers whose emails name two members. Only a corrected email settles it, so there is no Link. */
export function OfficerConflicts({ items }: { items: OfficerReview[] }) {
  return (
    <div class="guest-review-section" data-officer-conflicts>
      <h3>Officer emails that point to two members</h3>
      <ul class="guest-review-list">
        {items.map((o) => (
          <li class="guest-review-row" key={o.id} data-officer={o.id}>
            <div class="guest-review-text">
              <strong>{titled(o)}</strong> <span class="badge badge--attention">Not linked</span>
              <ul class="dup-people">
                {o.claims.map((c) => (
                  <li key={c.field}>
                    {emailOf(c)[0]!.toUpperCase() + emailOf(c).slice(1)} is on <Record to={c.member} /> · joined {fmtDate(c.member.joinDate.slice(0, 10))}
                  </li>
                ))}
                <li>The dashboard doesn’t choose between them, so {o.name} has a line of their own. Correct the email that is wrong, on the officer account or on the member record.</li>
              </ul>
            </div>
            <div class="action-row"><OpenOfficer o={o} /></div>
          </li>
        ))}
      </ul>
    </div>
  );
}

const PAUSED = { emails: 'Emails point to someone else', registered_again: 'Member registered again', returned: 'Member came back to the list', removed: 'Member left the list' };

/** Why a link waits, one line each. */
function Why({ o, link }: { o: OfficerReview; link: NonNullable<OfficerReview['link']> }) {
  const since = link.pausedAt ? fmtShort(link.pausedAt) : '';
  const others = o.claims.filter((c) => c.member.id !== link.memberId);
  return (
    <>
      <li>
        Linked {o.member && link.paused !== 'registered_again' && <>to <Record to={o.member} /> </>}{linkedBy(link)}
      </li>
      {others.map((c) => (
        <li key={c.field}>{link.paused === 'emails' && since ? `Since ${since} the` : 'The'} officer’s {emailOf(c)} is on <Record to={c.member} /> instead</li>
      ))}
      {link.paused === 'emails' && !others.length && <li>Their emails changed, or were on another member record, on {since}</li>}
      {link.paused === 'registered_again' && o.member && (
        <li>That record was removed. <a href={href.person(o.member.id)}>A new registration</a> on {fmtDate(o.member.joinDate.slice(0, 10))} uses the same ID</li>
      )}
      {link.paused === 'returned' && <li>Their record left the member list and returned on {fmtDate(link.pausedAt)}.</li>}
      {!o.member && <li>That record isn’t in the member list now</li>}
      {!o.active && <li>The officer account is off</li>}
    </>
  );
}

/** Paused links. None comes back by itself: an officer links again, or ends it. */
export function PausedLinks({ items, onDone, onFailed }: { items: OfficerReview[]; onDone: (message: string) => void; onFailed: () => void }) {
  const me = useMe();
  const owner = me.status === 'ready' && me.user.isOwner;
  const [asking, setAsking] = useState<{ what: 'link' | 'unlink'; o: OfficerReview } | null>(null);
  const done = (message: string) => {
    setAsking(null);
    onDone(message);
  };
  const one = asking && [...new Set(asking.o.claims.map((c) => c.member.name))];
  return (
    <div class="guest-review-section" data-paused-links>
      <h3>Links that need another look</h3>
      <p class="muted small flush">Each link is paused: the officer has a line of their own again, and nothing links by itself.</p>
      <ul class="guest-review-list">
        {items.map((o) => {
          const link = o.link!;
          const may = owner || !o.isOwner;
          return (
            <li class="guest-review-row" key={o.id} data-officer={o.id}>
              <div class="guest-review-text">
                <strong>{titled(o)}</strong> <span class="badge badge--attention">{!o.claims.length && link.paused === 'emails' ? 'Emails changed' : PAUSED[link.paused!]}</span>
                <ul class="dup-people">
                  <Why o={o} link={link} />
                  {!may && <li>{ownersOnly('link or unlink it')}</li>}
                </ul>
              </div>
              <div class="action-row">
                {(o.claims.length > 0 || !may) && <OpenOfficer o={o} />}
                {may && o.active && !o.claims.length && o.member && (
                  <button type="button" class="btn btn--small" aria-label={`Link again: ${o.name}`} onClick={() => setAsking({ what: 'link', o })}>Link again…</button>
                )}
                {may && <button type="button" class="btn btn--small" aria-label={`Unlink: ${o.name}`} onClick={() => setAsking({ what: 'unlink', o })}>Unlink…</button>}
              </div>
            </li>
          );
        })}
      </ul>
      {asking?.what === 'link' && (
        <LinkOfficer officer={asking.o} member={asking.o.member!} chosen onClose={() => setAsking(null)} onDone={() => done(`${asking.o.name} is linked to ${asking.o.member!.name} again.`)} />
      )}
      {asking?.what === 'unlink' && (
        <UnlinkOfficer officer={asking.o} revision={asking.o.link!.revision} onClose={() => setAsking(null)} onFailed={onFailed} onDone={() => done(`${asking.o.name} is unlinked.`)}>
          <li>The paused link ends, and nobody is asked about it again.</li>
          {one!.length === 1 ? (
            <li>Their emails decide from then on: they become one line in Members with {one![0]}.</li>
          ) : (
            <li>The officer keeps a line of their own in Members. If the two have the same name or UW NetID, they may be suggested again in Needs review.</li>
          )}
        </UnlinkOfficer>
      )}
    </div>
  );
}
