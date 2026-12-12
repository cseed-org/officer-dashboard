import { useState } from 'preact/hooks';
import type { CsvImportResponse, EventHold, MatchReview } from '../../lib/contracts';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { fmtDate, plural } from '../../lib/format';
import { errorMessage, ErrorState, Notice } from './states';

/**
 * Questions a guest import leaves for an officer: is this guest that member, and is this the
 * same event? Asked in the import result and in Members → Needs review. A preview (no id yet)
 * shows them without buttons.
 */
export function NameMatches({ matches, onDecided }: { matches: MatchReview[]; onDecided?: () => void }) {
  const [answers, setAnswers] = useState<Record<string, 'confirm' | 'reject'>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const decide = async (id: string, decision: 'confirm' | 'reject') => {
    setBusy(id);
    setError(null);
    try {
      await api('matchReviewDecide', { params: { id }, body: { decision } });
      setAnswers((a) => ({ ...a, [id]: decision }));
      onDecided?.();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(null);
    }
  };
  return (
    <>
      <ul class="guest-review-list" data-name-matches>
        {matches.map((m) => {
          const answer = m.id ? answers[m.id] : undefined;
          return (
            <li class="guest-review-row" key={m.email + m.member.id}>
              <div class="guest-review-text">
                <strong>{m.guestName}</strong> · {m.email}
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
                    <button type="button" class="btn btn--small" disabled={busy === m.id} onClick={() => void decide(m.id!, 'confirm')} aria-label={`It's them: ${m.guestName} is ${m.member.name}`}>
                      It's them
                    </button>
                    <button type="button" class="btn btn--small" disabled={busy === m.id} onClick={() => void decide(m.id!, 'reject')} aria-label={`Not them: ${m.guestName} is someone else`}>
                      Not them
                    </button>
                  </div>
                )
              )}
            </li>
          );
        })}
      </ul>
      {error && <Notice tone="negative">{error}</Notice>}
    </>
  );
}

export function HoldQuestion({ hold, onResolved }: { hold: EventHold; onResolved?: (r: CsvImportResponse) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const resolve = async (decision: 'same' | 'different') => {
    setBusy(true);
    setError(null);
    try {
      onResolved?.(await api('eventHoldResolve', { params: { id: hold.id! }, body: { decision } }));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="guest-review-row" data-event-hold>
      <div class="guest-review-text">
        <strong>
          {hold.candidate
            ? `“${hold.candidate.name}” on ${fmtDate(hold.candidate.startsAt)} already exists. Is it the same event?`
            : `The event that looked like “${hold.name}” was deleted.`}
        </strong>
        <span class="muted small">
          {hold.fileName} · {plural(hold.rows, 'row')} for “{hold.name}”. {hold.id ? 'The import waits until you choose.' : 'Importing will wait until you choose.'}
        </span>
      </div>
      {hold.id && (
        <div class="action-row">
          {hold.candidate && (
            <button type="button" class="btn btn--small" disabled={busy} onClick={() => void resolve('same')}>
              Same event: import into it
            </button>
          )}
          <button type="button" class="btn btn--small" disabled={busy} onClick={() => void resolve('different')}>
            Different event
          </button>
        </div>
      )}
      {error && <Notice tone="negative">{error}</Notice>}
    </div>
  );
}

/** Members → Needs review. Nothing shows while nothing waits. */
export function NeedsReview({ onChanged }: { onChanged?: () => void }) {
  const state = useApi('peopleReviews');
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} title="Couldn't load Needs review" />;
  if (state.status !== 'ready') return null;
  const { matches, holds } = state.data;
  if (!matches.length && !holds.length) return null;
  const changed = () => {
    state.reload();
    onChanged?.();
  };
  return (
    <section class="notice notice--info needs-review" aria-labelledby="needs-review-h" data-needs-review>
      <h2 id="needs-review-h" class="guest-review-title">
        Needs review ({matches.length + holds.length})
      </h2>
      {holds.map((h) => (
        <HoldQuestion key={h.id} hold={h} onResolved={changed} />
      ))}
      {matches.length > 0 && (
        <>
          <p class="muted small flush">These guests have a member's name but another email. Until you answer, they count as attendees.</p>
          <NameMatches matches={matches} onDecided={changed} />
        </>
      )}
    </section>
  );
}
