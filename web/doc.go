// Package web runs a glonk game in a web page: the engine without a terminal, the page's keys, pastes
// and pointer in, and its frames out, drawn by glonk.js on a canvas. It is built for the browser
// only, with GOOS=js GOARCH=wasm; elsewhere it is empty. On pkg.go.dev, Run shows in
// [its documentation for the browser].
//
// A game keeps its terminal entry in a file built for everything but the browser, and adds one for
// the page:
//
//	// terminal.go
//	//go:build !js
//
//	func run(g *game) error {
//		return engine.Run(context.Background(), g, engine.Config{FPS: 30})
//	}
//
//	// page_js.go
//	func run(g *game) error {
//		web.Run(g, 30)
//		return nil
//	}
//
// Build it with GOOS=js GOARCH=wasm go build, and put beside it, on the page, wasm_exec.js from the
// same Go ($(go env GOROOT)/lib/wasm) and glonk.js from this package's folder, which starts the game
// in an element, draws each frame on a WebGL2 canvas of its own, and wires the keys, a paste, the
// pointer and the wheel to it. The guide at glonk.dev/manual/web/ shows a whole page.
//
// The page and Run meet in one object in the global scope, glonk, which glonk.js sets up: the page
// gives it cols and rows, the size of the frame in cells, frame(bytes, n), called with each write of a
// frame, of which the first n bytes are new, and done(message), called once when the game ends with
// "quit" or what went wrong. Run adds key, paste, pointer, focus and stop for the page to call.
//
// A page that can show a picture under the characters also gives picture(rgba, width, height), and then
// a game can have finer pixels: see [engine.Canvas.SetDetail]. It is called just before frame, only for a
// frame that has a picture. The first 4*width*height bytes of rgba are the picture's, red, green, blue and
// alpha for each pixel, row by row, good until picture returns. It covers the whole grid, and shows where a
// cell of that frame has the default background and no reverse, behind the cell's character: each pixel,
// with its alpha of 255 or 0, over the page's own background. A frame with no such call before it has no
// picture. In a page without it a canvas has two pixels to a cell, drawn with half blocks. glonk.js has it.
//
// [its documentation for the browser]: https://pkg.go.dev/glonk.dev/web?GOOS=js&GOARCH=wasm
package web
