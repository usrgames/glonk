package engine

import (
	"encoding/binary"
	"slices"
	"strconv"
)

// Windows Terminal takes a cell to be this many pixels in a Sixel picture, whatever its font is, and stretches
// the picture to the cells it has.
const sixelCellW, sixelCellH = 10, 20

// sixelDetail is the most pixels a cell can be across in one. They are blocks of 5 by 5 of the terminal's, 4 to a
// cell down, and 3 or 4 across would not divide it.
const (
	sixelDetail = 2
	sixelBlock  = sixelCellW / sixelDetail
)

// The picture is sent in tiles of this many cells, each an image of its own with up to 255 colors, so that only
// the ones that changed go again. A line of sixels is 6 pixels high, so 3 cells are the fewest that whole lines
// fill, two of them.
const (
	sixelCols, sixelRows = 16, 3
	sixelWide            = sixelCols * sixelDetail
	sixelHigh            = sixelRows * 2 * sixelDetail
	sixelLine            = 6
)

// sixels is the picture of a terminal that shows Sixel images, which is Windows Terminal. A nil one is a terminal
// that shows none.
//
// An image is not a thing of its own there, as one of tiles is: its pixels go into the cells they fall on, over
// the characters. Writing a cell takes the pixels out of it, erasing the display takes them all, a pixel that an
// image leaves out stays as it was, and an image that would pass the bottom of the screen scrolls it. So the
// cells go first and the picture after them, a cell that has to lose a pixel is written again, and a letter gets
// the picture's mean color behind it in place of the picture.
type sixels struct {
	sent   []byte // the picture the terminal has, as pictureRGBA gives it, and empty where it has none
	next   []byte // room for the next
	stride int    // bytes to a row of sent
	dirty  []bool // the tiles to send, row by row

	// Of the tile that is put together: its colors, red, green and blue in hundredths in one word, which a slot
	// finds by a hash, and the number of each pixel's. Numbers start at 1, and 0 is no color.
	colors [256]uint32
	slots  [512]uint8
	pixels [sixelHigh * sixelWide]uint8

	// Of one line of sixels: the colors in it by their first column, and for each the sixel of every column, the
	// first column with one and the end of the last.
	order      [sixelLine * sixelWide]uint8
	line       [256][sixelWide]uint8
	first, end [256]uint8
}

// rewrite is, in the cells that a terminal has, one that has to be written again whatever is in it. No cell
// equals it: there is no such kind of color.
var rewrite = Cell{Background: Color{bits: 0xff << 24}}

// lay returns the cells that go under the picture of fb, of which the top left width by height are on the screen,
// in cells where it has the room, and notes the tiles that appendTiles is to send after them. It marks the ones
// to write again in prev, the cells the terminal has; with full it has none. ok is false where the terminal has no
// picture and gets none: the frame's own cells are then the ones to send.
func (s *sixels) lay(cells []Cell, fb *FrameBuffer, width, height int, prev []Cell, full bool) (_ []Cell, ok bool) {
	if full {
		s.sent = s.sent[:0]
	}
	var shown bool
	s.next, shown = fb.pictureRGBA(s.next)
	shown = shown && height >= sixelRows // whole lines of sixels would pass the bottom of a lower one
	if !shown && len(s.sent) == 0 {
		return cells, false
	}
	const across, down = 4 * sixelDetail, 2 * sixelDetail // bytes to a row of a cell's pixels, and rows
	stride := across * fb.width
	if !shown {
		s.next = zeroed(s.next, down*stride*fb.height)
	} else if len(s.sent) == 0 {
		s.sent, s.stride = zeroed(s.sent, down*stride*fb.height), stride
	}

	tiles := (width + sixelCols - 1) / sixelCols
	s.dirty = zeroed(s.dirty, tiles*((height+sixelRows-1)/sixelRows))
	cells = append(cells[:0], fb.frame...)
	for y := range height {
		for x := range width {
			i := y*fb.width + x
			cell := &cells[i]
			next, sent := s.next[y*down*stride+x*across:], s.sent[y*down*s.stride+x*across:]
			if fb.showsPicture(i) {
				if safeRune(cell.Character) == ' ' && !cell.Attrs.Has(Underline) {
					*cell = BlankCell
				} else { // the picture would cover it, so its Background is sent, which is the mean
					for row := range down {
						clear(next[row*stride:][:across])
					}
				}
			}

			var differs, loses uint64 // of two pixels each
			for row := range down {
				a, b := binary.LittleEndian.Uint64(next[row*stride:]), binary.LittleEndian.Uint64(sent[row*s.stride:])
				differs, loses = differs|(a^b), loses|b&^a
			}
			if differs != 0 {
				s.dirty[y/sixelRows*tiles+x/sixelCols] = true
			}
			if loses&0xff000000ff000000 != 0 { // an alpha, and never with full
				prev[y*width+x] = rewrite
			}
		}
	}
	s.sent, s.next, s.stride = s.next, s.sent, stride
	if !shown { // all of it is gone once the cells are written
		s.sent, s.dirty = s.sent[:0], s.dirty[:0]
	}
	return cells, true
}

// zeroed returns n zeros, in b where it has the room.
func zeroed[T byte | bool](b []T, n int) []T {
	b = slices.Grow(b[:0], n)[:n]
	clear(b)
	return b
}

// appendTiles adds the tiles that lay noted. The ones at the bottom start higher where they would pass it, and leave
// out the pixels there, which are of the tiles above them.
func (s *sixels) appendTiles(sb *sequenceBuilder, width, height int) {
	tiles := (width + sixelCols - 1) / sixelCols
	for i, dirty := range s.dirty {
		if !dirty {
			continue
		}
		x, y := i%tiles*sixelCols, i/tiles*sixelRows
		top, wide := min(y, height-sixelRows), min(sixelCols, width-x)*sixelDetail
		count, ok := 0, false
		for drop := 0; !ok; drop++ {
			count, ok = s.number(s.sent[(top*2*s.stride+x*4)*sixelDetail:], wide, (y-top)*2*sixelDetail, drop)
		}
		if count > 0 {
			sb.MoveTo(top+1, x+1)
			s.appendTile(sb, wide, count)
		}
	}
}

// appendTile adds the image of the tile that number was given, of count colors.
func (s *sixels) appendTile(sb *sequenceBuilder, wide, count int) {
	// A pixel that is left out stays as it was (the 1), and each is as many of the terminal's down as across.
	sb.Print("\x1bP9;1q\"")
	sb.appendNumber(sixelBlock)
	sb.Print(";1;")
	sb.appendNumber(wide * sixelBlock)
	sb.Print(";")
	sb.appendNumber(sixelHigh * sixelBlock)
	for i, color := range s.colors[1 : 1+count] {
		sb.Print("#")
		sb.appendNumber(1 + i)
		sb.Print(";2;")
		sb.appendNumber(int(color >> 16))
		sb.Print(";")
		sb.appendNumber(int(color >> 8 & 0xff))
		sb.Print(";")
		sb.appendNumber(int(color & 0xff))
	}
	for at := 0; at < sixelHigh; at += sixelLine {
		if at > 0 {
			sb.Print("-")
		}
		s.appendLine(sb, s.pixels[at*wide:], wide)
	}
	sb.Print(endStringSeq)
}

// number gives the colors of a tile numbers and notes the one of each pixel. The tile is wide pixels across, its part
// of the picture starts at rgba, and the first skip rows are left out. A color is in hundredths, as Sixel has it,
// without its lowest drop bits. ok is false where 255 numbers were too few, which more of drop mends.
func (s *sixels) number(rgba []byte, wide, skip, drop int) (count int, ok bool) {
	clear(s.slots[:])
	clear(s.pixels[:skip*wide])
	var last uint32 // the pixel before, which often is the same, and its number
	var n uint8
	for y := skip; y < sixelHigh; y++ {
		row := rgba[y*s.stride:][:4*wide]
		out := s.pixels[y*wide:][:wide]
		for x := range out {
			px := binary.LittleEndian.Uint32(row[4*x:])
			if px == last {
				out[x] = n
				continue
			}
			last = px
			if n = 0; px != 0 {
				part := func(v uint32) uint32 { return (v*100 + 127) / 255 >> drop << drop }
				color := part(px&0xff)<<16 | part(px>>8&0xff)<<8 | part(px>>16&0xff)
				slot := color * 0x9e3779b1 >> 23
				for s.slots[slot] != 0 && s.colors[s.slots[slot]] != color {
					slot = (slot + 1) % uint32(len(s.slots))
				}
				if s.slots[slot] == 0 {
					if count == 255 {
						return count, false
					}
					count++
					s.slots[slot], s.colors[count] = uint8(count), color
				}
				n = s.slots[slot]
			}
			out[x] = n
		}
	}
	return count, true
}

// appendLine adds one line of sixels, whose pixels are given by their colors' numbers. It is written color by
// color, and a color that starts where the one before has ended goes on from there.
func (s *sixels) appendLine(sb *sequenceBuilder, pixels []uint8, wide int) {
	order := s.order[:0]
	for x := range wide {
		for row := range sixelLine {
			n := pixels[row*wide+x]
			if n == 0 {
				continue
			}
			if s.end[n] == 0 {
				order = append(order, n)
				s.first[n], s.line[n] = uint8(x), [sixelWide]uint8{}
			}
			s.line[n][x] |= 1 << row
			s.end[n] = uint8(x + 1)
		}
	}
	for again := false; len(order) > 0; again = true {
		if again {
			sb.Print("$")
		}
		x, left := 0, order[:0]
		for _, n := range order {
			if int(s.first[n]) < x {
				left = append(left, n)
				continue
			}
			sb.Print("#")
			sb.appendNumber(int(n))
			for end := int(s.end[n]); x < end; {
				from, sixel := x, s.line[n][x]
				for x < end && s.line[n][x] == sixel {
					x++
				}
				sb.Print("!")
				sb.appendNumber((x - from) * sixelBlock)
				sb.buf = append(sb.buf, '?'+sixel)
			}
			s.end[n] = 0
		}
		order = left
	}
}

// appendNumber adds n in decimal.
func (sb *sequenceBuilder) appendNumber(n int) {
	sb.buf = strconv.AppendInt(sb.buf, int64(n), 10)
}
