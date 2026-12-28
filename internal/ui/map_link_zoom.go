package ui

import (
	"math"

	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	nodePositionLinkTargetRadiusPx = 90.0
	nodePositionLinkPreciseZoom    = 19
	nodePositionLinkUnknownZoom    = mapDefaultZoom
	nodePositionLinkMinZoom        = 0
	nodePositionLinkMaxZoom        = 19
)

func nodePositionLinkZoomLevel(latitude float64, precisionBits *uint32) int {
	if precisionBits == nil || *precisionBits == 0 {
		return nodePositionLinkUnknownZoom
	}
	if *precisionBits >= 32 {
		return nodePositionLinkPreciseZoom
	}

	radiusMeters, ok := precisionBitsToRadiusMeters(*precisionBits)
	if !ok || radiusMeters <= 0 {
		return nodePositionLinkUnknownZoom
	}

	// The width of a pixel at zoom 0, halved with each level.
	worldPixel := mapwidgets.Viewport{}.MetersPerPixel(latitude, mapwidgets.TileSizeForScale(1))
	zoom := math.Log2(worldPixel / (radiusMeters / nodePositionLinkTargetRadiusPx))
	if math.IsNaN(zoom) || math.IsInf(zoom, 0) {
		return nodePositionLinkUnknownZoom
	}

	return max(nodePositionLinkMinZoom, min(nodePositionLinkMaxZoom, int(math.Floor(zoom))))
}
