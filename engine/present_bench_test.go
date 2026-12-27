package engine

import (
	"io"
	"math"
	"math/rand/v2"
	"testing"
)

// benchEmitters are the ways to send a frame that the benchmarks compare: every cell
// of every frame, and only the cells that changed.
var benchEmitters = []struct {
	name string
	make func() func(w io.Writer, fb *FrameBuffer) error
}{
	{"full", func() func(io.Writer, *FrameBuffer) error {
		p := newPresenter(false, false)
		return func(w io.Writer, fb *FrameBuffer) error { return p.present(w, fb, fb.width, fb.height) }
	}},
	{"changes", func() func(io.Writer, *FrameBuffer) error {
		p := newPresenter(true, false)
		return func(w io.Writer, fb *FrameBuffer) error { return p.present(w, fb, fb.width, fb.height) }
	}},
	{"full 24-bit", func() func(io.Writer, *FrameBuffer) error {
		p := newPresenter(false, true)
		return func(w io.Writer, fb *FrameBuffer) error { return p.present(w, fb, fb.width, fb.height) }
	}},
	{"changes 24-bit", func() func(io.Writer, *FrameBuffer) error {
		p := newPresenter(true, true)
		return func(w io.Writer, fb *FrameBuffer) error { return p.present(w, fb, fb.width, fb.height) }
	}},
}

// benchScene is a made-up but typical sequence of frames: what moves, and how much.
type benchScene struct {
	name string
	w, h int
	draw func(fb *FrameBuffer, i int)
}

func box(fb *FrameBuffer) {
	fb.DrawBox(0, 0, fb.Width(), fb.Height(), Palette(240))
}

var benchScenes = []benchScene{
	{"static 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		box(fb)
		fb.DrawText(2, 1, "nothing moves here", Palette(208))
	}},
	{"ball in a box 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		box(fb)
		x := 1 + int(math.Abs(math.Mod(float64(i)*1.5, 2*77)-77))
		y := 1 + int(math.Abs(math.Mod(float64(i)*0.7, 2*21)-21))
		fb.Set(x, y, Cell{Character: 'o', Foreground: Palette(208)})
		fb.DrawText(1, 22, "fps "+string(rune('0'+i%10))+string(rune('0'+(i/10)%10)), Color{}) // a counter that changes every frame
	}},
	{"5% of the cells change 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		rng := rand.New(rand.NewPCG(7, 7))
		for y := range fb.Height() {
			for x := range fb.Width() {
				c := Cell{Character: rune('a' + (x+y)%26)}
				if x%7 == 0 {
					c.Foreground = Palette(uint8(1 + x%200))
				}
				fb.Set(x, y, c)
			}
		}
		moving := rand.New(rand.NewPCG(uint64(i), 1))
		for range 96 { // 5% of 1920
			fb.Set(moving.IntN(80), moving.IntN(24), Cell{Character: rune('A' + rng.IntN(26)), Foreground: Palette(uint8(1 + moving.IntN(200)))})
		}
	}},
	{"scrolling log 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		for row := range fb.Height() {
			n := i + row
			fb.DrawText(0, row, "line "+string(rune('0'+(n/100)%10))+string(rune('0'+(n/10)%10))+string(rune('0'+n%10))+": the quick brown fox jumps over the lazy dog", Palette(uint8(1+n%7)))
		}
	}},
	{"half-block triangle 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		c := fb.Canvas()
		a := float64(i) * 0.08
		var px, py [3]float64
		for k := range 3 {
			t := a + float64(k)*2*math.Pi/3
			px[k], py[k] = 40+30*math.Cos(t), 24+20*math.Sin(t)
		}
		c.FillTriangle(px[0], py[0], 1, px[1], py[1], 1, px[2], py[2], 1, Palette(208))
		c.Compose()
	}},
	{"shaded RGB triangle 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		c := fb.Canvas()
		a := float64(i) * 0.08
		var px, py [3]float64
		for k := range 3 {
			t := a + float64(k)*2*math.Pi/3
			px[k], py[k] = 40+30*math.Cos(t), 24+20*math.Sin(t)
		}
		// A different brightness for every pixel row, like a lit surface.
		for y := range c.Height() {
			shade := Shade(RGB(255, 128, 0), float64(y)/float64(c.Height()))
			for x := range c.Width() {
				if pointInTriangle(float64(x)+0.5, float64(y)+0.5, px, py) {
					c.Set(x, y, shade)
				}
			}
		}
		c.Compose()
	}},
	{"everything changes 80x24", 80, 24, func(fb *FrameBuffer, i int) {
		rng := rand.New(rand.NewPCG(uint64(i), 3))
		for y := range fb.Height() {
			for x := range fb.Width() {
				fb.Set(x, y, Cell{Character: rune('a' + rng.IntN(26)), Foreground: Palette(uint8(1 + rng.IntN(200))), Background: Palette(uint8(1 + rng.IntN(200)))})
			}
		}
	}},
	{"half-block noise 200x60", 200, 60, func(fb *FrameBuffer, i int) {
		rng := rand.New(rand.NewPCG(uint64(i), 5))
		for y := range fb.Height() {
			for x := range fb.Width() {
				fb.Set(x, y, Cell{Character: '▀', Foreground: Palette(uint8(1 + rng.IntN(200))), Background: Palette(uint8(1 + rng.IntN(200)))})
			}
		}
	}},
}

// BenchmarkFrames reports the time, the allocations and the bytes written per frame
// for each scene and each way of sending it. The frames are made first and then
// cycled, so the one jump from the last back to the first is part of the average.
func BenchmarkFrames(b *testing.B) {
	const frames = 120
	for _, sc := range benchScenes {
		seq := make([]*FrameBuffer, frames)
		for i := range seq {
			fb, err := NewFrameBuffer(sc.w, sc.h)
			if err != nil {
				b.Fatal(err)
			}
			sc.draw(fb, i)
			seq[i] = fb
		}
		for _, em := range benchEmitters {
			b.Run(sc.name+"/"+em.name, func(b *testing.B) {
				emit := em.make()
				var out countingWriter

				b.ReportAllocs()
				n := 0
				for b.Loop() {
					if err := emit(&out, seq[n%frames]); err != nil {
						b.Fatal(err)
					}
					n++
				}
				b.ReportMetric(float64(out.bytes)/float64(n), "bytes/frame")
			})
		}
	}
}

// pointInTriangle reports whether (x, y) is inside the triangle with corners (px[k], py[k]).
func pointInTriangle(x, y float64, px, py [3]float64) bool {
	sign := func(ax, ay, bx, by float64) float64 { return (x-bx)*(ay-by) - (ax-bx)*(y-by) }
	d1, d2, d3 := sign(px[0], py[0], px[1], py[1]), sign(px[1], py[1], px[2], py[2]), sign(px[2], py[2], px[0], py[0])
	neg := d1 < 0 || d2 < 0 || d3 < 0
	pos := d1 > 0 || d2 > 0 || d3 > 0
	return !(neg && pos)
}

// paintTurn draws what a camera that turns in place sees: a checkered floor that fades, and a sky.
func paintTurn(c *Canvas, i int) {
	w, h := c.Width(), c.Height()
	sin, cos := math.Sincos(float64(i) * 0.02)
	for y := range h {
		down := (float64(2*y+1)/float64(h) - 1) * 0.6 // the picture is twice as high as wide to a cell
		for x := range w {
			if down <= 0 {
				c.Set(x, y, RGB(uint8(60+50*down), uint8(90+80*down), uint8(200+90*down)))
				continue
			}
			side, far := (float64(2*x+1)/float64(w)-1)/down, 1/down
			fx, fz := far*sin+side*cos, far*cos-side*sin
			light := 1 / (1 + (far*far+side*side)*0.01) // so that hardly a pixel is as the one next to it
			if (int(math.Floor(fx))+int(math.Floor(fz)))&1 == 0 {
				light *= 0.6
			}
			c.Set(x, y, RGB(uint8(230*light), uint8(200*light), uint8(120*light)))
		}
	}
}

// BenchmarkPictures is a full screen of 160 by 53 cells of 16 by 34 pixels in a terminal that shows pictures, with
// the kitty graphics protocol and as Sixel, at two pixels across a cell, against the same scene in half blocks. The
// scene is drawn first, so only what sends it is timed.
func BenchmarkPictures(b *testing.B) {
	const cols, rows, frames = 160, 53, 60
	still := func(c *Canvas, _ int) { paintTurn(c, 0) }
	for _, sc := range []struct {
		name  string
		paint func(c *Canvas, i int)
	}{
		{"turning", paintTurn},
		{"small part moves", func(c *Canvas, i int) {
			still(c, 0)
			n := c.Detail()
			c.FillCircle(n*(60+i%30), n*60, n*4, RGB(240, 80, 60))
		}},
		{"still", still},
	} {
		for _, way := range []struct {
			name   string
			detail int
			make   func() *presenter
		}{
			{"half blocks", 1, func() *presenter { return newPresenter(true, true) }},
			{"picture", 2, func() *presenter { return picturePresenter(16, 34) }},
			{"Sixel", 2, sixelPresenter},
		} {
			seq := make([]*FrameBuffer, frames)
			for i := range seq {
				fb, err := NewFrameBuffer(cols, rows)
				if err != nil {
					b.Fatal(err)
				}
				c := fb.Canvas()
				c.SetDetail(way.detail)
				sc.paint(c, i)
				c.Compose()
				fb.DrawText(2, 1, "score 1200", RGB(255, 255, 255))
				seq[i] = fb
			}
			b.Run(sc.name+"/"+way.name, func(b *testing.B) {
				p := way.make()
				var out countingWriter
				n := 0
				next := func() {
					// There and back, so that the last frame is next to the first.
					i := n % (2 * frames)
					if i >= frames {
						i = 2*frames - 1 - i
					}
					if err := p.present(&out, seq[i], cols, rows); err != nil {
						b.Fatal(err)
					}
					n++
				}
				for range 2 * frames {
					next() // the buffers grow
				}
				n, out = 0, countingWriter{}
				b.ReportAllocs()
				for b.Loop() {
					next()
				}
				b.ReportMetric(float64(out.bytes)/float64(n), "bytes/frame")
			})
		}
	}
}
