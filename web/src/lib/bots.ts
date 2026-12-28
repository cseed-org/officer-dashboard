/** What Settings > Bots says about the club's two Discord bots and their keys (ui/settings/panels/BotsPanel.tsx). */
import type { BotKey, BotState, BotView } from './contracts';
import { fmtDate, type Tone } from './format';

type Bot = BotView['bot'];

export const BOTS: Record<Bot, { name: string; about: string; expects: readonly string[] }> = {
  dobby: { name: 'Dobby', about: 'The officers’ assistant. It answers questions about events, requests and meetings, and makes changes for the officer who asks.', expects: ['discord', 'database', 'feed', 'model'] },
  public: { name: 'Discord bot', about: 'The bot in the club’s Discord server. It checks who is a member and gives out roles.', expects: ['discord', 'database', 'feed', 'officer-channel', 'roles', 'website', 'email'] },
};

export const STATES: Record<BotState, { tone: Tone; label: string; says: string }> = {
  never: { tone: 'neutral', label: 'Never reported', says: 'It isn’t set up yet, or its version is too old to report here.' },
  waiting: { tone: 'neutral', label: 'Waiting', says: 'The dashboard has just started and is waiting for it to report. That takes up to five minutes.' },
  ok: { tone: 'positive', label: 'Running', says: 'It reports every minute.' },
  degraded: { tone: 'attention', label: 'Running, with a problem', says: 'It is on, but something it needs doesn’t work. See below.' },
  offline: { tone: 'negative', label: 'Offline', says: 'It hasn’t reported for five minutes or more. It may be off, have no connection, or its key may no longer work.' },
};

const CHECKS: Record<string, string> = {
  discord: 'Connection to Discord',
  database: 'Its own database',
  feed: 'Reading from the dashboard',
  model: 'Language model',
  speech: 'Speech to text',
  website: 'Member check on the website',
  email: 'Sending email',
  'officer-channel': 'Officer channel is private and usable',
  roles: 'Giving and taking roles',
};
export interface CheckLine { name: string; label: string; ok: boolean | null }

/** What the bot reports, then what it is expected to report and didn't: that isn't known yet (`ok: null`), never fine. */
export function checkLines({ bot, checks }: Pick<BotView, 'bot' | 'checks'>): CheckLine[] {
  const label = (name: string) => (Object.hasOwn(CHECKS, name) ? CHECKS[name]! : name);
  return [
    ...checks.map((c) => ({ ...c, label: label(c.name) })),
    ...BOTS[bot].expects.filter((name) => !checks.some((c) => c.name === name)).map((name) => ({ name, label: label(name), ok: null })),
  ];
}

/** For the question before someone's account is turned off; empty when no bot uses a key of theirs. */
export function stopsBotsText(bots: readonly Bot[] | undefined, name: string, canSeeBots: boolean): string {
  if (!canSeeBots) return 'Any bot that uses one of their service tokens stops working too.';
  if (!bots) return "Couldn't check whether a bot uses a key of theirs.";
  if (!bots.length) return '';
  const names = bots.map((b) => (b === 'public' ? `the ${BOTS[b].name}` : BOTS[b].name)).join(' and ');
  const [stop, use] = bots.length === 1 ? ['stops', 'uses'] : ['stop', 'use'];
  return `${names[0]!.toUpperCase()}${names.slice(1)} ${stop} working at once, because ${bots.length === 1 ? 'it' : 'they'} ${use} a key that ${name} made. First ask someone who is staying and has Audit log and tokens to replace the key in Settings › Bots › Replace a key.`;
}

const DAY = 86_400_000;
const at = (iso: string | null) => (iso ? new Date(iso).getTime() : 0);
export const keyEnded = (key: BotKey, now = Date.now()) => key.expiresAt !== null && at(key.expiresAt) <= now;

/** Why the dashboard refuses the key for good; nothing while it works. */
export function keyStopped(key: BotKey, now = Date.now()): string | null {
  if (!key.creatorActive) return `This key stopped because ${key.createdBy}, who made it, is no longer an active officer.`;
  if (key.revokedAt) return `This key stopped because it was revoked on ${fmtDate(key.revokedAt)}.`;
  if (keyEnded(key, now)) return `This key stopped because it ended on ${fmtDate(key.expiresAt)}.`;
  return null;
}

/** What someone should do about a key, the most urgent first; nothing when it is fine. */
export function keyHints({ keys, keyId, state }: Pick<BotView, 'keys' | 'keyId' | 'state'>, key: BotKey, now = Date.now()): string[] {
  // A newer key that can do all this one does, and that the bot has gone over to.
  const next = keys.find(
    (k) =>
      k.id !== key.id && k.creatorAllowed && !keyStopped(k, now) && at(k.createdAt) > at(key.createdAt) &&
      key.scopes.every((s) => k.scopes.includes(s)) && keyId !== key.id && (keyId === k.id || at(k.lastUsedAt) > at(key.lastUsedAt)),
  );
  if (next && !key.revokedAt && (state === 'ok' || state === 'degraded')) {
    return [`The bot uses the newer key “${next.name}” now. Revoke this one.`];
  }
  const why = keyStopped(key, now);
  if (why) return [`${why} Make a new one: see “Replace a key” below.`];
  const out: string[] = [];
  if (!key.creatorAllowed) out.push(`${key.createdBy}, who made this key, no longer has the permissions it needs, so the dashboard refuses some or all of what the bot asks. Replace it.`);
  if (key.expiresAt && at(key.expiresAt) - now <= 30 * DAY) out.push(`This key ends on ${fmtDate(key.expiresAt)}. Replace it before then, or the bot stops working with the dashboard.`);
  if (now - at(key.createdAt) > 365 * DAY) out.push('This key is over a year old. Replace it at the next change of officers.');
  return out;
}
