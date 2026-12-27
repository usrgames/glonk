package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procWriteInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("WriteConsoleInputW")

// openConsole opens the console that the tests run in, which go test always has, with its input emptied and
// its output reading no sequences of any kind. The output's mode is put back at the end.
func openConsole(t *testing.T) (in, out *os.File) {
	t.Helper()
	open := func(name string) *os.File {
		f, err := os.OpenFile(name, os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("opening the console: %v", err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	in, out = open("CONIN$"), open("CONOUT$")
	if err := windows.FlushConsoleInputBuffer(windows.Handle(in.Fd())); err != nil {
		t.Fatalf("emptying the console's input: %v", err)
	}
	screen, was := windows.Handle(out.Fd()), consoleModes(t, in, out)[1]
	if err := windows.SetConsoleMode(screen, windows.ENABLE_WRAP_AT_EOL_OUTPUT); err != nil {
		t.Fatalf("setting the console's mode: %v", err)
	}
	t.Cleanup(func() { windows.SetConsoleMode(screen, was) })
	return in, out
}

// consoleModes returns the modes of both ends of a console.
func consoleModes(t *testing.T, in, out *os.File) (modes [2]uint32) {
	t.Helper()
	for i, f := range []*os.File{in, out} {
		if err := windows.GetConsoleMode(windows.Handle(f.Fd()), &modes[i]); err != nil {
			t.Fatalf("reading a mode of the console: %v", err)
		}
	}
	return modes
}

// typeInto types s on the console, as a terminal does.
func typeInto(t *testing.T, in *os.File, s string) {
	t.Helper()
	records := typed(s)
	var n uint32
	ok, _, err := procWriteInput.Call(in.Fd(), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || int(n) != len(records) {
		t.Fatalf("typing %q: wrote %d records of %d: %v", s, n, len(records), err)
	}
}

// receiveAll waits until all of want has come, in however many chunks.
func receiveAll(t *testing.T, input <-chan []byte, want string) {
	t.Helper()
	var got strings.Builder
	timeout := time.After(3 * time.Second)
	for got.Len() < len(want) {
		select {
		case b, ok := <-input:
			if !ok {
				t.Fatalf("wanted %q, but the input ended after %q", want, got.String())
			}
			got.Write(b)
		case <-timeout:
			t.Fatalf("wanted %q within 3 s, got %q", want, got.String())
		}
	}
	if got.String() != want {
		t.Fatalf("wanted %q, got %q", want, got.String())
	}
}

func TestReadInputOnAConsole(t *testing.T) {
	in, _ := openConsole(t)
	input, stop := readInput(in)

	typeInto(t, in, "a\x1ab🎮")
	receiveAll(t, input, "a\x1ab🎮") // Ctrl+Z is a key here, and not the end of the input
	typeInto(t, in, "c")
	receiveAll(t, input, "c")

	start := time.Now()
	stop()
	stop()
	if d := time.Since(start); d > time.Second {
		t.Errorf("wanted stop to return at once with nobody typing, took %v", d)
	}
	if _, ok := <-input; ok {
		t.Errorf("wanted the stream closed by stop")
	}

	// What is typed once a reader has stopped is the next one's, all of it.
	typeInto(t, in, "later")
	time.Sleep(50 * time.Millisecond)
	input, stop = readInput(in)
	defer stop()
	receiveAll(t, input, "later")
}

// A key typed right after stop is the next reader's, however busy the first one was when it was stopped. The
// key typed before it is dropped or not, as the two readers happen to go.
func TestAStoppedReaderTakesNothingFromAConsole(t *testing.T) {
	in, _ := openConsole(t)
	for i := range 200 {
		_, stop := readInput(in)
		typeInto(t, in, "a")
		stop()
		typeInto(t, in, "b")

		input, stop := readInput(in)
		var got strings.Builder
		timeout := time.After(3 * time.Second)
		for !strings.HasSuffix(got.String(), "b") {
			select {
			case b := <-input:
				got.Write(b)
			case <-timeout:
				t.Fatalf("round %d: wanted the key typed after stop within 3 s, got %q", i, got.String())
			}
		}
		stop()
	}
}

func TestReadInputOnAConsoleStopsWithAChunkNobodyReceived(t *testing.T) {
	in, _ := openConsole(t)
	_, stop := readInput(in)
	typeInto(t, in, "x")
	time.Sleep(50 * time.Millisecond) // for it to be read, and then held
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("wanted stop to return within 3 s")
	}
}

func TestRawModeOfAConsoleAndBack(t *testing.T) {
	in, out := openConsole(t)
	before := consoleModes(t, in, out)

	restore, err := rawMode(int(in.Fd()), int(out.Fd()))
	if err != nil {
		t.Fatalf("wanted no error, got %v", err)
	}
	const escapes = windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if raw := consoleModes(t, in, out); raw[1]&escapes != escapes {
		t.Errorf("wanted escape sequences turned on, got output mode %#x", raw[1])
	}
	// A console that prints a question in place of reading it answers nothing.
	input, stop := readInput(in)
	if answers, _, err := probe(input, out, 3*time.Second, true, false, noPictures); err != nil || !answers.all {
		t.Errorf("wanted the console to answer the probe, got %+v and %v", answers, err)
	}
	stop()
	if err := restore(); err != nil {
		t.Errorf("wanted no error from restore, got %v", err)
	}
	if after := consoleModes(t, in, out); after != before {
		t.Errorf("wanted the modes back as they were, %#x, got %#x", before, after)
	}

	// An input with no mode to set, a pipe, fails once the output has been changed.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := rawMode(int(r.Fd()), int(out.Fd())); err == nil {
		t.Errorf("wanted an error for an input that is no console")
	}
	if after := consoleModes(t, in, out); after != before {
		t.Errorf("wanted the modes left as they were after a failure, %#x, got %#x", before, after)
	}
}

func TestProbeOfAConsole(t *testing.T) {
	in, out := openConsole(t)
	before := consoleModes(t, in, out)
	got, err := Probe(Config{Input: in, Output: out})
	if err != nil {
		t.Fatalf("wanted no error, got %v", err)
	}
	if !got.IsTerminal || !got.TrueColor || got.Width == 0 || got.Height == 0 {
		t.Errorf("wanted a terminal with a size and true color, got %+v", got)
	}
	if after := consoleModes(t, in, out); after != before {
		t.Errorf("wanted the modes back as they were, %#x, got %#x", before, after)
	}
}

// Two runs in one process, as in a launcher that starts a game: each gets every key typed while it runs or
// before it starts, and the console comes back as it was.
func TestRunTwiceOnAConsole(t *testing.T) {
	in, out := openConsole(t)
	before := consoleModes(t, in, out)
	run := func(want string) {
		t.Helper()
		var got strings.Builder
		game := scriptedGame{update: func(_ float64, in *Input) error {
			got.WriteString(in.Text())
			if got.Len() >= len(want) {
				return ErrQuit
			}
			return nil
		}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := Run(ctx, game, Config{FPS: 60, Width: 20, Height: 5, Input: in, Output: out}); err != nil {
			t.Errorf("wanted no error, got %v", err)
		}
		if got.String() != want {
			t.Errorf("wanted the keys %q, got %q", want, got.String())
		}
		if after := consoleModes(t, in, out); after != before {
			t.Errorf("wanted the modes back as they were, %#x, got %#x", before, after)
		}
	}

	typeInto(t, in, "first")
	run("first")
	typeInto(t, in, "second")
	time.Sleep(50 * time.Millisecond)
	run("second")
}

// In a terminal that reports releases Run ends once the key that ended the game is let go, and the release is
// not left for the next reader; it does not wait for ever for a key that is held.
func TestRunOnAConsoleEndsWhenTheLastKeyIsLetGo(t *testing.T) {
	for _, held := range []bool{false, true} {
		in, out := openConsole(t)
		typeInto(t, in, "\x1b[?0u\x1b[?62c") // the answers of a terminal with the kitty keyboard protocol
		var pressed, quit time.Time
		game := scriptedGame{update: func(_ float64, input *Input) error {
			switch {
			case pressed.IsZero():
				if !input.Exact() {
					t.Fatalf("wanted the console taken for a terminal that reports releases")
				}
				pressed = time.Now()
				typeInto(t, in, "\x1b[13u")
			case input.Started(KeyEnter):
				quit = time.Now()
				if !held {
					time.AfterFunc(80*time.Millisecond, func() { typeInto(t, in, "\x1b[13;1:3u") })
				}
				return ErrQuit
			}
			return nil
		}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := Run(ctx, game, Config{FPS: 60, Width: 20, Height: 5, Input: in, Output: out})
		took := time.Since(quit)
		cancel()
		if err != nil {
			t.Fatalf("wanted no error, got %v", err)
		}
		if want := 80 * time.Millisecond; !held && (took < want || took >= releaseTimeout) {
			t.Errorf("wanted Run to end when the key was let go after %v, took %v", want, took)
		}
		if held && (took < releaseTimeout || took > time.Second) {
			t.Errorf("wanted Run to end after %v with the key still held, took %v", releaseTimeout, took)
		}

		typeInto(t, in, "next")
		input, stop := readInput(in)
		receiveAll(t, input, "next")
		stop()
	}
}
