/* Control page: picks what the previews show, and collects feedback. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const DIR = {
  a: ['Margin', 'Light serif titles, two-tone ink and almost no chrome, after chester.how. Plain property lines, after Notion.'],
  b: ['Workbench', 'Writing beside an inspector of filled fields, after Figma. Column rules and filter tokens, after Notion databases.'],
  c: ['Stone', 'One material, soft edges and a single signal colour, in the Jony Ive spirit. Essentials as one four-cell tile.'],
};
const PARTS = [['font', 'Font'], ['color', 'Colour'], ['density', 'Density'], ['table', 'Table'], ['form', 'Form'], ['feel', 'Overall']];
const KEY = 'cseed-v1-directions-r1';
const blank = () => ({ votes: { a: {}, b: {}, c: {} }, notes: { a: '', b: '', c: '' }, mix: { font: 'a', color: 'a', density: 'a', table: 'a', form: 'a', feel: 'a' }, mixed: false });
let S = { mode: 'a', screen: 'members', device: 'desktop', theme: 'light', zoom: 'fit', view: 'center', fb: innerWidth > 900, ...blank() };
try { S = { ...S, ...JSON.parse(localStorage.getItem(KEY) || '{}') }; } catch (e) { /* storage is off: start fresh */ }
const OK = { mode: ['a', 'b', 'c', 'compare', 'mix'], screen: ['members', 'event', 'calendar', 'home'], device: ['desktop', 'phone'], theme: ['light', 'dark'], zoom: ['fit', 'large'], view: ['center', 'side'] };
const readHash = () => new URLSearchParams(location.hash.slice(1)).forEach((v, k) => { if (OK[k]?.includes(v)) S[k] = v; if (k === 'fb') S.fb = v === '1'; });
readHash();
if (innerWidth <= 760) S.device = 'phone';
const keep = () => {
  try { localStorage.setItem(KEY, JSON.stringify(S)); } catch (e) { /* storage is off */ }
  try { history.replaceState(null, '', '#' + new URLSearchParams({ mode: S.mode, screen: S.screen, device: S.device, theme: S.theme, view: S.view })); } catch (e) { /* not allowed here */ }
};

const stage = $('#stage');
const cfgOf = (d) => ({ ...(d === 'mix' ? S.mix : Object.fromEntries(PARTS.map(([p]) => [p, d]))), theme: S.theme, screen: S.screen, view: S.view });
const dirs = () => (S.mode === 'compare' ? ['a', 'b', 'c'] : [S.mode]);
let frames = [];
function build() {
  const want = dirs();
  if (frames.length !== want.length) {
    stage.innerHTML = ''; frames = want.map((d) => {
      const col = document.createElement('section'); col.className = 'col'; col.innerHTML = '<div class="cap"></div><div class="box"><div class="fr"></div></div>';
      const f = document.createElement('iframe'); f.src = 'screen.html#' + new URLSearchParams(cfgOf(d)); $('.fr', col).append(f); stage.append(col); return { col, f };
    });
  }
  frames.forEach((x, i) => {
    const d = want[i]; x.d = d; const [n, line] = DIR[d] || [];
    x.f.title = d === 'mix' ? 'Your mix' : `${d.toUpperCase()}, ${n}`;
    const label = d === 'mix' ? 'Your mix' : `${d.toUpperCase()}&ensp;${n}`;
    const text = d === 'mix' ? PARTS.map(([p, l]) => `${l} ${S.mix[p].toUpperCase()}`).join(', ') : line;
    $('.cap', x.col).innerHTML = (want.length > 1 ? `<button data-open="${d}" title="Open ${n} on its own">${label}</button>` : `<b>${label}</b>`) + `<p>${text}</p>`;
    x.f.contentWindow?.postMessage({ to: 'screen', cfg: cfgOf(d) }, '*');
  });
  size();
}
function size() {
  const three = frames.length > 1; const ph = S.device === 'phone'; const small = innerWidth <= 900;
  stage.classList.toggle('three', three); stage.classList.toggle('phone', ph);
  frames.forEach(({ col, f }) => { const big = three && !ph && S.zoom === 'large' && !small; col.style.flex = big ? '0 0 860px' : ''; });
  frames.forEach(({ col, f }) => {
    const b = $('.box', col).getBoundingClientRect(); if (!b.width) return;
    let w; let h; let k;
    if (ph) { w = 390; k = Math.min(1, b.width / 390, b.height / 780); h = Math.min(844, b.height / k); if (small && !three) { w = b.width; k = 1; h = b.height; } }
    else { w = three ? 1060 : Math.max(1280, b.width); k = b.width / w; h = b.height / k; if (three) h = Math.min(h, 1240); }
    f.style.cssText = `width:${Math.round(w)}px;height:${Math.round(h)}px;transform:scale(${k})`;
    $('.fr', col).style.cssText = `width:${Math.floor(w * k)}px;height:${Math.floor(h * k)}px`;
  });
}

const UP = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5 7.200v6H2.800v-6zM5 7.500l2.500-5c1.100 0 1.700.8 1.500 1.900L8.600 6.300h3.600c.9 0 1.500.8 1.300 1.700l-.9 4c-.2.700-.7 1.200-1.400 1.200H5"/></svg>';
const DN = '<svg viewBox="0 0 16 16" aria-hidden="true"><path transform="rotate(180 8 8)" d="M5 7.200v6H2.800v-6zM5 7.500l2.500-5c1.100 0 1.700.8 1.500 1.900L8.600 6.300h3.600c.9 0 1.500.8 1.300 1.700l-.9 4c-.2.700-.7 1.200-1.400 1.200H5"/></svg>';
$('#votes').innerHTML = PARTS.map(([p, l]) => `<tr><th scope="row">${l}</th>${['a', 'b', 'c'].map((d) => `<td><span class="vt"><button data-d="${d}" data-p="${p}" data-n="1" aria-label="Like ${d.toUpperCase()}: ${l.toLowerCase()}" title="Like">${UP}</button><button data-d="${d}" data-p="${p}" data-n="-1" aria-label="Don't like ${d.toUpperCase()}: ${l.toLowerCase()}" title="Don't like">${DN}</button></span></td>`).join('')}</tr>`).join('');
$('#mix').innerHTML = PARTS.map(([p, l]) => `<div class="mr"><span>${p === 'feel' ? 'Corners and menu' : l}</span><div class="seg" role="group" aria-label="${l} from">${['a', 'b', 'c'].map((d) => `<button data-mix="${p}" data-v="${d}">${d.toUpperCase()}</button>`).join('')}</div></div>`).join('');

function draw() {
  document.documentElement.dataset.theme = S.theme;
  $$('[data-set]').forEach((g) => $$('button', g).forEach((b) => b.setAttribute('aria-pressed', String(S[g.dataset.set] === b.dataset.v))));
  $('#zoom').hidden = !(S.mode === 'compare' && S.device === 'desktop' && innerWidth > 900); $('#zoom').textContent = S.zoom === 'large' ? 'Zoom out' : 'Zoom in';
  $('#fb').hidden = !S.fb; $('#fbt').setAttribute('aria-expanded', String(S.fb));
  $$('.vt button').forEach((b) => b.setAttribute('aria-pressed', String(S.votes[b.dataset.d][b.dataset.p] === +b.dataset.n)));
  $$('[data-mix]').forEach((b) => b.setAttribute('aria-pressed', String(S.mix[b.dataset.mix] === b.dataset.v)));
  $$('[data-note]').forEach((t) => { if (t.value !== S.notes[t.dataset.note]) t.value = S.notes[t.dataset.note]; });
  build(); keep();
}
function summary() {
  const out = ['CSEED V1 directions, round 1: my feedback', ''];
  for (const d of ['a', 'b', 'c']) {
    const by = (n) => PARTS.filter(([p]) => S.votes[d][p] === n).map(([, l]) => l.toLowerCase()).join(', ');
    const yes = by(1); const no = by(-1); const note = S.notes[d].trim();
    out.push(`${d.toUpperCase()}, ${DIR[d][0]}`);
    if (yes) out.push(`  Like: ${yes}`); if (no) out.push(`  Don't like: ${no}`); if (note) out.push(`  Note: ${note}`); if (!yes && !no && !note) out.push('  No comment');
    out.push('');
  }
  out.push(S.mixed ? `My mix: ${PARTS.map(([p, l]) => `${p === 'feel' ? 'corners and menu' : l.toLowerCase()} from ${S.mix[p].toUpperCase()}`).join(', ')}` : 'My mix: not set');
  return out.join('\n');
}
async function copy() {
  const text = summary(); let ok = false; const box = $('#out');
  try { await navigator.clipboard.writeText(text); ok = true; } catch (e) { /* older or restricted browser: try the other way */ }
  box.value = text; box.hidden = ok;
  if (!ok) { box.hidden = false; box.select(); try { ok = document.execCommand('copy'); } catch (e) { ok = false; } }
  $('#said').textContent = ok ? 'Copied. Paste it in the chat.' : 'Copying was blocked. Select the text below and copy it.';
}
document.addEventListener('click', (e) => {
  const b = e.target.closest('button'); if (!b) return;
  const g = b.closest('[data-set]');
  if (g) { S[g.dataset.set] = b.dataset.v; draw(); } else if (b.dataset.open) { S.mode = b.dataset.open; draw(); }
  else if (b.dataset.p) { const v = S.votes[b.dataset.d]; v[b.dataset.p] = v[b.dataset.p] === +b.dataset.n ? 0 : +b.dataset.n; $('#said').textContent = ''; draw(); }
  else if (b.dataset.mix) { S.mix[b.dataset.mix] = b.dataset.v; S.mixed = true; S.mode = 'mix'; $('#said').textContent = ''; draw(); }
  else if (b.id === 'zoom') { S.zoom = S.zoom === 'large' ? 'fit' : 'large'; draw(); }
  else if (b.id === 'fbt') { S.fb = !S.fb; draw(); } else if (b.id === 'copy') copy();
  else if (b.id === 'reset') { const old = JSON.stringify(S); Object.assign(S, blank()); $('#out').hidden = true; draw(); $('#said').innerHTML = 'Cleared. <button id="undo" style="text-decoration:underline">Undo</button>'; $('#undo').onclick = (ev) => { ev.stopPropagation(); S = JSON.parse(old); draw(); $('#said').textContent = ''; }; }
});
document.addEventListener('input', (e) => { if (e.target.dataset.note) { S.notes[e.target.dataset.note] = e.target.value; $('#said').textContent = ''; keep(); } });
addEventListener('message', (e) => {
  const m = e.data; if (m?.from !== 'screen') return; const x = frames.find((q) => q.f.contentWindow === e.source); if (!x) return;
  if (m.ready) x.f.contentWindow.postMessage({ to: 'screen', cfg: cfgOf(x.d) }, '*');
  if (m.view || m.screen) { if (m.view) S.view = m.view; if (m.screen) S.screen = m.screen; draw(); }
});
addEventListener('hashchange', () => { readHash(); draw(); });
new ResizeObserver(size).observe(stage);
draw();
})();
