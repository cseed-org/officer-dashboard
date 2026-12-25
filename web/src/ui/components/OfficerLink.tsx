/**
 * Linking an officer account to a member record, and ending a link. Both dialogs say what changes and
 * what doesn't: a link has no say over the account. The server decides, and its refusals are shown.
 */
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { OfficerLink, OfficerLinkPreview } from '../../lib/contracts';
import { fmtDate } from '../../lib/format';
import { ConfirmDialog } from './ConfirmDialog';
import { DrawerBody, DrawerFoot } from './Drawer';
import { PeopleChip } from './PeopleTable';
import { errorMessage } from './states';
import './officer-link.css';

type Named = { id: string; name: string };

export const sameName = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

const UNCHANGED = <li>Their login, role, emails and access stay exactly as they are.</li>;

/** "by Sam Officerly on Dec 25, 2026" */
export const linkedBy = (l: OfficerLink) => `${l.by ? `by ${l.by.name} ` : ''}on ${fmtDate(l.at)}`;

const REASON: Record<NonNullable<OfficerLinkPreview['reason']>, string> = {
  uw_email: 'both have the same UW NetID',
  email: 'both have the same email',
  name: 'both have the same name, with different emails',
  preferred_name: 'they have the same name, by the name one of them goes by',
};

/** The events an officer hosted, as the start of a sentence. */
const hosted = (n: number) => (n === 1 ? 'The event they hosted as an officer' : n ? `The ${n} events they hosted as an officer` : 'Events they host as an officer');

/** What a later Remove of the member does to the account. */
function RemoveNotice({ p }: { p: OfficerLinkPreview }) {
  if (p.remove === 'turns_off')
    return (
      <p class="notice notice--attention">
        <strong>Removing the member later also turns off this officer account</strong>, because one of its emails is exactly the same as on the member record.
      </p>
    );
  const domains = (emails: string[]) => emails.map((e) => e.toLowerCase().split('@')).filter(([, d]) => /^(uw|u\.washington|washington)\.edu$/.test(d ?? ''));
  const uw = p.reason === 'uw_email' ? domains(p.member.emails).flatMap(([a, x]) => domains(p.officer.emails).filter(([b, y]) => a === b && x !== y).map(([, y]) => `${x} and ${y}`))[0] : undefined;
  return (
    <p class="notice notice--attention">
      <strong>Removing the member later does not turn off this officer account.</strong>{' '}
      {p.remove === 'shared'
        ? 'Its email is on another member record too.'
        : uw
          ? `Remove only turns off an account that has exactly the same email as the member record, and here ${uw} count as different.`
          : 'Remove only turns off an account that has an email in common with the member record, and these two have none.'}{' '}
      Turn the account off on the Officers page.
    </p>
  );
}

function Side({ kind, name, lines }: { kind: 'Officer' | 'Member'; name: string; lines: (string | null | undefined | false)[] }) {
  return (
    <li>
      <PeopleChip hue={kind === 'Officer' ? 'blue' : 'green'}>{kind}</PeopleChip>
      <strong>{name}</strong>
      {lines.filter(Boolean).map((l) => <span class="muted" key={String(l)}>{l}</span>)}
    </li>
  );
}

/** Asks before linking. `chosen`: an officer picked the member by hand, so nothing suggested the two. */
export function LinkOfficer({ officer, member, chosen, onBack, onClose, onDone }: { officer: Named; member: Named; chosen?: boolean; onBack?: () => void; onClose: () => void; onDone: () => void }) {
  const state = useApi('officerLinkPreview', { query: { userId: officer.id, memberId: member.id } });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const p = state.data;
  const link = async () => {
    if (!p || busy) return;
    setBusy(true);
    setError('');
    try {
      await api('officerLink', { body: { userId: officer.id, memberId: member.id, fingerprint: p.fingerprint } });
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
      // One of the two changed, or the answer was lost: show them as they are now.
      state.reload();
    }
  };
  const title = sameName(officer.name, member.name) ? `Link ${officer.name} to their member record?` : `Link ${officer.name} to ${member.name}?`;
  const refused = state.status === 'error' ? errorMessage(state.error) : '';
  return (
    <ConfirmDialog label={title} title={title} busy={busy} onClose={onClose}>
      <DrawerBody>
        <div class="link-body" data-link-officer>
          {p ? (
            <>
              <ul class="link-who">
                <Side kind="Officer" name={p.officer.name} lines={[[p.officer.title, p.officer.subteams.join(', ')].filter(Boolean).join(' · '), ...p.officer.emails]} />
                <Side
                  kind="Member"
                  name={p.member.name}
                  lines={[p.member.preferredName && `goes by ${p.member.preferredName}`, [p.member.major, p.member.gradYear, p.member.campus].filter(Boolean).join(' · '), ...p.member.emails, `Joined ${fmtDate(p.member.joinDate.slice(0, 10))}`]}
                />
              </ul>
              {p.reason ? (
                <p class="small muted">{chosen ? `${REASON[p.reason][0]!.toUpperCase()}${REASON[p.reason].slice(1)}.` : `Suggested because ${REASON[p.reason]}.`}</p>
              ) : (
                <p class="notice notice--attention">
                  Nothing on file says these two are the same person: {sameName(p.officer.name, p.member.name) ? 'the emails differ' : 'the names and the emails differ'}. Check with them first.
                </p>
              )}
              <ul class="members-consequences">
                <li>They become one line in Members{!sameName(p.officer.name, p.member.name) && `, as ${p.member.name}`}, with the Officer mark.</li>
                <li>{hosted(p.hostedEvents)} {p.hostedEvents === 1 ? 'shows' : 'show'} on the member’s profile and {p.hostedEvents === 1 ? 'counts' : 'count'} for them in Analytics.</li>
                {UNCHANGED}
                {p.link && <li>This takes the place of their paused link.</li>}
                <li>You can unlink them at any time.</li>
              </ul>
              <RemoveNotice p={p} />
            </>
          ) : refused ? (
            <>
              <p class="notice notice--negative" role="alert">{refused}</p>
              <button type="button" class="btn btn--small" onClick={state.reload}>Try again</button>
            </>
          ) : (
            <p role="status">Looking up both…</p>
          )}
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error && error !== refused && <p class="notice notice--negative" role="alert">{error}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onBack ?? onClose}>{onBack ? 'Back' : 'Cancel'}</button>
        <button type="button" class="btn btn--primary" disabled={busy || !p} onClick={() => void link()}>{busy ? 'Linking…' : 'Link'}</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}

/** Asks before ending a link. The children are the lines about what that does here. */
export function UnlinkOfficer({ officer, revision, children, onClose, onDone, onFailed }: { officer: Named; revision: string; children: ComponentChildren; onClose: () => void; onDone: () => void; onFailed: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const unlink = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await api('officerUnlink', { body: { userId: officer.id, revision } });
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
      // What is behind the dialog may be out of date.
      onFailed();
    }
  };
  const title = `Unlink ${officer.name}?`;
  return (
    <ConfirmDialog label={title} title={title} busy={busy} onClose={onClose}>
      <DrawerBody>
        <ul class="members-consequences" data-unlink-officer>
          {children}
          {UNCHANGED}
        </ul>
      </DrawerBody>
      <DrawerFoot>
        {error && <p class="notice notice--negative" role="alert">{error}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onClose}>{error ? 'Close' : 'Cancel'}</button>
        <button type="button" class="btn btn--primary" disabled={busy} onClick={() => void unlink()}>{busy ? 'Unlinking…' : 'Unlink'}</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}

/** For an account of an owner, seen by somebody who isn't one. */
export const ownersOnly = (what: string) => `This is an owner’s account, so only an owner can ${what}.`;
/** What unlinking takes back from a member's profile. */
export const hostedLeaves = (n: number) => `${hosted(n)} ${n === 1 ? 'leaves' : 'leave'} this member’s profile. Events they attended stay.`;
