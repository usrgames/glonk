package engine

import (
	"encoding/binary"
	"math"
	"slices"
)

// maxDetail is the most pixels a cell can be across.
const maxDetail = 4

// picture is the layer of a frame under its cells, for a Canvas whose pixels are finer than characters
// can show. A cell shows its part of it while the cell's Background is the picture's, which Compose
// makes it: a letter that keeps the Background stands on the picture, and a cell set over it hides it.
type picture struct {
	detail int     // pixels to a cell across, and twice as many down
	pixels []Color // row by row; empty where a cell was put down with a pixel empty
	laid   []bool  // the cells that were put down since the frame was cleared
}

// colorSum adds up the pixels of a cell for their mean.
type colorSum struct {
	redBlue, green uint32 // red above the low 16 bits and blue in them, which 32 pixels of 255 do not fill
	count          uint32
}

func (s *colorSum) add(c Color) {
	rgb := c.exact()
	s.redBlue += rgb & 0xff00ff
	s.green += rgb >> 8 & 0xff
	s.count++
}

// picture is the color of a cell's Background that shows the picture there. Like every Color it says what
// its red, green and blue are, the mean of the pixels, so what is mixed or shaded from it is one flat color.
func (s *colorSum) picture() Color {
	mean := func(sum uint32) uint32 { return (sum + s.count/2) / s.count }
	r, g, b := mean(s.redBlue>>16), mean(s.green), mean(s.redBlue&0xffff)
	return Color{bits: uint32(colorPicture)<<24 | r<<16 | g<<8 | b}
}

// exact is the red, green and blue of a color that is not the default, as RGB gives them, in one word.
func (c Color) exact() uint32 {
	if c.kind() == colorPalette {
		p := &paletteRGB[uint8(c.bits)] // and not RGB(c.RGB()), which is too much to inline in the loops
		return uint32(p[0]<<16 | p[1]<<8 | p[2])
	}
	return c.bits & 0xffffff
}

// flat is c for a place that cannot show the picture: the exact color of a picture's, and c for any other.
func (c Color) flat() Color {
	if c.kind() == colorPicture {
		c.bits = c.bits&0xffffff | uint32(colorRGB)<<24
	}
	return c
}

// showsPicture reports whether the cell at index i shows its part of the picture behind its character.
// Reverse swaps the cell's two colors, and a letter cannot be drawn in a picture. A cell that was given
// the Background of another, where nothing was put down, has no picture to show.
func (fb *FrameBuffer) showsPicture(i int) bool {
	c := &fb.frame[i]
	return c.Background.kind() == colorPicture && !c.Attrs.Has(Reverse) && fb.picture != nil && fb.picture.laid[i]
}

// halves is cellHalves for the cell at index i, where a half is of the picture's color only if it shows it.
func (fb *FrameBuffer) halves(i int) (top, bottom Color) {
	cell := fb.frame[i]
	cell.Foreground = cell.Foreground.flat()
	if !fb.showsPicture(i) {
		cell.Background = cell.Background.flat()
	}
	return cellHalves(cell)
}

// pictureAt returns the frame's picture with that many pixels to a cell. One that was put down at
// another detail is made again at this one, each pixel from the one that is there.
func (fb *FrameBuffer) pictureAt(detail int) *picture {
	if fb.picture == nil {
		fb.picture = &picture{laid: make([]bool, len(fb.frame))}
	}
	p := fb.picture
	if p.detail != detail {
		was, w := *p, fb.width*detail
		p.detail, p.pixels = detail, make([]Color, w*2*fb.height*detail)
		for i := range p.pixels {
			if was.detail > 0 {
				x, y := nearestPixel(i%w, detail, was.detail), nearestPixel(i/w, detail, was.detail)
				p.pixels[i] = was.pixels[y*fb.width*was.detail+x]
			}
		}
	}
	return p
}

// nearestPixel is the pixel under the middle of pixel x, where from pixels of x's grid are as wide as to
// of the other's.
func nearestPixel(x, from, to int) int {
	return (2*x + 1) * to / (2 * from)
}

// composeFine is Compose, and with over ComposeRect, for a detail above 1: it puts the cells from column
// x0 up to x1 and row y0 up to y1 that have a pixel set into the frame's picture. An empty pixel of such
// a cell stays empty, or with over is what the cell showed in its place.
func (c *Canvas) composeFine(x0, y0, x1, y1 int, over bool) {
	fb, n, w := c.fb, c.detail, c.width
	p := fb.pictureAt(n)
	pixels := c.pixels // and two more as long, so that a loop checks an index once
	depths, shown := c.depth[:len(pixels)], p.pixels[:len(pixels)]
	for row := y0; row < y1; row++ {
		for x := x0; x < x1; x++ {
			first := row*2*n*w + x*n
			end := first + 2*n*w
			z := math.Inf(1)
			var sum colorSum
			for at := first; at < end; at += w {
				for i := at; i < at+n; i++ {
					px := pixels[i]
					if px.IsDefault() {
						continue
					}
					shown[i] = px
					sum.add(px)
					// Not min, which is a slow call in a web page.
					if depths[i] < z {
						z = depths[i]
					}
				}
			}
			if sum.count == 0 {
				continue
			}
			cell := row*fb.width + x
			if sum.count < uint32(2*n*n) {
				var top, bottom Color
				if over {
					top, bottom = fb.halves(cell)
				}
				for at := first; at < end; at += w {
					under := top
					if at >= first+n*w {
						under = bottom
					}
					for i := at; i < at+n; i++ {
						if !pixels[i].IsDefault() {
							continue
						}
						if under.kind() != colorPicture {
							shown[i] = under
						}
						if !shown[i].IsDefault() {
							sum.add(shown[i])
						}
					}
				}
			}
			fb.frame[cell] = Cell{Character: ' ', Background: sum.picture()}
			fb.depth[cell] = z
			p.laid[cell] = true
		}
	}
}

// pictureRGBA returns the frame's picture as four bytes a pixel, row by row, in buf where it has the room,
// with an alpha of 0 where no picture shows. shown is false, and rgba is buf, where no cell shows any.
func (fb *FrameBuffer) pictureRGBA(buf []byte) (rgba []byte, shown bool) {
	p := fb.picture
	if p == nil {
		return buf, false
	}
	n := p.detail
	w := fb.width * n
	for cell := range fb.frame {
		if !fb.showsPicture(cell) {
			continue
		}
		if !shown {
			shown = true
			buf = slices.Grow(buf[:0], 4*len(p.pixels))[:4*len(p.pixels)]
			clear(buf)
		}
		first := cell/fb.width*2*n*w + cell%fb.width*n
		for at := first; at < first+2*n*w; at += w {
			for i := at; i < at+n; i++ {
				px := p.pixels[i]
				if px.IsDefault() {
					continue
				}
				rgb := px.exact()
				// One store of four bytes, which is a quarter of the time of four.
				binary.LittleEndian.PutUint32(buf[4*i:], rgb>>16&0xff|rgb&0xff00|rgb&0xff<<16|0xff<<24)
			}
		}
	}
	return buf, shown
}

// cellsOverPicture returns the frame's cells, in cells where it has the room, as an output that shows the
// picture is sent them: with the default background where the picture shows.
func (fb *FrameBuffer) cellsOverPicture(cells []Cell) []Cell {
	cells = append(cells[:0], fb.frame...)
	for i := range cells {
		if fb.showsPicture(i) {
			cells[i].Background = Color{}
		}
	}
	return cells
}
