package ui

import (
	"fmt"
	"image"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/software"

	"github.com/skobkin/meshgo/internal/domain"
)

// The pins are placed by us and the tiles by the tile layer, so this test
// compares both: the tiles have a red dot at the node, and the pin must point at it.
func TestMapTab_PinsStayOnTheirPlaceOnTheTiles(t *testing.T) {
	center := fyne.NewPos(400, 300)
	steps := []struct {
		name string
		do   func(f *mapFixture)
	}{
		{"initial view", func(*mapFixture) {}},
		{"zoom out", func(f *mapFixture) { f.scroll(center, -25) }},
		{"zoom in", func(f *mapFixture) { f.scroll(center, 25) }},
		{"drag", func(f *mapFixture) { f.drag(center, fyne.NewDelta(133, 0), fyne.NewDelta(-40, 87)) }},
		{"zoom in toward a corner", func(f *mapFixture) { f.scroll(fyne.NewPos(250, 200), 25) }},
		{"keys", func(f *mapFixture) { f.key(fyne.KeyRight) }},
		{"center", func(f *mapFixture) { f.tab.recenter() }},
		{"drag off center", func(f *mapFixture) { f.drag(center, fyne.NewDelta(-90, 70)) }},
		{"smaller window", func(f *mapFixture) { f.window.Resize(fyne.NewSize(641, 487)) }},
		{"larger window", func(f *mapFixture) { f.window.Resize(fyne.NewSize(903, 655)) }},
		{"the maximum zoom", func(f *mapFixture) {
			f.tab.recenter()
			f.settle()
			f.tab.zoomByAtCenter(19)
		}},
		{"the whole world", func(f *mapFixture) { f.tab.zoomByAtCenter(-19) }},
		{"back", func(f *mapFixture) { f.tab.zoomByAtCenter(3) }},
	}

	for _, scale := range []float32{1, 1.3, 1.5, 1.8, 2} {
		t.Run(fmt.Sprintf("scale %v", scale), func(t *testing.T) {
			f := newMapFixture(t, mapFixtureOptions{
				transport: dotTiles(testMapPlace, nil),
				nodes:     []domain.Node{testMapNode("!00000001", testMapPlace)},
			})
			testCanvas, ok := f.window.Canvas().(software.WindowlessCanvas)
			if !ok {
				t.Fatalf("test canvas has no scale: %T", f.window.Canvas())
			}
			testCanvas.SetScale(scale)
			f.window.Resize(fyne.NewSize(801, 600))
			f.window.Resize(fyne.NewSize(800, 600))

			for _, step := range steps {
				step.do(f)
				f.load()

				tip := f.pinTip()
				// The pin and the overlays could cover the dot.
				dot, found := findRedDot(captureTiles(f))
				if !found {
					t.Errorf("%s: the tile with the node is not drawn, pin is at %v", step.name, tip)

					continue
				}
				dx := float64(tip.X - dot.X/scale)
				dy := float64(tip.Y - dot.Y/scale)
				if math.Abs(dx) > 2 || math.Abs(dy) > 2 {
					t.Errorf("%s (view %+v): pin is off by %.1f, %.1f", step.name, f.tab.motion.View(), dx, dy)
				}
			}
		})
	}
}

func captureTiles(f *mapFixture) image.Image {
	overlays := []fyne.CanvasObject{f.tab.nodeClip, f.tab.controls.box, f.tab.scaleBar, f.tab.attribution}
	for _, overlay := range overlays {
		overlay.Hide()
		defer overlay.Show()
	}

	return f.window.Canvas().Capture()
}

// findRedDot is the middle of the red pixels.
func findRedDot(img image.Image) (fyne.Position, bool) {
	var sumX, sumY, count int
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r > 0xc000 && g < 0x4000 && b < 0x4000 {
				sumX += x
				sumY += y
				count++
			}
		}
	}
	if count == 0 {
		return fyne.Position{}, false
	}

	// The middle of a pixel is half a pixel after its corner.
	return fyne.NewPos(float32(sumX)/float32(count)+0.5, float32(sumY)/float32(count)+0.5), true
}
