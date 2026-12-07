/**
 * Markdown shortcuts as you type: `# `, `## `, `### `, `- `, `1. `, `[] `, `> `, `---`, three
 * backticks, `**bold**`, `*italic*`, `` `code` `` and bare URLs. Each rule is a regexp over the
 * text before the cursor plus the character just typed, and a handler returning the change.
 */
import type { MarkType, NodeType } from 'prosemirror-model';
import { TextSelection, type EditorState, type Transaction } from 'prosemirror-state';
import { canJoin, findWrapping } from 'prosemirror-transform';
import { safeHref, schema } from './markdown';
import { insertDivider, toTask, type Dispatch } from './slash';

export interface Shortcut {
  match: RegExp;
  handler: (state: EditorState, match: RegExpMatchArray, start: number, end: number, text: string) => Transaction | null;
  /** Inline rules: not inside inline code. */
  inline?: boolean;
}

const n = schema.nodes;
const m = schema.marks;

/** Run a command on the state after `tr`, folding its steps into `tr`. */
function then(state: EditorState, tr: Transaction, command: (s: EditorState, d: Dispatch) => boolean): Transaction | null {
  let out: Transaction | null = null;
  if (!command(state.apply(tr), (t) => (out = t)) || !out) return null;
  const done = out as Transaction;
  for (const step of done.steps) tr.step(step);
  return tr.setSelection(TextSelection.create(tr.doc, done.selection.anchor, done.selection.head));
}

function wrapRule(match: RegExp, type: NodeType, attrs: (m: RegExpMatchArray) => Record<string, unknown> = () => ({})): Shortcut {
  return {
    match,
    handler: (state, mt, start, end) => {
      const tr = state.tr.delete(start, end);
      const range = tr.doc.resolve(start).blockRange();
      const wrapping = range && findWrapping(range, type, attrs(mt));
      if (!range || !wrapping) return null;
      tr.wrap(range, wrapping);
      // A list typed right under a list of the same kind continues it.
      const before = tr.doc.resolve(start - 1).nodeBefore;
      if (before && before.type === type && canJoin(tr.doc, start - 1) && type !== n.blockquote) tr.join(start - 1);
      return tr;
    },
  };
}

function blockRule(match: RegExp, type: NodeType, attrs: (m: RegExpMatchArray) => Record<string, unknown>): Shortcut {
  return {
    match,
    handler: (state, mt, start, end) => {
      const $s = state.doc.resolve(start);
      if (!$s.node(-1).canReplaceWith($s.index(-1), $s.indexAfter(-1), type)) return null;
      return state.tr.delete(start, end).setBlockType(start, start, type, attrs(mt));
    },
  };
}

/** `open` + text + `close`, where the last character of `close` is the one being typed. */
function markRule(match: RegExp, mark: MarkType, open: number, close: number): Shortcut {
  return {
    inline: true,
    match,
    handler: (state, mt, start, end) => {
      const inner = mt[1]!;
      const textStart = start + open;
      const textEnd = textStart + inner.length;
      if (textEnd + close - 1 !== end) return null;
      const tr = state.tr.delete(textEnd, end).delete(start, textStart);
      tr.addMark(start, start + inner.length, mark.create());
      tr.removeStoredMark(mark);
      return tr;
    },
  };
}

export const SHORTCUTS: Shortcut[] = [
  blockRule(/^(#{1,3})\s$/, n.heading!, (mt) => ({ level: mt[1]!.length })),
  {
    // `[] ` or `[x] `: a checklist item, also inside a bullet item.
    match: /^\[([ xX]?)\]\s$/,
    handler: (state, mt, start, end) => {
      const tr = then(state, state.tr.delete(start, end), toTask);
      if (tr && mt[1]!.toLowerCase() === 'x') {
        const $p = tr.doc.resolve(tr.selection.from);
        for (let d = $p.depth; d > 0; d--)
          if ($p.node(d).type === n.list_item) {
            tr.setNodeMarkup($p.before(d), undefined, { ...$p.node(d).attrs, checked: true });
            break;
          }
      }
      return tr;
    },
  },
  wrapRule(/^\s*([-+*])\s$/, n.bullet_list!, () => ({ tight: true })),
  wrapRule(/^(\d+)\.\s$/, n.ordered_list!, (mt) => ({ order: +mt[1]!, tight: true })),
  wrapRule(/^\s*>\s$/, n.blockquote!),
  blockRule(/^```$/, n.code_block!, () => ({ params: '' })),
  {
    match: /^---$/,
    handler: (state, _mt, start, end) => {
      const $s = state.doc.resolve(start);
      if ($s.parent.type !== n.paragraph || $s.parent.textContent !== '--') return null;
      return then(state, state.tr.delete(start, end), insertDivider);
    },
  },
  markRule(/(?<![*\w])\*\*([^*\s](?:[^*]*[^*\s])?)\*\*$/, m.strong!, 2, 2),
  markRule(/(?<![*\w])\*([^*\s](?:[^*]*[^*\s])?)\*$/, m.em!, 1, 1),
  markRule(/(?<![_\w])_([^_\s](?:[^_]*[^_\s])?)_$/, m.em!, 1, 1),
  markRule(/(?<!`)`([^`\s](?:[^`]*[^`\s])?)`$/, m.code!, 1, 1),
  {
    // A bare URL becomes a link when the space after it is typed.
    inline: true,
    match: /(?<=^|\s)((?:https?:\/\/|www\.)\S*[^\s.,;:!?)'"])(\s)$/,
    handler: (state, mt, start, end, text) => {
      const url = mt[1]!;
      const href = safeHref(url.startsWith('www.') ? `http://${url}` : url);
      if (!href || state.doc.rangeHasMark(start, end, m.link!)) return null;
      return state.tr.addMark(start, start + url.length, m.link!.create({ href })).insertText(text, end);
    },
  },
];

/** Whether a rule may fire at the cursor: never in a code block, inline rules not in code. */
export function shortcutAllowed(state: EditorState, rule: Shortcut, pos: number): boolean {
  const $p = state.doc.resolve(pos);
  if ($p.parent.type.spec.code) return false;
  return !(rule.inline && m.code!.isInSet($p.marks()));
}

/** Type `text` one character at a time, as the editor's input rules would (tests). */
export function typeInto(state: EditorState, text: string): EditorState {
  for (const ch of text) {
    const { from, to, $from } = state.selection;
    const before = $from.parent.textBetween(Math.max(0, $from.parentOffset - 500), $from.parentOffset, null, '￼') + ch;
    let tr: Transaction | null = null;
    for (const rule of SHORTCUTS) {
      if (!shortcutAllowed(state, rule, from)) continue;
      const mt = rule.match.exec(before);
      if (mt && (tr = rule.handler(state, mt, from - (mt[0].length - ch.length), to, ch))) break;
    }
    state = state.apply(tr ?? state.tr.insertText(ch, from, to));
  }
  return state;
}
