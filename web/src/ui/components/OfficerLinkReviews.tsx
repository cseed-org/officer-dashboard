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

/** The members that an officer's emails name, each once: two can have one name. */
export const claimed = (o: Pick<OfficerReview, 'claims'>) => o.claims.map((c) => c.member).filter((m, i, all) => all.findIndex((x) => x.id === m.id) === i);

/** Which email is on which member record, one line each, and what settles it. */
export function ConflictLines({ o }: { o: OfficerReview }) {
  return (
    <ul class="dup-people">
      {o.claims.map((c) => (
        <li key={c.field}>
          {emailOf(c)[0]!.toUpperCase() + emailOf(c).slice(1)} is on <Record to={c.member} /> · joined {fmtDate(c.member.joinDate.slice(0, 10))}
        </li>
      ))}
      <li>The dashboard doesn’t choose between them, so {o.name} has a line of their own. Correct the email that is wrong, on the officer account or on the member record.</li>
    </ul>
  );
}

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
              <ConflictLines o={o} />
            </div>
            <div class="action-row"><OpenOfficer o={o} /></div>
          </li>
        ))}
      </ul>
    </div>
  );
}

const PAUSED = { emails: 'Emails point to someone else', registered_again: 'Member registered again', returned: 'Member came back to the list', removed: 'Member left the list' };
const elsewhere = (o: OfficerReview) => o.claims.filter((c) => c.member.id !== o.link!.memberId);
function pausedFor(o: OfficerReview) {
  if (o.link!.paused === 'emails' && !elsewhere(o).length) return 'Emails changed';
  return o.link!.paused === 'removed' && o.removal ? 'Member removed' : PAUSED[o.link!.paused!];
}

/** Why a link is paused, and where the officer is meanwhile, one line each. */
export function WhyPaused({ o }: { o: OfficerReview }) {
  const link = o.link!;
  const since = link.pausedAt ? fmtShort(link.pausedAt) : '';
  const others = elsewhere(o);
  const was = o.removal ? { id: link.memberId, name: o.removal.name } : link.paused !== 'registered_again' ? o.member : null;
  return (
    <>
      <li>
        Linked {was && <>to <Record to={was} /> </>}{linkedBy(link)}
      </li>
      {others.map((c) => (
        <li key={c.field}>{link.paused === 'emails' && since ? `Since ${since} the` : 'The'} officer’s {emailOf(c)} is on <Record to={c.member} /> instead</li>
      ))}
      {link.paused === 'emails' && !others.length && <li>Their emails changed, or were on another member record, on {since}</li>}
      {link.paused === 'registered_again' && o.member && (
        <li>That record was removed. <a href={href.person(o.member.id)}>A new registration</a> on {fmtDate(o.member.joinDate.slice(0, 10))} uses the same ID</li>
      )}
      {link.paused === 'returned' && <li>Their record left the member list and returned on {fmtDate(link.pausedAt)}.</li>}
      {o.removal && o.removal.state !== 'removed' && <li>The removal or its Undo isn’t finished</li>}
      {o.removal?.state === 'removed' && (
        <li>That member was removed. {link.paused === 'removed' && !others.length && 'Undoing that brings the link back. '}The link is erased with their saved copy on {fmtDate(o.removal.undoUntil)}</li>
      )}
      {!o.member && !o.removal && <li>That record isn’t in the member list now</li>}
      {o.active && others.length > 0 && !o.match && <li>Until this is settled they have a line of their own</li>}
      {!o.active ? <li>The officer account is off</li> : o.match && <li>By their emails they are one line in Members with <Record to={o.match} /></li>}
    </>
  );
}

/** Every paused link. An officer links again or ends it; only the Undo of a removal brings one back. */
export function PausedLinks({ items, onDone, onStale }: { items: OfficerReview[]; onDone: (message: string) => void; onStale: () => void }) {
  const me = useMe();
  const owner = me.status === 'ready' && me.user.isOwner;
  const [asking, setAsking] = useState<{ what: 'link' | 'unlink'; o: OfficerReview } | null>(null);
  const done = (message: string) => {
    setAsking(null);
    onDone(message);
  };
  return (
    <div class="guest-review-section" data-paused-links>
      <h3>Links that need another look</h3>
      <p class="muted small flush">These links are paused and don’t come back by themselves.</p>
      <ul class="guest-review-list">
        {items.map((o) => {
          const may = owner || !o.isOwner;
          return (
            <li class="guest-review-row" key={o.id} data-officer={o.id}>
              <div class="guest-review-text">
                <strong>{titled(o)}</strong> <span class="badge badge--attention">{pausedFor(o)}</span>
                <ul class="dup-people">
                  <WhyPaused o={o} />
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
        <LinkOfficer officer={asking.o} member={asking.o.member!} chosen onClose={() => setAsking(null)} onStale={onStale} onDone={(as) => done(`${as.officer} is linked to ${as.member} again.`)} />
      )}
      {asking?.what === 'unlink' && (
        <UnlinkOfficer officer={asking.o} revision={asking.o.link!.revision} onClose={() => setAsking(null)} onStale={onStale} onDone={() => done(`${asking.o.name} is unlinked.`)}>
          <li>The paused link ends.</li>
          {asking.o.removal && <li>Undoing the removal no longer links them.</li>}
          {asking.o.active && <li>{afterwards(asking.o)}</li>}
        </UnlinkOfficer>
      )}
    </div>
  );
}

/** Whose line the officer is on once the paused link is gone. */
function afterwards(o: OfficerReview) {
  const members = claimed(o);
  if (members.length > 1) return 'Their emails still name two members, so they keep a line of their own until the wrong one is corrected.';
  if (o.match) return `They stay one line in Members with ${o.match.name}, because of their emails.`;
  if (members.length) return `Their emails decide from then on: they become one line in Members with ${members[0]!.name}.`;
  return 'The officer keeps a line of their own in Members. If they have the same name or UW NetID as a member, that pair may be suggested in Needs review.';
}
