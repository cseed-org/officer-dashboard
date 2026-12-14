/**
 * The rich text model: one ProseMirror schema for the essentials, and the Markdown parser and
 * serializer that store it as a plain string. Shared by the editor and the read-only view, so
 * both show the same structure.
 *
 * Old plain text stays valid: a single line break is a line break (markdown-it `breaks`), bare
 * URLs and emails become links, and raw HTML is never parsed (it stays text).
 */
import markdownit, { type MarkdownIt, type StateCore, type Token } from 'markdown-it';
import { MarkdownParser, MarkdownSerializer, type MarkdownSerializerState } from 'prosemirror-markdown';
import { Schema, type Mark, type Node, type NodeSpec } from 'prosemirror-model';

/** Only these link targets survive parsing, pasting and rendering. */
export function safeHref(href: string | null | undefined): string | null {
  if (!href) return null;
  const h = href.trim();
  if (/[\u0000-\u001f\u007f\\]/.test(h)) return null;
  if (/^mailto:[^\s@/]+@[^\s@/]+$/i.test(h)) return h;
  try {
    const u = new URL(h);
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.hostname ? h : null;
  } catch {
    return null;
  }
}

const listItem: NodeSpec = {
  content: 'paragraph block*',
  defining: true,
  // null: an ordinary item; true/false: a checklist item.
  attrs: { checked: { default: null } },
  parseDOM: [
    {
      tag: 'li',
      getAttrs: (dom) => {
        const v = (dom as HTMLElement).getAttribute('data-checked');
        return { checked: v === 'true' ? true : v === 'false' ? false : null };
      },
    },
  ],
  toDOM: (n) => (n.attrs.checked === null ? ['li', 0] : ['li', { class: 'rt-task', 'data-checked': String(n.attrs.checked) }, 0]),
};

export const schema = new Schema({
  nodes: {
    doc: { content: 'block+' },
    paragraph: { content: 'inline*', group: 'block', parseDOM: [{ tag: 'p' }], toDOM: () => ['p', 0] },
    heading: {
      attrs: { level: { default: 1 } },
      content: 'inline*',
      group: 'block',
      defining: true,
      parseDOM: [1, 2, 3, 4, 5, 6].map((l) => ({ tag: `h${l}`, attrs: { level: Math.min(l, 3) } })),
      toDOM: (n) => [`h${n.attrs.level}`, 0],
    },
    blockquote: { content: 'block+', group: 'block', defining: true, parseDOM: [{ tag: 'blockquote' }], toDOM: () => ['blockquote', 0] },
    horizontal_rule: { group: 'block', parseDOM: [{ tag: 'hr' }], toDOM: () => ['hr'] },
    code_block: {
      content: 'text*',
      marks: '',
      group: 'block',
      code: true,
      defining: true,
      attrs: { params: { default: '' } },
      parseDOM: [{ tag: 'pre', preserveWhitespace: 'full' }],
      toDOM: () => ['pre', ['code', 0]],
    },
    bullet_list: {
      content: 'list_item+',
      group: 'block',
      attrs: { tight: { default: true } },
      parseDOM: [{ tag: 'ul' }],
      toDOM: () => ['ul', 0],
    },
    ordered_list: {
      content: 'list_item+',
      group: 'block',
      attrs: { order: { default: 1 }, tight: { default: true } },
      parseDOM: [{ tag: 'ol', getAttrs: (dom) => ({ order: +((dom as HTMLElement).getAttribute('start') ?? 1) || 1 }) }],
      toDOM: (n) => (n.attrs.order === 1 ? ['ol', 0] : ['ol', { start: n.attrs.order }, 0]),
    },
    list_item: listItem,
    text: { group: 'inline' },
    hard_break: { inline: true, group: 'inline', selectable: false, linebreakReplacement: true, parseDOM: [{ tag: 'br' }], toDOM: () => ['br'] },
  },
  marks: {
    link: {
      attrs: { href: {}, title: { default: null } },
      inclusive: false,
      parseDOM: [
        {
          tag: 'a[href]',
          // Pasted HTML keeps a link only when its target is allowed.
          getAttrs: (dom) => {
            const href = safeHref((dom as HTMLElement).getAttribute('href'));
            return href ? { href, title: (dom as HTMLElement).getAttribute('title') } : false;
          },
        },
      ],
      toDOM: (m) => ['a', { href: m.attrs.href, title: m.attrs.title, rel: 'noopener noreferrer nofollow', target: '_blank' }, 0],
    },
    em: { parseDOM: [{ tag: 'i' }, { tag: 'em' }, { style: 'font-style=italic' }], toDOM: () => ['em', 0] },
    strong: {
      parseDOM: [{ tag: 'strong' }, { tag: 'b', getAttrs: (n) => (n as HTMLElement).style.fontWeight !== 'normal' && null }, { style: 'font-weight=400', clearMark: (m) => m.type.name === 'strong' }, { style: 'font-weight', getAttrs: (v) => /^(bold(er)?|[5-9]\d{2,})$/.test(v as string) && null }],
      toDOM: () => ['strong', 0],
    },
    code: { parseDOM: [{ tag: 'code' }], toDOM: () => ['code', 0] },
  },
});

/** markdown-it plugin: `- [ ] item` and `- [x] item` become checklist items. */
function taskLists(md: MarkdownIt) {
  md.core.ruler.after('inline', 'rt_tasks', (state: StateCore) => {
    const t = state.tokens;
    for (let i = 2; i < t.length; i++) {
      const inline = t[i]!;
      if (inline.type !== 'inline' || t[i - 1]!.type !== 'paragraph_open' || t[i - 2]!.type !== 'list_item_open') continue;
      const m = /^\[([ xX])\](?:[ \t]+|$)/.exec(inline.content);
      const first = inline.children?.[0];
      if (!m || !first || first.type !== 'text' || !first.content.startsWith(m[0].trimEnd())) continue;
      t[i - 2]!.attrSet('checked', m[1] === ' ' ? 'false' : 'true');
      inline.content = inline.content.slice(m[0].length);
      first.content = first.content.slice(m[0].length).replace(/^[ \t]+/, '');
    }
  });
}

function tokenizer(): MarkdownIt {
  // CommonMark, no raw HTML, single line breaks kept, bare links found.
  const md = markdownit('commonmark', { html: false, breaks: true, linkify: true });
  md.enable(['linkify']);
  // "Priya <priya@uw.edu>" keeps its brackets; linkify links what is inside.
  md.disable(['image', 'autolink']);
  md.linkify.set({ fuzzyEmail: true, fuzzyLink: true });
  // Anything but http(s) and mailto stays text.
  md.validateLink = (url: string) => safeHref(url) !== null || /^[\w.+-]+@[\w-]+(\.[\w-]+)+$/.test(url);
  md.use(taskLists);
  return md;
}

function listIsTight(tokens: readonly Token[], i: number) {
  while (++i < tokens.length) if (tokens[i]!.type !== 'list_item_open') return tokens[i]!.hidden;
  return false;
}

export const parser = new MarkdownParser(schema, tokenizer(), {
  blockquote: { block: 'blockquote' },
  paragraph: { block: 'paragraph' },
  list_item: {
    block: 'list_item',
    getAttrs: (tok) => {
      const c = tok.attrGet('checked');
      return { checked: c === 'true' ? true : c === 'false' ? false : null };
    },
  },
  bullet_list: { block: 'bullet_list', getAttrs: (_, tokens, i) => ({ tight: listIsTight(tokens, i) }) },
  ordered_list: { block: 'ordered_list', getAttrs: (tok, tokens, i) => ({ order: +(tok.attrGet('start') ?? 1) || 1, tight: listIsTight(tokens, i) }) },
  heading: { block: 'heading', getAttrs: (tok) => ({ level: Math.min(+tok.tag.slice(1), 3) }) },
  code_block: { block: 'code_block', noCloseToken: true },
  fence: { block: 'code_block', getAttrs: (tok) => ({ params: tok.info || '' }), noCloseToken: true },
  hr: { node: 'horizontal_rule' },
  hardbreak: { node: 'hard_break' },
  softbreak: { node: 'hard_break' },
  em: { mark: 'em' },
  strong: { mark: 'strong' },
  link: {
    mark: 'link',
    getAttrs: (tok) => {
      const raw = String(tok.attrGet('href') ?? '');
      // linkify writes emails as mailto: links already; a hand-written one may not.
      const href = safeHref(raw) ?? safeHref(`mailto:${raw}`);
      return { href, title: tok.attrGet('title') || null };
    },
  },
  code_inline: { mark: 'code', noCloseToken: true },
});

const URLISH = /(?:https?:\/\/|mailto:|www\.)[^\s<>]*[^\s<>.,;:!?'")\]]/gi;

/** Escape Markdown in plain text, but leave URLs alone so they link again when parsed. */
function escText(state: MarkdownSerializerState, text: string, lineStart: boolean) {
  let out = '';
  let last = 0;
  const esc = (to?: number) =>
    state.esc(text.slice(last, to), lineStart && last === 0).replace(/&[#\w]+;/g, (m) => (parser.tokenizer.utils.unescapeAll(m) === m ? m : '\\' + m));
  for (const m of text.matchAll(URLISH)) {
    out += esc(m.index) + m[0];
    last = m.index + m[0].length;
  }
  return out + esc();
}

/** A link written as its own text (a bare URL or email) is stored bare, as old text had it. */
function isBareLink(mark: Mark, parent: Node, index: number) {
  const n = parent.child(index);
  if (!n.isText || mark.attrs.title) return false;
  const href = mark.attrs.href as string;
  // linkify adds mailto: to emails and http:// to "www.x.org" and "x.org".
  if (n.text !== href && `mailto:${n.text}` !== href && `http://${n.text}` !== href) return false;
  return index === parent.childCount - 1 || !mark.isInSet(parent.child(index + 1).marks);
}

type S = MarkdownSerializerState & { bare?: boolean };

/**
 * Two lists of the same kind in a row (a bullet list, then a checklist) would read back as
 * one list. Every other such list uses the other marker (`*`, or `)` for numbers), which
 * CommonMark treats as a new list, with one blank line between instead of the default two.
 */
function nextToSameList(state: MarkdownSerializerState, node: Node, parent: Node, index: number): boolean {
  let run = 0;
  while (index - run > 0 && parent.child(index - run - 1).type === node.type) run++;
  if (run) (state as unknown as { flushClose(size: number): void }).flushClose(2);
  return run % 2 === 1;
}

export const serializer = new MarkdownSerializer(
  {
    blockquote: (state, node) => state.wrapBlock('> ', null, node, () => state.renderContent(node)),
    code_block: (state, node) => {
      const ticks = node.textContent.match(/`{3,}/gm);
      const fence = ticks ? ticks.sort().slice(-1)[0] + '`' : '```';
      state.write(fence + (node.attrs.params || '') + '\n');
      state.text(node.textContent, false);
      state.write('\n');
      state.write(fence);
      state.closeBlock(node);
    },
    heading: (state, node) => {
      state.write('#'.repeat(node.attrs.level) + ' ');
      state.renderInline(node, false);
      state.closeBlock(node);
    },
    horizontal_rule: (state, node) => {
      state.write('---');
      state.closeBlock(node);
    },
    bullet_list: (state, node, parent, index) => {
      const mark = nextToSameList(state, node, parent, index) ? '* ' : '- ';
      state.renderList(node, '  ', () => mark);
    },
    ordered_list: (state, node, parent, index) => {
      const delim = nextToSameList(state, node, parent, index) ? ') ' : '. ';
      const start = node.attrs.order ?? 1;
      const w = String(start + node.childCount - 1).length;
      state.renderList(node, ' '.repeat(w + 2), (i) => {
        const n = String(start + i);
        return ' '.repeat(w - n.length) + n + delim;
      });
    },
    list_item: (state, node) => {
      if (node.attrs.checked !== null) state.write(node.attrs.checked ? '[x] ' : '[ ] ');
      state.renderContent(node);
    },
    paragraph: (state, node) => {
      state.renderInline(node);
      state.closeBlock(node);
    },
    // A plain newline: with `breaks` on it parses back to a line break, as old text did.
    hard_break: (state, node, parent, index) => {
      for (let i = index + 1; i < parent.childCount; i++)
        if (parent.child(i).type !== node.type) {
          // Inside the inline buffer, so list and quote prefixes follow onto the next line.
          state.text('\n', false);
          return;
        }
    },
    text: (state, node, parent, index) => {
      const s = state as S;
      if (s.bare) return state.text(node.text ?? '', false);
      const afterBreak = index > 0 && parent.child(index - 1).type.name === 'hard_break';
      const atStart = index === 0 && parent.isTextblock && parent.type.name !== 'heading';
      let out = escText(state, node.text ?? '', afterBreak || atStart);
      // What `state.esc` misses. A line after a break starts a list only with text after "1)".
      if (!node.marks.length) {
        if (atStart)
          out = out
            .replace(/^ {0,3}(?:\d{1,9}(?=[.)](?:\s|$))|(?=[->]|\+(?:\s|$)))/, '$&\\')
            .replace(/^(?: (?= {3}| {0,2}\t)|\t)/, (c) => `&#${c.charCodeAt(0)};`);
        else if (afterBreak) out = out.replace(/^ {0,3}(?:1(?=[.)]\s)|(?=[->]|\+\s|=+\s*$))/, '$&\\');
        else if (parent.type.name === 'heading' && index === parent.childCount - 1) out = out.replace(/(^|\s)(?=#+\s*$)/, '$1\\');
      }
      state.text(out, false);
    },
  },
  {
    em: { open: '*', close: '*', mixable: true, expelEnclosingWhitespace: true },
    strong: { open: '**', close: '**', mixable: true, expelEnclosingWhitespace: true },
    link: {
      open: (state, mark, parent, index) => {
        (state as S).bare = isBareLink(mark, parent, index);
        return (state as S).bare ? '' : '[';
      },
      close: (state, mark) => {
        const bare = (state as S).bare;
        (state as S).bare = undefined;
        if (bare) return '';
        // Backslashes too, so a trailing one cannot swallow the closing quote or paren.
        const href = (mark.attrs.href as string).replace(/[()"\s\\]/g, (c) => (c === ' ' ? '%20' : '\\' + c));
        return '](' + href + (mark.attrs.title ? ` "${(mark.attrs.title as string).replace(/["\\]/g, (c) => '\\' + c)}"` : '') + ')';
      },
      mixable: true,
    },
    code: {
      open: (_s, _m, parent, index) => backticksFor(parent.child(index), -1),
      close: (_s, _m, parent, index) => backticksFor(parent.child(index - 1), 1),
      escape: false,
    },
  },
);

function backticksFor(node: Node, side: number) {
  let len = 0;
  if (node.isText) for (const m of node.text!.matchAll(/`+/g)) len = Math.max(len, m[0].length);
  let result = len > 0 && side > 0 ? ' `' : '`';
  result += '`'.repeat(len);
  if (len > 0 && side < 0) result += ' ';
  return result;
}

/** Markdown → document. Never throws: unparseable input falls back to plain paragraphs. */
export function parseMarkdown(md: string): Node {
  try {
    const doc = parser.parse(md ?? '');
    return doc.childCount ? doc : schema.node('doc', null, [schema.node('paragraph')]);
  } catch {
    const paras = (md ?? '').split(/\n{2,}/).map((p) => schema.node('paragraph', null, p ? [schema.text(p)] : []));
    return schema.node('doc', null, paras.length ? paras : [schema.node('paragraph')]);
  }
}

/** Document → Markdown, trimmed; an empty document is "". */
export function toMarkdown(doc: Node): string {
  if (isEmptyDoc(doc)) return '';
  return serializer.serialize(doc, { tightLists: true }).replace(/\s+$/, '');
}

export function isEmptyDoc(doc: Node): boolean {
  return doc.childCount === 1 && doc.firstChild!.type.name === 'paragraph' && doc.firstChild!.content.size === 0;
}
