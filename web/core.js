'use strict';
var KT = { csrf: '', user: '', role: '', id: '', fp: '', schema: null, settings: null, refs: null, pages: {}, theme: localStorage.getItem('kt_theme') || 'dark' };

function $(s, r) { return (r || document).querySelector(s); }

function h(tag, attrs) {
  var el = document.createElement(tag);
  if (attrs) Object.keys(attrs).forEach(function (k) {
    var v = attrs[k];
    if (v === null || v === undefined || v === false) return;
    if (k === 'class') el.className = v;
    else if (k === 'style' && typeof v === 'object') Object.assign(el.style, v);
    else if (k.slice(0, 2) === 'on') el.addEventListener(k.slice(2), v);
    else if (k === 'html') el.innerHTML = v;
    else el.setAttribute(k, v === true ? '' : v);
  });
  for (var i = 2; i < arguments.length; i++) add(el, arguments[i]);
  return el;
}
function add(el, kid) {
  if (kid === null || kid === undefined || kid === false) return;
  if (Array.isArray(kid)) { kid.forEach(function (k) { add(el, k); }); return; }
  el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
}

function setTheme(t) { KT.theme = t; localStorage.setItem('kt_theme', t); document.documentElement.setAttribute('data-theme', t); }

function toast(msg, bad) {
  var t = h('div', { class: 'toast' + (bad ? ' bad' : ''), role: 'status' }, msg);
  document.body.append(t);
  setTimeout(function () { t.remove(); }, 4500);
}

function modal(title, body, opts) {
  opts = opts || {};
  var back = h('div', { class: 'backdrop' });
  function close() { back.remove(); document.removeEventListener('keydown', onKey); if (opts.onclose) opts.onclose(); }
  function onKey(e) { if (e.key === 'Escape') close(); }
  var box = h('div', { class: 'modal' + (opts.wide ? ' wide' : ''), role: 'dialog', 'aria-label': title },
    h('div', { class: 'mh' }, h('h3', null, title), h('button', { class: 'x', onclick: close, 'aria-label': 'Close' }, '\u00d7')),
    h('div', { class: 'mb' }, body));
  if (opts.foot) box.append(h('div', { class: 'mf' }, opts.foot));
  back.append(box);
  back.addEventListener('mousedown', function (e) { if (e.target === back) close(); });
  document.addEventListener('keydown', onKey);
  document.body.append(back);
  return { close: close, box: box };
}

function confirmBox(msg, okLabel) {
  return new Promise(function (res) {
    var m;
    var ok = h('button', { class: 'btn pri', onclick: function () { m.close(); res(true); } }, okLabel || 'Confirm');
    var no = h('button', { class: 'btn', onclick: function () { m.close(); } }, 'Cancel');
    m = modal('Please confirm', h('p', null, msg), { foot: [no, ok], onclose: function () { res(false); } });
  });
}

function askText(title, label, ph) {
  return new Promise(function (res) {
    var inp = h('input', { type: 'text', placeholder: ph || '' });
    var m, done = false;
    function go() { done = true; m.close(); res(inp.value.trim()); }
    inp.addEventListener('keydown', function (e) { if (e.key === 'Enter') go(); });
    m = modal(title, h('label', { class: 'fld' }, h('span', { class: 'lbl' }, label), inp), {
      foot: [h('button', { class: 'btn pri', onclick: go }, 'OK')], onclose: function () { if (!done) res(null); } });
    inp.focus();
  });
}

function fmtN(n) { return Number(n || 0).toLocaleString('en-IN'); }
function fmtT(ms) { return ms ? new Date(Number(ms)).toLocaleString() : '-'; }
function esc(s) { return String(s === undefined || s === null ? '' : s); }
function today() { var d = new Date(); return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0'); }

async function api(method, path, body) {
  var opts = { method: method, credentials: 'same-origin', headers: { 'X-Browser-FP': KT.fp, 'X-CSRF': KT.csrf } };
  if (body !== undefined) { opts.headers['Content-Type'] = 'application/json'; opts.body = JSON.stringify(body); }
  var r = await fetch('/admin/api' + path, opts);
  if (r.status === 404) { document.documentElement.innerHTML = '<body style="font:16px system-ui;padding:40px">404 Not Found</body>'; throw new Error('Not found'); }
  var j;
  try { j = await r.json(); } catch (e) { throw new Error('The server sent an unexpected response (' + r.status + ')'); }
  if (r.status === 401 && KT.user && typeof showLogin === 'function') { KT.user = ''; showLogin('Your session ended. Please sign in again.'); throw new Error('Signed out'); }
  if (!j.ok) throw new Error(j.error || 'Request failed');
  return j;
}
async function act(btn, fn) {
  if (btn) btn.disabled = true;
  try { return await fn(); } catch (e) { toast(e.message, true); } finally { if (btn) btn.disabled = false; }
}

/* ------------- form controls ------------- */
function colorControl(val) {
  var txt = h('input', { type: 'text', placeholder: '#RRGGBB or empty', maxlength: 9 });
  var pick = h('input', { type: 'color', 'aria-label': 'pick colour' });
  txt.value = val || '';
  function sync() { if (/^#[0-9a-fA-F]{6}$/.test(txt.value)) pick.value = txt.value; }
  sync();
  pick.addEventListener('input', function () { txt.value = pick.value.toUpperCase(); txt.dispatchEvent(new Event('input', { bubbles: true })); });
  txt.addEventListener('input', sync);
  var box = h('div', { class: 'colorbox' }, pick, txt);
  return { box: box, txt: txt };
}

function refOptions(name) {
  var r = KT.refs || {};
  if (name === 'scope') return [['home', 'Home (no category)']].concat((r.categories || []).map(function (c) { return [c.id, c.name]; }));
  if (name === 'tabs') return (r.tabs || []).map(function (t) { return [t.id, t.name + ' (' + (t.scope === 'home' ? 'Home' : catName(t.scope)) + ')']; });
  if (name === 'upi') return [['', 'Random UPI']].concat((r.upi || []).map(function (u) { return [u.id, u.name + ' - ' + u.upiId]; }));
  return [];
}
function catName(id) { var c = ((KT.refs || {}).categories || []).filter(function (x) { return x.id === id; })[0]; return c ? c.name : id; }

function inputFor(f, val) {
  var ctl, get, wrap;
  function lab(inner) { return h('label', { class: 'fld' }, h('span', { class: 'lbl' }, f.label), inner, f.help ? h('small', null, f.help) : null); }
  switch (f.type) {
    case 'bool':
      ctl = h('input', { type: 'checkbox' }); ctl.checked = !!val;
      return { el: h('label', { class: 'fld chk' }, ctl, h('span', null, f.label), f.help ? h('small', null, f.help) : null), get: function () { return ctl.checked; }, ctl: ctl };
    case 'textarea':
      ctl = h('textarea', { rows: f.rows || 4, class: f.code ? 'code' : '' }); ctl.value = val === undefined || val === null ? '' : val;
      return { el: lab(ctl), get: function () { return ctl.value; }, ctl: ctl };
    case 'int':
      ctl = h('input', { type: 'number', step: '1' }); ctl.value = val === undefined || val === null ? 0 : val;
      return { el: lab(ctl), get: function () { return Number(ctl.value || 0); }, ctl: ctl };
    case 'color':
      var cc = colorControl(val);
      return { el: lab(cc.box), get: function () { return cc.txt.value.trim(); }, ctl: cc.txt };
    case 'select':
      ctl = h('select');
      (f.opts || '').split('|').forEach(function (o) { ctl.append(h('option', { value: o }, o)); });
      ctl.value = val || (f.opts || '').split('|')[0];
      return { el: lab(ctl), get: function () { return ctl.value; }, ctl: ctl };
    case 'ref':
      ctl = h('select');
      refOptions(f.opts).forEach(function (o) { ctl.append(h('option', { value: o[0] }, o[1])); });
      ctl.value = val || '';
      return { el: lab(ctl), get: function () { return ctl.value; }, ctl: ctl };
    case 'list':
      ctl = h('input', { type: 'text', placeholder: 'comma separated' }); ctl.value = Array.isArray(val) ? val.join(', ') : (val || '');
      return { el: lab(ctl), get: function () { return ctl.value.split(',').map(function (s) { return s.trim(); }).filter(Boolean); }, ctl: ctl };
    case 'secret':
      ctl = h('input', { type: 'password', autocomplete: 'new-password' }); ctl.value = val || '';
      return { el: lab(ctl), get: function () { return ctl.value; }, ctl: ctl };
    default:
      ctl = h('input', { type: f.type === 'url' ? 'url' : 'text', maxlength: f.max || 2000 }); ctl.value = val === undefined || val === null ? '' : val;
      return { el: lab(ctl), get: function () { return ctl.value; }, ctl: ctl };
  }
}

function formFor(fields, values) {
  values = values || {};
  var inputs = fields.map(function (f) { return { f: f, i: inputFor(f, values[f.k]) }; });
  var el = h('div', { class: 'grid2' }, inputs.map(function (x) { return x.i.el; }));
  return {
    el: el, inputs: inputs,
    get: function () { var o = {}; inputs.forEach(function (x) { o[x.f.k] = x.i.get(); }); return o; }
  };
}

async function loadRefs() {
  if (KT.role === 'owner') {
    var all = await Promise.all(['categories', 'tabs', 'sections', 'upi'].map(function (n) { return api('GET', '/r/' + n); }));
    KT.refs = { categories: all[0].items, tabs: all[1].items, sections: all[2].items, upi: all[3].items };
  } else {
    var s = await api('GET', '/structure');
    KT.refs = { categories: s.categories, tabs: s.tabs, sections: s.sections, upi: [] };
  }
}

/* generic CRUD page for an admin-defined resource */
function crudPage(resName, o) {
  o = o || {};
  var res = KT.schema.resources.filter(function (r) { return r.name === resName; })[0];
  var host = h('div');
  async function load() {
    await loadRefs();
    var j = await api('GET', '/r/' + resName);
    render(j.items);
  }
  function cell(it, c) {
    if (c.render) return c.render(it);
    var v = it[c.k];
    if (typeof v === 'boolean') return h('span', { class: 'tag ' + (v ? 'ok' : '') }, v ? 'on' : 'off');
    if (c.ref) return (refOptions(c.ref).filter(function (r) { return r[0] === v; })[0] || ['', v || '-'])[1];
    return esc(v);
  }
  function render(items) {
    var cols = o.columns || res.fields.slice(0, 5).map(function (f) { return { k: f.k, label: f.label }; });
    host.replaceChildren(h('div', { class: 'row', style: { marginBottom: '12px' } }, h('h2', { class: 'grow' }, o.title || res.title),
      o.extraTop || null, h('button', { class: 'btn pri', onclick: function () { edit(null); } }, '+ Add')),
      h('div', { class: 'scroll' }, h('table', { class: 'tbl' },
        h('thead', null, h('tr', null, cols.map(function (c) { return h('th', null, c.label); }), h('th'))),
        h('tbody', null, items.length ? items.map(function (it) {
          return h('tr', null, cols.map(function (c) { return h('td', null, cell(it, c)); }),
            h('td', { class: 'right' }, o.rowExtra ? o.rowExtra(it) : null,
              h('button', { class: 'btn sm', onclick: function () { edit(it); } }, 'Edit'), ' ',
              h('button', { class: 'btn sm bad', onclick: function () { del(it); } }, 'Delete')));
        }) : h('tr', null, h('td', { colspan: cols.length + 1, class: 'muted' }, 'Nothing here yet.'))))));
  }
  function edit(it) {
    var fields = res.fields.map(function (f) { return Object.assign({}, f, resName === 'pages' && f.k === 'html' ? { rows: 16, code: true } : {}); });
    if (resName === 'pages' && it) fields = fields.filter(function (f) { return f.k !== 'slug'; });
    var vals = it || {};
    if (!it) res.fields.forEach(function (f) { if (f.def !== undefined) vals[f.k] = f.def; });
    var fm = formFor(fields, vals), m;
    var save = h('button', { class: 'btn pri', onclick: function () {
      act(save, async function () {
        await api(it ? 'PUT' : 'POST', '/r/' + resName + (it ? '/' + it.id : ''), fm.get());
        m.close(); toast('Saved'); await load(); if (o.onChange) o.onChange();
      });
    } }, 'Save');
    m = modal((it ? 'Edit ' : 'Add ') + res.title.toLowerCase(), fm.el, { wide: resName === 'pages', foot: [h('button', { class: 'btn', onclick: function () { m.close(); } }, 'Cancel'), save] });
  }
  async function del(it) {
    if (!await confirmBox('Delete "' + (it.name || it.title || it.question || it.slug || it.id) + '"?', 'Delete')) return;
    act(null, async function () { await api('DELETE', '/r/' + resName + '/' + it.id); toast('Deleted'); await load(); if (o.onChange) o.onChange(); });
  }
  host.refresh = load;
  load().catch(function (e) { host.textContent = e.message; });
  return host;
}

/* ------------- date range picker ------------- */
function rangePicker(onChange, initial) {
  var st = { range: initial || 'today', from: today(), to: today() };
  var seg = h('div', { class: 'seg' }), custom = h('span', { class: 'row' });
  var from = h('input', { type: 'date', value: st.from }), to = h('input', { type: 'date', value: st.to });
  function q() { return st.range === 'custom' ? 'from=' + from.value + '&to=' + to.value : 'range=' + st.range; }
  function draw() {
    seg.replaceChildren.apply(seg, [['today', 'Today'], ['yesterday', 'Yesterday'], ['all', 'All time'], ['custom', 'Custom']].map(function (r) {
      return h('button', { class: st.range === r[0] ? 'on' : '', onclick: function () { st.range = r[0]; draw(); onChange(q()); } }, r[1]);
    }));
    custom.replaceChildren.apply(custom, st.range === 'custom' ? [from, '\u2192', to, h('button', { class: 'btn sm', onclick: function () { onChange(q()); } }, 'Apply')] : []);
  }
  draw();
  return { el: h('div', { class: 'row' }, seg, custom), q: q };
}

function bars(rows, key) {
  var max = Math.max.apply(null, rows.map(function (r) { return r[key] || 0; }).concat([1]));
  return h('div', { class: 'bars', role: 'img', 'aria-label': 'daily ' + key }, rows.map(function (r) {
    return h('i', { title: r.day + ': ' + (r[key] || 0), style: { height: Math.max(2, Math.round(((r[key] || 0) / max) * 100)) + '%' } });
  }));
}

function table(cols, rows, onRow) {
  return h('div', { class: 'scroll' }, h('table', { class: 'tbl' },
    h('thead', null, h('tr', null, cols.map(function (c) { return h('th', null, c.label); }))),
    h('tbody', null, rows.length ? rows.map(function (r) {
      return h('tr', { class: onRow ? 'click' : '', onclick: onRow ? function () { onRow(r); } : null }, cols.map(function (c) { return h('td', null, c.render ? c.render(r) : esc(r[c.k])); }));
    }) : h('tr', null, h('td', { colspan: cols.length, class: 'muted' }, 'Nothing to show.')))));
}

function tabsBar(items, current, onPick) {
  return h('div', { class: 'tabs', role: 'tablist' }, items.map(function (it) {
    return h('button', { role: 'tab', class: current === it[0] ? 'on' : '', onclick: function () { onPick(it[0]); } }, it[1]);
  }));
}
function page(title, sub, extra) {
  return h('div', { class: 'pagehead' }, h('div', { class: 'grow' }, h('h1', null, title), sub ? h('p', null, sub) : null), extra || null);
}

/* ------------- phone preview of the Android app ------------- */
function previewEl(gid, vals) {
  var meta = KT.schema.groups.filter(function (g) { return g.id === gid; })[0] || {};
  var ui = Object.assign({}, KT.settings.ui), bt = Object.assign({}, KT.settings.buttons);
  if (gid === 'ui') Object.assign(ui, vals);
  if (gid === 'buttons') Object.assign(bt, vals);
  var scr = gid.indexOf('screen_') === 0 ? vals : {};
  var name = gid.indexOf('screen_') === 0 ? gid.slice(7) : 'home';
  function g(a, b) { return 'linear-gradient(160deg,' + a + ',' + b + ')'; }
  var tb = g(scr.toolbarStart || ui.toolbarStart, scr.toolbarEnd || ui.toolbarEnd), bg = g(scr.bgStart || ui.gradStart, scr.bgEnd || ui.gradEnd);
  var r = (ui.cardRadius || 12) + 'px', br = (ui.buttonRadius || 12) + 'px';
  var card = function (w, hh) { return h('b', { style: { background: ui.surface, borderRadius: r, width: w, height: hh } }); };
  var body = [];
  if (meta.prev === 'dialog') {
    body = [h('div', { class: 'dim' }, h('div', { class: 'dlg', style: { background: g(vals.bgStart || '#23212D', vals.bgEnd || '#1A1922'), color: vals.textColor || '#fff', borderRadius: (vals.radius || 20) + 'px' } },
      h('b', null, vals.title || ''), h('p', null, String(vals.message || '').replace('{cost}', '1').replace('{balance}', '12')),
      h('div', { class: 'btnp', style: { background: vals.button1Bg || ui.primary, color: vals.button1Text || '#000', borderRadius: br } }, vals.button1 || 'OK'),
      vals.button2 ? h('div', { class: 'btnp', style: { opacity: .8 } }, vals.button2) : null))];
  } else if (name === 'details') {
    body = [h('div', { class: 'car', style: { background: ui.surface, borderRadius: r, height: '150px' } }, 'Movie title'),
      h('div', { class: 'btnp', style: { background: bt.playBg, color: bt.playText, borderRadius: br } }, bt.playLabel),
      h('div', { class: 'btnp', style: { background: bt.downloadBg, color: bt.downloadText, borderRadius: br } }, bt.downloadLabel),
      h('div', { class: 'rowt' }, 'Related'), h('div', { class: 'pos' }, card('56px', '80px'), card('56px', '80px'), card('56px', '80px'))];
  } else if (name === 'wallet') {
    body = [h('div', { class: 'car', style: { background: ui.surface, borderRadius: r, height: '70px', fontSize: '22px' } }, '12 credits'),
      h('div', { class: 'btnp', style: { background: bt.rechargeBg, color: bt.rechargeText, borderRadius: br } }, bt.rechargeLabel),
      h('div', { class: 'btnp', style: { background: bt.earnBg, color: bt.earnText, borderRadius: br } }, bt.earnLabel),
      h('div', { class: 'rowt' }, 'History'), card('100%', '26px'), h('div', { style: { height: '5px' } }), card('100%', '26px')];
  } else if (name === 'profile') {
    body = ['Wallet', 'My Download', 'Support', 'Share', 'DMCA', 'Privacy Policy', 'About Me', 'Hire Me'].map(function (t) { return h('div', { style: { padding: '9px 4px', borderBottom: '1px solid rgba(255,255,255,.08)' } }, t); });
  } else {
    body = [h('div', { class: 'car', style: { background: g(ui.secondary, ui.primary), borderRadius: r } }, 'Featured'),
      h('div', { class: 'chips' }, ['Movies', 'Series', 'Live TV'].map(function (t, i) { return h('span', { class: 'chip' + (i ? '' : ' on'), style: i ? {} : { background: ui.tabIndicator } }, t); })),
      h('div', { class: 'rowt' }, 'Trending'), h('div', { class: 'pos' }, card('56px', '80px'), card('56px', '80px'), card('56px', '80px'), card('56px', '80px')),
      h('div', { class: 'rowt' }, 'Most watched'), h('div', { class: 'grid' }, card('', '70px'), card('', '70px'))];
  }
  var navItems = ['Home', 'Category', 'Downloads', 'Profile'];
  return h('div', { class: 'phone', style: { background: ui.background } },
    h('div', { class: 'tb', style: { background: tb } }, h('span', null, scr.title || KT.settings.app.name), h('span', null, '\u2315  \u25A3 12')),
    h('div', { class: 'bd', style: { background: bg } }, body),
    h('div', { class: 'nv', style: { background: ui.navBg } }, navItems.map(function (n, i) { return h('i', { style: { color: i === 0 ? ui.navActive : ui.navInactive } }, '\u25CF', h('br'), n); })));
}

/* settings group editor with live preview, save, undo, reset and version history */
function groupEditor(gid, opts) {
  opts = opts || {};
  var meta = KT.schema.groups.filter(function (g) { return g.id === gid; })[0];
  var fields = KT.schema.schema.filter(function (f) { return f.g === gid; }).map(function (f) { return { k: f.k, label: f.label, type: f.type, opts: f.opts, rows: f.type === 'textarea' ? 3 : undefined }; });
  var saved = Object.assign({}, KT.settings[gid]);
  var fm = formFor(fields, saved);
  var prevHost = h('div'), stack = [];
  function refresh() { if (meta.prev !== 'none') { var v = fm.get(); prevHost.replaceChildren(previewEl(gid, Object.assign({}, KT.settings[gid], v))); } }
  fm.el.addEventListener('input', refresh); fm.el.addEventListener('change', refresh);
  function fill(vals) { fm.inputs.forEach(function (x) { var c = x.i.ctl; var v = vals[x.f.k]; if (!c) return; if (c.type === 'checkbox') c.checked = !!v; else c.value = Array.isArray(v) ? v.join(', ') : (v === undefined || v === null ? '' : v); c.dispatchEvent(new Event('input', { bubbles: true })); }); }
  var saveBtn = h('button', { class: 'btn pri' }, 'Save changes');
  saveBtn.onclick = function () {
    act(saveBtn, async function () {
      var j = await api('PUT', '/settings/' + gid, fm.get());
      stack.push(saved); saved = Object.assign({}, j.values); KT.settings[gid] = saved; fill(saved); toast('Saved'); if (opts.onSave) opts.onSave();
    });
  };
  var undo = h('button', { class: 'btn', onclick: function () { fill(stack.length ? stack.pop() : saved); toast('Reverted the form'); } }, 'Undo changes');
  var reset = h('button', { class: 'btn bad', onclick: async function () {
    if (!await confirmBox('Reset "' + meta.title + '" to the default values?', 'Reset')) return;
    act(null, async function () { var j = await api('POST', '/settings/' + gid + '/reset'); saved = j.values; KT.settings[gid] = saved; fill(saved); toast('Reset to default'); });
  } }, 'Reset to default');
  var hist = h('button', { class: 'btn', onclick: function () {
    act(null, async function () {
      var j = await api('GET', '/settings/' + gid + '/history'), m;
      var list = j.items.length ? j.items.map(function (it) {
        return h('div', { class: 'row', style: { marginBottom: '8px' } }, h('span', { class: 'grow' }, fmtT(it.ts)), h('button', { class: 'btn sm', onclick: function () {
          act(null, async function () { var r = await api('POST', '/settings/' + gid + '/restore', { id: it.id }); saved = r.values; KT.settings[gid] = saved; fill(saved); m.close(); toast('Version restored'); });
        } }, 'Restore'));
      }) : h('p', { class: 'muted' }, 'No earlier versions yet.');
      m = modal('Earlier versions', list);
    });
  } }, 'History');
  var left = h('div', null, h('div', { class: 'row', style: { marginBottom: '8px' } }, h('h2', { class: 'grow' }, meta.title)), h('p', { class: 'muted', style: { marginTop: 0 } }, meta.help), fm.el,
    opts.extra || null, h('div', { class: 'row gap' }, saveBtn, undo, reset, hist));
  refresh();
  var el = meta.prev === 'none' ? left : h('div', { class: 'split' }, left, h('div', null, h('small', { style: { textAlign: 'center', marginBottom: '8px' } }, 'Live preview'), prevHost));
  return h('div', { class: 'card' }, el);
}
