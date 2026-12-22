import type { AccessSyncStatus, SetupStatus } from './contracts';
import { fmtDate } from './format';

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

const syncWord = (sync: AccessSyncStatus | null) =>
  !sync?.configured ? null : sync.paused ? 'Paused' : sync.held ? 'Waiting for approval' : sync.configured && !sync.started ? 'Waiting for approval' : sync.failing ? 'Failing' : sync.drift ? 'Changed by hand' : null;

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
  const reason = syncWord(sync ?? null);
  const syncTodo = status?.steps.find((s) => s.key === 'access-sync' && s.state === 'todo');
  if (reason || (syncTodo && !tokenSoon)) {
    items.push({ key: 'access-sync', label: 'Access sign-in sync', text: reason ? `${reason}. ${syncTodo?.detail ?? ''}`.trim() : syncTodo!.detail, href: sync ? '#sign-in-list' : '#cloudflare-access-sync' });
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
