import { expect, test } from '@playwright/test';
import type { AuditLogEntry } from '../src/lib/contracts';
import { auditSentence } from '../src/ui/views/auditSentence';
import { auditSummary } from '../src/ui/widgets/activity/audit';

/** What the Audit log says for each action (ui/views/auditSentence.ts). No browser. */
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
  // Nothing recorded to name it by.
  expect(says('event.deleted')).toBe('deleted an event');
});

test('an action without a sentence keeps Home’s wording', () => {
  for (const action of ['job.held_for_review', 'something.new', 'constructor']) {
    const e = entry(action, { entityType: 'fulfillment_job' });
    expect(auditSentence(e)).toEqual(auditSummary(e));
  }
});

test('who: an officer’s agent, a token, and the dashboard itself', () => {
  expect(auditSentence(entry('prefs.updated', { actorAgentName: 'Claude Code' }))).toMatchObject({ who: 'Priya Shah via Claude Code', actor: 'Priya Shah' });
  expect(auditSentence(entry('event.updated', { actor: null, actorTokenName: 'Luma reader' })).who).toBe('token “Luma reader”');
  expect(auditSentence(entry('access.added', { actor: null })).who).toBe('The dashboard');
});
