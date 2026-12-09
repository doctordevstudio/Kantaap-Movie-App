'use strict';
/* ---------- shared dialogs ---------- */
function shortId(s) { s = esc(s); return s.length > 14 ? s.slice(0, 12) + '\u2026' : s; }
function userLink(id) { return h('a', { href: '#', class: 'mono', onclick: function (e) { e.preventDefault(); userModal(id); } }, shortId(id)); }
function statusTag(s) { var c = { approved: 'ok', verified: 'ok', failed: 'bad', expired: 'bad', submitted: 'warn', awaiting: 'info', bound: 'info', created: 'info' }[s] || ''; return h('span', { class: 'tag ' + c }, s); }

async function userModal(id) {
  try {
    var j = await api('GET', '/users/' + id), u = j.user, m;
    var delta = h('input', { type: 'number', placeholder: 'amount', style: { width: '120px' } }), note = h('input', { type: 'text', placeholder: 'note (optional)' });
    function adj(sign) {
      var n = Math.abs(Number(delta.value || 0)) * sign;
      if (!n) return toast('Enter an amount', true);
      act(null, async function () { var r = await api('POST', '/users/' + id + '/credit', { delta: n, note: note.value }); toast('Balance is now ' + r.credit); m.close(); userModal(id); });
    }
    var days = Object.keys(j.days || {}).sort().reverse();
    var body = h('div', null,
      h('div', { class: 'cards' },
        h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Credits'), h('div', { class: 'n', style: { fontSize: '1.6rem', fontWeight: 800 } }, fmtN(u.credit))),
        h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Registered'), h('div', null, fmtT(u.created))),
        h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Last active'), h('div', null, fmtT(u.lastSeen))),
        h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Earned / bought'), h('div', null, fmtN(u.earned), ' / ', fmtN(u.purchased)))),
      h('p', null, h('span', { class: 'mono' }, u.id), ' \u00b7 IP ', u.ip || '-', ' \u00b7 app v', u.ver || '-', ' \u00b7 ', u.model || '', u.banned ? h('span', { class: 'tag bad' }, ' blocked: ' + (u.banReason || '')) : null),
      (u.flags || []).length ? h('p', null, 'Flags: ', u.flags.map(function (f) { return h('span', { class: 'tag warn' }, f); })) : null,
      h('p', { class: 'muted' }, 'Browsers bound: ', (u.browsers || []).length, ' \u00b7 key re-bindings: ', u.rebinds || 0),
      h('div', { class: 'row' }, delta, note, h('button', { class: 'btn pri', onclick: function () { adj(1); } }, 'Add credits'), h('button', { class: 'btn bad', onclick: function () { adj(-1); } }, 'Deduct'),
        h('button', { class: 'btn ' + (u.banned ? '' : 'bad'), onclick: function () {
          act(null, async function () { await api('POST', '/users/' + id + '/ban', { banned: !u.banned, reason: 'blocked by owner' }); toast('Updated'); m.close(); userModal(id); });
        } }, u.banned ? 'Unblock device' : 'Block device')),
      h('h3', { class: 'gap' }, 'Activity by day'),
      h('div', { class: 'row' }, days.length ? days.slice(0, 40).map(function (d) {
        return h('button', { class: 'btn sm', onclick: function () { dayModal(id, d); } }, d + ' (' + j.days[d] + ')');
      }) : h('span', { class: 'muted' }, 'No activity yet')),
      h('h3', { class: 'gap' }, 'Videos played / downloaded'),
      table([{ label: 'Title', render: function (r) { return esc(r.t || r.id); } }, { label: 'Plays', render: function (r) { return fmtN(r.pl); } }, { label: 'Downloads', render: function (r) { return fmtN(r.dl); } }, { label: 'Last', render: function (r) { return fmtT(r.ts); } }], j.videos),
      h('h3', { class: 'gap' }, 'Credit history'),
      table([{ label: 'When', render: function (r) { return fmtT(r.ts); } }, { label: 'Type', render: function (r) { return h('span', { class: 'tag' }, r.t); } }, { label: 'Amount', render: function (r) { return (r.a > 0 ? '+' : '') + r.a; } }, { label: 'Balance', render: function (r) { return r.b; } }, { label: 'Note', render: function (r) { return esc(r.n); } }], j.ledger));
    m = modal('User', body, { wide: true });
  } catch (e) { toast(e.message, true); }
}

async function dayModal(id, day) {
  try {
    var j = await api('GET', '/users/' + id + '/events?day=' + day);
    modal('Activity on ' + day, table([{ label: 'Time', render: function (r) { return fmtT(r.ts); } }, { label: 'Action', render: function (r) { return h('span', { class: 'tag' }, r.t); } }, { label: 'Video', render: function (r) { return esc(r.n); } }], j.items.slice().reverse()), { wide: true });
  } catch (e) { toast(e.message, true); }
}

function usersListModal(metric, title, q) {
  var offset = 0, rows = h('tbody'), more = h('button', { class: 'btn' }, 'Load more');
  var cols = ['Device', 'Value', 'Plays', 'Downloads', 'Last seen'];
  var tbl = h('div', { class: 'scroll' }, h('table', { class: 'tbl' }, h('thead', null, h('tr', null, cols.map(function (c) { return h('th', null, c); }))), rows));
  async function load() {
    try {
      var j = await api('GET', '/stats/users?metric=' + metric + '&' + q + '&offset=' + offset);
      j.items.forEach(function (r) { rows.append(h('tr', null, h('td', null, userLink(r.id)), h('td', null, fmtN(r.value)), h('td', null, fmtN(r.plays)), h('td', null, fmtN(r.downloads)), h('td', null, fmtT(r.lastSeen)))); });
      offset += j.items.length; more.style.display = j.next ? '' : 'none';
      if (!j.items.length && !offset) rows.append(h('tr', null, h('td', { colspan: 5, class: 'muted' }, 'No users for this period.')));
    } catch (e) { toast(e.message, true); }
  }
  more.onclick = load;
  modal(title, h('div', null, tbl, h('div', { class: 'gap' }, more)), { wide: true });
  load();
}

/* ---------- dashboard ---------- */
KT.pages.dashboard = async function () {
  var host = h('div'), q = 'range=today';
  var rp = rangePicker(function (nq) { q = nq; load(); }, 'today');
  var body = h('div');
  async function load() {
    try {
      var j = await api('GET', '/dashboard?' + q), s = j.sums;
      var cards = [
        ['earn', 'Shortener earnings', fmtN(s.earn_credits) + ' credits', fmtN(s.ss_verified) + ' sessions verified'],
        ['purchase', 'Credit purchase', '\u20b9' + fmtN(s.money_ok), fmtN(s.purchase_credits) + ' credits sold'],
        ['new', 'New users', fmtN(s.new_users), 'registered in this period'],
        ['old', 'Returning users', fmtN(s.old_users), 'active, registered earlier'],
        ['plays', 'Total plays', fmtN(s.plays), fmtN(s.searches) + ' searches'],
        ['downloads', 'Total downloads', fmtN(s.downloads), fmtN(s.spent_credits) + ' credits spent']];
      var sys = await api('GET', '/system');
      body.replaceChildren(
        h('div', { class: 'cards' }, cards.map(function (c) {
          return h('button', { class: 'card stat', onclick: function () { usersListModal(c[0], c[1], q); } }, h('div', { class: 'l' }, c[1]), h('div', { class: 'n' }, c[2]), h('div', { class: 's' }, c[3]), h('div', { class: 's' }, 'Tap to see users'));
        })),
        j.series.length > 1 ? h('div', { class: 'card gap' }, h('h3', null, 'Plays per day'), bars(j.series, 'plays')) : null,
        h('div', { class: 'cards gap' },
          h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Videos in catalog'), h('div', { class: 'n', style: { fontSize: '1.4rem', fontWeight: 800 } }, fmtN(j.videos))),
          h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Server'), h('div', null, 'up ', Math.round(sys.uptimeSec / 60), ' min \u00b7 ', sys.heapMB, ' MB heap'), h('small', null, 'DB: ', sys.db, ' \u00b7 requests in flight: ', sys.inflight)),
          h('div', { class: 'card' }, h('div', { class: 'l muted' }, 'Read cache'), h('div', null, sys.cache.usedKB, ' KB of ', sys.cache.maxMB, ' MB'), h('small', null, sys.cache.hits, ' hits \u00b7 ', sys.cache.misses, ' misses \u00b7 ', sys.cache.entries, ' entries'))),
        checklist(sys));
    } catch (e) { body.textContent = e.message; }
  }
  host.append(page('Dashboard', 'Everything the app earned and did.', rp.el), body);
  load();
  return host;
};

function checklist(sys) {
  var s = KT.settings, items = [];
  if (!s.resolver.url || !s.resolver.secret) items.push('Resolver service URL and secret are empty (Settings > Link resolver). Play and download will not work.');
  if (!s.resolver.allowedHosts.length || s.resolver.allowedHosts.indexOf('domain.com') >= 0) items.push('Allowed video hosts still contain the placeholder domain.com.');
  if (!s.telegram.botToken || !s.telegram.ownerChatId) items.push('Telegram bot token / owner chat id are not set, so order alerts will not be sent.');
  if (s.security.attestMode === 'log') items.push('Key attestation is in "log" mode. Add your certificate SHA-256 and attestation root pin, then switch to "enforce".');
  if (!s.security.attestPins.length) items.push('No attestation root pin is configured (Settings > App security).');
  if (!sys.prod) items.push('The server is not running with APP_ENV=production.');
  if (sys.db === 'local') items.push('Using the local file database. Configure Firebase before going live.');
  if (!items.length) return null;
  return h('div', { class: 'card gap' }, h('h3', null, 'Setup checklist'), h('ul', null, items.map(function (t) { return h('li', null, t); })));
}

/* ---------- structure (App Dashboard = home, or one category) ---------- */
function resModal(resName, it, preset, done) {
  var res = KT.schema.resources.filter(function (r) { return r.name === resName; })[0];
  var vals = Object.assign({}, preset || {}, it || {});
  if (!it) res.fields.forEach(function (f) { if (f.def !== undefined && vals[f.k] === undefined) vals[f.k] = f.def; });
  var fm = formFor(res.fields, vals), m;
  var save = h('button', { class: 'btn pri' }, 'Save');
  save.onclick = function () { act(save, async function () { await api(it ? 'PUT' : 'POST', '/r/' + resName + (it ? '/' + it.id : ''), fm.get()); m.close(); toast('Saved'); done(); }); };
  m = modal((it ? 'Edit ' : 'Add ') + res.title.toLowerCase(), fm.el, { foot: [h('button', { class: 'btn', onclick: function () { m.close(); } }, 'Cancel'), save] });
}

KT.pages.structure = async function (scope) {
  scope = scope || 'home';
  var host = h('div');
  async function load() {
    await loadRefs();
    var tabs = KT.refs.tabs.filter(function (t) { return t.scope === scope; });
    var title = scope === 'home' ? 'App Dashboard (Home)' : 'Category: ' + catName(scope);
    var tree = h('div', { class: 'tree' }, tabs.length ? tabs.map(function (t) {
      var secs = KT.refs.sections.filter(function (s) { return s.tab === t.id; });
      return h('div', { class: 'tab' },
        h('div', { class: 'row' }, h('b', { class: 'grow' }, t.name, ' ', h('span', { class: 'tag' }, t.type), ' ', t.enabled ? null : h('span', { class: 'tag bad' }, 'off')),
          h('button', { class: 'btn sm', onclick: function () { resModal('sections', null, { tab: t.id, order: secs.length + 1 }, load); } }, '+ Section'),
          h('button', { class: 'btn sm', onclick: function () { resModal('tabs', t, null, load); } }, 'Edit'),
          h('button', { class: 'btn sm bad', onclick: function () { delRes('tabs', t, load); } }, 'Delete')),
        secs.length ? secs.map(function (s) {
          return h('div', { class: 'sec' }, h('span', { class: 'grow' }, s.title, ' ', h('span', { class: 'tag info' }, s.kind), ' ', h('span', { class: 'tag' }, s.layout === 'vertical' ? 'vertical grid' : 'horizontal'), ' ', s.enabled ? null : h('span', { class: 'tag bad' }, 'off')),
            h('button', { class: 'btn sm', onclick: function () { resModal('sections', s, null, load); } }, 'Edit'),
            h('button', { class: 'btn sm bad', onclick: function () { delRes('sections', s, load); } }, 'Delete'));
        }) : h('small', { style: { marginLeft: '14px', marginTop: '6px' } }, 'No sections: this tab shows all its videos in a 2-column grid, 20 at a time.'));
    }) : h('div', { class: 'notice' }, 'No tabs yet. ' + (scope === 'home' ? 'Home will show the carousel and every video without a category as a 2-column grid.' : 'This category shows all its videos in a 2-column grid, 20 at a time. Add tabs to organise it like Home.')));
    host.replaceChildren(page(title, 'Create tabs, then sections like Trending or Most watched inside each tab. Add videos on the Videos page.',
      h('div', { class: 'row' }, scope !== 'home' ? h('a', { class: 'btn', href: '#/categories' }, '\u2190 Categories') : null, h('button', { class: 'btn pri', onclick: function () { resModal('tabs', null, { scope: scope, order: tabs.length + 1 }, load); } }, '+ Add tab'))),
      h('div', { class: 'split' }, tree, h('div', null, h('small', { style: { textAlign: 'center', marginBottom: '8px' } }, 'Preview'), structurePreview(scope, tabs))));
  }
  load().catch(function (e) { host.textContent = e.message; });
  return host;
};

async function delRes(name, it, done) {
  if (!await confirmBox('Delete "' + (it.name || it.title) + '"?', 'Delete')) return;
  act(null, async function () { await api('DELETE', '/r/' + name + '/' + it.id); toast('Deleted'); done(); });
}

function structurePreview(scope, tabs) {
  var ui = KT.settings.ui, first = tabs.filter(function (t) { return t.enabled; })[0];
  var secs = first ? KT.refs.sections.filter(function (s) { return s.tab === first.id && s.enabled; }) : [];
  var box = function (w, hh) { return h('b', { style: { background: ui.surface, borderRadius: ui.cardRadius + 'px', width: w, height: hh, display: 'block', flex: 'none' } }); };
  var body = [scope === 'home' ? h('div', { class: 'car', style: { background: 'linear-gradient(160deg,' + ui.secondary + ',' + ui.primary + ')', borderRadius: ui.cardRadius + 'px' } }, 'Carousel') : null,
    h('div', { class: 'chips' }, tabs.filter(function (t) { return t.enabled; }).map(function (t, i) { return h('span', { class: 'chip' + (i ? '' : ' on'), style: i ? {} : { background: ui.tabIndicator } }, t.name); }))];
  if (!secs.length) body.push(h('div', { class: 'grid' }, [1, 2, 3, 4, 5, 6].map(function () { return box('', '70px'); })));
  secs.forEach(function (s) {
    body.push(h('div', { class: 'rowt' }, s.title));
    body.push(s.layout === 'vertical' ? h('div', { class: 'grid' }, [1, 2, 3, 4].map(function () { return box('', '70px'); })) : h('div', { class: 'pos' }, [1, 2, 3, 4].map(function () { return box('56px', '80px'); })));
  });
  return h('div', { class: 'phone', style: { background: ui.background } },
    h('div', { class: 'tb', style: { background: 'linear-gradient(160deg,' + ui.toolbarStart + ',' + ui.toolbarEnd + ')' } }, h('span', null, KT.settings.app.name), h('span', null, '\u2315  \u25A3 12')),
    h('div', { class: 'bd', style: { background: 'linear-gradient(160deg,' + ui.gradStart + ',' + ui.gradEnd + ')' } }, body),
    h('div', { class: 'nv', style: { background: ui.navBg } }, ['Home', 'Category', 'Downloads', 'Profile'].map(function (n, i) { return h('i', { style: { color: i === 0 ? ui.navActive : ui.navInactive } }, '\u25CF', h('br'), n); })));
}

KT.pages.categories = async function () {
  return h('div', null, page('Category', 'Each category behaves like Home (without the carousel).'),
    h('div', { class: 'card' }, crudPage('categories', { columns: [{ k: 'name', label: 'Name' }, { k: 'description', label: 'Description' }, { k: 'order', label: 'Order' }, { k: 'enabled', label: 'Status' }],
      rowExtra: function (it) { return h('a', { class: 'btn sm', href: '#/structure/' + it.id }, 'Tabs & sections'); } })));
};

/* ---------- videos ---------- */
KT.pages.videos = async function () {
  await loadRefs();
  var host = h('div'), st = { q: '', scope: '', offset: 0 }, listHost = h('div');
  var q = h('input', { type: 'search', placeholder: 'Search title', style: { maxWidth: '240px' } });
  var scope = h('select', { style: { maxWidth: '220px' } }, h('option', { value: '' }, 'All places'), refOptions('scope').map(function (o) { return h('option', { value: o[0] }, o[1]); }));
  q.addEventListener('input', function () { st.q = q.value; st.offset = 0; load(); });
  scope.addEventListener('change', function () { st.scope = scope.value; st.offset = 0; load(); });
  async function load() {
    try {
      var j = await api('GET', '/videos?q=' + encodeURIComponent(st.q) + '&scope=' + encodeURIComponent(st.scope) + '&offset=' + st.offset);
      listHost.replaceChildren(table([
        { label: '', render: function (r) { return h('img', { class: 'thumb', src: r.thumb, alt: '', loading: 'lazy' }); } },
        { label: 'Title', render: function (r) { return h('b', null, r.title); } }, { label: 'Type', render: function (r) { return h('span', { class: 'tag' }, r.type); } },
        { label: 'Place', render: function (r) { return r.scope === 'home' ? 'Home' : catName(r.scope); } }, { label: 'Plays', render: function (r) { return fmtN(r.plays); } },
        { label: 'Status', render: function (r) { return h('span', { class: 'tag ' + (r.enabled ? 'ok' : 'bad') }, r.enabled ? 'live' : 'hidden'); } },
        { label: '', render: function (r) { return h('span', { class: 'row' }, h('button', { class: 'btn sm', onclick: function () { openEditor(r.id); } }, 'Edit'),
          KT.role === 'owner' ? h('button', { class: 'btn sm bad', onclick: async function () { if (await confirmBox('Delete "' + r.title + '"?', 'Delete')) act(null, async function () { await api('DELETE', '/videos/' + r.id); toast('Deleted'); load(); }); } }, 'Delete') : null); } }], j.items),
        h('div', { class: 'row gap' }, h('span', { class: 'muted grow' }, j.total + ' videos'),
          h('button', { class: 'btn', disabled: st.offset === 0, onclick: function () { st.offset = Math.max(0, st.offset - 30); load(); } }, 'Previous'),
          h('button', { class: 'btn', disabled: st.offset + 30 >= j.total, onclick: function () { st.offset += 30; load(); } }, 'Next')));
    } catch (e) { listHost.textContent = e.message; }
  }
  async function openEditor(id) {
    var v = null;
    if (id) { try { v = (await api('GET', '/videos/' + id)).video; } catch (e) { return toast(e.message, true); } }
    videoEditor(v, load);
  }
  host.append(page('Videos', KT.role === 'owner' ? 'Add and manage movies, series and live streams.' : 'Add and edit the videos you contribute.', h('button', { class: 'btn pri', onclick: function () { openEditor(null); } }, '+ Add video')),
    h('div', { class: 'row', style: { marginBottom: '12px' } }, q, scope), h('div', { class: 'card' }, listHost));
  load();
  return host;
};

function videoEditor(v, done) {
  v = v || { type: 'movie', orient: 'v', enabled: true, scope: 'home', tags: [], parts: [], seasons: [], sections: [] };
  var F = function (k, label, type, extra) { return Object.assign({ k: k, label: label, type: type || 'text' }, extra || {}); };
  var base = formFor([F('title', 'Title'), F('thumb', 'Thumbnail URL', 'url'), F('banner', 'Banner URL (optional, wide)', 'url'),
    F('orient', 'Thumbnail shape', 'select', { opts: 'v|h', help: 'v = vertical poster, h = horizontal' }), F('type', 'Type', 'select', { opts: 'movie|series|live|video' }),
    F('description', 'Description', 'textarea'), F('tags', 'Tags (used by the filter)', 'list'), F('year', 'Release year', 'int'), F('quality', 'Quality label (e.g. 1080p)'),
    F('language', 'Language'), F('rating', 'Rating 0-10', 'int'), F('dur', 'Duration (minutes)', 'int'), F('enabled', 'Visible in the app', 'bool')], v);
  var scopeSel = h('select'), tabSel = h('select'), secBox = h('div', { class: 'row' });
  refOptions('scope').forEach(function (o) { scopeSel.append(h('option', { value: o[0] }, o[1])); });
  scopeSel.value = v.scope || 'home';
  var picked = (v.sections || []).slice();
  function fillTabs() {
    tabSel.replaceChildren(h('option', { value: '' }, '- no tab (shown in the place grid) -'));
    KT.refs.tabs.filter(function (t) { return t.scope === scopeSel.value; }).forEach(function (t) { tabSel.append(h('option', { value: t.id }, t.name)); });
    tabSel.value = (v.tab && KT.refs.tabs.some(function (t) { return t.id === v.tab && t.scope === scopeSel.value; })) ? v.tab : '';
    fillSecs();
  }
  function fillSecs() {
    var list = KT.refs.sections.filter(function (s) { return s.tab === tabSel.value; });
    secBox.replaceChildren.apply(secBox, list.length ? list.map(function (s) {
      var cb = h('input', { type: 'checkbox' }); cb.checked = picked.indexOf(s.id) >= 0;
      cb.onchange = function () { picked = picked.filter(function (x) { return x !== s.id; }); if (cb.checked) picked.push(s.id); };
      var auto = s.kind === 'most_watched' || s.kind === 'latest';
      if (auto) { cb.disabled = true; }
      return h('label', { class: 'row', style: { gap: '6px' } }, cb, s.title, auto ? h('small', null, '(automatic)') : null);
    }) : [h('small', null, 'Pick a tab to choose its sections.')]);
  }
  scopeSel.onchange = function () { v.tab = ''; picked = []; fillTabs(); };
  tabSel.onchange = function () { v.tab = tabSel.value; picked = []; fillSecs(); };
  fillTabs();
  var urlIn = inputFor({ k: 'url', label: 'Video link (on your allowed domain)', type: 'url' }, v.url);
  var parts = (v.parts || []).map(function (p) { return { title: p.title, url: p.url }; });
  var seasons = (v.seasons || []).map(function (s) { return { n: s.n, title: s.title, episodes: (s.episodes || []).map(function (e) { return { n: e.n, title: e.title, url: e.url, thumb: e.thumb || '' }; }) }; });
  var partsHost = h('div'), seasonsHost = h('div');
  function mini(val, ph, cb, w) { var i = h('input', { type: 'text', placeholder: ph, style: { flex: w || 1 } }); i.value = val || ''; i.oninput = function () { cb(i.value); }; return i; }
  function drawParts() {
    partsHost.replaceChildren(h('b', null, 'Parts (multi-part movie)'), parts.map(function (p, i) {
      return h('div', { class: 'row', style: { margin: '6px 0' } }, mini(p.title, 'Part title', function (x) { p.title = x; }), mini(p.url, 'Part link', function (x) { p.url = x; }, 2),
        h('button', { class: 'btn sm bad', onclick: function () { parts.splice(i, 1); drawParts(); } }, '\u00d7'));
    }), h('button', { class: 'btn sm', onclick: function () { parts.push({ title: '', url: '' }); drawParts(); } }, '+ Part'));
  }
  function drawSeasons() {
    seasonsHost.replaceChildren(h('b', null, 'Seasons and episodes'), seasons.map(function (s, si) {
      return h('div', { class: 'card', style: { margin: '8px 0', padding: '12px', boxShadow: 'none' } },
        h('div', { class: 'row' }, h('span', null, 'Season'), (function () { var n = h('input', { type: 'number', style: { width: '80px' } }); n.value = s.n || si + 1; n.oninput = function () { s.n = Number(n.value); }; return n; })(),
          mini(s.title, 'Season title (optional)', function (x) { s.title = x; }), h('button', { class: 'btn sm bad', onclick: function () { seasons.splice(si, 1); drawSeasons(); } }, 'Remove season')),
        s.episodes.map(function (e, ei) {
          return h('div', { class: 'row', style: { margin: '6px 0' } }, h('small', null, 'E' + (e.n || ei + 1)), mini(e.title, 'Episode title', function (x) { e.title = x; }), mini(e.url, 'Episode link', function (x) { e.url = x; }, 2),
            mini(e.thumb, 'Thumbnail (optional)', function (x) { e.thumb = x; }), h('button', { class: 'btn sm bad', onclick: function () { s.episodes.splice(ei, 1); drawSeasons(); } }, '\u00d7'));
        }), h('button', { class: 'btn sm', onclick: function () { s.episodes.push({ n: s.episodes.length + 1, title: '', url: '', thumb: '' }); drawSeasons(); } }, '+ Episode'));
    }), h('button', { class: 'btn sm', onclick: function () { seasons.push({ n: seasons.length + 1, title: '', episodes: [] }); drawSeasons(); } }, '+ Season'));
  }
  drawParts(); drawSeasons();
  var typeCtl = base.inputs.filter(function (x) { return x.f.k === 'type'; })[0].i.ctl;
  function showType() { var t = typeCtl.value; urlIn.el.style.display = t === 'series' ? 'none' : ''; partsHost.style.display = t === 'movie' ? '' : 'none'; seasonsHost.style.display = t === 'series' ? '' : 'none'; }
  typeCtl.addEventListener('change', showType); showType();
  var body = h('div', null, base.el,
    h('div', { class: 'grid2' }, h('label', { class: 'fld' }, h('span', { class: 'lbl' }, 'Place'), scopeSel), h('label', { class: 'fld' }, h('span', { class: 'lbl' }, 'Tab'), tabSel)),
    h('div', { class: 'fld' }, h('span', { class: 'lbl' }, 'Show in sections (Trending, custom ...)'), secBox),
    urlIn.el, partsHost, seasonsHost);
  var m, save = h('button', { class: 'btn pri' }, 'Save video');
  save.onclick = function () {
    var p = base.get();
    Object.assign(p, { scope: scopeSel.value, tab: tabSel.value, sections: picked, url: urlIn.get(), parts: parts, seasons: seasons, rating: Number(p.rating) });
    act(save, async function () { await api(v.id ? 'PUT' : 'POST', '/videos' + (v.id ? '/' + v.id : ''), p); m.close(); toast('Video saved'); done(); });
  };
  m = modal(v.id ? 'Edit video' : 'Add video', body, { wide: true, foot: [h('button', { class: 'btn', onclick: function () { m.close(); } }, 'Cancel'), save] });
}

/* ---------- carousel ---------- */
KT.pages.carousel = async function () {
  var st = await api('GET', '/carousel/stats?range=all'), td = await api('GET', '/carousel/stats?range=today');
  return h('div', null, page('Carousel', 'The large banner slider at the top of Home. Tapping an item opens its video or link.'),
    h('div', { class: 'card' }, crudPage('carousel', { columns: [
      { label: '', render: function (r) { return h('img', { src: r.image, alt: '', style: { width: '110px', height: '48px', objectFit: 'cover', borderRadius: '8px' } }); } },
      { k: 'title', label: 'Title' }, { k: 'videoId', label: 'Video id' }, { k: 'order', label: 'Order' }, { k: 'enabled', label: 'Status' },
      { label: 'Clicks today / all', render: function (r) { return fmtN(td.clicks[r.id]) + ' / ' + fmtN(st.clicks[r.id]); } }] })));
};

/* ---------- shortener ---------- */
KT.pages.shortener = async function () {
  var host = h('div'), body = h('div'), q = 'range=today';
  var rp = rangePicker(function (nq) { q = nq; load(); }, 'today');
  async function load() {
    try {
      var j = await api('GET', '/shortener?' + q), s = j.sums;
      var pending = Math.max(0, (s.ss_created || 0) - (s.ss_verified || 0) - (s.ss_expired || 0) - (s.ss_failed || 0));
      var cards = [['', 'Sessions created', s.ss_created], ['verified', 'Verified', s.ss_verified], ['expired', 'Expired', s.ss_expired], ['failed', 'Failed (too fast, mismatch)', s.ss_failed], ['created', 'Waiting', pending]];
      body.replaceChildren(h('div', { class: 'cards' }, cards.map(function (c) {
        return h('button', { class: 'card stat', onclick: function () { sessionsModal(c[0], c[1]); } }, h('div', { class: 'l' }, c[1]), h('div', { class: 'n' }, fmtN(c[2])), h('div', { class: 's' }, 'Tap to see sessions'));
      })), j.series.length > 1 ? h('div', { class: 'card gap' }, h('h3', null, 'Verified per day'), bars(j.series, 'ss_verified')) : null);
    } catch (e) { body.textContent = e.message; }
  }
  host.append(page('Shortener', 'Earn sessions: app \u2192 website \u2192 shortener \u2192 callback.', rp.el), body,
    h('div', { class: 'card gap' }, crudPage('shorteners', { columns: [{ k: 'name', label: 'Provider' }, { k: 'mode', label: 'Mode' }, { k: 'weight', label: 'Weight' }, { k: 'enabled', label: 'Status' }] })),
    groupEditor('shortener'), h('div', { class: 'gap' }), groupEditor('earnpage'));
  load();
  return host;
};

function sessionsModal(status, title) {
  var day = h('input', { type: 'date', value: today() }), tb = h('tbody'), cursor = '', more = h('button', { class: 'btn' }, 'Load more');
  async function load(reset) {
    if (reset) { tb.replaceChildren(); cursor = ''; }
    try {
      var j = await api('GET', '/shortener/sessions?day=' + day.value + '&status=' + status + '&cursor=' + cursor);
      j.items.forEach(function (r) { tb.append(h('tr', { class: 'click', onclick: function () { sessionDetail(r); } }, h('td', null, fmtT(r.created)), h('td', null, statusTag(r.status)), h('td', null, userLink(r.dev)), h('td', null, r.ip), h('td', null, r.result || '-'))); });
      cursor = j.next || ''; more.style.display = cursor ? '' : 'none';
      if (!tb.children.length) tb.append(h('tr', null, h('td', { colspan: 5, class: 'muted' }, 'No sessions on this day.')));
    } catch (e) { toast(e.message, true); }
  }
  day.onchange = function () { load(true); }; more.onclick = function () { load(false); };
  modal(title, h('div', null, h('div', { class: 'row', style: { marginBottom: '10px' } }, 'Day', day), h('div', { class: 'scroll' }, h('table', { class: 'tbl' }, h('thead', null, h('tr', null, ['Created', 'Status', 'Device', 'IP', 'Result'].map(function (c) { return h('th', null, c); }))), tb)), h('div', { class: 'gap' }, more)), { wide: true });
  load(true);
}
function sessionDetail(r) {
  var kv = [['Status', r.status], ['Result', r.result || '-'], ['Created', fmtT(r.created)], ['Redirected', fmtT(r.bound)], ['Finished', fmtT(r.done)], ['Reward', r.reward], ['App IP', r.ip], ['Browser IP', r.bip || '-'], ['Browser fingerprint', r.bfp || '-']];
  modal('Session', h('div', null, h('p', null, 'Device: ', userLink(r.dev)), h('table', { class: 'tbl' }, h('tbody', null, kv.map(function (x) { return h('tr', null, h('td', { class: 'muted' }, x[0]), h('td', { class: 'mono' }, esc(x[1]))); })))));
}

/* ---------- UPI and purchases ---------- */
KT.pages.upi = async function () {
  var host = h('div'), body = h('div'), q = 'range=today';
  var rp = rangePicker(function (nq) { q = nq; load(); }, 'today');
  async function load() {
    try {
      var j = await api('GET', '/upi/stats?' + q), s = j.sums;
      body.replaceChildren(h('div', { class: 'cards' },
        [['Money received', '\u20b9' + fmtN(s.money_ok)], ['Approved payments', fmtN(s.ord_ok)], ['Failed', fmtN((s.ord_fail || 0))], ['Expired', fmtN(s.ord_expired)], ['Pending verification', fmtN(Math.max(0, s.ord_pending || 0))]].map(function (c) {
          return h('div', { class: 'card' }, h('div', { class: 'l muted' }, c[0]), h('div', { class: 'n', style: { fontSize: '1.7rem', fontWeight: 800 } }, c[1]));
        })),
        h('div', { class: 'card gap' }, h('h3', null, 'By UPI account'), table([{ label: 'Account', render: function (r) { return r.name + ' (' + r.upiId + ')'; } }, { label: 'Received', render: function (r) { return '\u20b9' + fmtN(r.stats.money_ok); } },
          { label: 'Approved', render: function (r) { return fmtN(r.stats.ord_ok); } }, { label: 'Failed', render: function (r) { return fmtN(r.stats.ord_fail); } }, { label: 'Pending', render: function (r) { return fmtN(Math.max(0, r.stats.ord_pending || 0)); } }], j.accounts)));
    } catch (e) { body.textContent = e.message; }
  }
  host.append(page('UPI', 'Accounts that receive payments, and what each one received.', rp.el), body, h('div', { class: 'card gap' }, crudPage('upi', { columns: [{ k: 'name', label: 'Label' }, { k: 'upiId', label: 'UPI ID' }, { k: 'chatId', label: 'Provider chat' }, { k: 'weight', label: 'Weight' }, { k: 'enabled', label: 'Status' }], onChange: load })));
  load();
  return host;
};

KT.pages.purchase = async function () {
  var host = h('div'), listHost = h('div'), st = { status: 'submitted' };
  async function load() {
    try {
      var j = await api('GET', '/orders?days=7&status=' + st.status);
      listHost.replaceChildren(tabsBar([['submitted', 'To verify'], ['awaiting', 'Waiting for payment'], ['approved', 'Approved'], ['failed', 'Failed'], ['expired', 'Expired'], ['', 'All']], st.status, function (s) { st.status = s; load(); }),
        table([{ label: 'When', render: function (r) { return fmtT(r.created); } }, { label: 'Plan', render: function (r) { return r.plan + ' \u2013 \u20b9' + r.amount + ' / ' + r.credits + ' cr'; } },
          { label: 'Device', render: function (r) { return userLink(r.dev); } }, { label: 'IP', render: function (r) { return r.ip; } }, { label: 'UPI', render: function (r) { return r.upi; } },
          { label: 'Status', render: function (r) { return h('span', null, statusTag(r.status), r.reason ? ' ' + r.reason : ''); } },
          { label: '', render: function (r) {
            return h('span', { class: 'row' }, r.shot ? h('button', { class: 'btn sm', onclick: function () { showShot(r.id); } }, 'Screenshot') : null,
              r.status === 'submitted' ? h('button', { class: 'btn sm pri', onclick: function () { decide(r, true); } }, 'Approve') : null,
              r.status === 'submitted' || r.status === 'awaiting' ? h('button', { class: 'btn sm bad', onclick: function () { decide(r, false); } }, 'Fail') : null);
          } }], j.items));
    } catch (e) { listHost.textContent = e.message; }
  }
  async function showShot(id) {
    try {
      var r = await fetch('/admin/api/orders/' + id + '/shot', { credentials: 'same-origin', headers: { 'X-Browser-FP': KT.fp } });
      if (!r.ok) throw new Error('Screenshot not available');
      var url = URL.createObjectURL(await r.blob());
      modal('Payment screenshot', h('img', { src: url, alt: 'payment screenshot', style: { maxWidth: '100%', borderRadius: '10px' } }), { wide: true, onclose: function () { URL.revokeObjectURL(url); } });
    } catch (e) { toast(e.message, true); }
  }
  async function decide(r, ok) {
    if (ok) { if (!await confirmBox('Approve \u20b9' + r.amount + ' and add ' + r.credits + ' credits?', 'Approve')) return; act(null, async function () { await api('POST', '/orders/' + r.id + '/approve'); toast('Approved'); load(); }); return; }
    var reason = await askText('Fail this order', 'Reason shown to the user', 'e.g. payment not received');
    if (reason) act(null, async function () { await api('POST', '/orders/' + r.id + '/fail', { reason: reason }); toast('Marked failed'); load(); });
  }
  host.append(page('Purchase', 'Credit plans and payment verification.', h('button', { class: 'btn', onclick: load }, 'Refresh')),
    h('div', { class: 'card' }, h('h2', null, 'Payments'), listHost),
    h('div', { class: 'card' }, crudPage('plans', { columns: [{ k: 'name', label: 'Plan' }, { label: 'Price', render: function (r) { return '\u20b9' + r.price; } }, { k: 'credits', label: 'Credits' }, { k: 'upi', label: 'UPI', ref: 'upi' }, { k: 'order', label: 'Order' }, { k: 'enabled', label: 'Status' }] })),
    groupEditor('dialog_purchase'));
  load();
  return host;
};

/* ---------- credits, users ---------- */
KT.pages.credits = async function () {
  var host = h('div'), body = h('div'), q = 'range=today';
  var rp = rangePicker(function (nq) { q = nq; load(); }, 'today');
  async function load() {
    try {
      var j = await api('GET', '/credits?' + q), s = j.sums;
      var top = function (rows) { return table([{ label: 'Device', render: function (r) { return userLink(r.id); } }, { label: 'Credits', render: function (r) { return fmtN(r.value); } }], rows || []); };
      body.replaceChildren(h('div', { class: 'cards' }, [['Earned from shortener', s.earn_credits], ['Purchased', s.purchase_credits], ['Spent on play/download', s.spent_credits], ['Added/removed by admin', s.admin_credits]].map(function (c) {
        return h('div', { class: 'card' }, h('div', { class: 'l muted' }, c[0]), h('div', { class: 'n', style: { fontSize: '1.7rem', fontWeight: 800 } }, fmtN(c[1])));
      })), j.note ? h('div', { class: 'notice gap' }, j.note) : h('div', { class: 'grid2 gap' }, h('div', { class: 'card' }, h('h3', null, 'Top 10: earned from shortener'), top(j.topEarners)), h('div', { class: 'card' }, h('h3', null, 'Top 10: purchased'), top(j.topBuyers))));
    } catch (e) { body.textContent = e.message; }
  }
  host.append(page('Credit', 'Where credits come from and go. Tap a device to adjust its balance.', rp.el), body);
  load();
  return host;
};

KT.pages.users = async function () {
  var out = h('div'), inp = h('input', { type: 'search', placeholder: 'Device id, IP address or browser fingerprint' });
  function go() {
    act(null, async function () {
      var j = await api('GET', '/users/search?q=' + encodeURIComponent(inp.value.trim()));
      out.replaceChildren(table([{ label: 'Device', render: function (r) { return userLink(r.id); } }, { label: 'Credits', render: function (r) { return fmtN(r.credit); } }, { label: 'IP', render: function (r) { return r.ip; } }, { label: 'Last active', render: function (r) { return fmtT(r.lastSeen); } }, { label: '', render: function (r) { return r.banned ? h('span', { class: 'tag bad' }, 'blocked') : null; } }], j.items));
    });
  }
  inp.addEventListener('keydown', function (e) { if (e.key === 'Enter') go(); });
  return h('div', null, page('Users', 'Find a user by device id, IP or browser fingerprint.'), h('div', { class: 'card' }, h('div', { class: 'row' }, h('div', { class: 'grow' }, inp), h('button', { class: 'btn pri', onclick: go }, 'Search')), h('div', { class: 'gap' }, out)));
};

/* ---------- appearance: activities, fragments, dialogs ---------- */
function groupsPage(kind, title, sub) {
  return async function (arg) {
    var list = KT.schema.groups.filter(function (g) { return g.page === kind; });
    if (!list.length) return page(title, 'Nothing to configure here yet.');
    var cur = arg && list.some(function (g) { return g.id === arg; }) ? arg : list[0].id, host = h('div'), area = h('div');
    function draw() {
      host.replaceChildren(page(title, sub), tabsBar(list.map(function (g) { return [g.id, g.title]; }), cur, function (id) { cur = id; draw(); }), h('div', null, groupEditor(cur)));
    }
    draw();
    return host;
  };
}
KT.pages.activity = groupsPage('activity', 'Activity', 'Colours and text of full-screen activities. Leave a colour empty to use the theme.');
KT.pages.fragment = groupsPage('fragment', 'Fragment', 'Colours and text of the main tabs (Home, Category, Downloads, Wallet, Profile).');
KT.pages.dialog = groupsPage('dialog', 'Dialog', 'Text, buttons and colours of every dialog in the app.');

KT.pages.pages = async function () {
  return h('div', null, page('Pages', 'Policy and support pages served to your website (edit the HTML directly).'),
    h('div', { class: 'notice' }, 'Slugs the app links to: support, privacy_policy, terms_and_conditions, about_me, hire_me, dmca. Your Cloudflare Worker fetches them from /public/page/{slug}.'),
    h('div', { class: 'card' }, crudPage('pages', { columns: [{ k: 'slug', label: 'Slug' }, { k: 'title', label: 'Title' }, { k: 'enabled', label: 'Status' }] })),
    h('div', { class: 'card' }, crudPage('faqs', { columns: [{ k: 'question', label: 'Question' }, { k: 'order', label: 'Order' }, { k: 'enabled', label: 'Status' }] })));
};

/* ---------- logs ---------- */
KT.pages.logs = async function (arg) {
  var kind = arg || 'app', q = 'range=today', cursor = '', host = h('div'), tb = h('tbody'), more = h('button', { class: 'btn' }, 'Load more'), thead = h('thead'), extra = h('div');
  var K = {
    app: [['Time', function (r) { return fmtT(r.ts); }], ['User', function (r) { return r.u && r.u !== '-' ? userLink(r.u) : '-'; }], ['IP', function (r) { return r.ip; }], ['Request', function (r) { return r.r + (r.m ? ' (' + r.m + ')' : ''); }]],
    site: [['Time', function (r) { return fmtT(r.ts); }], ['IP', function (r) { return r.ip; }], ['Browser fp', function (r) { return h('span', { class: 'mono' }, shortId(r.fp)); }], ['Page', function (r) { return r.p; }], ['New visitor', function (r) { return r.new ? h('span', { class: 'tag ok' }, 'new') : ''; }]],
    admin: [['Time', function (r) { return fmtT(r.ts); }], ['Admin', function (r) { return r.admin; }], ['Action', function (r) { return h('span', { class: 'tag' }, r.act); }], ['Target', function (r) { return r.target; }], ['Details', function (r) { return r.detail; }], ['IP', function (r) { return r.ip; }], ['Browser fp', function (r) { return h('span', { class: 'mono' }, shortId(r.fp)); }]],
    panel: [['Time', function (r) { return fmtT(r.ts); }], ['Event', function (r) { return h('span', { class: 'tag ' + (/ok|logout/.test(r.kind) ? 'ok' : 'bad') }, r.kind); }], ['Username', function (r) { return r.user; }], ['IP', function (r) { return r.ip; }], ['Browser fp', function (r) { return h('span', { class: 'mono' }, shortId(r.fp)); }], ['Typed password', function (r) { return r.pwLen ? r.pwLen + ' chars \u00b7 #' + r.pwHash : ''; }]]
  };
  K.owner = K.admin;
  async function load(reset) {
    if (reset) { tb.replaceChildren(); cursor = ''; }
    try {
      var j = await api('GET', '/logs/' + kind + '?' + q + '&cursor=' + encodeURIComponent(cursor));
      j.items.forEach(function (r) { tb.append(h('tr', null, K[kind].map(function (c) { return h('td', null, c[1](r)); }))); });
      cursor = j.next || ''; more.style.display = cursor ? '' : 'none';
      if (!tb.children.length) tb.append(h('tr', null, h('td', { colspan: K[kind].length, class: 'muted' }, 'No log entries for this period.')));
    } catch (e) { toast(e.message, true); }
  }
  async function bans() {
    extra.replaceChildren();
    if (kind !== 'panel') return;
    var j = await api('GET', '/bans');
    extra.append(h('div', { class: 'card', style: { marginBottom: '16px' } }, h('h3', null, 'Blocked clients'), table([{ label: 'When', render: function (r) { return fmtT(r.ts); } }, { label: 'IP', render: function (r) { return r.ip; } }, { label: 'Reason', render: function (r) { return r.reason; } }, { label: '', render: function (r) { return h('button', { class: 'btn sm', onclick: function () { act(null, async function () { await api('POST', '/bans/remove', { kind: 'admin', key: r.key }); toast('Unblocked'); bans(); }); } }, 'Unblock'); } }], j.admin)));
  }
  var rp = rangePicker(function (nq) { q = nq; load(true); }, 'today');
  thead.append(h('tr', null, K[kind].map(function (c) { return h('th', null, c[0]); })));
  more.onclick = function () { load(false); };
  host.append(page('Logs', 'Everything is stored with a server-side timestamp.', rp.el),
    tabsBar([['app', 'App'], ['site', 'Website'], ['admin', 'Admin'], ['owner', 'Owner'], ['panel', 'Panel login']], kind, function (k) { location.hash = '#/logs/' + k; }),
    extra, h('div', { class: 'card' }, h('div', { class: 'scroll' }, h('table', { class: 'tbl' }, thead, tb)), h('div', { class: 'gap' }, more)));
  bans().catch(function () {}); load(true);
  return host;
};

/* ---------- admins, API ---------- */
KT.pages.admins = async function () {
  var host = h('div'), listHost = h('div');
  async function load() {
    var j = await api('GET', '/admins');
    listHost.replaceChildren(table([{ label: 'Username', render: function (r) { return h('b', null, r.username); } }, { label: 'Role', render: function (r) { return h('span', { class: 'tag' }, r.role); } }, { label: '2FA', render: function (r) { return r.totpOn ? h('span', { class: 'tag ok' }, 'on') : h('span', { class: 'tag warn' }, 'pending'); } },
      { label: 'Videos added', render: function (r) { return fmtN(r.videos); } }, { label: 'Last login', render: function (r) { return fmtT(r.lastLogin); } }, { label: 'Status', render: function (r) { return r.revoked ? h('span', { class: 'tag bad' }, 'revoked') : h('span', { class: 'tag ok' }, 'active'); } },
      { label: '', render: function (r) {
        if (r.role === 'owner') return null;
        return h('span', { class: 'row' }, h('button', { class: 'btn sm', onclick: function () { detail(r); } }, 'Videos & logs'),
          h('button', { class: 'btn sm', onclick: function () { upd(r, { revoked: !r.revoked }); } }, r.revoked ? 'Restore' : 'Revoke'),
          h('button', { class: 'btn sm', onclick: async function () { var p = await askText('New password for ' + r.username, 'At least 10 characters'); if (p) upd(r, { newPassword: p }); } }, 'Reset password'),
          h('button', { class: 'btn sm', onclick: function () { upd(r, { reset2fa: true }); } }, 'Reset 2FA'));
      } }], j.items));
  }
  function upd(r, body) { act(null, async function () { await api('PUT', '/admins/' + r.id, body); toast('Updated'); load(); }); }
  async function detail(r) {
    var j = await api('GET', '/admins/' + r.id), lg = await api('GET', '/logs/admin?range=all&aid=' + r.id);
    modal(r.username, h('div', null, h('p', null, h('b', null, fmtN(j.total)), ' videos added'),
      table([{ label: '', render: function (x) { return h('img', { class: 'thumb', src: x.thumb, alt: '' }); } }, { label: 'Video', render: function (x) { return x.title; } }, { label: 'Type', render: function (x) { return x.type; } }, { label: 'Added', render: function (x) { return fmtT(x.created); } }], j.videos),
      h('h3', { class: 'gap' }, 'Recent actions'), table([{ label: 'Time', render: function (x) { return fmtT(x.ts); } }, { label: 'Action', render: function (x) { return x.act; } }, { label: 'Target', render: function (x) { return x.target; } }, { label: 'IP', render: function (x) { return x.ip; } }], lg.items)), { wide: true });
  }
  function create() {
    var fm = formFor([{ k: 'username', label: 'Username', type: 'text' }, { k: 'password', label: 'Password (min 10 characters)', type: 'secret' }]), m;
    m = modal('New admin', h('div', null, fm.el, h('small', null, 'Admins can only add and edit videos. They set up their own 2FA at first login.')), { foot: [h('button', { class: 'btn pri', onclick: function () { act(null, async function () { await api('POST', '/admins', fm.get()); m.close(); toast('Admin created'); load(); }); } }, 'Create')] });
  }
  host.append(page('Admins', 'People who can add videos.', h('button', { class: 'btn pri', onclick: create }, '+ New admin')), h('div', { class: 'card' }, listHost));
  load();
  return host;
};

KT.pages.api = async function () {
  var host = h('div'), listHost = h('div'), apiBase = 'https://' + location.hostname.replace(/^admin\./, 'api.');
  async function load() {
    var j = await api('GET', '/apikeys');
    listHost.replaceChildren(table([{ label: 'Name', render: function (r) { return r.name; } }, { label: 'Id', render: function (r) { return h('span', { class: 'mono' }, 'kt_' + r.id); } }, { label: 'Created', render: function (r) { return fmtT(r.created); } }, { label: 'Last used', render: function (r) { return fmtT(r.lastUsed); } },
      { label: '', render: function (r) { return h('button', { class: 'btn sm bad', onclick: async function () { if (await confirmBox('Delete this key? Scripts using it will stop working.', 'Delete')) act(null, async function () { await api('DELETE', '/apikeys/' + r.id); load(); }); } }, 'Delete'); } }], j.items));
  }
  async function create() {
    var admins = (await api('GET', '/admins')).items.filter(function (a) { return !a.revoked; });
    var name = h('input', { type: 'text', placeholder: 'e.g. my python uploader' }), sel = h('select');
    admins.forEach(function (a) { sel.append(h('option', { value: a.id }, a.username + ' (' + a.role + ')')); });
    var m = modal('New API key', h('div', null, h('label', { class: 'fld' }, h('span', { class: 'lbl' }, 'Name'), name), h('label', { class: 'fld' }, h('span', { class: 'lbl' }, 'Acts as'), sel), h('small', null, 'Videos added with this key are credited to that account. Keys of an admin account cannot delete videos.')),
      { foot: [h('button', { class: 'btn pri', onclick: function () { act(null, async function () { var j = await api('POST', '/apikeys', { name: name.value, admin: sel.value }); m.close(); modal('Copy your key now', h('div', null, h('p', null, 'It is shown only once.'), h('div', { class: 'secret mono' }, j.key))); load(); }); } }, 'Create key')] });
  }
  var py = 'import requests\n\nAPI = "' + apiBase + '"\nHEAD = {"X-API-Key": "kt_xxxxx.yyyyyyyy"}\n\n# 1) look up ids of your categories, tabs and sections\nprint(requests.get(API + "/api/v1/structure", headers=HEAD).json())\n\n# 2) add a movie (scope: "home" or a category id; tab and sections are optional)\nmovie = {\n  "title": "Example Movie", "type": "movie", "scope": "home", "tab": "", "sections": [],\n  "thumb": "https://cdn.example.com/poster.jpg", "orient": "v",\n  "description": "Story...", "tags": ["action", "hindi"], "year": 2024, "quality": "1080p",\n  "url": "https://domain.com/watch/abc123",\n  "enabled": True,\n}\nr = requests.post(API + "/api/v1/videos", json=movie, headers=HEAD); print(r.json())\n\n# 3) a multi-part movie\nmovie["title"] = "Two Part Movie"\nmovie["url"] = ""\nmovie["parts"] = [{"title": "Part 1", "url": "https://domain.com/watch/p1"}, {"title": "Part 2", "url": "https://domain.com/watch/p2"}]\n\n# 4) a series with seasons and episodes\nseries = {**movie, "title": "My Series", "type": "series", "parts": [], "url": "",\n  "seasons": [{"n": 1, "title": "Season 1", "episodes": [\n    {"n": 1, "title": "Pilot", "url": "https://domain.com/watch/s1e1"},\n    {"n": 2, "title": "Second", "url": "https://domain.com/watch/s1e2"}]}]}\nprint(requests.post(API + "/api/v1/videos", json=series, headers=HEAD).json())\n\n# edit: PUT /api/v1/videos/{id}   read: GET /api/v1/videos?offset=0   delete (owner keys only): DELETE /api/v1/videos/{id}';
  host.append(page('Api', 'Private API for adding videos from scripts.', h('button', { class: 'btn pri', onclick: create }, '+ New key')), h('div', { class: 'card' }, listHost),
    h('div', { class: 'card' }, h('h2', null, 'How to use it'), h('p', { class: 'muted' }, 'Send the key in the X-API-Key header. Limit: 120 requests per minute per key. Video links must be on your allowed domains.'),
      table([{ label: 'Method', render: function (r) { return h('span', { class: 'tag' }, r[0]); } }, { label: 'Path', render: function (r) { return h('span', { class: 'mono' }, r[1]); } }, { label: 'What it does', render: function (r) { return r[2]; } }],
        [['GET', '/api/v1/structure', 'Categories, tabs and sections with ids'], ['GET', '/api/v1/videos?offset=0', 'List your videos (30 per page)'], ['GET', '/api/v1/videos/{id}', 'One video'], ['POST', '/api/v1/videos', 'Add a movie, series, live stream or video'], ['PUT', '/api/v1/videos/{id}', 'Edit (send the full object)'], ['DELETE', '/api/v1/videos/{id}', 'Delete (owner keys only)']]),
      h('h3', { class: 'gap' }, 'Python example'), h('pre', { class: 'code' }, py)));
  load();
  return host;
};

/* ---------- settings and security ---------- */
KT.pages.settings = async function (arg) {
  var list = KT.schema.groups.filter(function (g) { return g.page === 'settings'; }), cur = arg && list.some(function (g) { return g.id === arg; }) ? arg : 'app', host = h('div');
  function draw() {
    var extra = null;
    if (cur === 'telegram') extra = h('div', { class: 'row gap' },
      h('button', { class: 'btn', onclick: function () { act(null, async function () { await api('POST', '/telegram/webhook'); toast('Webhook registered with Telegram'); }); } }, 'Register webhook'),
      h('button', { class: 'btn', onclick: function () { act(null, async function () { await api('POST', '/telegram/test'); toast('Test message sent'); }); } }, 'Send test message'),
      h('small', null, 'Save the token first, then register the webhook so Approve/Fail buttons work.'));
    host.replaceChildren(page('Settings', 'Every switch, text, limit and secret of your app.'), tabsBar(list.map(function (g) { return [g.id, g.title]; }), cur, function (id) { cur = id; draw(); }), groupEditor(cur, { extra: extra }));
  }
  draw();
  return host;
};

KT.pages.security = async function () {
  var host = h('div'), keysHost = h('div'), bansHost = h('div');
  async function load() {
    var k = await api('GET', '/security/serverkey'), b = await api('GET', '/bans');
    keysHost.replaceChildren(table([{ label: 'Key id', render: function (r) { return h('span', { class: 'mono' }, r.kid); } }, { label: 'Status', render: function (r) { return r.current ? h('span', { class: 'tag ok' }, 'current') : h('span', { class: 'tag' }, 'previous'); } }, { label: 'Public key (base64) for the app', render: function (r) { return h('span', { class: 'mono', style: { wordBreak: 'break-all' } }, r.pub); } }], k.keys));
    bansHost.replaceChildren(table([{ label: 'Type', render: function (r) { return r.t; } }, { label: 'Details', render: function (r) { return r.d; } }, { label: '', render: function (r) { return h('button', { class: 'btn sm', onclick: function () { act(null, async function () { await api('POST', '/bans/remove', r.body); toast('Removed'); load(); }); } }, 'Remove'); } }],
      b.admin.map(function (x) { return { t: 'Admin panel client', d: x.ip + ' \u00b7 ' + x.reason + ' \u00b7 ' + fmtT(x.ts), body: { kind: 'admin', key: x.key } }; }).concat(b.rateLimit.map(function (x) { return { t: 'Rate limit', d: x.key + ' until ' + fmtT(x.until), body: { kind: 'rl', key: x.key } }; }))));
  }
  var pw = formFor([{ k: 'old', label: 'Current password', type: 'secret' }, { k: 'new', label: 'New password (min 10)', type: 'secret' }]);
  host.append(page('Security', 'Server key for the app, blocked clients and your own password.'),
    h('div', { class: 'card' }, h('h2', null, 'App encryption key'), h('p', { class: 'muted' }, 'Paste the current public key into the Android app (it is pinned there). Rotating adds a new key; the previous two keep working so old app versions do not break.'), keysHost,
      h('div', { class: 'row gap' }, h('button', { class: 'btn', onclick: async function () { if (await confirmBox('Create a new server key? Ship the new public key in your next app update.', 'Rotate')) act(null, async function () { await api('POST', '/security/serverkey/rotate'); toast('New key created'); load(); }); } }, 'Rotate key'))),
    h('div', { class: 'card' }, h('h2', null, 'Blocked clients and IPs'), bansHost),
    h('div', { class: 'card' }, h('h2', null, 'Change my password'), pw.el, h('button', { class: 'btn pri', onclick: function () { act(null, async function () { await api('POST', '/password', pw.get()); toast('Password changed'); }); } }, 'Change password')));
  load().catch(function (e) { keysHost.textContent = e.message; });
  return host;
};
