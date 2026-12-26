import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { DuplicatePair } from '../../lib/contracts';
import { ApiCallError, api } from '../../lib/api/client';
import { useApi, useLastData } from '../../lib/api/useApi';
import { can, useMe } from '../../lib/session';
import { href } from '../../lib/routes';
import { fmtDate } from '../../lib/format';
import { MergeMembers } from './MergeMembers';
import { LinkOfficer, ownersOnly, sameName } from './OfficerLink';
import { nowhere } from './panel';
import { PeopleChip } from './PeopleTable';
import { errorMessage } from './states';
import './duplicate-members.css';

const PAGE = 10;
type DuplicatePerson = DuplicatePair['people'][number];
/** An officer account beside a member: the officer is always the first. */
const isOfficerPair = (pair: DuplicatePair) => pair.people[0]!.kind === 'officer';

/** What an answer did, or why it failed. It shows over the page, so it stays when the list goes. */
export type Said = { text: string; failed?: boolean; undo?: () => void };

/**
 * A page of the possible duplicates, and the answers. The page before stays in view while another one
 * loads. This lives longer than the list: the last answer, or a refusal of it, takes the list away.
 */
export function useDuplicates(say: (said: Said) => void) {
  const [offset, setOffset] = useState(0);
  const state = useApi('duplicatesList', { query: { limit: PAGE, offset } });
  const data = useLastData(state);
  // The last pairs of the last page are answered: go to the page that is last now.
  const total = state.data?.total ?? 0;
  const past = state.status === 'ready' && offset > 0 && offset >= total;
  useEffect(() => {
    if (past) setOffset(Math.max(0, Math.ceil(total / PAGE) - 1) * PAGE);
  }, [past, total]);

  const list = useRef<HTMLUListElement>(null);
  /** Answers being written: each pair gets one, also when two presses come before the button goes off. */
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState<string[]>([]);
  /** By the pair as it was read, so a fresh list starts without: it says itself what is answered. */
  const [answered, setAnswered] = useState<{ pair: DuplicatePair; text: string }[]>([]);
  const answerOf = (pair: DuplicatePair) => answered.find((a) => a.pair === pair)?.text;
  /** Where the last answer was given, and the pair after it. */
  const [last, setLast] = useState<{ at: number; next?: string } | null>(null);
  // The pair that is next after that answer, by the list as it is now: it gets the focus, and the
  // message with Undo follows its button. The one that was next may be answered by somebody else.
  const open = (data?.items ?? []).filter((p) => !answerOf(p) && !busy.includes(p.fingerprint));
  const next = last ? (open.find((p) => p.fingerprint === last.next) ?? open[last.at] ?? open[0]) : undefined;
  const nextNow = useRef(next);
  nextNow.current = next;
  /** The focus went with a button that is gone, or only as far as the page. */
  const lost = () => nowhere() || document.activeElement?.id === 'main';
  const focusPair = (pair: DuplicatePair | undefined) => {
    const button = pair && list.current?.querySelector<HTMLElement>(`[data-match="${CSS.escape(pair.fingerprint)}"] [data-not-same]:enabled`);
    if (button) button.focus();
    else focusReview();
  };
  /** The pair whose button had the focus, when the list is read again under it. */
  const back = useRef<{ pair: DuplicatePair; at: number; did?: 'answer' | 'undo' } | null>(null);
  const focusBack = () => {
    const from = back.current;
    back.current = null;
    // After a fast Undo, the answer it takes back may just have moved the focus on in the list.
    if (!from || !(lost() || (from.did === 'undo' && list.current?.contains(document.activeElement)))) return;
    if (from.did === 'answer') return focusPair(nextNow.current);
    const items = data?.items ?? [];
    const same = items.find((p) => p.people.every((x) => from.pair.people.some((y) => x.id === y.id)));
    focusPair(same ?? items[from.at] ?? items[0]);
  };
  useEffect(focusBack, [data]);

  const placeOf = (pair: DuplicatePair) => Math.max(0, data?.items.indexOf(pair) ?? 0);
  const write = async (pair: DuplicatePair, names: string, save: () => Promise<void>, did?: 'undo') => {
    const id = pair.fingerprint;
    if (pending.current.has(id)) return;
    pending.current.add(id);
    setBusy([...pending.current]);
    try {
      await save();
    } catch (err) {
      say({ text: `${names}: ${errorMessage(err)}`, failed: true });
      back.current = { pair, at: placeOf(pair), did };
      if (err instanceof ApiCallError && err.status === 409) state.reload();
      else requestAnimationFrame(focusBack);
    } finally {
      pending.current.delete(id);
      setBusy([...pending.current]);
    }
  };
  const undo = (pair: DuplicatePair, names: string, answerId: string) =>
    write(pair, names, async () => {
      await api('duplicateDismissUndo', { body: { answerId } });
      setAnswered((a) => a.filter((x) => x.pair !== pair));
      // Whether the pair is back is for the list to say: a member may have been removed since.
      say({ text: `Answer undone for ${names}.` });
      back.current = { pair, at: 0, did: 'undo' };
      state.reload();
    }, 'undo');
  /** This pair is settled: `text` in place of its buttons, and the focus goes on to the next one. */
  const settled = (pair: DuplicatePair, text: string, message: Said) => {
    setAnswered((a) => [...a, { pair, text }]);
    const at = placeOf(pair);
    const items = data?.items ?? [];
    setLast({ at, next: [...items.slice(at + 1), ...items.slice(0, at)].find((p) => !answerOf(p))?.fingerprint });
    say(message);
    back.current = { pair, at, did: 'answer' };
    // Once the answered button is gone. The list may be read again before that, or later: see focusBack.
    requestAnimationFrame(() => requestAnimationFrame(() => lost() && focusPair(nextNow.current)));
    state.reload();
  };
  const notSame = (pair: DuplicatePair, names: string) =>
    write(pair, names, async () => {
      const officer = isOfficerPair(pair);
      const { answerId } = await api('duplicateDismiss', { body: { kind: officer ? 'officer_member' : 'members', personIds: pair.people.map((p) => p.id), fingerprint: pair.fingerprint } });
      settled(pair, 'Two different people', { text: `${names} stay two ${officer ? 'people' : 'members'}. They are listed again only for a stronger reason.`, undo: () => void undo(pair, names, answerId) });
    });
  /** A dialog about this pair was refused, and the list is read again: the focus stays near the pair. */
  const refused = (pair: DuplicatePair) => {
    back.current = { pair, at: placeOf(pair) };
  };
  return { data, refused, loading: state.status === 'loading' || past, error: state.status === 'error' ? state.error : null, reload: state.reload, setOffset, list, busy, answerOf, next: next?.fingerprint, notSame, settled };
}

/** To the heading of Needs review, or when nothing waits any more, to what was said about the last answer. */
export function focusReview() {
  (document.getElementById('needs-review-h') ?? document.querySelector<HTMLElement>('.answer-said') ?? document.getElementById('main'))?.focus({ preventScroll: true });
}

/** How long a message stays. One with a button gets longer, and waits while somebody is on it. */
const STAYS_MS = 6000;
const UNDO_STAYS_MS = 20_000;

/** The message about the last answer. A refusal stays until it is read: the list it is about may be gone. */
export function AnswerSaid({ said, onDone }: { said: Said; onDone: (said: Said) => void }) {
  const box = useRef<HTMLDivElement>(null);
  // It stands in the list for the keyboard, and over the page for the eye: a popover is above everything.
  useLayoutEffect(() => box.current?.showPopover?.(), []);
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const held = hovered || focused;
  useEffect(() => {
    if (said.failed || held) return;
    const t = setTimeout(() => onDone(said), said.undo ? UNDO_STAYS_MS : STAYS_MS);
    return () => clearTimeout(t);
  }, [said, held, onDone]);
  const button = (text: string, onClick: () => void) => (
    <button type="button" class="linkish" onClick={onClick}>{text}</button>
  );
  return (
    <div class="toast answer-said" ref={box} popover="manual" tabIndex={-1} onMouseEnter={() => setHovered(true)} onMouseLeave={() => setHovered(false)} onFocusIn={() => setFocused(true)} onFocusOut={() => setFocused(false)}>
      {said.text}
      {said.undo && <> {button('Undo', () => { said.undo!(); onDone(said); })}</>}
      {said.failed && <> {button('Dismiss', () => { onDone(said); requestAnimationFrame(() => nowhere() && focusReview()); })}</>}
    </div>
  );
}

/** Reads the message out. Always on the page: a screen reader can miss a region that comes with its text. */
export function AnswerLive({ said, id }: { said: Said | null; id: number }) {
  return (
    <>
      <div class="visually-hidden" aria-live="polite" data-review-live>{said && !said.failed && <p key={id}>{said.text}{said.undo && ' Undo is the next button.'}</p>}</div>
      <div class="visually-hidden" aria-live="assertive" data-review-live>{said?.failed && <p key={id}>{said.text}</p>}</div>
    </>
  );
}

/** What to call a record: its name, or else its email, or else its ID. */
const nameOf = (p: DuplicatePerson) => p.name || p.email || `ID ${p.id}`;

/** An officer's address can be on file and hidden from the viewer, so nothing is said about a missing one. */
const emailOf = (p: DuplicatePerson) => p.email ?? (p.kind === 'member' ? 'no email on file' : null);

/** The same for the links and the button, where two equal names need more to tell them apart. */
function labelsOf([a, b]: DuplicatePerson[]): string[] {
  const names = [nameOf(a!), nameOf(b!)];
  const more = [(p: DuplicatePerson) => (p.name ? (emailOf(p) ?? 'officer account') : ''), (p: DuplicatePerson) => (p.joinDate ? `joined ${fmtDate(p.joinDate.slice(0, 10))}` : 'officer account')];
  const same = (x: string, y: string) => x.toLowerCase() === y.toLowerCase();
  if (!same(names[0]!, names[1]!)) return names;
  const tell = more.find((of) => !same(of(a!), of(b!))) ?? ((p: DuplicatePerson) => `ID ${p.id}`);
  return [`${names[0]}, ${tell(a!)}`, `${names[1]}, ${tell(b!)}`];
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

/** Two members, or an officer and a member, who may be one person. Any officer sees them; Edit officers answers, and links an officer. */
export function DuplicateMembers({ duplicates, message, onLinked, onUndoMerge }: { duplicates: ReturnType<typeof useDuplicates>; message: ComponentChildren; onLinked: () => void; onUndoMerge: (memberId: string) => void }) {
  const me = useMe();
  const [linking, setLinking] = useState<DuplicatePair | null>(null);
  const [merging, setMerging] = useState<DuplicatePair | null>(null);
  const mayAnswer = me.status === 'ready' && can(me.user, 'edit_officers');
  const { data, loading, list, busy, answerOf, notSame, settled, setOffset } = duplicates;
  if (!data) return null;
  const { items, total, offset, crowded } = data;
  return (
    <div class="guest-review-section" data-duplicates>
      <h3>Possible duplicates</h3>
      {total > 0 && <p class="muted small flush">Two records that may be one person: two members, or an officer and a member. The strongest reasons come first.</p>}
      <ul class="guest-review-list" ref={list} aria-busy={loading || undefined}>
        {items.map((pair) => {
          const names = pair.people.map(nameOf).join(' and ');
          const labels = labelsOf(pair.people);
          const reason = reasonOf(pair);
          const officer = isOfficerPair(pair) ? pair.people[0]! : null;
          const ownersOwn = officer?.isOwner && !(me.status === 'ready' && me.user.isOwner);
          return (
            <li class="guest-review-row" key={pair.fingerprint} data-match={pair.fingerprint}>
              <div class="guest-review-text">
                <strong>{names}</strong> <span class={`badge badge--${reason.tone}`}>{reason.text}</span>
                <ul class="dup-people">
                  {pair.people.map((p, i) => (
                    <li key={p.id}>
                      <PeopleChip hue={p.kind === 'officer' ? 'blue' : 'green'}>{p.kind === 'officer' ? 'Officer' : 'Member'}</PeopleChip>{' '}
                      <a href={href.person(p.id)} aria-label={labels[i]}>{nameOf(p)}</a>
                      {p.preferredName && `, goes by ${p.preferredName}`}{p.title && ` · ${p.title}`}{(p.name || !p.email) && emailOf(p) && ` · ${emailOf(p)}`}{p.joinDate && ` · joined ${fmtDate(p.joinDate.slice(0, 10))}`}
                    </li>
                  ))}
                  {mayAnswer && ownersOwn && <li>{ownersOnly('link it or answer')}</li>}
                </ul>
              </div>
              {answerOf(pair) ? (
                <span class="small" role="status">{answerOf(pair)}</span>
              ) : (
                mayAnswer && !ownersOwn && (
                  <div class="action-row">
                    {officer && (
                      <button type="button" class="btn btn--small" disabled={busy.includes(pair.fingerprint)} onClick={() => setLinking(pair)} aria-label={`Link: ${labels.join(' and ')}`}>
                        Link…
                      </button>
                    )}
                    {!officer && data.merging && (
                      <button type="button" class="btn btn--small" disabled={busy.includes(pair.fingerprint)} onClick={() => setMerging(pair)} aria-label={`Compare and merge: ${labels.join(' and ')}`}>
                        Compare and merge
                      </button>
                    )}
                    <button type="button" class="btn btn--small" data-not-same disabled={busy.includes(pair.fingerprint)} onClick={() => void notSame(pair, names)} aria-label={`Not the same person: ${labels.join(' and ')}`}>
                      Not the same person
                    </button>
                  </div>
                )
              )}
              {pair.fingerprint === duplicates.next && message}
            </li>
          );
        })}
      </ul>
      {crowded.map((g) => (
        <p class="muted small flush" key={g.reason + g.value}>
          {g.members} member records have {g.reason === 'uw_email' || g.reason === 'email' ? 'the email' : 'the name'} “{g.value}”, too many to list as pairs.
        </p>
      ))}
      {total > data.limit && (
        <nav class="dup-pages" aria-label="Possible duplicates pages">
          <span class="muted small" role="status">{`${offset + 1}–${Math.min(offset + data.limit, total)} of ${total}`}</span>
          <div class="action-row">
            <button type="button" class="btn btn--small" disabled={offset === 0} aria-disabled={loading ? 'true' : undefined} onClick={() => !loading && setOffset(Math.max(0, offset - data.limit))}>
              Previous
            </button>
            <button type="button" class="btn btn--small" disabled={offset + data.limit >= total} aria-disabled={loading ? 'true' : undefined} onClick={() => !loading && setOffset(offset + data.limit)}>
              Next
            </button>
          </div>
        </nav>
      )}
      {!mayAnswer && me.status === 'ready' && total > 0 && (
        <p class="muted small flush">{items.some(isOfficerPair) ? 'Linking them, or answering that they are different people, needs' : 'Answering that they are different people needs'} the Edit officers permission.</p>
      )}
      {linking && (
        <LinkOfficer
          officer={linking.people[0]!}
          member={linking.people[1]!}
          onClose={() => setLinking(null)}
          onStale={() => {
            duplicates.refused(linking);
            onLinked();
          }}
          onDone={(as) => {
            setLinking(null);
            settled(linking, 'Linked', { text: `${as.officer} is linked to ${sameName(as.officer, as.member) ? 'their member record' : as.member}. You can unlink them on the member’s profile.` });
            onLinked();
          }}
        />
      )}
      {merging && (
        <MergeMembers
          ids={[merging.people[0]!.id, merging.people[1]!.id]}
          onClose={() => setMerging(null)}
          onStale={() => {
            duplicates.refused(merging);
            onLinked();
          }}
          onDone={(m) => {
            setMerging(null);
            settled(merging, 'Merged', { text: m.text, undo: () => onUndoMerge(m.id) });
            onLinked();
          }}
        />
      )}
    </div>
  );
}
