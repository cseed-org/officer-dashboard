/* Control page: picks what the preview shows, and collects feedback. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const ABOUT = { settings: 'The gear beside your name opens this over any page. Esc closes it.', officers: 'Invites stay here. Accounts, service tokens and the audit log move to Settings.', contacts: 'Speakers and mentors are tabs, and each row is one line.', design: 'Drag a card between columns, or use its menu.' };
const PARTS = [['settings', 'Settings'], ['officers', 'Board/Officers'], ['contacts', 'External Contacts'], ['design', 'Design']];
const KEY = 'cseed-v1-tidy';
const blank = () => ({ votes: {}, note: '' });
let S = { v: '1', screen: 'settings', device: 'desktop', theme: 'light', as: 'owner', view: 'center', panel: '', vs: false, fb: false, ...blank() };
try { S = { ...S, ...JSON.parse(localStorage.getItem(KEY) || '{}') }; } catch (e) { /* storage is off: start fresh */ }
const OK = { v: ['0', '1'], screen: PARTS.map((p) => p[0]), device: ['desktop', 'phone'], theme: ['light', 'dark'], view: ['center', 'side'], as: ['owner', 'officer'] };
const readHash = () => new URLSearchParams(location.hash.slice(1)).forEach((x, k) => { if (OK[k]?.includes(x)) S[k] = x; if (k === 'panel' && /^[a-z]*$/.test(x)) S.panel = x; if (k === 'fb' || k === 'vs') S[k] = x === '1'; });
readHash(); if (innerWidth <= 767) S.device = 'phone';
const keep = () => {
  try { localStorage.setItem(KEY, JSON.stringify(S)); } catch (e) { /* storage is off */ }
  try { history.replaceState(null, '', '#' + new URLSearchParams({ v: S.v, screen: S.screen, device: S.device, theme: S.theme, as: S.as, ...(S.panel && S.screen === 'settings' ? { panel: S.panel } : {}) })); } catch (e) { /* not allowed here */ }
};
const stage = $('#stage'); let frames = []; let built = '';
const cfgOf = (v) => ({ v: +v, theme: S.theme, view: S.view, as: S.as, panel: S.screen === 'settings' ? S.panel : '' });
const beside = () => S.vs && S.v === '1' && innerWidth > 900;
function build() {
  const list = beside() ? ['0', S.v] : [S.v]; const key = [S.screen, list.length, S.device].join();
  if (key !== built) {
    built = key; stage.replaceChildren();
    frames = list.map((v) => {
      const col = document.createElement('div'); col.className = 'col'; col.innerHTML = '<div class="cap"><b></b><p></p></div><div class="box"><div class="fr"></div></div>';
      const f = document.createElement('iframe'); f.src = `${S.screen}.html#${new URLSearchParams(cfgOf(v))}`; $('.fr', col).append(f); stage.append(col); return { col, f, v };
    });
  } else frames.forEach((x, i) => { x.v = list[i]; x.f.contentWindow?.postMessage({ to: 'page', cfg: cfgOf(x.v) }, '*'); });
  frames.forEach(({ col, f, v }) => { $('b', col).textContent = v === '0' ? 'Today' : 'Tidy'; $('p', col).textContent = v === '0' ? 'The dashboard as it is now, with sample data.' : ABOUT[S.screen]; f.title = `${v === '0' ? 'Today' : 'Tidy'}: ${S.screen}`; });
  size();
}
function size() {
  const two = frames.length > 1; const ph = S.device === 'phone'; const small = innerWidth <= 900; stage.classList.toggle('two', two); stage.classList.toggle('phone', ph);
  frames.forEach(({ col, f }) => {
    const b = $('.box', col).getBoundingClientRect(); if (!b.width) return; let w; let h; let k;
    if (ph) { w = 390; k = Math.min(1, b.width / 390, b.height / 760); h = Math.min(844, b.height / k); if (small) { w = b.width; k = 1; h = b.height; } } else { w = Math.max(two ? 1180 : 1280, b.width); k = b.width / w; h = b.height / k; if (two) h = Math.min(h, 1000); }
    f.style.cssText = `width:${Math.round(w)}px;height:${Math.round(h)}px;transform:scale(${k})`; $('.fr', col).style.cssText = `width:${Math.floor(w * k)}px;height:${Math.floor(h * k)}px`;
  });
}
const UP = 'M5 7.2v6H2.800v-6zM5 7.500l2.500-5c1.100 0 1.700.8 1.500 1.900L8.600 6.300h3.600c.9 0 1.500.8 1.300 1.700l-.9 4c-.2.700-.7 1.200-1.400 1.200H5';
const thumb = (down) => `<svg viewBox="0 0 16 16" aria-hidden="true"><path${down ? ' transform="rotate(180 8 8)"' : ''} d="${UP}"/></svg>`;
$('#votes').innerHTML = PARTS.map(([p, l]) => `<tr><th scope="row">${l}</th><td><span class="vt"><button data-p="${p}" data-n="1" aria-label="Like ${l}" title="Like">${thumb()}</button><button data-p="${p}" data-n="-1" aria-label="Don't like ${l}" title="Don't like">${thumb(1)}</button></span></td></tr>`).join('');
function draw() {
  document.documentElement.dataset.theme = S.theme;
  $$('[data-set]').forEach((g) => $$('button', g).forEach((b) => b.setAttribute('aria-pressed', String(S[g.dataset.set] === b.dataset.v))));
  $('[data-set=as]').hidden = S.v === '0' || S.screen !== 'settings';
  $('#vs').setAttribute('aria-pressed', String(beside())); $('#vs').disabled = S.v === '0';
  $('#fb').hidden = !S.fb; $('#fbt').setAttribute('aria-expanded', String(S.fb));
  $$('.vt button').forEach((b) => b.setAttribute('aria-pressed', String(S.votes[b.dataset.p] === +b.dataset.n)));
  if ($('#note').value !== S.note) $('#note').value = S.note;
  build(); keep();
}
const summary = () => ['CSEED V1, Tidy: my feedback', '', ...PARTS.map(([p, l]) => `${l}: ${{ 1: 'like', '-1': "don't like" }[S.votes[p]] || 'no comment'}`), ...(S.note.trim() ? ['', `Notes: ${S.note.trim()}`] : [])].join('\n');
async function copy() {
  const text = summary(); let ok = false; const box = $('#out'); box.value = text;
  try { await navigator.clipboard.writeText(text); ok = true; } catch (e) { box.hidden = false; box.select(); try { ok = document.execCommand('copy'); } catch (x) { ok = false; } }
  box.hidden = ok; $('#said').textContent = ok ? 'Copied. Paste it in the chat.' : 'Copying was blocked. Select the text below and copy it.';
}
document.addEventListener('click', (e) => {
  const b = e.target.closest('button'); if (!b) return; const g = b.closest('[data-set]');
  if (g) { S[g.dataset.set] = b.dataset.v; draw(); }
  else if (b.dataset.p) { S.votes[b.dataset.p] = S.votes[b.dataset.p] === +b.dataset.n ? 0 : +b.dataset.n; $('#said').textContent = ''; draw(); }
  else if (b.id === 'vs') { S.vs = !S.vs; draw(); } else if (b.id === 'fbt') { S.fb = !S.fb; draw(); } else if (b.id === 'copy') copy();
  else if (b.id === 'reset') { const old = { votes: S.votes, note: S.note }; Object.assign(S, blank()); $('#out').hidden = true; draw(); $('#said').innerHTML = 'Cleared. <button id="undo" style="text-decoration:underline">Undo</button>'; $('#undo').onclick = (ev) => { ev.stopPropagation(); Object.assign(S, old); draw(); $('#said').textContent = ''; }; }
});
document.addEventListener('keydown', (e) => { if (/^[01]$/.test(e.key) && !e.ctrlKey && !e.metaKey && !e.altKey && !e.target.closest('textarea')) { S.v = e.key; draw(); } });
$('#note').addEventListener('input', (e) => { S.note = e.target.value; $('#said').textContent = ''; keep(); });
addEventListener('message', (e) => {
  const m = e.data; if (m?.from !== 'page') return; const x = frames.find((q) => q.f.contentWindow === e.source); if (!x) return;
  if (m.ready) e.source.postMessage({ to: 'page', cfg: cfgOf(x.v) }, '*');
  if (m.view) { S.view = m.view; keep(); } if ('panel' in m) { S.panel = m.panel; keep(); }
  if (m.theme) { S.theme = m.theme; draw(); } if (m.screen) { S.screen = m.screen; draw(); } if ('v' in m) { S.v = String(m.v); draw(); }
});
addEventListener('hashchange', () => { readHash(); draw(); });
new ResizeObserver(size).observe(stage);
addEventListener('resize', draw);
draw();
})();
