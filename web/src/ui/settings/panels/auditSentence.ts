/**
 * What the Audit log says happened, after the person's name: "changed their preferences".
 * Home's activity says the same. Every action the server writes has one (scripts/audit-actions.test.mjs); another shows its name.
 */
import type { AuditLogEntry } from '../../../lib/contracts';
import { fmtDate, plural } from '../../../lib/format';
import { TEAM_PERMISSIONS } from '../../../lib/teamPermissions';
import { auditActor } from '../../widgets/activity/audit';

type Entry = Pick<AuditLogEntry, 'action' | 'actor' | 'actorTokenName' | 'actorAgentName' | 'entityType' | 'entityId' | 'before' | 'after'>;
type Fields = Record<string, unknown>;
const fields = (v: unknown): Fields => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Fields) : {});

/** `name`: what it happened to, as the entry recorded it. `or`: that, or these words when it has none. */
interface About { before: Fields; after: Fields; name: string | null; or: (words: string) => string; own: boolean; entity: string; id: string | null }
type Sentence = string | ((a: About) => string);

const about = (verb: string, words: string): Sentence => (a) => `${verb} ${a.or(words)}`;
const text = (v: unknown) => (typeof v === 'string' && v.trim() ? v.trim() : null);

const people = (n: unknown) => (typeof n === 'number' ? plural(n, 'person', 'people') : 'people');

/** An entry about someone in a group invite has no name or email, only which of the two changed. */
const groupChange = (v: unknown) => (Array.isArray(v) && v.length ? `someone’s ${v.join(' and ')}` : 'someone');

const SENTENCES: Record<string, Sentence> = {
  'prefs.updated': 'changed their preferences',
  'profile.updated': 'changed their profile',
  'profile.emails_updated': 'changed their email addresses',
  'onboarding.completed': 'finished setting up their account',
  'calendar_widget.updated': 'changed their calendar on Home',
  'calendar.mode_changed': 'changed how they get meetings',
  'calendar.email_changed': 'changed where their invitations go',
  'calendar.google_retired': 'removed the connection to an officer’s own Google Calendar',
  'calendar.google_retire_failed': 'could not remove the connection to an officer’s own Google Calendar',
  'calendar.created': 'made an officer’s club calendar',
  'calendar.recovered': 'found an officer’s club calendar again',
  'calendar.renamed': 'renamed an officer’s club calendar',
  'calendar.shared': 'shared an officer’s club calendar with them',
  'calendar.unshared': 'stopped sharing an officer’s club calendar with them',
  'calendar.deleted': 'deleted an officer’s club calendar',
  'calendar.repair_requested': 'asked for a repair of an officer’s club calendar',
  'orgcal.rsvp_changed': 'answered a meeting invitation',

  // Accepting an invite makes the account, and is recorded as the new officer's own doing.
  'user.created': (a) => (a.own ? 'joined' : `added an account for ${a.or('an officer')}`),
  'user.updated': (a) => {
    const whose = a.own ? 'their own account' : a.name ? `${a.name}’s account` : 'an account';
    if (a.before.active === true && a.after.active === false) return `deactivated ${whose}`;
    if (a.before.active === false && a.after.active === true) return `reactivated ${whose}`;
    return `changed ${whose}`;
  },
  'officer.updated': (a) => `changed ${a.name ? `${a.name}’s` : 'an officer’s'} details`,
  'officer.made_former': (a) => `made ${a.or('an officer')} a former officer`,
  'officer.made_again': (a) => `made ${a.or('a former officer')} an officer again`,
  'owner.added': (a) => `made ${a.or('an officer')} a co-owner`,
  'owner.removed': (a) => `removed ${a.or('an officer')} as an owner`,
  'owner.transferred': 'transferred ownership',
  'owner.bootstrap': (a) => `made ${a.or('an officer')} the first owner`,
  'user.provision_owner': 'made an officer an owner, from the server',
  'invite.created': about('invited', 'a new officer'),
  'invite.updated': (a) => `changed ${a.name ? `${a.name}’s` : 'an'} invite`,
  'invite.reissued': (a) => `made a new invite link for ${a.or('an officer')}`,
  'invite.revoked': (a) => `revoked ${a.name ? `${a.name}’s` : 'an'} invite`,
  'invite.accepted': 'accepted their invite',
  'invite.dm': (a) => (a.after.status === 'sent' ? 'sent an invite on Discord' : 'could not send an invite on Discord'),

  'invite_group.created': (a) => `invited a group of ${people(a.after.added)}`,
  'invite_group.people_added': (a) => `added ${people(a.after.added)} to a group invite`,
  'invite_group.person_updated': (a) => `changed ${groupChange(a.after.changed)} in a group invite`,
  'invite_group.person_removed': 'removed someone from a group invite',
  'invite_group.expiry_changed': 'changed when a group invite’s link ends',
  'invite_group.turned_off': 'turned off a group invite’s link',
  'invite_group.expired': 'ended a group invite whose time was over',
  'invite_group.joined': 'joined through a group invite',

  'subteam.created': (a) => `added ${a.name ? `the ${a.name} team` : 'a team'}`,
  'subteam.deleted': (a) => `removed ${a.name ? `the ${a.name} team` : 'a team'}`,
  'subteam.renamed': (a) => (text(a.before.name) && a.name ? `renamed ${text(a.before.name)} to ${a.name}` : 'renamed a team'),
  'subteam.updated': (a) => `changed ${a.name ? `the ${a.name} team` : 'a team'}`,
  'subteam.permissions_updated': (a) => `changed what ${a.name ? `the ${a.name} team` : 'a team'} may do`,
  'club_settings.updated': 'changed the club’s details',
  'club_settings.link_icon_uploaded': (a) => `gave ${{ website: 'the club website', notion: 'Notion', drive: 'Google Drive' }[String(a.after.link)] ?? 'a club link'} a new icon`,
  'welcome_picture.added': 'added a welcome picture',
  'welcome_pictures.updated': 'changed the welcome pictures',
  'org_setup.completed': 'finished setting up the organization',
  'org_setup.step': 'went on with organization setup',

  'request.created': about('started', 'a purchase request'),
  'request.created_submitted': about('asked for', 'a purchase'),
  'request.submitted': about('submitted', 'a purchase request'),
  'request.updated': about('changed', 'a purchase request'),
  // A request someone was buying goes back to approved when they stop.
  'request.approved': (a) => `${a.before.status === 'fulfilling' ? 'stopped buying' : 'approved'} ${a.or('a purchase request')}`,
  'request.denied': about('turned down', 'a purchase request'),
  'request.fulfilling': about('started buying', 'a purchase request'),
  'request.fulfilled': (a) => `marked ${a.or('a purchase request')} as bought`,
  'request.reimbursed': about('reimbursed', 'a purchase request'),
  'request.closed': about('closed', 'a purchase request'),
  'request.cancelled': about('cancelled', 'a purchase request'),
  'request.deleted': about('deleted', 'a purchase request'),
  'request.attachment': 'added a file to a purchase request',
  'budget.replaced': (a) => (a.after.fiscalYear ? `changed the FY${String(a.after.fiscalYear)} budget` : 'changed a budget'),
  'fiscal_year.periods_created': 'set up a fiscal year',
  // Older entries hold `Name`, and the log is append-only.
  'fiscal_period.closed': (a) => `closed ${text(a.before.name ?? a.before.Name) ?? 'a fiscal period'}`,
  'fiscal_period.locked': (a) => `locked ${text(a.before.name ?? a.before.Name) ?? 'a fiscal period'}`,
  'job.claimed': 'took on an approved purchase',
  'job.done': 'finished an approved purchase',
  'job.failed': 'could not finish an approved purchase',
  'job.queued': 'could not finish an approved purchase, so it waits for another try',
  'job.held_for_review': 'held a purchase for review',

  'event.created': about('added', 'an event'),
  'event.updated': about('changed', 'an event'),
  'event.deleted': about('deleted', 'an event'),
  // Meeting notes: never their title or text (docs/meeting-notes.md).
  'event.meeting_added': 'added meeting notes to an event’s notes',
  'event.meeting_removed': 'took meeting notes out of an event’s notes',
  'meeting_note.shared': 'shared meeting notes with every officer',
  'meeting_note.made_private': 'made meeting notes private',
  'meeting_note.readers_changed': 'changed who can read private meeting notes',
  'meeting_note.updated': 'changed meeting notes',
  'meeting_note.deleted': 'deleted meeting notes',
  'event.design_need': (a) => `changed whether ${a.or('an event')} needs a design`,
  'event.cover_set': 'set an event’s cover',
  'event.cover_removed': 'removed an event’s cover',
  'event.imported': (a) =>
    a.after.kind === 'reflections' ? 'imported survey answers into an event' : a.after.kind === 'luma_guests' ? 'imported guests into an event' : 'imported events or guests',
  'event.import_held': (a) => `held the import of ${a.or('an event')} for review`,
  'event.import_discarded': (a) => `discarded the import of ${a.or('an event')}`,
  'event.import_resolved': (a) => `said a held import is ${a.after.sameEvent === true ? 'an event already here' : 'an event of its own'}`,
  'event.import_answer_closed': 'took back which event a Luma import belongs to',
  'event.luma_guest': 'asked Luma to approve or decline a guest',
  'event.luma_conflict': 'kept the dashboard’s version of an event over Luma’s',
  'attendee.merged': (a) => `matched ${a.name ? `guest ${a.name}` : 'a guest'} to a member`,
  'attendee.unmerged': 'took a guest’s event visits back from a member',
  'attendance.moved': 'moved event visits from one member to another',
  'match_review.confirmed': 'said a guest is a member',
  'match_review.rejected': 'said a guest is not the member they were matched to',
  'orgcal.saved': about('saved', 'a meeting'),
  'orgcal.deleted': about('deleted', 'a meeting'),
  'program.saved': about('saved', 'a program'),
  'program.deleted': about('deleted', 'a program'),
  'program.exception': (a) => {
    const day = text(a.after.onDate);
    const session = `${day ? `the ${fmtDate(day)} session` : 'a session'} of ${a.or('a program')}`;
    const to = text(a.after.newStartsAt);
    if (a.after.kind === 'skip') return `skipped ${session}`;
    if (a.after.kind === 'move') return `moved ${session}${to ? ` to ${fmtDate(to)}` : ''}`;
    return `put ${session} back as planned`;
  },
  'program_track.created': (a) => `added ${a.name ? `the ${a.name} track` : 'a track'}`,
  'program_track.updated': (a) => `changed ${a.name ? `the ${a.name} track` : 'a track'}`,

  'design_request.created': about('asked for', 'a design'),
  'design_request.updated': about('changed', 'a design request'),
  'design_request.moved': about('moved', 'a design request'),
  'design_request.assigned': (a) => `changed who does ${a.or('a design request')}`,
  'design_request.approved': about('approved', 'a design'),
  'design_request.delivery_overridden': (a) => `marked ${a.or('a design request')} as delivered without the requester’s approval`,
  'design_request.commented': 'commented on a design request',
  'design_request.file': 'added a file to a design request',
  'design_request.files_orphaned': 'could not remove a design request’s files from storage',
  'design_request.deleted': about('deleted', 'a design request'),

  'contact.created': (a) => `created ${a.name ? `contact ${a.name}` : 'a contact'}`,
  'contact.updated': (a) => `changed ${a.name ? `contact ${a.name}` : 'a contact'}`,
  'contact.deleted': (a) => `deleted ${a.name ? `contact ${a.name}` : 'a contact'}`,
  'contact_type.created': (a) => `created ${a.name ? `contact type ${a.name}` : 'a contact type'}`,
  'contact_type.updated': (a) => `changed ${a.name ? `contact type ${a.name}` : 'a contact type'}`,
  'contact_type.deleted': (a) => `deleted ${a.name ? `contact type ${a.name}` : 'a contact type'}`,
  'contact.outreach_logged': 'logged outreach to a contact',
  'member.updated': 'changed a member',
  'member.update_requested': 'asked for a change to a member',
  'member.update_failed': 'could not change a member, because Cloudflare refused',
  'member.update_unconfirmed': 'asked for a change to a member that Cloudflare has not confirmed',
  'member.removed': 'removed a member',
  'member.remove_requested': 'asked to remove a member',
  'member.remove_failed': 'could not remove a member, because Cloudflare refused',
  'member.remove_unconfirmed': 'asked to remove a member, and Cloudflare has not confirmed it',
  'member.remove_settled': 'kept a member whose removal was never confirmed, because Cloudflare still has them',
  'member.restored': 'brought back a removed member',
  'member.restore_requested': 'asked to bring back a removed member',
  'member.restore_failed': 'could not bring back a removed member',
  'member.restore_unconfirmed': 'asked to bring back a removed member, and Cloudflare has not confirmed it',
  'member.restore_settled': 'saw that the return of a removed member is complete',
  'member.deleted': 'deleted a member for good',
  'member.delete_requested': 'asked to delete a member for good',
  'member.delete_failed': 'could not delete a member, because Cloudflare refused',
  'member.delete_unconfirmed': 'asked to delete a member for good, and Cloudflare has not confirmed it',
  'member.merged': 'merged two records of a member',
  'member.merge_requested': 'asked to merge two records of a member',
  'member.merge_failed': 'could not merge two records of a member, so nothing changed',
  'member.merge_unconfirmed': 'asked to merge two records of a member, and Cloudflare has not confirmed it',
  'member.merge_unfinished': 'stopped a merge of two member records, or its undo, half way: someone has to look at it',
  'member.merge_looked_again': 'asked the dashboard to look again at an unfinished merge of two member records, or its undo',
  'member.merge_undone': 'undid a merge of two member records',
  'member.merge_undo_requested': 'asked to undo a merge of two member records',
  'member.merge_undo_failed': 'could not undo a merge of two member records, so they are still merged',
  'member.merge_undo_unconfirmed': 'asked to undo a merge of two member records, and Cloudflare has not confirmed it',
  'member.duplicate_dismissed': 'said that two member records are different people',
  'member.duplicate_dismissal_undone': 'took back that two member records are different people',
  'member.officer_pair_dismissed': 'said that an officer and a member are different people',
  'member.officer_pair_dismissal_undone': 'took back that an officer and a member are different people',
  'member.officer_linked': 'linked an officer account to a member record',
  'member.officer_unlinked': 'unlinked an officer account from a member record',
  'member.former_marked': 'marked a member as a former officer',
  'member.former_cleared': 'took the former officer mark off a member',
  'member.potential_alum_marked': 'marked a member as a potential alum',
  'member.potential_alum_cleared': 'took the potential alum mark off a member',
  'member_email.removed': 'took an email off a member, because it is another member’s',
  'members.synced': 'synced the member list',
  'members.exported': 'exported the member list',
  'members.paged': 'looked through the member list',

  'token.created': (a) => `created ${a.name ? `the service token “${a.name}”` : 'a service token'}`,
  'token.revoked': (a) => (text(a.before.name) ? `revoked the service token “${text(a.before.name)}”` : 'revoked a service token'),
  'token.revoked_with_user': 'revoked the service tokens of a deactivated account',
  'agent.connected': 'connected an AI agent',
  'agent.revoked': (a) => (text(a.before.client) && text(a.before.userName) ? `revoked agent ${text(a.before.client)} for ${text(a.before.userName)}` : 'revoked an officer’s agent'),
  'agent.revoked_code_reuse': 'was disconnected, because a sign-in code was used twice',
  'agent.revoked_token_reuse': 'was disconnected, because an old sign-in was used again',
  'agent.disconnected': (a) => (text(a.before.client) ? `disconnected their agent ${text(a.before.client)}` : 'disconnected their agent'),
  'agent.revoked_with_user': 'disconnected the AI agents of a deactivated account',

  'connection.updated': (a) => `changed ${a.id ? `the ${connection(a.id)}` : 'a'} connection`,
  'connection.cleared': (a) => `removed ${a.id ? `the ${connection(a.id)}` : 'a'} connection`,
  'discord_message.updated': (a) => `changed ${a.name ? `the Discord message “${a.name}”` : 'a Discord message'}`,
  'discord_bot_settings.updated': 'changed the Discord bot’s settings',
  'backup_settings.updated': 'changed the backup schedule',
  'luma.plan': 'changed the Luma plan',
  'luma.key_saved': 'saved the Luma API key',
  'luma.key_removed': 'removed the Luma API key',
  'luma.webhook': 'connected Luma’s webhook',
  'luma.webhook_replacing': 'started to replace Luma’s webhook',
  'drive.google_connected': 'connected Google Drive',
  'drive.google_disconnected': 'disconnected Google Drive',
  'drive.google_revoke_failed': 'could not confirm that Google removed the dashboard’s Drive access',
  'drive.root_set': 'chose the shared drive folder',
  'orgcal.google_connected': 'connected the club calendar’s Google account',
  'orgcal.google_disconnected': 'disconnected the club calendar’s Google account',
  'cloudflare.sync_requested': 'asked for a member sync',
  'cloudflare.synced': 'synced the numbers from Cloudflare',
  'cloudflare.sync_failed': 'could not sync with Cloudflare',
  'token_sealing_key.accepted': 'accepted a new token sealing key, from the server',

  'access.added': (a) => `added ${a.entity} to the sign-in list`,
  'access.removed': (a) => `removed ${a.entity} from the sign-in list`,
  'access.approved': 'approved changes to the sign-in list',
  'access.paused': 'paused the sign-in list sync',
  'access.resumed': 'resumed the sign-in list sync',
  'access.held': 'held changes to the sign-in list for review',
  'access.restore_requested': (a) => `asked to restore sign-in for ${a.entity}`,
  'access.approval_expired': 'let go of an approval, because the sign-in list changes are different now',
  'access.grant_extended': (a) => `kept ${a.entity} on the sign-in list for longer`,
  'access.drift': (a) => (a.after.what === 'removed_by_hand' ? `saw that ${a.entity} was taken off the sign-in list by hand` : 'saw that the sign-in list was changed by hand'),
  'access.drift_checked': 'checked a change made to the sign-in list by hand',
  'access.readded_by_hand': (a) => `saw that ${a.entity} was put back on the sign-in list by hand`,
  'access.unmanaged': (a) => `found ${a.entity} on the sign-in list, which the dashboard did not add`,
  'access.taken_over': 'took over emails on the sign-in list',
  'access.released': (a) => `let go of ${a.entity}, which stays on the sign-in list`,
  'access.failing': 'could not update the sign-in list',
  'access.recovered': 'reached the sign-in list again',
  'access.revoked': (a) => `signed out ${a.entity}`,
  'access.revoke_failed': (a) => `could not sign out ${a.entity}`,
  'access.revoke_skipped': (a) => `did not sign out ${a.entity}, because the sync may not end sessions`,
  'access.revoke_cancelled': (a) => `did not sign out ${a.entity}, who has access again`,
  'access_email.captured': 'had the email they sign in with added to their account',
  'access_email.conflict': 'signed in with an email that doesn’t match their account',

  'buildspace_launchpad.schedule.updated': 'changed the Launchpad’s weekly schedule',
  'buildspace_launchpad.cohort.created': about('added', 'a Launchpad cohort'),
  'buildspace_launchpad.cohort.updated': about('changed', 'a Launchpad cohort'),
  'buildspace_launchpad.cohort.archived': about('archived', 'a Launchpad cohort'),
  'buildspace_launchpad.cohort.restored': about('restored', 'a Launchpad cohort'),
  'buildspace_launchpad.cohort.deleted': about('deleted', 'a Launchpad cohort'),
  'buildspace_launchpad.project.saved': about('saved', 'a Launchpad project'),
  'buildspace_launchpad.project.archived': 'archived a Launchpad project',
  'buildspace_launchpad.project.restored': 'restored a Launchpad project',
  'buildspace_launchpad.project.deleted': about('deleted', 'a Launchpad project'),
  'buildspace_launchpad.project.mentor_auto_assigned': 'matched a mentor to a Launchpad project',
  'buildspace_launchpad.person.saved': (a) => `saved ${a.or('someone')} in the Launchpad`,
  'buildspace_launchpad.person.archived': 'archived someone in the Launchpad',
  'buildspace_launchpad.person.restored': 'restored someone in the Launchpad',
  'buildspace_launchpad.person.deleted': (a) => `deleted ${a.or('someone')} from the Launchpad`,
  'buildspace_launchpad.activity.created': 'posted in the Launchpad',
  'buildspace_launchpad.activity.resolved': 'resolved a Launchpad request',
  'buildspace_launchpad.mentor.settings_saved': 'changed a mentor’s Launchpad settings',
  'buildspace_launchpad.account.invited': (a) => `invited ${text(a.after.email) ?? 'someone'} to the Launchpad portal`,
  'buildspace_launchpad.account.reissued': (a) => `made a new Launchpad portal link for ${text(a.after.email) ?? 'someone'}`,
  'buildspace_launchpad.account.enabled': 'turned a Launchpad portal account on',
  'buildspace_launchpad.account.disabled': 'turned a Launchpad portal account off',
  'buildspace_launchpad.account.revoked': (a) => `revoked the Launchpad portal invite of ${text(a.before.email) ?? 'someone'}`,
  'buildspace_launchpad.account.deleted': (a) => `deleted the Launchpad portal account of ${text(a.before.email) ?? 'someone'}`,
  'buildspace_launchpad.account.accepted': 'accepted their invite',
  'buildspace_launchpad.account.detached': 'moved their Discord sign-in from another portal account',
  'buildspace_launchpad.portal.onboarded': 'finished setting up their account',
  'buildspace_launchpad.portal.profile_saved': 'changed their profile',
  'buildspace_launchpad.portal.project_saved': about('changed', 'their project'),
};

const connection = (id: string) => id.replace(/[._-]/g, ' ').replace(/\b(discord|google|smtp|luma|cloudflare)\b/g, (w) => (w === 'smtp' ? 'SMTP' : w[0]!.toUpperCase() + w.slice(1)));

const PERSON = /^(user|invite|contact|member|attendee)|person|account/;

/** Who did it and what they did. `actor` is the person (or token) alone, so filters group an officer with their agents. */
export function auditSentence(e: Entry): { who: string; actor: string; what: string } {
  const summary = auditActor(e);
  const before = fields(e.before);
  let after = fields(e.after);
  const nobody = !e.actor && !e.actorTokenName;
  // A builder or mentor, who is no officer: the server puts their account in the entry instead.
  const portal = nobody && e.entityType.startsWith('buildspace_launchpad') && !!text(after.accountId);
  const self = portal ? 'A Launchpad portal account' : 'The dashboard';
  if (portal) after = fields(after.value);
  const who = nobody ? summary.who.replace(/^system/, self) : summary.who;
  const actor = nobody ? self : summary.actor;
  const sentence = Object.hasOwn(SENTENCES, e.action) ? SENTENCES[e.action]! : null;
  if (!sentence) return { who, actor, what: `made a change: ${e.action}` };
  if (typeof sentence === 'string') return { who, actor, what: sentence };
  // A person's title is their role, not what they are called.
  const title = (f: Fields) => (PERSON.test(e.entityType) ? null : text(f.title));
  const name = text(after.name) ?? title(after) ?? text(before.name) ?? title(before);
  return { who, actor, what: sentence({ before, after, name, or: (words) => name ?? words, own: !!e.actor && e.actor.id === e.entityId, entity: e.entityType === 'access_sync' && text(after.groupId) ? 'a person of a group invite' : e.entityId ?? 'someone', id: e.entityId }) };
}

/** What an entry names its subject by. The rest (a status, on or off) says what happened. */
const NAMING = new Set(['name', 'title', 'Name', 'client', 'userName', 'email', 'fiscalYear', 'onDate', 'newStartsAt', 'groupId', 'changed']);
const unnamed = (v: unknown): Fields =>
  Object.fromEntries(Object.entries(fields(v)).filter(([k]) => !NAMING.has(k)).map(([k, x]) => [k, k === 'value' ? unnamed(x) : x]));

/** The sentence without names, "approved a purchase request": what the Action filter lists. */
export const auditKind = (e: Entry): string =>
  auditSentence({ ...e, entityId: e.actor && e.actor.id === e.entityId ? e.entityId : null, before: unnamed(e.before), after: unnamed(e.after) }).what;

/** What officers call the fields that a change may touch. One that isn't here goes unsaid: never its code name. */
const FIELDS: Record<string, string> = {
  name: 'name', title: 'title', status: 'status', stage: 'stage', role: 'role', startTerm: 'start term', subteamIds: 'teams',
  startsAt: 'start', endsAt: 'end', tentativeFrom: 'dates', tentativeTo: 'dates', location: 'place', capacity: 'capacity', description: 'description', lumaDescription: 'Luma description',
  hostUserId: 'host', hostSubteamId: 'team', hostTeamIds: 'teams', hostOfficerIds: 'hosts', designNeed: 'design need',
  vendor: 'vendor', quantity: 'quantity', unitCostCents: 'cost', taxShipCents: 'tax and shipping', neededBy: 'needed-by date', justification: 'reason',
  expenseAccountId: 'kind of cost', fundId: 'fund', eventId: 'event', itemUrl: 'link',
  type: 'type', brief: 'brief', dueDate: 'due date', assigneeId: 'designer', formats: 'formats', references: 'references', program: 'program', urgency: 'urgency',
  org: 'organization', topics: 'topics', email: 'email', linkedin: 'LinkedIn', notes: 'notes',
  timezone: 'time zone', widgetLayout: 'Home layout', weekday: 'day', startsOn: 'first date', endsOn: 'last date',
};

/** What one of several same-worded entries changed ("turned off", "place, start"), or null when it doesn't say. */
export function auditChange(e: Entry): string | null {
  const before = fields(e.before);
  const after = fields(e.after);
  if (e.action === 'discord_message.updated' && typeof after.enabled === 'boolean') return after.enabled ? 'turned on' : 'turned off';
  if (e.action === 'subteam.permissions_updated') {
    const list = (v: unknown) => (Array.isArray(v) ? v.filter((p): p is keyof typeof TEAM_PERMISSIONS => typeof p === 'string' && Object.hasOwn(TEAM_PERMISSIONS, p)) : []);
    const [had, has] = [list(before.permissions), list(after.permissions)];
    const say = (word: string, keys: typeof had) => (keys.length ? `${word} ${keys.map((p) => TEAM_PERMISSIONS[p][0]).join(', ')}` : '');
    return [say('added', has.filter((p) => !had.includes(p))), say('removed', had.filter((p) => !has.includes(p)))].filter(Boolean).join('; ') || null;
  }
  const changed = Object.keys(after).filter((k) => Object.hasOwn(before, k) && Object.hasOwn(FIELDS, k) && JSON.stringify(before[k]) !== JSON.stringify(after[k]));
  // An event's description is its notes.
  return [...new Set(changed.map((k) => (k === 'description' && e.entityType === 'event' ? 'notes' : FIELDS[k]!)))].join(', ') || null;
}

/**
 * Entries that follow each other are one line when the same person did the same thing to the same
 * target. The sentence alone can't tell: "changed an officer’s details" may be of two officers, and
 * two Launchpad portal accounts have the same name here.
 */
export function foldRepeats<E extends Entry>(entries: E[]): E[][] {
  const lines: E[][] = [];
  let last = '';
  for (const e of entries) {
    const s = auditSentence(e);
    const after = fields(e.after);
    const says = JSON.stringify([e.action, e.actor?.id, s.who, s.what, e.entityType, e.entityId, after.accountId, after.guestId]);
    if (says === last) lines.at(-1)!.push(e);
    else lines.push([e]);
    last = says;
  }
  return lines;
}
