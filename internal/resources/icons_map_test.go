package resources

import (
	"bytes"
	"image"
	"image/color"
	"regexp"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/software"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

var allMapMarkerShapes = []MapMarkerShape{
	MapMarkerDefault,
	MapMarkerClient,
	MapMarkerClientBase,
	MapMarkerClientMute,
	MapMarkerRouter,
	MapMarkerRouterLate,
}

func TestMapMarkerIcon_RecoloredAndUniquelyNamed(t *testing.T) {
	fill := color.NRGBA{R: 0x4f, G: 0xbc, B: 0x6a, A: 0xff}
	border := color.NRGBA{R: 0x2f, G: 0x81, B: 0x42, A: 0xff}
	hexAttr := regexp.MustCompile(`#[0-9a-fA-F]+`)
	names := map[string]bool{}

	for _, shape := range allMapMarkerShapes {
		res := MapMarkerIcon(shape, fill, border)
		for _, banned := range []string{"stroke", "mask"} {
			if bytes.Contains(res.Content(), []byte(banned)) {
				t.Errorf("%s: artwork has a %s", shape, banned)
			}
		}
		found := map[string]bool{}
		for _, hex := range hexAttr.FindAllString(string(res.Content()), -1) {
			found[hex] = true
		}
		if !found["#4FBC6A"] || !found["#2F8142"] || !found["#FFFFFF"] || len(found) != 3 {
			t.Errorf("%s: unexpected colours %v", shape, found)
		}
		if again := MapMarkerIcon(shape, fill, border); again != res {
			t.Errorf("%s: resource is not cached", shape)
		}
		for _, other := range []fyne.Resource{res, MapMarkerIcon(shape, border, fill), MapMarkerIcon(shape, fill, fill)} {
			names[other.Name()] = true
		}
	}
	if want := 3 * len(allMapMarkerShapes); len(names) != want {
		t.Errorf("expected %d names, got %d", want, len(names))
	}
}

func TestMapMarkerIcon_SwappedColors(t *testing.T) {
	// The new fill is the placeholder of the border and the other way round.
	fill := color.NRGBA{R: 0x0b, G: 0x3f, B: 0x97, A: 0xff}
	border := color.NRGBA{R: 0x1f, G: 0x6a, B: 0xe5, A: 0xff}
	original := MapMarkerIcon(MapMarkerDefault, border, fill).Content()
	swapped := MapMarkerIcon(MapMarkerDefault, fill, border).Content()

	if bytes.Count(swapped, []byte(mapMarkerFill)) != bytes.Count(original, []byte(mapMarkerBorder)) ||
		bytes.Count(swapped, []byte(mapMarkerBorder)) != bytes.Count(original, []byte(mapMarkerFill)) {
		t.Errorf("colours are not swapped:\n%s", swapped)
	}
}

func TestMapMarkerIcon_Renders(t *testing.T) {
	test.NewTempApp(t)
	fill := color.NRGBA{R: 0x1f, G: 0x6a, B: 0xe5, A: 0xff}
	border := color.NRGBA{R: 0x0b, G: 0x3f, B: 0x97, A: 0xff}

	for _, shape := range allMapMarkerShapes {
		img := canvas.NewImageFromResource(MapMarkerIcon(shape, fill, border))
		img.SetMinSize(img.MinSize().AddWidthHeight(60, 84))
		rendered := software.Render(img, theme.DefaultTheme())
		counts := map[color.NRGBA]int{}
		for _, p := range pixels(rendered) {
			counts[p]++
		}
		white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
		if counts[fill] == 0 || counts[border] == 0 || counts[white] == 0 {
			t.Errorf("%s: fill %d, border %d, white %d pixels", shape, counts[fill], counts[border], counts[white])
		}
	}
}

func pixels(img image.Image) []color.NRGBA {
	var out []color.NRGBA
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			out = append(out, color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA))
		}
	}

	return out
}

func TestMapMarkerShapeForRole(t *testing.T) {
	for role, want := range map[string]MapMarkerShape{
		"ROUTER":        MapMarkerRouter,
		"REPEATER":      MapMarkerRouter,
		"ROUTER_LATE":   MapMarkerRouterLate,
		"CLIENT":        MapMarkerClient,
		"CLIENT_BASE":   MapMarkerClientBase,
		"CLIENT_MUTE":   MapMarkerClientMute,
		"CLIENT_HIDDEN": MapMarkerDefault,
		"TRACKER":       MapMarkerDefault,
		"":              MapMarkerDefault,
	} {
		if got := MapMarkerShapeForRole(role); got != want {
			t.Errorf("role %q: got %s, want %s", role, got, want)
		}
	}
}

func TestMapMarkerIcon_UnknownShape(t *testing.T) {
	got := MapMarkerIcon("nope", color.Black, color.White)
	if want := MapMarkerIcon(MapMarkerDefault, color.Black, color.White); got != want {
		t.Errorf("expected the default pin, got %q", got.Name())
	}
}
