# A game in a web page

The `web` package runs a game in a web page: the same game as in the terminal, so that its own page can have a Play button. The cover of [glonk.dev](https://glonk.dev) plays `examples/cube3d` this way.

## Two entry files

A game has one way in for the terminal and one for the page. Keep the terminal's in a file built for everything but the browser:

```go
//go:build !js

package main

import (
	"context"

	"glonk.dev/engine"
)

// run plays the game in the terminal.
func run(g *cubeGame) error {
	return engine.Run(context.Background(), g, engine.Config{FPS: 30})
}
```

Add one for the page. A file whose name ends in `_js.go` is built for the browser only:

```go
package main

import "glonk.dev/web"

// run plays the game in a web page, as glonk.dev's cover does: see glonk.dev/web. It does not return.
func run(g *cubeGame) error {
	web.Run(g, 30)
	return nil
}
```

- These are `terminal.go` and `page_js.go` of [examples/cube3d](../examples/cube3d).
- `main` calls `run` and does not ask which of the two it got.
- `web.Run(game, fps)` does not return.

## Build it

```sh
GOOS=js GOARCH=wasm go build -trimpath -ldflags=-s -o game.wasm . && gzip -9n game.wasm
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .
cp "$(go list -m -f '{{.Dir}}' glonk.dev)/web/glonk.js" .
```

- **`game.wasm.gz`** is the game.
- **`wasm_exec.js`** starts a Go program in a browser. It must come from the same Go that built the game: one from another version cannot start it.
- **`glonk.js`** is the page's half of glonk. Copy it from the version of glonk the game was built with.

## What draws it

`glonk.js` draws each frame itself, on a canvas of its own, with WebGL2. The page needs no other file to draw the game.

- **A browser without WebGL2 cannot play.** `glonkPlay` then fails and says so, before the game starts.
- **Box drawing and block elements are drawn by rule,** so lines meet across cells and half blocks make square pixels. Every other character is drawn in the page's font, narrowed to its cell where the font draws it wider.
- **It writes no style text into the page,** so it plays under a content security policy of `style-src 'self'`. The game itself needs `'wasm-unsafe-eval'` in `script-src`.
- **It has been measured in Chrome.** Safari and Firefox are not measured yet.

## A picture under the characters

In a page the pixel canvas can be finer than half blocks, as it can in [some terminals](terminals.md#pictures-under-the-characters). `glonk.js` draws the canvas as a picture, and the characters over it:

- **The game asks,** with [`Canvas.SetDetail`](pixels.md#finer-pixels). The page needs nothing but the `glonk.js` of the same version.
- **With an older `glonk.js`** the game gets a detail of 1, the half blocks it had, and plays on. An older game plays with a newer `glonk.js` as it did.
- **Each pixel is a sharp square,** by the nearest one, with no smoothing. At a font size whose cells `n` does not divide, some come out a device pixel wider than others.
- **At 160 by 53 cells and a detail of 2,** `Compose` and handing the frame to the page take under 2 ms together, measured in Chrome.

## The page

The page loads two scripts, in this order, and starts the game when the player asks, here from a button:

```html
<script src="wasm_exec.js"></script>
<script src="glonk.js"></script>
<div id="game"></div>
<button id="play">Play</button>
<script>
  document.getElementById("play").onclick = async () => {
    const game = await glonkPlay(document.getElementById("game"), { game: "game.wasm.gz", cols: 80, rows: 24 });
    console.log("the game ended:", await game.done);
  };
</script>
```

- **`glonkPlay(box, {game, cols, rows, font, colors})`** starts the game in the element `box`, on a canvas of `cols` by `rows` cells.
- **`game`** is the address of the build. A name that ends in `.gz` is unpacked in the page.
- **`font`** is a CSS font with its size in px, `"16px monospace"` unless given. Its size is a cell's height, rounded down to an even number of device pixels, and a cell is half as wide. The canvas is drawn in whole device pixels, and where the page places it off a device pixel, the browser resamples it.
- **`colors`** is `{foreground, background}`, two CSS colors for what the game leaves to the page: `#e5e5e5` on `#000000` unless given. Each is taken as opaque, so `transparent`, or any color with an alpha of 0, is black.
- **It gives back `done`, `stop` and `size`.** `done` is a promise of how the game ended: `"quit"`, or what went wrong. `stop()` ends the game.
- **`size(px)`** changes the font's size while the game runs, a positive number of CSS px, and the canvas with it. The last frame is drawn again at that size, as if the game had started at it. The grid stays `cols` by `rows`, so the game does not know. A page can give a game the whole screen this way, and take it back.
- **One game runs on a page at a time.** A second `glonkPlay` while one runs is an error.

## What the player gets

- **The keyboard is the game's while it has the focus,** except Tab and Command. Tab leaves the game, and Command is the browser's.
- **A press on the game gives it the keyboard,** and a drag across it selects nothing.
- **Keys arrive with their releases,** so several can be held at once.
- **A paste arrives as a paste,** and the pointer by the cell it is over.
- **The wheel and the right button are the game's only while it has the keyboard,** so a visitor can still scroll the page past it.
- **A hidden tab draws nothing.** The browser slows a hidden tab's timers to about once a second, so the game runs on slowly. The first frame after the tab shows again repaints all of it.

## No terminal in a browser

glonk compiles for `GOOS=js GOARCH=wasm`, and CI checks that it still does. A browser has no terminal, so `engine.Run` there needs `Config.Input`, `Output`, `Width` and `Height`. `web.Run` gives it all four: the page's keys go in, and each frame goes out to the page, at the size the page asked for.

The [package's documentation](https://pkg.go.dev/glonk.dev/web?GOOS=js&GOARCH=wasm) says what the page and `Run` call on each other, for a page that does without `glonk.js`.

## Not included

Phones and touch, and a change of `cols` and `rows` while the game runs. Sound is a module of its own: see [Sound](sound.md).
