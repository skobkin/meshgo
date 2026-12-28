package resources

import (
	"embed"
	"fmt"
	"image/color"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
)

// MapMarkerShape identifies a map pin artwork.
type MapMarkerShape string

const (
	MapMarkerDefault    MapMarkerShape = "default"
	MapMarkerClient     MapMarkerShape = "client"
	MapMarkerClientBase MapMarkerShape = "client_base"
	MapMarkerClientMute MapMarkerShape = "client_mute"
	MapMarkerRouter     MapMarkerShape = "router"
	MapMarkerRouterLate MapMarkerShape = "router_late"
)

// The colors the artwork is drawn in, replaced when a pin is painted.
const (
	mapMarkerFill   = "#1F6AE5"
	mapMarkerBorder = "#0B3F97"
)

//go:embed ui/map_markers/*.svg
var mapMarkerFiles embed.FS

var (
	mapMarkerMu    sync.Mutex
	mapMarkerCache = map[string]fyne.Resource{}
)

// MapMarkerShapeForRole returns the pin shape for a device role as it is
// stored in a node, which is the protobuf name.
func MapMarkerShapeForRole(role string) MapMarkerShape {
	switch role {
	case "ROUTER", "REPEATER":
		return MapMarkerRouter
	case "ROUTER_LATE":
		return MapMarkerRouterLate
	case "CLIENT":
		return MapMarkerClient
	case "CLIENT_BASE":
		return MapMarkerClientBase
	case "CLIENT_MUTE":
		return MapMarkerClientMute
	default:
		return MapMarkerDefault
	}
}

// MapMarkerIcon paints a pin in opaque fill and border colors. An unknown shape
// gets the default one.
func MapMarkerIcon(shape MapMarkerShape, fill, border color.Color) fyne.Resource {
	content, err := mapMarkerFiles.ReadFile("ui/map_markers/" + string(shape) + ".svg")
	if err != nil {
		return MapMarkerIcon(MapMarkerDefault, fill, border)
	}
	fillHex, borderHex := opaqueHex(fill), opaqueHex(border)
	// Fyne caches rendered images by name.
	name := "map_marker_" + string(shape) + "_" + fillHex[1:] + "_" + borderHex[1:] + ".svg"

	mapMarkerMu.Lock()
	defer mapMarkerMu.Unlock()

	if res, ok := mapMarkerCache[name]; ok {
		return res
	}
	// Both at once, so that a new fill equal to the old border stays a fill.
	painted := strings.NewReplacer(mapMarkerFill, fillHex, mapMarkerBorder, borderHex).Replace(string(content))
	res := fyne.NewStaticResource(name, []byte(painted))
	mapMarkerCache[name] = res

	return res
}

func opaqueHex(c color.Color) string {
	rgb := color.NRGBAModel.Convert(c).(color.NRGBA)

	return fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
}
