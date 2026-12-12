/**
 * The editor core (loaded lazily by <RichText>): a ProseMirror view over the rich text schema,
 * with Markdown shortcuts, the slash menu, Markdown paste, checklist boxes and hover handles.
 */
import { baseKeymap, chainCommands, exitCode, joinBackward, lift, setBlockType, toggleMark } from 'prosemirror-commands';
import { history, redo, undo } from 'prosemirror-history';
import { InputRule, inputRules, undoInputRule } from 'prosemirror-inputrules';
import { keymap } from 'prosemirror-keymap';
import { Fragment, Slice, type Node } from 'prosemirror-model';
import { liftListItem, sinkListItem, splitListItem } from 'prosemirror-schema-list';
import { EditorState, NodeSelection, Plugin, TextSelection, type Command } from 'prosemirror-state';
import { Decoration, DecorationSet, EditorView, type NodeView } from 'prosemirror-view';
import { isEmptyDoc, parseMarkdown, safeHref, schema, toMarkdown } from './markdown';
import { deleteLine, duplicateLine, lineCount, lineHandle, lineKeys, stepLine, turnLine, type LineTarget } from './lines';
import { SHORTCUTS } from './shortcuts';
import { runSlash, SLASH_ITEMS, slashKey, slashPlugin, type SlashItem, type SlashState } from './slash';

export { pickMeta, slashKey } from './slash';
export type { SlashItem, SlashState } from './slash';
export type { LineTarget } from './lines';

const n = schema.nodes;
const m = schema.marks;

export interface EditorOptions {
  value: string;
  placeholder: string;
  attributes: Record<string, string>;
  editable: boolean;
  /** The stored Markdown's limit: input that would pass it is refused, as a textarea's maxLength. */
  maxLength?: number | undefined;
  onChange: (markdown: string) => void;
  /** Every state change (the slash menu follows it). */
  onState: (view: EditorView) => void;
  onFocus: (focused: boolean) => void;
  /** The tidy line handle (lines.ts) in place of the drag-only one: called to open its menu. */
  onLineMenu?: ((target: LineTarget) => void) | undefined;
}

export interface RichEditor {
  view: EditorView;
  setValue(markdown: string): void;
  setEditable(editable: boolean): void;
  setAttributes(attrs: Record<string, string>): void;
  runSlash(item: SlashItem): void;
  slash(): SlashState | undefined;
  /** What the handle's menu can do with a line, and doing it. */
  line(k: number): { up: boolean; down: boolean; kinds: SlashItem[] };
  runLine(k: number, what: 'up' | 'down' | 'duplicate' | 'delete' | SlashItem): void;
  focus(): void;
  destroy(): void;
}

/**
 * Refuses an edit that would take the stored Markdown past `max` characters, as a textarea's
 * maxLength refuses input. An edit that shortens it, or keeps it as long, always goes through,
 * and loading a longer value (setValue) is not an edit.
 */
export function lengthCap(max: number) {
  return new Plugin({
    filterTransaction: (tr, state) => {
      if (!tr.docChanged) return true;
      const len = toMarkdown(tr.doc).length;
      return len <= max || len <= toMarkdown(state.doc).length;
    },
  });
}

/** Inside a list item: Enter continues the list (a checklist item continues unchecked). */
const enterInList: Command = (state, dispatch) => {
  const { $from } = state.selection;
  for (let d = $from.depth; d > 0; d--)
    if ($from.node(d).type === n.list_item) {
      const checked = $from.node(d).attrs.checked;
      return splitListItem(n.list_item!, checked === null ? undefined : { checked: false })(state, dispatch);
    }
  return false;
};

/** Backspace at the start of a heading, code block, quote or list item turns it back into text. */
const backToText: Command = (state, dispatch) => {
  const { $from, empty } = state.selection;
  if (!empty || $from.parentOffset !== 0) return false;
  const parent = $from.parent;
  if (parent.type === n.heading || parent.type === n.code_block) return setBlockType(n.paragraph!)(state, dispatch);
  for (let d = $from.depth - 1; d > 0; d--) {
    const node = $from.node(d);
    if ($from.index(d) !== 0) return false;
    if (node.type === n.list_item) return liftListItem(n.list_item!)(state, dispatch);
    if (node.type === n.blockquote) return lift(state, dispatch);
  }
  return false;
};

/** Mod-Enter: tick or untick the checklist item at the cursor. */
const toggleTask: Command = (state, dispatch) => {
  const { $from } = state.selection;
  for (let d = $from.depth; d > 0; d--) {
    const node = $from.node(d);
    if (node.type === n.list_item && node.attrs.checked !== null) {
      dispatch?.(state.tr.setNodeMarkup($from.before(d), undefined, { ...node.attrs, checked: !node.attrs.checked }));
      return true;
    }
  }
  return false;
};

/** Mod-K: link the selection (an empty URL removes the link). */
const promptLink: Command = (state, dispatch) => {
  const { from, to, empty } = state.selection;
  if (empty) return false;
  if (!dispatch) return true;
  const current = state.doc.rangeHasMark(from, to, m.link!);
  const raw = window.prompt(current ? 'Link URL (leave empty to remove the link)' : 'Link URL', 'https://');
  if (raw === null) return true;
  const href = raw.trim() ? safeHref(/^[\w-]+(\.[\w-]+)+/.test(raw.trim()) ? `https://${raw.trim()}` : raw.trim()) : null;
  const tr = state.tr.removeMark(from, to, m.link!);
  if (href) tr.addMark(from, to, m.link!.create({ href }));
  dispatch(tr);
  return true;
};

function keys() {
  const hardBreak = chainCommands(exitCode, (state, dispatch) => {
    dispatch?.(state.tr.replaceSelectionWith(n.hard_break!.create()).scrollIntoView());
    return true;
  });
  return keymap({
    'Mod-z': undo,
    'Shift-Mod-z': redo,
    'Mod-y': redo,
    Backspace: chainCommands(undoInputRule, backToText, joinBackward),
    Enter: enterInList,
    'Shift-Enter': hardBreak,
    'Mod-Enter': toggleTask,
    // Tab nests list items; outside a list it leaves the editor, as in any form field.
    Tab: sinkListItem(n.list_item!),
    'Shift-Tab': liftListItem(n.list_item!),
    'Mod-b': toggleMark(m.strong!),
    'Mod-i': toggleMark(m.em!),
    'Mod-e': toggleMark(m.code!),
    'Mod-k': promptLink,
  });
}

/** Checklist items get a real checkbox; ordinary items are plain <li>s. */
class ItemView implements NodeView {
  dom: HTMLLIElement;
  contentDOM: HTMLElement;
  box: HTMLInputElement | null = null;
  constructor(
    private node: Node,
    view: EditorView,
    getPos: () => number | undefined,
  ) {
    this.dom = document.createElement('li');
    if (node.attrs.checked === null) {
      this.contentDOM = this.dom;
      return;
    }
    this.dom.className = 'rt-task';
    const box = (this.box = document.createElement('input'));
    box.type = 'checkbox';
    box.className = 'rt-check';
    box.contentEditable = 'false';
    // Read-only or disabled: the box shows its state but cannot be focused or toggled.
    box.disabled = !view.editable;
    box.addEventListener('mousedown', (e) => e.preventDefault());
    box.addEventListener('click', (e) => {
      e.preventDefault();
      const pos = getPos();
      if (pos === undefined || !view.editable) return;
      view.dispatch(view.state.tr.setNodeMarkup(pos, undefined, { ...this.node.attrs, checked: !this.node.attrs.checked }));
    });
    this.contentDOM = document.createElement('div');
    this.dom.append(box, this.contentDOM);
    this.sync();
  }
  private sync() {
    if (!this.box) return;
    const done = !!this.node.attrs.checked;
    this.box.checked = done;
    this.box.setAttribute('aria-label', done ? 'Done' : 'Not done');
    this.dom.dataset.checked = String(done);
  }
  update(node: Node) {
    if (node.type !== this.node.type || (node.attrs.checked === null) !== (this.node.attrs.checked === null)) return false;
    this.node = node;
    this.sync();
    return true;
  }
  stopEvent(e: Event) {
    return e.target === this.box;
  }
  ignoreMutation(mu: MutationRecord | { type: 'selection'; target: globalThis.Node }) {
    return mu.target === this.box || (mu.type === 'attributes' && mu.target === this.dom);
  }
}

function placeholder(text: string) {
  return new Plugin({
    props: {
      decorations: (state) => {
        if (!isEmptyDoc(state.doc)) return null;
        return DecorationSet.create(state.doc, [Decoration.node(0, state.doc.firstChild!.nodeSize, { class: 'rt-placeholder', 'data-placeholder': text })]);
      },
    },
  });
}

const MARKDOWNISH = /^(#{1,6}\s|\s*[-*+]\s|\s*\d+[.)]\s|>\s|```|---\s*$|\s*[-*+] \[[ xX]\]\s)|\*\*[^*\n]+\*\*|\[[^\]\n]+\]\([^)\s]+\)|`[^`\n]+`/m;

/**
 * Notes have no tables: each row of a pasted one becomes a line, with a bar between its cells. A
 * row of one cell only lays out a page, so what it holds stays as it is.
 */
function tablesToLines(html: string): string {
  if (!/<table/i.test(html)) return html;
  const doc = new DOMParser().parseFromString(html, 'text/html');
  // The innermost first.
  for (const table of [...doc.querySelectorAll('table')].reverse()) {
    const lines = [...table.rows].flatMap((row) => {
      if (row.cells.length === 1) return [...row.cells[0]!.childNodes];
      const line = doc.createElement('p');
      for (const cell of row.cells) {
        for (const el of [...cell.querySelectorAll('p, div, br')].reverse()) el.replaceWith(...el.childNodes, ' ');
        if (line.hasChildNodes()) line.append(' | ');
        line.append(...cell.childNodes);
      }
      return line.textContent!.trim() ? [line] : [];
    });
    table.replaceWith(...lines);
  }
  return doc.body.innerHTML;
}

/** Pasting: Markdown text is formatted; a URL pasted over a selection links it. */
function paste() {
  return new Plugin({
    props: {
      transformPastedHTML: tablesToLines,
      handlePaste(view, event) {
        const data = event.clipboardData;
        const text = data?.getData('text/plain') ?? '';
        const html = data?.getData('text/html') ?? '';
        if (!text || html.includes('data-pm-slice')) return false;
        const { state } = view;
        if (state.selection.$from.parent.type.spec.code) return false;
        const url = text.trim();
        if (!state.selection.empty && !/\s/.test(url) && safeHref(url)) {
          view.dispatch(state.tr.addMark(state.selection.from, state.selection.to, m.link!.create({ href: safeHref(url) })));
          return true;
        }
        // Rich HTML that isn't Markdown source keeps ProseMirror's own (schema-filtered) paste.
        if (html && !MARKDOWNISH.test(text)) return false;
        const doc = parseMarkdown(text);
        const only = doc.childCount === 1 ? doc.firstChild! : null;
        const slice = only?.type === n.paragraph ? new Slice(only.content, 0, 0) : Slice.maxOpen(doc.content);
        view.dispatch(state.tr.replaceSelection(slice).scrollIntoView());
        return true;
      },
      // Copying out of the editor gives Markdown as the plain text.
      clipboardTextSerializer(slice) {
        try {
          const content = slice.content.firstChild?.isInline ? Fragment.from(n.paragraph!.create(null, slice.content)) : slice.content;
          return toMarkdown(n.doc!.createChecked(null, content));
        } catch {
          return slice.content.textBetween(0, slice.content.size, '\n\n');
        }
      },
    },
  });
}

/** The hover handle: drag it to move the block; click it to add a block below with the menu. */
function handles() {
  return new Plugin({
    view(view) {
      const wrap = view.dom.parentElement!;
      const bar = document.createElement('div');
      bar.className = 'rt-handle';
      bar.setAttribute('aria-hidden', 'true');
      // A span, not a button: a field's wrapping <label> would label (and click) a button.
      const grip = document.createElement('span');
      grip.className = 'rt-grip';
      grip.title = 'Drag to move · click to add a block below';
      grip.textContent = '⠿';
      grip.draggable = true;
      bar.append(grip);
      wrap.appendChild(bar);
      let blockPos: number | null = null;

      const place = (e: MouseEvent) => {
        if (!view.editable) return;
        const box = view.dom.getBoundingClientRect();
        const hit = view.posAtCoords({ left: box.left + 8, top: e.clientY });
        if (!hit) return;
        const $p = view.state.doc.resolve(hit.inside >= 0 ? hit.inside : hit.pos);
        const pos = $p.depth ? $p.before(1) : hit.inside >= 0 ? hit.inside : null;
        if (pos === null) return;
        const dom = view.nodeDOM(pos) as HTMLElement | null;
        if (!dom || dom.nodeType !== 1) return;
        blockPos = pos;
        const r = dom.getBoundingClientRect();
        const w = wrap.getBoundingClientRect();
        const line = parseFloat(getComputedStyle(dom).lineHeight) || 21;
        bar.style.top = `${r.top - w.top + Math.max(0, (Math.min(line, r.height) - 24) / 2)}px`;
        bar.classList.add('is-on');
      };
      const hide = (e: MouseEvent) => {
        if (!wrap.contains(e.relatedTarget as globalThis.Node)) bar.classList.remove('is-on');
      };
      wrap.addEventListener('mousemove', place);
      wrap.addEventListener('mouseleave', hide);
      grip.addEventListener('click', () => {
        if (blockPos === null) return;
        const node = view.state.doc.nodeAt(blockPos);
        if (!node) return;
        const at = blockPos + node.nodeSize;
        const tr = view.state.tr.insert(at, n.paragraph!.create(null, schema.text('/')));
        tr.setSelection(TextSelection.create(tr.doc, at + 2));
        view.dispatch(tr.scrollIntoView());
        view.focus();
      });
      grip.addEventListener('dragstart', (e) => {
        if (blockPos === null || !e.dataTransfer) return;
        const sel = NodeSelection.create(view.state.doc, blockPos);
        view.dispatch(view.state.tr.setSelection(sel));
        const slice = sel.content();
        e.dataTransfer.clearData();
        e.dataTransfer.setData('text/plain', toMarkdown(n.doc!.create(null, slice.content)));
        e.dataTransfer.effectAllowed = 'move';
        const dom = view.nodeDOM(blockPos) as HTMLElement | null;
        if (dom) e.dataTransfer.setDragImage(dom, 0, 0);
        // ProseMirror moves the dragged slice on drop.
        (view as unknown as { dragging: unknown }).dragging = { slice, move: true, node: sel };
      });
      return {
        destroy() {
          wrap.removeEventListener('mousemove', place);
          wrap.removeEventListener('mouseleave', hide);
          bar.remove();
        },
      };
    },
  });
}

export function createEditor(mount: HTMLElement, o: EditorOptions): RichEditor {
  let last = o.value;
  let editable = o.editable;
  const plugins = [
    ...(o.maxLength ? [lengthCap(o.maxLength)] : []),
    slashPlugin(),
    inputRules({ rules: SHORTCUTS.map((r) => new InputRule(r.match, r.handler, { inCodeMark: !r.inline })) }),
    ...(o.onLineMenu ? [lineKeys()] : []),
    keys(),
    keymap(baseKeymap),
    history(),
    paste(),
    placeholder(o.placeholder),
    o.onLineMenu ? lineHandle(o.onLineMenu) : handles(),
  ];
  const stateFor = (md: string) => EditorState.create({ doc: parseMarkdown(md), plugins });
  const view = new EditorView(mount, {
    state: stateFor(o.value),
    attributes: () => ({ ...o.attributes, class: 'rt-doc', role: 'textbox', 'aria-multiline': 'true' }),
    editable: () => editable,
    nodeViews: { list_item: (node, v, getPos) => new ItemView(node, v, getPos) },
    dispatchTransaction(tr) {
      const next = view.state.apply(tr);
      view.updateState(next);
      if (tr.docChanged) {
        last = toMarkdown(next.doc);
        o.onChange(last);
      }
      o.onState(view);
    },
    handleDOMEvents: {
      focus: () => (o.onFocus(true), false),
      blur: () => (o.onFocus(false), false),
    },
  });
  return {
    view,
    setValue(md) {
      if (md === last) return;
      last = md;
      view.updateState(stateFor(md));
      o.onState(view);
    },
    setEditable(on) {
      editable = on;
      view.setProps({});
      view.dom.querySelectorAll<HTMLInputElement>('input.rt-check').forEach((b) => (b.disabled = !on));
    },
    setAttributes(attrs) {
      o.attributes = attrs;
      view.setProps({});
    },
    runSlash: (item) => {
      runSlash(view.state, view.dispatch, item);
      view.focus();
    },
    slash: () => slashKey.getState(view.state),
    line: (k) => ({
      up: k < lineCount(view.state.doc) && !!stepLine(view.state, k, -1),
      down: k < lineCount(view.state.doc) && !!stepLine(view.state, k, 1),
      kinds: SLASH_ITEMS.filter((it) => it.id !== 'divider'),
    }),
    runLine(k, what) {
      const { state } = view;
      if (k >= lineCount(state.doc)) return;
      const tr = what === 'up' ? stepLine(state, k, -1) : what === 'down' ? stepLine(state, k, 1) : what === 'duplicate' ? duplicateLine(state, k) : what === 'delete' ? deleteLine(state, k) : turnLine(state, k, what);
      if (tr) view.dispatch(tr);
      view.focus();
    },
    focus: () => view.focus(),
    destroy: () => view.destroy(),
  };
}
