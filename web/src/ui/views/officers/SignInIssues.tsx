import type { SignInAttention } from '../../../lib/contracts';
import type { Question } from '../../components/ask';
import { Icon } from '../../components/Icon';

/**
 * Active people whose sign-in email needs someone. "blocked" ones get no code at all: there is
 * no address to send it to, or Cloudflare no longer lets that address in. The rest may well be
 * signing in (a conflict is often found because they did), so the notice must not say they can't.
 */
export type SignInIssue = SignInAttention | { kind: 'removed'; userId: string; name: string };
const SIGN_IN_GROUPS: { key: 'blocked' | 'check'; title: (n: number) => string; reasons: [SignInIssue['kind'], string][] }[] = [
  {
    key: 'blocked',
    title: (n) => `${n} ${n === 1 ? 'officer' : 'officers'} can't get a sign-in code.`,
    reasons: [['missing', 'No sign-in email'], ['removed', 'Removed in Cloudflare']],
  },
  {
    key: 'check',
    title: (n) => (n === 1 ? "1 officer's sign-in email needs a look." : `${n} officers' sign-in emails need a look.`),
    reasons: [['conflict', 'Email conflict'], ['unconfirmed', 'Not confirmed yet']],
  },
];

/** What is wrong, who else has the address, and what to do about it. `where` is where that is: "under Manage", or "below" on that tab. */
export function signInIssueText(issue: SignInIssue, where: string): { problem: string; fix: string } {
  if (issue.kind === 'missing') return { problem: 'No sign-in email, so they get no sign-in code.', fix: `Add their school email ${where}.` };
  if (issue.kind === 'removed') return { problem: 'Someone removed this person’s sign-in email in Cloudflare by hand, so they get no sign-in code.', fix: `Restore access ${where}.` };
  if (issue.kind === 'unconfirmed')
    return { problem: `Typed ${issue.email} themself and has no sign-in email yet. It’s confirmed when they sign in with it.`, fix: `Or confirm it ${where}.` };
  const holder = issue.heldBy && `already the sign-in email ${issue.heldBy === 'invite' ? 'on the open invite for' : issue.heldBy === 'group' ? 'in a group invite, for' : 'of'} ${issue.heldByName}`;
  const problem = issue.source === 'migration'
    ? `Their school email, ${issue.email}, is ${holder || 'not their sign-in email'}.`
    : `Signed in to Cloudflare as ${issue.email}, ${holder || 'which is not their sign-in email'}.`;
  return { problem, fix: holder ? `Give one of them a different address ${where}.` : `If it’s right, set it ${where}.` };
}

export function SignInAttentionList({ items, onOpen }: { items: SignInIssue[]; onOpen: (id: string) => void }) {
  if (!items.length) return null;
  return (
    <div class="notice notice--attention officer-sign-in-notice" role="status" data-sign-in-attention>
      <Icon name="flag" size={16} />
      <div>
        {SIGN_IN_GROUPS.map(({ key, title, reasons }) => {
          const count = items.filter((item) => reasons.some(([kind]) => kind === item.kind)).length;
          return count > 0 && (
            <p key={key} data-sign-in-group={key}>
              <strong>{title(count)}</strong>
              {reasons.map(([kind, reason]) => {
                const people = items.filter((item) => item.kind === kind);
                return people.length > 0 && (
                  <span key={kind} data-sign-in-attention-item={kind}>
                    {' '}{reason}{': '}
                    {people.map((person, index) => (
                      <span key={person.userId}>
                        {index > 0 && ', '}
                        <button type="button" class="linkish" title={signInIssueText(person, 'under Manage').problem} onClick={() => onOpen(person.userId)}>{person.name}</button>
                      </span>
                    ))}.
                  </span>
                );
              })}
            </p>
          );
        })}
      </div>
    </div>
  );
}

export const restoreQuestion = (email: string, run: () => Promise<void>): Question => ({ title: 'Restore Cloudflare access?', confirm: 'Restore access', audited: true, run,
  body: `Someone removed ${email} from the Cloudflare Access group by hand, on purpose. Check with them first: restoring puts it back on the next pass and alerts owners.` });
