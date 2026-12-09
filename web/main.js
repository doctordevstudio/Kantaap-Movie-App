'use strict';
var root = document.getElementById('root');

var NAV = [
  ['dashboard', '\u25A6', 'Dashboard'], ['structure/home', '\u2302', 'App Dashboard'], ['categories', '\u25A4', 'Category'], ['videos', '\u25B6', 'Videos'], ['carousel', '\u25AD', 'Carousel'],
  ['sep', 'Money'], ['shortener', '\u21AA', 'Shortener'], ['upi', '\u20B9', 'Upi'], ['purchase', '\u2630', 'Purchase'], ['credits', '\u25C9', 'Credit'], ['users', '\u263A', 'Users'],
  ['sep', 'Design'], ['activity', '\u25A3', 'Activity'], ['fragment', '\u25A7', 'Fragment'], ['dialog', '\u25A2', 'Dialog'], ['pages', '\u2338', 'Pages & FAQs'],
  ['sep', 'System'], ['logs', '\u2263', 'Logs'], ['admins', '\u2655', 'Admins'], ['api', '\u2699', 'Api'], ['settings', '\u2692', 'Settings'], ['security', '\u26BF', 'Security']
];

function loginFrame(inner) {
  root.replaceChildren(h('div', { class: 'login' }, h('div', { class: 'card' }, h('div', { class: 'stripe' }), h('div', { class: 'in' }, inner))));
}

async function showLogin(msg) {
  var u = h('input', { type: 'text', autocomplete: 'username', placeholder: 'Username' }), p = h('input', { type: 'password', autocomplete: 'current-password', placeholder: 'Password' });
  var err = h('p', { class: 'err', role: 'alert' }, msg || ''), tsHost = h('div'), tsToken = '';
  var go = h('button', { class: 'btn pri', style: { width: '100%', justifyContent: 'center' } }, 'Sign in');
  var s = await fetch('/admin/api/session', { credentials: 'same-origin', headers: { 'X-Browser-FP': KT.fp } }).then(function (r) { return r.status === 404 ? null : r.json(); }).catch(function () { return {}; });
  if (s === null) { document.documentElement.innerHTML = '<body style="font:16px system-ui;padding:40px">404 Not Found</body>'; return; }
  var ts = (s && s.turnstile) || {};
  if (ts.enabled && ts.siteKey) {
    var sc = document.createElement('script'); sc.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'; sc.async = true;
    sc.onload = function () { window.turnstile.render(tsHost, { sitekey: ts.siteKey, theme: KT.theme, callback: function (t) { tsToken = t; } }); };
    document.head.append(sc);
  }
  async function submit() {
    err.textContent = '';
    go.disabled = true;
    try {
      var r = await fetch('/admin/api/login', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-Browser-FP': KT.fp }, body: JSON.stringify({ username: u.value.trim(), password: p.value, turnstile: tsToken }) });
      if (r.status === 404) { document.documentElement.innerHTML = '<body style="font:16px system-ui;padding:40px">404 Not Found</body>'; return; }
      var j = await r.json();
      if (!j.ok) { err.textContent = j.error || 'Sign-in failed'; if (window.turnstile && ts.enabled) window.turnstile.reset(); return; }
      p.value = '';
      if (j.next === 'setup') await showSetup(j.ticket); else showCode(j.ticket);
    } catch (e) { err.textContent = 'Could not reach the server.'; } finally { go.disabled = false; }
  }
  go.onclick = submit;
  p.addEventListener('keydown', function (e) { if (e.key === 'Enter') submit(); });
  loginFrame([h('h1', null, s && s.appName ? s.appName + ' admin' : 'Admin'), h('label', { class: 'fld' }, u), h('label', { class: 'fld' }, p), tsHost, err, go,
    h('small', { style: { marginTop: '14px' } }, 'Protected by two-factor authentication. Too many wrong attempts block this browser.')]);
  u.focus();
}

function codeControls(ticket, first) {
  var code = h('input', { type: 'text', inputmode: 'numeric', maxlength: 6, autocomplete: 'one-time-code', placeholder: '6-digit code', style: { fontSize: '1.4rem', letterSpacing: '.3em', textAlign: 'center' } });
  var err = h('p', { class: 'err', role: 'alert' }), btn = h('button', { class: 'btn pri', style: { width: '100%', justifyContent: 'center' } }, first ? 'Enable 2FA and sign in' : 'Verify');
  async function verify() {
    err.textContent = ''; btn.disabled = true;
    try {
      var r = await fetch('/admin/api/login/verify', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-Browser-FP': KT.fp }, body: JSON.stringify({ ticket: ticket, code: code.value.trim() }) });
      if (r.status === 404) { document.documentElement.innerHTML = '<body style="font:16px system-ui;padding:40px">404 Not Found</body>'; return; }
      var j = await r.json();
      if (!j.ok) { err.textContent = j.error || 'Invalid code'; return; }
      KT.csrf = j.csrf; KT.user = j.user; KT.role = j.role; KT.id = j.id;
      await startApp();
    } catch (e) { err.textContent = 'Could not reach the server.'; } finally { btn.disabled = false; }
  }
  btn.onclick = verify;
  code.addEventListener('keydown', function (e) { if (e.key === 'Enter') verify(); });
  return { code: code, err: err, btn: btn };
}

function showCode(ticket) {
  var c = codeControls(ticket, false);
  loginFrame([h('h1', null, 'Two-factor code'), h('p', { class: 'muted' }, 'Open your authenticator app and enter the current 6-digit code.'), h('label', { class: 'fld' }, c.code), c.err, c.btn]);
  c.code.focus();
}

async function showSetup(ticket) {
  var r = await fetch('/admin/api/2fa/setup', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-Browser-FP': KT.fp }, body: JSON.stringify({ ticket: ticket }) });
  var j = await r.json();
  if (!j.ok) return showLogin(j.error);
  var c = codeControls(ticket, true);
  loginFrame([h('h1', null, 'Set up two-factor login'), h('p', { class: 'muted' }, 'Scan this QR code with Google Authenticator, Authy or any TOTP app, or type the key by hand. Then enter the 6-digit code.'),
    h('div', { style: { textAlign: 'center', margin: '12px 0' } }, h('div', { class: 'qr', html: QR.svg(j.uri, 200) })), h('small', null, 'Key (if you cannot scan):'), h('div', { class: 'secret mono', style: { margin: '4px 0 14px' } }, j.secret.replace(/(.{4})/g, '$1 ').trim()),
    h('label', { class: 'fld' }, c.code), c.err, c.btn]);
  c.code.focus();
}

/* ---------- app shell and router ---------- */
async function startApp() {
  KT.schema = KT.role === 'owner' ? await api('GET', '/schema') : null;
  if (KT.role === 'owner') KT.settings = (await api('GET', '/settings')).values;
  else { KT.schema = { resources: [], schema: [], groups: [] }; KT.settings = {}; }
  buildShell();
  route();
}

function buildShell() {
  var side = h('aside', { class: 'side', 'aria-label': 'Navigation' });
  var items = KT.role === 'owner' ? NAV : [['videos', '\u25B6', 'Videos']];
  side.append(h('div', { class: 'stripe' }), h('div', { class: 'brand' }, h('b', null, (KT.settings.app && KT.settings.app.name) || 'Kantaap'), h('span', null, 'Admin panel')),
    h('nav', { class: 'nav' }, items.map(function (n) { return n[0] === 'sep' ? h('div', { class: 'sep' }, n[1]) : h('a', { href: '#/' + n[0], 'data-r': n[0] }, h('i', null, n[1]), n[2]); })));
  var burger = h('button', { class: 'btn burger', 'aria-label': 'Menu', onclick: function () { side.classList.toggle('open'); } }, '\u2630');
  var theme = h('button', { class: 'btn', onclick: function () { setTheme(KT.theme === 'dark' ? 'light' : 'dark'); theme.textContent = KT.theme === 'dark' ? '\u263E Night' : '\u2600 Day'; }, 'aria-label': 'Toggle day or night mode' }, KT.theme === 'dark' ? '\u263E Night' : '\u2600 Day');
  var out = h('button', { class: 'btn', onclick: function () { act(out, async function () { await api('POST', '/logout'); KT.user = ''; showLogin(); }); } }, 'Sign out');
  var main = h('main', { class: 'main' }, h('div', { class: 'top' }, burger, h('span', { class: 'grow' }), h('span', { class: 'muted' }, KT.user, ' \u00b7 ', KT.role), theme, out), h('div', { class: 'content', id: 'view' }));
  root.replaceChildren(h('div', { class: 'shell' }, side, main));
  side.addEventListener('click', function (e) { if (e.target.closest('a')) side.classList.remove('open'); });
}

async function route() {
  if (!KT.user) return;
  var view = $('#view'); if (!view) return;
  var parts = (location.hash.replace(/^#\//, '') || (KT.role === 'owner' ? 'dashboard' : 'videos')).split('/');
  var name = parts[0], arg = parts[1];
  if (KT.role !== 'owner' && name !== 'videos') { location.hash = '#/videos'; return; }
  document.querySelectorAll('.nav a').forEach(function (a) { var r = a.getAttribute('data-r'); a.classList.toggle('on', r === name || r === name + '/' + arg || (name === 'structure' && r === 'structure/home' && arg === 'home') || (name === 'structure' && arg !== 'home' && r === 'categories')); });
  var fn = KT.pages[name];
  if (!fn) { view.replaceChildren(page('Not found', 'This page does not exist.')); return; }
  view.replaceChildren(h('p', { class: 'muted' }, 'Loading\u2026'));
  try { if (KT.role === 'owner' && !KT.settings.app) KT.settings = (await api('GET', '/settings')).values; var el = await fn(arg); view.replaceChildren(el); window.scrollTo(0, 0); }
  catch (e) { if (KT.user) view.replaceChildren(h('div', { class: 'notice' }, 'Could not load this page: ' + e.message)); }
}
window.addEventListener('hashchange', route);

(async function boot() {
  setTheme(KT.theme);
  try { KT.fp = await window.ktFingerprint(); } catch (e) { KT.fp = 'fallback-' + navigator.userAgent.length + '-' + screen.width + 'x' + screen.height + '-xxxxxxxx'; }
  var r = await fetch('/admin/api/session', { credentials: 'same-origin', headers: { 'X-Browser-FP': KT.fp } }).catch(function () { return null; });
  if (!r) { root.textContent = 'Cannot reach the server.'; return; }
  if (r.status === 404) { document.documentElement.innerHTML = '<body style="font:16px system-ui;padding:40px">404 Not Found</body>'; return; }
  var j = await r.json();
  if (j.state === 'ok') { KT.csrf = j.csrf; KT.user = j.user; KT.role = j.role; KT.id = j.id; await startApp(); }
  else showLogin();
})();
