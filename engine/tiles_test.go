package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// picturePresenter is the presenter of a terminal that shows pictures, whose cells are w by h pixels.
func picturePresenter(w, h int) *presenter {
	p := newPresenter(true, true)
	p.tiles = &tiles{cellW: w, cellH: h}
	return p
}

// repaint draws a random frame over fb: cells, a canvas of some detail over part of them, and cells over that,
// some of which let it be seen.
func repaint(rng *rand.Rand, fb *FrameBuffer) {
	fb.Clear()
	for range rng.IntN(fb.width * fb.height) {
		fb.Set(rng.IntN(fb.width), rng.IntN(fb.height), randomCell(rng))
	}
	n := 1 + rng.IntN(maxDetail)
	if rng.IntN(6) > 0 {
		c := fb.Canvas()
		c.SetDetail(n)
		c.Clear()
		ink := func() Color {
			return []Color{{}, Palette(uint8(rng.IntN(256))), RGB(uint8(rng.IntN(256)), 7, 7), gold}[rng.IntN(4)]
		}
		w, h := c.Width(), c.Height()
		if rng.IntN(2) == 0 {
			c.FillRect(0, 0, w, h, gold) // most tiles whole, and many of one color
		}
		for range rng.IntN(6) {
			c.FillRect(rng.IntN(w), rng.IntN(h), 1+rng.IntN(w), 1+rng.IntN(h), ink())
		}
		for range rng.IntN(w * h) {
			c.Set(rng.IntN(w), rng.IntN(h), ink())
		}
		c.Compose()
	}
	touchUp(rng, fb, rng.IntN(12))
}

// touchUp changes n cells of a frame: some keep the picture behind them.
func touchUp(rng *rand.Rand, fb *FrameBuffer, n int) {
	for range n {
		x, y := rng.IntN(fb.width), rng.IntN(fb.height)
		cell := randomCell(rng)
		if rng.IntN(2) == 0 {
			cell.Background = fb.At(x, y).Background
		}
		fb.Set(x, y, cell)
	}
}

// pictureSizes are sizes of a cell: some that 1 to 4 pixels go into evenly and more that they do not.
var pictureSizes = [][2]int{{16, 34}, {17, 36}, {15, 33}, {20, 42}, {8, 16}, {7, 15}, {4, 8}, {5, 9}}

// Whatever changes between two frames, the terminal must show the second to the pixel: its characters, its
// picture behind them at the size of the screen, and nothing of the one before.
func TestTilesTheTerminalAlwaysShowsThePicture(t *testing.T) {
	rounds := 30
	if testing.Short() {
		rounds = 10
	}
	for seed := range rounds {
		rng := rand.New(rand.NewPCG(uint64(seed), 11))
		w, h := 1+rng.IntN(40), 1+rng.IntN(20)
		size := pictureSizes[rng.IntN(len(pictureSizes))]
		v := newVterm(t, 40, 20)
		v.trueColor = true
		v.pictures = newVpictures(size[0], size[1])
		v.pictures.erased = seed%2 == 0
		p := picturePresenter(size[0], size[1])
		fb, err := NewFrameBuffer(w, h)
		if err != nil {
			t.Fatal(err)
		}
		maxW, maxH := 40, 20
		what := ""
		for step := range 14 {
			switch what = []string{"repaint", "touch", "touch", "nothing", "resize", "clip", "invalidate", "zoom", "cut", "canvas"}[rng.IntN(10)]; what {
			case "repaint":
				repaint(rng, fb)
			case "touch":
				touchUp(rng, fb, 1+rng.IntN(4))
			case "canvas":
				c := fb.Canvas()
				c.Clear()
				c.Set(rng.IntN(c.Width()), rng.IntN(c.Height()), gold)
				c.Compose()
			case "resize":
				if fb, err = fb.resized(1+rng.IntN(40), 1+rng.IntN(20)); err != nil {
					t.Fatal(err)
				}
				repaint(rng, fb)
			case "clip": // a frame of a fixed size, larger than the window
				maxW, maxH = 1+rng.IntN(40), 1+rng.IntN(20)
			case "invalidate":
				v.eraseAll() // something else had the screen
				p.invalidate()
			case "zoom":
				size = pictureSizes[rng.IntN(len(pictureSizes))]
				p.tiles.cellW, p.tiles.cellH = size[0], size[1]
				v.pictures.cellW, v.pictures.cellH = size[0], size[1]
			case "cut":
				repaint(rng, fb)
				failed := &cutWriter{to: v, left: rng.IntN(4000)}
				if err := p.present(failed, fb, maxW, maxH); err == nil {
					break // it was all sent
				}
				v.cut, v.inSync = len(v.pending) > 0, false
			}
			before := len(v.pictures.images)
			if err := p.present(v, fb, maxW, maxH); err != nil {
				t.Fatal(err)
			}
			if d := v.pictureDiff(fb, maxW, maxH); d != "" {
				t.Fatalf("seed %d, step %d, after %s, %d by %d cells of %v in %d by %d: %s", seed, step, what, fb.width, fb.height, size, maxW, maxH, d)
			}
			if most := 3*3 + 1; len(v.pictures.images) > most {
				t.Fatalf("wanted at most an image for each tile, %d, got %d after %d", most, len(v.pictures.images), before)
			}
		}

		// The screen as it is drawn again shows the same.
		if n := sent(t, p, fb, maxW, maxH); n != 0 {
			t.Fatalf("seed %d: wanted nothing sent for the same frame, got %d bytes", seed, n)
		}
		// And the end takes all of it away, and only it.
		tty := &terminal{tiles: p.tiles}
		out := tty.exitSequence().String()
		if end := strings.LastIndex(out, endStringSeq); end >= 0 {
			v.Write([]byte(out[:end+len(endStringSeq)]))
		}
		if len(v.pictures.images) != 1 {
			t.Fatalf("seed %d: wanted only the other program's image left at the end, got %d", seed, len(v.pictures.images))
		}
	}
}

// cutWriter lets left bytes through to another writer and then fails.
type cutWriter struct {
	to   io.Writer
	left int
}

func (c *cutWriter) Write(b []byte) (int, error) {
	n := min(len(b), c.left)
	c.left -= n
	c.to.Write(b[:n])
	if n < len(b) {
		return n, errors.New("cut off")
	}
	return n, nil
}

// sent is how many bytes a frame costs.
func sent(t *testing.T, p *presenter, fb *FrameBuffer, w, h int) int {
	t.Helper()
	var out countingWriter
	if err := p.present(&out, fb, w, h); err != nil {
		t.Fatal(err)
	}
	if out.bytes != p.bytes {
		t.Errorf("wanted the presenter to count %d bytes, got %d", out.bytes, p.bytes)
	}
	return out.bytes
}

// numbers lists the images that a sequence sends and deletes.
func numbers(out string) (sent, deleted []int) {
	for _, part := range strings.Split(out, graphicsSeq)[1:] {
		head, _, _ := strings.Cut(strings.TrimSuffix(part, endStringSeq), ";")
		_, after, ok := strings.Cut(head, "i=")
		if !ok {
			continue
		}
		digits, _, _ := strings.Cut(after, ",")
		digits, _, _ = strings.Cut(digits, endStringSeq)
		n, _ := strconv.Atoi(digits)
		if strings.HasPrefix(head, "a=d") {
			deleted = append(deleted, n-firstImage)
		} else {
			sent = append(sent, n-firstImage)
		}
	}
	return sent, deleted
}

// Only the tiles that a change touches go again, a tile that comes to show nothing is deleted, and a picture
// that goes away takes every image with it.
func TestTilesSendsOnlyWhatChanged(t *testing.T) {
	fb, c := fineFrame(t, 40, 20, 2) // 3 by 3 tiles
	c.FillRect(0, 0, c.Width(), c.Height(), gold)
	c.Compose()
	p := picturePresenter(16, 34)
	play := func(name, wantSent, wantDeleted string) {
		t.Helper()
		var out bytes.Buffer
		if err := p.present(&out, fb, 40, 20); err != nil {
			t.Fatal(err)
		}
		sent, deleted := numbers(out.String())
		if fmt.Sprint(sent) != wantSent || fmt.Sprint(deleted) != wantDeleted {
			t.Errorf("%s: wanted %s sent and %s deleted, got %v and %v", name, wantSent, wantDeleted, sent, deleted)
		}
		if strings.Count(out.String(), syncBeginSeq) > 1 || out.Len() > 0 && !strings.HasPrefix(out.String(), syncBeginSeq) {
			t.Errorf("%s: wanted all of it in one synchronized update", name)
		}
	}
	play("first", "[0 1 2 3 4 5 6 7 8]", "[]")
	play("the same", "[]", "[]")

	c.Set(16*2, 8*4, RGB(1, 2, 3)) // the first pixel of the middle tile
	c.Compose()
	play("a pixel", "[4]", "[4]")

	c.Set(16*2-1, 8*4-1, RGB(1, 2, 3)) // and the last of the one before it
	c.Compose()
	play("another", "[0]", "[0]")

	fb.Set(0, 0, Cell{Character: 'a', Background: fb.At(0, 0).Background})
	play("a letter over it", "[]", "[]")

	for x := 32; x < 40; x++ {
		for y := 16; y < 20; y++ {
			fb.Set(x, y, BlankCell)
		}
	}
	play("a tile covered", "[]", "[8]")

	fb.Set(39, 0, BlankCell)
	play("a cell covered", "[2]", "[2]")

	fb.Clear()
	play("no picture", "[]", "[0 1 2 3 4 5 6 7]")
	play("still none", "[]", "[]")

	c.Clear()
	c.Set(0, 0, gold)
	c.Compose()
	play("a picture again", "[0]", "[]")
	p.invalidate()
	play("drawn again", "[0]", "[0]")

	c.Set(1, 0, gold)
	c.Compose()
	if err := p.present(&cutWriter{to: io.Discard, left: 40}, fb, 40, 20); err == nil {
		t.Fatal("wanted the write to fail")
	}
	if err := p.present(io.Discard, fb, 40, 20); err != nil {
		t.Fatal(err)
	}
	c.Set(2, 0, gold)
	c.Compose()
	play("after a failed write and a good one", "[0]", "[0]")
}

// A tile that is of one color goes as one pixel, and only one with a part that is no picture goes with an alpha.
func TestTilesSendNoMoreThanATileNeeds(t *testing.T) {
	fb, c := fineFrame(t, 48, 8, 2)
	c.FillRect(0, 0, c.Width(), c.Height(), gold)
	c.Set(32, 0, white)   // the second has two colors
	c.Set(64, 0, Color{}) // the third has a hole
	c.Compose()
	var out bytes.Buffer
	if err := picturePresenter(10, 20).present(&out, fb, 48, 8); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{",f=24,s=1,v=1,", ",f=24,s=160,v=160,", ",f=32,s=160,v=160,"} {
		if want += fmt.Sprintf("c=16,r=8,i=%d,", firstImage+i); !strings.Contains(out.String(), want) {
			t.Errorf("wanted tile %d sent with %s, got %.300q", i, want, out.String())
		}
	}
}

// Run ends at a write that failed, wherever it was cut off, and the images that arrived must still go.
func TestTilesGoAfterAWriteThatWasCutOff(t *testing.T) {
	fb, c := fineFrame(t, 20, 9, 2)
	for i := range c.Width() * c.Height() {
		c.Set(i%c.Width(), i/c.Width(), RGB(uint8(i), uint8(i/256), 9))
	}
	c.Compose()
	fb.DrawText(1, 1, "words", white)
	whole := sent(t, picturePresenter(5, 9), fb, 20, 9)
	for cut := 0; cut < whole; cut += 7 {
		v := newVterm(t, 20, 9)
		v.trueColor, v.pictures = true, newVpictures(5, 9)
		p := picturePresenter(5, 9)
		if err := p.present(&cutWriter{to: v, left: cut}, fb, 20, 9); err == nil {
			t.Fatalf("wanted the write to fail after %d of %d bytes", cut, whole)
		}
		v.cut = len(v.pending) > 0
		out := (&terminal{tiles: p.tiles}).exitSequence().String()
		v.Write([]byte(out[:strings.LastIndex(out, endStringSeq)+len(endStringSeq)]))
		if len(v.pictures.images) != 1 || v.pictures.loading != nil || v.cut || len(v.pending) > 0 {
			t.Fatalf("cut after %d of %d bytes: wanted no image of ours left, whole or begun, got %d", cut, whole, len(v.pictures.images)-1)
		}
	}
}

// The blocks that a cell's pixels are drawn as fill it whatever its size, none of them more than a pixel of the
// screen larger than another, and are sharp: what is sent is what is shown. So is a tile of one color.
func TestTilesDrawEveryPixelAsABlock(t *testing.T) {
	for _, size := range pictureSizes {
		for n := 2; n <= maxDetail; n++ {
			fb, c := fineFrame(t, 1, 1, n)
			for i := range c.Width() * c.Height() {
				c.Set(i%c.Width(), i/c.Width(), RGB(uint8(1+i), 0, 0))
			}
			c.Compose()
			v := newVterm(t, 1, 1)
			v.pictures = newVpictures(size[0], size[1])
			p := picturePresenter(size[0], size[1])
			if err := p.present(v, fb, 1, 1); err != nil {
				t.Fatal(err)
			}
			got, soft := v.pictures.screen(t, 1, 1)
			if soft != "" {
				t.Errorf("%v at a detail of %d: %s", size, n, soft)
			}
			count := map[uint32]int{}
			for _, px := range got {
				count[px&0xff]++
			}
			least, most := (size[0]/n)*(size[1]/(2*n)), ((size[0]+n-1)/n)*((size[1]+2*n-1)/(2*n))
			for i := range 2 * n * n {
				if k := count[uint32(1+i)]; k < least || k > most {
					t.Errorf("%v at a detail of %d: wanted pixel %d on %d to %d of the screen's, got %d", size, n, i, least, most, k)
				}
			}
		}
	}
}

// Without the size of a cell the picture is drawn for one of 16 by 32, and a cell too large to draw whole or too
// small for the pixels in it is stretched by the terminal: all of it still shows.
func TestTilesWithoutAGoodCellSize(t *testing.T) {
	for _, tt := range []struct{ cellW, cellH, w, h int }{
		{0, 0, 16, 32}, {0, 20, 16, 32}, {20, 0, 16, 32}, {200, 300, 64, 128}, {2, 3, 4, 8},
	} {
		fb, c := fineFrame(t, 1, 1, 4)
		c.Set(0, 0, gold)
		c.Compose()
		v := newVterm(t, 1, 1)
		v.pictures = newVpictures(9, 9)
		if err := picturePresenter(tt.cellW, tt.cellH).present(v, fb, 1, 1); err != nil {
			t.Fatal(err)
		}
		if img := v.pictures.images[firstImage]; img.w != tt.w || img.h != tt.h || img.cols != 1 || img.rows != 1 {
			t.Errorf("cells of %d by %d: wanted a cell drawn as %d by %d pixels, got %+v", tt.cellW, tt.cellH, tt.w, tt.h, img)
		}
	}
}

// A window of more pixels than a terminal takes in within a frame has its cells drawn at half the size, or half of
// that, and never cut short.
func TestTilesOfAVeryLargeWindow(t *testing.T) {
	for _, tt := range []struct{ cols, rows, cellW, cellH, w, h int }{
		{40, 25, 64, 128, 64, 128}, {40, 26, 64, 128, 32, 64}, {40, 27, 63, 127, 32, 64}, {80, 60, 64, 128, 16, 32},
	} {
		fb, c := fineFrame(t, tt.cols, tt.rows, 2)
		c.Set(0, 0, gold)
		c.Compose()
		v := newVterm(t, tt.cols, tt.rows)
		v.pictures = newVpictures(1, 1)
		if err := picturePresenter(tt.cellW, tt.cellH).present(v, fb, tt.cols, tt.rows); err != nil {
			t.Fatal(err)
		}
		if img := v.pictures.images[firstImage]; img.w != tileCols*tt.w || img.h != tileRows*tt.h {
			t.Errorf("%d by %d cells of %d by %d: wanted each drawn as %d by %d, got a tile of %d by %d",
				tt.cols, tt.rows, tt.cellW, tt.cellH, tt.w, tt.h, img.w, img.h)
		}
	}
}

// A terminal that shows pictures gets, for a frame without one, the bytes any other does.
func TestDrawnCell(t *testing.T) {
	for _, tt := range []struct{ w, h, cells, wantW, wantH int }{
		{16, 34, 160 * 53, 16, 34},
		{16, 32, maxPixels / (16 * 32), 16, 32}, // as much as is drawn in full
		{16, 32, maxPixels/(16*32) + 1, 8, 16},  // and a cell more
		{17, 35, maxPixels / (8 * 8), 5, 9},     // halves are rounded up
		{10000, 10000, 1, maxCellW, maxCellH},   // no terminal has these
		{16, 32, maxPixels + 1, 1, 1},           // more cells than pixels to draw: it has to come to an end
	} {
		if w, h := drawnCell(tt.w, tt.h, tt.cells); w != tt.wantW || h != tt.wantH {
			t.Errorf("a cell of %d by %d, %d of them: wanted it drawn at %d by %d, got %d by %d", tt.w, tt.h, tt.cells, tt.wantW, tt.wantH, w, h)
		}
	}
}

func TestTilesOfAFrameWithoutAPictureChangeNothing(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 5))
	fb := randomFrame(t, rng, 30, 12)
	with, sixel, without := picturePresenter(8, 16), sixelPresenter(), newPresenter(true, true)
	for step := range 60 {
		change(rng, fb, rng.IntN(9))
		c := fb.Canvas()
		c.Clear()
		c.Set(rng.IntN(30), rng.IntN(24), gold) // a canvas of a detail of 1 is characters
		c.Compose()
		if step%9 == 0 {
			with.invalidate()
			sixel.invalidate()
			without.invalidate()
		}
		var a, b, s bytes.Buffer
		if err := errors.Join(with.present(&a, fb, 28, 12), sixel.present(&s, fb, 28, 12), without.present(&b, fb, 28, 12)); err != nil {
			t.Fatal(err)
		}
		if a.String() != b.String() || s.String() != b.String() {
			t.Fatalf("step %d: wanted %q, got %q, and %q with Sixel", step, b.String(), a.String(), s.String())
		}
	}
	if got, want := (&terminal{tiles: with.tiles}).exitSequence().String(), (&terminal{}).exitSequence().String(); got != want {
		t.Errorf("wanted the exit sequence %q, got %q", want, got)
	}
}

func TestTilesStopAllocating(t *testing.T) {
	for name, p := range map[string]*presenter{"the kitty graphics protocol": picturePresenter(16, 34), "Sixel": sixelPresenter()} {
		fb, c := fineFrame(t, 60, 20, 2)
		i := 0
		draw := func() {
			i++
			fb.Clear()
			c.Clear()
			c.FillRect(0, 0, c.Width(), c.Height(), RGB(9, 9, 90))
			c.FillRect(i%7, i%5, 40+i%7, 30, gold)
			for k := range 300 {
				c.Set(k*7%c.Width(), (k*13+i%7)%c.Height(), RGB(uint8(k), uint8(i%7), 9))
			}
			c.Compose()
			if err := p.present(io.Discard, fb, 60, 20); err != nil {
				t.Fatal(err)
			}
		}
		for range 40 {
			draw()
		}
		if n := testing.AllocsPerRun(50, draw); n != 0 {
			t.Errorf("%s: wanted no allocations once the buffers have grown, got %v a frame", name, n)
		}
	}
}
