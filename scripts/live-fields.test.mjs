import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import test from 'node:test';

// The server takes live drafts only for the fields it lists (liveFields in
// server/internal/api/live.go), so a page's usePresence field missing there would go quiet.
// The server may list more: a field a page stopped using still comes from older open tabs.
test('every usePresence field in the web app is one the server accepts', () => {
  const go = readFileSync(new URL('../server/internal/api/live.go', import.meta.url), 'utf8');
  const map = go.match(/var liveFields = map\[string\]\[\]string\{([^]*?)\n\}/)?.[1] ?? '';
  const accepted = new Map([...map.matchAll(/"(\w+)":\s*\{([^}]*)\}/g)].map(([, kind, list]) => [kind, [...list.matchAll(/"(\w+)"/g)].map((m) => m[1])]));

  const src = new URL('../web/src/', import.meta.url);
  let calls = 0;
  for (const name of readdirSync(src, { recursive: true })) {
    const file = String(name).replaceAll('\\', '/');
    if (!/\.tsx?$/.test(file) || file === 'lib/live.ts') continue;
    const text = readFileSync(new URL(file, src), 'utf8');
    for (const [call] of text.matchAll(/\busePresence\([^;]*;/g)) {
      calls++;
      const [, kind, field] = call.match(/`(\w+):\$\{[^`]*`[^,]*,\s*['"](\w+)['"]/) ?? [];
      assert.ok(kind, `${file}: cannot read the record and field of ${call}`);
      assert.ok(accepted.get(kind)?.includes(field), `${file}: the server refuses ${kind} "${field}"`);
    }
  }
  assert.ok(calls > 0, 'no usePresence calls found');
});
