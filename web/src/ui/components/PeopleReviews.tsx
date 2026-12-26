import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import type { CsvImportResponse, EventHold, EventHoldDecision, MatchReview } from '../../lib/contracts';
import { api } from '../../lib/api/client';
import { useApi, useLastData } from '../../lib/api/useApi';
import { can, useMe } from '../../lib/session';
import { href } from '../../lib/routes';
import { fmtDate, fmtDateTime, plural } from '../../lib/format';
import { type Question, useAsk } from './ask';
import { AnswerLive, AnswerSaid, DuplicateMembers, focusReview, type Said, useDuplicates } from './DuplicateMembers';
import { OfficerConflicts, PausedLinks } from './OfficerLinkReviews';
import { focusNext, nowhere } from './panel';
import { errorMessage, ErrorState, Notice } from './states';
import { UndoMergeMembers } from './UndoMergeMembers';
import './people-reviews.css';

/** Tells the form around a question that its answer is being written. */
type Saving = (on: boolean) => void;

/**
 * Questions a guest import leaves for an officer: is this guest that member, and is this the
 * same event? Asked in the import result and in Members → Needs review. A preview (no id yet)
 * shows them without buttons.
 */
export function NameMatches({ matches, onDecided, onSaving }: { matches: MatchReview[]; onDecided?: (message: string) => void; onSaving?: Saving }) {
  const [answers, setAnswers] = useState<Record<string, 'confirm' | 'reject'>>({});
  const [busy, setBusy] = useState<string[]>([]);
  /** Answers being written: each guest gets one, also when two presses come before the buttons go off. */
  const pending = useRef(new Set<string>());
  const list = useRef<HTMLUListElement>(null);
  const [error, setError] = useState<string | null>(null);
  const ask = useAsk();
  const me = useMe();
  // A yes adds an address to the member, which takes the permission editing one does.
  const mayLink = me.status === 'ready' && can(me.user, 'edit_officers');
  /** What is on the page now: the list may be read again while a question is open. */
  const now = useRef({ matches, mayLink });
  now.current = { matches, mayLink };
  const decide = async (m: MatchReview, decision: 'confirm' | 'reject') => {
    const id = m.id!;
    if (pending.current.has(id)) return;
    if (decision === 'confirm') {
      if (!(await ask(linkQuestion(m)))) return;
      const same = now.current.matches.find((x) => x.id === id);
      if (!now.current.mayLink || JSON.stringify(same) !== JSON.stringify(m)) return setError(`${m.guestName}: this changed while you were deciding. Look at it again.`);
    }
    pending.current.add(id);
    setBusy([...pending.current]);
    setError(null);
    onSaving?.(true);
    try {
      await api('matchReviewDecide', { params: { id }, body: { decision } });
      setAnswers((a) => ({ ...a, [id]: decision }));
      focusNext(list.current, id);
      onDecided?.(decision === 'confirm' ? `Linked to ${m.member.name}. ${plural(m.events, 'event')} moved.` : `${m.guestName} stays an attendee. You won't be asked about this pair again.`);
    } catch (err) {
      setError(`${m.guestName}: ${errorMessage(err)}`);
    } finally {
      pending.current.delete(id);
      setBusy([...pending.current]);
      onSaving?.(false);
    }
  };
  return (
    <>
      <ul class="guest-review-list" data-name-matches ref={list}>
        {matches.map((m) => {
          const answer = m.id ? answers[m.id] : undefined;
          return (
            <li class="guest-review-row" key={m.email + m.member.id} data-match={m.id}>
              <div class="guest-review-text">
                <strong>{m.attendeeId ? <a href={href.person(m.attendeeId)}>{m.guestName}</a> : m.guestName}</strong> · {m.email}
                <span class="muted small">
                  Is this {m.member.name}, member since {fmtDate(m.member.joinDate.slice(0, 10))}
                  {m.member.email && ` · ${m.member.email}`}?
                </span>
              </div>
              {answer ? (
                <span class="small" role="status">{answer === 'confirm' ? `Linked to ${m.member.name}` : 'Kept as an attendee'}</span>
              ) : (
                m.id && (
                  <div class="action-row">
                    {mayLink && (
                      <button type="button" class="btn btn--small" disabled={busy.includes(m.id)} onClick={() => void decide(m, 'confirm')} aria-label={`It's them: ${m.guestName} is ${m.member.name}`}>
                        It's them
                      </button>
                    )}
                    <button type="button" class="btn btn--small" disabled={busy.includes(m.id)} onClick={() => void decide(m, 'reject')} aria-label={`Not them: ${m.guestName} is someone else`}>
                      Not them
                    </button>
                  </div>
                )
              )}
            </li>
          );
        })}
      </ul>
      {!mayLink && me.status === 'ready' && matches.some((m) => m.id && !answers[m.id]) && (
        <p class="muted small flush">Linking a guest to a member needs the Edit officers permission.</p>
      )}
      {error && <Notice tone="negative">{error}</Notice>}
    </>
  );
}

const linkQuestion = (m: MatchReview): Question => ({
  title: `Link this guest to ${m.member.name}?`,
  body: [
    `Guest: ${m.guestName}, ${m.email}\nMember: ${m.member.name}, ${m.member.email ?? 'no email on file'}`,
    `${plural(m.events, 'event')} will move to ${m.member.name}, and later guests with ${m.email} will count as them. You can undo this on ${m.member.name}'s profile.`,
  ].join('\n\n'),
  confirm: `Link to ${m.member.name}`,
});

export function HoldQuestion({ hold, onResolved, onSaving }: { hold: EventHold; onResolved?: (r: CsvImportResponse) => void; onSaving?: Saving }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const ask = useAsk([hold.id, hold.candidates.map((c) => c.id)]);
  const resolve = async (body: EventHoldDecision) => {
    if (body.decision === 'discard' && !(await ask({ title: `Discard ${hold.fileName}?`, body: `Its ${plural(hold.rows, 'row')} won't be imported.`, confirm: 'Discard file', danger: true }))) return;
    setBusy(true);
    onSaving?.(true);
    setError(null);
    try {
      onResolved?.(await api('eventHoldResolve', { params: { id: hold.id! }, body }));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
      onSaving?.(false);
    }
  };
  const { candidates } = hold;
  const one = candidates.length === 1 ? candidates[0] : null;
  return (
    <div class="guest-review-row" data-event-hold>
      <div class="guest-review-text">
        <strong>
          {one
            ? `“${one.name}” on ${fmtDate(one.startsAt)} already exists. Is it the same event?`
            : candidates.length
              ? `${candidates.length} events like “${hold.name}” already exist that day. Is it one of them?`
              : `The event that looked like “${hold.name}” is gone or cancelled.`}
        </strong>
        {hold.eventId ? (
          <span class="muted small">
            “{hold.name}” was imported automatically. If it is the same event, delete or cancel one of them:{' '}
            <a href={href.event(hold.eventId)}>the imported one</a>
            {candidates.map((c) => (
              <span key={c.id}>, <a href={href.event(c.id)}>{`${c.name}, ${fmtDateTime(c.startsAt)}`}</a></span>
            ))}
          </span>
        ) : (
          <span class="muted small">
            {hold.fileName} · {plural(hold.rows, 'row')} of {hold.kind === 'reflections' ? 'survey answers' : 'guests'} for “{hold.name}”.{' '}
            {hold.id ? 'The import waits until you choose.' : 'Importing will wait until you choose.'}
          </span>
        )}
      </div>
      {hold.id && (
        <div class="action-row">
          {!hold.eventId &&
            candidates.map((c) => (
              <button type="button" class="btn btn--small" key={c.id} disabled={busy} onClick={() => void resolve({ decision: 'same', eventId: c.id })}>
                {one ? 'Same event: import into it' : `Import into “${c.name}”, ${fmtDateTime(c.startsAt)}`}
              </button>
            ))}
          <button type="button" class="btn btn--small" disabled={busy} onClick={() => void resolve({ decision: 'different' })}>
            Different event
          </button>
          {!hold.eventId && (
            <button type="button" class="btn btn--small" disabled={busy} onClick={() => void resolve({ decision: 'discard' })}>
              Discard file
            </button>
          )}
        </div>
      )}
      {error && <Notice tone="negative">{error}</Notice>}
    </div>
  );
}

/** What arrived with this file: others that waited for the same answer. */
export const waitingText = (w: NonNullable<CsvImportResponse['waiting']>) =>
  `${w.files === 1 ? 'A file that waited for this answer' : `${w.files} files that waited for this answer`} came in too: ${plural(w.guests, 'new guest')}.`;

function holdMessage(h: EventHold, r: CsvImportResponse) {
  if (r.status === 'discarded') return `Discarded ${h.fileName}. Nothing was imported.`;
  if (r.status === 'separate') return `“${h.name}” stays its own event.`;
  const into = h.candidates.find((c) => c.id === r.eventId)?.name;
  return `Imported into ${into ? `“${into}”` : `a new event, “${h.name}”`}: ${r.created} new, ${r.updated} updated.${r.waiting ? ` ${waitingText(r.waiting)}` : ''}`;
}

/**
 * Members → Needs review. Nothing shows while nothing waits. A new `version` reads it again. The
 * possible duplicates and the officers' links load by themselves: when one fails, the others still
 * show. `onLinks`: an officer was linked or unlinked, so the lines of the directory change.
 */
export function NeedsReview({ version = 0, onLinks }: { version?: number; onLinks: () => void }) {
  const me = useMe();
  const state = useApi('peopleReviews');
  const links = useApi('officerLinksList', {}, null, me.status === 'ready' && can(me.user, 'edit_officers'));
  const { conflicts, paused } = useLastData(links) ?? { conflicts: [], paused: [] };
  const [said, setSaid] = useState<Said | null>(null);
  /** Each message is a new one, also when it says the same about two other people. */
  const number = useRef(0);
  const say = (next: Said) => {
    number.current++;
    setSaid(next);
  };
  const saidDone = useCallback((done: Said) => setSaid((now) => (now === done ? null : now)), []);
  const duplicates = useDuplicates(say);
  /** The member whose merge is being undone. Here, since the list goes with its last pair. */
  const [undoing, setUndoing] = useState('');
  const seen = useRef(version);
  useEffect(() => {
    if (seen.current === version) return;
    seen.current = version;
    state.reload();
    duplicates.reload();
    links.reload();
  }, [version]);
  /** The button of a paused link went with its row: back to the heading once the list is read again. */
  const settled = useRef(false);
  useEffect(() => {
    if (settled.current && nowhere()) focusReview();
    settled.current = false;
  }, [links.data]);
  // The last answer empties the list; what it did still shows.
  const message = said && <AnswerSaid key={number.current} said={said} onDone={saidDone} />;
  const failed = (
    <>
      {state.status === 'error' && <ErrorState error={state.error} onRetry={state.reload} title="Couldn't load the questions about guests and events" />}
      {duplicates.error !== null && <ErrorState error={duplicates.error} onRetry={duplicates.reload} title="Couldn't load the possible duplicates" />}
      {links.status === 'error' && <ErrorState error={links.error} onRetry={links.reload} title="Couldn't load the links between officers and members" />}
    </>
  );
  const { matches, holds } = state.data ?? { matches: [], holds: [] };
  const pairs = duplicates.data;
  const count = matches.length + holds.length + conflicts.length + paused.length + (pairs?.total ?? 0);
  // Undo comes right after the button that gets the focus, or after the heading when that does.
  const inList = Boolean(said?.undo && duplicates.next);
  const changed = (text: string) => {
    say({ text });
    state.reload();
  };
  return (
    <>
      <AnswerLive said={said} id={number.current} />
      {failed}
      {!count && !pairs?.crowded.length ? message : <section class="notice notice--info needs-review" aria-labelledby="needs-review-h" data-needs-review>
        <h2 id="needs-review-h" class="guest-review-title" tabIndex={-1}>
          Needs review{count > 0 && ` (${count})`}
        </h2>
        {!inList && message}
        {pairs && (pairs.total > 0 || pairs.crowded.length > 0) && (
          <DuplicateMembers duplicates={duplicates} message={inList && message} onLinked={onLinks} onUndoMerge={setUndoing} />
        )}
        {conflicts.length > 0 && <OfficerConflicts items={conflicts} />}
        {paused.length > 0 && (
          <PausedLinks
            items={paused}
            onStale={() => {
              settled.current = true;
              onLinks();
            }}
            onDone={(text) => {
              settled.current = true;
              say({ text });
              onLinks();
            }}
          />
        )}
        {holds.length > 0 && (
          <div class="guest-review-section">
            <h3>Is it the same event?</h3>
            <p class="muted small flush">These imports look like an event that is already here.</p>
            {holds.map((h) => (
              <HoldQuestion key={h.id} hold={h} onResolved={(r) => changed(holdMessage(h, r))} />
            ))}
          </div>
        )}
        {matches.length > 0 && (
          <div class="guest-review-section">
            <h3>Is it the same person?</h3>
            <p class="muted small flush">These guests have a member's name but another email. Until you answer, they count as attendees.</p>
            <NameMatches matches={matches} onDecided={changed} />
          </div>
        )}
      </section>}
      {undoing && (
        <UndoMergeMembers
          id={undoing}
          onClose={() => {
            setUndoing('');
            requestAnimationFrame(() => nowhere() && focusReview());
          }}
          onStale={onLinks}
          onDone={(done) => {
            setUndoing('');
            say({ text: done.text });
            onLinks();
            requestAnimationFrame(() => nowhere() && focusReview());
          }}
        />
      )}
    </>
  );
}
