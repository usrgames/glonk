package engine

import (
	"errors"
	"io"
	"os"

	"golang.org/x/term"
)

// keyboardFlags is what we ask of the kitty keyboard protocol: 1 disambiguate
// escape codes, 2 report press/repeat/release, 8 report all keys as escape codes
// (without it letters send no release events), 16 report the text each key types,
// which Input.Text reads, so that Shift and the layout are right. A terminal that
// does not know a flag ignores it, and Input then works the text out from the key.
const keyboardFlags = 1 | 2 | 8 | 16

type terminal struct {
	fd       int
	outFd    int          // the output's, or the input's where the output is no file; Size asks it
	restore  func() error // puts back what Setup changed; nil when it is not set up
	out      io.Writer
	keyboard bool    // whether we pushed protocol flags that Teardown must pop
	mouse    bool    // whether Config.Mouse asked for the pointer, which Setup turns on and Teardown off
	pixels   bool    // whether pointer reports in pixels are on, which Teardown turns off
	tiles    *tiles  // the picture of a terminal that shows pictures, which Teardown takes away; nil elsewhere
	sixels   *sixels // the same for Sixel, whose images go with the alternate screen

	// A headless terminal is no terminal at all: a fixed size, and nothing written
	// to out but the frames.
	headless bool
	w, h     int
}

func newTerminal(in *os.File, out io.Writer) *terminal {
	t := &terminal{
		fd:  int(in.Fd()),
		out: out,
	}
	t.outFd = t.fd
	if f, ok := out.(*os.File); ok {
		t.outFd = int(f.Fd())
	}
	return t
}

// newHeadless returns a terminal that is a w x h window onto out, with no raw mode,
// no mode sequences and nothing to restore.
func newHeadless(out io.Writer, w, h int) *terminal {
	return &terminal{out: out, headless: true, w: w, h: h}
}

// canSuspend says whether Ctrl-Z may stop the process: only where the system has
// job control and the program owns a terminal that could be handed back.
func (t *terminal) canSuspend() bool {
	return suspendSupported && !t.headless
}

// enterSequence is what Setup writes: the alternate screen first, then what is set
// on it. Autowrap is off so that a row too long for the window, or a character
// wider than expected in the last column, is cut off rather than wrapped onto the
// next line, which would scroll the whole screen.
func (t *terminal) enterSequence() *sequenceBuilder {
	sb := newSequenceBuilder()
	sb.SwitchToAlternateScreen()
	sb.DisableAutowrap()
	sb.EraseInDisplay(2)
	sb.HideCursor()
	sb.EnableBracketedPaste()
	if t.mouse {
		// Focus too, so that a button held when the window loses focus is let go: no release comes.
		sb.EnableMouse()
		sb.EnableFocusReporting()
	}
	return sb
}

func (t *terminal) Setup() error {
	if t.headless {
		return nil
	}
	restore, err := rawMode(t.fd, t.outFd)
	if err != nil {
		return err
	}
	if err := t.enterSequence().Flush(t.out); err != nil {
		restore() // ignoring its error because we care about the flush error more
		return err
	}
	t.restore = restore
	return nil
}

// rawMode puts the terminal in raw mode, with its output reading escape sequences where a
// system has to be asked for that. in and out are the descriptors of its two ends, and
// restore puts both back as they were. An error leaves them so.
func rawMode(in, out int) (restore func() error, err error) {
	restoreOut, err := enableEscapes(out)
	if err != nil {
		return nil, err
	}
	state, err := term.MakeRaw(in)
	if err != nil {
		restoreOut() // ignoring its error because we care about the first more
		return nil, err
	}
	return func() error { return errors.Join(term.Restore(in, state), restoreOut()) }, nil
}

// EnableKeyboardProtocol turns on press/repeat/release reporting, plus focus
// reporting: a release that happens while the window is unfocused never arrives,
// so Input needs to know when to forget every held key. Call it only after a
// probe says the terminal supports the protocol.
func (t *terminal) EnableKeyboardProtocol() error {
	if t.headless {
		return nil
	}
	// Set first: if the write fails halfway, popping an unpushed flag is harmless
	// (the protocol treats it as a reset) but leaving one pushed would not be.
	t.keyboard = true
	sb := newSequenceBuilder()
	sb.PushKeyboardFlags(keyboardFlags)
	sb.EnableFocusReporting()
	return sb.Flush(t.out)
}

// EnableMousePixels turns on pointer reports in pixels (mode 1016) and asks the size of a cell in pixels,
// which the answer, read as input, gives Input. Call it only after a probe says the terminal has the mode,
// and with the mouse on.
func (t *terminal) EnableMousePixels() error {
	if t.headless {
		return nil
	}
	t.pixels = true // set first, so that a write that fails halfway is still undone
	sb := newSequenceBuilder()
	sb.Print(enableMousePixelsSeq)
	sb.Print(queryCellSizeSeq)
	return sb.Flush(t.out)
}

// AskCellSize asks the size of a cell in pixels again, for a window whose font or screen may have changed.
func (t *terminal) AskCellSize() error {
	if t.headless {
		return nil
	}
	sb := newSequenceBuilder()
	sb.Print(queryCellSizeSeq)
	return sb.Flush(t.out)
}

// exitSequence is what Teardown writes: flags are popped first because they were
// pushed on the alternate screen, which has its own stack, as it has its own images.
// Autowrap goes back on before the screen is left, where it was turned off.
func (t *terminal) exitSequence() *sequenceBuilder {
	sb := newSequenceBuilder()
	if t.tiles.any() || t.sixels != nil {
		sb.Print(endStringSeq) // a write that failed may have cut an image off
	}
	if t.tiles.any() {
		t.tiles.appendDelete(sb)
	}
	if t.keyboard {
		sb.PopKeyboardFlags()
	}
	if t.keyboard || t.mouse {
		sb.DisableFocusReporting()
	}
	if t.pixels {
		sb.Print(disableMousePixelsSeq) // a report form, as 1006 is, so it goes before it
	}
	if t.mouse {
		sb.DisableMouse()
	}
	sb.DisableBracketedPaste()
	sb.ShowCursor()
	sb.EnableAutowrap()
	sb.SwitchToMainScreen()
	return sb
}

// Teardown undoes Setup and anything enabled after it. It does nothing if the
// terminal is not set up, so it is safe to call twice or after a Setup that failed.
func (t *terminal) Teardown() error {
	if t.restore == nil {
		return nil
	}
	flushErr := t.exitSequence().Flush(t.out)
	restoreErr := t.restore()
	t.restore, t.keyboard, t.pixels = nil, false, false
	return errors.Join(flushErr, restoreErr)
}

// Size returns the terminal's width and height in cells.
func (t *terminal) Size() (int, int, error) {
	if t.headless {
		return t.w, t.h, nil
	}
	return term.GetSize(t.outFd)
}

// windowSize is everything the terminal says of the size of its window: columns, rows and pixels.
func (t *terminal) windowSize() (size [4]int) {
	if t.headless {
		return size
	}
	size[0], size[1], _ = t.Size()
	size[2], size[3] = windowPixels(t.outFd)
	return size
}
