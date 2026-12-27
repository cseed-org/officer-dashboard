/**
 * The form of Settings > Discord bot (ui/settings/panels/BotSettingsPanel.tsx): what is typed, what is
 * saved, and what a save changes. A setting that isn't saved keeps the value from the bot's setup.
 * The server checks the same rules again (server/internal/api/bot_settings.go).
 */
import { BOT_SETTINGS_LIST_MAX, type BotSettings } from './contracts';

export const ID_FIELDS = ['memberRoleId', 'builderRoleId', 'mentorRoleId', 'officerRoleId', 'officerChannelId'] as const;
export const LIST_FIELDS = ['officerChannelViewerIds', 'mentionChannelIds'] as const;
export type IdField = (typeof ID_FIELDS)[number];
export type ListField = (typeof LIST_FIELDS)[number];
type Field = IdField | ListField | 'practiceMode';
const ROLES: readonly IdField[] = ['memberRoleId', 'builderRoleId', 'mentorRoleId', 'officerRoleId'];

export const LABELS: Record<Field, string> = {
  memberRoleId: 'Member role',
  builderRoleId: 'Builder role',
  mentorRoleId: 'Mentor role',
  officerRoleId: 'Officer role',
  officerChannelId: 'Officer channel',
  officerChannelViewerIds: 'Others who may see the officer channel',
  mentionChannelIds: '@mention channels',
  practiceMode: 'Practice mode',
};

/** What the roles that the bot gives out mean, as a hint and before a new one is saved. */
const channels = 'They get into every channel that is open to it.';
export const GIVEN_OUT = {
  memberRoleId: `The bot gives this role to everyone who verifies. ${channels}`,
  builderRoleId: `The bot gives this role to every builder in Launchpad. ${channels}`,
  mentorRoleId: `The bot gives this role to every mentor in Launchpad. ${channels}`,
};

export type ListChoice = 'setup' | 'none' | 'list';
export type BotForm = Record<IdField, string> & Record<ListField, { choice: ListChoice; text: string }> & { practiceMode: 'setup' | 'on' | 'off' };
export type BotErrors = Partial<Record<Field, string>>;

const list = (ids: string[] | undefined) => ({ choice: !ids ? 'setup' : ids.length ? 'list' : 'none', text: (ids ?? []).join('\n') }) as const;

export const toForm = (s: BotSettings): BotForm => ({
  memberRoleId: s.memberRoleId ?? '',
  builderRoleId: s.builderRoleId ?? '',
  mentorRoleId: s.mentorRoleId ?? '',
  officerRoleId: s.officerRoleId ?? '',
  officerChannelId: s.officerChannelId ?? '',
  officerChannelViewerIds: list(s.officerChannelViewerIds),
  mentionChannelIds: list(s.mentionChannelIds),
  practiceMode: s.practiceMode === undefined ? 'setup' : s.practiceMode ? 'on' : 'off',
});

/** A Discord ID: 17 to 20 digits, above 0, that fit in 64 bits. */
const isId = (v: string) => /^\d{17,20}$/.test(v) && BigInt(v) > 0n && BigInt.asUintN(64, BigInt(v)) === BigInt(v);
const NOT_AN_ID = 'A Discord ID is 17 to 20 digits.';

/** What the form would save, and what is wrong with it. */
export function readForm(form: BotForm): { settings: BotSettings; errors: BotErrors } {
  const settings: BotSettings = {};
  const errors: BotErrors = {};
  for (const field of ID_FIELDS) {
    const id = form[field].trim();
    if (!id) continue;
    settings[field] = id;
    if (!isId(id)) errors[field] = NOT_AN_ID;
    else if (ROLES.includes(field) && ROLES.some((other) => ROLES.indexOf(other) < ROLES.indexOf(field) && settings[other] === id)) errors[field] = 'Each role needs a different ID.';
  }
  for (const field of LIST_FIELDS) {
    const { choice, text } = form[field];
    if (choice === 'setup') continue;
    const ids = choice === 'none' ? [] : text.split(/[\s,]+/).filter(Boolean);
    settings[field] = ids;
    const wrong = ids.find((id) => !isId(id));
    const twice = ids.find((id, i) => ids.indexOf(id) < i);
    if (choice === 'list' && !ids.length) errors[field] = 'Add at least one ID, or choose None.';
    else if (wrong) errors[field] = `“${wrong.slice(0, 30)}” is not a Discord ID. ${NOT_AN_ID}`;
    else if (twice) errors[field] = `${twice} is in the list twice.`;
    else if (ids.length > BOT_SETTINGS_LIST_MAX) errors[field] = `At most ${BOT_SETTINGS_LIST_MAX} IDs.`;
  }
  if (form.practiceMode !== 'setup') settings.practiceMode = form.practiceMode === 'on';
  return { settings, errors };
}

const say = (v: string | string[] | boolean | undefined) =>
  v === undefined ? 'the value from setup' : typeof v === 'boolean' ? (v ? 'on' : 'off') : typeof v === 'string' ? v : v.join(', ') || 'none';

/** One line for each setting that a save changes, with its old and new value. */
export const changes = (before: BotSettings, after: BotSettings): string[] =>
  (Object.keys(LABELS) as Field[]).filter((k) => say(before[k]) !== say(after[k])).map((k) => `${LABELS[k]}: from ${say(before[k])} to ${say(after[k])}`);

/** What a change means for the server's members, said before it is saved. */
export function warnings(before: BotSettings, after: BotSettings): string[] {
  const out: string[] = [];
  if (after.practiceMode === false && before.practiceMode !== false) out.push('With practice mode off, the bot sends messages and changes roles in the Discord server.');
  if (after.practiceMode === undefined && before.practiceMode) out.push('Practice mode then follows the bot’s setup. If it is off there, the bot sends messages and changes roles in the Discord server.');
  for (const role of ['memberRoleId', 'builderRoleId', 'mentorRoleId'] as const) {
    if (after[role] && after[role] !== before[role]) out.push(`${LABELS[role]}: ${GIVEN_OUT[role]}`);
  }
  if (after.mentionChannelIds?.length && say(before.mentionChannelIds) !== say(after.mentionChannelIds)) out.push('The bot answers publicly in the @mention channels: everyone who can read them sees its answers.');
  return out;
}
