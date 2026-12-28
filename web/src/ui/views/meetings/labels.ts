import type { MeetingCertainty, MeetingItemKind, MeetingNote, MeetingNoteKind, MeetingNoteListItem, MeetingNoteStatus } from '../../../lib/contracts';
import type { Hue } from '../../../lib/colors';
import { fmtDate, fmtDateTime, fmtTime, plural, todayPacific } from '../../../lib/format';

export const KIND_LABEL: Record<MeetingNoteKind, string> = { in_person: 'In person', discord: 'Discord', written: 'Written by hand' };
export const STATUS: Record<MeetingNoteStatus, { label: string; hue: Hue; who: string }> = {
  draft: { label: 'Draft', hue: 'amber', who: 'Only you can see this.' },
  shared: { label: 'Shared', hue: 'green', who: 'Every officer can read and change this.' },
  private: { label: 'Private', hue: 'violet', who: 'Only the people who were there and whoever wrote it can read this.' },
};
export const ITEM_LABEL: Record<MeetingItemKind, string> = { decision: 'Decision', update: 'Update', task: 'Task' };
export const CERTAINTY_LABEL: Record<MeetingCertainty, string> = { decided: 'Decided', proposed: 'Proposed', unclear: 'Unclear' };

/** "Dec 26, 2026, 6:00 PM – 7:00 PM"; an end on another day has its date too. */
export function meetingWhen({ startsAt, endsAt }: Pick<MeetingNoteListItem, 'startsAt' | 'endsAt'>): string {
  if (!endsAt) return fmtDateTime(startsAt);
  const sameDay = todayPacific(new Date(startsAt)) === todayPacific(new Date(endsAt));
  return `${fmtDateTime(startsAt)} – ${sameDay ? fmtTime(endsAt) : fmtDateTime(endsAt)}`;
}

const DAY = 86_400_000;
/** From a week before an unshared draft goes; null until then. */
export function deletesSoon({ deletesAt }: Pick<MeetingNoteListItem, 'deletesAt'>, now = Date.now()): string | null {
  const left = deletesAt ? Date.parse(deletesAt) - now : Infinity;
  if (left > 7 * DAY) return null;
  return left < DAY ? 'Deleted within a day unless you share it' : `Deleted in ${plural(Math.floor(left / DAY), 'day')} (${fmtDate(deletesAt)}) unless you share it`;
}

/** How far Dobby is, in words; null when there is nothing to say. */
export function recordingText(m: Pick<MeetingNoteListItem, 'recording' | 'recordingReason'>): string | null {
  if (m.recording === 'recording') return 'Dobby is recording this meeting. Its notes appear here afterwards.';
  if (m.recording === 'processing') return 'Dobby is writing the notes. They appear here when they are ready.';
  if (m.recording === 'failed') return `Dobby couldn’t write the notes${m.recordingReason ? `: ${m.recordingReason}` : '.'}`;
  return null;
}
/** The writer's own in-person draft that nobody has recorded yet. */
export const canRecord = (m: Pick<MeetingNote, 'kind' | 'status' | 'mine' | 'readOnly' | 'recording'>) => m.kind === 'in_person' && m.status === 'draft' && m.mine && !m.readOnly && !m.recording;
/** Dobby's page that records this meeting. */
export const recorderUrl = (dobbyUrl: string, id: string) => `${dobbyUrl}/recorder?meeting=${encodeURIComponent(id)}`;
export const dobbyWorks = (m: Pick<MeetingNoteListItem, 'recording'>) => m.recording === 'recording' || m.recording === 'processing';
