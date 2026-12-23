// Package engine runs a terminal render loop: a Game drawn into a FrameBuffer of
// cells, with keyboard Input.
//
// A program implements [Game] and gives it to [Run]. Run owns the terminal: it
// switches to the alternate screen, reads the keyboard into an [Input], calls Update
// and then Draw at a fixed frame rate, and puts the terminal back when it returns.
// A game with a Resize method is told the size of its frame, and one with a Stats method is
// told after every frame how it went: its rate, the time of Update, Draw and the write, and the
// bytes sent; see [Resizer] and [StatsReceiver].
// To test a game, call Update with the Input of a [Keyboard] and read the frame as
// text with [FrameBuffer.String], or as a picture with [FrameBuffer.Image]; given an input and output that are not terminals,
// Run runs headless, which tests a whole run.
//
// Draw writes [Cell] values into a [FrameBuffer], a grid with its origin at the top left,
// x growing to the right and y growing down. Each cell is one character with a
// foreground and a background [Color] (the terminal's default, one of the 256
// palette colors, or RGB) and text attributes such as [Bold]. RGB is shown exactly on
// terminals with true color and as the nearest palette color on the rest, so output
// works in nearly any terminal. A [Canvas] gives the same frame a second
// layer of pixels, two to a cell, drawn with half-block characters; triangles, lines,
// rectangles and circles can be drawn into it, and the bitmap package draws pictures.
// [Canvas.DrawText] draws text into it in a small pixel font, at any whole multiple of its size, and
// [PixelTextWidth] says how wide that is; [FrameBuffer.DrawText] draws text into cells.
// [Canvas.ComposeRect] puts a part of the canvas down over cells that are already in the frame,
// for a picture inside a filled panel. [Canvas.SetDetail] cuts a cell into more pixels than two, for
// a web page and other outputs that can show a picture under the characters.
package engine
