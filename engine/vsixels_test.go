package engine

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// vsixels is what a vterm keeps of the Sixel images it is sent, as Windows Terminal 1.25 does: every cell is 10 by
// 20 pixels, an image goes into the cells it falls on, over the characters, a pixel it leaves out stays, and
// writing a cell or erasing the display takes the pixels out. Like vterm it fails the test on what glonk has no
// reason to send: an image that scrolls the screen, runs past its width or the window, or has a color that was not
// defined, or more than 255.
type vsixels struct {
	// pixels are the screen's, row by row: red, green and blue in hundredths, or 0 where none is.
	pixels []uint32
	images [][3]int // where each image since the last look was, in cells, and how many colors it had
	cells  int      // how many cells were written since then
}

const pixelThere = 1 << 31 // set in every pixel that is there, so that black is not none

func newVsixels(w, h int) *vsixels {
	return &vsixels{pixels: make([]uint32, w*10*h*20)}
}

func (s *vsixels) eraseCell(v *vterm, x, y int) {
	s.cells++
	for row := range 20 {
		clear(s.pixels[((y*20+row)*v.w+x)*10:][:10])
	}
}

// image plays one image, ESC P up to the escape that ends it, without either. After a write that was cut off it can
// end anywhere: a command that is not finished is then dropped, as the terminal does.
func (s *vsixels) image(v *vterm, b []byte) {
	v.t.Helper()
	fail := func(format string, args ...any) {
		v.t.Helper()
		v.t.Fatalf(format+" in %.200q", append(args, b)...)
	}
	if !v.inSync && !v.cut {
		fail("wanted images sent only inside a synchronized update")
	}
	const start = "9;1q" // the shape of a pixel follows, and one that is left out stays as it was
	if !bytes.HasPrefix(b, []byte(start)) {
		if !v.cut {
			fail("wanted an image to start with %q", start)
		}
		return
	}
	left, top := v.x*10, v.y*20
	x, y := 0, 0
	aspect, wide, high := 1, 0, 0
	segment, room := 6, v.h*20-top // the height of the line of sixels, and what is left below it
	var defined [256]bool
	var colors [256]uint32
	now, count := 0, 0

	// flush is what comes at the end of a line and of the image: a line that does not fit scrolls the screen.
	flush := func() {
		if segment > room {
			fail("a line of sixels %d pixels high scrolls the screen, %d from its bottom,", segment, room)
		}
		segment = 6 * aspect
	}
	draw := func(sixel byte, run int) {
		if wide == 0 || x+run > wide || left+x+run > v.w*10 {
			fail("wanted no run past the width of %d, or the window's edge at %d, got one to %d", wide, v.w*10-left, x+run)
		}
		if run < 1 {
			fail("wanted a run of at least one")
		}
		if sixel != 0 && !defined[now] {
			fail("wanted color %d defined before it is used", now)
		}
		for bit := range 6 {
			if sixel>>bit&1 == 0 {
				continue
			}
			for row := y + bit*aspect; row < y+(bit+1)*aspect; row++ {
				if row >= high {
					fail("wanted no pixel past the height of %d", high)
				}
				for col := range run {
					s.pixels[(top+row)*v.w*10+left+x+col] = pixelThere | colors[now]
				}
			}
		}
		x += run
	}

	for i := len(start); i < len(b); {
		command := b[i]
		i++
		from := i
		for i < len(b) && (b[i] >= '0' && b[i] <= '9' || b[i] == ';') {
			i++
		}
		var params []int
		if from < i {
			for _, p := range strings.Split(string(b[from:i]), ";") {
				n, err := strconv.Atoi(p)
				if err != nil && !v.cut {
					fail("wanted a number, got %q", p)
				}
				params = append(params, n)
			}
		}
		if i == len(b) && v.cut && strings.IndexByte("\"#!", command) >= 0 {
			break // its last number may have been cut short
		}
		switch {
		case command == '"' && len(params) == 4:
			if from != len(start)+1 {
				fail("wanted the shape of a pixel first")
			}
			// Never so high that a line of sixels is higher than the window.
			aspect, wide, high = min(max((params[0]+params[1]-1)/params[1], 1), v.h*20/6), params[2], params[3]
			segment = max(segment, 6*aspect)
		case command == '#' && (len(params) == 1 || len(params) == 5):
			if now = params[0]; now < 1 || now > 255 {
				fail("wanted a color from 1 to 255, got %d", now)
			}
			if len(params) == 1 {
				break
			}
			if params[1] != 2 || max(params[2], params[3], params[4]) > 100 {
				fail("wanted a color as red, green and blue in hundredths, got %v", params)
			}
			if defined[now] {
				fail("wanted color %d defined once", now)
			}
			defined[now], colors[now] = true, uint32(params[2]<<16|params[3]<<8|params[4])
			count++
		case command == '!' && len(params) == 1:
			if b[i] < '?' || b[i] > '~' {
				fail("wanted a run to be of sixels")
			}
			draw(b[i]-'?', params[0])
			i++
		case command == '$' && params == nil:
			x = 0
		case command == '-' && params == nil:
			x = 0
			flush()
			y += 6 * aspect
			room -= 6 * aspect
		case command >= '?' && command <= '~' && params == nil:
			draw(command-'?', 1)
		default:
			fail("wanted a command, got %q with %v", command, params)
		}
	}
	flush()
	s.images = append(s.images, [3]int{v.x, v.y, count})
	v.y += y / 20 // the cursor goes down with the lines, and stays in its column
}

// hundredth is v, out of 255, as the nearest hundredth.
func hundredth(v uint8) int { return (int(v)*200 + 255) / 510 }

// sixelDiff is screenDiff for a terminal that shows Sixel images: every cell's character and colors, and every pixel
// over the ones that show the picture, whose colors are exact to a hundredth. Only in a tile of more than 255
// colors can they be less, by what brings those down to 255. It returns the first difference, or "".
func (v *vterm) sixelDiff(fb *FrameBuffer, maxW, maxH int) string {
	v.t.Helper()
	w, h := min(fb.width, max(maxW, 0)), min(fb.height, max(maxH, 0))
	want := make([]int64, v.w*v.h*2*4) // a detail of 2: red, green and blue in hundredths, or -1
	for i := range want {
		want[i] = -1
	}
	cells := underSixels(fb, w, h, func(x, y int, rgb [8]Color) {
		for i, c := range rgb {
			if !c.IsDefault() {
				r, g, b := c.RGB()
				want[(y*4+i/2)*v.w*2+x*2+i%2] = int64(hundredth(r)<<16 | hundredth(g)<<8 | hundredth(b))
			}
		}
	})
	if d := v.screenDiff(&FrameBuffer{width: fb.width, height: fb.height, frame: cells}, maxW, maxH); d != "" {
		return d
	}

	tiles := (v.w + 15) / 16
	loss := make([]int64, tiles*((v.h+2)/3)) // how much of a color each tile may lose
	for i := range loss {
		loss[i] = dropped(want, v.w*2, i%tiles*32, i/tiles*12)
	}
	for y := range v.h * 20 {
		for x := range v.w * 10 {
			got, want := v.sixels.pixels[y*v.w*10+x], want[y/5*v.w*2+x/5]
			if got == 0 && want < 0 {
				continue
			}
			lost := loss[y/60*tiles+x/160]
			bad := got == 0 || want < 0
			for shift := 0; shift < 24 && !bad; shift += 8 {
				less := want>>shift&0xff - int64(got>>shift&0xff)
				bad = less < 0 || less > lost
			}
			if bad {
				return fmt.Sprintf("in cell (%d, %d) at pixel (%d, %d): wanted %06x in hundredths, less %d at most, got %06x", x/10, y/20, x%10, y%20, want, lost, got)
			}
		}
	}
	return ""
}

// underSixels returns the characters that go with a frame's picture on such a terminal, whose top left w by h cells
// it shows, and calls each with the pixels of every cell that shows the picture.
func underSixels(fb *FrameBuffer, w, h int, each func(x, y int, rgb [8]Color)) []Cell {
	cells := make([]Cell, len(fb.frame))
	for i, cell := range fb.frame {
		x, y := i%fb.width, i/fb.width
		cells[i] = cell
		if cell.Background.kind() != colorPicture {
			continue
		}
		r, g, b := cell.Background.RGB()
		cells[i].Background = RGB(r, g, b)
		letter := cell.Character != ' ' && cell.Character != 0 || cell.Attrs.Has(Underline)
		if x >= w || y >= h || h < 3 || letter || !fb.showsPicture(i) {
			continue
		}
		cells[i] = BlankCell
		var rgb [8]Color
		for k := range rgb {
			rgb[k] = fb.picture.pixels[(y*4+k/2)*fb.width*2+x*2+k%2]
		}
		each(x, y, rgb)
	}
	return cells
}

// dropped is how much a color of the tile at pixel (x, y) may lose: nothing for up to 255 colors, and else what the
// fewest low bits come to that, when dropped, leave no more.
func dropped(want []int64, stride, x, y int) int64 {
	for bits := 0; ; bits++ {
		seen := map[int64]bool{}
		for row := y; row < y+12 && row*stride < len(want); row++ {
			for _, c := range want[row*stride+x : row*stride+min(x+32, stride)] {
				if c >= 0 {
					seen[c>>16>>bits<<16|c>>8&0xff>>bits<<8|c&0xff>>bits] = true
				}
			}
		}
		if len(seen) <= 255 {
			return 1<<bits - 1
		}
	}
}

// The model must see what it is there to see.
func TestVsixelsSeesEveryKindOfDifference(t *testing.T) {
	fb, c := fineFrame(t, 20, 7, 2)
	for i := range c.Width() * c.Height() {
		c.Set(i%c.Width(), i/c.Width(), RGB(uint8(i%5*50), uint8(i%7*30), 9))
	}
	c.Set(39, 27, Color{})
	c.Compose()
	fb.Set(3, 3, Cell{Character: 'a', Background: fb.At(3, 3).Background})
	for name, edit := range map[string]func(v *vterm){
		"":                         func(*vterm) {},
		"a pixel":                  func(v *vterm) { v.sixels.pixels[205]++ },
		"a pixel gone":             func(v *vterm) { v.sixels.pixels[205] = 0 },
		"a cell gone":              func(v *vterm) { v.sixels.eraseCell(v, 19, 6) },
		"one over a letter":        func(v *vterm) { v.sixels.pixels[3*20*200+35] = pixelThere },
		"one where there was none": func(v *vterm) { v.sixels.pixels[len(v.sixels.pixels)-1] = pixelThere },
		"a letter":                 func(v *vterm) { v.grid[3*20+3].r = 'b' },
		"what is behind it":        func(v *vterm) { v.grid[3*20+3].st.bg = Color{} },
	} {
		v := newSixelTerm(t, 20, 7)
		if err := sixelPresenter().present(v, fb, 20, 7); err != nil {
			t.Fatal(err)
		}
		edit(v)
		if d := v.sixelDiff(fb, 20, 7); (d != "") != (name != "") {
			t.Errorf("%q: wanted a difference only where one was made, got %q", name, d)
		}
	}
}
