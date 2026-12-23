package engine

import (
	"encoding/binary"
	"math/bits"
)

// blockZip writes a picture whose pixels are blocks as a zlib stream (RFC 1950 and 1951). compress/zlib would
// have to be given every pixel of every block and find out again that they repeat; this one is told, so its
// work is that of the small picture, about a tenth of the time.
//
// Everything is one block of the format's fixed codes: a pixel is its bytes, the rest of its row of the block
// a repeat of them, and a row that is as the one before it a repeat of that.
type blockZip struct {
	ready   bool
	literal [256]bitCode
	length  [maxMatch + 1]bitCode // by the length of a repeat, its extra bits included

	out   []byte
	held  uint64 // bits that do not fill a byte yet, the first at the bottom
	count uint

	rowCode bitCode // how far back the row before starts
	above   int     // bytes to repeat from the row before, not yet written
}

// bitCode is some bits of the stream, the first at the bottom.
type bitCode struct {
	bits  uint32
	count uint8
}

// The shortest and the longest repeat the format has.
const minMatch, maxMatch = 3, 258

// adlerMod is what the two sums of the stream's check are kept under.
const adlerMod = 65521

// reversed is a code of the format, which has its first bit at the top.
func reversed(code uint16, count uint8) bitCode {
	return bitCode{uint32(bits.Reverse16(code) >> (16 - count)), count}
}

// prepare fills in the fixed codes, once.
func (z *blockZip) prepare() {
	if z.ready {
		return
	}
	z.ready = true
	for v := range z.literal {
		if v < 144 {
			z.literal[v] = reversed(uint16(0x30+v), 8)
		} else {
			z.literal[v] = reversed(uint16(0x190+v-144), 9)
		}
	}
	// Lengths 3 to 10 have the symbols 257 to 264, one each, and then every four symbols take twice as many.
	at := minMatch
	for symbol := 257; symbol < 285; symbol++ {
		code, extra := reversed(uint16(symbol-256), 7), uint8(0)
		if symbol >= 280 {
			code = reversed(uint16(0xc0+symbol-280), 8)
		}
		if symbol >= 265 {
			extra = uint8(symbol-261) / 4
		}
		for more := uint32(0); more < 1<<extra; more++ {
			z.length[at] = bitCode{code.bits | more<<code.count, code.count + extra}
			at++
		}
	}
	z.length[maxMatch] = reversed(0xc0+285-280, 8) // the longest has a symbol of its own
}

// repeatFrom is the code of a repeat that starts back bytes before, its extra bits included.
func repeatFrom(back int) bitCode {
	v := uint32(back - 1)
	if v < 4 {
		return reversed(uint16(v), 5)
	}
	extra := uint8(bits.Len32(v)) - 2
	code := reversed(uint16(2*uint32(extra+1)+v>>extra&1), 5)
	return bitCode{code.bits | v&(1<<extra-1)<<5, 5 + extra}
}

// put adds bits to the stream.
func (z *blockZip) put(c bitCode) {
	z.held |= uint64(c.bits) << z.count
	z.count += uint(c.count)
	for z.count >= 8 {
		z.out = append(z.out, byte(z.held))
		z.held >>= 8
		z.count -= 8
	}
}

// repeat adds n bytes, 3 or more, that are as those back says.
func (z *blockZip) repeat(n int, back bitCode) {
	for n > 0 {
		m := min(n, maxMatch)
		if left := n - m; left > 0 && left < minMatch {
			m = n - minMatch // so that what is left is not too short to be one
		}
		z.put(z.length[m])
		z.put(back)
		n -= m
	}
}

// flushAbove writes what is to be repeated from the row before.
func (z *blockZip) flushAbove() {
	if z.above > 0 {
		z.repeat(z.above, z.rowCode)
		z.above = 0
	}
}

// appendTo adds to dst the picture at the start of pixels, four bytes a pixel and stride bytes a row, with
// column i of it cols[i] wide, and row i rows[i] high, all 1 or more. size is how many of a pixel's bytes go in,
// 3 or 4. It returns dst and how large the picture came out.
func (z *blockZip) appendTo(dst, pixels []byte, stride int, cols, rows []int, size int) (_ []byte, width, height int) {
	z.prepare()
	for _, n := range cols {
		width += n
	}
	z.out, z.held, z.count, z.above = append(dst, 0x78, 0x01), 0, 0, 0
	z.put(bitCode{3, 3}) // the last block, with the fixed codes
	pixelCode := repeatFrom(size)
	z.rowCode = repeatFrom(size * width)

	a, b := uint64(1), uint64(0) // the sums of the check
	for y, high := range rows {
		row := pixels[y*stride:]
		pixel := func(i int) uint32 { return binary.LittleEndian.Uint32(row[4*i:]) }
		over := func(i int) uint32 { return binary.LittleEndian.Uint32(pixels[(y-1)*stride+4*i:]) }

		// What the row adds to the sums if they are 0 before it.
		var rowA, rowB uint64
		add := func(px uint32, n int) {
			var sum, weighed uint64
			for i := range size {
				v := uint64(px >> (8 * i) & 0xff)
				sum += v
				weighed += v * uint64(size-i)
			}
			many, s := uint64(n), uint64(size)
			rowB += s*many*rowA + s*sum*(many*(many-1)/2) + many*weighed
			rowA += many * sum
		}

		for x := 0; x < len(cols); {
			px, was := pixel(x), x
			n := cols[x] // of the terminal's pixels
			if y > 0 && px == over(x) {
				add(px, n)
				for x++; x < len(cols) && pixel(x) == over(x); x++ {
					add(pixel(x), cols[x])
					n += cols[x]
				}
				z.above += size * n
				continue
			}
			for x++; x < len(cols) && pixel(x) == px; x++ {
				n += cols[x]
			}
			add(px, n)
			z.flushAbove()
			for i := range size {
				z.put(z.literal[row[4*was+i]])
			}
			z.repeat(size*(n-1), pixelCode)
		}
		z.above += size * width * (high - 1)
		height += high

		rowA, rowB = rowA%adlerMod, rowB%adlerMod
		for range high {
			b = (b + a*uint64(size*width) + rowB) % adlerMod
			a = (a + rowA) % adlerMod
		}
	}
	z.flushAbove()
	z.put(bitCode{0, 7}) // the end of the block
	z.put(bitCode{0, 7}) // and what fills its last byte
	return binary.BigEndian.AppendUint32(z.out, uint32(b)<<16|uint32(a)), width, height
}
