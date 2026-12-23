// glonk.js starts a glonk game, built for the browser with the glonk.dev/web package, in an element of
// a page, draws its frames on a canvas of its own, and wires the keys, a paste, the pointer and the
// wheel to it. Copy it from glonk's module, as wasm_exec.js comes from Go:
//
//   cp "$(go list -m -f '{{.Dir}}' glonk.dev)/web/glonk.js" .
//
// It needs wasm_exec.js (Go) from the Go that built the game, already loaded, and a browser with
// WebGL2. It writes no style text into the page, so it plays under a content policy of style-src
// 'self'. One game runs on a page at a time.
"use strict";

(() => {
  // Box drawing, U+2500 to U+257F: five characters each, its arms up, right, down and left (0 none,
  // 1 light, 2 heavy, 3 double) and how it is drawn: "-" straight, "2", "3" or "4" dashes, "c" curved,
  // or a diagonal, "/", "\" or "x". glonk_test.mjs holds it to Unicode's names.
  const BOX =
    "0101-0202-1010-2020-01013020231010320203010140202410104202040110-0210-0120-0220-" +
    "0011-0012-0021-0022-1100-1200-2100-2200-1001-1002-2001-2002-1110-1210-2110-1120-" +
    "2120-2210-1220-2220-1011-1012-2011-1021-2021-2012-1022-2022-0111-0112-0211-0212-" +
    "0121-0122-0221-0222-1101-1102-1201-1202-2101-2102-2201-2202-1111-1112-1211-1212-" +
    "2111-1121-2121-2112-2211-1122-1221-2212-1222-2122-2221-2222-01012020221010220202" +
    "0303-3030-0310-0130-0330-0013-0031-0033-1300-3100-3300-1003-3001-3003-1310-3130-" +
    "3330-1013-3031-3033-0313-0131-0333-1303-3101-3303-1313-3131-3333-0110c0011c1001c" +
    "1100c0000/0000\\0000x0001-1000-0100-0010-0002-2000-0200-0020-0201-1020-0102-2010-";

  // The 256 palette colors as 0xRRGGBB, the engine's own table (engine/color.go): xterm's.
  const PALETTE = new Uint32Array(256);
  [0x000000, 0xcd0000, 0x00cd00, 0xcdcd00, 0x0000ee, 0xcd00cd, 0x00cdcd, 0xe5e5e5,
    0x7f7f7f, 0xff0000, 0x00ff00, 0xffff00, 0x5c5cff, 0xff00ff, 0x00ffff, 0xffffff].forEach((c, i) => { PALETTE[i] = c; });
  const level = [0, 95, 135, 175, 215, 255];
  for (let i = 0; i < 216; i++) PALETTE[16 + i] = level[(i / 36) | 0] << 16 | level[((i / 6) | 0) % 6] << 8 | level[i % 6];
  for (let i = 0; i < 24; i++) PALETTE[232 + i] = (8 + 10 * i) * 0x010101;

  // A cell's color is kept as the engine keeps it: 0 the page's own, 0x1000000 | n palette color n,
  // 0x2000000 | 0xRRGGBB an exact one. Its attributes are the engine's bits: 1 bold, 2 dim,
  // 4 underline, 8 reverse.
  const params = new Int32Array(32);

  /**
   * Reads a frame as the engine writes it (engine/framebuffer.go, appendFrame) into cells, which holds
   * ch, fg, bg and at, one entry a cell, row by row. Each row starts with a cursor move and the style
   * is reset at its end; a cell is an optional style and one character. A frame cut short sets the
   * cells it reached and leaves the rest as they were.
   */
  function parse(b, cols, rows, { ch, fg, bg, at }) {
    const n = b.length;
    let row = 0, col = 0, f = 0, k = 0, a = 0;
    for (let i = 0; i < n;) {
      const c = b[i];
      if (c === 0x1b) {
        if (b[i + 1] !== 0x5b) { i++; continue; }
        // ESC [, numbers split by ; or :, then a final byte. Other bytes inside are passed over.
        let p = 0, j = i + 2;
        params[0] = 0;
        for (; j < n; j++) {
          const d = b[j];
          if (d >= 0x40 && d <= 0x7e) break;
          if (d >= 0x30 && d <= 0x39) params[p] = params[p] * 10 + d - 0x30;
          else if ((d === 0x3b || d === 0x3a) && p < 31) params[++p] = 0;
        }
        if (j >= n) break;
        i = j + 1;
        if (b[j] === 0x48) {
          row = (params[0] || 1) - 1;
          col = (p > 0 && params[1] || 1) - 1;
        } else if (b[j] === 0x6d) {
          for (let r = 0; r <= p; r++) {
            const v = params[r];
            if (v === 0) f = k = a = 0;
            else if (v === 1 || v === 2 || v === 4) a |= v;
            else if (v === 7) a |= 8;
            else if (v === 39) f = 0;
            else if (v === 49) k = 0;
            else if (v === 38 || v === 48) {
              let color = -1;
              if (r + 2 <= p && params[r + 1] === 5) {
                color = 0x1000000 | params[r + 2] & 255;
                r += 2;
              } else if (r + 4 <= p && params[r + 1] === 2) {
                color = 0x2000000 | (params[r + 2] & 255) << 16 | (params[r + 3] & 255) << 8 | params[r + 4] & 255;
                r += 4;
              }
              if (color >= 0) {
                if (v === 38) f = color;
                else k = color;
              }
            }
          }
        }
        continue;
      }
      // One character, in UTF-8.
      let cp = c, len = 1;
      if (c >= 0xf0) { cp = c & 7; len = 4; } else if (c >= 0xe0) { cp = c & 15; len = 3; } else if (c >= 0xc0) { cp = c & 31; len = 2; } else if (c >= 0x80 || c < 0x20) { i++; continue; }
      if (i + len > n) break;
      for (let m = 1; m < len; m++) cp = cp << 6 | b[i + m] & 63;
      i += len;
      if (row >= 0 && row < rows && col >= 0 && col < cols) {
        const x = row * cols + col;
        ch[x] = cp;
        fg[x] = f;
        bg[x] = k;
        at[x] = a;
      }
      col++;
    }
  }

  // What a color stands for, d where it is the page's own.
  const rgb = (c, d) => (c >>> 24 === 1 ? PALETTE[c & 255] : c >>> 24 === 2 ? c & 0xffffff : d);

  /**
   * How a cell looks, as xterm.js drew it: [foreground, background, underlined], each color
   * 0xRRGGBB. Reverse swaps the two, the page's own colors too; bold makes palette colors 0 to 7
   * their bright 8 to 15; dim draws the foreground half over the background.
   */
  function look(fg, bg, at, pageFg, pageBg) {
    if (at & 8) [fg, bg, pageFg, pageBg] = [bg, fg, pageBg, pageFg];
    if (at & 1 && fg >>> 24 === 1 && (fg & 255) < 8) fg += 8;
    let f = rgb(fg, pageFg);
    const k = rgb(bg, pageBg);
    if (at & 2) f = ((f >> 16) + (k >> 16) + 1) >> 1 << 16 | ((f >> 8 & 255) + (k >> 8 & 255) + 1) >> 1 << 8 | ((f & 255) + (k & 255) + 1) >> 1;
    return [f, k, (at & 4) !== 0];
  }

  // Draws block element cp (U+2580 to U+259F) in a cell w by h, by the fractions it names.
  function drawBlock(c, cp, w, h) {
    const rect = (x0, y0, x1, y1) => c.fillRect(x0, y0, x1 - x0, y1 - y0);
    const down = (k) => Math.round(k * h / 8), across = (k) => Math.round(k * w / 8);
    if (cp === 0x2580) rect(0, 0, w, down(4));
    else if (cp <= 0x2588) rect(0, h - down(cp - 0x2580), w, h);
    else if (cp <= 0x258f) rect(0, 0, across(0x2590 - cp), h);
    else if (cp === 0x2590) rect(across(4), 0, w, h);
    else if (cp <= 0x2593) {
      c.globalAlpha = (cp - 0x2590) / 4;
      rect(0, 0, w, h);
      c.globalAlpha = 1;
    } else if (cp === 0x2594) rect(0, 0, w, down(1));
    else if (cp === 0x2595) rect(w - across(1), 0, w, h);
    else {
      // The quadrants, as bits: 1 upper left, 2 upper right, 4 lower left, 8 lower right.
      const q = [4, 8, 1, 13, 9, 7, 11, 2, 6, 14][cp - 0x2596], mx = across(4), my = down(4);
      if (q & 1) rect(0, 0, mx, my);
      if (q & 2) rect(mx, 0, w, my);
      if (q & 4) rect(0, my, mx, h);
      if (q & 8) rect(mx, my, w, h);
    }
  }

  // Draws box character cp (U+2500 to U+257F) in a cell w by h, from its arms in BOX: each arm a
  // stroke from its edge into the middle, a double one a thick stroke with its middle taken out.
  function drawBox(c, cp, w, h) {
    const e = (cp - 0x2500) * 5, kind = BOX[e + 4];
    const arm = [+BOX[e], +BOX[e + 1], +BOX[e + 2], +BOX[e + 3]]; // up, right, down, left
    const t = Math.max(1, Math.round(w / 6)), size = [0, t, 2 * t, 3 * t];
    // Where a stroke s thick across the middle starts: along x for an upright one, along y for a level one.
    const mx = (s) => Math.round((w - s) / 2), my = (s) => Math.round((h - s) / 2);
    const rect = (x0, y0, x1, y1) => c.fillRect(x0, y0, x1 - x0, y1 - y0);
    c.lineWidth = t;
    c.strokeStyle = "#fff";

    if (kind === "/" || kind === "\\" || kind === "x") {
      c.beginPath();
      if (kind !== "\\") { c.moveTo(w, 0); c.lineTo(0, h); }
      if (kind !== "/") { c.moveTo(0, 0); c.lineTo(w, h); }
      c.stroke();
      return;
    }
    if (kind === "c") {
      const x = mx(t) + t / 2, y = my(t) + t / 2, ex = arm[1] ? w : 0, ey = arm[2] ? h : 0;
      c.beginPath();
      c.moveTo(x, ey);
      c.arcTo(x, y, ex, y, Math.min(x, w - x, y, h - y));
      c.lineTo(ex, y);
      c.stroke();
      return;
    }
    if (kind !== "-") {
      const level = arm[1] > 0, s = size[level ? arm[1] : arm[0]], long = level ? w : h, n = +kind;
      const gap = Math.max(1, Math.round(long / n / 4));
      for (let i = 0; i < n; i++) {
        const a = Math.round(i * long / n), b = Math.round((i + 1) * long / n) - gap;
        if (level) rect(a, my(s), b, my(s) + s);
        else rect(mx(s), a, mx(s) + s, b);
      }
      return;
    }

    // Arm i (0 up, 1 right, 2 down, 3 left) as a stroke s thick from its edge into the middle, up to
    // [a, b] on its own axis: up and left end at b, right and down start at a.
    const stroke = (i, s, [a, b], fill = rect) => {
      if (i === 0) fill(mx(s), 0, mx(s) + s, b);
      else if (i === 1) fill(a, my(s), w, my(s) + s);
      else if (i === 2) fill(mx(s), a, mx(s) + s, h);
      else fill(0, my(s), b, my(s) + s);
    };
    const clear = (x0, y0, x1, y1) => c.clearRect(x0, y0, x1 - x0, y1 - y0);
    // Where a stroke s thick across the middle lies, on arm i's axis.
    const span = (i, s) => (i % 2 ? [mx(s), mx(s) + s] : [my(s), my(s) + s]);
    const crossing = (i) => [arm[(i + 1) % 4], arm[(i + 3) % 4]];
    const widest = (i) => Math.max(...crossing(i).map((a) => size[a]));
    const doubles = (i) => crossing(i).filter((a) => a === 3).length;
    // A double is a stroke three lines thick with its middle line taken out, and singles go on top.
    for (let i = 0; i < 4; i++) if (arm[i] === 3) stroke(i, 3 * t, span(i, doubles(i) ? 3 * t : Math.max(t, widest(i))));
    for (let i = 0; i < 4; i++) if (arm[i] === 3) stroke(i, t, span(i, t), clear);
    for (let i = 0; i < 4; i++) {
      if (!arm[i] || arm[i] === 3) continue;
      const [a, b] = span(i, 3 * t), s = size[arm[i]];
      if (doubles(i) === 2 && !arm[(i + 2) % 4]) stroke(i, s, [b - t, a + t]); // meets the nearer line of a double going by
      else if (doubles(i) === 1) stroke(i, s, [a, b]); // turns a double's corner, to its farther line
      else stroke(i, s, span(i, widest(i) || s));
    }
  }

  const VERTEX = `#version 300 es
void main() {
  gl_Position = vec4(float(gl_VertexID & 1) * 2.0 - 1.0, float(gl_VertexID >> 1) * 2.0 - 1.0, 0.0, 1.0);
}`;
  // Each pixel finds its cell, the cell's two colors and glyph, and its own spot in the glyph, which
  // is white: its coverage mixes the background into the foreground. A background that is not opaque has
  // the picture over it, the pixel of it under this one's middle, and at half its letter is dim.
  const FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
uniform highp usampler2D glyphs;
uniform sampler2D colors, atlas, picture;
uniform ivec2 cell, line, whole;
uniform int height, across;
out vec4 color;
void main() {
  ivec2 p = ivec2(int(gl_FragCoord.x), int(float(height) - gl_FragCoord.y));
  ivec2 c = p / cell, at = p - c * cell;
  vec4 fg = texelFetch(colors, ivec2(2 * c.x, c.y), 0);
  vec4 bg = texelFetch(colors, ivec2(2 * c.x + 1, c.y), 0);
  int g = int(texelFetch(glyphs, c, 0).r);
  float a = texelFetch(atlas, ivec2(g % across, g / across) * cell + at, 0).a;
  if (fg.a > 0.5 && at.y >= line.x && at.y < line.y) a = 1.0;
  if (bg.a < 0.9) {
    vec4 under = texelFetch(picture, (2 * p + 1) * textureSize(picture, 0) / (2 * whole), 0);
    bg.rgb = mix(bg.rgb, under.rgb, under.a);
    if (bg.a > 0.1) a *= 0.5;
  }
  color = vec4(mix(bg.rgb, fg.rgb, a), 1.0);
}`;

  // Held from a call of glonkPlay until its game ends or it fails, so that two calls at once cannot
  // both start a game.
  let starting = false;

  /**
   * Starts the game at options.game in box, an element on the page, on a canvas of cols by rows cells.
   * options.game is the URL of the build, .wasm, or .wasm.gz gzipped, which is unpacked here.
   * options.font is a CSS font, as "24px VT323, monospace": its size is a cell's height, rounded to
   * whole device pixels with the cell half as wide, and its family draws every character but box
   * drawing and block elements, which are drawn by rule. options.colors gives { foreground,
   * background }, CSS colors for what the game leaves to the page.
   *
   * It resolves once the game runs, to { done, stop, size }: done is a promise of how the game ended,
   * "quit" or what went wrong, stop ends it, and size(px) makes the font px tall, a positive number, and
   * the canvas with it: the grid and the game stay as they are. It rejects where the game cannot be
   * loaded or started.
   */
  globalThis.glonkPlay = async function glonkPlay(box, options) {
    if (globalThis.glonk || starting) throw new Error("a glonk game is already running on this page");
    starting = true;
    try {
      return await play(box, options);
    } catch (err) {
      starting = false;
      throw err;
    }
  };

  const play = async (box, { game, cols = 80, rows = 24, font = "16px monospace", colors = {} }) => {
    // One cell's glyph is drawn here, in white, then copied into the atlas. Its font's size in px is
    // the cell's height. A font the canvas cannot read leaves the pen's font as it was, so the pen
    // first gets one no page names, and a font that leaves it so is refused.
    const slot = document.createElement("canvas");
    const pen = slot.getContext("2d");
    pen.font = "1px glonk-unread";
    const unread = pen.font;
    pen.font = font;
    const base = pen.font;
    let px = parseFloat(base.match(/([\d.]+)px/)?.[1]);
    if (base === unread || !(px > 0) || px !== parseFloat(String(font).match(/([\d.]+)px/i)?.[1])) {
      throw new Error(`the font must be a CSS font with its size in px, as "16px monospace", not ${JSON.stringify(font)}`);
    }
    // Bold text is drawn in the font with its weight, where it gives one, made bold: "bold 300 16px X"
    // is no font.
    const bold = base.replace(/^(.*?)(?:\b(?:\d+|bolder|bold|lighter)\s+)?([\d.]+px)/, "$1bold $2");

    // A browser without WebGL2 is told so before it downloads the game.
    const canvas = document.createElement("canvas");
    canvas.tabIndex = 0;
    // The canvas takes the focus, so it takes box's name, where the page gave box one.
    if (box.hasAttribute("aria-label")) canvas.setAttribute("aria-label", box.getAttribute("aria-label"));
    const gl = canvas.getContext("webgl2", { alpha: false, antialias: false, depth: false, stencil: false });
    if (!gl) throw new Error("this browser has no WebGL2 to draw the game");

    const answer = await fetch(game);
    if (!answer.ok) throw new Error(`could not load the game (${answer.status})`);
    const body = /\.gz$/.test(new URL(game, location.href).pathname)
      ? answer.body.pipeThrough(new DecompressionStream("gzip")) : answer.body;
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(await new Response(body).arrayBuffer(), go.importObject);

    // Any CSS color, as a canvas paints it, so that oklch() or color-mix() read as well as #fff.
    // One that is not a color leaves the fallback. It is read back on a canvas of its own, made for
    // reading, so that slot, which draws the glyphs, is never read.
    const dot = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
    const read = (css, fallback) => {
      dot.fillStyle = fallback;
      dot.fillStyle = css ?? fallback;
      dot.clearRect(0, 0, 1, 1);
      dot.fillRect(0, 0, 1, 1);
      const [r, g, b] = dot.getImageData(0, 0, 1, 1).data;
      return r << 16 | g << 8 | b;
    };
    const page = { fg: read(colors.foreground, "#e5e5e5"), bg: read(colors.background, "#000000") };
    await Promise.all([base, bold].map((f) => document.fonts?.load(f).catch(() => {})));

    const count = cols * rows;
    const cells = { ch: new Uint32Array(count).fill(32), fg: new Uint32Array(count), bg: new Uint32Array(count), at: new Uint8Array(count) };
    const rgba = new Uint8Array(count * 8), glyph = new Uint16Array(count);
    const most = Math.min(4096, gl.getParameter(gl.MAX_TEXTURE_SIZE));
    // A cell is whole device pixels, twice as tall as wide, from the font's size and the screen's
    // ratio of device pixels to CSS pixels. All of it is worked out again when either changes.
    let dpr, w, h, face, boldFace, across, down;
    const cellWidth = () => Math.max(1, Math.floor(px * (devicePixelRatio || 1) / 2));
    const measure = () => {
      dpr = devicePixelRatio || 1;
      w = cellWidth();
      h = 2 * w;
      face = base.replace(/[\d.]+px/, `${h}px`);
      boldFace = bold.replace(/[\d.]+px/, `${h}px`);
      slot.width = w;
      slot.height = h;
      // Sizing the slot resets the pen to 10px sans-serif, which a face the canvas refused would keep.
      pen.font = face;
      canvas.width = cols * w;
      canvas.height = rows * h;
      canvas.style.width = `${cols * w / dpr}px`;
      canvas.style.height = `${rows * h / dpr}px`;
      across = Math.max(1, Math.min(64, Math.floor(most / w)));
      down = Math.max(1, Math.min(Math.ceil(1024 / across), Math.floor(most / h)));
    };
    measure();
    // Where xterm.js puts a letter: its ideographic baseline on the cell's bottom, in Firefox its bottom.
    const baseline = /Firefox/.test(navigator.userAgent) ? "bottom" : "ideographic";
    // The glyphs in the atlas, by key: a character's code, negated for bold text. Slot 0 is blank.
    const known = new Map(), keys = [0];

    const store = (key, g) => {
      const cp = Math.abs(key);
      pen.clearRect(0, 0, w, h);
      pen.fillStyle = "#fff";
      if (cp >= 0x2500 && cp <= 0x257f) drawBox(pen, cp, w, h);
      else if (cp >= 0x2580 && cp <= 0x259f) drawBlock(pen, cp, w, h);
      else {
        pen.font = key < 0 ? boldFace : face;
        pen.textBaseline = baseline;
        const text = String.fromCodePoint(cp), wide = pen.measureText(text).width;
        // A character wider than its cell, as a fallback font may draw one, is narrowed to fit it.
        if (wide > w) pen.setTransform(w / wide, 0, 0, 1, 0, 0);
        pen.fillText(text, 0, h);
        pen.setTransform(1, 0, 0, 1, 0, 0);
      }
      gl.activeTexture(gl.TEXTURE2);
      gl.texSubImage2D(gl.TEXTURE_2D, 0, (g % across) * w, Math.floor(g / across) * h, gl.RGBA, gl.UNSIGNED_BYTE, slot);
    };
    const glyphOf = (cp, bold) => {
      if (cp === 32) return 0;
      const key = bold && (cp < 0x2500 || cp > 0x259f) ? -cp : cp;
      let g = known.get(key);
      if (g === undefined) {
        if (keys.length === across * down) return -1;
        g = keys.length;
        keys.push(key);
        known.set(key, g);
        store(key, g);
      }
      return g;
    };

    // The picture under the last frame, if it had one: its size in pixels, and four bytes each. A fresh one
    // came for the next frame.
    let pictured = false, fresh = false, wide = 1, tall = 1, picture = new Uint8Array(4);

    // Turns the cells into the two textures' data. A frame with more glyphs than the atlas holds
    // starts the atlas over, once.
    const paint = (again) => {
      const { ch, fg, bg, at } = cells;
      let pf = -1, pb = -1, pa = -1, f = 0, k = 0, u = false, solid = 255, lc = -1, lb = -1, lg = 0;
      for (let i = 0; i < count; i++) {
        if (fg[i] !== pf || bg[i] !== pb || at[i] !== pa) {
          pf = fg[i]; pb = bg[i]; pa = at[i];
          // The page's own background has the picture over it, and the shader dims a letter there.
          const under = pictured && pb === 0 && !(pa & 8);
          [f, k, u] = look(pf, pb, under ? pa & ~2 : pa, page.fg, page.bg);
          solid = !under ? 255 : pa & 2 ? 128 : 0;
        }
        const o = i * 8;
        rgba[o] = f >> 16; rgba[o + 1] = f >> 8; rgba[o + 2] = f; rgba[o + 3] = u ? 255 : 0;
        rgba[o + 4] = k >> 16; rgba[o + 5] = k >> 8; rgba[o + 6] = k; rgba[o + 7] = solid;
        if (ch[i] !== lc || (pa & 1) !== lb) {
          lc = ch[i]; lb = pa & 1;
          lg = glyphOf(lc, lb);
          if (lg < 0 && !again) {
            known.clear();
            keys.length = 1;
            return paint(true);
          }
          lg = Math.max(lg, 0);
        }
        glyph[i] = lg;
      }
    };

    // The program and the textures, made again on a new ratio or size and after a lost context.
    let program, textures = [];
    const texture = (unit, format, tw, th) => {
      const t = gl.createTexture();
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, t);
      gl.texStorage2D(gl.TEXTURE_2D, 1, format, tw, th);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      return t;
    };
    const setup = () => {
      if (program) {
        gl.deleteProgram(program);
        for (const t of textures) gl.deleteTexture(t);
      }
      program = gl.createProgram();
      for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]]) {
        const shader = gl.createShader(type);
        gl.shaderSource(shader, source);
        gl.compileShader(shader);
        // A lost context answers nothing, which is no failure: it is all made again once restored.
        if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
          throw new Error(`this browser could not compile the player's shader: ${gl.getShaderInfoLog(shader)}`);
        }
        gl.attachShader(program, shader);
        gl.deleteShader(shader);
      }
      gl.linkProgram(program);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
        throw new Error(`this browser could not link the player's shaders: ${gl.getProgramInfoLog(program)}`);
      }
      gl.useProgram(program);
      textures = [[gl.R16UI, cols, rows], [gl.RGBA8, 2 * cols, rows], [gl.RGBA8, across * w, down * h], [gl.RGBA8, wide, tall]]
        .map(([format, tw, th], unit) => texture(unit, format, tw, th));
      const at = (name) => gl.getUniformLocation(program, name);
      gl.uniform1i(at("glyphs"), 0);
      gl.uniform1i(at("colors"), 1);
      gl.uniform1i(at("atlas"), 2);
      gl.uniform1i(at("picture"), 3);
      gl.uniform2i(at("whole"), canvas.width, canvas.height);
      gl.uniform2i(at("cell"), w, h);
      // Underlined as xterm.js draws it: a line a font size over 15 thick, its thickness above the bottom.
      const thick = Math.max(1, Math.floor(h / 15));
      gl.uniform2i(at("line"), h - 2 * thick, h - thick);
      gl.uniform1i(at("height"), rows * h);
      gl.uniform1i(at("across"), across);
      gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
      gl.viewport(0, 0, canvas.width, canvas.height);
      for (let g = 1; g < keys.length; g++) store(keys[g], g);
    };
    const draw = () => {
      if (gl.isContextLost()) return;
      gl.activeTexture(gl.TEXTURE0);
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, cols, rows, gl.RED_INTEGER, gl.UNSIGNED_SHORT, glyph);
      gl.activeTexture(gl.TEXTURE1);
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, 2 * cols, rows, gl.RGBA, gl.UNSIGNED_BYTE, rgba);
      if (pictured) {
        gl.activeTexture(gl.TEXTURE3);
        gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, wide, tall, gl.RGBA, gl.UNSIGNED_BYTE, picture);
      }
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    };
    setup();

    // What the page tells the game, each heard on box in the capture phase.
    const listeners = [];
    const on = (type, fn, options = true, target = box) => {
      target.addEventListener(type, fn, options);
      listeners.push([target, type, fn, options]);
    };
    const call = (name, ...args) => globalThis.glonk?.[name]?.(...args);
    const mods = (e) => (e.shiftKey ? 1 : 0) | (e.altKey ? 2 : 0) | (e.ctrlKey ? 4 : 0) | (e.metaKey ? 8 : 0);
    const mine = () => box.contains(document.activeElement);

    // A lost context is drawn again, from the last frame, once the browser gives it back.
    let ended = false;
    on("webglcontextlost", (e) => e.preventDefault(), false, canvas);
    on("webglcontextrestored", () => {
      if (ended) return;
      // What the lost context made is gone with it.
      program = undefined;
      setup();
      draw();
    }, false, canvas);

    // Makes the cells again for the font's size and the ratio of now, starts the atlas over at their
    // size, and draws the last frame again.
    const remake = () => {
      measure();
      known.clear();
      keys.length = 1;
      setup();
      paint(false);
      draw();
    };
    const size = (to) => {
      if (ended) return;
      if (!(Number.isFinite(to) && to > 0)) {
        throw new Error(`the size must be a positive number of px, as 16, not ${typeof to === "string" ? JSON.stringify(to) : to}`);
      }
      px = to;
      // Everything drawn comes from the cell and the ratio, and a small change of size often changes neither.
      if (cellWidth() !== w || (devicePixelRatio || 1) !== dpr) remake();
    };

    // A zoom, or a move to a screen of another ratio, makes the cells again in whole device pixels
    // of the new ratio.
    let ratio;
    const rescale = () => {
      if (ended) return;
      remake();
      follow();
    };
    const follow = () => {
      ratio = matchMedia(`(resolution: ${devicePixelRatio || 1}dppx)`);
      ratio.addEventListener("change", rescale, { once: true });
    };
    follow();

    // Tab leaves the game and Command is the browser's: neither is the game's.
    const browsers = (e) => e.key === "Tab" || e.metaKey;
    on("keydown", (e) => {
      if (browsers(e)) return;
      e.preventDefault();
      call("key", e.key, e.code, mods(e), e.repeat ? 2 : 1);
    });
    on("keyup", (e) => {
      if (browsers(e)) return;
      call("key", e.key, e.code, mods(e), 3);
    });
    on("paste", (e) => {
      const text = e.clipboardData?.getData("text");
      e.preventDefault();
      if (text) call("paste", text);
    });
    on("focusin", () => call("focus", true));
    on("focusout", () => call("focus", false));

    // The pointer, in the cell it is over. Over box but off the grid, as in a margin round the canvas,
    // it is in none, and the game hears nothing. A button held in a move is the left, the middle or
    // the right.
    const cell = (e) => {
      const r = canvas.getBoundingClientRect();
      const col = Math.floor((e.clientX - r.left) * cols / r.width), row = Math.floor((e.clientY - r.top) * rows / r.height);
      return col >= 0 && col < cols && row >= 0 && row < rows ? [col, row] : null;
    };
    const pointer = (kind, button, e) => {
      const at = cell(e);
      if (at) call("pointer", kind, button, ...at);
    };
    const heldButton = (b) => (b & 1 ? 0 : b & 4 ? 1 : b & 2 ? 2 : -1);
    on("pointermove", (e) => pointer("move", heldButton(e.buttons), e));
    on("pointerdown", (e) => pointer("down", e.button, e));
    on("pointerup", (e) => pointer("up", e.button, e));
    // A press anywhere in box gives the game the keyboard. Only its mousedown's default, which would
    // start a selection, is stopped, so a drag selects nothing and the page still hears the press: a
    // sound library may wait for one to start its audio. Taking the focus scrolls nothing, or a press
    // on a game partly in view would move it under the pointer.
    on("pointerdown", () => canvas.focus({ preventScroll: true }), false);
    on("mousedown", (e) => e.preventDefault(), false);
    // The wheel and the right button are the game's only while it has the keyboard, so that a visitor
    // can still scroll the page past it.
    on("wheel", (e) => {
      if (!mine()) return;
      e.preventDefault();
      if (e.deltaY) pointer("wheel", e.deltaY < 0 ? 0 : 1, e);
      if (e.deltaX) pointer("wheel", e.deltaX < 0 ? 2 : 3, e);
    }, { capture: true, passive: false });
    on("contextmenu", (e) => { if (mine()) e.preventDefault(); });

    box.append(canvas);
    let finish;
    const done = new Promise((resolve) => { finish = resolve; });
    globalThis.glonk = {
      cols, rows,
      // The picture under the frame that comes next, kept for when that is drawn again.
      picture: (buf, pw, ph) => {
        if (document.hidden) return;
        if (pw !== wide || ph !== tall) {
          picture = new Uint8Array(4 * pw * ph);
          gl.deleteTexture(textures[3]);
          textures[3] = texture(3, gl.RGBA8, wide = pw, tall = ph);
        }
        picture.set(buf.subarray(0, picture.length));
        fresh = true;
      },
      // A hidden tab draws nothing. Each frame comes whole, so the first one after it shows again
      // draws all of it.
      frame: (buf, n) => {
        if (document.hidden) return;
        pictured = fresh;
        fresh = false;
        parse(buf.subarray(0, n), cols, rows, cells);
        paint(false);
        draw();
      },
      done: (message) => {
        ended = true;
        ratio.removeEventListener("change", rescale);
        for (const [target, type, fn, options] of listeners) target.removeEventListener(type, fn, options);
        gl.getExtension("WEBGL_lose_context")?.loseContext();
        canvas.remove();
        delete globalThis.glonk;
        starting = false;
        finish(message);
      },
    };
    go.run(instance); // never settles: the game's Run does not return
    canvas.focus({ preventScroll: true });
    return { done, stop: () => call("stop"), size };
  };
})();
