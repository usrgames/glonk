// glonk.dev's one script. It lets a visitor play cube3d where its recording is on the cover: the
// real engine, built for the browser by `make play` and run by the glonk.dev/web package. This file
// is the cover's part: the offer, the button and the keys. Starting the game, drawing it and wiring
// the keys, a paste and the pointer to it is glonk.js, from the web package, which any site can
// copy. Nothing beyond this file loads until the visitor asks for it, and without scripts the page
// is the same less the button.
"use strict";

(() => {
  const figure = document.querySelector(".lead");
  if (!figure) return;

  // The game is 120 by 40 cells. glonk.js makes a cell as tall as the font's size and half as wide,
  // in whole device pixels: 7 by 14 at a whole-number ratio, so 840 by 560, the size of the
  // recording it stands in for, and a little smaller at another, centered in that box.
  const cols = 120, rows = 40, font = '14px "Departure Mono", monospace';
  const files = {
    scripts: ["/media/play/wasm_exec.js", "/media/play/glonk.js"],
    game: "/media/play/cube3d.wasm.gz",
  };
  const keysText = "W and S walk, A and D step aside, Q and E or the left and right arrows turn, the up and down arrows look. M switches between characters and half blocks, B the edges. Esc stops.";

  const el = (tag, props) => Object.assign(document.createElement(tag), props);
  const side = el("div", { className: "play" });
  figure.prepend(side);

  // A keyboard and room for 840 pixels: a fine pointer is the best a page can tell of the first.
  const canPlay = () =>
    typeof WebAssembly === "object" && "DecompressionStream" in window &&
    matchMedia("(any-pointer: fine) and (min-width: 868px)").matches;
  const button = el("button", { type: "button", className: "start", textContent: "Play it here" });
  const note = el("p", { className: "note", textContent: "With a keyboard and a wider screen, the game can be played here." });
  const offer = () => {
    if (figure.classList.contains("playing")) return;
    side.replaceChildren(canPlay() ? button : note);
  };
  offer();
  matchMedia("(min-width: 868px)").addEventListener("change", offer);

  const loaded = {};
  const load = (src) => (loaded[src] ??= new Promise((ok, fail) => {
    document.head.append(el("script", { src, onload: ok, onerror: () => fail(new Error("could not load " + src)) }));
  }));

  async function play() {
    button.disabled = true;
    button.textContent = "Loading";
    const box = el("div", { className: "game" });
    const stop = el("button", { type: "button", className: "start", textContent: "Stop" });
    const keys = el("p", { className: "keys", textContent: keysText });

    const end = (msg) => {
      box.remove(); keys.remove();
      figure.classList.remove("playing");
      button.disabled = false;
      button.textContent = "Play it here";
      side.replaceChildren(button);
      if (msg !== "quit") side.append(el("p", { className: "note", textContent: "The game stopped: " + msg }));
      button.focus();
    };

    try {
      for (const src of files.scripts) await load(src);
      figure.classList.add("playing");
      figure.append(box, keys);
      const game = await glonkPlay(box, {
        game: files.game, cols, rows, font,
        colors: { foreground: "#c0c0c0", background: "#000000" },
      });
      side.replaceChildren(stop);
      stop.addEventListener("click", game.stop);
      end(await game.done);
    } catch (err) {
      end(err.message);
    }
  }
  button.addEventListener("click", play);
})();
