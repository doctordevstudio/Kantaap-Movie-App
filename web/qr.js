/* Minimal QR Code generator (byte mode, error correction M, versions 1-10). No dependencies. */
var QR = (function () {
  var EXP = new Array(512), LOG = new Array(256), x = 1, i;
  for (i = 0; i < 255; i++) { EXP[i] = x; LOG[x] = i; x <<= 1; if (x & 256) x ^= 0x11d; }
  for (i = 255; i < 512; i++) EXP[i] = EXP[i - 255];
  function gmul(a, b) { return a && b ? EXP[LOG[a] + LOG[b]] : 0; }
  function rsGen(n) {
    var g = [1];
    for (var i = 0; i < n; i++) { var ng = new Array(g.length + 1).fill(0); for (var j = 0; j < g.length; j++) { ng[j] ^= g[j]; ng[j + 1] ^= gmul(g[j], EXP[i]); } g = ng; }
    return g;
  }
  function rsEnc(data, n) {
    var g = rsGen(n), res = data.concat(new Array(n).fill(0));
    for (var i = 0; i < data.length; i++) { var c = res[i]; if (c) for (var j = 0; j < g.length; j++) res[i + j] ^= gmul(g[j], c); }
    return res.slice(data.length);
  }
  // [ec codewords per block, [[blocks, data codewords per block], ...]] for level M
  var T = [null, [10, [[1, 16]]], [16, [[1, 28]]], [26, [[1, 44]]], [18, [[2, 32]]], [24, [[2, 43]]], [16, [[4, 27]]],
    [18, [[4, 31]]], [22, [[2, 38], [2, 39]]], [22, [[3, 36], [2, 37]]], [26, [[4, 43], [1, 44]]]];
  var ALIGN = [null, [], [6, 18], [6, 22], [6, 26], [6, 30], [6, 34], [6, 22, 38], [6, 24, 42], [6, 26, 46], [6, 28, 50]];
  function dataCw(v) { return T[v][1].reduce(function (a, b) { return a + b[0] * b[1]; }, 0); }
  function utf8(s) { return Array.from(new TextEncoder().encode(s)); }
  function bit(n, i) { return (n >>> i) & 1; }

  function build(text) {
    var bytes = utf8(text), v, cc;
    for (v = 1; v <= 10; v++) { cc = v < 10 ? 8 : 16; if (4 + cc + 8 * bytes.length <= dataCw(v) * 8) break; }
    if (v > 10) throw new Error('text too long for QR');
    var bits = [];
    function push(val, len) { for (var i = len - 1; i >= 0; i--) bits.push(bit(val, i)); }
    push(4, 4); push(bytes.length, cc); bytes.forEach(function (b) { push(b, 8); });
    var cap = dataCw(v) * 8;
    for (i = 0; i < 4 && bits.length < cap; i++) bits.push(0);
    while (bits.length % 8) bits.push(0);
    var data = [];
    for (i = 0; i < bits.length; i += 8) { var b = 0; for (var k = 0; k < 8; k++) b = (b << 1) | bits[i + k]; data.push(b); }
    for (var pad = 0xEC; data.length < dataCw(v); pad ^= 0xEC ^ 0x11) data.push(pad);
    var ec = T[v][0], blocks = [], pos = 0;
    T[v][1].forEach(function (g) { for (var n = 0; n < g[0]; n++) { blocks.push(data.slice(pos, pos + g[1])); pos += g[1]; } });
    var eccs = blocks.map(function (bl) { return rsEnc(bl, ec); }), out = [], maxLen = Math.max.apply(null, blocks.map(function (b) { return b.length; }));
    for (i = 0; i < maxLen; i++) blocks.forEach(function (bl) { if (i < bl.length) out.push(bl[i]); });
    for (i = 0; i < ec; i++) eccs.forEach(function (e) { out.push(e[i]); });

    var size = 17 + 4 * v, m = [], fn = [];
    for (i = 0; i < size; i++) { m.push(new Array(size).fill(0)); fn.push(new Array(size).fill(false)); }
    function set(x, y, d) { m[y][x] = d ? 1 : 0; fn[y][x] = true; }
    for (i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0); }
    function finder(cx, cy) {
      for (var dy = -4; dy <= 4; dy++) for (var dx = -4; dx <= 4; dx++) {
        var d = Math.max(Math.abs(dx), Math.abs(dy)), xx = cx + dx, yy = cy + dy;
        if (xx >= 0 && xx < size && yy >= 0 && yy < size) set(xx, yy, d !== 2 && d !== 4);
      }
    }
    finder(3, 3); finder(size - 4, 3); finder(3, size - 4);
    var ap = ALIGN[v], last = ap.length - 1;
    ap.forEach(function (cx, a) { ap.forEach(function (cy, b) {
      if ((a === 0 && b === 0) || (a === 0 && b === last) || (a === last && b === 0)) return;
      for (var dy = -2; dy <= 2; dy++) for (var dx = -2; dx <= 2; dx++) set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
    }); });
    function formatBits(mask) {
      var d = (0 << 3) | mask, rem = d;
      for (var i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
      var bits = ((d << 10) | rem) ^ 0x5412;
      for (i = 0; i <= 5; i++) set(8, i, bit(bits, i));
      set(8, 7, bit(bits, 6)); set(8, 8, bit(bits, 7)); set(7, 8, bit(bits, 8));
      for (i = 9; i < 15; i++) set(14 - i, 8, bit(bits, i));
      for (i = 0; i < 8; i++) set(size - 1 - i, 8, bit(bits, i));
      for (i = 8; i < 15; i++) set(8, size - 15 + i, bit(bits, i));
      set(8, size - 8, true);
    }
    formatBits(0);
    if (v >= 7) {
      var rem = v;
      for (i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1F25);
      var vb = (v << 12) | rem;
      for (i = 0; i < 18; i++) { var a = size - 11 + (i % 3), b2 = Math.floor(i / 3); set(a, b2, bit(vb, i)); set(b2, a, bit(vb, i)); }
    }
    var idx = 0;
    for (var right = size - 1; right >= 1; right -= 2) {
      if (right === 6) right = 5;
      for (var vert = 0; vert < size; vert++) for (var j = 0; j < 2; j++) {
        var cx = right - j, upward = ((right + 1) & 2) === 0, cy = upward ? size - 1 - vert : vert;
        if (!fn[cy][cx] && idx < out.length * 8) { m[cy][cx] = bit(out[idx >>> 3], 7 - (idx & 7)); idx++; }
      }
    }
    var MASKS = [
      function (x, y) { return (x + y) % 2 === 0; }, function (x, y) { return y % 2 === 0; }, function (x, y) { return x % 3 === 0; },
      function (x, y) { return (x + y) % 3 === 0; }, function (x, y) { return (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0; },
      function (x, y) { return (x * y) % 2 + (x * y) % 3 === 0; }, function (x, y) { return ((x * y) % 2 + (x * y) % 3) % 2 === 0; },
      function (x, y) { return ((x + y) % 2 + (x * y) % 3) % 2 === 0; }];
    function applyMask(k) { for (var y = 0; y < size; y++) for (var x = 0; x < size; x++) if (!fn[y][x] && MASKS[k](x, y)) m[y][x] ^= 1; }
    function penalty() {
      var p = 0, y, x, run, dark = 0;
      for (y = 0; y < size; y++) {
        run = 1;
        for (x = 1; x < size; x++) { if (m[y][x] === m[y][x - 1]) { run++; if (run === 5) p += 3; else if (run > 5) p++; } else run = 1; }
      }
      for (x = 0; x < size; x++) {
        run = 1;
        for (y = 1; y < size; y++) { if (m[y][x] === m[y - 1][x]) { run++; if (run === 5) p += 3; else if (run > 5) p++; } else run = 1; }
      }
      for (y = 0; y < size - 1; y++) for (x = 0; x < size - 1; x++) if (m[y][x] === m[y][x + 1] && m[y][x] === m[y + 1][x] && m[y][x] === m[y + 1][x + 1]) p += 3;
      for (y = 0; y < size; y++) for (x = 0; x < size; x++) dark += m[y][x];
      return p + Math.floor(Math.abs(dark * 20 - size * size * 10) / (size * size)) * 10;
    }
    var best = 0, bestP = Infinity;
    for (var k2 = 0; k2 < 8; k2++) { formatBits(k2); applyMask(k2); var pp = penalty(); if (pp < bestP) { bestP = pp; best = k2; } applyMask(k2); }
    formatBits(best); applyMask(best);
    return m;
  }
  function svg(text, px) {
    var m = build(text), n = m.length, q = 4, d = '';
    for (var y = 0; y < n; y++) for (var x = 0; x < n; x++) if (m[y][x]) d += 'M' + (x + q) + ',' + (y + q) + 'h1v1h-1z';
    var s = (n + q * 2);
    return '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ' + s + ' ' + s + '" width="' + (px || 220) + '" height="' + (px || 220) + '" shape-rendering="crispEdges" role="img" aria-label="QR code"><rect width="100%" height="100%" fill="#fff"/><path d="' + d + '" fill="#000"/></svg>';
  }
  return { matrix: build, svg: svg };
})();
if (typeof module !== 'undefined') module.exports = QR;
