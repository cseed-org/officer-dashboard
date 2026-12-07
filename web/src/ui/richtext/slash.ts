/**
 * The `/` menu: typing "/" at the start of a line or after a space opens it, the letters that
 * follow filter it, arrows move, Enter or Tab picks, Escape closes. Its state is derived from
 * the document and kept in a plugin, so it works (and is tested) without a browser.
 */
import { setBlockType, wrapIn } from 'prosemirror-commands';
import { NodeSelection, Plugin, PluginKey, TextSelection, type EditorState, type Transaction } from 'prosemirror-state';
import { findWrapping } from 'prosemirror-transform';
import { schema } from './markdown';

export type Dispatch = (tr: Transaction) => void;
type Command = (state: EditorState, dispatch?: Dispatch) => boolean;

export interface SlashItem {
  id: string;
  title: string;
  hint: string;
  /** What the menu shows on the left: a glyph, not an icon font. */
  glyph: string;
  keywords: string[];
  command: Command;
}

const n = schema.nodes;

/** Turn the current block into a checklist item (or a bullet item into one). */
export const toTask: Command = (state, dispatch) => {
  const { $from } = state.selection;
  for (let d = $from.depth; d > 0; d--) {
    const node = $from.node(d);
    if (node.type === n.list_item) {
      if ($from.node(d - 1).type !== n.bullet_list) break;
      dispatch?.(state.tr.setNodeMarkup($from.before(d), undefined, { ...node.attrs, checked: node.attrs.checked ?? false }));
      return true;
    }
  }
  const range = $from.blockRange();
  const wrap = range && findWrapping(range, n.bullet_list!, { tight: true });
  if (!range || !wrap) return false;
  if (dispatch) {
    const tr = state.tr.wrap(range, wrap);
    // The wrapping is bullet_list > list_item; the item starts one step inside the list.
    const itemPos = range.start + 1;
    const item = tr.doc.nodeAt(itemPos);
    if (item?.type === n.list_item) tr.setNodeMarkup(itemPos, undefined, { ...item.attrs, checked: false });
    dispatch(tr);
  }
  return true;
};

/** Swap the current (empty or not) paragraph for a divider, with a paragraph after it. */
export const insertDivider: Command = (state, dispatch) => {
  const { $from } = state.selection;
  if (!$from.parent.isTextblock) return false;
  if (dispatch) {
    const empty = $from.parent.content.size === 0 && $from.parent.type === n.paragraph;
    const tr = state.tr;
    if (empty) {
      tr.replaceWith($from.before(), $from.after(), [n.horizontal_rule!.create(), n.paragraph!.create()]);
      tr.setSelection(TextSelection.create(tr.doc, $from.before() + 2));
    } else {
      const after = $from.after();
      tr.insert(after, [n.horizontal_rule!.create(), n.paragraph!.create()]);
      tr.setSelection(TextSelection.create(tr.doc, after + 2));
    }
    dispatch(tr.scrollIntoView());
  }
  return true;
};

const heading = (level: number): Command => setBlockType(n.heading!, { level });

export const SLASH_ITEMS: SlashItem[] = [
  { id: 'text', title: 'Text', hint: 'Plain paragraph', glyph: 'T', keywords: ['paragraph', 'plain', 'p'], command: setBlockType(n.paragraph!) },
  { id: 'h1', title: 'Heading 1', hint: 'Big section heading · #', glyph: 'H1', keywords: ['h1', 'title', 'heading', '#'], command: heading(1) },
  { id: 'h2', title: 'Heading 2', hint: 'Medium heading · ##', glyph: 'H2', keywords: ['h2', 'subtitle', 'heading', '##'], command: heading(2) },
  { id: 'h3', title: 'Heading 3', hint: 'Small heading · ###', glyph: 'H3', keywords: ['h3', 'heading', '###'], command: heading(3) },
  { id: 'bullet', title: 'Bulleted list', hint: 'A simple list · -', glyph: '•', keywords: ['ul', 'bullet', 'unordered', 'list', '-'], command: wrapIn(n.bullet_list!, { tight: true }) },
  { id: 'numbered', title: 'Numbered list', hint: 'A list with numbers · 1.', glyph: '1.', keywords: ['ol', 'ordered', 'number', 'list', '1.'], command: wrapIn(n.ordered_list!, { tight: true }) },
  { id: 'todo', title: 'Checklist', hint: 'Track tasks · []', glyph: '☐', keywords: ['todo', 'to-do', 'task', 'check', 'checkbox', '[]'], command: toTask },
  { id: 'quote', title: 'Quote', hint: 'Capture a quote · >', glyph: '❝', keywords: ['blockquote', 'quote', 'citation', '>'], command: wrapIn(n.blockquote!) },
  { id: 'divider', title: 'Divider', hint: 'Separate sections · ---', glyph: '—', keywords: ['hr', 'rule', 'line', 'separator', '---'], command: insertDivider },
  { id: 'code', title: 'Code', hint: 'A code block · ```', glyph: '</>', keywords: ['code', 'pre', 'snippet', '```'], command: setBlockType(n.code_block!) },
];

/** The items matching what was typed after "/", best matches first. */
export function filterSlash(query: string, items: SlashItem[] = SLASH_ITEMS): SlashItem[] {
  const q = query.trim().toLowerCase().replace(/\s+/g, ' ');
  if (!q) return items;
  const scored: [number, SlashItem][] = [];
  for (const it of items) {
    const title = it.title.toLowerCase();
    const words = [title, ...title.split(' '), ...it.keywords];
    let score = -1;
    if (title.startsWith(q)) score = 0;
    else if (words.some((w) => w.startsWith(q))) score = 1;
    else if (title.replace(/\s/g, '').includes(q.replace(/\s/g, ''))) score = 2;
    if (score >= 0) scored.push([score, it]);
  }
  return scored.sort((a, b) => a[0] - b[0]).map(([, it]) => it);
}

export interface SlashState {
  active: boolean;
  /** Position of the "/" and of the cursor after the query. */
  from: number;
  to: number;
  query: string;
  index: number;
  items: SlashItem[];
  /** A "/" the person closed with Escape: the menu stays shut until it is gone. */
  dismissed: number | null;
}

const closed: SlashState = { active: false, from: 0, to: 0, query: '', index: 0, items: [], dismissed: null };
export const slashKey = new PluginKey<SlashState>('rt-slash');

type Meta = { move: number } | { close: true } | { pick: number };

/** The "/query" just before the cursor, if any. */
export function slashMatch(state: EditorState): { from: number; to: number; query: string } | null {
  const sel = state.selection;
  if (!sel.empty || !(sel instanceof TextSelection)) return null;
  const $c = sel.$from;
  if (!$c.parent.isTextblock || $c.parent.type.spec.code) return null;
  const before = $c.parent.textBetween(Math.max(0, $c.parentOffset - 40), $c.parentOffset, undefined, '￼');
  const m = /(?:^|\s)\/([\p{L}\p{N}]*(?: [\p{L}\p{N}]+)?)$/u.exec(before);
  if (!m) return null;
  return { from: $c.pos - m[1]!.length - 1, to: $c.pos, query: m[1]! };
}

function apply(tr: Transaction, prev: SlashState, state: EditorState): SlashState {
  const meta = tr.getMeta(slashKey) as Meta | undefined;
  const dismissed = prev.dismissed === null ? null : tr.mapping.mapResult(prev.dismissed).deleted ? null : tr.mapping.map(prev.dismissed);
  const m = slashMatch(state);
  if (meta && 'close' in meta) return { ...closed, dismissed: m ? m.from : null };
  if (!m || m.from === dismissed) return { ...closed, dismissed: m ? dismissed : null };
  const wasOpen = prev.active && tr.mapping.map(prev.from) === m.from;
  // It opens only when the "/" was just typed; moving the cursor next to an old one does not.
  if (!wasOpen && !(tr.docChanged && m.query === '')) return { ...closed, dismissed };
  const items = filterSlash(m.query);
  // Two words with nothing matching: they are writing, not looking for a block.
  if (!items.length && /\s/.test(m.query)) return { ...closed, dismissed: m.from };
  let index = wasOpen && prev.query === m.query ? prev.index : 0;
  if (meta && 'move' in meta) index = (index + meta.move + items.length) % Math.max(items.length, 1);
  if (meta && 'pick' in meta) index = meta.pick;
  return { active: true, from: m.from, to: m.to, query: m.query, index: Math.min(index, Math.max(items.length - 1, 0)), items, dismissed };
}

/** Remove the "/query" and run the item, as one undo step. */
export function runSlash(state: EditorState, dispatch: Dispatch, item: SlashItem): boolean {
  const s = slashKey.getState(state);
  if (!s?.active) return false;
  // "x /h1" at the end of a line also drops the space before the slash.
  const $f = state.doc.resolve(s.from);
  const atEnd = state.doc.resolve(s.to).parentOffset === $f.parent.content.size;
  const from = atEnd && $f.parentOffset > 0 && $f.parent.textBetween($f.parentOffset - 1, $f.parentOffset) === ' ' ? s.from - 1 : s.from;
  const tr = state.tr.delete(from, s.to).setMeta(slashKey, { close: true });
  const next = state.apply(tr);
  let out: Transaction | null = null;
  item.command(next, (t) => (out = t));
  if (!out) {
    dispatch(tr);
    return true;
  }
  // Fold the command's steps into the deleting transaction so undo restores the "/query".
  for (const step of (out as Transaction).steps) tr.step(step);
  const sel = (out as Transaction).selection;
  tr.setSelection(sel instanceof NodeSelection ? NodeSelection.create(tr.doc, sel.from) : TextSelection.create(tr.doc, sel.anchor, sel.head));
  dispatch(tr.scrollIntoView());
  return true;
}

export function slashPlugin(): Plugin<SlashState> {
  return new Plugin<SlashState>({
    key: slashKey,
    state: { init: () => closed, apply: (tr, prev, _old, state) => apply(tr, prev, state) },
    props: {
      handleKeyDown(view, event) {
        const s = slashKey.getState(view.state);
        if (!s?.active || event.isComposing) return false;
        const move = (d: number) => {
          view.dispatch(view.state.tr.setMeta(slashKey, { move: d }));
          return true;
        };
        switch (event.key) {
          case 'ArrowDown':
            return move(1);
          case 'ArrowUp':
            return move(-1);
          case 'Enter':
          case 'Tab': {
            const it = s.items[s.index];
            if (!it) {
              view.dispatch(view.state.tr.setMeta(slashKey, { close: true }));
              return false;
            }
            return runSlash(view.state, view.dispatch, it);
          }
          case 'Escape':
            view.dispatch(view.state.tr.setMeta(slashKey, { close: true }));
            return true;
        }
        return false;
      },
    },
  });
}

/** Pick the highlighted item without running it (mouse hover). */
export const pickMeta = (index: number): Meta => ({ pick: index });
