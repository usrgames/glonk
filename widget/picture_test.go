package widget

import (
	"image"
	"image/color"
	"testing"

	"glonk.dev/engine"
)

// Over the picture of a canvas with finer pixels than half blocks a filled panel hides it, a label hides it
// where its text is, and beside them it shows. ComposeRect then puts a finer picture down on the panel,
// whose fill shows through its empty pixels.
func TestWidgetsOverAFinePicture(t *testing.T) {
	const scale = 8 // of the image, 4 to a pixel at a detail of 2
	fb := frame(t, 8, 5)
	c := fb.Canvas()
	c.SetDetail(2)
	for y := range c.Height() {
		for x := range c.Width() {
			c.Set(x, y, engine.RGB(uint8(9*x), uint8(9*y), 200))
		}
	}
	c.Compose()
	before := fb.Image(engine.ImageOptions{Scale: scale})

	fill, gold := engine.RGB(30, 30, 30), engine.RGB(255, 200, 0)
	Panel{Fill: engine.Cell{Background: fill}}.Draw(fb, 1, 1, 4, 3)
	Label{Text: "hi"}.Draw(fb, 5, 4, 3)
	c.Clear()
	c.Set(2*2, 4*2+1, gold) // cell (2, 2), inside the panel
	c.ComposeRect(4, 8, 2, 4)

	after := fb.Image(engine.ImageOptions{Scale: scale})
	at := func(img *image.RGBA, cx, cy, px, py int) color.RGBA { return img.RGBAAt(cx*scale+px, 2*cy*scale+py) }
	for cy := range 5 {
		for cx := range 8 {
			for py := range 2 * scale {
				for px := range scale {
					got, want := at(after, cx, cy, px, py), at(before, cx, cy, px, py)
					switch {
					case cx == 2 && cy == 2 && px < 4 && py >= 4 && py < 8:
						want = color.RGBA{255, 200, 0, 255}
					case (cx == 2 || cx == 3) && cy == 2:
						want = color.RGBA{30, 30, 30, 255}
					case cx >= 1 && cx < 5 && cy >= 1 && cy < 4, cy == 4 && (cx == 5 || cx == 6):
						// A line of the border or a letter: the corner of the cell is its background.
						if px+py > 0 {
							continue
						}
						want = color.RGBA{A: 255}
					}
					if got != want {
						t.Fatalf("cell (%d, %d): wanted %v at (%d, %d), got %v", cx, cy, want, px, py, got)
					}
				}
			}
		}
	}
}
