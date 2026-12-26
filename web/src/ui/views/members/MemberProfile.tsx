/**
 * One person's page (`/members/<id>`): a member, a removed member while their name is known, or an
 * attendee. Four figures, then one timeline of what they RSVP'd to, attended and hosted, then About
 * with their emails and the Undo for "It's them". The server decides who sees what.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, type ResponseOf } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { CurrentUser, PersonEmail, PersonEvent, PersonMerge, PersonProfile } from '../../../lib/contracts';
import { fmtDate, fmtShort, pct, plural } from '../../../lib/format';
import { navigate } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { can } from '../../../lib/session';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { Fold, Folds } from '../../components/Fold';
import { Icon } from '../../components/Icon';
import { Avatar, RowMenu, type MenuItem } from '../../components/people';
import { PeopleChip } from '../../components/PeopleTable';
import { PersonFacts, useCopied } from '../../components/PersonDrawer';
import { errorMessage, ErrorState, Loading } from '../../components/states';
import { StatRow } from '../../components/StatRow';
import { removalLine, useMemberAdmin } from './MemberAdmin';
import { OfficerSummaryDrawer } from './OfficerSummary';
import { PersonChips } from './PersonChips';
import { ProfileOfficers } from './ProfileOfficers';
import './member-profile.css';

/** `linked`: what linking an officer said on the officer's own page, for the member's page that opens instead. */
export function MemberProfile({ me, id, onEdit, linked }: { me: CurrentUser; id: string; onEdit: (id: string) => void; linked: { current: string } }) {
  const state = useApi('personProfile', { params: { id } }, null);
  const profile = state.status === 'ready' ? state.data : null;
  const missing = state.status === 'error' && state.error instanceof ApiCallError && state.error.status === 404;
  // An officer with no member record has no profile: their officer summary is this address's page.
  const officers = useApi('membersList', { query: { limit: 1 } }, null, missing);
  const account = officers.data?.officers.find((o) => o.id === id);
  const officer = account?.memberId ? undefined : account;
  const admin = useMemberAdmin(me, {
    onChanged: state.reload,
    onMarked: (who, potentialAlum) => state.set((p) => (p.id === who ? { ...p, potentialAlum } : p)),
    onOutcome: () => {},
  });
  const [undone, setUndone] = useState<{ text: string; personId: string | null; name: string } | null>(() => {
    const text = linked.current;
    linked.current = '';
    return text ? { text, personId: null, name: '' } : null;
  });
  const [copied, copy] = useCopied();

  // The link was to a guest or an officer who is this member now.
  const now = profile?.id ?? account?.memberId;
  useEffect(() => {
    if (now && now !== id) navigate(href.person(now), { replace: true });
  }, [now]);
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (!profile) return;
    const before = document.title;
    document.title = `${profile.name} · CSEED officers`;
    scrollTo(0, 0);
    title.current?.focus({ preventScroll: true });
    return () => {
      document.title = before;
    };
  }, [profile?.name]);

  if (officer)
    return (
      <OfficerSummaryDrawer
        officer={officer}
        onClose={() => navigate('/members')}
        onLinked={(message) => {
          linked.current = message;
          officers.reload();
        }}
        onStale={officers.reload}
      />
    );
  return (
    <div class="profile" data-profile={profile?.id}>
      <nav class="record-bar" aria-label="Page">
        <a class="record-back" href="/members" data-record-back>
          <Icon name="chevron-down" size={16} />
          Back to Members
        </a>
        {profile && (
          <button type="button" class="btn btn--text record-btn" aria-label={copied ? 'Link copied' : 'Copy link'} onClick={() => copy('link', new URL(href.person(profile.id), location.origin).href)}>
            <Icon name={copied ? 'check' : 'link'} />
            <span class="record-btn-label" aria-hidden="true">{copied ? 'Link copied' : 'Copy link'}</span>
          </button>
        )}
      </nav>
      {admin.notice}
      {undone && (
        <Said about={undone} onDismiss={() => setUndone(null)}>
          {undone.text} {undone.personId && <a href={href.person(undone.personId)}>Open {undone.name}’s profile</a>}
        </Said>
      )}
      {profile ? (
        <Profile
          me={me}
          p={profile}
          titleRef={title}
          menu={[
            ...(can(me, 'edit_officers') && profile.member && !profile.removal ? [{ label: 'Edit details…', onSelect: () => onEdit(profile.id) }] : []),
            ...(profile.member ? admin.items({ member: profile.member, removal: profile.removal, alum: !!profile.potentialAlum }) : profile.past ? admin.pastItems(profile.past) : []),
          ]}
          onUndone={(merge, r) => {
            const guest = guestName(merge, profile.name);
            const moved = r.events ? ` ${plural(r.events, 'event')} moved ${r.member ? `to ${r.member}, who has that email now` : 'back to them'}.` : '';
            setUndone({ text: r.member ? `Undone.${moved}` : `${guest} is separate from ${profile.name} again.${moved}`, personId: r.personId, name: r.member ?? guest });
            state.reload();
          }}
          onUnlinked={(text) => {
            setUndone({ text, personId: null, name: '' });
            state.reload();
          }}
          onStale={state.reload}
        />
      ) : state.status === 'error' && !(missing && officers.status === 'loading') ? (
        missing && officers.status === 'error' ? (
          <ErrorState error={officers.error} onRetry={officers.reload} />
        ) : missing ? (
          <div class="state state--error" role="alert" data-state="error">
            {can(me, 'edit_officers') || can(me, 'admin') ? (
              <>
                <p class="state-title">No profile here</p>
                <p class="state-body">{errorMessage(state.error)}</p>
              </>
            ) : (
              <p class="state-title">{errorMessage(state.error)}</p>
            )}
          </div>
        ) : (
          <ErrorState error={state.error} onRetry={state.reload} />
        )
      ) : (
        <Loading rows={6} tiles={4} label="Loading profile" />
      )}
      {admin.dialog}
    </div>
  );
}

/** The guest, told apart from the member: often they have the same name. */
const guestName = (g: PersonMerge, member: string) => (g.name && g.name.toLowerCase() !== member.toLowerCase() ? g.name : g.email);

/** What an action did, at the top of the page. It takes the focus: the button that had it is gone. */
/** Takes the focus for every new message (`about`), also while the one before still shows. */
function Said({ about, children, onDismiss }: { about: object; children: ComponentChildren; onDismiss: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const t = setTimeout(() => ref.current?.focus(), 0);
    return () => clearTimeout(t);
  }, [about]);
  return (
    <div ref={ref} tabIndex={-1} role="status" class="notice notice--positive members-outcome" data-merge-undone>
      <span>{children}</span>
      <button type="button" class="btn btn--small" onClick={onDismiss}>Dismiss</button>
    </div>
  );
}

function Profile({ me, p, titleRef, menu, onUndone, onUnlinked, onStale }: {
  me: CurrentUser;
  p: PersonProfile;
  titleRef: { current: HTMLHeadingElement | null };
  menu: MenuItem[];
  onUndone: (m: PersonMerge, r: ResponseOf<'mergeUndo'>) => void;
  onUnlinked: (message: string) => void;
  onStale: () => void;
}) {
  const m = p.member;
  const facts = m
    ? [m.major, m.grad_year, m.campus, p.joinedTerm && `joined ${p.joinedTerm}`]
    : p.firstSeenAt
      ? [`first seen ${fmtDate(p.firstSeenAt)}`]
      : [];
  const removed = p.removal ? removalLine(p.removal) : p.past ? `Undo ended ${fmtDate(p.past.undoEndedAt)}` : '';
  const { rsvp, attended, hosted, rate } = p.figures;
  const soon = (what: 'rsvp' | 'hosted') => {
    const n = p.events.filter((e) => e[what] && e.upcoming && !e.cancelled).length;
    return n ? `incl. ${n} upcoming` : undefined;
  };
  const email = m ? m.uw_email || m.personal_email : p.emails[0]?.email;
  return (
    <>
      <header class="profile-head">
        <Avatar name={p.name} id={p.id} size="xl" />
        <div class="profile-id">
          <h1 ref={titleRef} tabIndex={-1}>{p.name}</h1>
          {facts.some(Boolean) && <p class="muted" data-profile-facts>{facts.filter(Boolean).join(' · ')}</p>}
          <div class="people-chips" data-profile-chips>
            <PersonChips p={p} />
          </div>
          {removed && <p class="muted small" data-profile-removal>{removed}</p>}
        </div>
        <div class="profile-actions">
          {email && (
            <a class="btn" href={`mailto:${email}`}>
              <Icon name="mail" size={16} />
              Email
            </a>
          )}
          {menu.length > 0 && <RowMenu label={`Actions for ${p.name}`} floating items={menu} />}
        </div>
      </header>
      <StatRow
        label="Attendance"
        tiles={[
          { label: "RSVP'd", value: rsvp, sub: soon('rsvp') },
          { label: 'Attended', value: attended },
          { label: 'Hosted', value: hosted, sub: soon('hosted') },
          { label: 'Attendance rate', value: rate.of ? pct(rate.attended / rate.of) : '—', sub: rate.of ? `${rate.attended} of ${rate.of}` : 'Nothing to count yet' },
        ]}
      />
      <Timeline events={p.events} />
      <About me={me} p={p} onUndone={onUndone} onUnlinked={onUnlinked} onStale={onStale} />
    </>
  );
}

// ─── timeline ───

const SHOW = [
  ['all', 'All', 'No events yet.'],
  ['rsvp', 'RSVP', 'No RSVPs yet.'],
  ['attended', 'Attended', 'Nothing attended yet.'],
  ['hosted', 'Hosted', 'Nothing hosted yet.'],
] as const;

function Timeline({ events }: { events: PersonEvent[] }) {
  const [show, setShow] = useState<(typeof SHOW)[number][0]>('all');
  const shown = show === 'all' ? events : events.filter((e) => e[show]);
  // The server sends them newest first, so each term is one run.
  const terms: { term: string; events: PersonEvent[] }[] = [];
  for (const e of shown) {
    const last = terms.at(-1);
    if (last?.term === e.term) last.events.push(e);
    else terms.push({ term: e.term, events: [e] });
  }
  return (
    <section class="profile-timeline" aria-labelledby="profile-timeline">
      <div class="profile-timeline-head">
        <h2 id="profile-timeline">Timeline</h2>
        <div class="segmented" role="group" aria-label="Show">
          {SHOW.map(([key, label]) => (
            <button key={key} type="button" class="segment" aria-pressed={show === key} onClick={() => setShow(key)}>{label}</button>
          ))}
        </div>
      </div>
      {shown.some((e) => e.cancelled) && <p class="muted small" data-profile-note>Cancelled events are listed but not counted.</p>}
      {!shown.length && <p class="muted profile-none" role="status">{SHOW.find(([key]) => key === show)![2]}</p>}
      {terms.map((t) => (
        <section key={t.term} aria-label={t.term}>
          <h3>{t.term}</h3>
          <ul>{t.events.map((e) => <TimelineRow key={e.id} e={e} />)}</ul>
        </section>
      ))}
    </section>
  );
}

function TimelineRow({ e }: { e: PersonEvent }) {
  const note = [e.upcoming && !e.cancelled && 'Upcoming', e.location, e.beforeJoining && 'as an attendee, before joining'].filter(Boolean).join(' · ');
  return (
    <li data-profile-event={e.id}>
      <time class="muted" dateTime={e.startsAt} title={fmtDate(e.startsAt)}>{fmtShort(e.startsAt)}</time>
      <span class="profile-event">
        <a href={href.event(e.id)}>{e.name}</a>
        {note && <span class="muted small">{note}</span>}
      </span>
      <span class="people-chips">
        {e.hosted && <PeopleChip hue="violet">Hosted</PeopleChip>}
        {e.rsvp && <PeopleChip hue="blue">RSVP</PeopleChip>}
        {e.attended && <PeopleChip hue="teal">Attended</PeopleChip>}
        {e.noShow && <PeopleChip>No show</PeopleChip>}
        {e.cancelled && <PeopleChip>Cancelled</PeopleChip>}
      </span>
    </li>
  );
}

// ─── about ───

const SOURCE: Record<PersonEmail['source'], string> = { uw: 'UW email', cs: 'CS email', personal: 'Personal email', confirmed: 'Confirmed as theirs', luma: 'From an event RSVP' };
const sourceOf = (e: PersonEmail) => [e.confirmedBy ? `Confirmed by ${e.confirmedBy}` : SOURCE[e.source], e.confirmedAt && fmtDate(e.confirmedAt)].filter(Boolean).join(', ');

function About({ me, p, onUndone, onUnlinked, onStale }: { me: CurrentUser; p: PersonProfile; onUndone: (m: PersonMerge, r: ResponseOf<'mergeUndo'>) => void; onUnlinked: (message: string) => void; onStale: () => void }) {
  const [asking, setAsking] = useState<PersonMerge | null>(null);
  const m = p.member;
  const canUndo = can(me, 'edit_officers');
  const summary = [p.emails.length ? plural(p.emails.length, 'email') : 'No emails', p.officers.length ? (p.officers.length > 1 ? `${p.officers.length} officer accounts` : 'officer account') : 'no officer account', p.merges.length && plural(p.merges.length, 'linked guest')].filter(Boolean).join(' · ');
  const facts: [string, ComponentChildren][] = [
    ...(p.officers.length ? [] : ([['Officer account', 'None']] as [string, string][])),
    ...(m
      ? ([
          ...(m.preferred_name && m.preferred_name !== m.first_name ? [['Goes by', m.preferred_name]] : []),
          ...(m.pronouns ? [['Pronouns', m.pronouns]] : []),
          ['Joined', fmtDate(m.join_date.slice(0, 10))],
        ] as [string, string][])
      : []),
  ];
  return (
    <>
      <Folds>
        <Fold id="profile-about" title="About" summary={summary}>
          {p.emails.length > 0 && (
            <ul class="profile-list" aria-label="Emails">
              {p.emails.map((e) => (
                <li key={e.email}>
                  <a href={`mailto:${e.email}`}>{e.email}</a>
                  <span class="muted small">{sourceOf(e)}</span>
                </li>
              ))}
            </ul>
          )}
          <PersonFacts facts={facts} />
          {p.officers.length + p.offOfficers.length > 0 && <ProfileOfficers officers={p.officers} off={p.offOfficers} owner={me.isOwner} onUnlinked={onUnlinked} onStale={onStale} />}
          {p.merges.length > 0 && (
            <section class="profile-merges" aria-labelledby="profile-merges">
              <h3 id="profile-merges">Linked guests</h3>
              <ul class="profile-list">
                {p.merges.map((g) => (
                  <li key={g.id} data-merge={g.id}>
                    <span>
                      {g.name ? `${g.name} · ${g.email}` : g.email}
                      <span class="muted small">
                        {[plural(g.events, 'event'), g.answer ? `“It’s them”${g.by ? ` by ${g.by}` : ''}` : 'matched by email', fmtDate(g.at)].join(' · ')}
                      </span>
                      {g.blocked && canUndo && <span class="small" data-merge-blocked>Can’t be undone: {g.blocked}</span>}
                    </span>
                    {canUndo && !g.blocked && (
                      <button type="button" class="btn btn--small" aria-label={`Undo: ${g.name || g.email} is not ${p.name}`} onClick={() => setAsking(g)}>Undo</button>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          )}
        </Fold>
      </Folds>
      {asking && (
        <UndoMerge
          name={p.name}
          merge={asking}
          onClose={() => setAsking(null)}
          onStale={onStale}
          onDone={(r) => {
            setAsking(null);
            onUndone(asking, r);
          }}
        />
      )}
    </>
  );
}

function UndoMerge({ name, merge: g, onClose, onDone, onStale }: { name: string; merge: PersonMerge; onClose: () => void; onDone: (r: ResponseOf<'mergeUndo'>) => void; onStale: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const undo = async () => {
    setBusy(true);
    setError('');
    try {
      onDone(await api('mergeUndo', { params: { id: g.id } }));
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
      // What is behind the dialog may be out of date: someone else undid it, or the answer was lost.
      onStale();
    }
  };
  const guest = guestName(g, name);
  return (
    <ConfirmDialog label="Undo It's them" title={`Not ${name}?`} busy={busy} onClose={onClose}>
      <DrawerBody>
        <ul class="members-consequences">
          <li>{g.events ? `${plural(g.events, 'event')} under ${g.email} ${g.events === 1 ? 'leaves' : 'leave'} ${name}’s timeline.` : `No events are under ${g.email} now.`}</li>
          <li>{g.email} is no longer saved as {name}’s email.</li>
          <li>{guest} is an attendee again, and you won’t be asked about this pair.</li>
        </ul>
      </DrawerBody>
      <DrawerFoot>
        {error && <p class="notice notice--negative" role="alert">{error}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onClose}>{error ? 'Close' : 'Cancel'}</button>
        <button type="button" class="btn btn--primary" disabled={busy} onClick={() => void undo()}>{busy ? 'Undoing…' : 'Undo'}</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}
