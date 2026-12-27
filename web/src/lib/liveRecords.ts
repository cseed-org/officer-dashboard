/** What live typing reads again after a save: a record as its page reads it, so the endpoint's access rules apply. */
import { api } from './api/client';
import { addDays } from './calendar';

const byId = <T extends { id: string }>(rows: T[], id: string) => rows.find((r) => r.id === id);
type Read = (id: string, within: string) => Promise<object | undefined>;

const records: Record<string, Read> = {
  event: async (id) => (await api('eventDetail', { params: { id } })).event,
  contact: async (id) => (await api('contactDetail', { params: { id } })).contact,
  design: async (id) => (await api('designRequestDetail', { params: { id } })).request,
  program: async (id) => byId((await api('programsList')).programs, id),
  project: async (id, cohort) => byId((await api('buildspaceList', { query: { cohort, archived: '1' } })).projects, id),
  meeting: async (id, day) => byId((await api('orgEvents', { query: { from: addDays(day, -182), to: addDays(day, 183) } })).events, id),
};
/** Fields with an endpoint of their own. */
const apart: Record<string, Read> = {
  'event notes': async (id) => ({ notes: (await api('eventNotes', { params: { id } })).notes.body }),
  'project notes': async (id) => ({ notes: (await api('buildspaceNotes', { params: { id } })).notes.body }),
};

/** The text in a field of `event:<id>` and the like; undefined when there is none to read. */
export async function readField(record: string, field: string, within: string): Promise<unknown> {
  const [kind = '', id = ''] = record.split(':');
  const read = apart[`${kind} ${field}`] ?? records[kind];
  return ((await read?.(id, within)) as Record<string, unknown> | undefined)?.[field];
}
