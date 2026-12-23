import type { Permission } from './contracts';
import { can, type CurrentUser } from './session';

export const TEAM_PERMISSIONS = {
  invite_officers: ['Invite and add officers', 'Invite people and add officer accounts.'],
  edit_officers: ['Edit officers', 'Change teams, titles, start terms, emails and sign-in choices.'],
  deactivate_accounts: ['Deactivate accounts', 'Deactivate and reactivate officer accounts.'],
  manage_teams: ['Manage teams', 'Create, rename and remove teams.'],
  organization_settings: ['Organization settings', 'Change the organization name, location, time zone, program tracks and schedule.'],
  approve_purchases: ['Approve purchases', 'Approve and settle purchases and manage budgets, periods and finance reports.'],
  manage_launchpad: ['Manage Launchpad', 'Manage cohorts, mentors and accounts, and delete eligible records.'],
  audit_log_and_tokens: ['Audit log and tokens', 'Read audit history and manage service tokens.'],
  manage_connections: ['Manage connections', 'Manage Discord messages, Luma, backups, officer calendars, the Drive and organization Google accounts and officers’ connected agents, and open the install checks in Settings.'],
  approve_sign_in_changes: ['Approve sign-in changes', 'Start, pause and approve sign-in sync and restore sign-in access.'],
  admin: ['Admin', 'Grant and revoke permissions on teams.'],
  handles_design: ['Handles design requests', 'Take and move design requests.'],
} satisfies Record<Permission, readonly [string, string]>;

export const TEAM_PERMISSION_KEYS = Object.keys(TEAM_PERMISSIONS) as Permission[];

export function teamAssignmentReason(me: CurrentUser | null, team: { permissions: readonly Permission[] }): string | undefined {
  const missing = team.permissions.filter((permission) => !can(me, permission));
  if (missing.length) return `Requires permissions you do not hold (${missing.map((permission) => TEAM_PERMISSIONS[permission][0]).join(', ')}).`;
}
