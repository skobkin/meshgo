package ui

import (
	"math"
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

func TestChooseMapCenter_PrefersLocalNode(t *testing.T) {
	localLat, localLon := 37.7749, -122.4194
	remoteLat, remoteLon := 52.52, 13.405
	nodes := []domain.Node{
		{NodeID: "!remote", Latitude: &remoteLat, Longitude: &remoteLon},
		{NodeID: "!local", Latitude: &localLat, Longitude: &localLon},
	}

	center, ok := chooseMapCenter(nodes, "!local")
	if !ok || center != (mapwidgets.Coordinate{Latitude: localLat, Longitude: localLon}) {
		t.Fatalf("center %+v, %t", center, ok)
	}
}

func TestRobustClusterCenter_TrimsFarOutlier(t *testing.T) {
	points := []mapwidgets.Coordinate{
		{Latitude: 37.7740, Longitude: -122.4190},
		{Latitude: 37.7750, Longitude: -122.4180},
		{Latitude: 37.7760, Longitude: -122.4200},
		{Latitude: 37.7770, Longitude: -122.4210},
		{Latitude: 60.0000, Longitude: 10.0000},
	}

	center, ok := robustClusterCenter(points)
	if !ok {
		t.Fatal("expected center")
	}
	if math.Abs(center.Latitude-37.7755) > 0.01 || math.Abs(center.Longitude+122.4195) > 0.01 {
		t.Fatalf("unexpected center %+v", center)
	}
}
