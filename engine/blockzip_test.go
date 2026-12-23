package engine

import (
	"bytes"
	"compress/zlib"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
)

// unzipped is what a program that reads zlib streams makes of b, check included.
func unzipped(t testing.TB, b []byte) []byte {
	t.Helper()
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("wanted a zlib stream, got %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("wanted a zlib stream that ends well, got %v", err)
	}
	return out
}

// stretched is what blockZip writes, a pixel at a time.
func stretched(pixels []byte, stride int, cols, rows []int, size int) []byte {
	var out []byte
	for y, high := range rows {
		for range high {
			for x, wide := range cols {
				for range wide {
					out = append(out, pixels[y*stride+4*x:][:size]...)
				}
			}
		}
	}
	return out
}

func TestBlockZipWritesTheStretchedPicture(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	var z blockZip
	for round := range 3000 {
		cols, rows := make([]int, 1+rng.IntN(20)), make([]int, 1+rng.IntN(12))
		most := []int{1, 2, 9, 64}[rng.IntN(4)]
		for i := range cols {
			cols[i] = 1 + rng.IntN(most)
		}
		for i := range rows {
			rows[i] = 1 + rng.IntN(most)
		}
		stride := 4 * (len(cols) + rng.IntN(3))
		pixels := make([]byte, stride*len(rows))
		colors := 1 << rng.IntN(9) // few make long repeats, many none
		for i := 0; i < len(pixels); i += 4 {
			c := rng.IntN(colors)
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = byte(c), byte(c*7), byte(255-c), 255
		}
		size := 3 + rng.IntN(2)

		before := []byte("kept")
		got, w, h := z.appendTo(before, pixels, stride, cols, rows, size)

		want := stretched(pixels, stride, cols, rows, size)
		if !bytes.HasPrefix(got, before) || !bytes.Equal(unzipped(t, got[len(before):]), want) {
			t.Fatalf("round %d: %v by %v pixels of %d bytes came out as another picture", round, cols, rows, size)
		}
		if w*h*size != len(want) {
			t.Fatalf("round %d: wanted the size of the picture, got %d by %d for %d bytes", round, w, h, len(want))
		}
	}
}

// A row of blocks is written once, however high it is, and so is one that is as the row above it.
func TestBlockZipWritesARowOnce(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pixels := make([]byte, 4*32*16)
	for i := range pixels[:4*32] {
		pixels[i] = byte(rng.IntN(256))
	}
	for y := 1; y < 16; y++ {
		copy(pixels[4*32*y:], pixels[:4*32])
	}
	cols, rows := slices.Repeat([]int{8}, 32), slices.Repeat([]int{17}, 16)
	var z blockZip
	one, _, _ := z.appendTo(nil, pixels, 4*32, cols, rows[:1], 3)
	one = slices.Clone(one)
	all, _, _ := z.appendTo(nil, pixels, 4*32, cols, rows, 3)
	// The format repeats at most 258 bytes at a time, in 3 bytes or so.
	if most := len(one) + 15*17*(3*256/maxMatch+1)*3; len(all) > most {
		t.Errorf("wanted at most %d bytes for 16 rows alike, of which one takes %d, got %d", most, len(one), len(all))
	}
}

// The sums of the check go over their limit many times in a large bright picture, and a repeat has to be cut
// where the rest would be too short to be one, at every length.
func TestBlockZipOfOneColorAtEveryWidth(t *testing.T) {
	var z blockZip
	white := bytes.Repeat([]byte{255}, 4*4)
	for wide := 1; wide <= 700; wide++ {
		got, _, _ := z.appendTo(nil, white, 8, []int{wide, 1}, []int{1, 2}, 3)
		if want := bytes.Repeat([]byte{255}, 3*3*(wide+1)); !bytes.Equal(unzipped(t, got), want) {
			t.Fatalf("wanted %d white bytes for a pixel %d wide", len(want), wide)
		}
	}
	got, _, _ := z.appendTo(nil, white, 8, []int{1024}, []int{1024}, 4)
	if want := bytes.Repeat([]byte{255}, 4*1024*1024); !bytes.Equal(unzipped(t, got), want) {
		t.Errorf("wanted the largest tile whole")
	}
	if len(got) > 4*1024*1024/80 {
		t.Errorf("wanted one color to be next to nothing, got %d bytes", len(got))
	}
}
