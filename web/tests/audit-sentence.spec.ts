import { expect, test } from '@playwright/test';
import type { AuditLogEntry } from '../src/lib/contracts';
import { auditChange, auditKind, auditSentence, foldRepeats } from '../src/ui/settings/panels/auditSentence';

/** What the Audit log says for each action (ui/settings/panels/auditSentence.ts). No browser. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

const entry = (action: string, over: Partial<AuditLogEntry> = {}): AuditLogEntry => ({
  id: 'a', actor: { id: 'u1', name: 'Priya Shah', avatarUrl: null }, actorTokenName: null, actorAgentName: null,
  action, entityType: 'thing', entityId: 'x', before: null, after: null, createdAt: '2026-12-12T18:00:00.000Z', ...over,
}) as AuditLogEntry;
const says = (action: string, over: Partial<AuditLogEntry> = {}) => auditSentence(entry(action, over)).what;

test('plain sentences, with the name the entry recorded', () => {
  expect(says('prefs.updated')).toBe('changed their preferences');
  expect(says('request.approved', { after: { title: 'Winter social catering' } })).toBe('approved Winter social catering');
  expect(says('subteam.renamed', { before: { name: 'Outreach' }, after: { name: 'Events' } })).toBe('renamed Outreach to Events');
  expect(says('user.updated', { before: { name: 'Sam Rivera', active: true }, after: { name: 'Sam Rivera', active: false } })).toBe('deactivated Sam Rivera’s account');
  expect(says('user.updated', { entityId: 'u1', before: { name: 'Priya Shah' }, after: { name: 'Priya Shah' } })).toBe('changed their own account');
  expect(says('token.revoked', { before: { name: 'Luma scraper' }, after: { revoked: true } })).toBe('revoked the service token “Luma scraper”');
  expect(says('access.added', { entityId: 'a@example.org' })).toBe('added a@example.org to the sign-in list');
  // People of a group invite are in the log by ids alone.
  const person = { entityType: 'access_sync', entityId: 'p-1', after: { groupId: 'g-1', personId: 'p-1' } };
  expect(says('access.added', person)).toBe('added a person of a group invite to the sign-in list');
  expect(says('access.removed', person)).toBe('removed a person of a group invite from the sign-in list');
  expect(says('access.revoked', person)).toBe('signed out a person of a group invite');
  expect(says('invite_group.people_added', { after: { added: 3, skipped: 1, personIds: ['p-1', 'p-2', 'p-3'] } })).toBe('added 3 people to a group invite');
  expect(says('invite_group.person_updated', { after: { personId: 'p-1', changed: ['name', 'email'] } })).toBe('changed someone’s name and email in a group invite');
  expect(says('invite_group.person_updated', { after: { personId: 'p-1', changed: [] } })).toBe('changed someone in a group invite');
  expect(says('invite_group.person_removed', { after: { personId: 'p-1' } })).toBe('removed someone from a group invite');
  expect(says('club_settings.link_icon_uploaded', { after: { link: 'drive', icon: 'upload:1' } })).toBe('gave Google Drive a new icon');
  expect(says('buildspace_launchpad.account.deleted', { before: { kind: 'mentor', email: 'mira@example.org' } })).toBe('deleted the Launchpad portal account of mira@example.org');
  expect(says('program_track.updated', { before: { name: 'Desing lab' }, after: { name: 'Design lab' } })).toBe('changed the Design lab track');
  // Nothing recorded to name it by.
  expect(says('event.deleted')).toBe('deleted an event');
});

test('a Discord message and a team are named when the entry holds the name', () => {
  expect(says('discord_message.updated', { entityId: 'request.held', after: { name: 'Purchase held', enabled: false } })).toBe('changed the Discord message “Purchase held”');
  expect(says('discord_message.updated', { entityId: 'request.held', after: { enabled: false } })).toBe('changed a Discord message');
  expect(says('subteam.permissions_updated', { after: { name: 'Design', permissions: ['admin'] } })).toBe('changed what the Design team may do');
  // Entries from before the name was recorded.
  expect(says('subteam.permissions_updated', { before: [], after: ['admin'] })).toBe('changed what a team may do');
});

test('an import says what was imported', () => {
  expect(says('event.imported', { after: { kind: 'reflections', created: 4 } })).toBe('imported survey answers into an event');
  expect(says('event.imported', { after: { kind: 'luma_guests', created: 4 } })).toBe('imported guests into an event');
  expect(says('event.imported')).toBe('imported events or guests');
});

test('a person’s title is not their name', () => {
  const treasurer = { entityType: 'user', entityId: 'u2', before: { title: 'Lead', subteamIds: [] }, after: { title: 'Treasurer', subteamIds: [] } };
  expect(says('officer.updated', treasurer)).toBe('changed an officer’s details');
  expect(says('officer.updated', { ...treasurer, after: { name: 'Sam Rivera', title: 'Treasurer' } })).toBe('changed Sam Rivera’s details');
  expect(says('user.updated', treasurer)).toBe('changed an account');
});

test('no more is said than the server knows', () => {
  expect(says('member.restore_failed', { entityType: 'member' })).toBe('could not bring back a removed member');
  // A removal that settles by itself is one that Cloudflare never did.
  expect(says('member.remove_settled', { entityType: 'member' })).toBe('kept a member whose removal was never confirmed, because Cloudflare still has them');
  expect(says('event.luma_guest', { after: { guestId: 'g1', requested: 'declined' } })).toBe('asked Luma to approve or decline a guest');
});

test('the Action filter’s words are the line’s, without the names', () => {
  const kind = (action: string, over: Partial<AuditLogEntry> = {}) => auditKind(entry(action, over));
  expect(kind('prefs.updated')).toBe('changed their preferences');
  expect(kind('request.approved', { after: { title: 'Winter social catering', status: 'approved' } })).toBe('approved a purchase request');
  expect(kind('user.updated', { before: { name: 'Sam Rivera', active: true }, after: { name: 'Sam Rivera', active: false } })).toBe('deactivated an account');
  expect(kind('user.created', { entityId: 'u1', after: { name: 'Priya Shah' } })).toBe('joined');
  expect(kind('access.added', { entityId: 'a@example.org' })).toBe('added someone to the sign-in list');
  expect(kind('connection.updated', { entityId: 'discord-bot' })).toBe('changed a connection');
  expect(kind('discord_message.updated', { after: { name: 'Purchase held', enabled: false } })).toBe('changed a Discord message');
  expect(kind('token.created', { after: { name: 'Luma scraper' } })).toBe('created a service token');
  expect(kind('invite.dm', { after: { status: 'sent' } })).toBe('sent an invite on Discord');
  const portal = { actor: null, entityType: 'buildspace_launchpad_project', after: { accountId: 'a1', value: { name: 'Solar kiosk' } } };
  expect(kind('buildspace_launchpad.portal.project_saved', portal)).toBe('changed their project');
});

test('a program’s date is named, with what was done to it', () => {
  const on = { entityType: 'program', entityId: 'p1' };
  const after = { name: 'BuildHer', onDate: '2026-11-18', kind: 'skip', newStartsAt: null, newEndsAt: null, newLocation: null };
  expect(says('program.exception', { ...on, after })).toBe('skipped the Nov 18, 2026 session of BuildHer');
  expect(says('program.exception', { ...on, after: { ...after, kind: 'move', newStartsAt: '2026-11-21T18:00:00Z' } })).toBe('moved the Nov 18, 2026 session of BuildHer to Nov 21, 2026');
  expect(says('program.exception', { ...on, after: { ...after, kind: '' } })).toBe('put the Nov 18, 2026 session of BuildHer back as planned');
  // Entries from before the name was recorded, and the Action filter, which names nothing.
  expect(says('program.exception', { ...on, after: { onDate: '2026-11-18', kind: 'skip' } })).toBe('skipped the Nov 18, 2026 session of a program');
  expect(auditKind(entry('program.exception', { ...on, after }))).toBe('skipped a session of a program');
});

test('a line of an opened group says what that entry changed', () => {
  const change = (action: string, before: object | null, after: object | null) => auditChange(entry(action, { before, after }));
  expect(change('discord_message.updated', { name: 'Purchase held', enabled: true }, { name: 'Purchase held', enabled: false })).toBe('turned off');
  expect(change('subteam.permissions_updated', { name: 'Design', permissions: ['manage_teams'] }, { name: 'Design', permissions: ['admin', 'edit_officers'] }))
    .toBe('added Admin, Edit officers; removed Manage teams');
  expect(change('event.updated', { name: 'Pitch night', location: null, startsAt: 'a', updatedAt: '1' }, { name: 'Pitch night', location: 'HUB 250', startsAt: 'b', updatedAt: '2' })).toBe('place, start');
  // An event has two texts; anything else has a description.
  const texts = (entityType: string) => auditChange(entry('x.updated', { entityType, before: { description: 'a', lumaDescription: 'a' }, after: { description: 'b', lumaDescription: 'b' } }));
  expect(texts('event')).toBe('notes, Luma description');
  expect(texts('buildspace_project')).toBe('description, Luma description');
  // A field without a plain name is left out, and nothing is made up.
  expect(change('event.updated', { updatedAt: '1', notionUrl: 'a' }, { updatedAt: '2', notionUrl: 'b' })).toBeNull();
  expect(change('prefs.updated', null, null)).toBeNull();
});

test('the same thing by the same person, several times in a row, is one line', () => {
  const sam = { actor: { id: 'u2', name: 'Sam Rivera', avatarUrl: null } };
  const list = [
    entry('prefs.updated', { id: '1' }), entry('prefs.updated', { id: '2' }), entry('prefs.updated', { id: '3', ...sam }),
    entry('prefs.updated', { id: '4' }), entry('event.updated', { id: '5', after: { name: 'Pitch night' } }), entry('event.updated', { id: '6', after: { name: 'Demo day' } }),
    entry('event.updated', { id: '7', actorAgentName: 'Claude Code', after: { name: 'Demo day' } }),
  ];
  expect(foldRepeats(list).map((same) => same.map((e) => e.id))).toEqual([['1', '2'], ['3'], ['4'], ['5'], ['6'], ['7']]);
  // What an officer did, and what a token did for them, are two lines.
  expect(foldRepeats([entry('prefs.updated', { id: '1' }), entry('prefs.updated', { id: '2', actorTokenName: 'Dobby' })])).toHaveLength(2);
  expect(foldRepeats([])).toEqual([]);
});

test('entries of different people, targets or actions are never one line, even in the same words', () => {
  const lines = (...list: AuditLogEntry[]) => foldRepeats(list).length;
  const officer = (entityId: string) => entry('officer.updated', { entityType: 'user', entityId, after: { title: 'Treasurer' } });
  expect(auditSentence(officer('u2'))).toEqual(auditSentence(officer('u3')));
  expect(lines(officer('u2'), officer('u3'))).toBe(2);
  expect(lines(officer('u2'), officer('u2'))).toBe(1);
  // Two people with one name.
  expect(lines(entry('members.synced', { entityId: null }), entry('members.synced', { entityId: null, actor: { id: 'u9', name: 'Priya Shah', avatarUrl: null } }))).toBe(2);
  // Two actions with one sentence.
  const accepted = ['invite.accepted', 'buildspace_launchpad.account.accepted'].map((a) => entry(a));
  expect(auditSentence(accepted[0]!)).toEqual(auditSentence(accepted[1]!));
  expect(lines(...accepted)).toBe(2);
  // Two kinds of record with one id.
  expect(lines(entry('prefs.updated', { entityType: 'user' }), entry('prefs.updated', { entityType: 'user_prefs' }))).toBe(2);
  // Two portal accounts, and two guests of one event.
  const portal = (accountId: string) => entry('buildspace_launchpad.portal.project_saved', { actor: null, entityType: 'buildspace_launchpad_project', after: { accountId, value: {} } });
  expect(lines(portal('a1'), portal('a2'))).toBe(2);
  expect(lines(portal('a1'), portal('a1'))).toBe(1);
  const guest = (guestId: string) => entry('event.luma_guest', { entityType: 'event', after: { guestId, requested: 'approved' } });
  expect(lines(guest('g1'), guest('g2'))).toBe(2);
});

test('an action without a sentence shows its own name, never the kind of record', () => {
  for (const action of ['calendar.something_new', 'constructor']) {
    expect(auditSentence(entry(action, { actor: null, entityType: 'user' }))).toEqual({ who: 'The dashboard', actor: 'The dashboard', what: `made a change: ${action}` });
  }
});

test('an officer’s calendar is not the officer', () => {
  const about = { actor: null, entityType: 'user', entityId: 'u2' };
  expect(says('calendar.deleted', about)).toBe('deleted an officer’s club calendar');
  expect(says('calendar.created', about)).toBe('made an officer’s club calendar');
  expect(says('owner.bootstrap', { ...about, after: { name: 'Sam Rivera' } })).toBe('made Sam Rivera the first owner');
});

test('an account someone made by accepting their invite says they joined', () => {
  const made = { entityType: 'user', after: { name: 'Priya Shah' } };
  expect(says('user.created', { ...made, entityId: 'u1' })).toBe('joined');
  expect(says('user.created', { ...made, entityId: 'u2', after: { name: 'Alex Kim' } })).toBe('added an account for Alex Kim');
});

test('the words follow what the entry says happened', () => {
  expect(says('invite.dm', { after: { status: 'sent' } })).toBe('sent an invite on Discord');
  expect(says('invite.dm', { after: { status: 'failed' } })).toBe('could not send an invite on Discord');
  expect(says('request.approved', { before: { title: 'Lanyards', status: 'fulfilling' }, after: { title: 'Lanyards', status: 'approved' } })).toBe('stopped buying Lanyards');
  expect(says('fiscal_period.closed', { before: { name: 'October 2026' } })).toBe('closed October 2026');
  expect(says('fiscal_period.locked', { before: { name: 'October 2026' } })).toBe('locked October 2026');
  // Entries from before the keys were camelCase: the log is append-only, so they stay.
  expect(says('fiscal_period.closed', { before: { Name: 'October 2026' } })).toBe('closed October 2026');
  expect(says('fiscal_period.locked', { before: { Name: 'October 2026' } })).toBe('locked October 2026');
  expect(says('event.import_held', { after: { name: 'Pitch night' } })).toBe('held the import of Pitch night for review');
  expect(says('attendee.merged', { before: { name: 'Sam Rivera' } })).toBe('matched guest Sam Rivera to a member');
  expect(says('agent.revoked', { before: { client: 'Claude Code', userName: 'Sam Rivera' } })).toBe('revoked agent Claude Code for Sam Rivera');
});

test('who: an officer’s agent, a token, and the dashboard itself', () => {
  expect(auditSentence(entry('prefs.updated', { actorAgentName: 'Claude Code' }))).toMatchObject({ who: 'Priya Shah via Claude Code', actor: 'Priya Shah' });
  expect(auditSentence(entry('event.updated', { actor: null, actorTokenName: 'Luma reader' })).who).toBe('token “Luma reader”');
  // A token that acts for an officer: both, and the filter still has the officer once.
  expect(auditSentence(entry('request.submitted', { actorTokenName: 'Dobby' }))).toMatchObject({ who: 'Priya Shah via token “Dobby”', actor: 'Priya Shah' });
  expect(auditSentence(entry('access.added', { actor: null })).who).toBe('The dashboard');
  // A builder or mentor on the Launchpad portal: the entry names their account, and no officer.
  const portal = { actor: null, entityType: 'buildspace_launchpad_project', after: { accountId: 'a1', value: { name: 'Solar kiosk' } } };
  expect(auditSentence(entry('buildspace_launchpad.portal.project_saved', portal))).toEqual({ who: 'A Launchpad portal account', actor: 'A Launchpad portal account', what: 'changed Solar kiosk' });
});
