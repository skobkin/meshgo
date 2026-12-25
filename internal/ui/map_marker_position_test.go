package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"net/http"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/software"
	fynetest "fyne.io/fyne/v2/test"
	xwidget "fyne.io/x/fyne/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// The markers are drawn by us and the tiles by the Fyne map widget, so this test
// compares both: the tiles have a red dot at the node, and the marker must point at it.
func TestMapTabWidget_MarkersStayOnTheirPlaceOnTheTiles(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	node := mapCoordinate{Latitude: 37.7749, Longitude: -122.4194}
	size := fyne.NewSize(800, 600)
	center := fyne.NewPos(400, 300)
	scroll := func(tab *mapTabWidget, pos fyne.Position, dy float32) {
		event := &fyne.ScrollEvent{Scrolled: fyne.Delta{DY: dy}}
		event.Position = pos
		tab.handleMapScroll(event)
	}
	steps := []struct {
		name string
		do   func(tab *mapTabWidget)
	}{
		{"initial view", func(*mapTabWidget) {}},
		{"zoom out", func(tab *mapTabWidget) { scroll(tab, center, -mapScrollZoomStep) }},
		{"zoom out again", func(tab *mapTabWidget) { scroll(tab, center, -mapScrollZoomStep) }},
		{"zoom in", func(tab *mapTabWidget) { scroll(tab, center, mapScrollZoomStep) }},
		{"drag right", func(tab *mapTabWidget) { tab.handleMapDrag(center, fyne.Delta{DX: mapDragPanThreshold}) }},
		{"drag back and down", func(tab *mapTabWidget) {
			tab.handleMapDrag(center, fyne.Delta{DX: -mapDragPanThreshold, DY: mapDragPanThreshold})
		}},
		{"drag up", func(tab *mapTabWidget) { tab.handleMapDrag(center, fyne.Delta{DY: -mapDragPanThreshold}) }},
		{"zoom out three times", func(tab *mapTabWidget) { scroll(tab, center, -3*mapScrollZoomStep) }},
		{"zoom in toward a corner", func(tab *mapTabWidget) { scroll(tab, fyne.NewPos(250, 200), mapScrollZoomStep) }},
		{"center", func(tab *mapTabWidget) {
			tab.centerToPreferred(tab.viewState.Zoom)
			tab.renderMarkers()
		}},
		{"zoom to the maximum", func(tab *mapTabWidget) {
			tab.centerToPreferred(19)
			tab.renderMarkers()
		}},
		{"whole world", func(tab *mapTabWidget) {
			tab.centerToPreferred(0)
			tab.renderMarkers()
		}},
		{"far outside the world and back", func(tab *mapTabWidget) {
			tab.handleMapDrag(center, fyne.Delta{DX: 5 * mapDragPanThreshold, DY: -5 * mapDragPanThreshold})
			drawMapTiles(t, tab, 1)
			tab.handleMapDrag(center, fyne.Delta{DX: -5 * mapDragPanThreshold, DY: 5 * mapDragPanThreshold})
		}},
	}

	for _, scale := range []float32{1, 1.25, 1.5, 1.75, 2} {
		t.Run(fmt.Sprintf("scale %v", scale), func(t *testing.T) {
			baseMap := xwidget.NewMapWithOptions(
				// The widget caches tiles by URL for the whole process, so don't share them with other tests.
				xwidget.WithTileSource("https://red-dot.test/%d/%d/%d.png"),
				xwidget.WithZoomButtons(false),
				xwidget.WithScrollButtons(false),
				xwidget.WithHTTPClient(&http.Client{Transport: redDotTiles{node: node}}),
			)
			tab := newMapTabWidget(baseMap, nil)
			tab.setNodes([]domain.Node{
				{NodeID: "!00000001", Latitude: &node.Latitude, Longitude: &node.Longitude},
			}, true)

			window := fynetest.NewTempWindow(t, tab)
			window.SetPadded(false)
			testCanvas, ok := window.Canvas().(software.WindowlessCanvas)
			if !ok {
				t.Fatalf("test canvas has no scale: %T", window.Canvas())
			}
			testCanvas.SetScale(scale)
			window.Resize(size)
			tab.renderMarkers()

			for _, step := range steps {
				step.do(tab)

				if len(tab.markerLayer.Objects) != 1 {
					t.Fatalf("%s: expected one marker, got %d", step.name, len(tab.markerLayer.Objects))
				}
				marker := tab.markerLayer.Objects[0]
				tip := marker.Position().AddXY(marker.Size().Width/2, marker.Size().Height)
				dot, ok := findRedDot(drawMapTiles(t, tab, scale))
				if !ok {
					t.Errorf("%s: the tile with the node is not drawn, marker is at %v", step.name, tip)

					continue
				}
				dx := float64(tip.X - dot.X/scale)
				dy := float64(tip.Y - dot.Y/scale)
				if math.Abs(dx) > 2 || math.Abs(dy) > 2 {
					t.Errorf("%s (view %+v): marker is off by %.0f, %.0f", step.name, tab.viewState, dx, dy)
				}
			}
		})
	}
}

// drawMapTiles returns the tiles as the map widget draws them, without the markers.
func drawMapTiles(t *testing.T, tab *mapTabWidget, scale float32) *image.NRGBA {
	t.Helper()
	for _, object := range fynetest.WidgetRenderer(tab.mapWidget).Objects() {
		stack, ok := object.(*fyne.Container)
		if !ok || len(stack.Objects) == 0 {
			continue
		}
		if raster, ok := stack.Objects[0].(*canvas.Raster); ok {
			size := tab.mapWidget.Size()

			tiles, ok := raster.Generator(int(size.Width*scale), int(size.Height*scale)).(*image.NRGBA)
			if !ok {
				t.Fatal("the map widget draws an unexpected image type")
			}

			return tiles
		}
	}
	t.Fatal("the map widget has no raster")

	return nil
}

func findRedDot(img *image.NRGBA) (fyne.Position, bool) {
	var sumX, sumY, count int
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 0xc0 && img.Pix[i+1] < 0x40 && img.Pix[i+3] > 0x80 {
			sumX += i % img.Stride / 4
			sumY += i / img.Stride
			count++
		}
	}
	if count == 0 {
		return fyne.Position{}, false
	}

	return fyne.NewPos(float32(sumX)/float32(count), float32(sumY)/float32(count)), true
}

// redDotTiles serves white tiles with a red dot at the position of the node.
type redDotTiles struct {
	node mapCoordinate
}

func (r redDotTiles) RoundTrip(req *http.Request) (*http.Response, error) {
	var zoom, x, y int
	if _, err := fmt.Sscanf(req.URL.Path, "/%d/%d/%d.png", &zoom, &x, &y); err != nil {
		return nil, fmt.Errorf("parse tile path %q: %w", req.URL.Path, err)
	}
	tile := image.NewNRGBA(image.Rect(0, 0, mapTileSize, mapTileSize))
	draw.Draw(tile, tile.Bounds(), image.White, image.Point{}, draw.Src)
	tileX, tileY := latLonToTile(r.node, zoom)
	dotX := int(math.Round((tileX - float64(x)) * mapTileSize))
	dotY := int(math.Round((tileY - float64(y)) * mapTileSize))
	dot := image.Rect(dotX-4, dotY-4, dotX+4, dotY+4)
	draw.Draw(tile, dot, image.NewUniform(color.NRGBA{R: 255, A: 255}), image.Point{}, draw.Src)

	var body bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&body, tile); err != nil {
		return nil, fmt.Errorf("encode tile: %w", err)
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"image/png"}},
		Body:       io.NopCloser(&body),
		Request:    req,
	}, nil
}
