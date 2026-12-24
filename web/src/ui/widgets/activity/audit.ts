import type { AuditLogEntry } from '../../../lib/contracts';
import { href } from '../../../lib/routes';

export function auditHref(e: Pick<AuditLogEntry, 'entityType' | 'entityId'>): string | null {
  if (!e.entityId) return null;
  if (e.entityType === 'purchase_request') return href.request(e.entityId);
  if (e.entityType === 'design_request') return href.designRequest(e.entityId);
  if (/event/.test(e.entityType)) return href.event(e.entityId);
  if (/user/.test(e.entityType)) return href.admin('users');
  if (/token/.test(e.entityType)) return href.admin('tokens');
  return null;
}
/** Who did it. `actor` is the person (or token) alone: filters group an officer with their agents. */
export function auditActor(e: Pick<AuditLogEntry, 'actor' | 'actorTokenName' | 'actorAgentName'>) {
  const base = e.actor?.name ?? (e.actorTokenName ? `token “${e.actorTokenName}”` : 'system');
  // An officer's MCP agent acts as them; say which agent did it.
  return { who: e.actorAgentName ? `${base} via ${e.actorAgentName}` : base, actor: base };
}
