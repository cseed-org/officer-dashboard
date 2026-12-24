import { ApiCallError } from '../../../lib/api/client';
import { focusTeamPicker } from '../../components/TeamPicker';

export const errText = (e: unknown, fallback: string) => (e instanceof ApiCallError || e instanceof Error ? e.message : fallback);

/**
 * Moves to the first field the server refused, so a failed save is never out of view. Returns
 * what to say in the footer when the form has no field for it.
 */
export function showRefused(errs: Record<string, string>, fields: Record<string, string>, teamPicker: string): string | null {
  const first = Object.keys(fields).find((key) => errs[key]);
  // After the form takes input again: while it saves, nothing in it can have the focus.
  if (first) requestAnimationFrame(() => document.getElementById(fields[first]!)?.focus());
  else if (errs.subteamIds) requestAnimationFrame(() => focusTeamPicker(teamPicker));
  else return Object.values(errs).join(' ');
  return null;
}
