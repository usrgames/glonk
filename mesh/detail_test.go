package mesh

import (
	"image"
	"math"
	"testing"

	"glonk.dev/bitmap"
	"glonk.dev/engine"
	"glonk.dev/geometry"
)

// A scene drawn on a canvas with n pixels to a cell is the scene of a frame n times as wide and tall: the
// same shape in the same place, finer. Shaded, textured, in fog, seen through and as lines, and a point
// the camera projects lands on the pixel it names.
func TestAFineCanvasDrawsTheSceneFiner(t *testing.T) {
	const cols, rows = 30, 12
	scene := func(c *engine.Canvas) (x, y int) {
		cam := Camera{Position: geometry.Vector3{Y: 1, Z: -5}, Pitch: -0.15, Fog: &Fog{Color: engine.RGB(90, 90, 110), Start: 4, End: 9}}
		light := Directional{Direction: geometry.Vector3{X: 1, Y: -2, Z: 1}, Intensity: 1}

		ball := Sphere(1.2, 12, 8)
		ball.Material.Color = engine.RGB(220, 60, 40)
		ball.DrawShadedPixels(c, cam, light, Ambient{Level: 0.2})

		pic := bitmap.New(2, 2)
		pic.Set(0, 0, engine.RGB(240, 240, 240))
		pic.Set(1, 1, engine.RGB(40, 90, 220))
		wall := Mesh{
			Vertices:      []geometry.Vector3{{X: -9, Y: -4, Z: 2}, {X: 9, Y: -4, Z: 2}, {X: 9, Y: 5, Z: 2}, {X: -9, Y: 5, Z: 2}},
			Faces:         [][3]int{{0, 1, 2}, {0, 2, 3}},
			FaceTexCoords: [][3]geometry.Vector2{{{X: 0, Y: 4}, {X: 8, Y: 4}, {X: 8, Y: 0.5}}, {{X: 0, Y: 4}, {X: 8, Y: 0.5}, {X: 0, Y: 0.5}}},
			Material:      Material{Texture: pic, Sharp: true},
			DoubleSided:   true,
		}
		wall.DrawShadedPixels(c, cam, light)

		glass := Cube(1.5)
		glass.Transform.Position = geometry.Vector3{X: 1, Z: -1.5}
		glass.Material = Material{Color: engine.RGB(0, 100, 240), Opacity: 0.4}
		glass.DrawShadedPixels(c, cam, light)
		glass.DrawPixels(c, cam, engine.RGB(240, 240, 240))

		px, py, _, ok := cam.ProjectPixels(geometry.Vector3{X: 1.5, Y: 1}, c)
		if !ok {
			t.Fatal("wanted the point in front of the camera")
		}
		return int(math.Floor(px)), int(math.Floor(py))
	}
	for n := 2; n <= 4; n++ {
		fine, err := engine.NewFrameBuffer(cols, rows)
		if err != nil {
			t.Fatal(err)
		}
		big, err := engine.NewFrameBuffer(n*cols, n*rows)
		if err != nil {
			t.Fatal(err)
		}
		big.Canvas().Seamless = false
		if got := fine.Canvas().SetDetail(n); got != n {
			t.Fatalf("wanted a detail of %d, got %d", n, got)
		}
		var images [2]*image.RGBA
		var points [2]image.Point
		for i, fb := range []*engine.FrameBuffer{fine, big} {
			points[i].X, points[i].Y = scene(fb.Canvas())
			fb.Canvas().Compose()
			images[i] = fb.Image(engine.ImageOptions{Scale: []int{n, 1}[i]})
		}
		if points[0] != points[1] {
			t.Errorf("detail %d: wanted the point at %v, got %v", n, points[1], points[0])
		}
		drawn := 0
		for i, want := range images[1].Pix {
			if want != 0 {
				drawn++
			}
			if got := images[0].Pix[i]; got != want {
				t.Fatalf("detail %d: wanted %d in byte %d of the image, got %d", n, want, i, got)
			}
		}
		if drawn < len(images[1].Pix)/2 {
			t.Errorf("detail %d: wanted most of the image drawn, got %d of its %d bytes", n, drawn, len(images[1].Pix))
		}
	}
}
