package engine

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// vpictures is what a vterm keeps of the kitty graphics protocol: the images and where they are, which is all
// glonk uses of it. Like vterm it fails the test on what glonk has no reason to send.
type vpictures struct {
	cellW, cellH int // how many pixels a cell is
	images       map[int]vimage

	// erased says that erasing the display takes the images with it, as terminals differ in.
	erased bool

	loading *vimage // an image of which not all pieces have come
	control map[string]string
	data    []byte
}

// vimage is an image on the screen: rgba, w by h pixels, stretched over cols by rows cells from (x, y).
type vimage struct {
	x, y, cols, rows int
	w, h             int
	rgba             []uint32
}

// foreignImage is an image of another program in the same window, which must stay.
const foreignImage = 7

func newVpictures(cellW, cellH int) *vpictures {
	return &vpictures{cellW: cellW, cellH: cellH, images: map[int]vimage{foreignImage: {}}}
}

func (p *vpictures) eraseAll() {
	maps.DeleteFunc(p.images, func(number int, _ vimage) bool { return number != foreignImage })
}

// command plays one ESC _ ... ESC \, without them. After a write that was cut off it can be anything, and is
// dropped where it makes no sense, as a terminal told to be quiet does.
func (p *vpictures) command(v *vterm, b []byte) {
	v.t.Helper()
	fail := func(format string, args ...any) {
		v.t.Helper()
		if !v.cut {
			v.t.Fatalf(format+" in %.200q", append(args, b)...)
		}
	}
	head, payload, _ := strings.Cut(string(b), ";")
	if !strings.HasPrefix(head, "G") {
		fail("wanted a graphics command")
		return
	}
	control := map[string]string{}
	for _, pair := range strings.Split(head[1:], ",") {
		key, value, ok := strings.Cut(pair, "=")
		if _, twice := control[key]; !ok || twice {
			fail("wanted each key once with a value, got %q", pair)
			return
		}
		control[key] = value
	}
	if control["q"] != "2" {
		fail("wanted the terminal told to send no answer")
	}
	number := func(from map[string]string, key string) int {
		n, err := strconv.Atoi(from[key])
		if err != nil {
			fail("wanted a number for %s, got %q", key, from[key])
			return 0
		}
		return n
	}

	if control["a"] == "d" {
		p.loading, p.data = nil, nil // a delete also gives up an image that is on its way
		if control["d"] != "I" || len(control) != 4 {
			fail("wanted one image deleted and freed")
		}
		n := number(control, "i")
		if n == foreignImage {
			v.t.Fatalf("wanted another program's image to stay")
		}
		delete(p.images, n)
		return
	}
	if !v.inSync && !v.cut {
		v.t.Fatalf("wanted images sent only inside a synchronized update")
	}

	if p.loading == nil {
		for key, want := range map[string]string{"a": "T", "o": "z", "C": "1", "z": "-1073741825"} {
			if control[key] != want {
				fail("wanted %s=%s", key, want)
			}
		}
		p.loading = &vimage{
			x: v.x, y: v.y, cols: number(control, "c"), rows: number(control, "r"),
			w: number(control, "s"), h: number(control, "v"),
		}
		p.control = control
	} else if len(control) != 2 {
		fail("wanted only m and q for the next piece")
	}
	piece, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(payload) > 4096 || len(payload) == 0 {
		fail("wanted a piece of 1 to 4096 bytes of base64, got %d (%v)", len(payload), err)
	}
	p.data = append(p.data, piece...)
	if control["m"] == "1" {
		return
	}

	img, data := *p.loading, p.data
	p.loading, p.data = nil, nil
	size := map[string]int{"24": 3, "32": 4}[p.control["f"]]
	r, err := zlib.NewReader(bytes.NewReader(data))
	var pixels []byte
	if err == nil {
		pixels, err = io.ReadAll(r)
	}
	if err != nil || size == 0 || len(pixels) != size*img.w*img.h || len(pixels) == 0 {
		fail("wanted %d by %d pixels of %d bytes, got %d bytes (%v)", img.w, img.h, size, len(pixels), err)
		return
	}
	for ; len(pixels) > 0; pixels = pixels[size:] {
		px := [4]byte{3: 255}
		copy(px[:size], pixels)
		img.rgba = append(img.rgba, binary.LittleEndian.Uint32(px[:]))
	}
	n := number(p.control, "i")
	if n == foreignImage {
		v.t.Fatalf("wanted another program's image to stay")
	}
	if _, there := p.images[n]; there {
		fail("wanted the image that has the number deleted first: Ghostty before 1.4 goes on showing it")
	}
	p.images[n] = img
}

// screen is what the images show of w by h cells, pixel by pixel of the screen, 0 where none is. soft is an
// image that the terminal had to stretch or shrink, which smooths it, if there is one; a single pixel stays
// what it is.
func (p *vpictures) screen(t testing.TB, w, h int) (rgba []uint32, soft string) {
	t.Helper()
	rgba = make([]uint32, w*p.cellW*h*p.cellH)
	taken := make([]int, w*h)
	for _, n := range slices.Sorted(maps.Keys(p.images)) {
		img := p.images[n]
		if n == foreignImage {
			continue
		}
		across, down := img.cols*p.cellW, img.rows*p.cellH
		if (img.w != 1 || img.h != 1) && (img.w != across || img.h != down) {
			soft = fmt.Sprintf("image %d of %d by %d pixels on %d by %d", n, img.w, img.h, across, down)
		}
		if img.x+img.cols > w || img.y+img.rows > h {
			t.Fatalf("image %d is %d by %d cells at (%d, %d), which is over the edge of the window", n, img.cols, img.rows, img.x, img.y)
		}
		for i := range img.cols * img.rows {
			cell := (img.y+i/img.cols)*w + img.x + i%img.cols
			if taken[cell] != 0 {
				t.Fatalf("images %d and %d are on the same cell", taken[cell], n)
			}
			taken[cell] = n
		}
		for y := range down {
			for x := range across {
				rgba[(img.y*p.cellH+y)*w*p.cellW+img.x*p.cellW+x] = img.rgba[y*img.h/down*img.w+x*img.w/across]
			}
		}
	}
	return rgba, soft
}

// pictureDiff is screenDiff for a terminal that shows pictures: the characters, and every pixel of the screen
// behind the ones whose background lets it be seen. It returns the first difference, or "".
func (v *vterm) pictureDiff(fb *FrameBuffer, maxW, maxH int) string {
	v.t.Helper()
	over := &FrameBuffer{width: fb.width, height: fb.height, frame: fb.cellsOverPicture(nil)}
	if d := v.screenDiff(over, maxW, maxH); d != "" {
		return d
	}
	p := v.pictures
	if _, ok := p.images[foreignImage]; !ok {
		return "the image of another program is gone"
	}
	if p.loading != nil {
		return "an image was not sent to its end"
	}
	got, soft := p.screen(v.t, v.w, v.h)
	if soft != "" {
		return "wanted every pixel sharp, got " + soft
	}
	regionW, regionH := min(fb.width, max(maxW, 0)), min(fb.height, max(maxH, 0))
	for y := range v.h {
		for x := range v.w {
			if v.at(x, y).st.bg != (Color{}) {
				continue // it covers what is under it
			}
			cell := y*fb.width + x
			shows := x < regionW && y < regionH && fb.showsPicture(cell)
			for sub := range p.cellW * p.cellH {
				dx, dy := sub%p.cellW, sub/p.cellW
				want := uint32(0)
				if shows {
					n := fb.picture.detail
					px, py := 0, 0 // the pixel whose part of the cell this is
					for (px+1)*p.cellW/n <= dx {
						px++
					}
					for (py+1)*p.cellH/(2*n) <= dy {
						py++
					}
					if c := fb.picture.pixels[(y*2*n+py)*fb.width*n+x*n+px]; !c.IsDefault() {
						r, g, b := c.RGB()
						want = 0xff<<24 | uint32(b)<<16 | uint32(g)<<8 | uint32(r)
					}
				}
				if g := got[(y*p.cellH+dy)*v.w*p.cellW+x*p.cellW+dx]; g != want {
					return fmt.Sprintf("in cell (%d, %d) at pixel (%d, %d): wanted %08x behind the character, got %08x", x, y, dx, dy, want, g)
				}
			}
		}
	}
	return ""
}

// The model must see what it is there to see.
func TestVpicturesSeesEveryKindOfDifference(t *testing.T) {
	fb, c := fineFrame(t, 20, 9, 2)
	for i := range c.Width() * c.Height() {
		c.Set(i%c.Width(), i/c.Width(), RGB(uint8(i), uint8(i/256), 9))
	}
	c.Compose()
	number := firstImage + 2 // of the lower left tile
	for name, edit := range map[string]func(p *vpictures){
		"":          func(p *vpictures) {},
		"a pixel":   func(p *vpictures) { p.images[number].rgba[5] ^= 1 },
		"missing":   func(p *vpictures) { delete(p.images, number) },
		"elsewhere": func(p *vpictures) { img := p.images[number]; img.x++; p.images[number] = img },
		"soft":      func(p *vpictures) { p.cellW, p.cellH = 2*p.cellW, 2*p.cellH },
		"foreign":   func(p *vpictures) { delete(p.images, foreignImage) },
	} {
		v := newVterm(t, 20, 9)
		v.pictures = newVpictures(8, 16)
		if err := picturePresenter(8, 16).present(v, fb, 20, 9); err != nil {
			t.Fatal(err)
		}
		if name == "elsewhere" {
			delete(v.pictures.images, number+1) // so that it is on no other
		}
		edit(v.pictures)
		if d := v.pictureDiff(fb, 20, 9); (d != "") != (name != "") {
			t.Errorf("%q: wanted a difference only where one was made, got %q", name, d)
		}
	}
}
