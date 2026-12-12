/**
 * What the Audit log says happened, after the person's name: "changed their preferences". Only
 * the Audit log uses these; Home's activity keeps its own words (widgets/activity/audit.ts), which
 * are also what an action without a sentence here falls back to.
 */
import type { AuditLogEntry } from '../../lib/contracts';
import { auditSummary } from '../widgets/activity/audit';

type Entry = Pick<AuditLogEntry, 'action' | 'actor' | 'actorTokenName' | 'actorAgentName' | 'entityType' | 'entityId' | 'before' | 'after'>;
type Fields = Record<string, unknown>;
const fields = (v: unknown): Fields => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Fields) : {});

/** `name`: what it happened to, as the entry recorded it. `or`: that, or these words when it has none. */
interface About { before: Fields; after: Fields; name: string | null; or: (words: string) => string; own: boolean; entity: string }
type Sentence = string | ((a: About) => string);

const about = (verb: string, words: string): Sentence => (a) => `${verb} ${a.or(words)}`;
const text = (v: unknown) => (typeof v === 'string' && v.trim() ? v.trim() : null);

const SENTENCES: Record<string, Sentence> = {
  'prefs.updated': 'changed their preferences',
  'profile.updated': 'changed their profile',
  'profile.emails_updated': 'changed their email addresses',
  'onboarding.completed': 'finished setting up their account',
  'calendar_widget.updated': 'changed their calendar on Home',
  'calendar.mode_changed': 'changed how they get meetings',
  'calendar.email_changed': 'changed where their invitations go',
  'orgcal.rsvp_changed': 'answered a meeting invitation',

  'user.created': about('added an account for', 'an officer'),
  'user.updated': (a) => {
    const whose = a.own ? 'their own account' : a.name ? `${a.name}’s account` : 'an account';
    if (a.before.active === true && a.after.active === false) return `deactivated ${whose}`;
    if (a.before.active === false && a.after.active === true) return `reactivated ${whose}`;
    return `changed ${whose}`;
  },
  'officer.updated': (a) => `changed ${a.name ? `${a.name}’s` : 'an officer’s'} details`,
  'owner.added': (a) => `made ${a.or('an officer')} a co-owner`,
  'owner.removed': (a) => `removed ${a.or('an officer')} as an owner`,
  'owner.transferred': 'transferred ownership',
  'invite.created': about('invited', 'a new officer'),
  'invite.updated': (a) => `changed ${a.name ? `${a.name}’s` : 'an'} invite`,
  'invite.reissued': (a) => `made a new invite link for ${a.or('an officer')}`,
  'invite.revoked': (a) => `revoked ${a.name ? `${a.name}’s` : 'an'} invite`,
  'invite.accepted': 'accepted their invite',

  'subteam.created': (a) => `added the ${a.name ? `${a.name} team` : 'team'}`,
  'subteam.deleted': (a) => `removed ${a.name ? `the ${a.name} team` : 'a team'}`,
  'subteam.renamed': (a) => (text(a.before.name) && a.name ? `renamed ${text(a.before.name)} to ${a.name}` : 'renamed a team'),
  'subteam.updated': (a) => `changed ${a.name ? `the ${a.name} team` : 'a team'}`,
  'subteam.permissions_updated': 'changed what a team may do',
  'club_settings.updated': 'changed the club’s details',
  'org_setup.completed': 'finished setting up the organization',
  'org_setup.step': 'went on with organization setup',

  'request.created': about('started', 'a purchase request'),
  'request.created_submitted': about('asked for', 'a purchase'),
  'request.submitted': about('submitted', 'a purchase request'),
  'request.updated': about('changed', 'a purchase request'),
  'request.approved': about('approved', 'a purchase request'),
  'request.denied': about('turned down', 'a purchase request'),
  'request.fulfilled': about('marked as bought', 'a purchase request'),
  'request.reimbursed': about('reimbursed', 'a purchase request'),
  'request.deleted': about('deleted', 'a purchase request'),
  'request.attachment': 'added a file to a purchase request',
  'budget.replaced': (a) => (a.after.fiscalYear ? `changed the FY${String(a.after.fiscalYear)} budget` : 'changed a budget'),
  'fiscal_year.periods_created': 'set up a fiscal year',

  'event.created': about('added', 'an event'),
  'event.updated': about('changed', 'an event'),
  'event.deleted': about('deleted', 'an event'),
  'event.canceled': about('canceled', 'an event'),
  'event.cover_set': 'set an event’s cover',
  'event.cover_removed': 'removed an event’s cover',
  'event.imported': 'imported events or guests',
  'event.luma_guest': 'changed a guest’s answer on Luma',
  'orgcal.saved': about('saved', 'a meeting'),
  'orgcal.deleted': about('deleted', 'a meeting'),
  'program.saved': about('saved', 'a program'),
  'program.deleted': about('deleted', 'a program'),

  'design_request.created': about('asked for', 'a design'),
  'design_request.updated': about('changed', 'a design request'),
  'design_request.moved': about('moved', 'a design request'),
  'design_request.assigned': (a) => `changed who does ${a.or('a design request')}`,
  'design_request.approved': about('approved', 'a design'),
  'design_request.commented': 'commented on a design request',
  'design_request.file': 'added a file to a design request',
  'design_request.deleted': about('deleted', 'a design request'),

  'contact.created': (a) => `created contact${a.name ? ` ${a.name}` : ''}`,
  'contact.updated': (a) => `changed contact${a.name ? ` ${a.name}` : ''}`,
  'contact.deleted': (a) => `deleted contact${a.name ? ` ${a.name}` : ''}`,
  'contact.outreach_logged': 'logged outreach to a contact',
  'member.updated': 'changed a member',
  'members.exported': 'exported the member list',
  'members.paged': 'looked through the member list',

  'token.created': (a) => `created the service token ${a.name ? `“${a.name}”` : ''}`.trim(),
  'token.revoked': (a) => (text(a.before.name) ? `revoked the service token “${text(a.before.name)}”` : 'revoked a service token'),
  'token.revoked_with_user': 'revoked the service tokens of a deactivated account',
  'agent.connected': 'connected an AI agent',
  'agent.disconnected': (a) => (text(a.before.client) ? `disconnected their agent ${text(a.before.client)}` : 'disconnected an AI agent'),
  'agent.revoked_with_user': 'disconnected the AI agents of a deactivated account',

  'connection.updated': (a) => `changed the ${connection(a.entity)} connection`,
  'connection.cleared': (a) => `removed the ${connection(a.entity)} connection`,
  'discord_message.updated': 'changed a Discord message',
  'backup_settings.updated': 'changed the backup schedule',
  'luma.plan': 'changed the Luma plan',
  'luma.key_saved': 'saved the Luma API key',
  'luma.key_removed': 'removed the Luma API key',
  'luma.webhook': 'connected Luma’s webhook',
  'drive.google_connected': 'connected Google Drive',
  'drive.google_disconnected': 'disconnected Google Drive',
  'drive.root_set': 'chose the shared drive folder',
  'orgcal.google_connected': 'connected the club calendar’s Google account',
  'orgcal.google_disconnected': 'disconnected the club calendar’s Google account',
  'cloudflare.sync_requested': 'asked for a member sync',

  'access.added': (a) => `added ${a.entity} to the sign-in list`,
  'access.removed': (a) => `removed ${a.entity} from the sign-in list`,
  'access.approved': 'approved changes to the sign-in list',
  'access.paused': 'paused the sign-in list sync',
  'access.resumed': 'resumed the sign-in list sync',
  'access.held': 'held changes to the sign-in list for review',
  'access.restore_requested': (a) => `asked to restore sign-in for ${a.entity}`,
};

const connection = (id: string) => id.replace(/[._-]/g, ' ').replace(/\b(discord|google|smtp|luma|cloudflare)\b/g, (w) => (w === 'smtp' ? 'SMTP' : w[0]!.toUpperCase() + w.slice(1)));

/** Who did it and what they did. `actor` is the person (or token) alone, so filters group an officer with their agents. */
export function auditSentence(e: Entry): { who: string; actor: string; what: string } {
  const summary = auditSummary(e as AuditLogEntry);
  const nobody = !e.actor && !e.actorTokenName;
  const who = nobody ? summary.who.replace(/^system/, 'The dashboard') : summary.who;
  const actor = nobody ? 'The dashboard' : summary.actor;
  const sentence = Object.hasOwn(SENTENCES, e.action) ? SENTENCES[e.action]! : null;
  if (!sentence) return { who, actor, what: summary.what };
  if (typeof sentence === 'string') return { who, actor, what: sentence };
  const before = fields(e.before);
  const after = fields(e.after);
  const name = text(after.name) ?? text(after.title) ?? text(before.name) ?? text(before.title);
  return { who, actor, what: sentence({ before, after, name, or: (words) => name ?? words, own: !!e.actor && e.actor.id === e.entityId, entity: e.entityId ?? 'someone' }) };
}
