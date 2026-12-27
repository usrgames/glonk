# Terminals, colors and limits

glonk is built to work in most terminals. This guide says what it needs from one, what it uses where a terminal has more, and what it does not do.

## What a terminal needs

- **The basics need only three things:** the alternate screen, cursor movement, and the 256-color palette.
- **Box lines and the pixel canvas need a Unicode font,** for `┌─┐│└┘` and `▀▄`. Nearly every monospace font has them. Character shading needs only ASCII.
- **Cells are taken as twice as tall as they are wide.** That is what makes a cube look like a cube. Set `Camera.CellAspect` for a font that is not.
- **Line wrapping is turned off while a game runs,** and all of it is undone when `Run` returns.
- **glonk is developed on macOS,** and tested mainly in Ghostty.
- **Windows:** tried in Windows Terminal 1.25 on Windows 11. Keys can be held there. There is no suspend.

## What it uses where a terminal has it

- **True color:** exact RGB colors, in place of the nearest of the palette.
- **The kitty keyboard protocol:** key releases, so several keys can be held. See [Keys, text and the mouse](input.md#terminals-without-key-releases).
- **Bracketed paste:** a paste as one string, not as key presses.
- **Focus reporting:** everything drawn again when the window comes back to the front.
- **The decimal mouse mode, 1006:** the mouse, when `Config.Mouse` asks for it.
- **The pointer in pixels, mode 1016:** the pointer finer than a cell.
- **Pictures, by the kitty graphics protocol or as Sixel:** a pixel canvas finer than half blocks. See [below](#pictures-under-the-characters).
- **Synchronized updates:** each frame shown all at once. A terminal without them ignores the request.

Which terminals were tried:

- **Ghostty and Apple's Terminal** both send the decimal mouse mode.
- **Ghostty** reports the pointer in pixels. Apple's Terminal does not, and the pointer moves a cell at a time there.
- `go run glonk.dev/examples/input@latest` shows what your terminal sends.

## Colors

- **An RGB color is sent exactly** when `COLORTERM` says the terminal has true color: `truecolor` or `24bit`. Terminals that have it set that themselves.
- **On Windows it is always sent exactly.** Windows Terminal has true color and does not set `COLORTERM`.
- **Otherwise it is sent as the nearest of the palette colors 16 to 255.**
- **Inside tmux or over ssh, `COLORTERM` often does not arrive.** Export `COLORTERM=truecolor`, or set `Config.Colors` to `engine.ColorsTrue`.
- **Forcing true color on a terminal that cannot show it** gives wrong colors. `engine.Colors256` turns it off.
- **A palette color is sent as the palette color,** so colors 0 to 15 follow the player's theme. In a picture it is not: see below.
- **Apple's Terminal does not set `COLORTERM`,** and keeps the 256-color look.
- **`engine.Probe`** says before a game starts whether there is a terminal at all, whether it has true color and reports key releases, and its size.

## Pictures under the characters

A game that asks for [finer pixels](pixels.md#finer-pixels) gets them in a terminal that can lay a picture under the characters. The characters stay letters.

- **It is on in Ghostty, and on Windows in Windows Terminal,** tried in 1.25. `Run` asks the terminal at the start whether it shows pictures, and a yes turns it on.
- **In Windows Terminal it is Sixel,** with at most 2 pixels across a cell and 255 colors in each 16 by 3 cells. A letter over the picture stands on one flat color, and edges are a little soft where the terminal stretches the picture.
- **It is off over SSH, in tmux or screen, and with 256 colors.** There, and in every other terminal, `SetDetail` gives 1 and the canvas is half blocks.
- **In Ghostty every pixel has a sharp edge.** The picture is drawn at the size of the terminal's own cells. Where a cell does not divide evenly, some pixels are one screen pixel larger than others.
- **Two cases are a little soft there,** because the terminal has to stretch the picture: a window of more than 8 million screen pixels, and a terminal that does not say how large its cells are.
- **A palette color in a picture is glonk's own RGB for it,** not the one of the player's theme.
- **Nothing is left behind.** The picture goes when the run ends, with Ctrl+Z, and when a frame has none. Other programs' pictures in the window stay.

## Apple's Terminal and half blocks

Apple's Terminal draws a faint line along the edges of half blocks, since its block characters fall a little short of the cell. glonk detects it, and `Compose` draws solid cells there instead: no line, and a picture a pixel blockier. `Canvas.Seamless` overrides the choice, for one inside tmux, which hides the variable glonk reads.

## The size of the window

- **A terminal that reports no size is taken as 80 by 24.** That is a pseudo-terminal nobody gave a size, as under `script` in a CI step, or in some container consoles.
- **`Run` uses 80 columns or 24 rows for each axis left at 0,** until the terminal reports a size, and follows it from then on.
- **Resizing can flicker for one frame.**

## What glonk sends

Each frame sends only the cells that changed since the frame before, as one update. A picture goes in tiles of 16 by 8 cells, or 16 by 3 as Sixel, and only those that changed. A screen that does not change sends nothing. Over ssh, the bytes a frame takes decide whether a game is playable: [Frame numbers](first-game.md#frame-numbers) says how to see them.

## Something wrong

- **A bug in how glonk leaves the terminal** after a crash, a signal or a panic it says it handles is a security problem: see [SECURITY.md](../SECURITY.md).
- **The endings it cannot clean up after** are in [How a run ends](first-game.md#how-a-run-ends).
- **Anything else** is an [issue](https://github.com/usrgames/glonk/issues).
