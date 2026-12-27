package engine

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"strconv"
	"testing"
	"time"
)

func TestParseProbeReply(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantKitty bool
		wantDone  bool
	}{
		{"empty", "", false, false},
		{"protocol reply only", "\x1b[?0u", true, false},
		{"protocol reply with flags", "\x1b[?11u", true, false},
		{"both replies", "\x1b[?0u\x1b[?62;4c", true, true},
		{"attributes only", "\x1b[?62;4c", false, true},
		{"attributes without question mark", "\x1b[62;4c", false, true},
		{"junk before the replies", "ab\x1b[?0u\x1b[?6c", true, true},
		{"keystroke before the reply", "w\x1b[?6c", false, true},
		{"key event is not a protocol reply", "\x1b[119u\x1b[?6c", false, true},
		{"other private mode reply", "\x1b[?25h", false, false},
		{"truncated protocol reply", "\x1b[?0", false, false},
		{"truncated attributes reply", "\x1b[?62;4", false, false},
		{"bare escape", "\x1b", false, false},
		{"escape then bracket", "\x1b[", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kitty, done := parseProbeReply([]byte(tt.in))

			if kitty != tt.wantKitty || done != tt.wantDone {
				t.Errorf("wanted kitty=%v done=%v, got kitty=%v done=%v", tt.wantKitty, tt.wantDone, kitty, done)
			}
		})
	}
}

// parseProbeReply is readProbeAnswers as the kitty tests read it: whether the protocol was answered, and the wait is over.
func parseProbeReply(b []byte) (kitty, done bool) {
	a := readProbeAnswers(b)
	return a.kitty, a.all
}

// probeKitty is probe asking the kitty question alone.
func probeKitty(in <-chan []byte, w io.Writer, timeout time.Duration) (bool, []byte, error) {
	a, typed, err := probe(in, w, timeout, true, false, noPictures)
	return a.kitty, typed, err
}

func feed(chunks ...string) <-chan []byte {
	ch := make(chan []byte, len(chunks))
	for _, c := range chunks {
		ch <- []byte(c)
	}
	return ch
}

func TestProbeKitty(t *testing.T) {
	const wantQueries = "\x1b[?u\x1b[c"

	tests := []struct {
		name   string
		chunks []string
		want   bool
	}{
		{"supported", []string{"\x1b[?0u", "\x1b[?6c"}, true},
		{"supported in one read", []string{"\x1b[?0u\x1b[?6c"}, true},
		{"unsupported", []string{"\x1b[?6c"}, false},
		{"reply split across reads", []string{"\x1b[?", "0u\x1b[?6", "c"}, true},
		{"junk first", []string{"w", "\x1b[?0u\x1b[?6c"}, true},
		{"keystroke between replies", []string{"\x1b[?0u", "w", "\x1b[?6c"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer

			got, _, err := probeKitty(feed(tt.chunks...), &out, time.Second)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("wanted %v, got %v", tt.want, got)
			}
			if out.String() != wantQueries {
				t.Errorf("wanted queries %q, got %q", wantQueries, out.String())
			}
		})
	}
}

func TestProbeKittyTimesOut(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		want   bool
	}{
		{"never answers", nil, false},
		{"protocol reply but no attributes reply", []string{"\x1b[?0u"}, true},
		{"only a truncated reply", []string{"\x1b[?0"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()

			got, _, err := probeKitty(feed(tt.chunks...), &bytes.Buffer{}, 30*time.Millisecond)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("wanted %v, got %v", tt.want, got)
			}
			if time.Since(start) < 25*time.Millisecond {
				t.Errorf("wanted the probe to wait out its timeout, returned after %v", time.Since(start))
			}
		})
	}
}

// A normal terminal answers in milliseconds; the probe must not sit out the timeout.
func TestProbeKittyReturnsOnAttributesReply(t *testing.T) {
	ch := make(chan []byte)
	go func() {
		time.Sleep(20 * time.Millisecond)
		ch <- []byte("\x1b[?0u")
		ch <- []byte("\x1b[?6c")
	}()

	start := time.Now()
	got, _, err := probeKitty(ch, &bytes.Buffer{}, 5*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Errorf("wanted supported, got unsupported")
	}
	if time.Since(start) > time.Second {
		t.Errorf("wanted the probe to return when the reply arrived, took %v", time.Since(start))
	}
}

func TestProbeKittyClosedInput(t *testing.T) {
	ch := make(chan []byte)
	close(ch)

	start := time.Now()
	got, _, err := probeKitty(ch, &bytes.Buffer{}, 5*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Errorf("wanted unsupported on closed input, got supported")
	}
	// A closed channel is always ready; looping on it would burn CPU until the timeout.
	if time.Since(start) > time.Second {
		t.Errorf("wanted an immediate return on closed input, took %v", time.Since(start))
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestProbeKittyWriteError(t *testing.T) {
	got, typed, err := probeKitty(feed(), failingWriter{}, time.Second)

	if err == nil {
		t.Errorf("wanted the write error, got nil")
	}
	if got {
		t.Errorf("wanted unsupported on error, got supported")
	}
	if typed != nil {
		t.Errorf("wanted nothing typed on error, got %q", typed)
	}
}

func TestStripProbeReplies(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"protocol reply", "\x1b[?0u", ""},
		{"protocol reply with flags", "\x1b[?11u", ""},
		{"attributes reply", "\x1b[?62;4c", ""},
		{"attributes reply without question mark", "\x1b[62;4c", ""},
		{"both replies", "\x1b[?0u\x1b[?62;4c", ""},
		{"keys before, between and after", "w\x1b[?0u\x1b[?62;4ce", "we"},
		{"key before the replies", "q\x1b[?6c", "q"},
		{"key after the replies", "\x1b[?0u\x1b[?6cx", "x"},
		{"several keys", "ab\x1b[?0ucd\x1b[?6cef", "abcdef"},
		{"escape key after a reply", "\x1b[?0u\x1b", "\x1b"},
		{"alt chord", "\x1bx", "\x1bx"},
		{"control character", "\x03", "\x03"},
		{"multi-byte rune", "é\x1b[?6c→", "é→"},
		{"kitty key event is not a reply", "\x1b[119u", "\x1b[119u"},
		{"kitty release is not a reply", "\x1b[119;1:3u\x1b[?6c", "\x1b[119;1:3u"},
		{"arrow key", "\x1b[A\x1b[?6c", "\x1b[A"},
		{"other private mode", "\x1b[?25h", "\x1b[?25h"},
		{"cut off protocol reply", "\x1b[?0", "\x1b[?0"},
		{"cut off after a key", "ab\x1b[", "ab\x1b["},
		{"lone escape", "\x1b", "\x1b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(stripProbeReplies([]byte(tt.in), noPictures)); got != tt.want {
				t.Errorf("wanted %q, got %q", tt.want, got)
			}
		})
	}
}

func TestProbeKittyReturnsWhatWasTyped(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"typed before the replies", []string{"w", "\x1b[?0u\x1b[?6c"}, "w"},
		{"typed between the replies", []string{"\x1b[?0u", "w", "\x1b[?6c"}, "w"},
		{"typed in the same read as the replies", []string{"q\x1b[?0u\x1b[?6cz"}, "qz"},
		{"typed after the attributes reply, same read", []string{"\x1b[?6cx"}, "x"},
		{"replies split across reads", []string{"a\x1b[?", "0u\x1b[?6", "cb"}, "ab"},
		{"nothing typed", []string{"\x1b[?0u\x1b[?6c"}, ""},
		{"escape key pressed during the wait", []string{"\x1b", "\x1b[?6c"}, "\x1b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, typed, err := probeKitty(feed(tt.chunks...), &bytes.Buffer{}, time.Second)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(typed) != tt.want {
				t.Errorf("wanted %q, got %q", tt.want, typed)
			}
		})
	}
}

// A terminal that never answers costs the whole wait, and the keys typed in that
// time must survive it.
func TestProbeKittyKeepsKeysWhenNothingAnswers(t *testing.T) {
	_, typed, err := probeKitty(feed("ab", "c"), &bytes.Buffer{}, 30*time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(typed) != "abc" {
		t.Errorf("wanted %q, got %q", "abc", typed)
	}
}

func TestProbeKittyKeepsKeysOnClosedInput(t *testing.T) {
	ch := make(chan []byte, 1)
	ch <- []byte("hi")
	close(ch)

	_, typed, err := probeKitty(ch, &bytes.Buffer{}, 5*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(typed) != "hi" {
		t.Errorf("wanted %q, got %q", "hi", typed)
	}
}

// The answers about the mouse: DECRPM for 1016, where 1 to 3 mean the terminal has it, and the size of a cell.
func TestReadProbeAnswersAboutTheMouse(t *testing.T) {
	for _, tt := range []struct {
		name         string
		in           string
		pixels       bool
		cellW, cellH int
		done         bool
	}{
		{"set", "\x1b[?1016;1$y\x1b[?62c", true, 0, 0, true},
		{"reset", "\x1b[?1016;2$y\x1b[?62c", true, 0, 0, true},
		{"permanently set", "\x1b[?1016;3$y\x1b[?62c", true, 0, 0, true},
		{"not recognized", "\x1b[?1016;0$y\x1b[?62c", false, 0, 0, true},
		{"permanently reset", "\x1b[?1016;4$y\x1b[?62c", false, 0, 0, true},
		{"another mode", "\x1b[?1006;1$y\x1b[?62c", false, 0, 0, true},
		{"the cell size", "\x1b[6;34;16t\x1b[?62c", false, 16, 34, true},
		{"a cell size of 0", "\x1b[6;0;16t\x1b[?62c", false, 0, 0, true},
		{"the text area is not the cell", "\x1b[4;1938;1712t\x1b[?62c", false, 0, 0, true},
		{"all of them, as Ghostty answers", "\x1b[?0u\x1b[?1016;2$y\x1b[6;34;16t\x1b[?62;22;52c", true, 16, 34, true},
		{"cut off before the end", "\x1b[?1016;2$y\x1b[6;34;1", true, 0, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := readProbeAnswers([]byte(tt.in))
			if a.pixels != tt.pixels || a.cellW != tt.cellW || a.cellH != tt.cellH || a.all != tt.done {
				t.Errorf("wanted pixels %v, a cell %d x %d and done %v, got %+v", tt.pixels, tt.cellW, tt.cellH, tt.done, a)
			}
		})
	}
	if got := string(stripProbeReplies([]byte("a\x1b[?1016;2$yb\x1b[6;34;16tc\x1b[?62cd"), noPictures)); got != "abcd" {
		t.Errorf("wanted the mouse answers taken out of what was typed, got %q", got)
	}
}

// The probe asks only what it is asked to, and reads the mouse answers split across reads.
func TestProbeAsksWhatItIsAsked(t *testing.T) {
	for _, tt := range []struct {
		name            string
		askKitty, mouse bool
		ask             pictureKind
		want            string
	}{
		{"the keyboard", true, false, noPictures, "\x1b[?u\x1b[c"},
		{"the mouse", false, true, noPictures, "\x1b[?1016$p\x1b[16t\x1b[c"},
		{"both", true, true, noPictures, "\x1b[?u\x1b[?1016$p\x1b[16t\x1b[c"},
		{"pictures", false, false, kittyPictures, "\x1b[16t\x1b_Ga=q,t=d,f=24,s=1,v=1,i=1735158529;AAAA\x1b\\\x1b[c"},
		{"everything", true, true, kittyPictures, "\x1b[?u\x1b[?1016$p\x1b[16t\x1b_Ga=q,t=d,f=24,s=1,v=1,i=1735158529;AAAA\x1b\\\x1b[c"},
		{"Sixel", false, false, sixelPictures, "\x1b[16t\x1b[c"},
		{"everything and Sixel", true, true, sixelPictures, "\x1b[?u\x1b[?1016$p\x1b[16t\x1b[c"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if _, _, err := probe(feed("\x1b[?6c"), &out, time.Second, tt.askKitty, tt.mouse, tt.ask); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("wanted %q asked, got %q", tt.want, out.String())
			}
		})
	}
	a, typed, err := probe(feed("x\x1b[?101", "6;2$y\x1b[6;3", "4;16t\x1b[?62c"), &bytes.Buffer{}, time.Second, false, true, noPictures)
	if err != nil || !a.pixels || a.cellW != 16 || a.cellH != 34 || string(typed) != "x" {
		t.Errorf("wanted the split answers read and x kept, got %+v, %q, %v", a, typed, err)
	}
}

// The answer about pictures is taken out of what was typed however the wait ends.
func TestProbeKeepsTheAnswerAboutPicturesOutOfTheKeys(t *testing.T) {
	closed := make(chan []byte, 1)
	closed <- []byte("x" + yesPictures + "y")
	close(closed)
	for name, tt := range map[string]struct {
		in  <-chan []byte
		all bool
	}{
		"answered":        {feed("x"+yesPictures, "y\x1b[?62c"), true},
		"no more answers": {feed("x" + yesPictures + "y"), false},
		"no more input":   {closed, false},
	} {
		a, typed, err := probe(tt.in, &bytes.Buffer{}, 50*time.Millisecond, true, false, kittyPictures)
		if err != nil || !a.pictures || a.all != tt.all || string(typed) != "xy" {
			t.Errorf("%s: wanted a yes, all %v and xy typed, got %+v, %q, %v", name, tt.all, a, typed, err)
		}
	}
}

// Where pictures were not asked about, what looks like an answer was typed or pasted.
func TestStripProbeRepliesKeepsAnAnswerToNoQuestion(t *testing.T) {
	if got := string(stripProbeReplies([]byte("a"+yesPictures+"b\x1b[?62c"), noPictures)); got != "a"+yesPictures+"b" {
		t.Errorf("wanted all but the device attributes left as typed, got %q", got)
	}
}

// yesPictures is what a terminal that shows pictures answers.
const yesPictures = "\x1b_Gi=1735158529;OK\x1b\\"

func TestReadProbeAnswersAboutPictures(t *testing.T) {
	if queryImage != strconv.Itoa(firstImage) {
		t.Errorf("wanted the question to use the number of our first image, %d, got %s", firstImage, queryImage)
	}
	for _, tt := range []struct {
		name, in       string
		pictures, done bool
		typed          string
	}{
		{"yes", yesPictures + "\x1b[?62c", true, true, ""},
		{"yes, with all else and keys", "a\x1b[?0u\x1b[6;34;16tb" + yesPictures + "c\x1b[?62;22;52cd", true, true, "abcd"},
		{"yes, and more fields", "\x1b_Gi=1735158529,p=1;OK\x1b\\\x1b[?62c", true, true, ""},
		{"yes, and more about another", yesPictures + "\x1b_Gi=3;ENOENT:\x1b\\\x1b[?62c", true, true, ""},
		{"no", "\x1b_Gi=1735158529;ENOTSUPPORTED:no\x1b\\\x1b[?62c", false, true, ""},
		{"about another image", "\x1b_Gi=17351585290;OK\x1b\\\x1b[?62c", false, true, ""},
		{"no answer", "\x1b[?62c", false, true, ""},
		{"cut off", "x\x1b_Gi=1735158529;OK\x1b", false, false, "x\x1b_Gi=1735158529;OK\x1b"},
		{"broken off", "\x1b_Gi=1735158529;OK\x1b[?62c", false, true, "\x1b_Gi=1735158529;OK"},
		{"Alt and an underscore", "\x1b_\x1b[?62c", false, true, "\x1b_"},
	} {
		a := readProbeAnswers([]byte(tt.in))
		if a.pictures != tt.pictures || a.all != tt.done {
			t.Errorf("%s: wanted pictures %v and done %v, got %v and %v", tt.name, tt.pictures, tt.done, a.pictures, a.all)
		}
		if got := string(stripProbeReplies([]byte(tt.in), kittyPictures)); got != tt.typed {
			t.Errorf("%s: wanted %q left as typed, got %q", tt.name, tt.typed, got)
		}
	}
}

// yesSixels is what Windows Terminal answers.
const yesSixels = "\x1b[6;20;10t\x1b[?61;4;6;7;14;21;22;23;24;28;32;42;52c"

// The device attributes have to be Windows Terminal's, with Sixel among them, and a cell has to be the size that
// a tile is made for.
func TestShowsSixels(t *testing.T) {
	for in, want := range map[string]bool{
		yesSixels:                          true,
		"\x1b[6;20;10t\x1b[?61;6;4c":       true,
		"\x1b[?61;4c":                      false, // it did not say how large a cell is
		"\x1b[6;20;9t\x1b[?61;4c":          false,
		"\x1b[6;21;10t\x1b[?61;4c":         false,
		"\x1b[4;20;10t\x1b[?61;4c":         false, // the size of the window
		"\x1b[6;20;10t\x1b[?61;6;7;14;22c": false, // an older one, without Sixel
		"\x1b[6;20;10t\x1b[?61;44;14c":     false,
		"\x1b[6;20;10t\x1b[?61c":           false,
		"\x1b[6;20;10t\x1b[?62;4c":         false, // another terminal
		"\x1b[6;20;10t\x1b[?4;61c":         false,
		"\x1b[6;20;10t\x1b[61;4c":          false, // not an answer to the question
		"\x1b[6;20;10t\x1b[>61;4;0c":       false,
		"\x1b[6;20;10t\x1b[?c":             false,
		"\x1b[6;20;10t":                    false, // it did not come, or not yet
		"":                                 false,
	} {
		if got := readProbeAnswers([]byte(in)).showsSixels(); got != want {
			t.Errorf("%q: wanted %v, got %v", in, want, got)
		}
	}
	a, typed, err := probe(feed("x\x1b[6;2", "0;10t\x1b[?61", ";4;6cy"), &bytes.Buffer{}, time.Second, true, false, sixelPictures)
	if err != nil || !a.showsSixels() || !a.all || string(typed) != "xy" {
		t.Errorf("wanted a yes from the split answers and xy typed, got %+v, %q, %v", a, typed, err)
	}
}

func TestMayShowPictures(t *testing.T) {
	ghostty := map[string]string{"TERM": "xterm-ghostty", "TERM_PROGRAM": "ghostty"}
	for _, tt := range []struct {
		name string
		base map[string]string
		set  [2]string
		want pictureKind
	}{
		{"Ghostty", ghostty, [2]string{}, kittyPictures},
		{"by its TERM alone", nil, [2]string{"TERM", "xterm-ghostty"}, kittyPictures},
		{"by its program alone", nil, [2]string{"TERM_PROGRAM", "Ghostty"}, kittyPictures},
		{"nothing", nil, [2]string{}, noPictures},
		{"another", nil, [2]string{"TERM_PROGRAM", "Apple_Terminal"}, noPictures},
		{"another that takes the protocol", nil, [2]string{"TERM", "xterm-kitty"}, noPictures},
		{"over SSH", ghostty, [2]string{"SSH_CONNECTION", "1.2.3.4 5 6.7.8.9 22"}, noPictures},
		{"over SSH, by its client", ghostty, [2]string{"SSH_CLIENT", "1.2.3.4 5 22"}, noPictures},
		{"over SSH, by its terminal", ghostty, [2]string{"SSH_TTY", "/dev/pts/1"}, noPictures},
		{"in tmux", ghostty, [2]string{"TMUX", "/tmp/tmux-501/default,1,0"}, noPictures},
		{"in tmux, by its TERM", ghostty, [2]string{"TERM", "tmux-256color"}, noPictures},
		{"in tmux, by its program", ghostty, [2]string{"TERM_PROGRAM", "tmux"}, noPictures},
		{"in screen", ghostty, [2]string{"STY", "123.pts-0.host"}, noPictures},
		{"in screen, by its TERM", ghostty, [2]string{"TERM", "screen.xterm-256color"}, noPictures},
	} {
		env := maps.Clone(tt.base)
		if env == nil {
			env = map[string]string{}
		}
		env[tt.set[0]] = tt.set[1]
		if got := mayShowPictures("linux", func(name string) string { return env[name] }); got != tt.want {
			t.Errorf("%s: wanted %v, got %v", tt.name, tt.want, got)
		}
		// On Windows it is Sixel whatever the terminal is called, but for the same refusals.
		want := sixelPictures
		if tt.base != nil && tt.want == noPictures {
			want = noPictures
		}
		if got := mayShowPictures("windows", func(name string) string { return env[name] }); got != want {
			t.Errorf("%s, on Windows: wanted %v, got %v", tt.name, want, got)
		}
	}
}
