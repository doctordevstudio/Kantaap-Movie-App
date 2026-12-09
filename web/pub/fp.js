/* Browser fingerprint: a SHA-256 over stable browser/device traits. The server never trusts it alone:
   it is hashed again with a server secret, bound to the session and combined with IP and a device cookie. */
(function () {
  async function sha256(s) {
    try {
      const b = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s));
      return Array.from(new Uint8Array(b)).map(function (x) { return x.toString(16).padStart(2, '0'); }).join('');
    } catch (e) {
      let h = 2166136261;
      for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
      return ('00000000' + (h >>> 0).toString(16)).repeat(8);
    }
  }
  function canvasSig() {
    try {
      const c = document.createElement('canvas'); c.width = 240; c.height = 60;
      const x = c.getContext('2d'); x.textBaseline = 'top'; x.font = "16px Arial";
      x.fillStyle = '#f60'; x.fillRect(0, 0, 100, 30); x.fillStyle = '#069'; x.fillText('Kantaap-fp \u2603 123', 2, 15);
      x.strokeStyle = 'rgba(120,10,200,.6)'; x.beginPath(); x.arc(60, 30, 20, 0, 6.28); x.stroke();
      return c.toDataURL();
    } catch (e) { return 'nocanvas'; }
  }
  function glSig() {
    try {
      const c = document.createElement('canvas');
      const g = c.getContext('webgl') || c.getContext('experimental-webgl');
      if (!g) return 'nogl';
      const d = g.getExtension('WEBGL_debug_renderer_info');
      return d ? g.getParameter(d.UNMASKED_VENDOR_WEBGL) + '|' + g.getParameter(d.UNMASKED_RENDERER_WEBGL) : String(g.getParameter(g.VERSION));
    } catch (e) { return 'glerr'; }
  }
  window.ktFingerprint = async function () {
    if (window.__ktfp) return window.__ktfp;
    const n = navigator, s = screen;
    const parts = [n.userAgent, n.language, (n.languages || []).join(','), n.platform, n.hardwareConcurrency, n.deviceMemory,
      n.maxTouchPoints, s.width + 'x' + s.height + 'x' + s.colorDepth, window.devicePixelRatio,
      Intl.DateTimeFormat().resolvedOptions().timeZone, new Date().getTimezoneOffset(), canvasSig(), glSig()];
    window.__ktfp = await sha256(parts.join('||'));
    return window.__ktfp;
  };
})();
