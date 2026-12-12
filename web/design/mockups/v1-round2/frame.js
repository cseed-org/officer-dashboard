/* Runs in every previewed page: theme, phone menu, dialogs, and the link to the control page. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const root = document.documentElement;
const cfg = { v: 0, theme: 'light', view: 'center' };
const subs = [];
const tell = (m) => { if (parent !== window) parent.postMessage({ from: 'page', page: root.dataset.page, ...m }, '*'); };
const read = () => new URLSearchParams(location.hash.slice(1)).forEach((x, k) => { if (k === 'v' && /^[0-3]$/.test(x)) cfg.v = +x; if (k === 'theme' && /^(light|dark)$/.test(x)) cfg.theme = x; if (k === 'view' && /^(center|side)$/.test(x)) cfg.view = x; });
function apply(next) {
  const was = { ...cfg }; Object.assign(cfg, next);
  root.dataset.theme = cfg.theme; root.style.colorScheme = cfg.theme;
  subs.forEach((f) => f(cfg, was));
}
read();
root.dataset.theme = cfg.theme; root.style.colorScheme = cfg.theme;
window.frameApi = { cfg, tell, on: (f) => { subs.push(f); f(cfg, {}); } };

/* Today's copy: put scroll positions back and show the open panel as a real modal. */
$$('[data-st]').forEach((e) => { e.scrollTop = +e.dataset.st; }); $$('[data-sl]').forEach((e) => { e.scrollLeft = +e.dataset.sl; });
const openDlg = $('dialog[open]');
if (openDlg) { openDlg.removeAttribute('open'); openDlg.dataset.start = ''; }
window.frameApi.showToday = () => { const d = $('dialog[data-start]'); if (d?.isConnected && !d.open) { d.showModal(); const b = $('.drawer-body', d); if (b) b.scrollTop = 0; $('h2', d)?.focus(); } };
if (openDlg && !$('script[src="versions.js"]')) window.frameApi.showToday();

/* Phone menu: the app's own open and close, without its script. */
const nav = (open) => { root.classList.toggle('nav-open', open); $('[data-nav-toggle]')?.setAttribute('aria-expanded', String(open)); if (open) $('#sidebar a')?.focus(); };
const SCREENS = { members: 'members', finance: 'finance', events: 'event', calendar: 'calendar', home: 'home' };
document.addEventListener('click', (e) => {
  const a = e.target.closest('a[href="#"]'); if (a) e.preventDefault();
  if (e.target.closest('[data-nav-toggle]')) nav(!root.classList.contains('nav-open'));
  else if (e.target.closest('[data-nav-close], [data-nav-scrim]')) nav(false);
  const n = e.target.closest('a[data-nav]'); if (n && SCREENS[n.dataset.nav]) { nav(false); tell({ screen: SCREENS[n.dataset.nav] }); }
  if (e.target.closest('dialog[data-start] .drawer-tools button')) $('dialog[data-start]').close();
  if (e.target.closest('[data-new-event]') && !e.target.closest('.vx')) window.frameApi.showToday();
  const seg = e.target.closest('main .segment, main .chip, main .tab'); if (seg && !seg.closest('.vx, dialog')) e.preventDefault();
});
document.addEventListener('submit', (e) => e.preventDefault());
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && root.classList.contains('nav-open')) nav(false);
  if (/^[0-3]$/.test(e.key) && !e.ctrlKey && !e.metaKey && !e.altKey && !e.target.closest?.('input, textarea, select, [contenteditable=true]')) tell({ v: +e.key });
});
addEventListener('message', (e) => { if (e.source === parent && e.data?.to === 'page') apply(e.data.cfg); });
addEventListener('hashchange', () => { read(); apply({}); });
addEventListener('DOMContentLoaded', () => tell({ ready: 1 }));
})();
