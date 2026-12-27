package engine

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"
)

// Terminal is what Probe found out about the terminal a program runs in.
type Terminal struct {
	// IsTerminal says the input and the output are both a terminal. Where they are not, the
	// other fields are zero: there is nothing to ask.
	IsTerminal bool

	// Width and Height are its size in cells.
	Width, Height int

	// KeyReleases says it speaks the kitty keyboard protocol, so that it reports a key let
	// go: Input.Exact will be true, and several keys can be held at once. Without it, a held
	// key is a timing guess and only one stays held (see the guide docs/input.md).
	KeyReleases bool

	// TrueColor says the environment says it shows 24-bit colors, or that it is a Windows console,
	// so that ColorsAuto sends RGB colors exactly; otherwise they are sent as the nearest of the
	// 256-color palette.
	TrueColor bool
}

// Probe asks the terminal Run would take over what it can do, without starting a game: whether
// it reports key releases, whether it shows 24-bit colors, and its size, for a launcher or a
// game's first screen to tell the player before the game begins. It reads Config.Input and
// Config.Output, nil meaning stdin and stdout, and no other field of cfg.
//
// Where the input or the output is not a terminal, Probe says so and asks nothing. Otherwise it
// puts the terminal in raw mode for as long as the question takes, at most a quarter second and
// much less where the terminal answers, writes the question and nothing else, and puts it back as
// it found it. A key pressed meanwhile, Ctrl-C included, is read along with the answer and
// dropped: a terminal cannot be given input back. Call it before Run, not while Run has the
// terminal.
//
// The error says the terminal could not be put in raw mode, written to or put back, or that it is a
// Windows console that does not take escape sequences.
func Probe(cfg Config) (_ Terminal, err error) {
	var in io.Reader = os.Stdin
	if cfg.Input != nil {
		in = cfg.Input
	}
	var out io.Writer = os.Stdout
	if cfg.Output != nil {
		out = cfg.Output
	}
	inFile, inOK := in.(*os.File)
	outFile, outOK := out.(*os.File)
	if !inOK || !outOK || !term.IsTerminal(int(inFile.Fd())) || !term.IsTerminal(int(outFile.Fd())) {
		return Terminal{}, nil
	}

	w, h, err := newTerminal(inFile, out).Size()
	if err != nil {
		return Terminal{}, err
	}
	restore, err := rawMode(int(inFile.Fd()), int(outFile.Fd()))
	if err != nil {
		return Terminal{}, err
	}
	defer func() { err = errors.Join(err, restore()) }()
	chunks, stop := readInput(inFile)
	defer stop() // before the restore: nothing may read the terminal once Probe is over

	answers, _, err := probe(chunks, out, probeTimeout, true, false, noPictures)
	if err != nil {
		return Terminal{}, err
	}
	return Terminal{
		IsTerminal:  true,
		Width:       w,
		Height:      h,
		KeyReleases: answers.kitty,
		TrueColor:   detectTrueColor(runtime.GOOS, os.Getenv),
	}, nil
}

// probeAnswers is what a terminal said to the probe.
type probeAnswers struct {
	kitty        bool // it speaks the kitty keyboard protocol
	pixels       bool // it has pointer reports in pixels, mode 1016
	pictures     bool // it shows pictures, with the kitty graphics protocol
	sixel        bool // its device attributes are Windows Terminal's, and Sixel is among them
	cellW, cellH int  // the size of a cell in pixels, or 0 where it did not say
	all          bool // its device attributes came, which it sends last, so no other answer is on its way
}

// showsSixels reports whether sixels has the terminal it is made for: one that takes a cell to be another size
// would show the picture beside its place.
func (a probeAnswers) showsSixels() bool {
	return a.sixel && a.cellW == sixelCellW && a.cellH == sixelCellH
}

// pictureKind is a way to show a picture in a terminal.
type pictureKind uint8

const (
	noPictures    pictureKind = iota
	kittyPictures             // the kitty graphics protocol, see tiles
	sixelPictures             // Sixel, see sixels
)

// queryPicturesSeq asks whether the terminal shows pictures: it offers one of a single pixel, which the
// terminal checks and does not keep, and answers ESC _ G i=number;OK ESC \.
const (
	queryPicturesSeq = graphicsSeq + "a=q,t=d,f=24,s=1,v=1,i=" + queryImage + ";AAAA" + endStringSeq
	queryImage       = "1735158529" // firstImage
)

// mayShowPictures returns the kind of picture that Run asks a terminal for, by the system and the environment.
// The others are not asked, and get the bytes they always got. It is none over SSH and in a multiplexer, whatever
// terminal is outside: a picture is much to send, and what is between may drop it or leave it behind.
func mayShowPictures(goos string, getenv func(string) string) pictureKind {
	for _, name := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "TMUX", "STY"} {
		if getenv(name) != "" {
			return noPictures
		}
	}
	term, program := strings.ToLower(getenv("TERM")), strings.ToLower(getenv("TERM_PROGRAM"))
	for _, name := range []string{term, program} {
		if strings.HasPrefix(name, "tmux") || strings.HasPrefix(name, "screen") {
			return noPictures
		}
	}
	switch {
	case goos == "windows":
		return sixelPictures
	case program == "ghostty" || term == "xterm-ghostty":
		return kittyPictures
	}
	return noPictures
}

// answerLen returns how many bytes of b are an answer about a picture, ESC _ G and text up to ESC \, which b
// starts with: 0 if it does not, and -1 if the rest of one may still come. One that breaks off ends there.
func answerLen(b []byte) int {
	if len(b) < len(graphicsSeq) {
		if strings.HasPrefix(graphicsSeq, string(b)) {
			return -1
		}
		return 0
	}
	if string(b[:len(graphicsSeq)]) != graphicsSeq {
		return 0
	}
	i := len(graphicsSeq)
	for i < len(b) && b[i] >= 0x20 && b[i] < 0x7f {
		i++
	}
	switch {
	case i == len(b) || b[i] == 0x1b && i+1 == len(b):
		return -1
	case b[i] == 0x1b && b[i+1] == '\\':
		return i + len(endStringSeq)
	}
	return i
}

// saysPictures reports whether answer, as answerLen measured it, came whole and says yes to queryPicturesSeq.
func saysPictures(answer []byte) bool {
	body, whole := bytes.CutSuffix(answer[len(graphicsSeq):], []byte(endStringSeq))
	control, message, _ := bytes.Cut(body, []byte(";"))
	return whole && string(message) == "OK" && strings.Contains(","+string(control)+",", ",i="+queryImage+",")
}

// isProbeReply reports whether a CSI sequence is an answer to one of the probe's questions: the kitty protocol's
// flags (ESC [ ? flags u), DECRPM (ESC [ ? mode ; Ps $ y), the size of a cell (ESC [ 6 ; h ; w t), or device
// attributes (ESC [ ... c). No key is any of them.
func isProbeReply(params []byte, final byte) bool {
	private := len(params) > 0 && params[0] == '?'
	return (private && (final == 'u' || final == 'y')) || final == 'c' || final == 't'
}

// readProbeAnswers scans b for the answers to the probe's questions. all is true if it holds the
// device-attributes reply (a CSI sequence ending in c), which every terminal sends after the others, if any,
// and so marks the end of the wait.
func readProbeAnswers(b []byte) (a probeAnswers) {
	for i := 0; i+1 < len(b); i++ {
		if n := answerLen(b[i:]); n > 0 {
			a.pictures = a.pictures || saysPictures(b[i:i+n])
			continue
		}
		if b[i] != 0x1b || b[i+1] != '[' {
			continue
		}
		j := i + 2
		for j < len(b) && b[j] >= 0x20 && b[j] <= 0x3f {
			j++
		}
		if j >= len(b) {
			break // cut off; the rest may arrive in the next read
		}
		params, final := b[i+2:j], b[j]
		private := len(params) > 0 && params[0] == '?'
		switch {
		case private && final == 'u':
			a.kitty = true
		case private && final == 'y':
			// DECRPM for 1016: 1 set and 2 reset both mean the terminal has the mode, and 3 that it is set for
			// good; 0 is a mode it does not know, and 4 one it cannot set.
			fields := csiParams(bytes.TrimSuffix(params[1:], []byte("$"))) // the $ is the reply's, not the number's
			if param(fields, 0, 0) == 1016 {
				if ps := param(fields, 1, 0); ps >= 1 && ps <= 3 {
					a.pixels = true
				}
			}
		case final == 't':
			fields := csiParams(params)
			if h, w := param(fields, 1, 0), param(fields, 2, 0); param(fields, 0, 0) == 6 && h > 0 && w > 0 {
				a.cellW, a.cellH = w, h
			}
		case final == 'c':
			a.all = true
			if private {
				fields := csiParams(params[1:]) // the terminal's level, then a number for each thing it has
				a.sixel = fields[0][0] == 61 && slices.ContainsFunc(fields, func(f []int) bool { return f[0] == 4 })
			}
		}
		i = j
	}
	return a
}

// stripProbeReplies returns b without the probe's replies, so what is left is what
// was typed. It follows the same rules as readProbeAnswers, and a reply cut off at
// the end of b is kept, since it cannot be told apart from the start of a key. An answer about a picture is one
// only where that was asked, with ask.
func stripProbeReplies(b []byte, ask pictureKind) []byte {
	var typed []byte
	for i := 0; i < len(b); {
		if n := answerLen(b[i:]); ask == kittyPictures && n > 0 && bytes.HasSuffix(b[i:i+n], []byte(endStringSeq)) {
			i += n
			continue
		}
		if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '[' {
			j := i + 2
			for j < len(b) && b[j] >= 0x20 && b[j] <= 0x3f {
				j++
			}
			if j < len(b) && isProbeReply(b[i+2:j], b[j]) {
				i = j + 1
				continue
			}
		}
		typed = append(typed, b[i])
		i++
	}
	return typed
}

// probe asks the terminal what it has: with askKitty whether it speaks the kitty keyboard protocol, with askMouse
// whether it has pointer reports in pixels, with ask whether it shows that kind of picture, and with either of the
// last two how large a cell is in pixels. It writes those questions and then a device-attributes query, which says
// whether it has Sixel, to w, and reads the answers from in. The wait ends when the attributes reply arrives, so a
// terminal that has none of it answers almost at once; one that answers nothing costs the full timeout.
//
// Keys typed during the wait are read along with the replies. They are returned in
// typed, so that they are not lost.
func probe(in <-chan []byte, w io.Writer, timeout time.Duration, askKitty, askMouse bool, ask pictureKind) (a probeAnswers, typed []byte, err error) {
	sb := newSequenceBuilder()
	if askKitty {
		sb.QueryKeyboardProtocol()
	}
	if askMouse {
		sb.Print(queryMousePixelsSeq)
	}
	if askMouse || ask != noPictures {
		sb.Print(queryCellSizeSeq)
	}
	if ask == kittyPictures {
		sb.Print(queryPicturesSeq)
	}
	sb.QueryDeviceAttributes()
	if err := sb.Flush(w); err != nil {
		return probeAnswers{}, nil, err
	}

	// Replies can be split across reads, so keep everything and rescan it.
	var got []byte
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		select {
		case b, ok := <-in:
			if !ok {
				return readProbeAnswers(got), stripProbeReplies(got, ask), nil
			}
			got = append(got, b...)
			if a := readProbeAnswers(got); a.all {
				return a, stripProbeReplies(got, ask), nil
			}
		case <-timer.C:
			return readProbeAnswers(got), stripProbeReplies(got, ask), nil
		}
	}
}
