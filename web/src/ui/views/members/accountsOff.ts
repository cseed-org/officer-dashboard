import type { MemberAccount } from '../../../lib/contracts';

/** An officer account that is off. `left_off`: Undo doesn't turn it on, as its person was made a former officer since. */
export const isOff = (a: MemberAccount) => a.state === 'off' || a.state === 'left_off';

/** What Undo answered: names of the accounts it left off, or null when the answer was lost on the way. */
export type Restored = { accountsLeftOff: string[] | null };

/** What Undo does with the officer accounts the removal turned off, for the question before it. */
export function undoAccountsLine(accounts: MemberAccount[]) {
  const left = accounts.filter((a) => a.state === 'left_off').map((a) => a.name);
  if (!left.length) return 'Their earlier form answers are put back, and so is an officer account this removal turned off.';
  const back = accounts.filter((a) => a.state === 'off').map((a) => a.name);
  return `Their earlier form answers are put back${back.length ? `, and so is the officer account of ${back.join(' and ')}` : ''}. ${leftOffLine(left)}`;
}

/** Which accounts Undo leaves, or left, off. */
export function leftOffLine(names: Restored['accountsLeftOff']) {
  if (!names) return 'The connection dropped before the details came back: check Officers for an account that is still off.';
  return names.map((name) => `${name}’s officer account stays off, because they were made a former officer. The Officers page can turn it on.`).join(' ');
}
