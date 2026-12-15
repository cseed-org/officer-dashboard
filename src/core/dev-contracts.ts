/** The developer sign-in (`-tags dev` builds only), apart from contracts.ts so that the web bundle never holds its paths. */
import { z } from 'zod';
import type { EndpointSpec } from './contracts';

/** GET /auth/dev/info (dev builds with DEV_AUTH=1 only; 404 everywhere else). */
export const DevInfoResponse = z.object({ enabled: z.literal(true), keyRequired: z.boolean(), authorized: z.boolean() });
export type DevInfoResponse = z.infer<typeof DevInfoResponse>;

export const ENDPOINTS = {
  /** Dev builds: GET shows a confirmation page; the form POSTs (as|user|discord, next, key) and redirects. */
  authDev: { method: 'POST', path: '/auth/dev', auth: 'public', response: 'redirect' },
  authDevInfo: { method: 'GET', path: '/auth/dev/info', auth: 'public', response: DevInfoResponse },
} as const satisfies Record<string, EndpointSpec>;
