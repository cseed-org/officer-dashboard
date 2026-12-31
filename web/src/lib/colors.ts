/**
 * Meaningful colour. Hues come from the categorical palette in styles/tokens.css
 * (--c-<hue>); markup carries `data-hue="<hue>"` and CSS paints the mark. Text never
 * takes the hue: it stays in text tokens beside a coloured dot or bar.
 */
import { TAG_HUES } from '../core/constants';
import type { PurchaseStatus } from './domain';

export const HUES = ['blue', 'amber', 'teal', 'coral', 'violet', 'green'] as const;
export type Hue = (typeof HUES)[number];

/**
 * A budget category's colour follows the account, never its rank in a list: expense codes
 * are 5100, 5200, … so the hundreds digit picks the slot (5100 blue, 5200 amber, …), and
 * other codes fall back to a stable hash. The same account is the same colour everywhere.
 */
export function categoryHue(code: string): Hue {
  const m = /^\d(\d)\d\d$/.exec(code.trim());
  if (m) {
    const d = Number(m[1]);
    if (d >= 1 && d <= 6) return HUES[d - 1]!;
    if (d === 9) return 'green'; // x900 "other" takes the free sixth slot (no x600 account today)
  }
  let h = 0;
  for (const ch of code) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return HUES[h % HUES.length]!;
}

/** Status dots: pending amber, approved blue, buying violet, settled/closed green, denied coral. */
export const STATUS_HUE: Record<PurchaseStatus, Hue | null> = {
  draft: null,
  submitted: 'amber',
  approved: 'blue',
  fulfilling: 'violet',
  fulfilled: 'green',
  reimbursed: 'green',
  closed: 'green',
  denied: 'coral',
  cancelled: null,
};

/** Budget use: green under 80%, amber 80–100%, coral over budget. */
export function usageHue(rate: number | null): Hue {
  if (rate === null || rate < 0.8) return 'green';
  return rate <= 1 ? 'amber' : 'coral';
}

/** A person's avatar colour: stable for their id (or name), from the palette. */
export function personHue(key: string): Hue {
  let h = 0;
  for (const ch of key) h = (h * 33 + ch.charCodeAt(0)) >>> 0;
  return HUES[h % HUES.length]!;
}

/**
 * What officers color themselves, such as contact types: HUES and four more. They are not in HUES,
 * because personHue counts it: people's avatars would change color.
 */
export type TagHue = (typeof TAG_HUES)[number];
export const TAG_HUE_LABEL: Record<TagHue, string> = {
  blue: 'Blue', amber: 'Amber', teal: 'Teal', coral: 'Coral', violet: 'Violet',
  green: 'Green', pink: 'Pink', brown: 'Brown', olive: 'Olive', slate: 'Slate',
};
/** The first color that no tag has yet, else the first. */
export const freeTagHue = (tags: { hue: TagHue }[]): TagHue => TAG_HUES.find((hue) => !tags.some((t) => t.hue === hue)) ?? TAG_HUES[0];

/** Service-token scopes as small coloured dot-labels. */
export const SCOPE_HUE: Record<string, Hue> = { 'ingest:buildspace': 'blue', 'bot:launchpad-roles': 'coral', 'bot:settings': 'coral', 'ingest:luma': 'teal', 'agent:jobs': 'amber', 'calendar:read': 'violet', 'calendar:write': 'green', 'dobby:read': 'violet', 'dobby:write': 'green', 'dobby:requests': 'amber' };
