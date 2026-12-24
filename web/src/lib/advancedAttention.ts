import type { AccessSyncStatus, SetupStatus, SetupStep } from './contracts';
import { fmtDate, fmtDateTime } from './format';

/**
 * What in Settings needs attention, worked out once and shown three ways: the red dot on the
 * gear, the count beside each panel in the pop-up's list, and the "Needs attention" list at the
 * top of Connections.
 *
 * Red is for what is broken or about to break: a Discord, Google or Cloudflare connection in
 * error, backups overdue or failing, the sign-in sync paused, waiting for approval, failing or
 * changed by hand, and the sync token expiring within 30 days. Install steps still to do are counted apart,
 * as a quieter grey count, unless one of them is a red item already (backups, the sync).
 */
export type AttentionItem = { key: string; label: string; text: string; href: string };
export type Attention = { items: AttentionItem[]; quiet: number };

/** Where each integration is, when its address isn't its own key. */
const HREF: Record<string, string> = { 'discord-bot': '#connection-discord-bot', 'discord-webhook': '#connection-discord-webhook' };
/** Install steps that are red items of their own section, not grey install steps. */
const RED_STEPS = new Set(['backups', 'access-sync']);

/** Things that are both a row of Connections and an install step, whose own label the server words differently. */
export const STEP_NAMES = { owner: 'Bootstrap owner', backups: 'D1 backups', tokens: 'Cloudflare service tokens', 'access-sync': 'Access sign-in sync' };
export const stepName = (step: SetupStep) => (STEP_NAMES as Record<string, string>)[step.key] ?? step.label;

type SyncNeed = { key: 'paused' | 'waiting' | 'failing' | 'drift' | 'token'; word: string; why?: string };
/** What the sync needs someone for, most pressing first. */
function syncNeeds(s: AccessSyncStatus | null | undefined): SyncNeed[] {
  if (!s?.configured) return [];
  const needs: SyncNeed[] = [];
  if (s.paused) needs.push({ key: 'paused', word: 'Paused', why: 'paused' });
  // Not started with nothing held: the preview is still being prepared, so there is nothing to act on yet.
  if (s.held || !s.started) needs.push({ key: 'waiting', word: 'Waiting for approval', why: s.held ? (s.held.plan.preview ? 'ready to start, waiting for approval' : 'changes waiting for approval') : undefined });
  if (s.failing) needs.push({ key: 'failing', word: 'Failing', why: `failing since ${fmtDateTime(s.failingSince!)}` });
  if (s.drift && !s.held) needs.push({ key: 'drift', word: 'Changed by hand', why: 'its group was changed in Cloudflare by hand' });
  if (s.token?.expiringSoon) needs.push({ key: 'token', word: 'Token expiring', why: 'its token expires within 30 days' });
  return needs;
}

/**
 * The sync's state in one word and colour, the same in the panel's summary, the "Access sign-in
 * sync" row of Cloudflare connectors and the Access sync install step. Red for what the attention
 * rules count (paused, waiting for approval, failing, changed by hand, token expiring within 30 days); green when
 * it runs; grey "To do" when the sync is not configured.
 */
export type SyncState = { key: 'off' | SyncNeed['key'] | 'on'; word: string; badge: string; attention: boolean };
export function accessSyncState(s: AccessSyncStatus): SyncState {
  const need = syncNeeds(s)[0];
  if (need) return { key: need.key, word: need.word, badge: 'badge--negative', attention: true };
  return s.configured ? { key: 'on', word: 'On', badge: 'badge--positive', attention: false } : { key: 'off', word: 'To do', badge: 'badge--neutral', attention: false };
}

/** Why the sync needs someone, in a few words each: paused, changes held, failing, changed by hand, token expiring. Empty when it does not. */
export const accessSyncAttention = (s: AccessSyncStatus | null | undefined): string[] => syncNeeds(s).flatMap((n) => n.why ?? []);

export function advancedAttention(status: SetupStatus | null | undefined, sync: AccessSyncStatus | null | undefined = null): Attention {
  const items: AttentionItem[] = [];
  // Without the install status (Approve sign-in changes but not Manage connections) only the sync counts.
  for (const i of status?.integrations ?? []) {
    // The backups step below reports a failing D1 backup.
    if (i.state !== 'error' || i.key === 'd1-backups') continue;
    items.push({ key: i.key, label: i.label, text: i.detail, href: HREF[i.key] ?? `#${i.key}` });
  }
  for (const step of status?.steps ?? []) {
    if (step.state !== 'todo' || !RED_STEPS.has(step.key)) continue;
    if (step.key === 'backups') items.push({ key: 'backups', label: 'Backups', text: step.detail, href: '#backups' });
  }
  // The sync step is "to do" when the sync is paused, waiting, failing, changed by hand or its token
  // expires within 30 days (accesssync.Summarize). With the sync's own status (Approve sign-in changes) each
  // reason is its own item; without it, the step's note stands for whichever it is. Never both.
  const token = sync?.token;
  const tokenSoon = !!(token?.expiringSoon && token.expiresOn);
  const reason = syncNeeds(sync).find((n) => n.key !== 'token')?.word;
  const syncTodo = status?.steps.find((s) => s.key === 'access-sync' && s.state === 'todo');
  if (reason || (syncTodo && !tokenSoon)) {
    items.push({ key: 'access-sync', label: STEP_NAMES['access-sync'], text: reason ? `${reason}. ${syncTodo?.detail ?? ''}`.trim() : syncTodo!.detail, href: sync ? '#sign-in-list' : '#cloudflare-access-sync' });
  }
  if (tokenSoon) {
    items.push({ key: 'access-sync-token', label: 'Sign-in sync token', text: `Expires ${fmtDate(token!.expiresOn)}. Replace it on the server before then.`, href: sync ? '#sign-in-list' : '#cloudflare-access-sync' });
  }
  // Grey: every install step its row shows as "To do", including the sign-in sync while it isn't configured.
  const syncStep = status?.steps.find((s) => s.key === 'access-sync');
  const syncUnset = !!syncStep && (sync ? !sync.configured : syncStep.state === 'off');
  const quiet = (status?.steps ?? []).filter((s) => s.state === 'todo' && !RED_STEPS.has(s.key)).length + (syncUnset ? 1 : 0);
  return { items, quiet };
}

/** The open pop-up tells the gear its count as soon as it knows it, so the two never disagree for long. */
export const ATTENTION_EVENT = 'cseed:advanced-attention';
export const announceAttention = (count: number) => window.dispatchEvent(new CustomEvent(ATTENTION_EVENT, { detail: count }));

export const needWords = (n: number) => `${n} ${n === 1 ? 'needs' : 'need'} attention`;
export const stepsWords = (n: number) => `${n} install ${n === 1 ? 'step' : 'steps'} to do`;
