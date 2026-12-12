/* One previewed screen. The control page (index.html) sets which one through the URL hash and messages. */
(() => {
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
const root = document.documentElement;
const phone = () => innerWidth <= 760;

/* ---------- Icons (drawn for this page, 16px, one stroke weight) ---------- */
const P = {
  home: 'M2.5 7.2 8 2.6l5.5 4.6v6.1a.7.7 0 0 1-.7.7H3.2a.7.7 0 0 1-.7-.7zM6.3 14V9.4h3.4V14',
  rocket: 'M6 10 3.4 9.6 5 6.8l2 .1C8.600 4 10.900 2.500 13.500 2.500c0 2.600-1.500 4.900-4.400 6.500l.1 2-2.800 1.600zM3.500 12.500l1.200-1.200',
  ticket: 'M2.500 4.500h11v2.200a1.400 1.400 0 0 0 0 2.700v2.100h-11V9.400a1.400 1.400 0 0 0 0-2.700zM9.500 4.500v1.300M9.500 7.500v1.200M9.500 10.300v1.200',
  cal: 'M2.500 4.200a1 1 0 0 1 1-1h9a1 1 0 0 1 1 1v8.300a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1zM2.500 6.500h11M5.400 1.900v2.400M10.600 1.900v2.400',
  wallet: 'M2.500 4.800a1.300 1.300 0 0 1 1.300-1.300h7.700v2M2.500 4.800v7a1.200 1.200 0 0 0 1.200 1.200h8.600a1.200 1.200 0 0 0 1.200-1.200V6.700a1.200 1.200 0 0 0-1.200-1.200H3.800M10.800 9.200h.1',
  pen: 'm3 13 .7-3L11 2.700a1 1 0 0 1 1.400 0l.9.900a1 1 0 0 1 0 1.400L6 12.300zM9.800 3.900l2.300 2.300',
  people: 'M6 7.700a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5M1.800 13.300c0-2.200 1.800-3.700 4.200-3.700s4.200 1.500 4.200 3.700M10.600 3a2.400 2.400 0 0 1 0 4.500M11.900 9.900c1.500.4 2.400 1.600 2.400 3.400',
  badge: 'M8 9.200a3.400 3.400 0 1 0 0-6.800 3.400 3.400 0 0 0 0 6.800M5.800 8.600 5 14l3-1.600L11 14l-.8-5.400',
  book: 'M4 2.500h8.500v11H4a1 1 0 0 1-1-1v-9a1 1 0 0 1 1-1M8 7.500a1.300 1.300 0 1 0 0-2.600 1.300 1.300 0 0 0 0 2.600M5.800 11c0-1.200 1-2 2.200-2s2.200.8 2.200 2',
  gear: 'M8 10.200a2.200 2.200 0 1 0 0-4.400 2.200 2.200 0 0 0 0 4.400M8 1.800v1.700M8 12.500v1.700M1.800 8h1.700M12.500 8h1.700M3.600 3.600l1.200 1.200M11.200 11.200l1.200 1.200M3.600 12.400l1.200-1.200M11.200 4.800l1.200-1.200',
  search: 'M7 11.500a4.500 4.500 0 1 0 0-9 4.500 4.500 0 0 0 0 9M10.300 10.300l3.200 3.200',
  plus: 'M8 3v10M3 8h10', x: 'm4 4 8 8M12 4l-8 8', check: 'm3.500 8.500 3 3 6-7',
  down: 'm4.500 6.300 3.500 3.500 3.500-3.500', right: 'm6.300 4.500 3.500 3.500-3.500 3.500', left: 'M9.700 4.500 6.200 8l3.500 3.500', up: 'M8 13V3.500M4.500 7 8 3.500 11.500 7',
  menu: 'M2.500 5h11M2.500 11h11', clock: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12M8 4.700V8l2.200 1.500',
  pin: 'M8 14s4.500-4 4.500-7.300a4.500 4.500 0 0 0-9 0C3.500 10 8 14 8 14M8 8.200a1.600 1.600 0 1 0 0-3.200 1.600 1.600 0 0 0 0 3.200',
  center: 'M2.500 3.500h11v9h-11zM5.200 5.800h5.600v4.400H5.200z', side: 'M2.500 3.500h11v9h-11zM9.200 3.500v9',
  trash: 'M3 4.500h10M6.300 4.500V3h3.400v1.500M4.300 4.500l.6 8.500h6.200l.6-8.500', copy: 'M5.500 5.500h8v8h-8zM10.500 5.500v-3h-8v8h3',
  mail: 'M2.500 4h11v8h-11zM2.500 4.500 8 8.800l5.500-4.300', flag: 'M4 14V2.500M4 3h8l-1.800 2.700L12 8.500H4', down2: 'M8 3v9.500M4.500 9 8 12.500 11.500 9',
  text: 'M3 4h10M8 4v9', h: 'M3.500 3v10M10 3v10M3.500 8H10', list: 'M6 4.500h7M6 8h7M6 11.500h7M3 4.500h.1M3 8h.1M3 11.500h.1', todo: 'M2.500 3.500h9v9h-9zM5 8l1.600 1.600L12.500 4', quote: 'M3.500 3v10M7 5.500h6M7 10.500h4', line: 'M2.500 8h11', sliders: 'M2.500 5h6M11.500 5h2M2.500 11h2M7.500 11h6M10 3.500v3M6 9.500v3',
  info: 'M3 3.500h10M3 8h10M3 12.500h6',
};
const ic = (n, c = '') => `<svg class="ic ${c}" viewBox="0 0 16 16" aria-hidden="true"><path d="${P[n]}"/></svg>`;
const GRIP = '<svg viewBox="0 0 10 16" aria-hidden="true"><circle cx="2.500" cy="3" r="1.300"/><circle cx="7.500" cy="3" r="1.300"/><circle cx="2.500" cy="8" r="1.300"/><circle cx="7.500" cy="8" r="1.300"/><circle cx="2.500" cy="13" r="1.300"/><circle cx="7.500" cy="13" r="1.300"/></svg>';

/* ---------- Sample data (made up) ---------- */
const M = [
  ['Amara Okafor', 'Officer', 'Informatics', 2027, 'Seattle', 'Sep 2024'], ['Ben Castellano', 'Member', 'Mechanical Engineering', 2028, 'Seattle', 'Oct 2025'],
  ['Chloe Nakagawa', 'Member', 'Business Administration', 2026, 'Bothell', 'Jan 2024'], ['Daniel Osei', 'Officer', 'Computer Science', 2027, 'Seattle', 'Sep 2024'],
  ['Elena Vasquez', 'Member', 'Human Centered Design', 2027, 'Seattle', 'Sep 2025'], ['Farid Rahimi', 'Alumni', 'Finance', 2025, 'Tacoma', 'Sep 2022'],
  ['Grace Lindqvist', 'Member', 'Biochemistry', 2029, 'Seattle', 'Oct 2026'], ['Hugo Marchetti', 'Member', 'Industrial Design', 2028, 'Seattle', 'Feb 2026'],
  ['Imani Brooks', 'Officer', 'Communication', 2026, 'Seattle', 'Sep 2023'], ['Jonas Whitfield', 'Member', 'Economics', 2027, 'Bothell', 'Jan 2026'],
  ['Kavya Menon', 'Officer', 'Computer Science', 2028, 'Seattle', 'Sep 2025'], ['Leo Tran', 'Member', 'Electrical Engineering', 2029, 'Seattle', 'Oct 2026'],
  ['Maya Feldman', 'Member', 'Public Health', 2027, 'Seattle', 'Apr 2025'], ['Noah Adeyemi', 'Member', 'Data Science', 2028, 'Tacoma', 'Sep 2025'],
  ['Olivia Brandt', 'Alumni', 'Marketing', 2025, 'Seattle', 'Sep 2021'], ['Priya Shah', 'Officer', 'Business Administration', 2027, 'Seattle', 'Sep 2024'],
  ['Quentin Moreau', 'Member', 'Architecture', 2026, 'Seattle', 'Jan 2025'], ['Rosa Delgado', 'Member', 'Environmental Science', 2028, 'Bothell', 'Oct 2025'],
  ['Samuel Whitaker', 'Member', 'Applied Mathematics', 2029, 'Seattle', 'Oct 2026'], ['Tess Halloran', 'Member', 'Psychology', 2027, 'Seattle', 'Feb 2026'],
  ['Umar Siddiqui', 'Officer', 'Computer Engineering', 2026, 'Seattle', 'Sep 2023'], ['Wren Kowalski', 'Member', 'Design Studies', 2028, 'Tacoma', 'Sep 2026'],
].map(([name, role, major, year, campus, joined], i) => ({ id: i, name, role, major, year, campus, joined, email: name.toLowerCase().replace(' ', '.') + '@example.edu' }));
const HUE = ['--h1', '--h2', '--h3', '--h4', '--h5', '--h6'];
const hueOf = (s) => HUE[[...s].reduce((a, c) => a + c.charCodeAt(0), 0) % 6];
const ini = (n) => n.split(' ').map((w) => w[0]).slice(0, 2).join('');
const av = (n) => `<span class="av" style="--hue:var(${hueOf(n)})" aria-hidden="true">${ini(n)}</span>`;
const ROLE_HUE = { Officer: '--h1', Member: '--muted', Alumni: '--h5' };
const EVENTS = [
  ['Winter social', 'Fri, Dec 18', '6:00 PM', 'Maple Commons', 'Imani Brooks', 64, 'Published'], ['Pitch practice night', 'Wed, Jan 13', '5:30 PM', 'Foster Hall 120', 'Daniel Osei', 18, 'Published'],
  ['Resume workshop', 'Tue, Jan 19', '5:30 PM', 'Library 220', 'Priya Shah', 0, 'Draft'], ['Founder stories', 'Thu, Feb 4', '6:00 PM', 'The Nest, Room 250', 'Kavya Menon', 0, 'Draft'],
  ['Hack night', 'Fri, Nov 13', '6:00 PM', 'Engineering Atrium', 'Umar Siddiqui', 44, 'Past'], ['Founder fireside', 'Fri, Oct 23', '6:00 PM', 'Business Hall 300', 'Priya Shah', 51, 'Past'],
  ['Intro to web apps', 'Fri, Oct 16', '5:00 PM', 'Engineering 120', 'Amara Okafor', 30, 'Past'], ['Launchpad demo night', 'Fri, Oct 9', '6:30 PM', 'Engineering Atrium', 'Kavya Menon', 87, 'Past'],
  ['Club fair', 'Wed, Sep 30', '11:00 AM', 'Red Square', 'Imani Brooks', 132, 'Past'], ['Welcome mixer', 'Fri, Sep 25', '6:00 PM', 'Maple Commons', 'Imani Brooks', 96, 'Past'],
].map(([name, date, time, place, host, reg, status]) => ({ name, date, time, place, host, reg, status }));
const ST_HUE = { Published: '--h6', Draft: '--muted', Past: '--muted' };

/* ---------- Config ---------- */
const PARTS = ['font', 'color', 'density', 'table', 'form', 'feel'];
let cfg = { font: 'a', color: 'a', density: 'a', table: 'a', form: 'a', feel: 'a', theme: 'light', screen: 'members', view: 'center' };
let live = false;
const post = (m) => { try { if (parent !== window) parent.postMessage({ from: 'screen', ...m }, '*'); } catch (e) { /* opened on its own */ } };
function apply(next) {
  const before = cfg.screen; const view = cfg.view;
  cfg = { ...cfg, ...next };
  PARTS.forEach((p) => root.setAttribute('data-' + p, cfg[p]));
  root.setAttribute('data-theme', cfg.theme);
  if (!live || before !== cfg.screen) { live = true; render(); }
  else if (view !== cfg.view) setView(cfg.view, false);
}

/* ---------- Pop-up menus ---------- */
let pop = null;
function closePop(refocus = true) {
  if (!pop) return;
  const { el, anchor, onclose } = pop; pop = null;
  el.remove(); anchor.setAttribute?.('aria-expanded', 'false');
  if (refocus) anchor.focus?.();
  onclose?.();
}
function openPop(anchor, html, { label = 'Options', role = 'menu', first, click, input, width, focus = '[role^=menuitem], button', onclose } = {}) {
  const again = pop && pop.anchor === anchor; closePop(false); if (again) { anchor.focus(); return null; }
  const el = document.createElement('div');
  el.className = 'pop'; el.setAttribute('role', role); el.setAttribute('aria-label', label); el.innerHTML = html;
  if (width) el.style.width = width + 'px';
  document.body.append(el);
  place(el, anchor);
  anchor.setAttribute?.('aria-expanded', 'true');
  pop = { el, anchor, onclose };
  el.addEventListener('click', (e) => { const b = e.target.closest('[data-v]'); if (b) click?.(b.dataset.v, b, el); });
  el.addEventListener('input', (e) => input?.(e, el));
  el.addEventListener('keydown', (e) => {
    const items = $$('[role^=menuitem]', el); const i = items.indexOf(document.activeElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); items[(i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus(); }
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closePop(); }
    if (e.key === 'Tab' && role === 'menu') { e.preventDefault(); closePop(); }
  });
  const f = (first && $(first, el)) || $('[aria-checked="true"], [aria-pressed="true"]', el) || $(focus, el); f?.focus({ preventScroll: true }); f?.scrollIntoView({ block: 'center' });
  return el;
}
function place(el, anchor) {
  const r = anchor.getBoundingClientRect(); const b = { width: el.offsetWidth, height: el.offsetHeight };
  el.style.left = Math.max(8, Math.min(r.left, innerWidth - b.width - 8)) + 'px';
  const below = r.bottom + 5;
  el.style.top = (below + b.height > innerHeight - 8 ? Math.max(8, r.top - b.height - 5) : below) + 'px';
}
const item = (v, label, on, extra = '') => `<button role="menuitem${on === undefined ? '' : 'radio'}" ${on === undefined ? '' : `aria-checked="${on}"`} data-v="${esc(v)}">${label}${on === undefined ? '' : `<span class="tick">${ic('check')}</span>`}${extra}</button>`;
const pick = (anchor, opts, val, cb, label) => openPop(anchor, opts.map((o) => item(o, esc(o), o === val)).join(''), { label, click: (v) => { closePop(); cb(v); } });
document.addEventListener('pointerdown', (e) => { if (pop && !pop.el.contains(e.target) && !pop.anchor.contains?.(e.target)) closePop(false); });
addEventListener('resize', () => closePop(false));
let tt;
function toast(msg) { $('.toast')?.remove(); const t = document.createElement('div'); t.className = 'toast'; t.setAttribute('role', 'status'); t.textContent = msg; document.body.append(t); clearTimeout(tt); tt = setTimeout(() => t.remove(), 2600); }

/* ---------- Frame ---------- */
const NAV = [['home', 'home', 'Home'], ['', 'rocket', 'Buildspace + Launchpad'], ['event', 'ticket', 'Events'], ['calendar', 'cal', 'Calendar'], ['', 'wallet', 'Requests & Finance'], ['', 'pen', 'Design'], 'People', ['', 'badge', 'Board/Officers'], ['members', 'people', 'Members'], ['', 'book', 'External Contacts']];
const logo = '<span class="brand"><img class="on-light" src="assets/cseed-wordmark.png" alt="cseed" width="78" height="18"><img class="on-dark" src="assets/cseed-wordmark-white.png" alt="cseed" width="78" height="18"></span>';
function frame(main) {
  const link = ([to, icon, label]) => `<li><a href="#" data-go="${to}" title="${esc(label)}" ${to === cfg.screen ? 'aria-current="page"' : ''}>${ic(icon)}<span>${esc(label)}</span></a></li>`;
  return `<div class="app">
    <div class="phonebar"><button class="ib" data-act="nav" aria-label="Open menu">${ic('menu')}</button>${logo}<button class="ib" data-act="stub" aria-label="Search">${ic('search')}</button></div>
    <aside class="side" aria-label="Main menu">${logo}
      <button class="find" data-act="stub">${ic('search')}<span>Search</span><kbd>Ctrl K</kbd></button>
      <nav><ul class="nav">${NAV.map((n) => typeof n === 'string' ? `<li class="grp">${n}</li>` : link(n)).join('')}</ul></nav>
      <div class="foot"><ul class="nav">${link(['', 'gear', 'Settings'])}</ul><div class="me"><span class="av" aria-hidden="true">PS</span><span><b>Priya Shah</b><small>Director</small></span></div></div>
    </aside>
    <main class="main" id="main">${main}</main></div>`;
}
const SCREENS = { members: membersPage, event: eventsPage, calendar: calendarPage, home: homePage };
function render() {
  closePop(false); $('.toast')?.remove(); $('.bub')?.remove(); document.body.classList.remove('nav-open');
  document.body.innerHTML = frame(SCREENS[cfg.screen]());
  if (cfg.screen === 'members') drawMembers();
  if (cfg.screen === 'event') openForm(false);
  if (cfg.screen === 'calendar') $('.wk-s').scrollTop = 0;
}

/* ---------- Members ---------- */
const mq = { q: '', campus: 'All campuses', year: 'All years', role: 'Everyone', sort: 'name', dir: 1, sel: new Set([4]) };
const COLS = [['name', 'Name', '19%'], ['role', 'Role', '9%'], ['major', 'Major', '20%'], ['year', 'Class', '7%'], ['campus', 'Campus', '9%', 'opt'], ['email', 'Email', '', ''], ['joined', 'Joined', '10%', 'opt']];
function membersPage() {
  return `<div class="page"><header class="head"><h1>Members <span class="dim num">${M.length}</span></h1>
    <div class="acts"><button class="btn bare wide" data-act="export">Export CSV</button><button class="btn" data-act="sync">Sync now</button></div></header>
    <div class="tools" role="search"><label class="search">${ic('search')}<input type="search" id="mq" placeholder="Search" aria-label="Search members" value="${esc(mq.q)}"></label>
      ${[['role', 'Everyone'], ['campus', 'All campuses'], ['year', 'All years']].map(([k]) => `<button class="flt" data-flt="${k}" aria-haspopup="menu" aria-expanded="false"></button>`).join('')}
      <button class="flt" data-act="clear" hidden>Clear</button><span class="count" role="status"></span></div>
    <div class="tw"></div></div>`;
}
const OPTS = { role: ['Everyone', 'Officer', 'Member', 'Alumni'], campus: ['All campuses', 'Seattle', 'Bothell', 'Tacoma'], year: ['All years', '2025', '2026', '2027', '2028', '2029'] };
function drawMembers() {
  const on = { role: mq.role !== 'Everyone', campus: mq.campus !== 'All campuses', year: mq.year !== 'All years' };
  $$('[data-flt]').forEach((b) => { const k = b.dataset.flt; b.classList.toggle('on', on[k]); b.innerHTML = esc(mq[k]) + ic('down'); });
  $('[data-act=clear]').hidden = !(on.role || on.campus || on.year || mq.q);
  const q = mq.q.trim().toLowerCase();
  const val = (m) => mq.sort === 'joined' ? new Date('1 ' + m.joined).getTime() : m[mq.sort];
  const rows = M.filter((m) => (!on.role || m.role === mq.role) && (!on.campus || m.campus === mq.campus) && (!on.year || m.year === +mq.year) && (!q || (m.name + m.email + m.major).toLowerCase().includes(q)))
    .sort((a, b) => (val(a) > val(b) ? 1 : val(a) < val(b) ? -1 : 0) * mq.dir);
  $('.count').textContent = rows.length === M.length ? 'Synced 6 minutes ago' : `${rows.length} of ${M.length}`;
  const all = rows.length && rows.every((m) => mq.sel.has(m.id));
  $('.tw').innerHTML = rows.length ? `<table class="tb"><caption class="vh">Members</caption><thead><tr><th class="k"><input type="checkbox" class="cb" id="all" aria-label="Select all" ${all ? 'checked' : ''}></th>
    ${COLS.map(([k, l, w, c = '']) => `<th scope="col" class="${c}" ${w ? `style="width:${w}"` : ''} ${mq.sort === k ? `aria-sort="${mq.dir > 0 ? 'ascending' : 'descending'}"` : ''}><button data-sort="${k}">${l}${ic('up')}</button></th>`).join('')}</tr></thead>
    <tbody>${rows.map((m) => `<tr data-id="${m.id}" class="${mq.sel.has(m.id) ? 'sel' : ''}"><td class="k"><input type="checkbox" class="cb" aria-label="Select ${esc(m.name)}" ${mq.sel.has(m.id) ? 'checked' : ''}></td>
      <td class="nmc"><span class="nm">${av(m.name)}<span style="min-width:0;overflow:hidden;text-overflow:ellipsis"><b>${esc(m.name)}</b><small>${esc(m.major)}, ${m.year}</small></span></span></td>
      <td class="end"><span class="tag ${m.role === 'Officer' ? 'lead' : ''}" style="--hue:var(${ROLE_HUE[m.role]})">${m.role}</span></td><td>${esc(m.major)}</td><td>${m.year}</td><td class="opt">${m.campus}</td><td class="mail">${m.email}</td><td class="opt">${m.joined}</td></tr>`).join('')}</tbody></table>`
    : '<p class="none">No members match. <button data-act="clear">Clear filters</button></p>';
  const some = rows.some((m) => mq.sel.has(m.id)); if ($('#all')) $('#all').indeterminate = some && !all;
  drawSel();
}
function drawSel() {
  $('.selbar')?.remove(); const n = mq.sel.size; if (!n) return;
  const bar = document.createElement('div'); bar.className = 'selbar'; bar.setAttribute('role', 'toolbar'); bar.setAttribute('aria-label', 'Selected members');
  bar.innerHTML = `<b class="num">${n} selected</b><button data-act="selmail">${ic('mail')}Copy email${n > 1 ? 's' : ''}</button><button data-act="selclear" aria-label="Clear selection">${ic('x')}</button>`;
  $('.page').append(bar);
}
function toggleSel(id) {
  mq.sel.has(id) ? mq.sel.delete(id) : mq.sel.add(id);
  const tr = $(`tr[data-id="${id}"]`); tr.classList.toggle('sel', mq.sel.has(id)); $('.cb', tr).checked = mq.sel.has(id);
  const boxes = $$('.tb tbody .cb'); const n = boxes.filter((b) => b.checked).length; $('#all').checked = n === boxes.length; $('#all').indeterminate = n > 0 && n < boxes.length;
  drawSel();
}

/* ---------- Events, with the new event form on top ---------- */
function eventRows() {
  return EVENTS.map((e) => `<tr ${e.fresh ? 'class="sel"' : ''}><td class="nmc"><span class="nm"><span style="min-width:0;overflow:hidden;text-overflow:ellipsis"><b>${esc(e.name)}</b><small>${e.date}, ${esc(e.place)}</small></span></span></td><td>${e.date}</td><td class="opt">${e.time}</td><td>${esc(e.place)}</td><td class="opt">${esc(e.host)}</td><td style="text-align:right">${e.reg || '<span class="dim">0</span>'}</td><td class="end"><span class="tag" style="--hue:var(${ST_HUE[e.status]})">${e.status}</span></td></tr>`).join('');
}
function eventsPage() {
  return `<div class="page"><header class="head"><h1>Events <span class="dim num">${EVENTS.length}</span></h1><div class="acts"><button class="btn bare wide" data-act="stub">Import CSV</button><button class="btn pri" data-act="new">${ic('plus')}New event</button></div></header>
    <div class="tools"><label class="search">${ic('search')}<input type="search" placeholder="Search" aria-label="Search events"></label><button class="flt" data-act="stub">All events${ic('down')}</button><button class="flt" data-act="stub">Any host${ic('down')}</button></div>
    <div class="tw"><table class="tb"><caption class="vh">Events</caption><thead><tr>${[['Event', '24%'], ['Date', '13%'], ['Time', '10%', 'opt'], ['Place', '20%'], ['Lead', '14%', 'opt'], ['Going', '8%', 'r'], ['Status', '']].map(([l, w, c = '']) => `<th scope="col" class="${c}" style="${w ? `width:${w};` : ''}${c === 'r' ? 'text-align:right' : ''}">${l}</th>`).join('')}</tr></thead><tbody id="evrows">${eventRows()}</tbody></table></div></div>`;
}
const OFFICERS = ['Priya Shah', 'Amara Okafor', 'Daniel Osei', 'Imani Brooks', 'Kavya Menon', 'Umar Siddiqui'];
const PLACES = ['The Nest, Room 250', 'Engineering Atrium', 'Business Hall 300', 'Foster Hall 120', 'Library 220', 'Maple Commons'];
const times = Array.from({ length: 30 }, (_, i) => { const m = 480 + i * 30; const h = Math.floor(m / 60); return `${((h + 11) % 12) + 1}:${m % 60 ? '30' : '00'} ${h < 12 ? 'AM' : 'PM'}`; });
let F = null; let blocks = []; let bid = 0;
const block = (t, html = '', done = false) => ({ id: ++bid, t, html, done });
function freshForm() {
  F = { title: 'Founder fireside: the first year', date: new Date(2027, 0, 14), tba: false, start: '6:00 PM', end: '8:00 PM', place: 'The Nest, Room 250', hosts: ['Priya Shah', 'Daniel Osei'], lead: 'Priya Shah', status: 'Draft', cap: '80', team: 'Events', cat: 'Food & events', items: [['Pizza, 24 pies', '312'], ['Drinks and cups', '58'], ['Speaker gift', '50']], ask: { Poster: true, 'Instagram post': true, 'Slide template': false, 'Table signs': false }, due: 'Thu, Jan 7', designer: 'Anyone on Design', open: new Set() };
  blocks = [block('h2', 'What to expect'), block('p', 'Three founders talk through their first twelve months: what they built, what broke, and what they would <b>do again</b>.'), block('ul', 'Doors at 5:45, talk at 6'), block('ul', 'Questions from the room after 45 minutes'), block('ul', 'Pizza and introductions until 8'), block('h3', 'Before the day'), block('todo', 'Book the room', true), block('todo', 'Confirm microphones with the venue'), block('todo', 'Send speakers the parking note')];
}
const dfmt = (d) => d.toLocaleDateString('en-US', { weekday: 'short', month: 'short', day: 'numeric' });
const total = () => F.items.reduce((a, [, n]) => a + (parseFloat(n) || 0), 0);
const money = (n) => '$' + n.toLocaleString('en-US');
const fld = (label, icon, body, id = '') => `<div class="fl" ${id ? `id="${id}"` : ''}><div class="lb">${ic(icon)}<span>${label}</span></div><div>${body}</div></div>`;
const sumOf = { details: () => `${F.status}, ${F.cap ? F.cap + ' people' : 'no limit'}`, budget: () => total() ? `${money(total())} estimated` : 'Nothing yet', design: () => { const n = Object.values(F.ask).filter(Boolean).length; return n ? `${n} ${n === 1 ? 'piece' : 'pieces'}, due ${F.due.split(', ')[1]}` : 'None needed'; } };
const sel = (k, label) => `<button type="button" class="ct" data-pick="${k}" aria-haspopup="menu" aria-expanded="false" aria-label="${label}: ${esc(F[k])}">${esc(F[k])}</button>`;
function secBody(k) {
  if (k === 'details') return `<div class="fs">${fld('Status', 'info', sel('status', 'Status'))}${fld('Capacity', 'people', `<input class="ct num" data-in="cap" inputmode="numeric" aria-label="Capacity" placeholder="No limit" value="${esc(F.cap)}">`)}${fld('Host team', 'badge', sel('team', 'Host team'))}${fld('Cover', 'copy', `<button type="button" class="ct ph" data-act="stub">Add an image</button>`)}</div>`;
  if (k === 'budget') return `<div class="fs">${fld('Category', 'wallet', sel('cat', 'Category'))}<div>${F.items.map(([a, b], i) => `<div class="ln"><input class="ct" data-li="${i}" data-c="0" aria-label="Item ${i + 1}" placeholder="Item" value="${esc(a)}"><input class="ct num" data-li="${i}" data-c="1" inputmode="decimal" aria-label="Amount ${i + 1} in dollars" placeholder="0" value="${esc(b)}"><button type="button" class="ib" data-del="${i}" aria-label="Remove ${esc(a) || 'item'}">${ic('x')}</button></div>`).join('')}<div class="ln tot"><button type="button" class="add" data-act="addli" style="justify-self:start">${ic('plus')}Add item</button><b id="tot">${money(total())}</b></div></div></div>`;
  return `<div class="fs"><div>${Object.entries(F.ask).map(([n, v]) => `<label class="dr"><input type="checkbox" class="cb" data-ask="${n}" ${v ? 'checked' : ''}>${n}</label>`).join('')}</div>${fld('Due', 'cal', sel('due', 'Due date'))}${fld('Designer', 'pen', sel('designer', 'Designer'))}</div>`;
}
const SECS = [['details', 'Details', 'info'], ['budget', 'Budget', 'wallet'], ['design', 'Design requests', 'pen']];
const hostsHtml = () => F.hosts.length ? F.hosts.map((h) => `<span class="chip">${av(h)}${esc(h)}${h === F.lead ? '<span class="lead-t">Lead</span>' : ''}</span>`).join('') : 'Add hosts';
const dateHtml = () => F.tba ? 'Date not set yet' : dfmt(F.date);
function openForm(focus = true) {
  if (!F) freshForm();
  $('.f')?.remove(); $('.scrim')?.remove();
  const w = document.createElement('div');
  w.innerHTML = `<div class="scrim" data-act="close"></div>
  <form class="f" role="dialog" aria-labelledby="fh" data-view="center" tabindex="-1" novalidate>
    <header class="f-h"><h2 id="fh">New event</h2>
      <button type="button" class="ib vt" data-view="center" aria-label="Centred view" title="Centred view">${ic('center')}</button><button type="button" class="ib vt" data-view="side" aria-label="Side view" title="Side view">${ic('side')}</button>
      <button type="button" class="ib" data-act="close" aria-label="Close" title="Close">${ic('x')}</button></header>
    <div class="f-b">
      <div class="f-t"><textarea class="title" id="ft" rows="1" placeholder="Event name" aria-label="Event name" aria-describedby="fe">${esc(F.title)}</textarea><p class="err" id="fe">Give the event a name first.</p></div>
      <div class="f-e">
        ${fld('Date', 'cal', `<button type="button" class="ct" data-act="date" aria-haspopup="dialog" aria-expanded="false"></button>`)}
        ${fld('Time', 'clock', `<div class="pair"><button type="button" class="ct num" data-pick="start" aria-haspopup="menu" aria-expanded="false" aria-label="Starts at ${F.start}">${F.start}</button><span class="dim to">to</span><button type="button" class="ct num" data-pick="end" aria-haspopup="menu" aria-expanded="false" aria-label="Ends at ${F.end}">${F.end}</button></div>`)}
        ${fld('Place', 'pin', `<button type="button" class="ct" data-act="place" aria-haspopup="dialog" aria-expanded="false"></button>`)}
        ${fld('Hosts', 'people', `<button type="button" class="ct hosts" data-act="hosts" aria-haspopup="menu" aria-expanded="false"></button>`)}
      </div>
      <div class="f-s">${SECS.map(([k, l, i]) => `<section class="sec ${F.open.has(k) ? 'open' : ''}" data-sec="${k}"><h3><button type="button" class="sec-h" aria-expanded="${F.open.has(k)}" aria-controls="s-${k}">${ic('right', 'chev')}${ic(i, 'sic')}<span class="nm3">${l}</span><span class="sm"></span></button></h3><div class="sec-w" id="s-${k}"><div>${secBody(k)}</div></div></section>`).join('')}</div>
      <div class="f-n"><div class="lb" id="nl">Description</div><div class="ed" role="group" aria-label="Description"></div></div>
    </div>
    <footer class="f-x"><span class="msg">Saved as a draft until you publish</span><button type="button" class="btn bare" data-act="close">Cancel</button><button type="submit" class="btn pri">Create event</button></footer>
  </form>`;
  document.body.append(...w.children);
  syncForm(); drawEd(); setView(cfg.view, false);
  $('.f').addEventListener('submit', (e) => { e.preventDefault(); save(); });
  if (focus) $('.f').focus({ preventScroll: true });
}
function syncForm() {
  const d = $('[data-act=date]'); d.textContent = dateHtml(); d.classList.toggle('ph', F.tba); d.setAttribute('aria-label', 'Date: ' + dateHtml());
  const p = $('.f [data-act=place]'); p.textContent = F.place || 'Add a place'; p.classList.toggle('ph', !F.place); p.setAttribute('aria-label', 'Place: ' + (F.place || 'not set'));
  const h = $('[data-act=hosts]'); h.innerHTML = hostsHtml(); h.classList.toggle('ph', !F.hosts.length);
  SECS.forEach(([k]) => { $(`[data-sec=${k}] .sm`).textContent = sumOf[k](); });
  if ($('#tot')) $('#tot').textContent = money(total());
}
function redoSec(k) { $(`#s-${k} > div`).innerHTML = secBody(k); syncForm(); }
function setView(v, tell = true) {
  cfg.view = v; const f = $('.f'); if (!f) return;
  f.dataset.view = v; f.setAttribute('aria-modal', String(v === 'center'));
  const s = $('.scrim'); s.hidden = v === 'side' && !phone(); s.style.display = s.hidden ? 'none' : '';
  $$('.vt', f).forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.view === v)));
  if (tell) post({ view: v });
}
function closeForm() { closePop(false); $('.bub')?.remove(); $('.f')?.remove(); $('.scrim')?.remove(); $('[data-act=new]')?.focus(); }
function save() {
  const t = $('#ft').value.trim(); $('.f-t').classList.toggle('bad', !t); $('#ft').setAttribute('aria-invalid', String(!t));
  if (!t) { $('#ft').focus(); return; }
  EVENTS.forEach((e) => { e.fresh = false; });
  EVENTS.unshift({ name: t, date: F.tba ? 'Not set' : dfmt(F.date), time: F.start, place: F.place || 'Not set', host: F.lead || 'Not set', reg: 0, status: F.status, fresh: true });
  $('#evrows').innerHTML = eventRows(); $('h1 .dim').textContent = EVENTS.length; F = null; closeForm(); toast('Event created');
}

/* Date, place and hosts */
function monthGrid(y, m, on, btn = true) {
  const lead = (new Date(y, m, 1).getDay() + 6) % 7; let h = ['M', 'T', 'W', 'T', 'F', 'S', 'S'].map((d) => `<i aria-hidden="true">${d}</i>`).join('');
  for (let i = 0; i < 42; i++) { const d = new Date(y, m, 1 - lead + i); if (i >= 35 && d.getMonth() !== m) break; const out = d.getMonth() !== m; h += btn ? `<button type="button" data-v="${d.getTime()}" class="${out ? 'out' : ''}" aria-pressed="${!!on && d.getTime() === on.getTime()}" aria-label="${d.toLocaleDateString('en-US', { month: 'long', day: 'numeric' })}">${d.getDate()}</button>` : `<span class="${out ? 'out' : ''} ${on && d.getTime() === on.getTime() ? 'now' : ''}">${d.getDate()}</span>`; }
  return h;
}
function datePop(anchor) {
  let y = F.date.getFullYear(); let m = F.date.getMonth();
  const html = () => `<div class="mm"><div class="mm-h">${new Date(y, m).toLocaleDateString('en-US', { month: 'long', year: 'numeric' })}<button type="button" class="ib" data-v="prev" aria-label="Previous month">${ic('left')}</button><button type="button" class="ib" data-v="next" aria-label="Next month">${ic('right')}</button></div><div class="mm-g">${monthGrid(y, m, F.tba ? null : F.date)}</div><label class="mm-f">Date not set yet<input type="checkbox" class="sw" role="switch" ${F.tba ? 'checked' : ''}></label></div>`;
  openPop(anchor, html(), { label: 'Choose a date', role: 'dialog', focus: '.mm-g button',
    click: (v, b, el) => { if (v === 'prev' || v === 'next') { const d = new Date(y, m + (v === 'next' ? 1 : -1)); y = d.getFullYear(); m = d.getMonth(); el.innerHTML = html(); $(`[data-v=${v}]`, el).focus(); return; } F.date = new Date(+v); F.tba = false; syncForm(); closePop(); },
    input: (e) => { if (e.target.matches('.sw')) { F.tba = e.target.checked; syncForm(); } } });
}
function placePop(anchor) {
  const list = (q) => { const r = PLACES.filter((p) => p.toLowerCase().includes(q.toLowerCase())); return r.map((p) => item(p, esc(p), p === F.place)).join('') + (q && !PLACES.includes(q) ? item(q, `Use “${esc(q)}”`) : ''); };
  openPop(anchor, `<input class="q" placeholder="Search or type a place" aria-label="Search or type a place"><div class="r">${list('')}</div>`, { label: 'Choose a place', role: 'dialog', width: 260, focus: '.q', first: '.q', click: (v) => { F.place = v; syncForm(); closePop(); }, input: (e, el) => { $('.r', el).innerHTML = list(e.target.value.trim()); } });
}
function hostPop(anchor) {
  const html = () => `<div class="lbl">Hosts</div>${OFFICERS.map((o) => `<button type="button" role="menuitemcheckbox" aria-checked="${F.hosts.includes(o)}" data-v="${o}">${av(o)}${o}${o === F.lead ? '<span class="lead-t">Lead</span>' : ''}<span class="tick">${ic('check')}</span></button>`).join('')}${F.hosts.length > 1 ? `<hr><div class="lbl">Lead</div>${F.hosts.map((h) => item('lead:' + h, esc(h), h === F.lead)).join('')}` : ''}`;
  openPop(anchor, html(), { label: 'Choose hosts', width: 250, click: (v, b, el) => {
    if (v.startsWith('lead:')) F.lead = v.slice(5);
    else { F.hosts = F.hosts.includes(v) ? F.hosts.filter((h) => h !== v) : [...F.hosts, v]; if (!F.hosts.includes(F.lead)) F.lead = F.hosts[0] || ''; }
    el.innerHTML = html(); $(`[data-v="${v}"]`, el)?.focus(); syncForm(); } });
}
const LISTS = { status: ['Draft', 'Published'], team: ['Events', 'Operations', 'Build', 'Design'], cat: ['Food & events', 'Program supplies', 'Travel', 'Printing & publications'], due: ['Mon, Jan 4', 'Thu, Jan 7', 'Mon, Jan 11'], designer: ['Anyone on Design', 'Amara Okafor', 'Kavya Menon'], start: times, end: times };

/* ---------- Notes editor ---------- */
const TYPES = [['p', 'Text', 'text', ''], ['h2', 'Heading', 'h', '#'], ['h3', 'Small heading', 'h', '##'], ['ul', 'Bulleted list', 'list', '-'], ['ol', 'Numbered list', 'list', '1.'], ['todo', 'To-do', 'todo', '[]'], ['quote', 'Quote', 'quote', '>'], ['hr', 'Divider', 'line', '---']];
const ed = () => $('.ed');
const bel = (id) => $(`.bk[data-id="${id}"]`);
const bix = (id) => blocks.findIndex((b) => b.id === +id);
const keep = () => $$('.bk').forEach((el) => { const b = blocks[bix(el.dataset.id)]; if (b) b.html = $('.tx', el).innerHTML; });
function drawEd() {
  let n = 0;
  ed().innerHTML = blocks.map((b) => { n = b.t === 'ol' ? n + 1 : 0; return `<div class="bk ${b.done ? 'done' : ''}" data-t="${b.t}" data-id="${b.id}"><button type="button" class="grip" aria-label="Move or change this line" aria-haspopup="menu" aria-expanded="false" title="Drag to move, click for options">${GRIP}</button><span class="mk">${b.t === 'ol' ? n + '.' : b.t === 'todo' ? `<input type="checkbox" class="cb" aria-label="Done" ${b.done ? 'checked' : ''}>` : ''}</span><div class="tx" ${b.t === 'hr' ? '' : 'contenteditable="true" role="textbox"'} aria-label="${TYPES.find((t) => t[0] === b.t)[1]}" data-ph="${b.t === 'p' ? 'Write, or type / for headings and lists' : TYPES.find((t) => t[0] === b.t)[1]}">${b.html}</div></div>`; }).join('');
}
function caret(id, end = false) {
  const t = $('.tx', bel(id)); if (!t) return; t.focus();
  const r = document.createRange(); r.selectNodeContents(t); r.collapse(!end); const s = getSelection(); s.removeAllRanges(); s.addRange(r);
}
function offset(t) { const s = getSelection(); if (!s.rangeCount) return 0; const r = s.getRangeAt(0).cloneRange(); r.selectNodeContents(t); r.setEnd(s.getRangeAt(0).startContainer, s.getRangeAt(0).startOffset); return r.toString().length; }
function turn(id, t) { const b = blocks[bix(id)]; b.t = t; if (t === 'hr') { b.html = ''; const i = bix(id); if (!blocks[i + 1]) blocks.push(block('p')); drawEd(); caret(blocks[i + 1].id); } else { drawEd(); caret(id, true); } }
function move(id, to) { const i = bix(id); const [b] = blocks.splice(i, 1); blocks.splice(to > i ? to - 1 : to, 0, b); drawEd(); }
function slash(id) {
  const t = $('.tx', bel(id));
  openPop(t, TYPES.map(([k, l, i, key]) => item(k, ic(i) + l, undefined, key ? `<span class="key">${esc(key)}</span>` : '')).join(''), { label: 'Turn into', width: 220, focus: '[role=menuitem]', click: (v) => { closePop(false); blocks[bix(id)].html = ''; turn(id, v); } });
}
function gripMenu(g, id) {
  const i = bix(id); const b = blocks[i];
  openPop(g, `<div class="lbl">Turn into</div>${TYPES.filter((t) => t[0] !== 'hr').map(([k, l, icn]) => item(k, ic(icn) + l, k === b.t)).join('')}<hr>${i ? item('up', ic('up') + 'Move up', undefined, '<span class="key">Alt ↑</span>') : ''}${i < blocks.length - 1 ? item('dn', ic('down2') + 'Move down', undefined, '<span class="key">Alt ↓</span>') : ''}${item('dup', ic('copy') + 'Duplicate')}${item('del', ic('trash') + 'Delete')}`, { label: 'Line options', width: 220, click: (v) => {
    closePop(false); keep(); const at = bix(id);
    if (v === 'up') { move(id, at - 1); caret(id, true); } else if (v === 'dn') { move(id, at + 2); caret(id, true); }
    else if (v === 'dup') { const c = block(b.t, b.html, b.done); blocks.splice(at + 1, 0, c); drawEd(); caret(c.id, true); }
    else if (v === 'del') { blocks.splice(at, 1); if (!blocks.length) blocks.push(block('p')); drawEd(); caret(blocks[Math.max(0, at - 1)].id, true); }
    else turn(id, v);
  } });
}
document.addEventListener('keydown', (e) => {
  const t = e.target.closest?.('.ed .tx'); if (!t) return;
  const id = +t.parentElement.dataset.id; const i = bix(id); const b = blocks[i]; const s = getSelection();
  if (e.altKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) { e.preventDefault(); keep(); const to = e.key === 'ArrowUp' ? i - 1 : i + 2; if (to >= 0 && to <= blocks.length) { move(id, to); caret(id, true); } return; }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault(); keep();
    if (!t.textContent && b.t !== 'p') { turn(id, 'p'); return; }
    const r = s.getRangeAt(0); r.deleteContents(); const rest = document.createRange(); rest.selectNodeContents(t); rest.setStart(r.endContainer, r.endOffset);
    const box = document.createElement('div'); box.append(rest.extractContents()); b.html = t.innerHTML;
    const nb = block(['ul', 'ol', 'todo'].includes(b.t) ? b.t : 'p', box.textContent ? box.innerHTML : ''); blocks.splice(i + 1, 0, nb); drawEd(); caret(nb.id);
  } else if (e.key === 'Backspace' && s.isCollapsed && offset(t) === 0) {
    e.preventDefault(); keep();
    if (b.t !== 'p') { b.t = 'p'; drawEd(); caret(id); return; }
    const prev = blocks[i - 1]; if (!prev) return;
    if (prev.t === 'hr') { blocks.splice(i - 1, 1); drawEd(); caret(id); return; }
    const pt = $('.tx', bel(prev.id)); const len = pt.textContent.length; prev.html += b.html; blocks.splice(i, 1); drawEd();
    const nt = $('.tx', bel(prev.id)); nt.focus(); const w = document.createTreeWalker(nt, NodeFilter.SHOW_TEXT); let n; let left = len; const r = document.createRange(); r.selectNodeContents(nt); r.collapse(len === 0);
    while ((n = w.nextNode())) { if (left <= n.length) { r.setStart(n, left); r.collapse(true); break; } left -= n.length; } s.removeAllRanges(); s.addRange(r);
  } else if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !e.shiftKey && s.rangeCount) {
    const up = e.key === 'ArrowUp'; const cr = s.getRangeAt(0).getClientRects()[0]; const tr = t.getBoundingClientRect(); const line = parseFloat(getComputedStyle(t).lineHeight);
    const edge = !cr || (up ? cr.top - tr.top < line * .7 : tr.bottom - cr.bottom < line * .7);
    let j = i + (up ? -1 : 1); while (blocks[j]?.t === 'hr') j += up ? -1 : 1;
    if (edge && blocks[j]) { e.preventDefault(); caret(blocks[j].id, up); }
  }
});
document.addEventListener('input', (e) => {
  const x = e.target;
  if (x.closest?.('.ed .tx')) {
    const id = +x.parentElement.dataset.id; const b = blocks[bix(id)]; b.html = x.innerHTML; const s = x.textContent.replace(/ /g, ' ');
    if (s === '/') { slash(id); return; }
    const m = { '# ': 'h2', '## ': 'h3', '- ': 'ul', '* ': 'ul', '1. ': 'ol', '[] ': 'todo', '[ ] ': 'todo', '> ': 'quote' }; const k = Object.keys(m).find((p) => s.startsWith(p) && offset(x) === p.length);
    if (b.t === 'p' && (k || s === '---')) { b.html = k ? esc(s.slice(k.length)) : ''; b.t = k ? m[k] : 'hr'; if (!k) { turn(id, 'hr'); return; } drawEd(); caret(id); }
    return;
  }
  if (x.id === 'mq') { mq.q = x.value; drawMembers(); }
  if (x.id === 'ft') { F.title = x.value.replace(/\n/g, ' '); $('.f-t').classList.remove('bad'); x.removeAttribute('aria-invalid'); grow(x); }
  if (x.dataset.in) { F[x.dataset.in] = x.value.replace(/[^\d]/g, ''); syncForm(); }
  if (x.dataset.li) { F.items[+x.dataset.li][+x.dataset.c] = x.value; syncForm(); }
});
const grow = (x) => { if (!CSS.supports('field-sizing', 'content')) { x.style.height = 'auto'; x.style.height = x.scrollHeight + 'px'; } };
document.addEventListener('paste', (e) => { if (e.target.closest?.('.ed .tx')) { e.preventDefault(); document.execCommand('insertText', false, e.clipboardData.getData('text/plain').replace(/\s*\n\s*/g, ' ')); } });
document.addEventListener('selectionchange', () => {
  const s = getSelection(); const t = s.rangeCount && s.anchorNode?.parentElement?.closest?.('.ed .tx'); $('.bub')?.remove();
  if (!t || s.isCollapsed || !t.contains(s.focusNode)) return;
  const r = s.getRangeAt(0).getBoundingClientRect(); const b = document.createElement('div'); b.className = 'bub'; b.setAttribute('role', 'toolbar'); b.setAttribute('aria-label', 'Text style');
  b.innerHTML = '<button type="button" data-cmd="bold" aria-label="Bold"><b>B</b></button><button type="button" data-cmd="italic" aria-label="Italic"><i>I</i></button><button type="button" data-cmd="underline" aria-label="Underline"><u>U</u></button><button type="button" data-cmd="strikeThrough" aria-label="Strikethrough"><s>S</s></button>';
  document.body.append(b); b.style.left = Math.max(8, Math.min(r.left + r.width / 2 - b.offsetWidth / 2, innerWidth - b.offsetWidth - 8)) + 'px'; b.style.top = Math.max(8, r.top - b.offsetHeight - 6) + 'px';
});
/* Dragging a line: it fades in place, a small copy follows the pointer, one rule shows where it lands. */
document.addEventListener('pointerdown', (e) => {
  if (e.target.closest('.bub')) { e.preventDefault(); const c = e.target.closest('[data-cmd]'); if (c) { document.execCommand(c.dataset.cmd); keep(); } return; }
  const g = e.target.closest('.grip'); if (!g || e.button) return;
  e.preventDefault(); const el = g.parentElement; const id = +el.dataset.id; const y0 = e.clientY; let on = false; let to = null; let line; let ghost;
  const mv = (v) => {
    if (!on && Math.abs(v.clientY - y0) < 5) return;
    if (!on) { on = true; closePop(false); keep(); el.classList.add('drag'); ed().classList.add('moving'); line = document.createElement('div'); line.className = 'dropl'; ed().append(line); ghost = document.createElement('div'); ghost.className = 'ghost'; ghost.textContent = $('.tx', el).textContent || 'Divider'; document.body.append(ghost); }
    ghost.style.left = v.clientX + 14 + 'px'; ghost.style.top = v.clientY - 14 + 'px';
    const els = $$('.bk'); to = els.length; for (let i = 0; i < els.length; i++) { const r = els[i].getBoundingClientRect(); if (v.clientY < r.top + r.height / 2) { to = i; break; } }
    const er = ed().getBoundingClientRect(); const ref = els[Math.min(to, els.length - 1)].getBoundingClientRect(); line.style.top = (to < els.length ? ref.top : ref.bottom) - er.top + 'px';
    const sc = $('.f-b').getBoundingClientRect(); if (v.clientY > sc.bottom - 30) $('.f-b').scrollTop += 8; if (v.clientY < sc.top + 30) $('.f-b').scrollTop -= 8;
  };
  const up = () => { removeEventListener('pointermove', mv); removeEventListener('pointerup', up); removeEventListener('pointercancel', cancel); if (on) { ghost.remove(); ed().classList.remove('moving'); move(id, to); } else gripMenu(g, id); };
  const cancel = () => { removeEventListener('pointermove', mv); removeEventListener('pointerup', up); removeEventListener('pointercancel', cancel); ghost?.remove(); line?.remove(); el.classList.remove('drag'); ed()?.classList.remove('moving'); };
  addEventListener('pointermove', mv); addEventListener('pointerup', up); addEventListener('pointercancel', cancel);
});

/* ---------- Calendar ---------- */
const CALS = [['Internal meetings', '--h1'], ['External meetings', '--h2'], ['Weekly programs', '--h3'], ['Events', '--h4']];
const off = new Set();
const DUE = [[3, 'Grant due', 1], [5, 'Poster due', 3]];
const EV = [[0, 2, 1, 'Officer sync', '10 to 11 AM', 0], [0, 8, 1.5, 'Launchpad office hours', '4 to 5:30 PM', 2], [1, 5, 1.5, 'Budget review', '1 to 2:30 PM', 0], [1, 9, 1, 'Sponsor call', '5 to 6 PM', 1], [2, 3, 1, 'Design review', '11 AM to noon', 0], [2, 8, 2, 'Buildspace', '4 to 6 PM', 2], [3, 1, 1, 'Mentor breakfast', '9 to 10 AM', 1], [3, 7, 1, 'Design critique', '3 to 4 PM', 0], [3, 10, 2, 'Intro to prototyping', '6 to 8 PM', 3], [4, 2, 1.5, 'Faculty advisor', '10 to 11:30 AM', 1], [4, 6, 1, 'Winter social planning', '2 to 3 PM', 0], [5, 4, 3, 'Hack Saturday', 'Noon to 3 PM', 3]];
function calendarPage() {
  const days = [['Mon', 7], ['Tue', 8], ['Wed', 9], ['Thu', 10], ['Fri', 11], ['Sat', 12], ['Sun', 13]]; const o = (i) => (i < 3 || i > 5 ? 'data-off' : '');
  const hrs = Array.from({ length: 13 }, (_, i) => i + 9).map((h) => `<span style="top:calc(var(--sl)*${h - 8})">${((h + 11) % 12) + 1} ${h < 12 ? 'AM' : 'PM'}</span>`).join('');
  return `<div class="cal"><header class="head"><h1>December <span class="dim">2026</span></h1><button class="btn today" data-act="stub">Today</button><span class="arrows"><button class="ib" data-act="stub" aria-label="Previous week">${ic('left')}</button><button class="ib" data-act="stub" aria-label="Next week">${ic('right')}</button></span>
    <span class="brk"></span><div class="acts"><div class="seg" role="group" aria-label="View"><button aria-pressed="true">Week</button><button aria-pressed="false" data-act="stub">Month</button><button aria-pressed="false" data-act="stub">Agenda</button></div><button class="btn pri make" data-go="event" aria-label="Create">${ic('plus')}Create</button></div></header>
    <div class="cal-b"><aside class="cal-p" aria-label="Calendars"><div class="mm"><div class="mm-h">December</div><div class="mm-g">${monthGrid(2026, 11, new Date(2026, 11, 11), false)}</div></div><h2>Calendars</h2>${CALS.map(([n, h], i) => `<label><input type="checkbox" class="cb" data-cal="${i}" style="--hue:var(${h})" ${off.has(i) ? '' : 'checked'}>${n}</label>`).join('')}</aside>
    <div class="wk"><div class="wk-h"><div class="tz">PT</div>${days.map(([d, n], i) => `<div ${o(i)} class="${n === 11 ? 'now' : ''}">${d}<b>${n}</b></div>`).join('')}</div>
      <div class="wk-a"><span class="lab">All day</span>${days.map((_, i) => `<div ${o(i)} style="min-width:0">${DUE.filter((d) => d[0] === i).map(([, t, c]) => `<div class="due" data-c="${c}" style="--hue:var(${CALS[c][1]})" ${off.has(c) ? 'hidden' : ''}>${ic('flag')}<span>${t}</span></div>`).join('')}</div>`).join('')}</div>
      <div class="wk-s" tabindex="0" aria-label="Week, scrollable"><div class="wk-g"><div class="wk-t">${hrs}</div>${days.map(([, n], i) => `<div class="wk-c ${n === 11 ? 'now' : ''}" ${o(i)}>${EV.filter((e) => e[0] === i).map(([, s, l, t, w, c]) => `<button class="ev ${l <= 1 ? 'short' : ''}" data-c="${c}" data-act="stub" style="--s:${s};--l:${l};--hue:var(${CALS[c][1]})" ${off.has(c) ? 'hidden' : ''}><b>${t}</b><small>${w}</small></button>`).join('')}${n === 11 ? '<div class="nowline" style="top:calc(var(--sl)*8.2)"></div>' : ''}</div>`).join('')}</div></div></div></div></div>`;
}

/* ---------- Home ---------- */
const spark = (pts, hue) => { const mx = Math.max(...pts); const mn = Math.min(...pts); const c = pts.map((p, i) => [i / (pts.length - 1) * 100, 30 - (p - mn) / (mx - mn) * 26]); return `<svg class="spark" viewBox="0 0 100 34" preserveAspectRatio="none" aria-hidden="true"><polyline points="${c.map((p) => p.join()).join(' ')}" fill="none" stroke="var(${hue})" stroke-width="1.750" stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke"/></svg>`; };
function homePage() {
  const B = [['Food & events', 6500, 1609, '--h5'], ['Program supplies', 4800, 1186, '--h1'], ['Travel', 1500, 420, '--h2'], ['Software', 600, 240, '--h4'], ['Printing', 400, 96, '--h3']];
  const row = (a, d, n) => `<div class="li"><span class="t">${a}</span><span class="d">${d}</span><span class="n">${n}</span></div>`;
  return `<div class="page"><header class="head"><h1>Home <span class="dim">Friday, December 11</span></h1><div class="acts"><button class="btn wide" data-act="stub">Edit home</button></div></header>
  <div class="grid">
    <section class="w w2"><h2>Coming up</h2>${[['Winter social', 'Dec 18', '64 going'], ['Pitch practice night', 'Jan 13', '18 going'], ['Resume workshop', 'Jan 19', 'Draft']].map((r) => row(...r)).join('')}</section>
    <section class="w"><h2>Check-in rate</h2><p class="fig">71%</p>${spark([62, 55, 58, 69, 60, 71], '--h2')}<p class="sub">Last six events</p></section>
    <section class="w"><h2>Reflections</h2><p class="fig">47%</p>${spark([40, 46, 35, 52, 41, 47], '--h3')}<p class="sub">Of checked-in guests</p></section>
    <section class="w"><h2>Budget left</h2><p class="fig">$10,249</p><div class="bar"><i style="width:26%;--hue:var(--h6)"></i></div><p class="sub">$3,551 of $13,800 spent</p></section>
    <section class="w"><h2>Pending requests</h2><p class="fig">3</p><p class="sub">$284 waiting for a director</p></section>
    <section class="w w2"><h2>Waiting for you<a href="#" data-act="stub">All requests</a></h2>${[['Banner printing', 'Dec 9', '$92.60'], ['Adapter cables', 'Dec 8', '$41.15'], ['Speaker dinner', 'Dec 6', '$150.25']].map((r) => row(...r)).join('')}</section>
    <section class="w w2"><h2>Recent events<a href="#" data-go="event">All events</a></h2>${[['Hack night', 'Nov 13', '86%', 86], ['Founder fireside', 'Oct 23', '55%', 55], ['Intro to web apps', 'Oct 16', '83%', 83], ['Launchpad demo night', 'Oct 9', '74%', 74]].map(([a, d, n, p]) => `<div class="li"><span class="t">${a}</span><span class="d">${d}</span><span class="bar"><i style="width:${p}%;--hue:var(--h2)"></i></span><span class="n">${n}</span></div>`).join('')}</section>
    <section class="w w2"><h2>Budget by category<a href="#" data-act="stub">Budgets</a></h2>${B.map(([a, t, s, h]) => `<div class="li"><span class="t"><i class="dot" style="--hue:var(${h})"></i>${a}</span><span class="bar"><i style="width:${s / t * 100}%;--hue:var(${h})"></i></span><span class="n">${money(t - s)}</span></div>`).join('')}</section>
  </div></div>`;
}

/* ---------- Clicks and keys ---------- */
const ACT = {
  nav: () => document.body.classList.toggle('nav-open'), stub: () => toast('Not part of this round'), export: () => toast('Not part of this round'), sync: () => toast('Not part of this round'),
  clear: () => { Object.assign(mq, { q: '', campus: 'All campuses', year: 'All years', role: 'Everyone' }); $('#mq').value = ''; drawMembers(); $('#mq').focus(); },
  selclear: () => { mq.sel.clear(); drawMembers(); }, selmail: () => toast(mq.sel.size > 1 ? `${mq.sel.size} emails copied` : 'Email copied'),
  new: () => openForm(), close: closeForm, date: datePop, place: placePop, hosts: hostPop,
  addli: () => { F.items.push(['', '']); redoSec('budget'); $$('[data-li][data-c="0"]').pop().focus(); },
};
document.addEventListener('click', (e) => {
  const t = e.target; if (t.closest('.pop')) return;
  if (document.body.classList.contains('nav-open') && !t.closest('.side') && !t.closest('[data-act=nav]')) { document.body.classList.remove('nav-open'); return; }
  const go = t.closest('[data-go]'); if (go) { e.preventDefault(); const s = go.dataset.go; if (!s) { toast('Not part of this round'); return; } apply({ screen: s }); post({ screen: s }); return; }
  const v = t.closest('.vt'); if (v) { setView(v.dataset.view); return; }
  const sh = t.closest('.sec-h'); if (sh) { const s = sh.closest('.sec'); const o = s.classList.toggle('open'); sh.setAttribute('aria-expanded', String(o)); o ? F.open.add(s.dataset.sec) : F.open.delete(s.dataset.sec); return; }
  const pk = t.closest('[data-pick]'); if (pk) { const k = pk.dataset.pick; pick(pk, LISTS[k], F[k], (x) => { F[k] = x; if (k === 'start' && times.indexOf(x) >= times.indexOf(F.end)) F.end = times[Math.min(times.length - 1, times.indexOf(x) + 2)]; $$('[data-pick]').forEach((b) => { b.textContent = F[b.dataset.pick]; b.setAttribute('aria-label', b.getAttribute('aria-label').replace(/(: | at ).*/, '$1' + F[b.dataset.pick])); }); syncForm(); }, 'Choose'); return; }
  const dl = t.closest('[data-del]'); if (dl) { F.items.splice(+dl.dataset.del, 1); redoSec('budget'); $('.f [data-act=addli]').focus(); return; }
  const fl = t.closest('[data-flt]'); if (fl) { const k = fl.dataset.flt; pick(fl, OPTS[k], mq[k], (x) => { mq[k] = x; drawMembers(); }, 'Filter'); return; }
  const so = t.closest('[data-sort]'); if (so) { const k = so.dataset.sort; if (mq.sort === k) mq.dir *= -1; else { mq.sort = k; mq.dir = 1; } drawMembers(); $(`[data-sort=${k}]`).focus(); return; }
  const a = t.closest('[data-act]'); if (a) { if (a.tagName === 'A') e.preventDefault(); ACT[a.dataset.act]?.(a); return; }
  if (t.id === 'all') { $$('.tb tbody tr').forEach((r) => (t.checked ? mq.sel.add(+r.dataset.id) : mq.sel.delete(+r.dataset.id))); drawMembers(); $('#all').focus(); return; }
  const tr = t.closest('.tb tr[data-id]'); if (tr) toggleSel(+tr.dataset.id);
});
document.addEventListener('change', (e) => {
  const x = e.target;
  if (x.dataset.ask) { F.ask[x.dataset.ask] = x.checked; syncForm(); }
  if (x.dataset.cal) { const i = +x.dataset.cal; x.checked ? off.delete(i) : off.add(i); $$(`.wk [data-c="${i}"]`).forEach((n) => { n.hidden = !x.checked; }); }
  if (x.matches('.bk .cb')) { const b = x.closest('.bk'); blocks[bix(b.dataset.id)].done = x.checked; b.classList.toggle('done', x.checked); }
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && e.target.id === 'ft') { e.preventDefault(); $('[data-act=date]').focus(); }
  if (e.key === 'Enter' && e.target.matches?.('.grip')) { e.preventDefault(); gripMenu(e.target, +e.target.parentElement.dataset.id); }
  if (e.key === ' ' && e.target.matches?.('.grip')) { e.preventDefault(); gripMenu(e.target, +e.target.parentElement.dataset.id); }
  if (e.key === 'Escape' && !e.defaultPrevented) { if (document.body.classList.contains('nav-open')) document.body.classList.remove('nav-open'); else if ($('.f') && !pop) closeForm(); }
  if (e.key === 'Tab' && $('.f[aria-modal=true]') && !pop) {
    const f = $$('.f :is(button, input, textarea, [contenteditable=true], [tabindex="0"])').filter((n) => n.offsetParent && getComputedStyle(n).visibility !== 'hidden'); const a = document.activeElement;
    if (!f.length) return; if (e.shiftKey && (a === f[0] || a === $('.f'))) { e.preventDefault(); f[f.length - 1].focus(); } else if (!e.shiftKey && a === f[f.length - 1]) { e.preventDefault(); f[0].focus(); }
  }
});

addEventListener('message', (e) => { if (e.data?.to === 'screen') apply(e.data.cfg); });
apply(Object.fromEntries(new URLSearchParams(location.hash.slice(1))));
post({ ready: true });
})();
