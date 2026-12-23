package web

import (
	"fmt"
	"maps"
	"syscall/js"
	"testing"
	"time"

	"glonk.dev/engine"
)

// busyGame calls frame in each Update, then is busy for a while, until frame ends the game.
type busyGame struct {
	busy  time.Duration
	frame func(in *engine.Input) error
}

func (g busyGame) Update(_ float64, in *engine.Input) error {
	err := g.frame(in)
	for start := time.Now(); time.Since(start) < g.busy; {
	}
	return err
}

func (g busyGame) Draw(*engine.FrameBuffer) {}

// playInPage runs game as a page does, with a stand-in for glonk.js, until the game ends, and returns
// how it did. A game that starves the page ends itself, so nothing here waits on a timer.
func playInPage(t *testing.T, game engine.Game, fps int) string {
	t.Helper()
	return playInPageWith(t, game, fps, nil)
}

// playInPageWith is playInPage for a page with more in its object than every one has.
func playInPageWith(t *testing.T, game engine.Game, fps int, more map[string]any) string {
	t.Helper()
	ended := make(chan string, 1)
	frame := js.FuncOf(func(js.Value, []js.Value) any { return nil })
	done := js.FuncOf(func(_ js.Value, a []js.Value) any { ended <- a[0].String(); return nil })
	defer frame.Release()
	defer done.Release()
	page := map[string]any{"cols": 4, "rows": 2, "frame": frame, "done": done}
	maps.Copy(page, more)
	js.Global().Set("glonk", page)
	defer js.Global().Delete("glonk")
	go Run(game, fps) // never returns
	return <-ended
}

func TestThePageHasATurnBetweenTwoFramesThatOverrun(t *testing.T) {
	const frames = 30
	timers := 0
	timer := js.FuncOf(func(js.Value, []js.Value) any {
		timers++
		page := js.Global().Get("glonk")
		page.Call("key", "a", "KeyA", 0, 1)
		page.Call("key", "a", "KeyA", 0, 3)
		return nil
	})
	defer timer.Release()

	n, late, unheard := 0, 0, 0
	how := playInPage(t, busyGame{busy: 15 * time.Millisecond, frame: func(in *engine.Input) error {
		// Each frame sets a timer of the page's, which comes due within it and presses a key. Both are
		// looked for in the next frame, but for the first one's: it runs from a timer of Go's, and Node
		// puts off a timer set from within another.
		if n > 1 {
			if timers != n {
				late++
			}
			if !in.Started('a') {
				unheard++
			}
		}
		if n++; n > frames {
			return engine.ErrQuit
		}
		js.Global().Call("setTimeout", timer, 0)
		return nil
	}}, 100)

	if how != "quit" {
		t.Fatalf("wanted the game to quit, it ended with %q", how)
	}
	if late > 0 || unheard > 0 {
		t.Errorf("wanted the page's timer to run and its key to be heard between any two frames, but of %d frames %d came before the timer and %d without the key", frames, late, unheard)
	}
}

func TestShortFramesKeepTheirRateAndGiveNoTurn(t *testing.T) {
	const frames, fps = 10, 10
	real := js.Global().Get("MessageChannel")
	turns := 0
	counted := js.FuncOf(func(js.Value, []js.Value) any { turns++; return real.New() })
	defer counted.Release()
	js.Global().Set("MessageChannel", counted)
	defer js.Global().Set("MessageChannel", real)

	n := 0
	var start time.Time
	how := playInPage(t, busyGame{busy: time.Millisecond, frame: func(*engine.Input) error {
		if n == 0 {
			start = time.Now()
		}
		if n++; n > frames {
			return engine.ErrQuit
		}
		return nil
	}}, fps)
	took := time.Since(start)

	if how != "quit" {
		t.Fatalf("wanted the game to quit, it ended with %q", how)
	}
	// A busy machine makes a frame late now and then, so half as long again and a turn after half of the
	// frames pass.
	if want := frames * time.Second / fps; took > want*3/2 {
		t.Errorf("wanted %d frames at %d a second in %v, they took %v", frames, fps, want, took)
	}
	if turns > frames/2 {
		t.Errorf("wanted no turn passed after a frame in time, got %d in %d frames", turns, frames)
	}
}

// fineGame asks for a finer canvas and puts a picture down in every other frame, one pixel of it empty.
type fineGame struct{ frames, detail int }

func (g *fineGame) Update(float64, *engine.Input) error {
	if g.frames == 4 {
		return engine.ErrQuit
	}
	return nil
}

func (g *fineGame) Draw(fb *engine.FrameBuffer) {
	c := fb.Canvas()
	g.detail = c.SetDetail(2)
	if g.frames++; g.frames%2 == 1 {
		c.FillRect(0, 0, c.Width(), c.Height(), engine.RGB(uint8(g.frames), 20, 30))
		c.Set(1, 0, engine.Color{})
		c.Compose()
	}
}

// A page that has picture is called with it before the frame, for a frame that has one. A page without it, an
// older glonk.js, gets the half blocks it always got.
func TestThePageGetsAPictureOnlyIfItTakesOne(t *testing.T) {
	var heard []string
	picture := js.FuncOf(func(_ js.Value, a []js.Value) any {
		rgba := make([]byte, a[0].Length())
		js.CopyBytesToGo(rgba, a[0])
		heard = append(heard, fmt.Sprint("picture ", a[1].Int(), " ", a[2].Int(), " ", len(rgba), " ", rgba[:12]))
		return nil
	})
	defer picture.Release()
	frame := js.FuncOf(func(js.Value, []js.Value) any { heard = append(heard, "frame"); return nil })
	defer frame.Release()

	for _, tt := range []struct {
		name    string
		picture any
		detail  int
		want    []string
	}{
		{"a page with picture", picture, 2, []string{
			"picture 8 8 256 [1 20 30 255 0 0 0 0 1 20 30 255]", "frame", "frame",
			"picture 8 8 256 [3 20 30 255 0 0 0 0 3 20 30 255]", "frame", "frame",
		}},
		{"a page without", nil, 1, []string{"frame", "frame", "frame", "frame"}},
		{"a page with something else of that name", "yes", 1, []string{"frame", "frame", "frame", "frame"}},
	} {
		heard = nil
		more := map[string]any{"frame": frame}
		if tt.picture != nil {
			more["picture"] = tt.picture
		}
		g := &fineGame{}
		if how := playInPageWith(t, g, 60, more); how != "quit" {
			t.Fatalf("%s: wanted the game to quit, it ended with %q", tt.name, how)
		}
		if g.detail != tt.detail || fmt.Sprint(heard) != fmt.Sprint(tt.want) {
			t.Errorf("%s: wanted a detail of %d and %v, got %d and %v", tt.name, tt.detail, tt.want, g.detail, heard)
		}
	}
}
