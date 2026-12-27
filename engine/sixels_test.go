package engine

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// sixelPresenter is the presenter of a terminal that shows Sixel images.
func sixelPresenter() *presenter {
	p := newPresenter(true, true)
	p.sixels = &sixels{}
	return p
}

// newSixelTerm is such a terminal, of w by h cells.
func newSixelTerm(t testing.TB, w, h int) *vterm {
	v := newVterm(t, w, h)
	v.trueColor, v.sixels = true, newVsixels(w, h)
	return v
}

// shades puts many colors down in part of a frame: a slope, whose colors hardly differ, or noise.
func shades(rng *rand.Rand, fb *FrameBuffer) {
	c := fb.Canvas()
	c.SetDetail(2)
	c.Clear()
	left, top, noise := rng.IntN(c.Width()), rng.IntN(c.Height()), rng.IntN(2) == 0
	for i := range (1 + rng.IntN(80)) * (1 + rng.IntN(40)) {
		x, y := left+i%80, top+i/80
		color := RGB(uint8(x*3), uint8(y*5), uint8(x+y))
		if noise {
			color = RGB(uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)))
		}
		c.Set(x, y, color)
	}
	c.Compose()
}

// Whatever changes between two frames, the terminal must show the second: its letters, every pixel of its picture,
// and nothing of the one before. No image may scroll it.
func TestSixelsTheTerminalAlwaysShowsThePicture(t *testing.T) {
	seeds := 800
	if testing.Short() {
		seeds = 200
	}
	const groups = 8
	for group := range groups {
		t.Run(fmt.Sprint(group), func(t *testing.T) {
			t.Parallel()
			for seed := group; seed < seeds; seed += groups {
				sixelFrames(t, uint64(seed), 25)
			}
		})
	}
}

func sixelFrames(t *testing.T, seed uint64, steps int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 31))
	termW, termH := 1+rng.IntN(40), 1+rng.IntN(14)
	maxW, maxH := termW, termH
	v := newSixelTerm(t, termW, termH)
	p := sixelPresenter()
	size := func(w, h int) *FrameBuffer {
		fb, err := NewFrameBuffer(w, h)
		if err != nil {
			t.Fatal(err)
		}
		fb.finest = sixelDetail
		repaint(rng, fb)
		return fb
	}
	fb := size(1+rng.IntN(termW+3), 1+rng.IntN(termH+3))
	for step := range steps {
		what := []string{"repaint", "shades", "touch", "touch", "touch", "nothing", "resize", "clip", "invalidate", "cut", "pixels", "holes", "text"}[rng.IntN(13)]
		switch what {
		case "repaint":
			repaint(rng, fb)
		case "shades":
			shades(rng, fb)
		case "touch":
			touchUp(rng, fb, 1+rng.IntN(4))
		case "pixels": // a few more or fewer over the picture that is there
			c := fb.Canvas()
			for range 1 + rng.IntN(5) {
				c.Set(rng.IntN(c.Width()), rng.IntN(c.Height()), []Color{{}, gold, RGB(uint8(rng.IntN(256)), 7, 7)}[rng.IntN(3)])
			}
			c.Compose()
		case "holes": // in cells near each other, which are written again, and none between them
			c := fb.Canvas()
			x, y := rng.IntN(c.Width()), rng.IntN(c.Height())
			for range 3 {
				c.Set(x, y, Color{})
				x += 3 + rng.IntN(5)
			}
			c.Compose()
		case "text":
			fb.Clear()
			touchUp(rng, fb, 5)
		case "resize":
			fb = size(1+rng.IntN(termW+3), 1+rng.IntN(termH+3))
		case "clip": // a frame of a fixed size, larger than the window
			maxW, maxH = 1+rng.IntN(termW), 1+rng.IntN(termH)
		case "invalidate":
			scribble(rng, v) // something else had the screen
			p.invalidate()
		case "cut":
			repaint(rng, fb)
			if rng.IntN(2) == 0 {
				shades(rng, fb)
			}
			if err := p.present(&cutWriter{to: v, left: rng.IntN(4000)}, fb, maxW, maxH); err == nil {
				break // it was all sent
			}
			v.cut, v.inSync = len(v.pending) > 0, false
		}
		if err := p.present(v, fb, maxW, maxH); err != nil {
			t.Fatal(err)
		}
		if d := v.sixelDiff(fb, maxW, maxH); d != "" {
			t.Fatalf("seed %d, step %d, after %s, %d by %d cells in %d by %d of %d by %d: %s", seed, step, what, fb.width, fb.height, maxW, maxH, termW, termH, d)
		}
	}
	if n := sent(t, p, fb, maxW, maxH); n != 0 {
		t.Fatalf("seed %d: wanted nothing sent for the same frame, got %d bytes", seed, n)
	}
}

// patterned is a frame whose whole canvas shows a picture of many colors, no two pixels beside each other alike.
func patterned(t *testing.T, w, h int) (*FrameBuffer, *Canvas) {
	t.Helper()
	fb, c := fineFrame(t, w, h, 2)
	for i := range c.Width() * c.Height() {
		c.Set(i%c.Width(), i/c.Width(), RGB(uint8(i%5*50), uint8(i%7*30), 9))
	}
	c.Compose()
	return fb, c
}

// A frame sends the tiles and the cells that changed and no other. A cell under the picture is written again only to
// take a pixel out of it.
func TestSixelsSendOnlyWhatChanged(t *testing.T) {
	fb, c := patterned(t, 40, 11) // tiles of 16, 16 and 8 cells, from rows 0, 3, 6 and 8
	v, p := newSixelTerm(t, 40, 11), sixelPresenter()
	background := fb.At(20, 4).Background
	for _, step := range []struct {
		name  string
		edit  func()
		cells int      // how many are written
		want  [][2]int // the cells the images start at
	}{
		{"all of it", func() {}, 440, [][2]int{{0, 0}, {16, 0}, {32, 0}, {0, 3}, {16, 3}, {32, 3}, {0, 6}, {16, 6}, {32, 6}, {0, 8}, {16, 8}, {32, 8}}},
		{"nothing", func() {}, 0, nil},
		{"a pixel", func() { c.Set(33, 13, gold) }, 0, [][2]int{{16, 3}}},
		{"a pixel in the last row", func() { c.Set(79, 43, gold) }, 0, [][2]int{{32, 8}}},
		{"a pixel in the row above it", func() { c.Set(79, 35, gold) }, 0, [][2]int{{32, 6}}},
		{"no pixel", func() { c.Set(33, 13, Color{}) }, 1, [][2]int{{16, 3}}},
		{"a pixel gone from two cells near each other", func() { c.Set(36, 13, Color{}); c.Set(40, 13, Color{}) }, 2, [][2]int{{16, 3}}},
		{"a letter over the picture", func() { fb.Set(20, 4, Cell{Character: 'a', Background: background}) }, 1, [][2]int{{16, 3}}},
		{"another letter", func() { fb.Set(20, 4, Cell{Character: 'b', Background: background}) }, 1, nil},
		{"the letter gone", func() { fb.Set(20, 4, Cell{Character: ' ', Background: background}) }, 1, [][2]int{{16, 3}}},
		{"nothing again", func() {}, 0, nil},
		{"a tile without its picture", func() {
			for i := range 48 {
				fb.Set(16+i%16, 3+i/16, BlankCell)
			}
		}, 48, nil},
	} {
		step.edit()
		if strings.Contains(step.name, "pixel") {
			c.Compose()
		}
		v.sixels.images, v.sixels.cells = nil, 0
		if err := p.present(v, fb, 40, 11); err != nil {
			t.Fatal(err)
		}
		if d := v.sixelDiff(fb, 40, 11); d != "" {
			t.Errorf("%s: %s", step.name, d)
		}
		var got [][2]int
		for _, img := range v.sixels.images {
			got = append(got, [2]int{img[0], img[1]})
		}
		if !slices.Equal(got, step.want) || v.sixels.cells != step.cells {
			t.Errorf("%s: wanted %d cells and images at %v, got %d and %v", step.name, step.cells, step.want, v.sixels.cells, got)
		}
	}

	// A picture that goes is written over, and leaves the frame's own bytes to be sent from then on.
	fb.Clear()
	fb.DrawText(3, 3, "words", white)
	if err := p.present(v, fb, 40, 11); err != nil {
		t.Fatal(err)
	}
	if d := v.sixelDiff(fb, 40, 11); d != "" {
		t.Error(d)
	}
	if n := sent(t, p, fb, 40, 11); n != 0 || p.holes {
		t.Errorf("wanted the picture forgotten once it is gone, got %d bytes and holes %v", n, p.holes)
	}
}

// A color that starts where another has ended goes on from there, and only one that starts before that goes back.
func TestSixelsOfOneTile(t *testing.T) {
	fb, c := fineFrame(t, 2, 3, 2)
	c.FillRect(0, 0, 2, 12, RGB(255, 0, 0))
	c.FillRect(2, 0, 2, 11, RGB(0, 255, 128))
	c.Set(1, 5, RGB(0, 0, 0))
	c.Compose()
	var out bytes.Buffer
	if err := sixelPresenter().present(&out, fb, 2, 3); err != nil {
		t.Fatal(err)
	}
	want := "\x1b[1;1H\x1bP9;1q\"5;1;20;60#1;2;100;0;0#2;2;0;100;50#3;2;0;0;0" +
		"#1!5~!5^#2!10~$#3!5?!5_" + "-#1!10~#2!10^\x1b\\"
	if !strings.Contains(out.String(), want) {
		t.Errorf("wanted %q in it, got %q", want, out.String())
	}
}

// A screen lower than a tile has no room for a whole one, so there each cell has the picture's mean color.
func TestSixelsOfALowScreen(t *testing.T) {
	for h := 1; h <= 4; h++ {
		fb, _ := patterned(t, 20, 5)
		v, p := newSixelTerm(t, 20, h), sixelPresenter()
		if err := p.present(v, fb, 20, h); err != nil {
			t.Fatal(err)
		}
		if d := v.sixelDiff(fb, 20, h); d != "" {
			t.Errorf("%d rows: %s", h, d)
		}
		if want := h >= 3; len(v.sixels.images) > 0 != want {
			t.Errorf("%d rows: wanted images %v, got %d", h, want, len(v.sixels.images))
		}
	}
}

// Up to 255 colors a tile is exact. More lose their lowest shades, no more than it takes, and no pixel goes.
func TestSixelsOfATileOfManyColors(t *testing.T) {
	for _, n := range []int{1, 254, 255, 256, 384} {
		fb, c := fineFrame(t, 16, 3, 2)
		for i := range c.Width() * c.Height() {
			k := i % n // each another color, also in hundredths
			c.Set(i%c.Width(), i/c.Width(), RGB(uint8(k%16*16), uint8(k/16*10), 0))
		}
		c.Compose()
		v, p := newSixelTerm(t, 16, 3), sixelPresenter()
		if err := p.present(v, fb, 16, 3); err != nil {
			t.Fatal(err)
		}
		if d := v.sixelDiff(fb, 16, 3); d != "" {
			t.Errorf("%d colors: %s", n, d)
		}
		colors := v.sixels.images[0][2]
		if n <= 255 && colors != n || n > 255 && (colors > 255 || colors < 100) {
			t.Errorf("%d colors: got %d of them sent", n, colors)
		}
	}
}

// Run ends at a write that failed, wherever it was cut off, and the shell must not get what is left of an image.
func TestSixelsEndAfterAWriteThatWasCutOff(t *testing.T) {
	fb, _ := patterned(t, 5, 4)
	whole := sent(t, sixelPresenter(), fb, 5, 4)
	for cut := range whole {
		v, p := newSixelTerm(t, 5, 4), sixelPresenter()
		if err := p.present(&cutWriter{to: v, left: cut}, fb, 5, 4); err == nil {
			t.Fatalf("wanted the write to fail after %d of %d bytes", cut, whole)
		}
		v.cut = len(v.pending) > 0
		v.Write([]byte((&terminal{sixels: p.sixels}).exitSequence().String()[:len(endStringSeq)]))
		if v.cut || len(v.pending) > 0 {
			t.Fatalf("cut after %d of %d bytes: wanted the image ended", cut, whole)
		}
	}
}
