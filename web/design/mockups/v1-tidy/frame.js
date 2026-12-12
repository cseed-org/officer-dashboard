/* Runs in every previewed page: Today or Tidy, theme, the phone menu, and the link to the control page. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const root = document.documentElement;
const cfg = { v: 1, theme: 'light', view: 'center', as: 'owner', panel: '' };
const OK = { v: /^[01]$/, theme: /^(light|dark)$/, view: /^(center|side)$/, as: /^(owner|officer)$/, panel: /^[a-z]*$/ };
const subs = [];
const tell = (m) => { if (parent !== window) parent.postMessage({ from: 'page', page: root.dataset.page, ...m }, '*'); };
const read = () => new URLSearchParams(location.hash.slice(1)).forEach((x, k) => { if (OK[k]?.test(x)) cfg[k] = k === 'v' ? +x : x; });
const paint = () => { root.dataset.theme = cfg.theme; root.style.colorScheme = cfg.theme; root.dataset.v = cfg.v; };
function apply(next) { const was = { ...cfg }; Object.assign(cfg, next); paint(); subs.forEach((f) => f(cfg, was)); }
read(); paint();
window.frameApi = { cfg, tell, apply, on: (f) => { subs.push(f); f(cfg, {}); } };

/* Phone menu: the app's own open and close, without its script. */
const nav = (open) => { root.classList.toggle('nav-open', open); $('[data-nav-toggle]')?.setAttribute('aria-expanded', String(open)); if (open) $('#sidebar a')?.focus(); };
window.frameApi.nav = nav;
const SCREENS = { officers: 'officers', contacts: 'contacts', design: 'design', settings: 'settings' };
document.addEventListener('click', (e) => {
  const a = e.target.closest('a[href="#"]'); if (a) e.preventDefault();
  if (e.target.closest('[data-nav-toggle]')) nav(!root.classList.contains('nav-open'));
  else if (e.target.closest('[data-nav-close], [data-nav-scrim]')) nav(false);
  const n = e.target.closest('a[data-nav]'); if (n && SCREENS[n.dataset.nav]) { nav(false); if (parent === window) location.href = `${SCREENS[n.dataset.nav]}.html#${new URLSearchParams(cfg)}`; else tell({ screen: SCREENS[n.dataset.nav] }); }
});
document.addEventListener('submit', (e) => e.preventDefault());
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && root.classList.contains('nav-open')) nav(false);
  if (/^[01]$/.test(e.key) && !e.ctrlKey && !e.metaKey && !e.altKey && !e.target.closest?.('input, textarea, select, [contenteditable=true]')) { if (parent === window) apply({ v: +e.key }); else tell({ v: +e.key }); }
});
addEventListener('message', (e) => { if (e.source === parent && e.data?.to === 'page') apply(e.data.cfg); });
addEventListener('hashchange', () => { const was = { ...cfg }; read(); paint(); subs.forEach((f) => f(cfg, was)); });
addEventListener('DOMContentLoaded', () => tell({ ready: 1 }));
})();
