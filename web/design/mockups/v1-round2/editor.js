/* Menus and the notes editor used by versions 1 to 3. Text looks like the app's own rich text; the drag handle is new. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
/* The app's own icon paths (web/src/ui/components/Icon.tsx). */
const PATHS = {
  plus: 'M12 5v14M5 12h14', close: 'M6 6l12 12M18 6 6 18', check: 'M20 6 9 17l-5-5', search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM21 21l-4.300-4.300', chevronDown: 'M5 9l7 7 7-7', chevronRight: 'M9 5l7 7-7 7',
  calendar: 'M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v13a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2zM4 10h16M8 2v4M16 2v4', pin: 'M12 21s7-6.200 7-11a7 7 0 1 0-14 0c0 4.800 7 11 7 11zM12 12a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5z',
  user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0', users: 'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM2 21a7 7 0 0 1 14 0M16 3.500a4 4 0 0 1 0 7.500M18 14a6 6 0 0 1 4 7', textLines: 'M4 6h16M4 12h16M4 18h10', wallet: 'M3 7a2 2 0 0 1 2-2h13v4M3 7v11a2 2 0 0 0 2 2h15V9H5a2 2 0 0 1-2-2zM16 14.500h.01',
  inbox: 'M3 13h5l1.500 3h5L16 13h5M5.500 5h13L21 13v6a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-6z', sliders: 'M4 7h10M18 7h2M4 17h2M10 17h10M14 5v4M6 15v4', trash: 'M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3', copy: 'M8 8h12v12H8zM4 16V4h12', upload: 'M12 16V4M7 9l5-5 5 5M4 20h16',
  'panel-right': 'M4 4h16v16H4zM14 4v16', center: 'M4 4h16v16H4zM8 8h8v8H8z', up: 'M12 19V5M6 11l6-6 6 6', down: 'M12 5v14M6 13l6 6 6-6',
  grip: 'M7.750 6a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0M13.750 6a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0M7.750 12a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0M13.750 12a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0M7.750 18a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0M13.750 18a1.250 1.250 0 1 0 2.500 0a1.250 1.250 0 1 0-2.500 0',
};
const icon = (n, size = 16) => `<svg class="icon" viewBox="0 0 24 24" width="${size}" height="${size}" fill="${n === 'grip' ? 'currentColor' : 'none'}" stroke="${n === 'grip' ? 'none' : 'currentColor'}" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${PATHS[n]}"></path></svg>`;

/* ---------- Menus ---------- */
let pop = null;
const host = () => $('dialog[open].vdlg') || document.body;
function closePop(refocus = true) { if (!pop) return; const { el, anchor } = pop; pop = null; el.remove(); anchor.setAttribute('aria-expanded', 'false'); if (refocus) anchor.focus(); }
function openPop(anchor, html, { label, click, width, stay } = {}) {
  const again = pop?.anchor === anchor; closePop(false); if (again) { anchor.focus(); return; }
  const el = document.createElement('div'); el.className = 'vpop'; el.setAttribute('role', 'menu'); el.setAttribute('aria-label', label || 'Options'); el.innerHTML = html; if (width) el.style.width = width + 'px';
  host().append(el); const r = anchor.getBoundingClientRect(); const below = r.bottom + 4;
  el.style.left = Math.max(8, Math.min(r.left, innerWidth - el.offsetWidth - 8)) + 'px';
  el.style.top = (below + el.offsetHeight > innerHeight - 8 ? Math.max(8, r.top - el.offsetHeight - 4) : below) + 'px';
  anchor.setAttribute('aria-expanded', 'true'); pop = { el, anchor };
  el.addEventListener('click', (e) => { const b = e.target.closest('[data-v]'); if (!b) return; if (!stay) closePop(false); click(b.dataset.v, b); });
  el.addEventListener('keydown', (e) => {
    const it = $$('[role^=menuitem]', el); const i = it.indexOf(document.activeElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); it[(i + (e.key === 'ArrowDown' ? 1 : -1) + it.length) % it.length].focus(); }
    if (e.key === 'Escape' || e.key === 'Tab') { e.preventDefault(); e.stopPropagation(); closePop(); }
  });
  const f = $('[role=menuitemradio][aria-checked=true]', el) || $('[role^=menuitem]', el); f?.focus({ preventScroll: true }); f?.scrollIntoView({ block: 'nearest' });
}
const item = (v, label, { on, box, key } = {}) => `<button type="button" role="menuitem${on === undefined ? '' : box ? 'checkbox' : 'radio'}" ${on === undefined ? '' : `aria-checked="${on}"`} data-v="${esc(v)}">${label}${key ? `<kbd>${esc(key)}</kbd>` : ''}${on === undefined ? '' : `<span class="vtick">${icon('check', 14)}</span>`}</button>`;
document.addEventListener('pointerdown', (e) => { if (pop && !pop.el.contains(e.target) && !pop.anchor.contains(e.target)) closePop(false); });
addEventListener('resize', () => closePop(false));

/* ---------- Notes ---------- */
const TYPES = [['p', 'Text', ''], ['h2', 'Heading', '#'], ['h3', 'Small heading', '##'], ['ul', 'Bulleted list', '-'], ['ol', 'Numbered list', '1.'], ['todo', 'To-do', '[]'], ['quote', 'Quote', '>'], ['hr', 'Divider', '---']];
let blocks = []; let bid = 0; let ed = null;
const block = (t, html = '', done = false) => ({ id: ++bid, t, html, done });
const bel = (id) => $(`.bk[data-id="${id}"]`, ed);
const bix = (id) => blocks.findIndex((b) => b.id === +id);
const keep = () => $$('.bk', ed).forEach((el) => { const b = blocks[bix(el.dataset.id)]; if (b) b.html = $('.tx', el).innerHTML; });
function draw() {
  let n = 0;
  ed.innerHTML = blocks.map((b) => {
    n = b.t === 'ol' ? n + 1 : 0; const name = TYPES.find((t) => t[0] === b.t)[1];
    return `<div class="bk${b.done ? ' done' : ''}" data-t="${b.t}" data-id="${b.id}"><button type="button" class="vgrip" aria-label="Move or change this line" aria-haspopup="menu" aria-expanded="false" title="Drag to move, click for options">${icon('grip', 16)}</button><span class="mk">${b.t === 'ol' ? n + '.' : b.t === 'todo' ? `<input type="checkbox" class="rt-check" aria-label="Done"${b.done ? ' checked' : ''}>` : ''}</span><div class="tx"${b.t === 'hr' ? '' : ' contenteditable="true" role="textbox"'} aria-label="${name}" data-ph="${b.t === 'p' ? 'Write something, or type / for commands' : name}">${b.html}</div></div>`;
  }).join('');
}
function caret(id, end = false) { const t = $('.tx', bel(id)); if (!t) return; t.focus(); const r = document.createRange(); r.selectNodeContents(t); r.collapse(!end); const s = getSelection(); s.removeAllRanges(); s.addRange(r); }
function offset(t) { const s = getSelection(); if (!s.rangeCount) return 0; const a = s.getRangeAt(0); const r = a.cloneRange(); r.selectNodeContents(t); r.setEnd(a.startContainer, a.startOffset); return r.toString().length; }
function turn(id, t) { const i = bix(id); const b = blocks[i]; b.t = t; if (t !== 'hr') { draw(); caret(id, true); return; } b.html = ''; if (!blocks[i + 1]) blocks.push(block('p')); draw(); caret(blocks[i + 1].id); }
function move(id, to) { const i = bix(id); const [b] = blocks.splice(i, 1); blocks.splice(to > i ? to - 1 : to, 0, b); draw(); }
function slash(id) { openPop($('.tx', bel(id)), TYPES.map(([k, l, key]) => item(k, l, { key })).join(''), { label: 'Turn into', width: 210, click: (v) => { blocks[bix(id)].html = ''; turn(id, v); } }); }
function gripMenu(g, id) {
  const i = bix(id); const b = blocks[i];
  const moves = (i ? item('up', icon('up', 14) + 'Move up', { key: 'Alt ↑' }) : '') + (i < blocks.length - 1 ? item('dn', icon('down', 14) + 'Move down', { key: 'Alt ↓' }) : '') + item('dup', icon('copy', 14) + 'Duplicate') + item('del', icon('trash', 14) + 'Delete');
  openPop(g, `${moves}<hr>${TYPES.filter((t) => t[0] !== 'hr').map(([k, l]) => item(k, l, { on: k === b.t })).join('')}`, { label: 'Line options', width: 210, click: (v) => {
    keep(); const at = bix(id);
    if (v === 'up') { move(id, at - 1); caret(id, true); } else if (v === 'dn') { move(id, at + 2); caret(id, true); }
    else if (v === 'dup') { const c = block(b.t, b.html, b.done); blocks.splice(at + 1, 0, c); draw(); caret(c.id, true); }
    else if (v === 'del') { blocks.splice(at, 1); if (!blocks.length) blocks.push(block('p')); draw(); caret(blocks[Math.max(0, at - 1)].id, true); }
    else turn(id, v);
  } });
}
document.addEventListener('keydown', (e) => {
  if ((e.key === 'Enter' || e.key === ' ') && e.target.matches?.('.vgrip')) { e.preventDefault(); gripMenu(e.target, +e.target.parentElement.dataset.id); return; }
  const t = e.target.closest?.('.ved .tx'); if (!t) return;
  const id = +t.parentElement.dataset.id; const i = bix(id); const b = blocks[i]; const s = getSelection();
  if (e.altKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) { e.preventDefault(); keep(); const to = e.key === 'ArrowUp' ? i - 1 : i + 2; if (to >= 0 && to <= blocks.length) { move(id, to); caret(id, true); } return; }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault(); keep(); if (!t.textContent && b.t !== 'p') { turn(id, 'p'); return; }
    const r = s.getRangeAt(0); r.deleteContents(); const rest = document.createRange(); rest.selectNodeContents(t); rest.setStart(r.endContainer, r.endOffset);
    const box = document.createElement('div'); box.append(rest.extractContents()); b.html = t.innerHTML;
    const nb = block(['ul', 'ol', 'todo'].includes(b.t) ? b.t : 'p', box.textContent ? box.innerHTML : ''); blocks.splice(i + 1, 0, nb); draw(); caret(nb.id);
  } else if (e.key === 'Backspace' && s.isCollapsed && offset(t) === 0) {
    e.preventDefault(); keep(); if (b.t !== 'p') { b.t = 'p'; draw(); caret(id); return; }
    const prev = blocks[i - 1]; if (!prev) return; if (prev.t === 'hr') { blocks.splice(i - 1, 1); draw(); caret(id); return; }
    const len = $('.tx', bel(prev.id)).textContent.length; prev.html += b.html; blocks.splice(i, 1); draw();
    const nt = $('.tx', bel(prev.id)); nt.focus(); const w = document.createTreeWalker(nt, NodeFilter.SHOW_TEXT); let n; let left = len; const r = document.createRange(); r.selectNodeContents(nt); r.collapse(len === 0);
    while ((n = w.nextNode())) { if (left <= n.length) { r.setStart(n, left); r.collapse(true); break; } left -= n.length; } s.removeAllRanges(); s.addRange(r);
  } else if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !e.shiftKey && s.rangeCount) {
    const up = e.key === 'ArrowUp'; const cr = s.getRangeAt(0).getClientRects()[0]; const tr = t.getBoundingClientRect(); const line = parseFloat(getComputedStyle(t).lineHeight);
    const edge = !cr || (up ? cr.top - tr.top < line * .7 : tr.bottom - cr.bottom < line * .7); let j = i + (up ? -1 : 1); while (blocks[j]?.t === 'hr') j += up ? -1 : 1;
    if (edge && blocks[j]) { e.preventDefault(); caret(blocks[j].id, up); }
  }
});
document.addEventListener('input', (e) => {
  const x = e.target; if (!x.closest?.('.ved .tx')) return;
  const id = +x.parentElement.dataset.id; const b = blocks[bix(id)]; b.html = x.innerHTML; const s = x.textContent.replace(/ /g, ' '); if (s === '/') { slash(id); return; }
  const m = { '# ': 'h2', '## ': 'h3', '- ': 'ul', '* ': 'ul', '1. ': 'ol', '[] ': 'todo', '[ ] ': 'todo', '> ': 'quote' }; const k = Object.keys(m).find((p) => s.startsWith(p) && offset(x) === p.length);
  if (b.t === 'p' && k) { b.html = esc(s.slice(k.length)); b.t = m[k]; draw(); caret(id); } else if (b.t === 'p' && s === '---') turn(id, 'hr');
});
document.addEventListener('change', (e) => { if (e.target.matches('.ved .rt-check')) { const el = e.target.closest('.bk'); blocks[bix(el.dataset.id)].done = e.target.checked; el.classList.toggle('done', e.target.checked); } });
document.addEventListener('paste', (e) => { if (e.target.closest?.('.ved .tx')) { e.preventDefault(); document.execCommand('insertText', false, e.clipboardData.getData('text/plain').replace(/\s*\n\s*/g, ' ')); } });
/* Dragging a line: it fades in place, its text follows the pointer, one rule shows where it lands. */
document.addEventListener('pointerdown', (e) => {
  const g = e.target.closest('.vgrip'); if (!g || e.button) return;
  e.preventDefault(); const el = g.parentElement; const id = +el.dataset.id; const y0 = e.clientY; let on = false; let to = null; let line; let ghost; const sc = g.closest('.vf-b');
  const mv = (v) => {
    if (!on && Math.abs(v.clientY - y0) < 4) return;
    if (!on) { on = true; closePop(false); keep(); el.classList.add('is-drag'); ed.classList.add('is-moving'); line = document.createElement('div'); line.className = 'vdrop'; ed.append(line); ghost = document.createElement('div'); ghost.className = 'vghost'; ghost.textContent = $('.tx', el).textContent || 'Divider'; host().append(ghost); }
    ghost.style.left = v.clientX + 12 + 'px'; ghost.style.top = v.clientY - 14 + 'px';
    const els = $$('.bk', ed); to = els.findIndex((x) => { const r = x.getBoundingClientRect(); return v.clientY < r.top + r.height / 2; }); if (to < 0) to = els.length;
    const er = ed.getBoundingClientRect(); const ref = els[Math.min(to, els.length - 1)].getBoundingClientRect(); line.style.top = (to < els.length ? ref.top : ref.bottom) - er.top + 'px';
    const br = sc.getBoundingClientRect(); if (v.clientY > br.bottom - 30) sc.scrollTop += 8; if (v.clientY < br.top + 30) sc.scrollTop -= 8;
  };
  const off = () => { removeEventListener('pointermove', mv); removeEventListener('pointerup', up); removeEventListener('pointercancel', cancel); ghost?.remove(); line?.remove(); el.classList.remove('is-drag'); ed?.classList.remove('is-moving'); };
  const up = () => { off(); if (on) move(id, to); else gripMenu(g, id); };
  const cancel = () => off();
  addEventListener('pointermove', mv); addEventListener('pointerup', up); addEventListener('pointercancel', cancel);
});
window.kit = { $, $$, esc, icon, openPop, closePop, item, popOpen: () => !!pop, editor: { mount: (el) => { ed = el; draw(); }, reset: (list) => { blocks = list.map((b) => block(...b)); }, keep: () => ed?.isConnected && keep() } };
})();
