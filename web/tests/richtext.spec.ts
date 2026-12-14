import { expect, test } from '@playwright/test';
import type { VNode } from 'preact';
import { EditorState, TextSelection } from 'prosemirror-state';
import { __test } from '../src/lib/live';
import { lengthCap } from '../src/ui/richtext/editor';
import { deleteLine, duplicateLine, lineCount, moveLine, stepLine, turnLine } from '../src/ui/richtext/lines';
import { parseMarkdown, safeHref, schema, toMarkdown } from '../src/ui/richtext/markdown';
import { renderMarkdown } from '../src/ui/richtext/render';
import { typeInto } from '../src/ui/richtext/shortcuts';
import { filterSlash, runSlash, SLASH_ITEMS, slashKey, slashPlugin } from '../src/ui/richtext/slash';

/** Rich text editor and live client logic (no browser); run once, in the desktop project. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

const fresh = (md = '') => {
  const state = EditorState.create({ doc: parseMarkdown(md), plugins: [slashPlugin()] });
  return state.apply(state.tr.setSelection(TextSelection.atEnd(state.doc)));
};

test.describe('Markdown storage', () => {
  test('every essential block and mark round-trips without loss', () => {
    const md = [
      '# Title',
      '## Section',
      '### Detail',
      'A paragraph with **bold**, *italic*, `code` and a [link](https://cseed.org/events "Events").',
      '- one\n- two\n  - nested',
      '1. first\n2. second',
      'Then:',
      '3. starts at three\n4. four',
      '- [ ] to do\n- [x] done',
      '> a quote\n> on two lines',
      '---',
      '```js\nconst a = 1;\n```',
    ].join('\n\n');
    expect(toMarkdown(parseMarkdown(md))).toBe(md);
  });

  test('a link title with quotes or a trailing backslash survives a round-trip', () => {
    const link = schema.marks.link!.create({ href: 'https://cseed.org/a(b)', title: 'say "hi" \\' });
    const doc = schema.nodes.doc!.create(null, schema.nodes.paragraph!.create(null, schema.text('site', [link])));
    const back = parseMarkdown(toMarkdown(doc));
    const mark = back.firstChild!.firstChild!.marks[0]!;
    expect(mark.attrs).toEqual({ href: 'https://cseed.org/a(b)', title: 'say "hi" \\' });
    expect(back.firstChild!.textContent).toBe('site');
  });

  test('a list right after another of its kind stays a separate list', () => {
    const { nodes } = schema;
    const item = (text: string, checked: boolean | null = null) => nodes.list_item!.create({ checked }, nodes.paragraph!.create(null, schema.text(text)));
    const doc = nodes.doc!.create(null, [
      nodes.bullet_list!.create({ tight: true }, [item('AI tools'), item('Hiring')]),
      nodes.bullet_list!.create({ tight: true }, [item('Send the date', false)]),
      nodes.bullet_list!.create({ tight: true }, [item('Third')]),
      nodes.ordered_list!.create({ tight: true }, [item('one')]),
      nodes.ordered_list!.create({ tight: true, order: 2 }, [item('two')]),
    ]);
    const md = toMarkdown(doc);
    expect(md).toBe(['- AI tools\n- Hiring', '* [ ] Send the date', '- Third', '1. one', '2) two'].join('\n\n'));
    const back = parseMarkdown(md);
    expect(back.childCount).toBe(5);
    expect(toMarkdown(back)).toBe(md);
  });

  test('real old plain-text values stay as they were: line breaks, bare URLs and emails', () => {
    const old = [
      'Pizza for 40 people.\nOrder from Pagliacci on the Ave.\n\nMenu: https://pagliacci.com/menu?size=large_pie\nQuestions: priya@example.org',
      'Room booked through www.washington.edu/ems and cseed.org/events.\nBring the banner.',
      'Snacks and drinks for 40 people at Hack Night',
      'Lead with Nov 13, 6 PM, Engineering Atrium, and include the RSVP QR code.\n\n\nThanks!',
    ];
    for (const text of old) {
      const doc = parseMarkdown(text);
      expect(toMarkdown(doc), text).toBe(text.replace(/\n{3,}/g, '\n\n'));
    }
    // A single newline is a line break (not a space), and the URL is a link to itself.
    const first = parseMarkdown(old[0]!).firstChild!;
    expect(first.child(1).type.name).toBe('hard_break');
    const links: string[] = [];
    parseMarkdown(old[0]!).descendants((n) => {
      const l = n.marks.find((m) => m.type.name === 'link');
      if (l) links.push(l.attrs.href);
    });
    expect(links).toEqual(['https://pagliacci.com/menu?size=large_pie', 'mailto:priya@example.org']);
  });

  test('text that looks like Markdown after a line break is escaped, not turned into a list', () => {
    const p = schema.nodes.paragraph!.create(null, [schema.text('Notes'), schema.nodes.hard_break!.create(), schema.text('- not a list * 2 [x]')]);
    const md = toMarkdown(schema.nodes.doc!.create(null, [p]));
    expect(md).toBe('Notes\n\\- not a list \\* 2 \\[x\\]');
    expect(parseMarkdown(md).toJSON()).toEqual(schema.nodes.doc!.create(null, [p]).toJSON());
  });

  test('an empty document is an empty string', () => {
    expect(toMarkdown(parseMarkdown(''))).toBe('');
    expect(toMarkdown(parseMarkdown('   \n\n'))).toBe('');
  });
});

test.describe('Markdown shortcuts as you type', () => {
  const block = (typed: string) => {
    const s = typeInto(fresh(), typed);
    return { s, first: s.doc.firstChild!, md: toMarkdown(s.doc) };
  };

  test('headings, lists, checklists, quotes, dividers and code blocks', () => {
    expect(block('# Big').md).toBe('# Big');
    expect(block('## Mid').md).toBe('## Mid');
    expect(block('### Small').md).toBe('### Small');
    expect(block('- item').md).toBe('- item');
    expect(block('* item').md).toBe('- item');
    expect(block('1. first').md).toBe('1. first');
    expect(block('4. fourth').md).toBe('4. fourth');
    expect(block('[] task').md).toBe('- [ ] task');
    expect(block('[x] done').md).toBe('- [x] done');
    expect(block('> said').md).toBe('> said');
    const hr = block('---');
    expect(hr.first.type.name).toBe('horizontal_rule');
    expect(hr.s.selection.$from.parent.type.name).toBe('paragraph');
    const code = block('```');
    expect(code.first.type.name).toBe('code_block');
    // Inside a code block nothing converts.
    expect(toMarkdown(typeInto(code.s, '# not a heading **x**').doc)).toBe('```\n# not a heading **x**\n```');
  });

  test('a checklist starts from a bullet item too', () => {
    expect(block('- [] task').md).toBe('- [ ] task');
  });

  test('inline bold, italic, code and bare links', () => {
    expect(block('a **bold** b').md).toBe('a **bold** b');
    expect(block('an *italic* word').md).toBe('an *italic* word');
    expect(block('an _italic_ word').md).toBe('an *italic* word');
    expect(block('run `npm ci` now').md).toBe('run `npm ci` now');
    const link = block('see https://cseed.org/a_b now');
    expect(link.md).toBe('see https://cseed.org/a_b now');
    expect(link.first.child(1).marks[0]?.attrs.href).toBe('https://cseed.org/a_b');
    // Not a shortcut mid-line, or without the space.
    expect(block('a # b').md).toBe('a # b');
    expect(block('5 * 3 = 15').md).toBe('5 \\* 3 = 15');
  });
});

test.describe('Slash menu', () => {
  test('filters by what is typed after the slash', () => {
    expect(filterSlash('').length).toBe(SLASH_ITEMS.length);
    expect(filterSlash('head').map((i) => i.id)).toEqual(['h1', 'h2', 'h3']);
    expect(filterSlash('h2')[0]?.id).toBe('h2');
    expect(filterSlash('todo')[0]?.id).toBe('todo');
    expect(filterSlash('list').map((i) => i.id)).toEqual(['bullet', 'numbered', 'todo']);
    expect(filterSlash('quo')[0]?.id).toBe('quote');
    expect(filterSlash('zzz')).toEqual([]);
  });

  test('opens on a typed slash, moves with the arrows, and runs the pick as one change', () => {
    let s = typeInto(fresh(), 'Agenda ');
    expect(slashKey.getState(s)?.active).toBe(false);
    s = typeInto(s, '/');
    expect(slashKey.getState(s)).toMatchObject({ active: true, query: '', index: 0 });
    s = typeInto(s, 'hea');
    expect(slashKey.getState(s)?.items.map((i) => i.id)).toEqual(['h1', 'h2', 'h3']);
    s = s.apply(s.tr.setMeta(slashKey, { move: 1 }));
    s = s.apply(s.tr.setMeta(slashKey, { move: 1 }));
    s = s.apply(s.tr.setMeta(slashKey, { move: 1 }));
    expect(slashKey.getState(s)?.index).toBe(0); // wraps
    s = s.apply(s.tr.setMeta(slashKey, { move: -1 }));
    const st = slashKey.getState(s)!;
    expect(st.items[st.index]?.id).toBe('h3');
    let out = s;
    runSlash(s, (tr) => (out = s.apply(tr)), st.items[st.index]!);
    expect(toMarkdown(out.doc)).toBe('### Agenda');
    expect(slashKey.getState(out)?.active).toBe(false);
  });

  test('every item turns a line into its block', () => {
    const want: Record<string, string> = { text: 'x', h1: '# x', h2: '## x', h3: '### x', bullet: '- x', numbered: '1. x', todo: '- [ ] x', quote: '> x', code: '```\nx\n```' };
    for (const item of SLASH_ITEMS) {
      let s = typeInto(fresh(), 'x /');
      let out = s;
      runSlash(s, (tr) => (out = s.apply(tr)), item);
      if (item.id === 'divider') expect(toMarkdown(out.doc)).toBe('x\n\n---');
      else expect(toMarkdown(out.doc), item.id).toBe(want[item.id]);
      s = out;
    }
  });

  test('stays shut inside words, in code, after Escape, and for an old slash', () => {
    expect(slashKey.getState(typeInto(fresh(), 'and/or'))?.active).toBe(false);
    expect(slashKey.getState(typeInto(fresh(), '```/'))?.active).toBe(false);
    let s = typeInto(fresh(), '/');
    s = s.apply(s.tr.setMeta(slashKey, { close: true }));
    expect(slashKey.getState(s)?.active).toBe(false);
    s = typeInto(s, 'h');
    expect(slashKey.getState(s)?.active).toBe(false);
    // Clicking next to a slash written earlier does not open the menu.
    const old = fresh('see /usr/bin');
    expect(slashKey.getState(old)?.active).toBe(false);
    // Two words with no match: it was prose, not a command.
    expect(slashKey.getState(typeInto(fresh(), '/no such'))?.active).toBe(false);
  });
});

test.describe('Length limit', () => {
  test('input past maxLength is refused, as in a textarea; shortening and loading are not', () => {
    const start = (md: string) => {
      const s = EditorState.create({ doc: parseMarkdown(md), plugins: [lengthCap(12)] });
      return s.apply(s.tr.setSelection(TextSelection.atEnd(s.doc)));
    };
    const type = (s: EditorState, text: string) => s.applyTransaction(s.tr.insertText(text)).state;
    let s = type(start('Hello'), ' world');
    expect(toMarkdown(s.doc)).toBe('Hello world');
    s = type(s, '!!');
    expect(toMarkdown(s.doc)).toBe('Hello world');
    s = type(s, '!');
    expect(toMarkdown(s.doc)).toBe('Hello world!');
    // Formatting that would add Markdown past the limit is refused too.
    const bold = s.applyTransaction(s.tr.addMark(1, 6, schema.marks.strong!.create())).state;
    expect(toMarkdown(bold.doc)).toBe('Hello world!');
    // A value already over the limit (saved before it, or by someone else) loads and can be cut.
    const over = start('This is far too long');
    expect(toMarkdown(over.doc)).toBe('This is far too long');
    const cut = over.applyTransaction(over.tr.delete(over.doc.content.size - 6, over.doc.content.size - 1)).state;
    expect(toMarkdown(cut.doc)).toBe('This is far too');
  });
});

test.describe('Sanitizing', () => {
  test('only http, https and mailto links survive', () => {
    for (const ok of ['https://cseed.org', 'http://a.b/c?d=e', 'mailto:ada@uw.edu']) expect(safeHref(ok), ok).toBe(ok);
    for (const bad of ['javascript:alert(1)', ' JAVASCRIPT:alert(1)', 'data:text/html,x', 'vbscript:x', 'file:///etc/passwd', '/relative', '//evil.example', 'https://a.b/\\x', 'java\nscript:alert(1)', '']) {
      expect(safeHref(bad), bad).toBeNull();
    }
    const doc = parseMarkdown('[x](javascript:alert(1)) [y](data:text/html,hi) <a href="javascript:1">z</a> <script>alert(1)</script> ![i](https://a.b/i.png)');
    const hrefs: string[] = [];
    doc.descendants((n) => {
      for (const m of n.marks) if (m.type.name === 'link') hrefs.push(m.attrs.href);
    });
    expect(hrefs).toEqual(['https://a.b/i.png']);
    // Raw HTML is text, never markup.
    expect(doc.textContent).toContain('<script>alert(1)</script>');
  });

  test('the read-only renderer builds elements, never HTML, and links open safely', () => {
    const tree = renderMarkdown('# Hi <b>there</b>\n\n[site](https://cseed.org) and [bad](javascript:alert(1)) and https://x.org\n\n- [x] done') as VNode[];
    const found: VNode[] = [];
    const walk = (v: unknown) => {
      if (Array.isArray(v)) return v.forEach(walk);
      if (!v || typeof v !== 'object') return;
      const node = v as VNode<Record<string, unknown>>;
      expect(node.props.dangerouslySetInnerHTML).toBeUndefined();
      found.push(node);
      walk(node.props.children);
    };
    walk(tree);
    const tags = found.map((n) => n.type);
    expect(tags).not.toContain('b');
    expect(tags).not.toContain('script');
    const anchors = found.filter((n) => n.type === 'a').map((n) => n.props as Record<string, unknown>);
    expect(anchors.map((a) => a.href)).toEqual(['https://cseed.org', 'https://x.org']);
    for (const a of anchors) expect(a).toMatchObject({ rel: 'noopener noreferrer', target: '_blank' });
    const box = found.find((n) => n.type === 'input')!.props as Record<string, unknown>;
    expect(box).toMatchObject({ type: 'checkbox', checked: true, disabled: true });
  });
});

test.describe('Live client', () => {
  test('reconnects after the stream drops, rejoins, and resends its open draft', async () => {
    const posts: Record<string, unknown>[] = [];
    let streams = 0;
    const enc = new TextEncoder();
    const ends: (() => void)[] = [];
    const realFetch = globalThis.fetch;
    globalThis.fetch = (async (_url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        const op = JSON.parse(String(init.body));
        posts.push(op);
        if (op.conn === 'c2' && op.op === 'join') throw new TypeError('Connection lost');
        return new Response(null, { status: 204 });
      }
      const n = ++streams;
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(enc.encode(`retry: 3000\nevent: hello\ndata: {"conn":"c${n}","user":{"id":"me","name":"Me","avatarUrl":null}}\n\n`));
          ends.push(() => c.close());
          init?.signal?.addEventListener('abort', () => c.error(init.signal?.reason));
        },
      });
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
    }) as typeof fetch;
    try {
      const client = new __test.LiveClient('/test/live');
      const seen: number[] = [];
      const off = client.subscribe('event:1', () => seen.push(1));
      await expect.poll(() => posts.find((p) => p.op === 'join')).toMatchObject({ conn: 'c1', op: 'join', record: 'event:1' });
      client.setMine('event:1', 'description', { editing: true, text: '## Draft' }, 0);
      await expect.poll(() => posts.filter((p) => p.op === 'typing').length).toBe(1);
      // A peer types; then a peer from the same person (another tab) is ignored.
      client.handle('state', { record: 'event:1', conn: 'p1', user: { id: 'ada', name: 'Ada', avatarUrl: null }, field: 'description', editing: true, text: 'hi' });
      client.handle('state', { record: 'event:1', conn: 'p2', user: { id: 'me', name: 'Me', avatarUrl: null }, field: 'description', editing: true, text: 'mine' });
      expect(client.peers('event:1', 'description').map((p) => p.user.id)).toEqual(['ada']);
      client.handle('state', { record: 'event:1', conn: 'p1', user: { id: 'ada', name: 'Ada', avatarUrl: null }, field: 'description', editing: true, saved: true, text: 'final' });
      expect(client.lastSaved('event:1', 'description')).toMatchObject({ text: 'final', user: { id: 'ada' } });
      // The stream ends (tunnel restart): peers are cleared, then it reconnects and catches up.
      ends[0]!();
      await expect.poll(() => client.peers('event:1', 'description').length).toBe(0);
      // A save seen before the drop may be stale by the time the stream is back.
      expect(client.lastSaved('event:1', 'description')).toBeNull();
      // The first rejoin loses its response while its event stream is healthy.
      await expect.poll(() => posts.filter((p) => p.conn === 'c3').map((p) => p.op), { timeout: 5000 }).toEqual(['join', 'typing']);
      expect(posts.filter((p) => p.conn === 'c2').map((p) => p.op)).toEqual(['join']);
      expect(posts.at(-1)).toMatchObject({ op: 'typing', field: 'description', editing: true, text: '## Draft' });
      off();
      await expect.poll(() => posts.at(-1)).toMatchObject({ op: 'leave', record: 'event:1' });
      expect(seen.length).toBeGreaterThan(0);
    } finally {
      globalThis.fetch = realFetch;
    }
  });

  test('a field tells peers it saved only when its form says so, and create-only fields never do', async () => {
    const posts: Record<string, unknown>[] = [];
    const enc = new TextEncoder();
    const realFetch = globalThis.fetch;
    globalThis.fetch = (async (_url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        posts.push(JSON.parse(String(init.body)));
        return new Response(null, { status: 204 });
      }
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(enc.encode(`event: hello\ndata: {"conn":"c1","user":{"id":"me","name":"Me","avatarUrl":null}}\n\n`));
        },
      });
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
    }) as typeof fetch;
    try {
      const client = new __test.LiveClient('/test/live');
      const notes = __test.presenceOn(client, 'contact:1', 'notes', {});
      const log = __test.presenceOn(client, 'contact:1', 'outreach', { overwrites: false });
      const off = notes.subscribe(() => {});
      await expect.poll(() => posts.some((p) => p.op === 'join')).toBe(true);
      const ada = { id: 'ada', name: 'Ada', avatarUrl: null };
      // Typing alone is never a save.
      log.typing('Called her');
      notes.editing(true, 'Prefers mornings');
      await expect.poll(() => posts.filter((p) => p.op === 'typing').length).toBe(2);
      expect(posts.some((p) => p.saved)).toBe(false);
      // A create-only field: a peer's entry is never offered as "their version", and saving
      // this one sends nothing.
      client.handle('state', { record: 'contact:1', conn: 'p1', user: ada, field: 'outreach', editing: true, saved: true, text: 'Emailed' });
      expect(log.lastSaved()).toBeNull();
      log.saved('Called her');
      expect(log.ownSave()).toBeNull();
      // An overwriting field, saved after the cursor left it: peers get the save, then the
      // draft is cleared.
      notes.editing(false);
      notes.saved('Prefers mornings');
      expect(notes.ownSave()?.text).toBe('Prefers mornings');
      // Saving closes the form immediately. Reopening it must follow the save, cleanup and leave.
      off();
      const reopened = notes.subscribe(() => {});
      await expect.poll(() => posts.slice(-4).map((p) => p.op)).toEqual(['typing', 'typing', 'leave', 'join']);
      await expect.poll(() => posts.filter((p) => p.field === 'notes').slice(-2)).toEqual([
        expect.objectContaining({ op: 'typing', editing: false, saved: true, text: 'Prefers mornings' }),
        expect.objectContaining({ op: 'typing', editing: false, saved: false }),
      ]);
      expect(posts.filter((p) => p.field === 'outreach' && p.saved)).toEqual([]);
      reopened();
      await expect.poll(() => posts.at(-1)?.op).toBe('leave');
    } finally {
      globalThis.fetch = realFetch;
    }
  });

  test.describe('the newest save wins, by what the record holds', () => {
    const realFetch = globalThis.fetch;
    let client: InstanceType<typeof __test.LiveClient>;
    let notes: ReturnType<typeof __test.presenceOn>;
    let off: () => void;
    let status = 204;
    /** Another tab's verified save, and the server's answer to this tab's own: one stream, in order. */
    const saves = (id: string, text: string, field = 'notes') =>
      client.handle('state', { record: 'contact:1', conn: 'tab-' + id, user: { id, name: id, avatarUrl: null }, field, editing: false, saved: true, text });
    const holds = (text?: string) => client.handle('saved', { record: 'contact:1', field: 'notes', text });

    test.beforeEach(async () => {
      status = 204;
      const posts: string[] = [];
      globalThis.fetch = (async (_url: string, init?: RequestInit) => {
        if (init?.method !== 'POST') return new Response(new ReadableStream(), { headers: { 'Content-Type': 'text/event-stream' } });
        posts.push(JSON.parse(String(init.body)).op);
        return new Response(null, { status });
      }) as typeof fetch;
      client = new __test.LiveClient('/test/live');
      notes = __test.presenceOn(client, 'contact:1', 'notes', {});
      // The contact page keeps the record followed while its editor opens and closes.
      off = notes.subscribe(() => {});
      client.handle('hello', { conn: 'c1', user: { id: 'me', name: 'Me', avatarUrl: null } });
      await expect.poll(() => posts).toEqual(['join']);
    });
    test.afterEach(async () => {
      off();
      await new Promise((r) => setTimeout(r, 20));
      client.close();
      globalThis.fetch = realFetch;
    });

    test('yours over an older one, a later one over yours', () => {
      saves('ada', 'v1');
      saves('ada', 'kept', 'other');
      expect(notes.lastSaved()?.text).toBe('v1');
      notes.saved('v2');
      expect(notes.lastSaved()).toBeNull();
      expect(notes.ownSave()?.text).toBe('v2');
      holds('v2');
      expect(notes.lastSaved()).toBeNull();
      expect(client.lastSaved('contact:1', 'other')?.text).toBe('kept');
      saves('ada', 'v3');
      expect(notes.lastSaved()).toMatchObject({ text: 'v3', user: { id: 'ada' } });
    });

    test('a newer one heard of before your own write was answered comes back', () => {
      saves('ada', 'v2'); // stored after v1, while the answer to v1 was on its way
      notes.saved('v1');
      expect(notes.lastSaved()).toBeNull(); // not known yet which is newer
      holds('v2');
      expect(notes.lastSaved()).toMatchObject({ text: 'v2', user: { id: 'ada' } });
    });

    test('an older one heard of after your own save stays out', () => {
      notes.saved('v2');
      saves('ada', 'v1'); // its notice was slow
      expect(notes.lastSaved()).toBeNull();
      holds('v2');
      expect(notes.lastSaved()).toBeNull();
    });

    test('an older one does not come back when someone else replaced yours', () => {
      saves('ada', 'v1');
      notes.saved('v2');
      holds('v3');
      expect(notes.lastSaved()).toBeNull();
      saves('bo', 'v3');
      expect(notes.lastSaved()).toMatchObject({ text: 'v3', user: { id: 'bo' } });
    });

    test('two saves in a row wait for both answers', () => {
      saves('ada', 'v1');
      notes.saved('v2');
      notes.saved('v3');
      holds('v3');
      expect(notes.lastSaved()).toBeNull();
      saves('ada', 'v4');
      holds('v4');
      expect(notes.lastSaved()?.text).toBe('v4');
    });

    test('your own save from another tab counts as newer too', () => {
      saves('ada', 'v1');
      notes.saved('v2');
      holds('v2');
      saves('me', 'v3');
      expect(notes.lastSaved()).toMatchObject({ text: 'v3', user: { id: 'me' } });
      // Still not shown as someone else in the field.
      expect(notes.peers().map((p) => p.user.id)).toEqual(['ada']);
    });

    test('a save the server could not place keeps yours, and later ones still count', async () => {
      saves('ada', 'v1');
      notes.saved('v2');
      holds(undefined);
      expect(notes.lastSaved()).toBeNull();
      status = 500;
      saves('ada', 'v3');
      notes.saved('v4');
      await expect.poll(() => {
        saves('ada', 'v5');
        return notes.lastSaved()?.text;
      }).toBe('v5');
    });
  });

  test('a stalled draft times out and queued saves, refocus and leave still run', async () => {
    const posts: Record<string, unknown>[] = [];
    let aborted = false;
    const realFetch = globalThis.fetch;
    globalThis.fetch = async (_url, init) => {
      if (init?.method !== 'POST') return new Response(new ReadableStream(), { headers: { 'Content-Type': 'text/event-stream' } });
      const op = JSON.parse(String(init.body));
      posts.push(op);
      if (op.text === 'stalled') {
        return new Promise((_resolve, reject) => init.signal?.addEventListener('abort', () => {
          aborted = true;
          reject(init.signal?.reason);
        }));
      }
      return new Response(null, { status: 204 });
    };
    const client = new __test.LiveClient('/test/live');
    const field = __test.presenceOn(client, 'event:1', 'description', {});
    const off = field.subscribe(() => {});
    try {
      client.handle('hello', { conn: 'c1' });
      field.editing(true, 'stalled');
      field.editing(false, 'finished');
      field.saved('finished');
      field.editing(true, 'new draft');
      await expect.poll(() => posts.at(-1)?.text, { timeout: 8_000 }).toBe('new draft');
      expect(aborted).toBe(true);
      expect(posts.slice(1).map((p) => [p.text, p.editing, p.saved])).toEqual([
        ['stalled', true, false], ['finished', false, false], ['finished', false, true], ['new draft', true, false],
      ]);
    } finally {
      off();
      try {
        await expect.poll(() => posts.at(-1)?.op).toBe('leave');
      } finally {
        client.close();
        globalThis.fetch = realFetch;
      }
    }
  });

  test('stays off when the server has live typing turned off', async () => {
    let calls = 0;
    const realFetch = globalThis.fetch;
    globalThis.fetch = (async () => {
      calls++;
      return new Response('{}', { status: 404 });
    }) as typeof fetch;
    try {
      const client = new __test.LiveClient('/test/live');
      client.subscribe('event:1', () => {});
      await expect.poll(() => client.disabled).toBe(true);
      await new Promise((r) => setTimeout(r, 1500));
      expect(calls).toBe(1);
    } finally {
      globalThis.fetch = realFetch;
    }
  });
});

test.describe('Lines (the tidy handle)', () => {
  const after = (tr: ReturnType<typeof moveLine>) => (tr ? toMarkdown(tr.doc) : null);
  const move = (md: string, k: number, gap: number) => after(moveLine(fresh(md), k, gap));

  test('a line moves to a gap; its own gaps change nothing', () => {
    expect(lineCount(parseMarkdown('A\n\n- one\n- two\n\nB'))).toBe(4);
    expect(move('A\n\nB\n\nC', 0, 3)).toBe('B\n\nC\n\nA');
    expect(move('A\n\nB\n\nC', 2, 0)).toBe('C\n\nA\n\nB');
    for (const gap of [1, 2]) expect(move('A\n\nB\n\nC', 1, gap)).toBeNull();
    for (const gap of [-1, 4]) expect(move('A\n\nB\n\nC', 1, gap)).toBeNull();
  });

  test('list items stay in lists, and other lines never split one', () => {
    expect(move('- one\n- two\n- three', 2, 0)).toBe('- three\n- one\n- two');
    expect(move('- one\n- two\n\nA', 1, 3)).toBe('- one\n\nA\n\n- two'); // out of its list: a list of its own
    expect(move('A\n\n- one\n- two', 0, 2)).toBeNull(); // not between two items
    expect(move('- [x] done\n\nA\n\n- one', 0, 3)).toContain('[x] done'); // the tick goes with it
    expect(move('- one\n\nA\n\n- two', 0, 3)).toBe('A\n\n- two\n- one'); // an only item joins the other list and leaves no empty one
  });

  test('one step passes a whole list, and stops at the ends', () => {
    const s = fresh('A\n\n- one\n- two\n\nB');
    expect(after(stepLine(s, 0, 1))).toBe('- one\n- two\n\nA\n\nB');
    expect(after(stepLine(s, 3, -1))).toBe('A\n\nB\n\n- one\n- two');
    expect(stepLine(s, 0, -1)).toBeNull();
    expect(stepLine(s, 3, 1)).toBeNull();
  });

  test('duplicate, delete and turn into', () => {
    const s = fresh('A\n\n- one\n- two');
    expect(after(duplicateLine(s, 1))).toBe('A\n\n- one\n- one\n- two');
    expect(after(deleteLine(s, 0))).toBe('- one\n- two');
    expect(after(deleteLine(fresh('only'), 0))).toBe('');
    expect(after(deleteLine(fresh('A\n\n- one'), 1))).toBe('A');
    const into = (id: string) => SLASH_ITEMS.find((i) => i.id === id)!;
    expect(after(turnLine(s, 1, into('text')))).toBe('A\n\none\n\n- two');
    // Every kind, from a plain line: the text is all there, in the new kind.
    const turned: Record<string, string | null> = {
      text: null,
      h1: '# **one** two',
      h2: '## **one** two',
      h3: '### **one** two',
      bullet: '- **one** two',
      numbered: '1. **one** two',
      todo: '- [ ] **one** two',
      quote: '> **one** two',
      divider: '**one** two\n\n---\n', // and an empty line to go on writing
      code: '```\none two\n```',
    };
    for (const i of SLASH_ITEMS) expect(after(turnLine(fresh('A\n\n**one** two\n\nB'), 1, i))?.replace(/^A\n\n|\n\nB$/g, '') ?? null, i.id).toBe(turned[i.id]);
    // A divider has no text: it becomes an empty line of the new kind, and the rest stays.
    for (const i of SLASH_ITEMS) {
      const tr = turnLine(fresh('A\n\n---\n\n> q'), 1, i);
      if (i.id === 'divider') expect(tr).toBeNull();
      else {
        tr!.doc.check();
        expect(tr!.doc.textContent, i.id).toBe('Aq');
      }
    }
  });

  test('turning a line into Code and back keeps its line breaks', () => {
    const into = (id: string) => SLASH_ITEMS.find((i) => i.id === id)!;
    const code = turnLine(fresh('one\ntwo\nthree'), 0, into('code'));
    expect(after(code)).toBe('```\none\ntwo\nthree\n```');
    expect(after(turnLine(fresh('```\nl1\nl2\nl3\n```'), 0, into('text')))).toBe('l1\nl2\nl3');
    expect(after(turnLine(fresh('```\nl1\nl2\n```'), 0, into('quote')))).toBe('> l1\n> l2');
  });

  test('choosing the kind a line already has changes nothing', () => {
    const into = (id: string) => SLASH_ITEMS.find((i) => i.id === id)!;
    for (const [md, id] of [
      ['plain', 'text'], ['# a', 'h1'], ['## a', 'h2'], ['### a', 'h3'], ['- a\n  - nested', 'bullet'], ['1. a', 'numbered'],
      ['- [x] done', 'todo'], ['> one\n>\n> two', 'quote'], ['---', 'divider'], ['```\na\nb\n```', 'code'],
    ] as const) expect(turnLine(fresh(md), 0, into(id)), id).toBeNull();
    // A ticked task is not a plain bullet, and the other way round.
    expect(after(turnLine(fresh('- [x] done'), 0, into('bullet')))).toBe('- done');
    expect(after(turnLine(fresh('- a'), 0, into('todo')))).toBe('- [ ] a');
  });
});
