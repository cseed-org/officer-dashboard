/** The details of two member records, side by side: what differs, and what a choice makes of them. */
import type { Member, MemberMergePreview, MergeMoves } from '../../lib/contracts';
import { ApiCallError, type BodyOf } from '../../lib/api/client';
import { fmtDate, plural } from '../../lib/format';

export type MergeColumn = BodyOf<'memberMergePreview'>['take'][number];

export const DETAILS: [MergeColumn, string][] = [
  ['first_name', 'First name'], ['last_name', 'Last name'], ['preferred_name', 'Preferred name'],
  ['uw_email', 'UW email'], ['cs_email', 'CS email'], ['personal_email', 'Personal email'],
  ['major', 'Major'], ['grad_year', 'Graduation year'], ['campus', 'Campus'], ['pronouns', 'Pronouns'], ['join_date', 'Join date'],
];

export const recordName = (m: Member) => `${m.first_name} ${m.last_name}`.trim();
export const joined = (m: Member) => fmtDate(m.join_date.slice(0, 10));
/** With `beside`, the time too when both joined on one day: otherwise two values would look the same. */
export function valueOf(m: Member, column: MergeColumn, beside?: Member): string {
  if (column !== 'join_date') return (m[column] ?? '').trim();
  if (!beside || joined(beside) !== joined(m) || !differs(m, beside, column)) return joined(m);
  return `${joined(m)}, ${m.join_date.slice(10).replace(/^[T ]/, '') || 'no time'}`;
}
/** As they are stored: two join dates on one day are two values. */
export const differs = (a: Member, b: Member, column: MergeColumn) => (a[column] ?? '').trim() !== (b[column] ?? '').trim();
export const emailsOf = (m: Member) => [m.uw_email, m.cs_email, m.personal_email].flatMap((e) => e?.trim() || []);

/** Whose value it is to start with: the record that stays, or the other one's where it has none. */
export const startsWith = (kept: Member, extra: Member, column: MergeColumn) => ((kept[column] ?? '').trim() ? kept : extra).person_id;

/** The request or its answer was lost on the way, so the server may have done it, or still be busy. */
export const isLost = (e: unknown) => e instanceof ApiCallError && e.status === 0;
export const UNSURE = 'We couldn’t confirm it. It may still be running. Close this and look at the member in a few minutes.';

const linkedRows = (m: MergeMoves) => m.linked.reduce((n, l) => n + l.rows, 0);

/** "4 events, 1 sign-up form" */
export function movedList(m: MergeMoves): string {
  const parts = [
    m.events && plural(m.events, 'event'),
    m.forms && plural(m.forms, 'sign-up form'),
    m.builders && plural(m.builders, 'Launchpad link'),
    m.officerLinks && plural(m.officerLinks, 'officer link'),
    m.guests && plural(m.guests, 'guest visit'),
    m.questions && plural(m.questions, 'question about a guest', 'questions about guests'),
    linkedRows(m) && `${plural(linkedRows(m), 'row')} in other tables of the member database`,
  ].filter(Boolean) as string[];
  return parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}` : (parts[0] ?? '');
}

/** What the member gets from the record that goes, a line for each. */
export function moveLines(p: MemberMergePreview): string[] {
  const m = p.moves;
  return [
    m.events && `${plural(m.events, 'event')}.${m.eventsJoined ? ` Both records were at ${m.eventsJoined === 1 ? 'one' : m.eventsJoined} of them, which ${m.eventsJoined === 1 ? 'becomes one visit' : 'become one visit each'}.` : ''}`,
    m.forms && `${plural(m.forms, 'sign-up form')}.`,
    m.builders && `${plural(m.builders, 'Launchpad builder link')}.`,
    m.officerLinks && `${plural(m.officerLinks, 'link')} to an officer account.`,
    m.guests && `${plural(m.guests, 'visit')} of a guest whose email was on both records, so ${m.guests === 1 ? 'it' : 'they'} counted for neither.`,
    m.questions && `${plural(m.questions, 'question')} under Needs review.`,
    linkedRows(m) && `${plural(linkedRows(m), 'row')} in other tables of the member database: ${m.linked.map((l) => `${l.table} (${l.rows})`).join(', ')}.`,
    p.alum?.extra && `The potential alum mark.${p.alum.note ? ` Its note will be: “${p.alum.note}”` : ''}`,
  ].filter(Boolean) as string[];
}

const ENDS = { any_detail: 'any detail of this member', name: 'the name', join_date: 'the join date', chosen: 'a detail that this merge changed', alum_mark: 'the potential alum mark' };
/** "the name, the join date or a detail that this merge changed" */
export const undoEnds = (p: MemberMergePreview) => {
  const what = p.undoEndsWith.map((k) => ENDS[k]);
  return what.length > 1 ? `${what.slice(0, -1).join(', ')} or ${what.at(-1)}` : what[0];
};
