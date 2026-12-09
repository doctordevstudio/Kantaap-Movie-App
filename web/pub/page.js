/* Earn redirect page and shortener callback page (served by the backend, no inline scripts). */
(function () {
  var cfg = JSON.parse(document.getElementById('cfg').textContent);
  var t = document.getElementById('t'), s = document.getElementById('s'), x = document.getElementById('x');
  function say(title, text) { t.textContent = title || ''; s.textContent = text || ''; }
  function openApp() {
    if (!cfg.deepLink) return;
    var a = document.createElement('a'); a.className = 'btn'; a.href = cfg.deepLink; a.textContent = cfg.openApp || 'Open app';
    x.appendChild(a);
  }
  function fail() { say(cfg.errorTitle, cfg.errorText); openApp(); }
  async function post(url, body) {
    var r = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'same-origin' });
    return r.json();
  }
  async function run() {
    if (cfg.mode === 'error') return fail();
    var fp = await window.ktFingerprint();
    if (cfg.mode === 'earn') {
      say(cfg.title, cfg.subtitle);
      var wait = Math.max(1, Number(cfg.wait) || 2);
      var bar = document.createElement('div'); bar.className = 'bar'; var u = document.createElement('u'); bar.appendChild(u); x.appendChild(bar);
      u.style.transitionDuration = wait + 's'; requestAnimationFrame(function () { requestAnimationFrame(function () { u.style.width = '100%'; }); });
      var started = Date.now(), res;
      try { res = await post('/earn/' + encodeURIComponent(cfg.sid) + '/bind', { fp: fp }); } catch (e) { return fail(); }
      if (!res || !res.ok || !res.url) return fail();
      var left = Math.max(0, wait * 1000 - (Date.now() - started));
      setTimeout(function () { location.replace(res.url); }, left);
      return;
    }
    if (cfg.mode === 'callback') {
      say(cfg.title, cfg.subtitle);
      var out;
      try { out = await post('/callback/verify', { s: cfg.sid, t: cfg.tok, fp: fp }); } catch (e) { return fail(); }
      x.textContent = '';
      document.getElementById('card').className = out.ok ? 'ok' : '';
      if (out.status === 'ok') { say(cfg.successTitle, String(cfg.successText || '').replace('{credits}', out.credits)); openApp(); }
      else if (out.status === 'too_fast') { say(cfg.tooFastTitle, cfg.tooFastText); openApp(); }
      else fail();
    }
  }
  run().catch(fail);
})();
