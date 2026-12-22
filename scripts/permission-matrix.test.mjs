import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { extractEndpoints } from '../web/integrations/endpoints.mjs';

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

test('every endpoint that needs a permission has a row in the Go permission matrix', () => {
  const contracts = read('src/core/contracts.ts');
  const endpoints = Object.entries(extractEndpoints(contracts));
  // An entry whose auth can't be read counts as gated.
  const gated = endpoints.filter(([name]) => {
    const auth = new RegExp(`^\\s*${name}:.*\\bauth:\\s*'([^']+)'`, 'm').exec(contracts)?.[1];
    return !/^(officer|public|portal(:\w+)?|token:.+)$/.test(auth);
  }).map(([, { method, path }]) => `${method} ${path}`);
  assert.ok(gated.length > 0, 'no gated endpoint found in contracts.ts');

  const rows = read('server/internal/api/permissions_matrix_test.go').match(/^(GET|POST|PUT|PATCH|DELETE) \/\S+$/gm) ?? [];
  // A row for a fixed path, such as /owners/transfer, is no row for /owners/:userId.
  const fixed = new Set(endpoints.map(([, { method, path }]) => `${method} ${path}`));
  const missing = gated.filter((route) => {
    const shape = new RegExp(`^${route.replace(/:\w+/g, '[^/]+')}$`);
    return !rows.some((row) => row === route || (shape.test(row) && !fixed.has(row)));
  });
  assert.deepEqual(missing, [], 'add a row to server/internal/api/permissions_matrix_test.go');
});
