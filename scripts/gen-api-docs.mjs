#!/usr/bin/env node
/**
 * Writes the endpoint table between the markers in docs/api.md.
 *
 * Every row is one ENDPOINTS entry in src/core/contracts.ts: its method, path, who may call it
 * and the names of its schemas. NOTES holds only what the contract can't say.
 *
 *   node scripts/gen-api-docs.mjs                  # write the table
 *   node scripts/gen-api-docs.mjs --check [file]   # fail if the table is out of date (CI)
 *
 * Needs `npm ci` (zod, esbuild).
 */
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { build } from 'esbuild';
import { CONTRACTS, extractEndpoints } from '../web/integrations/endpoints.mjs';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(root, 'docs/api.md');
const START = '<!-- endpoints:start (scripts/gen-api-docs.mjs writes this table; do not edit) -->';
const END = '<!-- endpoints:end -->';
const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];

/** Key = ENDPOINTS name. An unknown key fails, so a note can't outlive its endpoint. */
export const NOTES = {
  adminUserUpdate: '`active` needs `deactivate_accounts`, any other field `edit_officers`, a body with both needs both; an owner target needs an owner',
  accessSyncRestore: "an owner's email needs an owner",
  accessSyncTakeOver: 'browser only',
  accessSyncTakeOverPreview: 'browser only',
  accessSyncRelease: 'browser only',
  attachmentDownload: 'requester, uploader or `approve_purchases`',
  contactDelete: 'for a contact with a portal account, also `manage_launchpad`',
  designRequestApprove: 'requester only',
  designRequestAssign: '`handles_design` or an owner',
  designRequestDelete: 'requester while New, or an owner',
  designRequestMove: '`handles_design` or an owner; the requester for some moves',
  designRequestUpdate: 'requester or an owner',
  duplicateDismiss: 'browser only; owner for an owner\'s account',
  duplicateDismissUndo: 'browser only; owner for an owner\'s account',
  duplicatesList: 'browser only',
  officerLink: 'browser only; owner for an owner\'s account',
  officerLinksList: 'browser only',
  officerLinkCurrent: 'browser only; owner for an owner\'s account',
  officerLinkPreview: 'browser only; owner for an owner\'s account',
  officerUnlink: 'browser only; owner for an owner\'s account',
  eventDesignNeed: "`not_needed` needs `handles_design` or to be the event's host",
  financeReport: 'most reports need `approve_purchases`; `format=csv` answers CSV',
  inviteUpdate: 'for an accepted invite, also `edit_officers`',
  matchReviewDecide: '`confirm` needs `edit_officers`',
  memberDelete: 'for a member with an officer account, also `deactivate_accounts`',
  memberDeletePreview: 'agents refused',
  memberFormerClear: 'browser only',
  memberFormerMark: 'browser only',
  memberMerge: 'for a member with an officer account, also `deactivate_accounts`',
  memberMergeFound: 'browser only; also `edit_officers`',
  memberMergeLookAgain: 'browser only; also `edit_officers`, and `deactivate_accounts` for a member with an officer account',
  memberMergePreview: 'browser only',
  dobbySignIn: 'browser only; without a session it redirects with an error; 404 without `DOBBY_URL`',
  dobbySignInKey: '404 without `DOBBY_URL`',
  dobbyEventUpdate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyProjectUpdate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingCreate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingUpdate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingDelete: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingNote: 'for the officer in `X-Dobby-Officer`, whose notes they must be',
  dobbyMeetingNoteCreate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingNoteState: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyMeetingNoteResult: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyOfficersCheck: 'for the officer in `X-Dobby-Officer`',
  dobbyCalendarEmailGet: 'the officer in `X-Dobby-Officer`',
  dobbyCalendarEmailPut: 'the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyRequestOptions: 'for the officer in `X-Dobby-Officer`',
  dobbyPurchases: 'for the officer in `X-Dobby-Officer`',
  dobbyPurchase: 'for the officer in `X-Dobby-Officer`',
  dobbyPurchaseCreate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyPurchaseSubmit: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyPurchaseAttach: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  dobbyDesignRequests: 'for the officer in `X-Dobby-Officer`',
  dobbyDesignRequest: 'for the officer in `X-Dobby-Officer`',
  dobbyDesignRequestCreate: 'for the officer in `X-Dobby-Officer`; `Idempotency-Key` required',
  memberMergeUndo: 'for a member with an officer account, also `deactivate_accounts`',
  memberMergeUndoPreview: 'browser only',
  memberRemove: 'for a member with an officer account, also `deactivate_accounts`',
  memberRestore: 'for a member with an officer account, also `deactivate_accounts`',
  mergeUndo: 'agents refused',
  officerMakeAgain: 'also `deactivate_accounts`; browser only',
  officerMakeFormer: 'also `deactivate_accounts`; an owner target needs an owner; browser only',
  officerUpdate: 'an owner target needs an owner',
  orgCalendars: 'a `calendar:read` or `calendar:write` token also works',
  orgEventCreate: 'a `calendar:write` token also works',
  orgEventDelete: 'a `calendar:write` token also works',
  orgEventUpdate: 'a `calendar:write` token also works',
  orgEvents: 'a `calendar:read` or `calendar:write` token also works',
  orgRSVP: 'invited officers, browser only',
  orgSetupProgressPut: '`done` needs an owner',
  personProfile: 'a removed member needs `edit_officers` or `admin`, and refuses agents',
  requestAttach: 'requester or `approve_purchases`',
  requestDelete: 'requester, while a draft',
  requestSubmit: 'requester only',
  requestUpdate: 'requester, while a draft',
  subteamCreate: 'answers 201',
  subteamDelete: 'answers 204, no body',
  teamPermissionGrant: 'also needs the permission itself',
  teamPermissionRevoke: 'also needs the permission itself; answers 204, no body',
};

/** Who may call, where the one `auth` value of the contract can't say it. Same keys as NOTES. */
export const WHO = {
  adminUsers: '`edit_officers` or `deactivate_accounts`',
  adminUserUpdate: '`edit_officers` or `deactivate_accounts`',
  authLogout: 'public; ends the session if there is one',
};

/** The table for a contracts.ts source and its loaded module. */
export function endpointTable(source, contracts, notes = NOTES, who = WHO) {
  const endpoints = extractEndpoints(source);
  for (const key of Object.keys(notes)) if (!endpoints[key]) throw new Error(`NOTES.${key}: no such endpoint in ENDPOINTS`);
  for (const key of Object.keys(who)) if (!endpoints[key]) throw new Error(`WHO.${key}: no such endpoint in ENDPOINTS`);
  const names = new Map(Object.entries(contracts).map(([name, value]) => [value, name]));
  const type = (schema) => {
    if (!schema) return '';
    if (typeof schema === 'string') return schema;
    if (names.has(schema)) return `\`${names.get(schema)}\``;
    return schema.shape ? `\`{ ${Object.keys(schema.shape).join(', ')} }\`` : 'inline';
  };
  const rows = Object.entries(endpoints)
    .sort(([, a], [, b]) => (a.path < b.path ? -1 : a.path > b.path ? 1 : METHODS.indexOf(a.method) - METHODS.indexOf(b.method)))
    .map(([key, { method, path }]) => {
      const { auth, query, body, response } = contracts.ENDPOINTS[key];
      const request = [query && `query ${type(query)}`, type(body)].filter(Boolean).join(', ');
      return `| ${method} | \`${path}\` | ${who[key] ?? (/^[a-z]+_[a-z_]+$|^admin$/.test(auth) ? `\`${auth}\`` : auth)} | ${request} | ${type(response)} | ${notes[key] ?? ''} |`;
    });
  return ['| Method | Path | Who | Request | Response | Notes |', '| --- | --- | --- | --- | --- | --- |', ...rows].join('\n');
}

/** The guide with the table between its markers replaced. Expects and returns LF line endings. */
export function withTable(guide, table) {
  const start = guide.indexOf(START);
  const end = guide.indexOf(END);
  if (start < 0 || end < start) throw new Error('docs/api.md: endpoint table markers not found');
  return `${guide.slice(0, start)}${START}\n\n${table}\n\n${guide.slice(end)}`;
}

export async function loadContracts() {
  const work = mkdtempSync(join(tmpdir(), 'api-docs-'));
  try {
    const bundle = join(work, 'contracts.mjs');
    await build({ entryPoints: [CONTRACTS], bundle: true, format: 'esm', platform: 'node', outfile: bundle, logLevel: 'error' });
    return await import(pathToFileURL(bundle).href);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

async function main() {
  const check = process.argv.indexOf('--check');
  const file = (check > 0 && process.argv[check + 1]) || out;
  const current = readFileSync(file, 'utf8');
  const guide = current.replace(/\r\n/g, '\n');
  const next = withTable(guide, endpointTable(readFileSync(CONTRACTS, 'utf8'), await loadContracts()));
  if (check > 0) {
    if (guide !== next) {
      console.error('docs/api.md is out of date: run `npm run api-docs`');
      process.exitCode = 1;
      return;
    }
    console.log('the endpoint table in docs/api.md is up to date');
  } else {
    writeFileSync(file, current.includes('\r\n') ? next.replace(/\n/g, '\r\n') : next);
    console.log(`wrote ${file}`);
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) await main();
