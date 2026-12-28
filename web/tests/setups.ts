/**
 * The spec files that the nightly run (.github/workflows/e2e-nightly.yml) gives a server of their own,
 * because they skip or fail on the usual one. Every other file runs in `app`: the built site from the
 * Go server, dev sign-in without a key, personal calendars on.
 */
export const SETUPS: Record<string, string[]> = {
  /** The Astro dev server: these import modules from /src or /tests in the page. */
  astro: ['ask.spec.ts', 'cloudflare.spec.ts', 'drawer-forms.spec.ts', 'events-list.spec.ts', 'events-luma.spec.ts', 'home-grid.spec.ts', 'page-parts.spec.ts', 'parts.spec.ts', 'timezone.spec.ts', 'web-bugs.spec.ts'],
  /** Dev sign-in with a key. */
  keyed: ['devmode.spec.ts'],
  /** A stand-in for Dobby. */
  dobby: ['dobby.spec.ts'],
  /** A stand-in for Cloudflare D1. */
  d1: ['member-delete-d1.spec.ts', 'member-duplicates-d1.spec.ts', 'member-profile-d1.spec.ts', 'member-former-d1.spec.ts', 'officer-link-d1.spec.ts', 'member-merge-d1.spec.ts'],
};

/** These take pictures and run only when SHOTS is set, so the nightly run skips every test in them. */
export const ON_REQUEST = ['looks.spec.ts', 'shots.spec.ts'];
