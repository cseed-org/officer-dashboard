/* Versions 1 to 3 of Members, Requests & Finance and Events with its form.
   Rows and figures are read from today's page, so every version shows the same sample data. */
(() => {
'use strict';
const { $, $$, esc, icon, openPop, item, popOpen, editor } = window.kit;
const { cfg, tell, on } = window.frameApi;
const root = document.documentElement; const page = root.dataset.page; const main = $('#main');
const today = document.createDocumentFragment();
const txt = (s, r) => $(s, r)?.textContent.trim() ?? '';
const phone = () => innerWidth <= 767;
let drawn = 0; // what main shows now: 0 is today's own markup

/* ---------- Sample data, from today's markup ---------- */
const tiles = $$('.stat-tile', main).map((t) => ({ hue: t.dataset.hue, icon: $('.wc-chip', t).innerHTML, label: txt('.wc-title', t), value: txt('.stat-tile-value', t), sub: txt('.stat-tile-sub', t), alert: !!$('.stat-tile-value--alert', t) }));
const DATA = {
  members: () => $$('.people-table tbody tr', main).map((tr) => { const c = tr.cells; const chip = c[6].textContent.trim(); return { av: $('.avatar', tr).textContent, hue: $('.avatar', tr).dataset.hue, name: txt('.person-name', tr), email: c[1].textContent, major: c[2].textContent, year: c[3].textContent, campus: c[4].textContent, joined: c[5].textContent, chip: chip === '—' ? '' : chip }; }),
  finance: () => $$('.bs-table tbody tr', main).map((tr) => { const c = tr.cells; const [num, vendor, type] = txt('.cell-sub', tr).split(' · '); return { title: txt('.cell-title', tr), num, vendor, type, who: c[1].textContent, cat: $('.cat-name', tr).outerHTML, catText: txt('.cat-name', tr), badge: $('.badge', tr).outerHTML, status: txt('.badge', tr), due: c[4].innerHTML.replace('due in ', 'in '), when: txt('time', c[4]), date: $('time', c[4])?.dateTime ?? '', total: c[5].textContent, cents: Math.round(parseFloat(c[5].textContent.replace(/[$,]/g, '')) * 100) }; }),
  event: () => $$('.bs-table tbody tr', main).map((tr) => { const c = tr.cells; return { title: txt('.cell-title', tr), place: txt('.cell-sub', tr), when: c[1].textContent, host: c[2].textContent, badge: $('.badge', tr).outerHTML, status: txt('.badge', tr), going: c[4].textContent, hand: c[5].textContent }; }),
};
const rows = DATA[page]();
const chips = $$('main .chip').map((c) => { const n = txt('.chip-count', c); return [c.firstChild.textContent, n]; });
const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1);
const money = (c) => '$' + (c / 100).toLocaleString('en-US', { minimumFractionDigits: 2 });

/* ---------- What each page is made of ---------- */
const state = { q: '', campus: '', year: '', officer: '', scope: 'all', status: 'any status', sort: 'newest', show: 'all', filters: false };
const opt = (list, val) => list.map(([v, l]) => `<option value="${esc(v)}"${v === val ? ' selected' : ''}>${esc(l)}</option>`).join('');
const sel = (key, label, list) => `<label class="vsel${list[0][0] !== state[key] ? ' is-set' : ''}"><span class="visually-hidden">${label}</span><select class="select" data-k="${key}">${opt(list, state[key])}</select>${icon('chevronDown', 12)}</label>`;
const search = (label, ph) => `<label class="vsearch"><span class="visually-hidden">${label}</span>${icon('search', 14)}<input class="input" type="search" data-k="q" placeholder="${ph}" value="${esc(state.q)}"></label>`;
const seg = (key, label, list) => `<div class="segmented" role="group" aria-label="${label}">${list.map(([v, l]) => `<button type="button" class="segment" data-set="${key}" data-val="${v}" aria-pressed="${state[key] === v}">${l}</button>`).join('')}</div>`;
const uniq = (k) => [...new Set(rows.map((r) => r[k]))].sort().map((v) => [v, v]);
const isSet = () => state.q || state.campus || state.year || (state.officer && cfg.v !== 3);

const PAGES = {
  members: {
    title: 'Members', count: '214', hue: 'blue', ic: 'users', card: 'Directory', aside: 'Synced Dec 9, 6:00 AM',
    actions: () => '<button type="button" class="btn" data-quiet>Export CSV</button><button type="button" class="btn" data-quiet>Sync now</button>',
    views: [['officer', '', 'Everyone'], ['officer', 'Officer', 'Officers'], ['officer', 'Former', 'Former']],
    search: () => search('Search members', 'Name or email'),
    filters: (v) => sel('campus', 'Campus', [['', 'All campuses'], ...uniq('campus')]) + sel('year', 'Graduation year', [['', 'All years'], ...uniq('year')]) + (v === 3 ? '' : sel('officer', 'Has been officer', [['', 'Everyone'], ['Officer', 'Officers'], ['Former', 'Former officers']])),
    rows: () => rows.filter((r) => (r.name + r.email).toLowerCase().includes(state.q.toLowerCase()) && (!state.campus || r.campus === state.campus) && (!state.year || r.year === state.year) && (!state.officer || r.chip === state.officer)),
    cols: [['Name', '26%'], ['UW email', '25%'], ['Major', '19%'], ['Grad year', '9%', 'num'], ['Campus', '9%', 'md'], ['Joined', '11%', 'lg'], ['Officer', '96px']],
    row: (r) => `<td class="c-main"><span class="avatar avatar--sm" data-hue="${r.hue}" aria-hidden="true">${r.av}</span><button type="button" class="vname" data-quiet>${esc(r.name)}</button><span class="on-ph">${esc(r.major)}, ${r.year}</span></td><td class="c-2">${esc(r.email)}</td><td>${esc(r.major)}</td><td class="num">${r.year}</td><td class="md">${r.campus}</td><td class="lg num-l">${r.joined}</td><td class="c-end">${r.chip ? `<span class="people-chip${r.chip === 'Former' ? ' people-chip--ghost' : ''}"${r.chip === 'Officer' ? ' data-hue="blue"' : ''}>${r.chip}</span>` : ''}</td>`,
    foot: (n) => `<span role="status">${n === rows.length ? '1–25 of 214' : `${n} of 214`}</span><span class="vfoot-b"><button type="button" class="btn btn--small" disabled>Previous</button><button type="button" class="btn btn--small" data-quiet>Next</button></span>`,
    unit: 'members',
  },
  finance: {
    title: 'Requests &amp; Finance', hue: 'amber', ic: 'inbox', card: 'Requests', stats: true,
    actions: () => `<button type="button" class="btn btn--primary" data-quiet>${icon('plus', 16)}<span>New request</span></button>`,
    tabs: ['Requests', 'Budgets', 'Reports', 'Fiscal periods'],
    search: () => search('Search requests', 'Title, vendor or #'),
    filters: () => seg('scope', 'Whose requests', [['mine', 'Mine'], ['all', 'All officers']]) + sel('sort', 'Sort', [['newest', 'Newest first'], ['deadline', 'Needed by, soonest first']]),
    chips: true,
    rows: () => { let l = rows.filter((r) => (r.title + r.vendor + r.num).toLowerCase().includes(state.q.toLowerCase()) && (state.status === 'any status' || r.status.endsWith(state.status.replace(/s$/, ''))) && (state.scope === 'all' || r.who === 'Jordan Lee')); if (state.sort === 'deadline') l = [...l].sort((a, b) => (a.date || '9').localeCompare(b.date || '9')); return l; },
    cols: [['Request', '23.5%'], ['Vendor', '11%', 'md'], ['Requester', '9.5%'], ['Category · fund', '22.5%', 'cat'], ['Status', '13%'], ['Needed by', '13%'], ['Total', '7.5%', 'num']],
    row: (r) => `<td class="c-main"><button type="button" class="vname" data-quiet title="${esc(r.num)}, ${esc(r.type)}">${esc(r.title)}</button>${r.type === 'reimbursement' ? '<span class="vtag">Reimbursement</span>' : ''}<span class="on-ph">${esc(r.vendor)} · ${esc(r.who)}${r.when ? ` · by ${r.when}` : ''}</span></td><td class="md">${esc(r.vendor)}</td><td>${esc(r.who)}</td><td class="cat" title="${esc(r.catText)}">${r.cat}</td><td class="c-sub">${r.badge.replace(`>${r.status}<`, ` title="${cap(r.status)}">${cap(r.status.replace(/^.+ — /, ''))}<`)}</td><td class="vdue">${r.due}</td><td class="num c-end">${r.total}</td>`,
    foot: (n, l) => `<span role="status">${n} request${n === 1 ? '' : 's'} · ${money(l.reduce((a, r) => a + r.cents, 0))} total</span>`,
    unit: 'requests',
  },
  event: {
    title: 'Events', hue: 'blue', ic: 'calendar', card: 'All events', stats: true,
    actions: () => `<button type="button" class="btn vhide-ph" data-quiet>${icon('upload', 16)}Import CSV</button><button type="button" class="btn btn--primary" data-form>${icon('plus', 16)}<span>New event</span></button>`,
    views: [['show', 'all', 'List'], ['show', 'month', 'Month', 1], ['show', 'week', 'Week', 1]],
    search: () => search('Search events', 'Name or location'),
    filters: (v) => (v === 3 ? '' : seg('show', 'Event view', [['all', 'List'], ['month', 'Month'], ['week', 'Week']])),
    rows: () => rows.filter((r) => (r.title + r.place).toLowerCase().includes(state.q.toLowerCase())),
    cols: [['Event', '27%'], ['When', '20%'], ['Place', '17%', 'md'], ['Host', '17%'], ['Status', '10%'], ['Registered', '96px', 'num'], ['Handoff', '13%', 'lg']],
    row: (r) => `<td class="c-main"><button type="button" class="vname" data-quiet>${esc(r.title)}</button><span class="on-ph">${esc(r.when)} · ${esc(r.place)}</span></td><td class="vnum">${esc(r.when)}</td><td class="md">${esc(r.place)}</td><td>${esc(r.host)}</td><td class="c-sub">${r.badge}</td><td class="num c-end">${esc(r.going)}</td><td class="lg vmuted">${esc(r.hand)}</td>`,
    foot: (n) => `<span role="status">${n} event${n === 1 ? '' : 's'} · 2 upcoming</span>`,
    unit: 'events',
  },
};
const P = PAGES[page];

/* ---------- Shared pieces ---------- */
const statsHtml = () => (P.stats ? `<section class="vstats" aria-label="Summary">${tiles.map((t) => `<div class="wc wc--nolink" data-hue="${t.hue}"><span class="wc-chip" aria-hidden="true">${t.icon}</span><span class="vst-l">${t.label}</span><span class="vst-v${t.alert ? ' is-alert' : ''}">${t.value}</span><span class="vst-s">${t.sub}</span></div>`).join('')}</section>` : '');
const chipsHtml = () => (P.chips ? `<div class="vchips" role="group" aria-label="Filter by status">${chips.map(([l, n]) => `<button type="button" class="chip" data-set="status" data-val="${l}" aria-pressed="${state.status === l}">${cap(l)}<span class="chip-count">${n}</span></button>`).join('')}</div>` : '');
const toolsHtml = (v) => `<form class="vtools" role="search">${P.search()}<button type="button" class="btn vfbtn" data-filters aria-expanded="${state.filters}" aria-controls="vfilters">${icon('sliders', 16)}Filters</button><div class="vfilters${state.filters ? ' is-open' : ''}" id="vfilters">${P.filters(v)}<button type="button" class="linkish vclear" data-clear${isSet() ? '' : ' hidden'}>Clear filters</button></div>${v !== 2 && P.aside ? `<span class="vnote">${P.aside}</span>` : ''}</form>`;
const tableHtml = () => { const l = P.rows(); return l.length ? `<table class="vt"><caption class="visually-hidden">${P.title}</caption><colgroup>${P.cols.map(([, w, c]) => `<col style="width:${w}"${['md', 'lg', 'cat'].includes(c) ? ` class="${c}"` : ''}>`).join('')}</colgroup><thead><tr>${P.cols.map(([n, , c]) => `<th scope="col"${c ? ` class="${c}"` : ''}>${n}</th>`).join('')}</tr></thead><tbody>${l.map((r) => `<tr>${P.row(r)}</tr>`).join('')}</tbody></table>` : `<div class="vempty"><p>No ${P.unit} match.</p><button type="button" class="btn btn--small" data-clear>Clear filters</button></div>`; };
const footHtml = () => { const l = P.rows(); return `<div class="vfoot">${P.foot(l.length, l)}</div>`; };
const tabsHtml = () => (P.tabs ? `<div class="tabs vtabs" role="tablist" aria-label="Finance">${P.tabs.map((t, i) => `<button type="button" role="tab" class="tab" aria-selected="${!i}" data-quiet>${t}</button>`).join('')}</div>` : '');
const pill = () => { const l = P.tabs ? P.tabs.map((t, i) => [t, !i, 'data-soon']) : (P.views || []).map(([k, val, t, soon]) => [t, state[k] === val, soon ? 'data-soon' : `data-set="${k}" data-val="${val}"`]); return `<div class="oc-tabs" role="group" aria-label="View"><span class="oc-tabs-ind" aria-hidden="true"></span>${l.map(([t, p, a]) => `<button type="button" class="oc-tab" aria-pressed="${p}" ${a}>${t}</button>`).join('')}</div>`; };

const LAYOUT = {
  1: () => `<header class="page-header"><h1>${P.title}</h1><div class="action-row">${P.actions()}</div></header>${tabsHtml()}${statsHtml()}${page === 'members' ? `<section class="people-card vcard" aria-label="Members">${toolsHtml(1)}<div class="vlist">${tableHtml()}</div>${footHtml()}</section>` : `<section class="vopen" aria-label="${P.card}">${toolsHtml(1)}${chipsHtml()}<div class="vlist">${tableHtml()}</div>${footHtml()}</section>`}`,
  2: () => `<header class="page-header"><h1>${P.title}</h1><div class="action-row">${P.actions()}</div></header>${tabsHtml()}${statsHtml()}<section class="wc wc--nolink vcard" data-hue="${P.hue}" aria-labelledby="vch"><header class="wc-head"><span class="wc-chip" aria-hidden="true">${icon(P.ic, 14)}</span><h2 class="wc-title" id="vch">${P.card}</h2><span class="wc-aside">${P.aside || ''}</span></header>${toolsHtml(2)}${chipsHtml()}<div class="vlist">${tableHtml()}</div>${footHtml()}</section>`,
  3: () => `<div class="orgcal vcal" data-page-kind="${page}"><div class="oc-tb"><div class="oc-tb-title"><h1 class="orgcal-period">${P.title}${P.count ? ` <span class="oc-tb-y">${P.count}</span>` : ''}</h1></div><div class="oc-tb-end">${pill()}${P.actions().replace(/class="btn( btn--primary)?/g, (m, p) => (p ? 'class="btn btn--primary oc-new' : 'class="oc-tbtn'))}</div></div>${statsHtml()}${toolsHtml(3)}${chipsHtml()}<div class="vlist" tabindex="0" role="region" aria-label="${P.card}">${tableHtml()}</div>${footHtml()}</div>`,
};

function slide(animate) {
  const bar = $('.oc-tabs', main); if (bar) { const b = $('[aria-pressed=true]', bar); if (b) { bar.style.setProperty('--x', b.offsetLeft + 'px'); bar.style.setProperty('--w', b.offsetWidth + 'px'); if (animate) requestAnimationFrame(() => { bar.dataset.ready = ''; }); } }
}
function refresh() { // filters changed: redraw the rows only, so typing keeps its place
  const l = $('.vlist', main); l.innerHTML = tableHtml(); $('.vfoot', main).outerHTML = footHtml();
  $$('[data-set]', main).forEach((b) => b.setAttribute('aria-pressed', String(state[b.dataset.set] === b.dataset.val)));
  $$('select[data-k]', main).forEach((s) => { s.value = state[s.dataset.k]; s.parentElement.classList.toggle('is-set', s.selectedIndex > 0); });
  const q = $('[data-k=q]', main); if (q && q.value !== state.q) q.value = state.q;
  $$('.vclear', main).forEach((b) => { b.hidden = !isSet(); }); slide(true);
}
function show(v) {
  if (v === drawn && (v === 0 || $('.vx', main))) return;
  closeForm(true);
  $$('link[data-when]').forEach((l) => { l.media = +l.dataset.when === v ? 'all' : 'not all'; });
  if (drawn === 0) today.append(...main.childNodes); else main.replaceChildren();
  if (v === 0) main.append(today); else { const d = document.createElement('div'); d.className = 'vx'; d.dataset.v = v; d.innerHTML = LAYOUT[v](); main.append(d); slide(true); }
  drawn = v; scrollTo(0, 0);
  if (page === 'event') { if (v) openForm(true); else window.frameApi.showToday(); }
}

/* ---------- New event ---------- */
const TEAMS = ['Build', 'Coordination', 'Design', 'Events', 'Operations'];
const PEOPLE = [['Ava Romero', 'AR', 'teal'], ['Jordan Lee', 'JL', 'violet'], ['Marcus Chen', 'MC', 'amber'], ['Priya Shah', 'PS', 'green'], ['Riley Park', 'RP', 'coral'], ['Sam Rivera', 'SR', 'blue']];
const PIECES = ['Poster', 'Instagram post', 'Slides', 'Table signs'];
const NOTES = [['p', 'Three founders talk through their first twelve months: what they built, what broke, and what they would do again.'], ['ul', 'Doors at 5:45, talk at 6'], ['ul', 'Questions from the room after 45 minutes'], ['ul', 'Pizza and introductions until 8']];
let F = null; let opened = {};
const fresh = () => { F = { name: 'Founder fireside: the first year', date: '2027-01-14', start: '18:00', end: '20:00', tentative: false, to: '', place: 'The Nest, Room 250', lead: 'Jordan Lee', teams: ['Events'], co: ['Ava Romero', 'Priya Shah'], cap: '80', budget: '', fund: 'GEN', design: true, pieces: ['Poster'], due: '2027-01-07', cover: '' }; editor.reset(NOTES); };
fresh();
const day = (d) => (d ? new Date(d + 'T12:00').toLocaleDateString('en-US', { weekday: 'short', month: 'short', day: 'numeric' }) : 'Pick a date');
const time = (t) => (t ? new Date('2027-01-01T' + t).toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' }) : 'Time');
const face = (n) => { const p = PEOPLE.find((x) => x[0] === n); return `<span class="avatar avatar--sm" data-hue="${p[2]}" aria-hidden="true">${p[1]}</span>`; };
const SUM = {
  details: () => [F.co.length ? `${F.co.length} co-host${F.co.length > 1 ? 's' : ''}` : '', F.cap ? `${F.cap} people` : 'No limit', F.cover ? 'Cover added' : ''].filter(Boolean).join(', '),
  budget: () => (F.budget ? `${money(+F.budget * 100)} estimated` : 'None yet'),
  design: () => (F.design ? (F.pieces.length ? `${F.pieces.length} piece${F.pieces.length > 1 ? 's' : ''}, by ${day(F.due).split(', ')[1]}` : 'Needs design') : 'Not needed'),
};
const fld = (id, label, body, cls = '') => `<div class="field ${cls}"><label class="field-label" for="${id}">${label}</label>${body}</div>`;
const fsel = (id, key, list) => `<span class="vsel"><select class="select" id="${id}" data-f="${key}">${opt(list.map((x) => [x, x]), F[key])}</select>${icon('chevronDown', 12)}</span>`;
const coBtn = () => `<button type="button" class="vpick" id="f-co" data-co aria-haspopup="menu" aria-expanded="false" aria-label="Co-hosts: ${F.co.join(', ') || 'none'}"><span class="vpick-t">${F.co.length ? F.co.map((n) => `<span>${face(n)}${n}</span>`).join('') : '<span class="vmuted">Add co-hosts</span>'}</span>${icon('chevronDown', 12)}</button>`;
const BODY = {
  details: () => `<div class="field"><span class="field-label">Co-hosts</span>${coBtn()}</div><div class="vg2">${fld('f-cap', 'Capacity', `<input class="input" id="f-cap" type="number" min="1" inputmode="numeric" data-f="cap" value="${F.cap}" placeholder="No limit">`)}<div class="field"><span class="field-label">Cover image</span><label class="btn vfile"><input type="file" class="visually-hidden" accept="image/jpeg,image/png,image/webp" data-cover aria-label="Cover image">${icon('upload', 14)}<span>${F.cover ? esc(F.cover) : 'Choose image'}</span></label></div></div>`,
  budget: () => `<div class="vg2">${fld('f-bud', 'Estimated cost', `<span class="vmoney"><span aria-hidden="true">$</span><input class="input" id="f-bud" type="number" min="0" inputmode="decimal" data-f="budget" value="${F.budget}" placeholder="0"></span>`)}${fld('f-fund', 'Fund', fsel('f-fund', 'fund', ['GEN', 'GR-BUILDSPACE', 'GR-BUILDHER']))}</div>`,
  design: () => `<label class="check"><input type="checkbox" data-f="design"${F.design ? ' checked' : ''}><span>Needs design</span></label>${F.design ? `<div class="vg2 vg2--pieces"><div class="field"><span class="field-label" id="f-pl">Pieces</span><div class="vtog" role="group" aria-labelledby="f-pl">${PIECES.map((p) => `<button type="button" class="chip" data-piece="${p}" aria-pressed="${F.pieces.includes(p)}">${p}</button>`).join('')}</div></div>${fld('f-due', 'Needed by', `<input class="input" id="f-due" type="date" data-f="due" value="${F.due}">`)}</div>` : ''}`,
};
const SECS = [['details', 'Details', 'textLines', 'violet'], ['budget', 'Budget', 'wallet', 'green'], ['design', 'Design request', 'inbox', 'coral']];
const secHtml = ([k, l, ic, hue]) => `<section class="vsec${opened[k] ? ' is-open' : ''}" data-sec="${k}" data-hue="${hue}"><h3><button type="button" data-toggle="${k}" aria-expanded="${!!opened[k]}" aria-controls="vs-${k}">${icon('chevronRight', 14)}<span class="wc-chip" aria-hidden="true">${icon(ic, 14)}</span><span class="vsec-l">${l}</span><span class="vsec-s">${SUM[k]()}</span></button></h3><div class="vsec-b" id="vs-${k}"><div><div class="vsec-i">${BODY[k]()}</div></div></div></section>`;
const teamsHtml = () => `<div class="vtog" role="group" aria-labelledby="f-tl">${TEAMS.map((t) => `<button type="button" class="chip" data-team="${t}" aria-pressed="${F.teams.includes(t)}">${t}</button>`).join('')}</div>`;
const notesHtml = () => '<div class="rt rt-field vnotes"><div class="ved rt-doc"></div></div>';
const tent = () => `<label class="check vtent"><input type="checkbox" data-f="tentative"${F.tentative ? ' checked' : ''}><span>No set date yet</span></label>`;
const whenHtml = () => (F.tentative
  ? `${fld('f-date', 'Earliest date', `<input class="input" id="f-date" type="date" data-f="date" value="${F.date}">`)}${fld('f-to', 'Latest date', `<input class="input" id="f-to" type="date" data-f="to" value="${F.to}">`)}`
  : `${fld('f-date', 'Date', `<input class="input" id="f-date" type="date" data-f="date" value="${F.date}">`)}${fld('f-s', 'Starts', `<input class="input" id="f-s" type="time" data-f="start" value="${F.start}">`)}${fld('f-e', 'Ends', `<input class="input" id="f-e" type="time" data-f="end" value="${F.end}">`)}`);
const essentials = () => `<div class="field" data-name><label class="field-label" for="f-n">Event name</label><input class="input" id="f-n" type="text" maxlength="200" data-f="name" value="${esc(F.name)}" aria-describedby="f-ne"><p class="field-error" id="f-ne" hidden>Give the event a name.</p></div>
  <div class="vwhen${F.tentative ? ' is-range' : ''}">${whenHtml()}</div>${tent()}
  <div class="vg2">${fld('f-p', 'Location', `<input class="input" id="f-p" type="text" maxlength="200" data-f="place" value="${esc(F.place)}">`)}${fld('f-l', 'Lead', fsel('f-l', 'lead', PEOPLE.map((p) => p[0])))}</div>
  <div class="field"><span class="field-label" id="f-tl">Host teams</span>${teamsHtml()}</div>`;
const nat = (key, type, label, shown) => `<label class="oc-chip oc-chip--native"><span class="visually-hidden">${label}</span><input type="${type}" data-f="${key}" value="${F[key]}"><span data-shown="${key}">${shown}</span></label>`;
const ocRow = (ic, label, body) => `<div class="oc-ed-row"><span class="oc-ed-ri" title="${label}">${icon(ic, 16)}</span><div class="oc-ed-rb">${body}</div></div>`;
const FORM = {
  1: () => `<div class="vf-b"><div class="vess">${essentials()}</div><div class="vsecs">${SECS.map(secHtml).join('')}</div><div class="field vdesc"><span class="field-label">Description</span>${notesHtml()}</div></div>`,
  2: () => `<div class="vf-b"><div class="wc wc--nolink vess">${essentials()}</div>${SECS.map((s) => secHtml(s).replace('class="vsec', 'class="wc wc--nolink vsec')).join('')}<div class="wc wc--nolink vdesc" data-hue="blue"><header class="wc-head"><span class="wc-chip" aria-hidden="true">${icon('textLines', 14)}</span><h3 class="wc-title">Description</h3></header>${notesHtml()}</div></div>`,
  3: () => `<div class="vf-b oc-ed"><div class="oc-ed-title" data-name><label class="visually-hidden" for="f-n">Event name</label><input class="oc-ed-title-input" id="f-n" maxlength="200" data-f="name" value="${esc(F.name)}" placeholder="Event name" aria-describedby="f-ne"><p class="field-error" id="f-ne" hidden>Give the event a name.</p></div>
    ${ocRow('calendar', 'When', `<div class="oc-chips">${F.tentative ? `${nat('date', 'date', 'Earliest date', day(F.date))}<span class="oc-chip-sep">to</span>${nat('to', 'date', 'Latest date', day(F.to))}` : `${nat('date', 'date', 'Date', day(F.date))}${nat('start', 'time', 'Starts', time(F.start))}<span class="oc-chip-sep">to</span>${nat('end', 'time', 'Ends', time(F.end))}`}${tent()}</div>`)}
    ${ocRow('pin', 'Location', `<input class="oc-ed-line" aria-label="Location" data-f="place" value="${esc(F.place)}" placeholder="Add a location">`)}
    ${ocRow('user', 'Lead', `<label class="oc-chip oc-chip--select"><span class="vmuted">Lead</span><select aria-label="Lead" data-f="lead">${opt(PEOPLE.map((p) => [p[0], p[0]]), F.lead)}</select>${icon('chevronDown', 12)}</label>`)}
    ${ocRow('users', 'Host teams', `<span class="visually-hidden" id="f-tl">Host teams</span>${teamsHtml()}`)}
    <div class="vsecs">${SECS.map(secHtml).join('')}</div>${ocRow('textLines', 'Description', notesHtml())}</div>`,
};
function openForm(quiet) {
  if ($('.vdlg')) return;
  const v = drawn; const d = document.createElement('dialog'); d.className = 'vdlg'; d.dataset.v = v; d.dataset.view = cfg.view; d.setAttribute('aria-labelledby', 'vdt'); if (quiet) d.dataset.quiet = '';
  d.innerHTML = `<header class="vf-h"><h2 id="vdt" tabindex="-1">New event</h2><div class="vview" role="group" aria-label="Open the form">${[['center', 'center', 'In the centre'], ['side', 'panel-right', 'At the side']].map(([k, ic, l]) => `<button type="button" class="icon-btn" data-view-to="${k}" aria-pressed="${cfg.view === k}" aria-label="${l}" title="${l}">${icon(ic, 16)}</button>`).join('')}</div><button type="button" class="icon-btn" data-close aria-label="Close">${icon('close', 18)}</button></header><form class="vform" novalidate>${FORM[v]()}<footer class="vf-f"><span class="vf-note">Draft. Only saved here until you publish in Luma.</span><button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn btn--primary">Save draft</button></footer></form>`;
  document.body.append(d); editor.mount($('.ved', d)); d.showModal(); $('#vdt').focus({ preventScroll: true });
  d.addEventListener('cancel', (e) => { e.preventDefault(); if (!popOpen()) closeForm(); });
  d.addEventListener('pointerdown', (e) => { if (e.target === d) { const r = d.getBoundingClientRect(); if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) closeForm(); } });
  d.addEventListener('submit', (e) => { e.preventDefault(); save(); });
}
function closeForm(quiet) { const d = $('.vdlg'); if (!d) return; editor.keep(); d.close(); d.remove(); if (!quiet) $('[data-form]')?.focus(); }
function sync(k) { $$('[data-sec]', $('.vdlg')).forEach((s) => { $('.vsec-s', s).textContent = SUM[s.dataset.sec](); }); if (k) $(`#vs-${k} .vsec-i`).innerHTML = BODY[k](); }
function redrawForm(focus) { editor.keep(); const d = $('.vdlg'); const b = $('.vf-b', d); const top = b.scrollTop; b.outerHTML = FORM[drawn](); editor.mount($('.ved', d)); $('.vf-b', d).scrollTop = top; if (focus) $(focus, d)?.focus(); }
function save() {
  const bad = !F.name.trim(); const n = $('#f-n'); $('#f-ne').hidden = !bad; $('[data-name]').classList.toggle('field--error', bad); if (bad) { n.setAttribute('aria-invalid', 'true'); n.focus(); return; }
  rows.unshift({ title: F.name, place: F.place, when: F.tentative ? `${day(F.date).split(', ')[1]}${F.to ? ` to ${day(F.to).split(', ')[1]}` : ''}` : `${day(F.date).split(', ')[1]} · ${time(F.start)}`, host: `${F.teams.join(', ')} · ${F.lead}`, badge: '<span class="badge badge--neutral" data-hue="" data-status="draft">Draft</span>', status: 'Draft', going: F.cap ? `0 / ${F.cap}` : '0', hand: 'Not started' });
  closeForm(); refresh(); toast('Draft saved'); fresh(); opened = {};
}
let tt; function toast(m) { $('.vtoast')?.remove(); const t = document.createElement('div'); t.className = 'vtoast'; t.setAttribute('role', 'status'); t.textContent = m; ($('dialog[open]') || document.body).append(t); clearTimeout(tt); tt = setTimeout(() => t.remove(), 2600); }

/* ---------- Events ---------- */
document.addEventListener('click', (e) => {
  const b = e.target.closest('.vx button, .vdlg button'); if (!b) return; const D = b.dataset;
  if ('set' in D) { state[D.set] = D.val; refresh(); if (D.set === 'show' && D.val !== 'all') { toast('Month and week stay as they are today'); state.show = 'all'; refresh(); } }
  else if ('clear' in D) { Object.assign(state, { q: '', campus: '', year: '', officer: '', status: 'any status', scope: 'all' }); refresh(); $('[data-k=q]', main)?.focus(); }
  else if ('filters' in D) { state.filters = !state.filters; b.setAttribute('aria-expanded', String(state.filters)); $('#vfilters').classList.toggle('is-open', state.filters); }
  else if ('form' in D) openForm();
  else if ('close' in D) closeForm();
  else if ('viewTo' in D) { cfg.view = D.viewTo; $('.vdlg').dataset.view = cfg.view; $$('[data-view-to]').forEach((x) => x.setAttribute('aria-pressed', String(x.dataset.viewTo === cfg.view))); tell({ view: cfg.view }); }
  else if ('toggle' in D) { const o = opened[D.toggle] = !opened[D.toggle]; b.setAttribute('aria-expanded', String(o)); b.closest('.vsec').classList.toggle('is-open', o); if (o) setTimeout(() => b.closest('.vsec')?.scrollIntoView({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' }), 190); }
  else if ('team' in D) { F.teams = F.teams.includes(D.team) ? F.teams.filter((t) => t !== D.team) : [...F.teams, D.team]; b.setAttribute('aria-pressed', String(F.teams.includes(D.team))); }
  else if ('piece' in D) { F.pieces = F.pieces.includes(D.piece) ? F.pieces.filter((t) => t !== D.piece) : [...F.pieces, D.piece]; b.setAttribute('aria-pressed', String(F.pieces.includes(D.piece))); sync(); }
  else if ('co' in D) openPop(b, PEOPLE.filter((p) => p[0] !== F.lead).map((p) => item(p[0], face(p[0]) + p[0], { on: F.co.includes(p[0]), box: 1 })).join(''), { label: 'Co-hosts', width: 240, stay: true, click: (v, it) => { F.co = F.co.includes(v) ? F.co.filter((n) => n !== v) : [...F.co, v]; it.setAttribute('aria-checked', String(F.co.includes(v))); const t = document.createElement('div'); t.innerHTML = coBtn(); $('.vpick-t').innerHTML = $('.vpick-t', t).innerHTML; b.setAttribute('aria-label', $('button', t).getAttribute('aria-label')); sync(); } });
  else if ('soon' in D || 'quiet' in D) toast('Not part of this round');
});
document.addEventListener('input', (e) => { const x = e.target; if (x.dataset.k === 'q' && x.closest('.vx')) { state.q = x.value; refresh(); } if (x.dataset.f && x.type !== 'checkbox') { F[x.dataset.f] = x.value; const s = $(`[data-shown="${x.dataset.f}"]`); if (s) s.textContent = x.type === 'date' ? day(x.value) : time(x.value); if (x.dataset.f === 'name' && x.value.trim()) { $('#f-ne').hidden = true; x.removeAttribute('aria-invalid'); $('[data-name]').classList.remove('field--error'); } if (x.dataset.f === 'lead') { F.co = F.co.filter((n) => n !== x.value); sync('details'); } else if ($('.vdlg')) sync(); } });
document.addEventListener('change', (e) => { const x = e.target; if (x.matches('select[data-k]')) { state[x.dataset.k] = x.value; refresh(); } if (x.type === 'checkbox' && x.dataset.f) { F[x.dataset.f] = x.checked; if (x.dataset.f === 'tentative') redrawForm('[data-f=tentative]'); else { sync('design'); $('[data-f=design]').focus(); } } if ('cover' in x.dataset) { F.cover = x.files[0]?.name || ''; sync('details'); } });
/* A date or time chip opens the browser's own picker anywhere you click it, as in the calendar's form. */
document.addEventListener('click', (e) => { if (e.target.matches('.oc-chip--native input')) try { e.target.showPicker(); } catch (x) { /* older browser: typing still works */ } });
addEventListener('resize', () => slide(false));

on((c, was) => { show(c.v); const d = $('.vdlg'); if (d && was.view && c.view !== was.view) { d.dataset.view = c.view; $$('[data-view-to]').forEach((x) => x.setAttribute('aria-pressed', String(x.dataset.viewTo === c.view))); } });
if (cfg.v === 0 && page === 'event') window.frameApi.showToday();
})();
