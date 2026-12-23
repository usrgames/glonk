// Tests of glonk.js, run by Node's own test runner with nothing to install: node --test web/
//
// The frames in testdata were written by glonk's engine as web.Run writes them, in true color:
// examples cube3d (in characters and in half blocks), world and sprites at 80 by 24 on their tenth
// frame, and codes, a frame that holds every code of the grammar, with the engine's palette. Each
// holds the bytes and the cells they were written from.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import vm from "node:vm";

const source = readFileSync(new URL("glonk.js", import.meta.url), "utf8");

// glonk.js keeps its parts inside one function; a copy run here hands them out.
const parts = (() => {
  const end = "\n})();\n";
  assert.ok(source.endsWith(end), "glonk.js no longer ends with its function's call");
  const context = vm.createContext({});
  vm.runInContext(`${source.slice(0, -end.length)}\nglobalThis.parts = { BOX, PALETTE, parse, look };${end}`, context);
  return context.parts;
})();

const fixture = (name) => JSON.parse(gunzipSync(readFileSync(new URL(`testdata/${name}.json.gz`, import.meta.url))));
const bytes = (f) => new Uint8Array(Buffer.from(f.frame, "base64"));
const grid = (n) => ({ ch: new Uint32Array(n), fg: new Uint32Array(n), bg: new Uint32Array(n), at: new Uint8Array(n) });
const cell = (g, i) => [g.ch[i], g.fg[i], g.bg[i], g.at[i]];
const want = (f, i) => f.cells.slice(4 * i, 4 * i + 4);
const where = (f, i) => `row ${Math.floor(i / f.cols)}, column ${i % f.cols}`;
// look as an array of this realm, which deepEqual compares by its prototype too.
const look = (...args) => [...parts.look(...args)];
const examples = ["codes", "cube3d", "cube3d-pixels", "world", "sprites"];

test("reads each recorded frame into the cells it was written from", () => {
  for (const name of examples) {
    const f = fixture(name), g = grid(f.cols * f.rows);
    parts.parse(bytes(f), f.cols, f.rows, g);
    for (let i = 0; i < f.cols * f.rows; i++) {
      assert.deepEqual(cell(g, i), want(f, i), `${name}, ${where(f, i)}: [character, foreground, background, attributes]`);
    }
  }
});

test("the frame of codes holds every code of the grammar", () => {
  const text = Buffer.from(bytes(fixture("codes"))).toString("latin1");
  const seen = new Set();
  for (const [, list] of text.matchAll(/\x1b\[([\d;]*)m/g)) {
    const codes = list.split(";").map(Number);
    for (let i = 0; i < codes.length; i++) {
      if (codes[i] === 38 || codes[i] === 48) {
        seen.add(`${codes[i]};${codes[i + 1]}`);
        i += codes[i + 1] === 5 ? 2 : 4;
      } else seen.add(String(codes[i]));
    }
  }
  for (const code of ["0", "1", "2", "4", "7", "38;2", "38;5", "39", "48;2", "48;5", "49"]) {
    assert.ok(seen.has(code), `wanted code ${code} in the frame, found ${[...seen].join(" ")}`);
  }
});

test("a frame cut short sets the cells it reached and leaves the rest", () => {
  const before = fixture("world"), f = fixture("cube3d"), b = bytes(f), n = f.cols * f.rows;
  assert.equal(before.cols * before.rows, n);
  let reached = 0;
  for (let cut = 0; cut <= b.length; cut++) {
    const g = grid(n);
    for (let i = 0; i < n; i++) [g.ch[i], g.fg[i], g.bg[i], g.at[i]] = want(before, i);
    parts.parse(b.subarray(0, cut), f.cols, f.rows, g);
    let i = 0;
    while (i < n && JSON.stringify(cell(g, i)) === JSON.stringify(want(f, i))) i++;
    for (let j = i; j < n; j++) {
      assert.deepEqual(cell(g, j), want(before, j), `cut at byte ${cut}: ${where(f, j)} is neither frame's`);
    }
    assert.ok(i >= reached, `cut at byte ${cut} reached fewer cells than a shorter cut`);
    reached = i;
  }
  assert.equal(reached, n);
});

test("a palette color is the engine's", () => {
  assert.deepEqual(Array.from(parts.PALETTE), fixture("codes").palette);
  assert.deepEqual(look(0x1000000 | 208, 0x1000000 | 17, 0, 1, 2), [0xff8700, 0x00005f, false]);
});

test("the page's two colors stand in for the defaults, swapped by reverse", () => {
  const fg = 0x45ff86, bg = 0x030a05, red = 0x2000000 | 0xdc2828;
  assert.deepEqual(look(0, 0, 0, fg, bg), [fg, bg, false]);
  assert.deepEqual(look(0, 0, 8, fg, bg), [bg, fg, false]);
  assert.deepEqual(look(red, 0, 0, fg, bg), [0xdc2828, bg, false]);
  assert.deepEqual(look(red, 0, 8, fg, bg), [bg, 0xdc2828, false]);
  assert.deepEqual(look(0, red, 0, fg, bg), [fg, 0xdc2828, false]);
});

test("bold brightens palette colors 0 to 7, dim halves the foreground, underline is kept", () => {
  const fg = 0x45ff86, bg = 0x030a05;
  assert.deepEqual(look(0x1000001, 0, 1, fg, bg), [0xff0000, bg, false]);
  assert.deepEqual(look(0x1000009, 0, 1, fg, bg), [0xff0000, bg, false]);
  assert.deepEqual(look(0x1000010, 0, 1, fg, bg), [0x000000, bg, false]);
  assert.deepEqual(look(0x2000001, 0, 1, fg, bg), [0x000001, bg, false]);
  assert.deepEqual(look(0x2ffffff, 0x2000000, 2, fg, bg), [0x808080, 0, false]);
  assert.deepEqual(look(0, 0, 4, fg, bg), [fg, bg, true]);
});

// Unicode's name of each box drawing character, U+2500 to U+257F, less "BOX DRAWINGS ".
const NAMES = [
  "LIGHT HORIZONTAL", "HEAVY HORIZONTAL", "LIGHT VERTICAL", "HEAVY VERTICAL",
  "LIGHT TRIPLE DASH HORIZONTAL", "HEAVY TRIPLE DASH HORIZONTAL", "LIGHT TRIPLE DASH VERTICAL",
  "HEAVY TRIPLE DASH VERTICAL", "LIGHT QUADRUPLE DASH HORIZONTAL",
  "HEAVY QUADRUPLE DASH HORIZONTAL", "LIGHT QUADRUPLE DASH VERTICAL",
  "HEAVY QUADRUPLE DASH VERTICAL", "LIGHT DOWN AND RIGHT", "DOWN LIGHT AND RIGHT HEAVY",
  "DOWN HEAVY AND RIGHT LIGHT", "HEAVY DOWN AND RIGHT", "LIGHT DOWN AND LEFT",
  "DOWN LIGHT AND LEFT HEAVY", "DOWN HEAVY AND LEFT LIGHT", "HEAVY DOWN AND LEFT",
  "LIGHT UP AND RIGHT", "UP LIGHT AND RIGHT HEAVY", "UP HEAVY AND RIGHT LIGHT",
  "HEAVY UP AND RIGHT", "LIGHT UP AND LEFT", "UP LIGHT AND LEFT HEAVY", "UP HEAVY AND LEFT LIGHT",
  "HEAVY UP AND LEFT", "LIGHT VERTICAL AND RIGHT", "VERTICAL LIGHT AND RIGHT HEAVY",
  "UP HEAVY AND RIGHT DOWN LIGHT", "DOWN HEAVY AND RIGHT UP LIGHT",
  "VERTICAL HEAVY AND RIGHT LIGHT", "DOWN LIGHT AND RIGHT UP HEAVY",
  "UP LIGHT AND RIGHT DOWN HEAVY", "HEAVY VERTICAL AND RIGHT", "LIGHT VERTICAL AND LEFT",
  "VERTICAL LIGHT AND LEFT HEAVY", "UP HEAVY AND LEFT DOWN LIGHT", "DOWN HEAVY AND LEFT UP LIGHT",
  "VERTICAL HEAVY AND LEFT LIGHT", "DOWN LIGHT AND LEFT UP HEAVY", "UP LIGHT AND LEFT DOWN HEAVY",
  "HEAVY VERTICAL AND LEFT", "LIGHT DOWN AND HORIZONTAL", "LEFT HEAVY AND RIGHT DOWN LIGHT",
  "RIGHT HEAVY AND LEFT DOWN LIGHT", "DOWN LIGHT AND HORIZONTAL HEAVY",
  "DOWN HEAVY AND HORIZONTAL LIGHT", "RIGHT LIGHT AND LEFT DOWN HEAVY",
  "LEFT LIGHT AND RIGHT DOWN HEAVY", "HEAVY DOWN AND HORIZONTAL", "LIGHT UP AND HORIZONTAL",
  "LEFT HEAVY AND RIGHT UP LIGHT", "RIGHT HEAVY AND LEFT UP LIGHT", "UP LIGHT AND HORIZONTAL HEAVY",
  "UP HEAVY AND HORIZONTAL LIGHT", "RIGHT LIGHT AND LEFT UP HEAVY", "LEFT LIGHT AND RIGHT UP HEAVY",
  "HEAVY UP AND HORIZONTAL", "LIGHT VERTICAL AND HORIZONTAL", "LEFT HEAVY AND RIGHT VERTICAL LIGHT",
  "RIGHT HEAVY AND LEFT VERTICAL LIGHT", "VERTICAL LIGHT AND HORIZONTAL HEAVY",
  "UP HEAVY AND DOWN HORIZONTAL LIGHT", "DOWN HEAVY AND UP HORIZONTAL LIGHT",
  "VERTICAL HEAVY AND HORIZONTAL LIGHT", "LEFT UP HEAVY AND RIGHT DOWN LIGHT",
  "RIGHT UP HEAVY AND LEFT DOWN LIGHT", "LEFT DOWN HEAVY AND RIGHT UP LIGHT",
  "RIGHT DOWN HEAVY AND LEFT UP LIGHT", "DOWN LIGHT AND UP HORIZONTAL HEAVY",
  "UP LIGHT AND DOWN HORIZONTAL HEAVY", "RIGHT LIGHT AND LEFT VERTICAL HEAVY",
  "LEFT LIGHT AND RIGHT VERTICAL HEAVY", "HEAVY VERTICAL AND HORIZONTAL",
  "LIGHT DOUBLE DASH HORIZONTAL", "HEAVY DOUBLE DASH HORIZONTAL", "LIGHT DOUBLE DASH VERTICAL",
  "HEAVY DOUBLE DASH VERTICAL", "DOUBLE HORIZONTAL", "DOUBLE VERTICAL",
  "DOWN SINGLE AND RIGHT DOUBLE", "DOWN DOUBLE AND RIGHT SINGLE", "DOUBLE DOWN AND RIGHT",
  "DOWN SINGLE AND LEFT DOUBLE", "DOWN DOUBLE AND LEFT SINGLE", "DOUBLE DOWN AND LEFT",
  "UP SINGLE AND RIGHT DOUBLE", "UP DOUBLE AND RIGHT SINGLE", "DOUBLE UP AND RIGHT",
  "UP SINGLE AND LEFT DOUBLE", "UP DOUBLE AND LEFT SINGLE", "DOUBLE UP AND LEFT",
  "VERTICAL SINGLE AND RIGHT DOUBLE", "VERTICAL DOUBLE AND RIGHT SINGLE",
  "DOUBLE VERTICAL AND RIGHT", "VERTICAL SINGLE AND LEFT DOUBLE", "VERTICAL DOUBLE AND LEFT SINGLE",
  "DOUBLE VERTICAL AND LEFT", "DOWN SINGLE AND HORIZONTAL DOUBLE",
  "DOWN DOUBLE AND HORIZONTAL SINGLE", "DOUBLE DOWN AND HORIZONTAL",
  "UP SINGLE AND HORIZONTAL DOUBLE", "UP DOUBLE AND HORIZONTAL SINGLE", "DOUBLE UP AND HORIZONTAL",
  "VERTICAL SINGLE AND HORIZONTAL DOUBLE", "VERTICAL DOUBLE AND HORIZONTAL SINGLE",
  "DOUBLE VERTICAL AND HORIZONTAL", "LIGHT ARC DOWN AND RIGHT", "LIGHT ARC DOWN AND LEFT",
  "LIGHT ARC UP AND LEFT", "LIGHT ARC UP AND RIGHT", "LIGHT DIAGONAL UPPER RIGHT TO LOWER LEFT",
  "LIGHT DIAGONAL UPPER LEFT TO LOWER RIGHT", "LIGHT DIAGONAL CROSS", "LIGHT LEFT", "LIGHT UP",
  "LIGHT RIGHT", "LIGHT DOWN", "HEAVY LEFT", "HEAVY UP", "HEAVY RIGHT", "HEAVY DOWN",
  "LIGHT LEFT AND HEAVY RIGHT", "LIGHT UP AND HEAVY DOWN", "HEAVY LEFT AND LIGHT RIGHT",
  "HEAVY UP AND LIGHT DOWN"
];

// arms reads a name as glonk.js's table writes it: up, right, down and left (0 none, 1 light,
// 2 heavy, 3 double), then how it is drawn.
function arms(name) {
  const weight = { LIGHT: 1, SINGLE: 1, HEAVY: 2, DOUBLE: 3 };
  const sides = { UP: [0], RIGHT: [1], DOWN: [2], LEFT: [3], HORIZONTAL: [1, 3], VERTICAL: [0, 2] };
  const arm = [0, 0, 0, 0];
  const words = name.split(" ");
  if (words.includes("DIAGONAL")) {
    return `0000${{ "UPPER RIGHT TO LOWER LEFT": "/", "UPPER LEFT TO LOWER RIGHT": "\\", CROSS: "x" }[name.split("DIAGONAL ")[1]]}`;
  }
  if (words.includes("DASH")) {
    for (const s of sides[words[3]]) arm[s] = weight[words[0]];
    return arm.join("") + { DOUBLE: 2, TRIPLE: 3, QUADRUPLE: 4 }[words[1]];
  }
  // "LIGHT DOWN AND RIGHT" names the weight first, "DOWN LIGHT AND RIGHT HEAVY" after the sides.
  const first = words[0] in weight;
  let now = 0, waiting = [];
  for (const w of words.filter((w) => w !== "AND" && w !== "ARC")) {
    if (w in weight) {
      if (first) now = weight[w];
      for (const s of waiting) arm[s] = weight[w];
      waiting = [];
    } else if (first) for (const s of sides[w]) arm[s] = now;
    else waiting.push(...sides[w]);
  }
  assert.equal(waiting.length, 0, name);
  return arm.join("") + (words.includes("ARC") ? "c" : "-");
}

test("each box drawing character has the arms Unicode names", () => {
  assert.equal(NAMES.length, 128);
  assert.equal(parts.BOX.length, 128 * 5);
  NAMES.forEach((name, i) => {
    const cp = (0x2500 + i).toString(16).toUpperCase();
    assert.equal(parts.BOX.slice(5 * i, 5 * i + 5), arms(name), `U+${cp} ${name}`);
  });
});

// Plays a game in a stand-in for the page, which draws nothing and writes down what decides the pixels:
// the canvas's size and every call to its WebGL since the program was last made, with a copy of what the
// call was given. Two games whose pictures are deepEqual gave the browser the same work.
async function playStandIn(font, ratio) {
  const calls = [], heard = [], queries = new Set();
  let from = 0; // where in calls the program of now was made
  const listens = (el) => Object.assign(el, {
    on: {},
    addEventListener: (type, fn) => { (el.on[type] ??= []).push(fn); },
    removeEventListener: (type, fn) => { el.on[type] = el.on[type].filter((f) => f !== fn); },
  });
  // Every name that is not in known is a function that writes its call into log.
  const recorder = (known, log) => new Proxy(known, {
    get: (t, k) => (k in t ? t[k] : /^[A-Z]/.test(k) ? k : (...args) => { log.push([k, ...args.map(copy)]); return {}; }),
  });
  const copy = (a) => (a?.drawn ? [a.width, a.height, ...a.drawn] : ArrayBuffer.isView(a) ? [...a] : a);
  const canvas = () => {
    const el = listens({ style: {}, drawn: [], setAttribute() {}, focus() {}, remove() {} });
    // A clearing of all of it starts a glyph, so drawn is how what it holds was drawn.
    const pen = recorder({
      clearRect: (...args) => {
        if (args[2] === el.width && args[3] === el.height) el.drawn.length = 0;
        else el.drawn.push(["clearRect", ...args]);
      },
      measureText: () => ({ width: parseFloat(pen.font.match(/([\d.]+)px/)[1]) * 0.6 }),
      fillText: (...args) => el.drawn.push([pen.font, pen.textBaseline, ...args]),
      getImageData: () => ({ data: [0, 0, 0, 255] }),
    }, el.drawn);
    const gl = recorder({
      getParameter: () => 4096, getShaderParameter: () => true, getProgramParameter: () => true,
      isContextLost: () => false, getExtension: () => null, createProgram: () => { from = calls.push(["createProgram"]); return {}; },
    }, calls);
    el.getContext = (kind) => (kind === "2d" ? pen : gl);
    el.getBoundingClientRect = () => ({ left: 0, top: 0, width: parseFloat(el.style.width), height: parseFloat(el.style.height) });
    return el;
  };
  let shown;
  const box = listens({ hasAttribute: () => false, contains: () => true, append: (el) => { shown = el; } });
  const page = vm.createContext({
    document: { createElement: canvas }, navigator: { userAgent: "" }, location: { href: "http://page.invalid/" },
    devicePixelRatio: ratio, URL, Response, Go: class { run() {} },
    fetch: async () => new Response(""), WebAssembly: { instantiate: async () => ({}) },
    matchMedia: () => {
      const q = { addEventListener: (_, fn) => { q.fn = fn; queries.add(q); }, removeEventListener: () => queries.delete(q) };
      return q;
    },
  });
  vm.runInContext(source, page);
  const f = fixture("codes");
  const game = await page.glonkPlay(box, { game: "game.wasm", cols: f.cols, rows: f.rows, font });
  page.glonk.pointer = (...args) => heard.push(args);
  page.glonk.frame(bytes(f), bytes(f).length);
  return {
    game, page, queries,
    count: (name) => calls.filter(([called]) => called === name).length,
    picture: () => structuredClone({ width: shown.width, height: shown.height, style: shown.style, calls: calls.slice(from) }),
    zoom: (to) => {
      page.devicePixelRatio = to;
      for (const q of [...queries]) { queries.delete(q); q.fn(); } // each is asked to be told once
    },
    // The cell the game hears of for a pointer in the middle of cell col, row.
    point: (col, row) => {
      const { width, height } = shown.getBoundingClientRect();
      for (const fn of box.on.pointermove) fn({ clientX: (col + 0.5) * width / f.cols, clientY: (row + 0.5) * height / f.rows, buttons: 0 });
      return heard.pop().slice(2);
    },
  };
}

test("a game given another size is drawn as one started at it", async () => {
  for (const ratio of [1, 2]) {
    const p = await playStandIn("16px X", ratio);
    for (const px of [24, 11.5, 0.1, 40, 16]) {
      p.game.size(px);
      const want = (await playStandIn(`${px}px X`, ratio)).picture();
      assert.ok(want.calls.some(([name]) => name === "drawArrays"));
      assert.deepEqual(p.picture(), want, `${px}px at a ratio of ${ratio}`);
      assert.deepEqual(p.point(7, 3), [7, 3]);
    }
  }
});

test("a size that makes the same cells draws nothing, and a zoom after it is of that size", async () => {
  const p = await playStandIn("24px X", 1);
  p.game.size(25); // 12 pixels wide, as 24px is, and at a ratio of 2 they are 25 and 24
  assert.equal(p.count("createProgram"), 1);
  assert.deepEqual(p.picture(), (await playStandIn("25px X", 1)).picture());
  p.zoom(2);
  assert.deepEqual(p.picture(), (await playStandIn("25px X", 2)).picture());
  // A size may come before the browser tells of a new ratio, with cells as wide as they were.
  p.page.devicePixelRatio = 1;
  p.game.size(50);
  assert.deepEqual(p.picture(), (await playStandIn("50px X", 1)).picture());
});

test("a change of size or a zoom deletes what the last one made", async () => {
  const p = await playStandIn("16px X", 1);
  const held = () => ["Program", "Shader", "Texture"].map((kind) => p.count(`create${kind}`) - p.count(`delete${kind}`));
  for (const px of [24, 11.5, 40, 16]) {
    p.game.size(px);
    assert.deepEqual(held(), [1, 0, 4], `${px}px`);
  }
  p.zoom(2);
  assert.deepEqual(held(), [1, 0, 4]);
  assert.equal(p.count("createProgram"), 6);
});

test("a zoom after a change of size keeps the size, and no change of size adds a listener", async () => {
  const p = await playStandIn("16px X", 1);
  for (const px of [20, 30, 24]) p.game.size(px);
  assert.equal(p.queries.size, 1);
  p.zoom(2);
  assert.equal(p.queries.size, 1);
  assert.deepEqual(p.picture(), (await playStandIn("24px X", 2)).picture());
});

test("a size that is no size is refused, and the size it has or a game that ended draws nothing", async () => {
  const p = await playStandIn("16px X", 1);
  p.game.size(24);
  const before = p.picture(), made = p.count("createProgram");
  p.game.size(24);
  for (const px of [0, -16, NaN, Infinity, "32", "32px", undefined, null]) {
    assert.throws(() => p.game.size(px), /^Error: the size must be a positive number of px/, String(px));
  }
  assert.deepEqual(p.picture(), before);
  p.page.glonk.done("quit");
  p.game.size(32);
  p.game.size("32");
  assert.deepEqual(p.picture(), before);
  assert.equal(p.count("createProgram"), made);
  assert.equal(await p.game.done, "quit");
});

test("a picture is drawn under the frame that comes next, and under no other", async () => {
  const p = await playStandIn("16px X", 1), f = fixture("codes"), g = p.page.glonk;
  const wide = 2 * f.cols, tall = 4 * f.rows, rgba = Uint8Array.from({ length: 4 * wide * tall }, (_, i) => i % 251);
  const sent = [...rgba];
  const uploads = () => p.picture().calls.filter(([name]) => name === "texSubImage2D").slice(-3);
  // Each cell's own background has an alpha that says what the shader draws there.
  const alphas = (call) => Array.from({ length: f.cols * f.rows }, (_, i) => call.at(-1)[8 * i + 7]);
  const opaque = Array(f.cols * f.rows).fill(255);
  const under = f.cells.reduce((all, _, i) => {
    if (i % 4 === 0) all.push(f.cells[i + 2] || f.cells[i + 3] & 8 ? 255 : f.cells[i + 3] & 2 ? 128 : 0);
    return all;
  }, []);
  for (const alpha of [0, 128, 255]) assert.ok(under.includes(alpha), `no cell of the frame has an alpha of ${alpha}`);

  assert.deepEqual(alphas(uploads().at(-1)), opaque);
  g.picture(rgba, wide, tall);
  rgba.fill(7); // the game's to use again
  const before = p.count("drawArrays");
  g.frame(bytes(f), bytes(f).length);
  const [, colors, picture] = uploads();
  assert.deepEqual(alphas(colors), under);
  assert.deepEqual(picture.slice(5, 7), [wide, tall]);
  assert.deepEqual(picture.at(-1), sent);
  assert.equal(p.count("drawArrays"), before + 1);

  p.game.size(30); // draws the frame again, with its picture
  assert.deepEqual(uploads().at(-1).at(-1), sent);
  p.page.document.hidden = true; // neither is taken
  g.picture(rgba, wide, tall);
  g.frame(bytes(f), bytes(f).length);
  p.page.document.hidden = false;
  p.game.size(16);
  assert.deepEqual(uploads().at(-1).at(-1), sent);

  g.frame(bytes(f), bytes(f).length);
  assert.deepEqual(alphas(uploads().at(-1)), opaque);
  p.game.size(30);
  assert.equal(uploads().at(-1).at(-1).length, 8 * f.cols * f.rows);
});

test("a picture of another size takes the place of the last one", async () => {
  const p = await playStandIn("16px X", 1), f = fixture("codes");
  for (const n of [2, 4, 3, 2, 2]) {
    p.page.glonk.picture(new Uint8Array(4 * n * f.cols * 2 * n * f.rows).fill(n), n * f.cols, 2 * n * f.rows);
    p.page.glonk.frame(bytes(f), bytes(f).length);
    const { calls } = p.picture();
    assert.deepEqual(calls.filter(([name]) => name === "texStorage2D").at(-1).slice(-2), [n * f.cols, 2 * n * f.rows]);
    assert.deepEqual(calls.filter(([name]) => name === "texSubImage2D").at(-1).at(-1).length, 8 * n * n * f.cols * f.rows);
    assert.equal(p.count("createTexture") - p.count("deleteTexture"), 4);
  }
  assert.equal(p.count("createTexture"), 4 + 4); // and none where the size is the last one's
});

test("glonk.js writes no style text, asks no other site and stays small", () => {
  const refused = [
    "<style", 'createElement("style"', "setAttribute(\"style\"", "cssText", "innerHTML", "insertRule",
    "://", "import(", "eval(", "Function(", "XMLHttpRequest", "sendBeacon", "WebSocket",
  ];
  for (const form of refused) assert.ok(!source.includes(form), `found ${form} in glonk.js`);
  assert.ok(Buffer.byteLength(source) <= 40 * 1024, `glonk.js is ${Buffer.byteLength(source)} bytes, over 40 KB`);
});
