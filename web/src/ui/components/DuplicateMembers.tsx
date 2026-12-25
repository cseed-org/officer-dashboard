import { useEffect, useRef, useState } from 'preact/hooks';
import type { DuplicatePair, DuplicatesResponse } from '../../lib/contracts';
import { ApiCallError, api } from '../../lib/api/client';
import { useApi, useLastData } from '../../lib/api/useApi';
import { can, useMe } from '../../lib/session';
import { href } from '../../lib/routes';
import { fmtDate } from '../../lib/format';
import { focusNext } from './panel';
import { errorMessage, Notice } from './states';
import './duplicate-members.css';

const PAGE = 10;

/** A page of the possible duplicates. The page before stays in view while another one loads. */
export function useDuplicates() {
  const [offset, setOffset] = useState(0);
  const state = useApi('duplicatesList', { query: { limit: PAGE, offset } });
  const data = useLastData(state);
  // The last pairs of the last page are answered: go to the page that is last now.
  const total = state.data?.total ?? 0;
  const past = state.status === 'ready' && offset > 0 && offset >= total;
  useEffect(() => {
    if (past) setOffset(Math.max(0, Math.ceil(total / PAGE) - 1) * PAGE);
  }, [past, total]);
  return { data, loading: state.status === 'loading' || past, error: state.status === 'error' ? state.error : null, reload: state.reload, setOffset };
}

const SAME_FIELD = { uw: 'Same UW email', cs: 'Same CS email', personal: 'Same personal email' };
function reasonOf(pair: DuplicatePair): { tone: string; text: string } {
  switch (pair.reason) {
    case 'uw_email':
      return { tone: 'positive', text: 'Same UW email' };
    case 'email':
      return { tone: 'info', text: pair.field ? SAME_FIELD[pair.field] : 'Same email' };
    case 'name':
      return { tone: 'neutral', text: pair.people.every((p) => p.email) ? 'Same name, different emails' : 'Same name' };
    case 'preferred_name':
      return { tone: 'neutral', text: 'Same name, by the name they go by' };
  }
}

/** Pairs of member records that may be one person. Any officer sees them; Edit officers answers. */
export function DuplicateMembers({ data, loading, onPage, onAnswered, onStale }: { data: DuplicatesResponse; loading: boolean; onPage: (offset: number) => void; onAnswered: (message: string) => void; onStale: () => void }) {
  const me = useMe();
  const mayAnswer = me.status === 'ready' && can(me.user, 'edit_officers');
  const list = useRef<HTMLUListElement>(null);
  /** Answers being written: each pair gets one, also when two presses come before the button goes off. */
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState<string[]>([]);
  const [answered, setAnswered] = useState<string[]>([]);
  const [error, setError] = useState<string | null>(null);
  const notSame = async (pair: DuplicatePair, names: string) => {
    const id = pair.fingerprint;
    if (pending.current.has(id)) return;
    pending.current.add(id);
    setBusy([...pending.current]);
    setError(null);
    try {
      await api('duplicateDismiss', { body: { personIds: pair.people.map((p) => p.id), fingerprint: id } });
      setAnswered((a) => [...a, id]);
      focusNext(list.current, id);
      onAnswered(`${names} stay two members. They are listed again only for a stronger reason.`);
    } catch (err) {
      setError(`${names}: ${errorMessage(err)}`);
      if (err instanceof ApiCallError && err.status === 409) onStale();
    } finally {
      pending.current.delete(id);
      setBusy([...pending.current]);
    }
  };
  const { items, total, offset, crowded } = data;
  return (
    <div class="guest-review-section" data-duplicates>
      <h3>Possible duplicates</h3>
      {total > 0 && <p class="muted small flush">Two member records that may be one person. The strongest reasons come first.</p>}
      <ul class="guest-review-list" ref={list} aria-busy={loading || undefined}>
        {items.map((pair) => {
          const names = pair.people.map((p) => p.name).join(' and ');
          const reason = reasonOf(pair);
          return (
            <li class="guest-review-row" key={pair.fingerprint} data-match={pair.fingerprint}>
              <div class="guest-review-text">
                <strong>{names}</strong> <span class={`badge badge--${reason.tone}`}>{reason.text}</span>
                <ul class="dup-people">
                  {pair.people.map((p) => (
                    <li key={p.id}>
                      <a href={href.person(p.id)}>{p.name}</a>
                      {p.preferredName && `, goes by ${p.preferredName}`} · {p.email ?? 'no email on file'} · joined {fmtDate(p.joinDate.slice(0, 10))}
                    </li>
                  ))}
                </ul>
              </div>
              {answered.includes(pair.fingerprint) ? (
                <span class="small" role="status">Two different people</span>
              ) : (
                mayAnswer && (
                  <div class="action-row">
                    <button type="button" class="btn btn--small" disabled={busy.includes(pair.fingerprint)} onClick={() => void notSame(pair, names)} aria-label={`Not the same person: ${names}`}>
                      Not the same person
                    </button>
                  </div>
                )
              )}
            </li>
          );
        })}
      </ul>
      {crowded.map((g) => (
        <p class="muted small flush" key={g.reason + g.value}>
          {g.members} member records have {g.reason === 'uw_email' || g.reason === 'email' ? 'the email' : 'the name'} “{g.value}”. That is too many to list as pairs, so search for it below.
        </p>
      ))}
      {total > data.limit && (
        <nav class="dup-pages" aria-label="Possible duplicates pages">
          <span class="muted small" role="status">{`${offset + 1}–${Math.min(offset + data.limit, total)} of ${total}`}</span>
          <div class="action-row">
            <button type="button" class="btn btn--small" disabled={offset === 0} aria-disabled={loading ? 'true' : undefined} onClick={() => !loading && onPage(Math.max(0, offset - data.limit))}>
              Previous
            </button>
            <button type="button" class="btn btn--small" disabled={offset + data.limit >= total} aria-disabled={loading ? 'true' : undefined} onClick={() => !loading && onPage(offset + data.limit)}>
              Next
            </button>
          </div>
        </nav>
      )}
      {!mayAnswer && me.status === 'ready' && total > 0 && <p class="muted small flush">Answering that they are different people needs the Edit officers permission.</p>}
      {error && <Notice tone="negative">{error}</Notice>}
    </div>
  );
}
