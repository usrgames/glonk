//go:build linux || darwin

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// asGhostty makes the environment that of a terminal that Run asks for pictures.
func asGhostty(t *testing.T) {
	t.Helper()
	for name, value := range map[string]string{
		"TERM": "xterm-ghostty", "TERM_PROGRAM": "ghostty", "COLORTERM": "truecolor",
		"SSH_CONNECTION": "", "SSH_CLIENT": "", "SSH_TTY": "", "TMUX": "", "STY": "",
	} {
		t.Setenv(name, value)
	}
}

func setWindow(t *testing.T, f *os.File, cols, rows, w, h uint16) {
	t.Helper()
	if err := unix.IoctlSetWinsize(int(f.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows, Xpixel: w, Ypixel: h}); err != nil {
		t.Fatalf("giving the terminal its size: %v", err)
	}
}

// fineGame draws a moving picture in the finest detail it gets, with a word over it.
type fineGame struct {
	ask    int          // the detail it asks for, 2 where this is 0
	detail atomic.Int32 // what SetDetail gave it
	off    atomic.Bool  // draws at a detail of 1
	frame  int
	end    func() error // asked in each Update
	keys   atomic.Value // every key event so far, as text
}

func (g *fineGame) Update(_ float64, in *Input) error {
	all, _ := g.keys.Load().(string)
	for _, e := range in.KeyEvents() {
		all += fmt.Sprintf("%v ", e.Key)
	}
	g.keys.Store(all + in.Text())
	if g.end != nil {
		return g.end()
	}
	return nil
}

func (g *fineGame) Draw(fb *FrameBuffer) {
	g.frame++
	n := cmp.Or(g.ask, 2)
	if g.off.Load() {
		n = 1
	}
	c := fb.Canvas()
	g.detail.Store(int32(c.SetDetail(n)))
	c.FillRect(0, 0, c.Width(), c.Height(), RGB(20, 30, 90))
	c.FillRect(g.frame%c.Width(), 2, 5, 5, gold)
	c.Compose()
	fb.DrawText(1, 1, "words", white)
}

// imagesLeft is how many images were sent and not deleted when the alternate screen was left for the last time,
// and how many were sent at all.
func imagesLeft(t *testing.T, out string) (left, all int) {
	t.Helper()
	end := strings.LastIndex(out, "\x1b[?1049l")
	if end < 0 {
		t.Fatalf("wanted the alternate screen left")
	}
	if sent, _ := numbers(out[end:]); len(sent) > 0 {
		t.Errorf("wanted no image sent to the shell's screen")
	}
	have := map[int]bool{}
	for _, part := range strings.SplitAfter(out[:end], endStringSeq) {
		sent, deleted := numbers(part)
		for _, n := range sent {
			have[n] = true
			all++
		}
		for _, n := range deleted {
			delete(have, n)
		}
	}
	return len(have), all
}

// In a terminal that shows pictures a canvas gets the detail it asks for, and however the run ends nothing of
// the picture is left, neither on the screen nor in the terminal's memory.
func TestRunShowsAPictureAndTakesItAway(t *testing.T) {
	boom := errors.New("boom")
	for _, tt := range []struct {
		name string
		cfg  Config
		end  func() error
		want error
	}{
		{"quit", Config{}, func() error { return ErrQuit }, nil},
		{"with LegacyKeys", Config{LegacyKeys: true}, func() error { return ErrQuit }, nil},
		{"with the mouse", Config{Mouse: true}, func() error { return ErrQuit }, nil},
		{"an error", Config{}, func() error { return boom }, boom},
		{"a panic", Config{}, func() error { panic(boom) }, boom},
		{"the context", Config{}, nil, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			master, slave := openPty(t)
			asGhostty(t)
			setWindow(t, slave, 40, 12, 40*8, 12*16)
			written := collect(master)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var stop atomic.Bool
			game := &fineGame{}
			game.end = func() error {
				if stop.Load() && tt.end != nil {
					return tt.end()
				}
				return nil
			}
			cfg := tt.cfg
			cfg.FPS, cfg.Input, cfg.Output = 60, slave, slave
			done := make(chan error, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						done <- r.(error)
					}
				}()
				done <- Run(ctx, game, cfg)
			}()

			waitFor(t, "the question", func() bool { return strings.Contains(written(), queryPicturesSeq+"\x1b[c") })
			if _, err := master.WriteString("\x1b[6;16;8t" + yesPictures + "\x1b[?62;22c"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "several frames of it", func() bool { return strings.Count(written(), syncEndSeq) > 3 })
			if got := game.detail.Load(); got != 2 {
				t.Errorf("wanted a detail of 2, got %d", got)
			}
			if out := written(); !strings.Contains(out, ",s=128,v=128,c=16,r=8,") || !strings.Contains(out, "words") {
				t.Errorf("wanted tiles of 16 by 8 cells drawn at the size of the screen, and the words, got %.300q", out)
			}
			stop.Store(true)
			if tt.end == nil {
				cancel()
			}
			if err := finished(t, done); !errors.Is(err, tt.want) {
				t.Errorf("wanted %v, got %v", tt.want, err)
			}
			waitFor(t, "the alternate screen to be left", func() bool { return strings.Contains(written(), "\x1b[?1049l") })
			if left, all := imagesLeft(t, written()); left != 0 || all < 6 {
				t.Errorf("wanted none of the images left, got %d of %d", left, all)
			}
		})
	}
}

// Where there may be no picture, the terminal gets the bytes it always got, whatever the game asks for, and so
// it does where the terminal says no. With Sixel it gets what a presenter with it sends.
func TestRunWithoutPicturesSendsWhatItAlwaysDid(t *testing.T) {
	const elsewhere, windows, sixel = "linux", "windows", "windows, and Sixel"
	for _, tt := range []struct {
		name     string
		set      [2]string
		cfg      Config
		question string
		answer   string
		on       string
	}{
		{"another terminal", [2]string{"TERM_PROGRAM", ""}, Config{}, "\x1b[?u\x1b[c", "\x1b[?62c", elsewhere},
		{"over SSH", [2]string{"SSH_TTY", "/dev/pts/1"}, Config{}, "\x1b[?u\x1b[c", "\x1b[?62c", elsewhere},
		{"in tmux", [2]string{"TMUX", "x"}, Config{}, "\x1b[?u\x1b[c", "\x1b[?62c", elsewhere},
		{"without true color", [2]string{"COLORTERM", ""}, Config{}, "\x1b[?u\x1b[c", "\x1b[?62c", elsewhere},
		{"told to use 256 colors", [2]string{}, Config{Colors: Colors256}, "\x1b[?u\x1b[c", "\x1b[?62c", elsewhere},
		{"with the mouse", [2]string{"TERM_PROGRAM", ""}, Config{Mouse: true}, "\x1b[?u\x1b[?1016$p\x1b[16t\x1b[c", "\x1b[6;16;8t\x1b[?62c", elsewhere},
		{"with LegacyKeys", [2]string{"TERM_PROGRAM", ""}, Config{LegacyKeys: true}, "", "", elsewhere},
		{"it says no", [2]string{}, Config{}, "\x1b[?u\x1b[16t" + queryPicturesSeq + "\x1b[c", "\x1b_Gi=1735158529;ENOTSUPPORTED:\x1b\\\x1b[?62c", elsewhere},
		{"it does not say", [2]string{}, Config{}, "\x1b[?u\x1b[16t" + queryPicturesSeq + "\x1b[c", "\x1b[6;16;8t\x1b[?62c", elsewhere},
		{"Windows Terminal", [2]string{}, Config{}, "\x1b[?u\x1b[16t\x1b[c", yesSixels, sixel},
		{"Windows Terminal, which says nothing of true color", [2]string{"COLORTERM", ""}, Config{}, "\x1b[?u\x1b[16t\x1b[c", yesSixels, sixel},
		{"Windows Terminal, with the mouse", [2]string{}, Config{Mouse: true}, "\x1b[?u\x1b[?1016$p\x1b[16t\x1b[c", yesSixels, sixel},
		{"Windows Terminal, with LegacyKeys", [2]string{}, Config{LegacyKeys: true}, "\x1b[16t\x1b[c", yesSixels, sixel},
		{"an older Windows Terminal", [2]string{}, Config{}, "\x1b[?u\x1b[16t\x1b[c", "\x1b[6;20;10t\x1b[?61;6;7;14c", windows},
		{"another cell on Windows", [2]string{}, Config{}, "\x1b[?u\x1b[16t\x1b[c", "\x1b[6;16;8t\x1b[?61;4c", windows},
		{"another terminal on Windows", [2]string{}, Config{}, "\x1b[?u\x1b[16t\x1b[c", "\x1b[6;20;10t\x1b[?62;4c", windows},
		{"a picture of the other kind on Windows", [2]string{}, Config{}, "\x1b[?u\x1b[16t\x1b[c", yesPictures + "\x1b[?62;22c", windows},
		{"Windows over SSH", [2]string{"SSH_TTY", "x"}, Config{}, "\x1b[?u\x1b[c", "\x1b[?61;4c", windows},
		{"Windows told to use 256 colors", [2]string{}, Config{Colors: Colors256}, "\x1b[?u\x1b[c", "\x1b[?61;4c", windows},
		{"Sixel elsewhere", [2]string{}, Config{}, "\x1b[?u\x1b[16t" + queryPicturesSeq + "\x1b[c", yesSixels, elsewhere},
	} {
		t.Run(tt.name, func(t *testing.T) {
			master, slave := openPty(t)
			asGhostty(t)
			if tt.set[0] == "TERM_PROGRAM" {
				t.Setenv("TERM", "xterm-256color")
			}
			if tt.set[0] != "" {
				t.Setenv(tt.set[0], tt.set[1])
			}
			setWindow(t, slave, 40, 12, 40*8, 12*16)
			written := collect(master)
			game := &fineGame{ask: 4}
			frames := 0
			game.end = func() error {
				if frames++; frames > 5 {
					return ErrQuit
				}
				return nil
			}
			cfg := tt.cfg
			cfg.FPS, cfg.Input, cfg.Output = 60, slave, slave
			done := make(chan error, 1)
			goos, _, _ := strings.Cut(tt.on, ",")
			go func() { done <- run(context.Background(), game, cfg, goos) }()

			enter := (&terminal{mouse: cfg.Mouse}).enterSequence().String()
			if tt.question != "" {
				waitFor(t, "the question", func() bool { return strings.Contains(written(), "\x1b[c") })
				if _, err := master.WriteString(tt.answer); err != nil {
					t.Fatal(err)
				}
			}
			if err := finished(t, done); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the alternate screen to be left", func() bool { return strings.Contains(written(), "\x1b[?1049l") })

			// The frames of a presenter that knows of no pictures, and nothing else.
			want := enter + tt.question
			exit := &terminal{mouse: cfg.Mouse}
			p := newPresenter(true, cfg.Colors != Colors256 && (tt.set[0] != "COLORTERM" || goos == "windows"))
			detail := 1
			if tt.on == sixel {
				detail, p.sixels, exit.sixels = 2, &sixels{}, &sixels{}
			}
			if got := game.detail.Load(); got != int32(detail) {
				t.Errorf("wanted a detail of %d, got %d", detail, got)
			}
			fb, err := NewFrameBuffer(40, 12)
			if err != nil {
				t.Fatal(err)
			}
			fb.finest = detail
			same := &fineGame{ask: 4}
			var out strings.Builder
			for range 5 {
				fb.Clear()
				same.Draw(fb)
				if err := p.present(&out, fb, 40, 12); err != nil {
					t.Fatal(err)
				}
			}
			want += out.String() + exit.exitSequence().String()
			if got := written(); got != want {
				t.Errorf("wanted\n%.600q\ngot\n%.600q", want, got)
			}
		})
	}
}

// An answer that comes after Run gave up on it, in pieces or not, is no key and changes nothing.
func TestRunDropsALateAnswerAboutPictures(t *testing.T) {
	for goos, pieces := range map[string][]string{
		"linux":   {"a\x1b[6;16;8t\x1b_Gi=17351", "58529;OK\x1b", "\\\x1b[?62cb"},
		"windows": {"a\x1b[6;20", ";10t\x1b[?61;4", ";6cb"},
	} {
		t.Run(goos, func(t *testing.T) {
			master, slave := openPty(t)
			asGhostty(t)
			written := collect(master)
			game := &fineGame{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- run(ctx, game, Config{FPS: 60, Width: 20, Height: 5, Input: slave, Output: slave}, goos)
			}()
			waitFor(t, "a frame, without any answer", func() bool { return strings.Contains(written(), syncEndSeq) })
			for _, piece := range pieces {
				if _, err := master.WriteString(piece); err != nil {
					t.Fatal(err)
				}
				time.Sleep(30 * time.Millisecond)
			}
			keys := func() string { s, _ := game.keys.Load().(string); return s }
			waitFor(t, "the last key", func() bool { return strings.HasSuffix(keys(), "b") })
			if got := keys(); got != "97 a98 b" {
				t.Errorf("wanted the keys a and b and no other, got %q", got)
			}
			cancel()
			finished(t, done)
			if got := game.detail.Load(); got != 1 {
				t.Errorf("wanted a detail of 1 for the whole run, got %d", got)
			}
		})
	}
}

// Once the terminal has answered, what looks like the start of an answer is keys: with LegacyKeys Alt+_ comes so,
// and it and the keys after it are not held back.
func TestRunReadsAltUnderscoreAsKeysOnceItWasAnswered(t *testing.T) {
	master, slave := openPty(t)
	asGhostty(t)
	written := collect(master)
	game := &fineGame{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, game, Config{FPS: 60, Width: 20, Height: 5, LegacyKeys: true, Input: slave, Output: slave})
	}()
	waitFor(t, "the question", func() bool { return strings.Contains(written(), queryPicturesSeq) })
	if _, err := master.WriteString("\x1b[6;16;8t" + yesPictures + "\x1b[?62;22c"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a picture", func() bool { return game.detail.Load() == 2 })
	if _, err := master.WriteString("\x1b_Gab"); err != nil {
		t.Fatal(err)
	}
	keys := func() string { s, _ := game.keys.Load().(string); return s }
	waitFor(t, "the last key", func() bool { return strings.HasSuffix(keys(), "b") })
	if got := keys(); got != "95 71 97 98 Gab" {
		t.Errorf("wanted Alt+_ and the keys after it, got %q", got)
	}
	cancel()
	finished(t, done)
}

// A window whose cells change size, by a zoomed font or on another screen, has the picture drawn at the new one,
// though it has as many cells as before; a game that shows none does not ask.
func TestRunDrawsThePictureAgainForAnotherCellSize(t *testing.T) {
	master, slave := openPty(t)
	asGhostty(t)
	setWindow(t, slave, 40, 12, 40*8, 12*16)
	written := collect(master)
	game := &fineGame{}
	game.off.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, game, Config{FPS: 60, Input: slave, Output: slave}) }()
	waitFor(t, "the question", func() bool { return strings.Contains(written(), queryPicturesSeq) })
	if _, err := master.WriteString("\x1b[6;16;8t" + yesPictures + "\x1b[?62;22c"); err != nil {
		t.Fatal(err)
	}
	frames := func(n int) {
		t.Helper()
		from := strings.Count(written(), syncEndSeq)
		waitFor(t, "more frames", func() bool { return strings.Count(written(), syncEndSeq) >= from+n })
	}
	asked := func() int { return strings.Count(written(), queryCellSizeSeq) }

	frames(3)
	setWindow(t, slave, 40, 12, 40*16, 12*32)
	frames(3)
	if got := asked(); got != 1 {
		t.Errorf("wanted the size of a cell asked once while no picture shows, got %d", got)
	}

	game.off.Store(false)
	waitFor(t, "the size of a cell asked again", func() bool { return asked() == 2 })
	if _, err := master.WriteString("\x1b[6;32;16t"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a tile at the new size", func() bool { return strings.Contains(written(), ",s=256,v=256,c=16,r=8,") })
	frames(3)
	if got := asked(); got != 2 {
		t.Errorf("wanted it asked once for a change, got %d", got-1)
	}

	setWindow(t, slave, 32, 8, 40*16, 12*32) // the same window with a larger font
	waitFor(t, "the size of a cell asked for another font", func() bool { return asked() == 3 })
	game.off.Store(true)
	frames(3)
	cancel()
	finished(t, done)
	waitFor(t, "the alternate screen to be left", func() bool { return strings.Contains(written(), "\x1b[?1049l") })
	if left, _ := imagesLeft(t, written()); left != 0 {
		t.Errorf("wanted none of the images left, got %d", left)
	}
}

// runPictures is the program of the test below, on a terminal it is given as its fourth file.
func runPictures() {
	tty := os.NewFile(3, "tty")
	fmt.Println("ready")
	err := Run(context.Background(), &fineGame{}, Config{FPS: 60, Input: tty, Output: tty})
	fmt.Println("ended", err)
}

// Ctrl-Z gives the shell a screen and a terminal without our images, and the picture comes back with fg.
func TestRunTakesThePictureAwayWhileStopped(t *testing.T) {
	master, slave := openPty(t)
	asGhostty(t)
	setWindow(t, slave, 40, 12, 40*8, 12*16)
	written := collect(master)

	cmd := exec.Command(os.Args[0], "-test.run=^TestSignalHelper$")
	cmd.Env = append(os.Environ(), helperEnv+"=pictures")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{slave}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := started(t, cmd, out)

	waitFor(t, "the question", func() bool { return strings.Contains(written(), queryPicturesSeq) })
	if _, err := master.WriteString("\x1b[6;16;8t" + yesPictures + "\x1b[?62;22c"); err != nil {
		t.Fatal(err)
	}
	pictures := func() int { sent, _ := numbers(written()); return len(sent) }
	waitFor(t, "the picture", func() bool { return pictures() >= 6 })

	if _, err := master.WriteString("\x1a"); err != nil {
		t.Fatal(err)
	}
	c.waitStopped(t)
	waitFor(t, "the alternate screen to be left", func() bool { return strings.Contains(written(), "\x1b[?1049l") })
	if left, _ := imagesLeft(t, written()); left != 0 {
		t.Errorf("wanted none of the images left for the shell, got %d", left)
	}

	before := pictures()
	syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT)
	waitFor(t, "the whole picture again", func() bool { return pictures() >= before+6 })
	if _, err := master.WriteString("\x03"); err != nil {
		t.Fatal(err)
	}
	c.expect(t, "ended <nil>")
	waitFor(t, "the alternate screen to be left again", func() bool { return strings.Count(written(), "\x1b[?1049l") == 2 })
	if left, _ := imagesLeft(t, written()); left != 0 {
		t.Errorf("wanted none of the images left at the end, got %d", left)
	}
}
