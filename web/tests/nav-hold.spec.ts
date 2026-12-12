import { expect, test } from '@playwright/test';

/** One unsaved form over another (lib/nav.ts holdHistory): neither loses its hold. No browser. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

test('two unsaved forms are asked from the top down, and each gives its hold back', async () => {
  const g = globalThis as unknown as Record<string, unknown>;
  const before = { window: g.window, location: g.location, history: g.history, dispatchEvent: g.dispatchEvent };
  let popstate = () => {};
  const went: string[] = [];
  let moved = 0;
  g.window = { addEventListener: (_: string, f: () => void) => { popstate = f; } };
  g.location = new URL('http://localhost/events?new=1');
  g.history = { pushState: (_: unknown, __: string, url: string) => went.push(url) };
  g.dispatchEvent = (e: Event) => { if (e.type === 'cseed:historymoved') moved++; };
  try {
    const { holdHistory, navigate } = (await import('../src/lib/nav')) as typeof import('../src/lib/nav');
    const asked: string[] = [];
    let leave = () => {};
    const form = (name: string) =>
      holdHistory(() => (asked.push(name), true), (_, go) => { asked.push(name); leave = go; return true; });
    const closeUnder = form('under');
    const closeOver = form('over');

    popstate();
    expect(asked.splice(0)).toEqual(['over']);
    navigate('/events?id=e1');
    expect(asked.splice(0)).toEqual(['over']);
    // Discard on top: the form under it is asked before anything moves.
    closeOver();
    leave();
    expect(asked.splice(0)).toEqual(['under']);
    expect(went).toEqual([]);

    popstate();
    expect(asked.splice(0)).toEqual(['under']);
    expect(moved).toBe(0);
    closeUnder();
    leave();
    expect(went).toEqual(['/events?id=e1']);
    popstate();
    expect(moved).toBe(1);
  } finally {
    Object.assign(g, before);
  }
});
