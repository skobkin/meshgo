package ui

import (
	"math"
	"slices"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const mapOutlierThreshold = 3.5

func nodeCoordinate(node domain.Node) (mapwidgets.Coordinate, bool) {
	if node.Latitude == nil || node.Longitude == nil {
		return mapwidgets.Coordinate{}, false
	}
	coordinate := mapwidgets.Coordinate{Latitude: *node.Latitude, Longitude: *node.Longitude}
	if !coordinate.Valid() {
		return mapwidgets.Coordinate{}, false
	}

	return coordinate, true
}

// chooseMapCenter is the own node's place, or the middle of the nodes.
func chooseMapCenter(nodes []domain.Node, localNodeID string) (mapwidgets.Coordinate, bool) {
	localNodeID = strings.TrimSpace(localNodeID)
	var all []mapwidgets.Coordinate
	for _, node := range nodes {
		coordinate, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		all = append(all, coordinate)
		if localNodeID != "" && node.NodeID == localNodeID {
			return coordinate, true
		}
	}

	return robustClusterCenter(all)
}

// robustClusterCenter is the median of the places, without the far outliers.
func robustClusterCenter(points []mapwidgets.Coordinate) (mapwidgets.Coordinate, bool) {
	if len(points) == 0 {
		return mapwidgets.Coordinate{}, false
	}

	center := medianCoordinate(points)
	if len(points) < 4 {
		return center, true
	}

	distances := make([]float64, 0, len(points))
	for _, point := range points {
		distances = append(distances, mapwidgets.DistanceMeters(center, point))
	}
	distMedian := medianFloat64(distances)
	absDev := make([]float64, 0, len(points))
	for _, distance := range distances {
		absDev = append(absDev, math.Abs(distance-distMedian))
	}
	mad := medianFloat64(absDev)
	if mad <= 0 {
		return center, true
	}

	maxDistance := distMedian + mapOutlierThreshold*mad
	filtered := make([]mapwidgets.Coordinate, 0, len(points))
	for i, point := range points {
		if distances[i] <= maxDistance {
			filtered = append(filtered, point)
		}
	}
	if len(filtered) == 0 {
		return center, true
	}

	return medianCoordinate(filtered), true
}

func medianCoordinate(points []mapwidgets.Coordinate) mapwidgets.Coordinate {
	latitudes := make([]float64, 0, len(points))
	longitudes := make([]float64, 0, len(points))
	for _, point := range points {
		latitudes = append(latitudes, point.Latitude)
		longitudes = append(longitudes, point.Longitude)
	}

	return mapwidgets.Coordinate{Latitude: medianFloat64(latitudes), Longitude: medianFloat64(longitudes)}
}

func medianFloat64(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}

	return (sorted[mid-1] + sorted[mid]) / 2
}
