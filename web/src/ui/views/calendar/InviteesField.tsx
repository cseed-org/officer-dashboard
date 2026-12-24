import { useState } from 'preact/hooks';
import { useApi } from '../../../lib/api/useApi';
import type { OrgInvitee } from '../../../lib/contracts';
import { describe, Field } from '../../components/kit';
import { Icon } from '../../components/Icon';
import { Notice } from '../../components/states';
import { EMAIL } from './meeting';

/** A name for an invitee row, from the lookups (officers and subteams). */
export function useInviteeNames() {
  const lookups = useApi('lookups');
  const subteams = lookups.status === 'ready' ? lookups.data.subteams : [];
  const officers = lookups.status === 'ready' ? lookups.data.hosts : [];
  const nameOf = (i: OrgInvitee) =>
    i.kind === 'all' ? 'All officers' : i.kind === 'subteam' ? (subteams.find((s) => s.id === i.ref)?.name ?? 'Subteam') : i.kind === 'user' ? (officers.find((u) => u.id === i.ref)?.name ?? 'Officer') : i.ref;
  return { lookups, subteams, officers, nameOf };
}

/** The names didn't load: who is invited stays, and an address or everyone can still be added. */
export function NamesFailed({ onRetry }: { onRetry: () => void }) {
  return (
    <Notice tone="negative">
      Couldn’t load the officers and subteams, so their names are missing here. The people already invited are kept.{' '}
      <button type="button" class="linkish" onClick={onRetry}>
        Try again
      </button>
    </Notice>
  );
}

const KIND_LABEL: Record<OrgInvitee['kind'], string> = { all: 'Everyone', subteam: 'Subteam', user: 'Officer', email: 'Email' };

/**
 * Who is invited: subteams, officers, any email address, or every officer. `pendingEmail`
 * holds an address typed but not yet added, so a form can add it (or refuse it) on save.
 */
export function InviteesField({
  id,
  invitees,
  onChange,
  emailError,
  onEmailError,
  pendingEmail,
  onPendingEmail,
  fixed,
}: {
  id: string;
  /** Rows that can't be removed here (an outside organizer's guests). */
  fixed?: OrgInvitee[];
  invitees: OrgInvitee[];
  onChange: (next: OrgInvitee[]) => void;
  emailError: string | null;
  onEmailError: (e: string | null) => void;
  pendingEmail: string;
  onPendingEmail: (v: string) => void;
}) {
  const { lookups, subteams, officers, nameOf } = useInviteeNames();
  const add = (i: OrgInvitee) => {
    if (invitees.some((x) => x.kind === i.kind && x.ref.toLowerCase() === i.ref.toLowerCase())) return;
    onChange([...invitees, i]);
  };
  const addEmail = () => {
    const v = pendingEmail.trim();
    if (!v) return;
    if (!EMAIL.test(v)) {
      onEmailError('Enter an email address like name@example.org.');
      return;
    }
    onEmailError(null);
    add({ kind: 'email', ref: v });
    onPendingEmail('');
  };
  const everyone = invitees.some((i) => i.kind === 'all');
  const failed = lookups.status === 'error';
  const choose = (what: string) => (lookups.status === 'loading' ? 'Loading…' : failed ? 'Not available' : what);
  return (
    <>
      {failed && <NamesFailed onRetry={lookups.reload} />}
      {invitees.length > 0 ? (
        <ul class="orgcal-invitees" aria-label="Invited">
          {invitees.map((i) => (
            <li class="orgcal-invitee" key={`${i.kind}:${i.ref}`} data-invitee-kind={i.kind}>
              <span class="orgcal-invitee-kind">{KIND_LABEL[i.kind]}</span>
              <span class="orgcal-invitee-name">{nameOf(i)}</span>
              {!fixed?.some((f) => f.kind === i.kind && f.ref === i.ref) && (
                <button type="button" class="icon-btn icon-btn--small" aria-label={`Remove ${nameOf(i)}`} onClick={() => onChange(invitees.filter((y) => !(y.kind === i.kind && y.ref === i.ref)))}>
                  <Icon name="close" size={12} />
                </button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p class="field-hint">Nobody yet. Add everyone, a subteam, an officer or any email address.</p>
      )}
      <label class="check">
        <input type="checkbox" checked={everyone} onChange={(e) => ((e.currentTarget as HTMLInputElement).checked ? add({ kind: 'all', ref: '' }) : onChange(invitees.filter((i) => i.kind !== 'all')))} data-invite-all />
        <span>
          All officers
          <span class="muted small check-sub">Everyone active on the roster, including people who join later.</span>
        </span>
      </label>
      <div class="grid-fields">
        <Field id={`${id}-subteam`} label="Add a subteam">
          <select
            class="select"
            id={`${id}-subteam`}
            disabled={failed}
            value=""
            onChange={(e) => {
              const v = (e.currentTarget as HTMLSelectElement).value;
              if (v) add({ kind: 'subteam', ref: v });
              (e.currentTarget as HTMLSelectElement).value = '';
            }}
          >
            <option value="">{choose('Choose a subteam')}</option>
            {subteams.map((s) => (
              <option value={s.id} key={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field id={`${id}-officer`} label="Add an officer">
          <select
            class="select"
            id={`${id}-officer`}
            disabled={failed}
            value=""
            onChange={(e) => {
              const v = (e.currentTarget as HTMLSelectElement).value;
              if (v) add({ kind: 'user', ref: v });
              (e.currentTarget as HTMLSelectElement).value = '';
            }}
          >
            <option value="">{choose('Choose an officer')}</option>
            {officers.map((u) => (
              <option value={u.id} key={u.id}>
                {u.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Field id={`${id}-email`} label="Add an email address" error={emailError ?? undefined}>
        <div class="orgcal-email-row">
          <input
            class="input"
            type="email"
            value={pendingEmail}
            placeholder="name@example.org"
            onInput={(e) => onPendingEmail((e.currentTarget as HTMLInputElement).value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                addEmail();
              }
            }}
            {...describe(`${id}-email`, emailError ?? undefined)}
          />
          <button type="button" class="btn" onClick={addEmail}>
            Add
          </button>
        </div>
      </Field>
    </>
  );
}

/** An invitee list typed but not yet added: added on save, or an error that stops the save. */
export function withPendingEmail(invitees: OrgInvitee[], pending: string): OrgInvitee[] | 'invalid' {
  const v = pending.trim();
  if (!v) return invitees;
  if (!EMAIL.test(v)) return 'invalid';
  if (invitees.some((x) => x.kind === 'email' && x.ref.toLowerCase() === v.toLowerCase())) return invitees;
  return [...invitees, { kind: 'email', ref: v }];
}

/** Sending invites checkbox, worded for the org account's invitations. */
export function SendInvitesCheck({ checked, onChange }: { checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label class="check">
      <input type="checkbox" checked={checked} onChange={(e) => onChange((e.currentTarget as HTMLInputElement).checked)} data-send-invites />
      <span>
        Email invitations
        <span class="muted small check-sub">Google emails guests the invitation and real changes (time, place, guests). Off: they are still added as guests, silently.</span>
      </span>
    </label>
  );
}

/** Local state for an InviteesField: the typed address and its error. */
export function usePendingEmail() {
  const [pendingEmail, onPendingEmail] = useState('');
  const [emailError, onEmailError] = useState<string | null>(null);
  return { pendingEmail, onPendingEmail, emailError, onEmailError };
}
