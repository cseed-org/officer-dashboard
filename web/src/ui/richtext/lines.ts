/**
 * The line handle: a grip in the margin beside the line under the pointer, or the line the
 * cursor is on. It opens a menu (add below, move, duplicate, delete, turn into) and drags the
 * line elsewhere. Alt+↑ and Alt+↓ move the line from the keyboard.
 *
 * A "line" is a block at the top level, or one item of a list there. An item dropped or moved
 * away from its list keeps its kind, in a list of its own; any other block passes a list whole.
 */
import { lift, setBlockType } from 'prosemirror-commands';
import { keymap } from 'prosemirror-keymap';
import type { Node } from 'prosemirror-model';
import { liftListItem } from 'prosemirror-schema-list';
import { EditorState, Plugin, PluginKey, TextSelection, type Command, type Transaction } from 'prosemirror-state';
import { canJoin } from 'prosemirror-transform';
import { Decoration, DecorationSet, type EditorView } from 'prosemirror-view';
import { schema } from './markdown';
import type { SlashItem } from './slash';

const n = schema.nodes;
const isList = (node: Node) => node.type === n.bullet_list || node.type === n.ordered_list;

interface Line {
  pos: number;
  node: Node;
  /** The list it is an item of, and where that list starts. */
  list: Node | null;
  top: number;
}

/** Every line of the document, in order. */
function linesOf(doc: Node): Line[] {
  const out: Line[] = [];
  doc.forEach((node, pos) => {
    if (isList(node)) node.forEach((item, at) => out.push({ pos: pos + 1 + at, node: item, list: node, top: pos }));
    else out.push({ pos, node, list: null, top: pos });
  });
  return out;
}

/** The line holding a document position. */
function lineAt(doc: Node, pos: number): number {
  const lines = linesOf(doc);
  let found = 0;
  lines.forEach((l, i) => {
    if (l.pos <= pos) found = i;
  });
  return found;
}
export const lineCount = (doc: Node) => linesOf(doc).length;

/** Whether line `k` can go into the gap before line `gap` (one past the last is the end). */
function fits(lines: Line[], k: number, gap: number): boolean {
  if (gap < 0 || gap > lines.length) return false;
  const line = lines[k]!;
  const before = lines[gap - 1];
  const after = lines[gap];
  // Between two items of one list only an item of the same kind of list fits.
  if (before?.list && after?.list && before.top === after.top) return !!line.list && line.list.type === after.list.type;
  return true;
}

/** Move line `k` to the gap before line `gap`, keeping the cursor in it; null when it changes nothing. */
export function moveLine(state: EditorState, k: number, gap: number): Transaction | null {
  const lines = linesOf(state.doc);
  const line = lines[k];
  if (!line || gap === k || gap === k + 1 || !fits(lines, k, gap)) return null;
  const alone = !line.list || line.list.childCount === 1;
  const before = lines[gap - 1];
  const after = lines[gap];
  const kin = (l?: Line) => !!l?.list && l.list.type === line.list?.type;
  let at: number;
  let node: Node = line.node;
  if (kin(after)) at = after!.pos;
  else if (kin(before)) at = before!.pos + before!.node.nodeSize;
  else {
    at = after ? after.top : state.doc.content.size;
    if (line.list) node = line.list.type.create(line.list.attrs, line.node);
  }
  const from = alone ? line.top : line.pos;
  const to = from + (alone ? (line.list ?? line.node).nodeSize : line.node.nodeSize);
  const caret = state.selection.from - line.pos;
  const tr = state.tr.insert(at, node);
  tr.delete(tr.mapping.map(from, 1), tr.mapping.map(to, -1));
  // The caret goes with the line: same offset inside it.
  const landed = (at > from ? tr.mapping.maps[1]!.map(at) : at) + (node === line.node ? 0 : 1);
  const inside = Math.max(1, Math.min(caret, line.node.nodeSize - 1));
  tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(landed + inside, tr.doc.content.size))));
  return tr.scrollIntoView();
}

/** One place up or down: the nearest gap that fits. */
export function stepLine(state: EditorState, k: number, dir: -1 | 1): Transaction | null {
  const count = lineCount(state.doc);
  for (let gap = dir < 0 ? k - 1 : k + 2; gap >= 0 && gap <= count; gap += dir) {
    const tr = moveLine(state, k, gap);
    if (tr) return tr;
  }
  return null;
}

/** A new line below, a list item in a list, with the "/" menu open. */
export function addLine(state: EditorState, k: number): Transaction {
  const { pos, node, list } = linesOf(state.doc)[k]!;
  const at = pos + node.nodeSize;
  const text = n.paragraph!.create(null, schema.text('/'));
  const tr = state.tr.insert(at, list ? n.list_item!.create({ checked: node.attrs.checked === null ? null : false }, text) : text);
  return tr.setSelection(TextSelection.create(tr.doc, at + (list ? 3 : 2))).scrollIntoView();
}

export function duplicateLine(state: EditorState, k: number): Transaction {
  const { pos, node } = linesOf(state.doc)[k]!;
  const at = pos + node.nodeSize;
  const tr = state.tr.insert(at, node.copy(node.content));
  return tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(at + 1, tr.doc.content.size)))).scrollIntoView();
}

export function deleteLine(state: EditorState, k: number): Transaction {
  const line = linesOf(state.doc)[k]!;
  const alone = !!line.list && line.list.childCount === 1;
  const from = alone ? line.top : line.pos;
  const node = alone ? line.list! : line.node;
  const tr = state.tr;
  if (state.doc.childCount === 1 && from === 0) tr.replaceWith(0, state.doc.content.size, n.paragraph!.create());
  else tr.delete(from, from + node.nodeSize);
  return tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(from, tr.doc.content.size)), from ? -1 : 1)).scrollIntoView();
}

/** The "Turn into" item that names what a line already is. */
function kindOf({ node, list }: Line): string {
  if (list) return list.type === n.ordered_list ? 'numbered' : node.attrs.checked === null ? 'bullet' : 'todo';
  if (node.type === n.heading) return `h${node.attrs.level}`;
  if (node.type === n.blockquote) return 'quote';
  if (node.type === n.code_block) return 'code';
  return node.type === n.horizontal_rule ? 'divider' : 'text';
}

/** Back to a plain paragraph first, then into the new kind, as one undo step; null when it is that kind already. */
export function turnLine(state: EditorState, k: number, item: SlashItem): Transaction | null {
  const line = linesOf(state.doc)[k]!;
  if (kindOf(line) === item.id) return null;
  const { pos, node } = line;
  const tr = state.tr;
  // A divider has no text to keep: it becomes an empty line.
  if (node.isLeaf) tr.replaceWith(pos, pos + node.nodeSize, n.paragraph!.create());
  tr.setSelection(TextSelection.near(tr.doc.resolve(pos + 1)));
  let now = EditorState.create({ doc: tr.doc, selection: tr.selection });
  const run = (command: Command) => {
    let out: Transaction | null = null;
    if (!command(now, (t) => (out = t)) || !out) return false;
    const done = out as Transaction;
    for (const step of done.steps) tr.step(step);
    tr.setSelection(TextSelection.create(tr.doc, done.selection.anchor, done.selection.head));
    now = EditorState.create({ doc: tr.doc, selection: tr.selection });
    return true;
  };
  const inList = () => {
    const { $from } = now.selection;
    for (let d = $from.depth; d > 0; d--) if ($from.node(d).type === n.list_item) return true;
    return false;
  };
  for (let i = 0; i < 12 && inList() && run(liftListItem(n.list_item!)); i++);
  for (let i = 0; i < 12 && now.selection.$from.depth > 1 && run(lift); i++);
  if (now.selection.$from.parent.type !== n.paragraph) run(setBlockType(n.paragraph!));
  if (item.id !== 'text') run(item.command);
  // A new item beside a list of the same kind joins it.
  const { $from } = tr.selection;
  if ($from.depth > 0 && isList($from.node(1))) {
    const kind = $from.node(1).type;
    const end = $from.after(1);
    const start = $from.before(1);
    if (tr.doc.resolve(end).nodeAfter?.type === kind && canJoin(tr.doc, end)) tr.join(end);
    if (tr.doc.resolve(start).nodeBefore?.type === kind && canJoin(tr.doc, start)) tr.join(start);
  }
  return tr.scrollIntoView();
}

const GRIP =
  '<svg class="icon" viewBox="0 0 24 24" width="15" height="15" fill="currentColor" aria-hidden="true">' +
  [6, 12, 18].map((y) => `<circle cx="9" cy="${y}" r="1.6"/><circle cx="15" cy="${y}" r="1.6"/>`).join('') +
  '</svg>';
const dragKey = new PluginKey<number | null>('rt-line-drag');

/** Where the menu opens: the handle, and the line it belongs to. */
export interface LineTarget {
  line: number;
  handle: HTMLButtonElement;
}

export function lineKeys() {
  const step = (dir: -1 | 1): Command => (state, dispatch) => {
    const tr = stepLine(state, lineAt(state.doc, state.selection.from), dir);
    if (tr) dispatch?.(tr);
    return true;
  };
  return keymap({ 'Alt-ArrowUp': step(-1), 'Alt-ArrowDown': step(1) });
}

export function lineHandle(onMenu: (target: LineTarget) => void) {
  return new Plugin<number | null>({
    key: dragKey,
    // The line being dragged is drawn faded.
    state: { init: () => null, apply: (tr, was) => (tr.getMeta(dragKey) === undefined ? was : (tr.getMeta(dragKey) as number | null)) },
    props: {
      decorations(state) {
        const k = dragKey.getState(state);
        const line = k === null || k === undefined ? undefined : linesOf(state.doc)[k];
        return line ? DecorationSet.create(state.doc, [Decoration.node(line.pos, line.pos + line.node.nodeSize, { class: 'is-dragging' })]) : null;
      },
    },
    view: (view) => new Handle(view, onMenu),
  });
}

class Handle {
  private grip = document.createElement('button');
  private wrap: HTMLElement;
  private line = 0;
  private hovering = false;
  private stop: (() => void) | null = null;

  constructor(
    private view: EditorView,
    onMenu: (target: LineTarget) => void,
  ) {
    this.wrap = view.dom.parentElement!;
    const grip = this.grip;
    grip.type = 'button';
    grip.className = 'rt-line';
    grip.setAttribute('aria-label', 'Line options');
    grip.setAttribute('aria-haspopup', 'menu');
    grip.title = 'Drag to move, click for options';
    grip.innerHTML = GRIP;
    this.wrap.append(grip);
    this.wrap.addEventListener('mousemove', this.hover);
    this.wrap.addEventListener('mouseleave', this.unhover);
    grip.addEventListener('pointerdown', this.press);
    // Reached with Tab: it belongs to the line the cursor is on.
    grip.addEventListener('focus', () => {
      if (!this.hovering) this.follow();
    });
    grip.addEventListener('click', () => {
      if (view.editable) onMenu({ line: this.line, handle: grip });
    });
    this.follow();
  }

  update() {
    this.grip.hidden = !this.view.editable;
    this.wrap.classList.toggle('has-caret', this.view.hasFocus());
    if (!this.hovering && this.grip.getAttribute('aria-expanded') !== 'true' && !this.stop) this.follow();
    else this.place();
  }

  destroy() {
    this.stop?.();
    this.wrap.removeEventListener('mousemove', this.hover);
    this.wrap.removeEventListener('mouseleave', this.unhover);
    this.grip.remove();
  }

  private lineDom(i: number): HTMLElement | null {
    const line = linesOf(this.view.state.doc)[i];
    const dom = line && this.view.nodeDOM(line.pos);
    return dom instanceof HTMLElement ? dom : null;
  }

  private follow() {
    this.line = lineAt(this.view.state.doc, this.view.state.selection.from);
    this.place();
  }

  /** Level with the line's first row of text. */
  private place() {
    const dom = this.lineDom(this.line);
    if (!dom) return;
    const r = dom.getBoundingClientRect();
    const row = parseFloat(getComputedStyle(dom).lineHeight) || 21;
    this.grip.style.top = `${r.top - this.wrap.getBoundingClientRect().top + (Math.min(row, r.height || row) - 21) / 2}px`;
  }

  private hover = (e: MouseEvent) => {
    if (!this.view.editable || this.stop || this.grip.getAttribute('aria-expanded') === 'true' || this.grip.contains(e.target as globalThis.Node)) return;
    const count = lineCount(this.view.state.doc);
    for (let i = count - 1; i >= 0; i--) {
      const r = this.lineDom(i)?.getBoundingClientRect();
      if (!r || (e.clientY < r.top - 3 && i > 0)) continue;
      this.line = i;
      break;
    }
    this.hovering = true;
    this.wrap.classList.add('is-hovering');
    this.place();
  };
  private unhover = () => {
    this.hovering = false;
    this.wrap.classList.remove('is-hovering');
  };

  private press = (down: PointerEvent) => {
    const { grip, view, wrap } = this;
    if (down.button !== 0 || !view.editable) return;
    const k = this.line;
    const lines = linesOf(view.state.doc);
    let gap: number | null = null;
    let ghost: HTMLElement | null = null;
    let rule: HTMLElement | null = null;
    let frame = 0;
    let y = down.clientY;
    let scroller: HTMLElement | null = wrap.parentElement;
    while (scroller && !/auto|scroll/.test(getComputedStyle(scroller).overflowY)) scroller = scroller.parentElement;

    /** The gaps a line can drop into, and their heights on screen now. */
    const aim = () => {
      const top = wrap.getBoundingClientRect().top;
      let best: { gap: number; y: number } | null = null;
      for (let g = 0; g <= lines.length; g++) {
        if (!fits(lines, k, g)) continue;
        const above = this.lineDom(g - 1)?.getBoundingClientRect();
        const below = this.lineDom(g)?.getBoundingClientRect();
        const at = above && below ? (above.bottom + below.top) / 2 : (below?.top ?? above?.bottom ?? 0);
        if (!best || Math.abs(at - y) < Math.abs(best.y - y)) best = { gap: g, y: at };
      }
      gap = best?.gap ?? null;
      if (rule && best) rule.style.top = `${best.y - top}px`;
    };
    const scroll = () => {
      frame = requestAnimationFrame(scroll);
      if (!scroller) return;
      const r = scroller.getBoundingClientRect();
      const by = y < r.top + 32 ? -8 : y > r.bottom - 32 ? 8 : 0;
      if (by) {
        scroller.scrollTop += by;
        aim();
      }
    };
    const start = () => {
      ghost = document.createElement('div');
      ghost.className = 'rt-ghost';
      ghost.textContent = lines[k]!.node.textContent || 'Empty line';
      rule = document.createElement('div');
      rule.className = 'rt-drop';
      // Inside the dialog, not <body>: a modal dialog covers everything outside it.
      (wrap.closest('dialog') ?? document.body).append(ghost);
      wrap.append(rule);
      wrap.classList.add('is-moving');
      view.dispatch(view.state.tr.setMeta(dragKey, k).setMeta('addToHistory', false));
      frame = requestAnimationFrame(scroll);
    };
    const move = (e: PointerEvent) => {
      y = e.clientY;
      if (!ghost && Math.hypot(e.clientX - down.clientX, e.clientY - down.clientY) < 4) return;
      if (!ghost) start();
      ghost!.style.transform = `translate(${e.clientX + 12}px, ${e.clientY + 8}px)`;
      aim();
    };
    const finish = (drop: boolean) => {
      this.stop?.();
      if (!ghost) return;
      // The click that follows a drag is not a request for the menu.
      const swallow = (e: Event) => e.stopImmediatePropagation();
      grip.addEventListener('click', swallow, { capture: true, once: true });
      setTimeout(() => grip.removeEventListener('click', swallow, true));
      view.dispatch(view.state.tr.setMeta(dragKey, null).setMeta('addToHistory', false));
      // Someone else's typing may have added or removed lines meanwhile: then it stays put.
      const tr = drop && gap !== null && lineCount(view.state.doc) === lines.length ? moveLine(view.state, k, gap) : null;
      if (tr) view.dispatch(tr);
      view.focus();
    };
    const up = () => finish(true);
    const cancel = () => finish(false);
    const key = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      finish(false);
    };
    grip.setPointerCapture(down.pointerId);
    grip.addEventListener('pointermove', move);
    grip.addEventListener('pointerup', up);
    grip.addEventListener('pointercancel', cancel);
    document.addEventListener('keydown', key, true);
    this.stop = () => {
      this.stop = null;
      cancelAnimationFrame(frame);
      ghost?.remove();
      rule?.remove();
      wrap.classList.remove('is-moving');
      grip.removeEventListener('pointermove', move);
      grip.removeEventListener('pointerup', up);
      grip.removeEventListener('pointercancel', cancel);
      document.removeEventListener('keydown', key, true);
    };
  };
}
