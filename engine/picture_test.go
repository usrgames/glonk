package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// fineFrame is a frame of cols by rows cells whose canvas has n pixels across a cell.
func fineFrame(t *testing.T, cols, rows, n int) (*FrameBuffer, *Canvas) {
	t.Helper()
	fb, c := newTestCanvas(t, cols, rows)
	if got := c.SetDetail(n); got != n {
		t.Fatalf("wanted a detail of %d, got %d", n, got)
	}
	return fb, c
}

func sameImage(t *testing.T, what string, got, want *image.RGBA) {
	t.Helper()
	if got.Rect != want.Rect {
		t.Fatalf("%s: wanted an image of %v, got %v", what, want.Rect, got.Rect)
	}
	for y := range want.Rect.Dy() {
		for x := range want.Rect.Dx() {
			if g, w := got.RGBAAt(x, y), want.RGBAAt(x, y); g != w {
				t.Fatalf("%s: wanted %v at (%d, %d), got %v", what, w, x, y, g)
			}
		}
	}
}

// A frame with n pixels to a cell shows what a frame n times as wide and tall shows with one.
func TestAFineCanvasIsTheCanvasOfABiggerFrame(t *testing.T) {
	rng := rand.New(rand.NewPCG(152, 1))
	for n := 1; n <= maxDetail; n++ {
		for range 50 {
			cols, rows := 1+rng.IntN(7), 1+rng.IntN(5)
			fine, a := fineFrame(t, cols, rows, n)
			big, b := newTestCanvas(t, n*cols, n*rows)
			if a.Width() != b.Width() || a.Height() != b.Height() {
				t.Fatalf("detail %d: wanted a canvas of %d by %d, got %d by %d", n, b.Width(), b.Height(), a.Width(), a.Height())
			}
			for y := range a.Height() {
				for x := range a.Width() {
					if rng.IntN(3) > 0 {
						color := rectColor(rng)
						a.Set(x, y, color)
						b.Set(x, y, color)
					}
				}
			}
			a.Compose()
			b.Compose()
			sameImage(t, "composed", fine.Image(ImageOptions{Scale: n}), big.Image(ImageOptions{Scale: 1}))
		}
	}
}

func TestSetDetail(t *testing.T) {
	fb, c := newTestCanvas(t, 5, 3)
	if got := c.Detail(); got != 1 {
		t.Errorf("wanted a new canvas to have a detail of 1, got %d", got)
	}
	for _, tt := range []struct{ asked, want int }{{2, 2}, {3, 3}, {4, 4}, {5, 4}, {1000, 4}, {1, 1}, {4, 4}, {0, 1}, {-3, 1}} {
		if got := c.SetDetail(tt.asked); got != tt.want || c.Detail() != tt.want {
			t.Fatalf("asked for %d: wanted %d, got %d and Detail %d", tt.asked, tt.want, got, c.Detail())
		}
		if w, h := c.Width(), c.Height(); w != 5*tt.want || h != 6*tt.want {
			t.Errorf("detail %d of 5 by 3 cells: wanted %d by %d pixels, got %d by %d", tt.want, 5*tt.want, 6*tt.want, w, h)
		}
		if c.Set(c.Width()-1, c.Height()-1, gold); c.At(c.Width()-1, c.Height()-1) != gold {
			t.Errorf("detail %d: wanted the last pixel drawn", tt.want)
		}
	}
	if fb.Canvas() != c {
		t.Error("wanted the frame to keep its canvas")
	}
}

// A change of detail empties the canvas, pixels and depths, and the same detail again leaves both.
func TestSetDetailEmptiesTheCanvasOnlyWhenItChanges(t *testing.T) {
	_, c := newTestCanvas(t, 4, 4)
	for from := 1; from <= maxDetail; from++ {
		for to := 1; to <= maxDetail; to++ {
			c.SetDetail(from)
			for i := range c.pixels {
				c.pixels[i], c.depth[i] = gold, 3
			}
			c.SetDetail(to)
			want, z := gold, 3.0
			if from != to {
				want, z = Color{}, math.Inf(1)
			}
			for i := range c.pixels {
				if c.pixels[i] != want || c.depth[i] != z {
					t.Fatalf("from %d to %d: wanted pixel %d %v at %v, got %v at %v", from, to, i, want, z, c.pixels[i], c.depth[i])
				}
			}
		}
	}
}

func TestResizedKeepsTheDetail(t *testing.T) {
	fb, _ := fineFrame(t, 4, 3, 3)
	out, err := fb.resized(6, 2)
	if err != nil {
		t.Fatal(err)
	}
	if c := out.Canvas(); c.Detail() != 3 || c.Width() != 18 || c.Height() != 12 {
		t.Errorf("wanted a detail of 3 and 18 by 12 pixels, got %d and %d by %d", c.Detail(), c.Width(), c.Height())
	}
	for _, finest := range []int{1, 2} {
		fb.finest = finest
		if out, err = fb.resized(6, 2); err != nil {
			t.Fatal(err)
		}
		if got := out.Canvas().SetDetail(maxDetail); got != finest {
			t.Errorf("wanted a frame for an output of at most %d to stay one when it is resized, got a detail of %d", finest, got)
		}
	}
}

// shade is what one place of a frame shows in these tests: a color, or part of the picture.
type shade struct {
	color   Color
	picture bool
}

// modelFrame is what a frame looks like, worked out the plain way: a grid of 12 by 24 places a cell, which
// every detail divides, for the picture, and the cells over it.
type modelFrame struct {
	cols, rows int
	picture    []Color // of cols*12 by rows*24 places
	laid       []bool
	cells      []modelCell
	depth      []float64
}

type modelCell struct {
	character rune
	fg, bg    shade
	reverse   bool
}

const placesAcross = 12

func newModelFrame(cols, rows int) *modelFrame {
	m := &modelFrame{
		cols: cols, rows: rows,
		picture: make([]Color, cols*rows*2*placesAcross*placesAcross),
		laid:    make([]bool, cols*rows),
		cells:   make([]modelCell, cols*rows),
		depth:   make([]float64, cols*rows),
	}
	for i := range m.cells {
		m.cells[i].character, m.depth[i] = ' ', math.Inf(1)
	}
	return m
}

// at is what the frame shows at place (px, py) of cell i: a color, or with fromPicture the picture's.
func (m *modelFrame) at(i, px, py int) (c Color, fromPicture bool) {
	cell := m.cells[i]
	fg, bg := cell.fg, cell.bg
	bg.picture = bg.picture && m.laid[i] && !cell.reverse
	fg.picture = false
	if cell.reverse {
		fg, bg = bg, fg
	}
	shown := bg
	switch cell.character {
	case fullBlock:
		shown = fg
	case upperHalfBlock:
		if py < placesAcross {
			shown = fg
		}
	case lowerHalfBlock:
		if py >= placesAcross {
			shown = fg
		}
	}
	if shown.picture {
		return m.picture[m.place(i, px, py)], true
	}
	return shown.color, false
}

func (m *modelFrame) place(i, px, py int) int {
	return (i/m.cols*2*placesAcross+py)*m.cols*placesAcross + i%m.cols*placesAcross + px
}

// compose puts down the cells of c that the test allows, over what is there or not.
func (m *modelFrame) compose(c *Canvas, touched func(cx, cy int) bool, over bool) {
	n := c.Detail()
	size := placesAcross / n // of a pixel, in places
	any := false
	for i := range m.cells {
		any = any || touched(i%m.cols, i/m.cols)
	}
	if n > 1 && any {
		// The picture has the detail of the last canvas composed: each pixel is the one under its middle.
		was := slices.Clone(m.picture)
		w := m.cols * placesAcross
		for i := range m.picture {
			x, y := i%w, i/w
			m.picture[i] = was[(y/size*size+size/2)*w+x/size*size+size/2]
		}
	}
	for i := range m.cells {
		cx, cy := i%m.cols, i/m.cols
		if !touched(cx, cy) {
			continue
		}
		pixel := func(px, py int) (Color, float64) {
			x, y := cx*n+px/size, cy*2*n+py/size
			return c.At(x, y), c.depth[y*c.Width()+x]
		}
		set, z := false, math.Inf(1)
		var shown [2 * placesAcross * placesAcross]Color
		var fromPicture [len(shown)]bool
		for j := range shown {
			px, py := j%placesAcross, j/placesAcross
			color, depth := pixel(px, py)
			if !color.IsDefault() {
				set, z = true, min(z, depth)
				shown[j] = color
			} else if over {
				shown[j], fromPicture[j] = m.at(i, px, py)
			}
		}
		if !set {
			continue
		}
		m.depth[i] = z
		if n == 1 {
			top, bottom := shade{shown[0], fromPicture[0]}, shade{shown[len(shown)-1], fromPicture[len(shown)-1]}
			m.cells[i] = modelCell{character: upperHalfBlock, fg: top, bg: bottom}
			if top.picture || top.color.IsDefault() {
				m.cells[i] = modelCell{character: lowerHalfBlock, fg: bottom, bg: top}
			}
			continue
		}
		var sum [3]int
		count := 0
		for j, color := range shown {
			m.picture[m.place(i, j%placesAcross, j/placesAcross)] = color
			if !color.IsDefault() {
				r, g, b := color.RGB()
				sum[0], sum[1], sum[2], count = sum[0]+int(r), sum[1]+int(g), sum[2]+int(b), count+1
			}
		}
		mean := func(channel int) uint8 { return uint8((2*sum[channel] + count) / (2 * count)) }
		m.laid[i] = true
		m.cells[i] = modelCell{character: ' ', bg: shade{RGB(mean(0), mean(1), mean(2)), true}}
	}
}

func (m *modelFrame) image() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, m.cols*placesAcross, m.rows*2*placesAcross))
	for i := range m.cells {
		for py := range 2 * placesAcross {
			for px := range placesAcross {
				c, _ := m.at(i, px, py)
				img.SetRGBA(i%m.cols*placesAcross+px, i/m.cols*2*placesAcross+py, exactRGBA(c, color.RGBA{A: 255}))
			}
		}
	}
	return img
}

// Whatever is put down, over whatever is there, at whatever details, and however cells are set over it and
// their backgrounds kept or moved, a frame looks as the plain model of the rules says, and has its depths.
func TestAPictureUnderCellsIsWhatTheModelSays(t *testing.T) {
	rng := rand.New(rand.NewPCG(152, 2))
	for trial := range 3000 {
		cols, rows := 1+rng.IntN(4), 1+rng.IntN(3)
		fb, c := newTestCanvas(t, cols, rows)
		m := newModelFrame(cols, rows)
		what := []string{}
		for range 1 + rng.IntN(8) {
			switch op := rng.IntN(10); {
			case op < 5: // pixels, put down whole or in a rectangle
				n := c.SetDetail(1 + rng.IntN(maxDetail))
				if rng.IntN(3) > 0 {
					c.Clear()
				}
				sparse := 1 + rng.IntN(20)
				for i := range c.pixels {
					if rng.IntN(sparse) == 0 {
						if rng.IntN(2) == 0 {
							c.Set(i%c.Width(), i/c.Width(), rectColor(rng))
						} else {
							c.SetDepth(i%c.Width(), i/c.Width(), float64(1+rng.IntN(9)), rectColor(rng))
						}
					}
				}
				if op < 2 {
					what = append(what, fmt.Sprintf("Compose at %d", n))
					c.Compose()
					m.compose(c, func(int, int) bool { return true }, false)
					break
				}
				x, y := rng.IntN(c.Width()+7)-3, rng.IntN(c.Height()+7)-3
				w, h := rng.IntN(c.Width()+3)-1, rng.IntN(c.Height()+3)-1
				what = append(what, fmt.Sprintf("ComposeRect(%d, %d, %d, %d) at %d", x, y, w, h, n))
				c.ComposeRect(x, y, w, h)
				m.compose(c, func(cx, cy int) bool { // by counting the pixels of the cell that are in it
					for py := cy * 2 * n; py < (cy+1)*2*n; py++ {
						for px := cx * n; px < (cx+1)*n; px++ {
							if px >= x && px < x+w && py >= y && py < y+h {
								return true
							}
						}
					}
					return false
				}, true)
			case op < 9: // a cell, in a color, keeping what is behind it, or with what is behind another
				i, from := rng.IntN(len(fb.frame)), rng.IntN(len(fb.frame))
				cell := Cell{Character: []rune{' ', upperHalfBlock, lowerHalfBlock, fullBlock}[rng.IntN(4)], Foreground: rectColor(rng)}
				is := modelCell{character: cell.Character, fg: shade{color: cell.Foreground}}
				if rng.IntN(4) == 0 { // the picture as the color of a letter is its mean
					cell.Foreground, is.fg = fb.frame[from].Background, m.cells[from].bg
				}
				switch rng.IntN(4) {
				case 0:
					cell.Background, is.bg = fb.frame[i].Background, m.cells[i].bg
				case 1:
					cell.Background, is.bg = fb.frame[from].Background, m.cells[from].bg
				case 2:
					color := rectColor(rng)
					cell.Background, is.bg = color, shade{color: color}
				}
				if rng.IntN(4) == 0 {
					cell.Attrs, is.reverse = Reverse, true
				}
				what = append(what, fmt.Sprintf("cell %d is %+v", i, cell))
				fb.frame[i], m.cells[i] = cell, is
			default:
				what = append(what, "Clear")
				fb.Clear()
				m = newModelFrame(cols, rows)
			}
			sameImage(t, fmt.Sprintf("trial %d, %d by %d cells after %q", trial, cols, rows, what), fb.Image(ImageOptions{Scale: placesAcross, Foreground: RGB(0, 0, 0)}), m.image())
			for i, want := range m.depth {
				if got := fb.depth[i]; got != want {
					t.Fatalf("trial %d after %q: wanted a depth of %v in cell %d, got %v", trial, what, want, i, got)
				}
			}
		}
	}
}

// What is over the picture hides it, keeps it or turns it into its mean, as the cell says.
func TestWhatACellOverThePictureShows(t *testing.T) {
	fine := func(t *testing.T) *FrameBuffer {
		fb, c := fineFrame(t, 1, 1, 2)
		for i, color := range []Color{RGB(10, 0, 0), RGB(20, 0, 0), RGB(30, 0, 0), RGB(40, 0, 0), RGB(50, 0, 0), RGB(60, 0, 0), RGB(70, 0, 0), RGB(84, 0, 0)} {
			c.Set(i%2, i/2, color)
		}
		c.Compose()
		return fb
	}
	const mean = 46 // of the eight, 45.5, rounded
	picture := []uint8{10, 20, 30, 40, 50, 60, 70, 84}
	flat := slices.Repeat([]uint8{mean}, 8)
	halfFlat := []uint8{90, 90, 90, 90, mean, mean, mean, mean}
	red := func(r uint8) Color { return RGB(r, 0, 0) }

	for _, tt := range []struct {
		name string
		draw func(fb *FrameBuffer)
		want []uint8
	}{
		{"nothing", func(fb *FrameBuffer) {}, picture},
		{"a blank that keeps the background", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Character: ' ', Background: fb.At(0, 0).Background}) }, picture},
		{"a half block that keeps the background", func(fb *FrameBuffer) {
			fb.Set(0, 0, Cell{Character: upperHalfBlock, Foreground: red(90), Background: fb.At(0, 0).Background})
		}, []uint8{90, 90, 90, 90, 50, 60, 70, 84}},
		{"a blank in another color", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Character: ' ', Background: red(90)}) }, slices.Repeat([]uint8{90}, 8)},
		{"a blank in the default color", func(fb *FrameBuffer) { fb.Set(0, 0, BlankCell) }, make([]uint8, 8)},
		{"DrawText, which has the default background", func(fb *FrameBuffer) { fb.DrawText(0, 0, " ", red(90)) }, make([]uint8, 8)},
		{"Reverse, of a cell with its own color", func(fb *FrameBuffer) {
			fb.Set(0, 0, Cell{Character: lowerHalfBlock, Foreground: red(90), Background: fb.At(0, 0).Background, Attrs: Reverse})
		}, halfFlat},
		{"Mix by nothing", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Background: Mix(fb.At(0, 0).Background, red(200), 0)}) }, flat},
		{"Mix by half", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Background: Mix(fb.At(0, 0).Background, red(146), 0.5)}) }, slices.Repeat([]uint8{96}, 8)},
		{"Shade by half", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Background: Shade(fb.At(0, 0).Background, 0.5)}) }, slices.Repeat([]uint8{mean / 2}, 8)},
		{"the picture's color for a letter", func(fb *FrameBuffer) { fb.Set(0, 0, Cell{Character: fullBlock, Foreground: fb.At(0, 0).Background}) }, flat},
		{"the canvas cleared and drawn on", func(fb *FrameBuffer) { fb.Canvas().Clear(); fb.Canvas().Set(0, 0, red(200)) }, picture},
		{"the frame cleared", func(fb *FrameBuffer) { fb.Clear() }, make([]uint8, 8)},
		{"the frame cleared, and what was kept of the cell set again", func(fb *FrameBuffer) {
			kept := fb.At(0, 0)
			fb.Clear()
			fb.Set(0, 0, kept)
		}, flat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fb := fine(t)
			tt.draw(fb)
			img := fb.Image(ImageOptions{Scale: 2, Foreground: RGB(0, 0, 0)})
			for i, want := range tt.want {
				if got := img.RGBAAt(i%2, i/2); got != (color.RGBA{want, 0, 0, 255}) {
					t.Errorf("wanted a red of %d in pixel %d, got %v", want, i, got)
				}
			}
		})
	}
}

// A copied cell does not take its pixels along: it shows those of the place it is in, or the mean of its own
// where none were put down.
func TestACopiedCellLeavesItsPixelsBehind(t *testing.T) {
	red, blue := RGB(255, 0, 0), RGB(0, 0, 255)
	fb, c := fineFrame(t, 3, 1, 2)
	c.FillRect(0, 0, 2, 3, red) // three rows of four, so that the pixels are not their mean
	c.FillRect(0, 3, 2, 1, RGB(55, 0, 0))
	c.FillRect(2, 0, 2, 4, blue)
	c.Compose()
	fb.Set(1, 0, fb.At(0, 0))
	fb.Set(2, 0, fb.At(0, 0))

	mean := RGB(205, 0, 0)
	want, plain := fineFrame(t, 3, 1, 2)
	plain.FillRect(0, 0, 2, 3, red)
	plain.FillRect(0, 3, 2, 1, RGB(55, 0, 0))
	plain.FillRect(2, 0, 2, 4, blue)
	plain.FillRect(4, 0, 2, 4, mean)
	plain.Compose()
	sameImage(t, "copied", fb.Image(ImageOptions{Scale: 2}), want.Image(ImageOptions{Scale: 2}))
}

// The color of a cell that shows the picture is equal to itself, to no color a program can make, and not
// to the default.
func TestThePicturesColorEqualsOnlyItself(t *testing.T) {
	fb, c := fineFrame(t, 2, 1, 2)
	c.FillRect(0, 0, 4, 4, RGB(1, 2, 3))
	c.Compose()
	got := fb.At(0, 0).Background
	if got != fb.At(1, 0).Background {
		t.Error("wanted two cells of one color to have equal backgrounds")
	}
	if got.IsDefault() || got == RGB(1, 2, 3) || got == (Color{}) {
		t.Errorf("wanted a color of its own, got %v", got)
	}
	for i := range 256 {
		if got == Palette(uint8(i)) {
			t.Errorf("wanted a color of its own, got palette color %d", i)
		}
	}
	if r, g, b := got.RGB(); r != 1 || g != 2 || b != 3 {
		t.Errorf("wanted the mean, 1, 2, 3, got %d, %d, %d", r, g, b)
	}
	if s := got.String(); s != "picture(#010203)" {
		t.Errorf("wanted the color to say what it is, got %q", s)
	}
}

// Drawn a second time over the first, an empty pixel is empty after Compose and shows the first after
// ComposeRect, of the whole canvas too.
func TestAnEmptyPixelOverThePicture(t *testing.T) {
	for _, over := range []bool{false, true} {
		fb, c := fineFrame(t, 1, 1, 3)
		c.FillRect(0, 0, 3, 6, gold)
		c.Compose()
		c.Clear()
		c.Set(1, 1, white)
		want := color.RGBA{A: 255}
		if over {
			c.ComposeRect(0, 0, 3, 6)
			want = exactRGBA(gold, want)
		} else {
			c.Compose()
		}
		img := fb.Image(ImageOptions{Scale: 3})
		if got := img.RGBAAt(0, 0); got != want {
			t.Errorf("over %v: wanted %v beside the pixel, got %v", over, want, got)
		}
		if got := img.RGBAAt(1, 1); got != exactRGBA(white, want) {
			t.Errorf("over %v: wanted the pixel white, got %v", over, got)
		}
	}
}

// An image's pixel is the picture's pixel under its middle, at a Scale that the detail divides and at one it
// does not.
func TestImageOfAPictureAtAnyScale(t *testing.T) {
	rng := rand.New(rand.NewPCG(152, 3))
	for n := 2; n <= maxDetail; n++ {
		fb, c := fineFrame(t, 3, 2, n)
		for i := range c.pixels {
			c.pixels[i] = RGB(uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(i))
		}
		c.Compose()
		for scale := 1; scale <= 9; scale++ {
			img := fb.Image(ImageOptions{Scale: scale})
			for y := range img.Rect.Dy() {
				for x := range img.Rect.Dx() {
					// The middle, x + 1/2, in the picture's pixels, rounded down.
					px, py := int((float64(x)+0.5)*float64(n)/float64(scale)), int((float64(y)+0.5)*float64(n)/float64(scale))
					if got, want := img.RGBAAt(x, y), exactRGBA(c.At(px, py), color.RGBA{}); got != want {
						t.Fatalf("detail %d at scale %d: wanted %v at (%d, %d), the picture's (%d, %d), got %v", n, scale, want, x, y, px, py, got)
					}
				}
			}
		}
	}
}

// A letter in an image stands on the picture as it stands on a background, as a mark and as a letter.
func TestImageDrawsLettersOverAPicture(t *testing.T) {
	const scale = 12
	back := RGB(1, 2, 3)
	for _, text := range []bool{false, true} {
		fine, c := fineFrame(t, 4, 1, 2)
		c.FillRect(0, 0, 8, 4, back)
		c.Compose()
		plain, _ := newTestCanvas(t, 4, 1)
		for x, r := range []rune("Ag─?") {
			fine.Set(x, 0, Cell{Character: r, Foreground: gold, Background: fine.At(x, 0).Background, Attrs: Bold})
			plain.Set(x, 0, Cell{Character: r, Foreground: gold, Background: back, Attrs: Bold})
		}
		opts := ImageOptions{Scale: scale, Text: text}
		sameImage(t, fmt.Sprint("Text ", text), fine.Image(opts), plain.Image(opts))
	}
}

func TestImageOfAPictureInThePalette(t *testing.T) {
	fb, c := fineFrame(t, 1, 1, 2)
	c.FillRect(0, 0, 2, 4, RGB(250, 3, 3))
	c.Set(0, 0, Palette(21))
	c.Compose()
	img := fb.Image(ImageOptions{Scale: 2, Colors: Colors256, Background: gold})
	if got, want := img.RGBAAt(1, 0), (color.RGBA{255, 0, 0, 255}); got != want {
		t.Errorf("wanted the nearest color of the palette, %v, got %v", want, got)
	}
	if got, want := img.RGBAAt(0, 0), exactRGBA(Palette(21), color.RGBA{}); got != want {
		t.Errorf("wanted the palette color, %v, got %v", want, got)
	}

	// The mean, where a cell cannot show the picture, is one of the palette too, in a frame as in its image.
	c.FillRect(0, 0, 2, 4, RGB(250, 3, 3))
	c.Compose()
	flat, _ := newTestCanvas(t, 1, 1)
	for frame, red := range map[*FrameBuffer]Color{fb: fb.At(0, 0).Background, flat: RGB(250, 3, 3)} {
		frame.Set(0, 0, Cell{Character: 'x', Foreground: gold, Background: red, Attrs: Reverse})
	}
	opts := ImageOptions{Scale: 2, Colors: Colors256}
	sameImage(t, "reversed", fb.Image(opts), flat.Image(opts))
	var got, want bytes.Buffer
	for frame, b := range map[*FrameBuffer]*bytes.Buffer{fb: &got, flat: &want} {
		if err := newPresenter(false, false).present(b, frame, 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	if got.String() != want.String() {
		t.Errorf("wanted the frame %q, got %q", want.String(), got.String())
	}
}

// handedOver is what a page gets of one frame.
type handedOver struct {
	picture       []byte
	width, height int
	frame         string
}

type recorder struct {
	frames []handedOver
	next   handedOver
}

func (r *recorder) picture(rgba []byte, width, height int) {
	r.next = handedOver{picture: slices.Clone(rgba), width: width, height: height}
}

func (r *recorder) Write(p []byte) (int, error) {
	r.next.frame = string(p)
	r.frames, r.next = append(r.frames, r.next), handedOver{}
	return len(p), nil
}

// A headless Run with a Picture hands over a frame's picture before the frame: opaque where Image shows a pixel
// of it, see-through everywhere else, in the colors of Image, with the default background in the frame. A
// frame that shows none has none handed over, whether nothing was put down or all of it is covered.
func TestRunHandsOverThePictureBeforeItsFrame(t *testing.T) {
	const cols, rows = 4, 2
	var details []int
	var images []*image.RGBA
	draws := []func(fb *FrameBuffer, c *Canvas){
		func(fb *FrameBuffer, c *Canvas) { // a hole, a cell with none of it, one covered, a letter on it
			c.FillRect(0, 0, 3*2, 4*2, RGB(9, 90, 200))
			c.Set(1, 0, Color{})
			c.Set(0, 0, Palette(208))
			c.Compose()
			fb.Set(1, 1, Cell{Character: ' ', Background: gold})
			fb.Set(2, 1, Cell{Character: upperHalfBlock, Foreground: white, Background: fb.At(2, 1).Background})
			fb.Set(2, 0, Cell{Character: ' ', Foreground: gold, Background: fb.At(2, 0).Background, Attrs: Reverse})
		},
		func(fb *FrameBuffer, c *Canvas) { fb.DrawText(0, 0, "no", white) },
		func(fb *FrameBuffer, c *Canvas) { // put down, and covered
			c.Set(0, 0, gold)
			c.Compose()
			fb.Set(0, 0, BlankCell)
		},
		func(fb *FrameBuffer, c *Canvas) { c.FillRect(0, 0, 8, 8, white); c.Compose() },
		func(fb *FrameBuffer, c *Canvas) { c.Set(3, 0, white); c.Compose() },
	}
	r := &recorder{}
	n := 0
	err := runHeadless(t, scriptedGame{
		update: func(float64, *Input) error {
			if n == len(draws) {
				return ErrQuit
			}
			return nil
		},
		draw: func(fb *FrameBuffer) {
			c := fb.Canvas()
			details = append(details, c.SetDetail(2))
			draws[n](fb, c)
			images = append(images, fb.Image(ImageOptions{Scale: 2}))
			n++
		},
	}, Config{Width: cols, Height: rows, Colors: ColorsTrue, Input: strings.NewReader(""), Output: r, Picture: r.picture})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(details, []int{2, 2, 2, 2, 2}) || len(r.frames) != len(draws) {
		t.Fatalf("wanted 5 frames at a detail of 2, got %d at %v", len(r.frames), details)
	}

	first := r.frames[0]
	if first.width != 2*cols || first.height != 4*rows || len(first.picture) != 4*first.width*first.height {
		t.Fatalf("wanted a picture of %d by %d, got %d by %d in %d bytes", 2*cols, 4*rows, first.width, first.height, len(first.picture))
	}
	shows := func(x, y int) bool { // the hole, the covered cell, the reversed one, and the column with none
		return x < 6 && (x != 1 || y != 0) && (x/2 != 1 || y/4 != 1) && (x/2 != 2 || y/4 != 0)
	}
	for y := range first.height {
		for x := range first.width {
			got := first.picture[4*(y*first.width+x):][:4]
			want := []byte{0, 0, 0, 0}
			if shows(x, y) {
				under := RGB(9, 90, 200)
				if x == 0 && y == 0 {
					under = Palette(208)
				}
				red, green, blue := under.RGB()
				want = []byte{red, green, blue, 255}
				if covered := x/2 == 2 && y/4 == 1 && y%4 < 2; !covered && images[0].RGBAAt(x, y) != (color.RGBA{red, green, blue, 255}) {
					t.Errorf("wanted Image to show %v at (%d, %d), got %v", want, x, y, images[0].RGBAAt(x, y))
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("wanted %v handed over at (%d, %d), got %v", want, x, y, got)
			}
		}
	}
	// The cells over it say the default background, the reversed one its mean, exactly.
	plain, _ := newTestCanvas(t, cols, rows)
	plain.Set(1, 1, Cell{Character: ' ', Background: gold})
	plain.Set(2, 1, Cell{Character: upperHalfBlock, Foreground: white})
	plain.Set(2, 0, Cell{Character: ' ', Foreground: gold, Background: RGB(9, 90, 200), Attrs: Reverse})
	var want bytes.Buffer
	if err := newPresenter(false, true).present(&want, plain, cols, rows); err != nil {
		t.Fatal(err)
	}
	if first.frame != want.String() {
		t.Errorf("wanted the frame\n%q\ngot\n%q", want.String(), first.frame)
	}

	for i, name := range map[int]string{1: "with nothing put down", 2: "with all of it covered"} {
		if r.frames[i].picture != nil {
			t.Errorf("wanted no picture for a frame %s", name)
		}
	}
	if got := r.frames[3].picture; len(got) != 256 || slices.ContainsFunc(got, func(b byte) bool { return b != 255 }) {
		t.Errorf("wanted the fourth frame's picture all white, got %v", got)
	}
	if got, want := r.frames[4].picture, make([]byte, 256); !slices.Equal(got[12:16], []byte{255, 255, 255, 255}) || !slices.Equal(got[16:], want[16:]) || !slices.Equal(got[:12], want[:12]) {
		t.Errorf("wanted one white pixel after a frame full of them, got %v", got)
	}
}

// Without a Picture a canvas in a Run has two pixels to a cell, whatever is asked, on a terminal as headless.
func TestRunWithoutAPictureHasADetailOfOne(t *testing.T) {
	got := 0
	err := runHeadless(t, scriptedGame{
		update: func(float64, *Input) error {
			if got > 0 {
				return ErrQuit
			}
			return nil
		},
		draw: func(fb *FrameBuffer) { got = fb.Canvas().SetDetail(4) },
	}, Config{Input: strings.NewReader(""), Output: io.Discard})
	if err != nil || got != 1 {
		t.Errorf("wanted a detail of 1, got %d (%v)", got, err)
	}
}
