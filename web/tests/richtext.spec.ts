import { mock } from 'node:test';
import { expect, test } from '@playwright/test';
import type { VNode } from 'preact';
import { EditorState, TextSelection, type Transaction } from 'prosemirror-state';
import { __test } from '../src/lib/live';
import { preview } from '../src/ui/notes/preview';
import { aboveKnown } from '../src/ui/richtext/above';
import { lengthCap } from '../src/ui/richtext/editor';
import { addLine, deleteLine, duplicateLine, lineCount, moveLine, stepLine, turnLine } from '../src/ui/richtext/lines';
import { parseMarkdown, safeHref, schema, toMarkdown } from '../src/ui/richtext/markdown';
import { plainText } from '../src/ui/richtext/plain';
import { renderMarkdown } from '../src/ui/richtext/render';
import { SHORTCUTS } from '../src/ui/richtext/shortcuts';
import { filterSlash, runSlash, SLASH_ITEMS, slashKey, slashPlugin } from '../src/ui/richtext/slash';

/** Rich text editor and live client logic (no browser); run once, in the desktop project. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

const fresh = (md = '') => {
  const state = EditorState.create({ doc: parseMarkdown(md), plugins: [slashPlugin()] });
  return state.apply(state.tr.setSelection(TextSelection.atEnd(state.doc)));
};

/** Type `text` one character at a time, as the editor's input rules would. */
function typeInto(state: EditorState, text: string): EditorState {
  for (const ch of text) {
    const { from, to, $from } = state.selection;
    const before = $from.parent.textBetween(Math.max(0, $from.parentOffset - 500), $from.parentOffset, null, '￼') + ch;
    let tr: Transaction | null = null;
    for (const rule of SHORTCUTS) {
      // Never in a code block; inline rules not in inline code.
      if ($from.parent.type.spec.code || (rule.inline && schema.marks.code!.isInSet($from.marks()))) continue;
      const mt = rule.match.exec(before);
      if (mt && (tr = rule.handler(state, mt, from - (mt[0].length - ch.length), to, ch))) break;
    }
    state = state.apply(tr ?? state.tr.insertText(ch, from, to));
  }
  return state;
}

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
  // api() schedules the contract's load on the page; here it never loads.
  test.beforeEach(() => {
    const page = { readyState: 'loading', addEventListener() {} };
    Object.assign(globalThis, { document: page, window: page });
  });
  test.afterEach(() => {
    for (const name of ['document', 'window']) Reflect.deleteProperty(globalThis, name);
  });

  const realFetch = globalThis.fetch;
  const enc = new TextEncoder();
  const hello = (conn: string) => enc.encode(`event: hello\ndata: {"conn":"${conn}","user":{"id":"me","name":"Me","avatarUrl":null}}\n\n`);
  /** A live server in place of fetch: it accepts every POST and opens a silent stream, unless told otherwise. Each test puts `realFetch` back. */
  function fakeLiveServer(answer: {
    post?: (op: Record<string, unknown>, init: RequestInit) => Response | void | Promise<Response>;
    read?: (url: string) => Promise<Response> | undefined;
    stream?: (c: ReadableStreamDefaultController<Uint8Array>, init?: RequestInit) => void;
  }) {
    globalThis.fetch = (async (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') return (await answer.post?.(JSON.parse(String(init.body)), init)) ?? new Response(null, { status: 204 });
      return answer.read?.(url) ?? new Response(new ReadableStream<Uint8Array>({ start: (c) => answer.stream?.(c, init) }), { headers: { 'Content-Type': 'text/event-stream' } });
    }) as typeof fetch;
  }

  test('reconnects after the stream drops, rejoins, and resends its open draft', async () => {
    const posts: Record<string, unknown>[] = [];
    let streams = 0;
    let held = 'final'; // what the record holds
    const ends: (() => void)[] = [];
    fakeLiveServer({
      read: (url) => (url === '/api/events/1' ? Promise.resolve(Response.json({ event: { id: '1', description: held } })) : undefined),
      post: (op) => {
        posts.push(op);
        if (op.conn === 'c2' && op.op === 'join') throw new TypeError('Connection lost');
      },
      stream: (c, init) => {
        c.enqueue(enc.encode('retry: 3000\n'));
        c.enqueue(hello(`c${++streams}`));
        ends.push(() => c.close());
        init?.signal?.addEventListener('abort', () => c.error(init.signal?.reason));
      },
    });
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
      await expect.poll(() => client.lastSaved('event:1', 'description')).toMatchObject({ text: 'final', user: { id: 'ada' } });
      held = 'saved while away';
      // The stream ends (tunnel restart): peers are cleared, then it reconnects and catches up.
      ends[0]!();
      await expect.poll(() => client.peers('event:1', 'description').length).toBe(0);
      // A save seen before the drop may be stale by the time the stream is back.
      expect(client.lastSaved('event:1', 'description')).toBeNull();
      // The first rejoin loses its response while its event stream is healthy.
      await expect.poll(() => posts.filter((p) => p.conn === 'c3').map((p) => p.op), { timeout: 5000 }).toEqual(['join', 'typing']);
      expect(posts.filter((p) => p.conn === 'c2').map((p) => p.op)).toEqual(['join']);
      expect(posts.at(-1)).toMatchObject({ op: 'typing', field: 'description', editing: true, text: '## Draft' });
      await expect.poll(() => client.lastSaved('event:1', 'description')?.text).toBe('saved while away');
      off();
      await expect.poll(() => posts.at(-1)).toMatchObject({ op: 'leave', record: 'event:1' });
      expect(seen.length).toBeGreaterThan(0);
    } finally {
      globalThis.fetch = realFetch;
    }
  });

  test('a field tells peers it saved only when its form says so, and create-only fields never do', async () => {
    const posts: Record<string, unknown>[] = [];
    fakeLiveServer({ post: (op) => void posts.push(op), stream: (c) => c.enqueue(hello('c1')) });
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

  test.describe('after a save, the record tells which text is newest', () => {
    let client: InstanceType<typeof __test.LiveClient>;
    let notes: ReturnType<typeof __test.presenceOn>;
    let off: () => void;
    let record: string;
    let reads: number;
    /** Set to hold back the answers of the reads that start meanwhile. */
    let gate: Promise<void> | undefined;
    let status: number;
    /** The connection drops after the headers. */
    let cut: boolean;
    const heard = (id: string, saved: boolean) =>
      client.handle('state', { record: 'contact:1', conn: 'tab-' + id, user: { id, name: id, avatarUrl: null }, field: 'notes', editing: !saved, saved });
    const newest = () => notes.lastSaved()?.text;

    test.beforeEach(() => {
      [record, reads, gate, status, cut] = ['v1', 0, undefined, 200, false];
      const contact = async () => {
        reads++;
        if (cut) return new Response(new ReadableStream({ start: (c) => c.error(new TypeError('terminated')) }), { headers: { 'Content-Type': 'application/json' } });
        const answer = Response.json({ contact: { id: '1', notes: record } }, { status });
        await gate;
        return answer;
      };
      fakeLiveServer({ read: (url) => (url === '/api/contacts/1' ? contact() : undefined) });
      client = new __test.LiveClient('/test/live');
      notes = __test.presenceOn(client, 'contact:1', 'notes', {});
      // The contact page keeps the record followed while its editor opens and closes.
      off = notes.subscribe(() => {});
      client.handle('hello', { conn: 'c1', user: { id: 'me', name: 'Me', avatarUrl: null } });
    });
    test.afterEach(async () => {
      if (!off) return;
      off();
      await new Promise((r) => setTimeout(r, 20));
      client.close();
      globalThis.fetch = realFetch;
    });

    test('yours over an older one at once, whatever the read does, and a later one over yours', async () => {
      heard('ada', true);
      await expect.poll(newest).toBe('v1');
      record = 'v2';
      status = 503;
      notes.saved('v2');
      expect(newest()).toBeUndefined();
      await expect.poll(() => reads).toBe(2);
      status = 200;
      notes.saved('v2');
      await expect.poll(() => reads).toBe(3);
      await new Promise((r) => setTimeout(r, 50));
      expect(newest()).toBeUndefined();
      record = 'v3';
      heard('ada', true);
      await expect.poll(newest).toBe('v3');
      expect(notes.lastSaved()?.user.id).toBe('ada');
      // Put back to what this tab saved: news all the same.
      record = 'v2';
      heard('ada', true);
      await expect.poll(newest).toBe('v2');
    });

    test('a newer one is found after your own save, with its notice lost and their typing late', async () => {
      record = 'v2';
      notes.saved('v1');
      await expect.poll(newest).toBe('v2');
      heard('ada', false);
      expect(notes.lastSaved()).toMatchObject({ text: 'v2', user: { name: 'Someone' } });
    });

    test('your own text put back over a later one while the stream was down is news', async () => {
      record = 'v2';
      notes.saved('v2');
      record = 'v3';
      heard('ada', true);
      await expect.poll(newest).toBe('v3');
      client['drop']();
      expect(newest()).toBeUndefined();
      record = 'v2';
      client.handle('hello', { conn: 'c2', user: { id: 'me', name: 'Me', avatarUrl: null } });
      await expect.poll(newest).toBe('v2');
    });

    test('a question still open when your save succeeds stays until the record shows your text', async () => {
      record = 'v2';
      heard('ada', true);
      await expect.poll(newest).toBe('v2');
      const asks = { name: 'ada', text: 'v2' };
      notes.lastSaved()!.asks = asks; // as the editor does
      client['drop']();
      status = 503;
      notes.saved('v1');
      await expect.poll(() => reads).toBe(2);
      expect(newest()).toBeUndefined();
      expect(notes.ownSave()).toMatchObject({ text: 'v1', asks });
      [status, record] = [200, 'v1'];
      await expect.poll(() => notes.ownSave()?.asks, { timeout: 8_000 }).toBeUndefined();
      expect(newest()).toBeUndefined();
    });

    test('an open question outlasts their next save and a reconnect; an answered one does not come back', async () => {
      const reread = async (go: () => void) => {
        const at = notes.lastSaved()?.at;
        go();
        await expect.poll(() => notes.lastSaved()?.at).not.toBe(at);
      };
      await reread(() => heard('ada', true));
      const asks = { name: 'ada', text: 'v1' };
      notes.lastSaved()!.asks = asks; // as the editor does
      await reread(() => heard('ada', true));
      expect(notes.lastSaved()).toMatchObject({ text: 'v1', asks });
      await reread(() => {
        client['drop']();
        client.handle('hello', { conn: 'c2', user: { id: 'me', name: 'Me', avatarUrl: null } });
      });
      expect(notes.lastSaved()).toMatchObject({ text: 'v1', asks });
      notes.lastSaved()!.asks = null;
      await reread(() => heard('ada', true));
      expect(notes.lastSaved()?.asks).toBeFalsy();
    });

    test('a save answered after the record was left reads nothing', async () => {
      off();
      notes.saved('v2');
      await new Promise((r) => setTimeout(r, 50));
      expect(reads).toBe(0);
      expect(notes.lastSaved()).toBeNull();
    });

    test('a read from before your own save does not win over it', async () => {
      let release!: () => void;
      gate = new Promise((resolve) => { release = resolve; });
      heard('ada', true);
      await expect.poll(() => reads).toBe(1);
      gate = undefined;
      record = 'v2';
      notes.saved('v2');
      release();
      await new Promise((r) => setTimeout(r, 50));
      expect(reads).toBe(2);
      expect(newest()).toBeUndefined();
    });

    test('your own save from another tab counts, and is not shown as someone else in the field', async () => {
      heard('me', true);
      await expect.poll(newest).toBe('v1');
      expect(notes.peers()).toEqual([]);
    });

    for (const how of ['the server fails', 'the connection cuts off'])
      test(`a read ${how} is tried again`, async () => {
        if (how === 'the server fails') status = 503;
        else cut = true;
        heard('ada', true);
        await expect.poll(() => reads).toBe(1);
        [status, cut] = [200, false];
        await expect.poll(newest, { timeout: 8_000 }).toBe('v1');
      });
  });

  test('a stalled draft times out and queued saves, refocus and leave still run', async () => {
    const posts: Record<string, unknown>[] = [];
    let aborted = false;
    fakeLiveServer({
      post: (op, init) => {
        posts.push(op);
        if (op.text !== 'stalled') return;
        return new Promise((_resolve, reject) => init.signal?.addEventListener('abort', () => {
          aborted = true;
          reject(init.signal?.reason);
        }));
      },
    });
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
    globalThis.fetch = (async () => {
      calls++;
      return new Response('{}', { status: 404 });
    }) as typeof fetch;
    // expect.poll would wait on the fake clock too.
    const settled = () => new Promise((r) => setImmediate(r));
    mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    try {
      const client = new __test.LiveClient('/test/live');
      client.subscribe('event:1', () => {});
      await settled();
      expect(client.disabled).toBe(true);
      mock.timers.tick(60_000);
      await settled();
      expect(calls).toBe(1);
    } finally {
      mock.timers.reset();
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

  test('a line added below opens the "/" menu, and is a list item in a list', () => {
    const add = (md: string, k: number, id: string) => {
      const s = fresh(md);
      const open = s.apply(addLine(s, k));
      expect(slashKey.getState(open)).toMatchObject({ active: true, query: '' });
      let out = open;
      runSlash(open, (tr) => (out = open.apply(tr)), SLASH_ITEMS.find((i) => i.id === id)!);
      return toMarkdown(out.apply(out.tr.insertText('new')).doc);
    };
    expect(add('A\n\nB', 0, 'text')).toBe('A\n\nnew\n\nB');
    expect(add('A\n\nB', 1, 'h2')).toBe('A\n\nB\n\n## new');
    expect(add('- one\n- two', 0, 'text')).toBe('- one\n- new\n- two');
    expect(add('- [x] one\n- [ ] two', 0, 'text')).toBe('- [x] one\n- [ ] new\n- [ ] two');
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

test.describe('typed text reads back as it was typed', () => {
  const { heading, paragraph, hard_break } = schema.nodes;
  const lines = (text: string) => text.split('\n').flatMap((l, i) => [...(i ? [hard_break!.create()] : []), schema.text(l)]);
  for (const [what, block, md] of [
    ['an entity', paragraph!.create(null, lines('Use &copy; and &amp; here, not &foo; or AT&T;')), 'Use \\&copy; and \\&amp; here, not &foo; or AT&T;'],
    ['a # at the end of a heading', heading!.create({ level: 2 }, lines('Learn C #')), '## Learn C \\#'],
    ['a number and )', paragraph!.create(null, lines('1) first')), '1\\) first'],
    ['a number and ) after a line break', paragraph!.create(null, lines('Notes\n1) Doors')), 'Notes\n1\\) Doors'],
    ['a number that starts no list after a line break', paragraph!.create(null, lines('Notes\n2) Doors')), 'Notes\n2) Doors'],
    ['a line of =', paragraph!.create(null, lines('Title\n===')), 'Title\n\\==='],
    ['four spaces', paragraph!.create(null, lines('    indented')), '&#32;   indented'],
    ['a tab', paragraph!.create(null, lines('\tindented')), '&#9;indented'],
    ['four spaces in bold', paragraph!.create(null, schema.text('    indented', [schema.marks.strong!.create()])), '**&#32;   indented**'],
    ['a lone list marker', paragraph!.create(null, lines('+')), '\\+'],
  ] as const)
    test(what, () => {
      const doc = schema.nodes.doc!.create(null, block);
      expect(toMarkdown(doc)).toBe(md);
      expect(parseMarkdown(md).toJSON()).toEqual(doc.toJSON());
    });

  test('card previews drop the escapes', () => {
    expect(plainText('&#32;   R\\&amp;D\n\\===')).toBe('R&amp;D ===');
  });

  test('an address in angle brackets keeps them, and links', () => {
    const doc = parseMarkdown('Priya <priya@example.org>');
    expect(doc.textContent).toBe('Priya <priya@example.org>');
    expect(doc.firstChild!.child(1).marks[0]!.attrs.href).toBe('mailto:priya@example.org');
    expect(toMarkdown(doc)).toBe('Priya <priya@example.org>');
  });
});

test.describe('What shows of long notes', () => {
  const entry = (body: string) => `### Discussed Dec 26\n\n${body}`;
  for (const [name, md, want] of [
    ['short notes, whole', 'One\n\nTwo', 'One\n\nTwo'],
    ['the latest entry', `${entry('New')}\n\n${entry('Old')}`, entry('New')],
    ['an entry with a code block that looks like one', `${entry('```\n### Discussed Dec 1\n```')}\n\n${entry('Old')}`, entry('```\n### Discussed Dec 1\n```')],
    ['the first lines of long text', `${'a'.repeat(400)}\n\n${'b'.repeat(400)}`, 'a'.repeat(400)],
    ['one very long line, whole', 'a'.repeat(900), 'a'.repeat(900)],
    ['a long code block, uncut', `\`\`\`\n${'line\n'.repeat(200)}\`\`\``, `\`\`\`\n${'line\n'.repeat(200)}\`\`\``],
  ] as const) test(name, () => expect(preview(md)).toBe(want));
});

test('notes: what a save put above text this editor knows', () => {
  expect(aboveKnown('E\n\nOld', ['Old'])).toBe('E');
  expect(aboveKnown('Theirs', ['Old'])).toBeNull();
  expect(aboveKnown('E', [''])).toBe('E');
  // A save that got through without an answer, alone or under a later entry.
  expect(aboveKnown('Room is booked', ['', 'Room is booked'])).toBe('');
  expect(aboveKnown('E\n\nRoom is booked', ['', 'Room is booked'])).toBe('E');
  expect(aboveKnown('Room is booked\n\nOld', ['Old', 'Room is booked\n\nOld'])).toBe('');
  // One that took the top off and never arrived: what it removed is not someone's new entry.
  expect(aboveKnown('E\n\nA\n\nB', ['A\n\nB', 'B'])).toBe('E');
});
