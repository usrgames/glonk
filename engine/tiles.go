package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"math"
	"strconv"
)

// A picture is sent in tiles of this many cells, each an image of its own, so that only the ones that changed
// go again. Larger ones resend more for a small change, and smaller ones are more images for the terminal to
// make anew.
const (
	tileCols = 16
	tileRows = 8
)

// The size a cell is taken to have in pixels where the terminal does not say, and the most it is drawn at.
// Past that the terminal stretches the picture, which softens its edges, so that no tile grows without bound.
const (
	assumedCellW, assumedCellH = 16, 32
	maxCellW, maxCellH         = 64, 128
)

// maxPixels is the most of the terminal's pixels a window's picture is drawn with, a little more than a large
// laptop screen has. The terminal has to take in every one of them in a frame's time, so in a larger window the
// picture is drawn at half the size, or half of that, and the terminal stretches it: an edge is then two pixels
// soft.
const maxPixels = 8 << 20

// firstImage is the number of the first tile's image. The numbers are glonk's own ("glk" and up), because a
// window can hold images of other programs, which must stay.
const firstImage = 0x676c6b01

// imageLayer puts an image under the characters and under the backgrounds of the cells, which the protocol
// does below half the least 32-bit number.
const imageLayer = math.MinInt32/2 - 1

// imageChunk is how many bytes go in one piece of an image: 4096 in base64, the most the protocol allows.
const imageChunk = 3072

const (
	graphicsSeq  = "\x1b_G"
	endStringSeq = "\x1b\\"
)

// tiles is the picture under the characters of a terminal that shows pictures, with the kitty graphics
// protocol. A nil one is a terminal that shows none.
//
// The picture is sent at the size it has on the screen, each of its pixels a block of the terminal's, because
// a terminal that has to stretch one smooths it, and the pixels come out soft.
type tiles struct {
	cellW, cellH int // the size of a cell in the terminal's pixels, or 0 where it did not say

	have []bool // the tiles that the terminal has an image of, row by row
	sent []byte // the picture it was sent, as pictureRGBA gives it, for the tiles it has
	next []byte // room for the next
	as   tileSize

	zip    blockZip
	zipped []byte
	wide   [tileCols * maxDetail]int     // how many of the terminal's pixels each column of a tile is
	high   [tileRows * 2 * maxDetail]int // and each row
}

// tileSize is what a picture was cut and drawn with. With another every tile is sent again.
type tileSize struct {
	detail       int
	stride       int // bytes to a row of the picture
	cellW, cellH int // what a cell was drawn at
}

// any reports whether the terminal has an image of ours.
func (t *tiles) any() bool {
	if t == nil {
		return false
	}
	for _, have := range t.have {
		if have {
			return true
		}
	}
	return false
}

// appendDelete adds what takes every image of ours from the terminal and from its memory, and no other.
func (t *tiles) appendDelete(sb *sequenceBuilder) {
	for i := range t.have {
		t.appendDeleteTile(sb, i)
	}
}

// appendDeleteTile takes the image of tile i away, if the terminal has it.
func (t *tiles) appendDeleteTile(sb *sequenceBuilder, i int) {
	if !t.have[i] {
		return
	}
	t.have[i] = false
	sb.Print(graphicsSeq + "a=d,d=I,q=2,i=")
	sb.buf = strconv.AppendInt(sb.buf, firstImage+int64(i), 10)
	sb.Print(endStringSeq)
}

// appendChanges adds what turns the picture that the terminal shows into the one of fb, of whose cells the top
// left width by height are on the screen. For another width or height appendDelete has to be called first, since
// the tiles are then others. shown is false where fb has no picture.
func (t *tiles) appendChanges(sb *sequenceBuilder, fb *FrameBuffer, width, height int) (shown bool) {
	if t.next, shown = fb.pictureRGBA(t.next); !shown {
		t.appendDelete(sb)
		return false
	}
	n := fb.picture.detail
	as := tileSize{detail: n, stride: 4 * n * fb.width, cellW: assumedCellW, cellH: assumedCellH}
	if t.cellW > 0 && t.cellH > 0 {
		as.cellW, as.cellH = t.cellW, t.cellH
	}
	as.cellW, as.cellH = drawnCell(as.cellW, as.cellH, width*height)
	// Never less than the pixels of the picture, or some would be left out.
	as.cellW, as.cellH = max(as.cellW, n), max(as.cellH, 2*n)
	same := as == t.as
	t.as = as

	across, down := (width+tileCols-1)/tileCols, (height+tileRows-1)/tileRows
	if len(t.have) != across*down {
		t.have = make([]bool, across*down)
	}
	for i := range t.have {
		x, y := i%across*tileCols, i/across*tileRows
		w, h := min(tileCols, width-x), min(tileRows, height-y)
		at := y*2*n*as.stride + 4*n*x
		if same && t.have[i] && sameRows(t.next[at:], t.sent[at:], 4*n*w, as.stride, 2*n*h) {
			continue
		}
		t.appendTile(sb, i, x, y, w, h, t.next[at:])
	}
	t.sent, t.next = t.next, t.sent
	return true
}

// drawnCell returns the size that a cell of w by h pixels is drawn at in a window of so many cells: its own, or
// less where that would be too much.
func drawnCell(w, h, cells int) (int, int) {
	w, h = min(w, maxCellW), min(h, maxCellH)
	for int64(w)*int64(h)*int64(cells) > maxPixels && max(w, h) > 1 { // an int may have 32 bits
		w, h = (w+1)/2, (h+1)/2
	}
	return w, h
}

// sameRows reports whether a and b have the same rows, of width bytes every stride.
func sameRows(a, b []byte, width, stride, rows int) bool {
	for at := 0; at < rows*stride; at += stride {
		if !bytes.Equal(a[at:at+width], b[at:at+width]) {
			return false
		}
	}
	return true
}

// appendTile sends the image of tile i, the w by h cells at (x, y), whose part of the picture starts at pixels.
// The one that the terminal has with that number is deleted first, in the same update: the protocol says that a
// new one takes its place, but Ghostty before 1.4 keeps showing it under the new one, and more of them every
// frame. A tile that shows nothing has no image.
func (t *tiles) appendTile(sb *sequenceBuilder, i, x, y, w, h int, pixels []byte) {
	n, stride := t.as.detail, t.as.stride
	first := binary.LittleEndian.Uint32(pixels)
	flat, clear, some := true, false, false
	for row := range 2 * n * h {
		line := pixels[row*stride:][:4*n*w]
		for ; len(line) >= 4; line = line[4:] {
			px := binary.LittleEndian.Uint32(line)
			flat = flat && px == first
			clear = clear || px>>24 == 0
			some = some || px>>24 != 0
		}
	}
	t.appendDeleteTile(sb, i)
	if !some {
		return
	}
	t.have[i] = true

	cols, rows := t.wide[:n*w], t.high[:2*n*h]
	if flat {
		// One pixel, which looks the same stretched. Ghostty stretches it over the tile; the protocol lets a
		// terminal keep its shape instead, so look at one before it is added to mayShowPictures.
		cols, rows = cols[:1], rows[:1]
		cols[0], rows[0] = 1, 1
	} else {
		// A cell need not divide by the pixels in it: one is then a pixel of the terminal's larger than the next.
		for i := range cols {
			cols[i] = (i%n+1)*t.as.cellW/n - i%n*t.as.cellW/n
		}
		for i := range rows {
			rows[i] = (i%(2*n)+1)*t.as.cellH/(2*n) - i%(2*n)*t.as.cellH/(2*n)
		}
	}
	size, format := 3, 24
	if clear {
		size, format = 4, 32 // with an alpha, for what is not picture
	}
	var width, height int
	t.zipped, width, height = t.zip.appendTo(t.zipped[:0], pixels, stride, cols, rows, size)

	sb.MoveTo(y+1, x+1)
	sb.Print(graphicsSeq + "a=T,q=2,C=1,o=z,z=")
	sb.buf = strconv.AppendInt(sb.buf, imageLayer, 10)
	for _, p := range [...]struct {
		key string
		n   int
	}{{",f=", format}, {",s=", width}, {",v=", height}, {",c=", w}, {",r=", h}, {",i=", firstImage + i}} {
		sb.Print(p.key)
		sb.buf = strconv.AppendInt(sb.buf, int64(p.n), 10)
	}
	for rest := t.zipped; ; {
		piece := rest[:min(len(rest), imageChunk)]
		rest = rest[len(piece):]
		if len(rest) > 0 {
			sb.Print(",m=1;")
		} else {
			sb.Print(",m=0;")
		}
		sb.buf = base64.StdEncoding.AppendEncode(sb.buf, piece)
		sb.Print(endStringSeq)
		if len(rest) == 0 {
			return
		}
		sb.Print(graphicsSeq + "q=2")
	}
}
