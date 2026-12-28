package app

import (
	"path/filepath"
	"testing"

	"github.com/skobkin/meshgo/internal/config"
)

func TestRuntimeRememberMapViewport_PersistsConfig(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	rt := &Runtime{
		Core: RuntimeCore{
			Paths: Paths{ConfigFile: configPath},
			Config: config.AppConfig{
				Connection: config.ConnectionConfig{
					Transport: config.TransportIP,
					Host:      "192.168.1.1",
				},
			},
		},
	}

	rt.RememberMapViewport(12, 51.5, -0.125)

	if !rt.Core.Config.UI.MapViewport.Set {
		t.Fatalf("expected map viewport flag to be set")
	}
	if rt.Core.Config.UI.MapViewport.Zoom != 12 || rt.Core.Config.UI.MapViewport.Latitude != 51.5 || rt.Core.Config.UI.MapViewport.Longitude != -0.125 {
		t.Fatalf("unexpected runtime map viewport: %+v", rt.Core.Config.UI.MapViewport)
	}

	saved, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if !saved.UI.MapViewport.Set {
		t.Fatalf("expected saved map viewport flag to be set")
	}
	if saved.UI.MapViewport.Zoom != 12 || saved.UI.MapViewport.Latitude != 51.5 || saved.UI.MapViewport.Longitude != -0.125 {
		t.Fatalf("unexpected saved viewport: %+v", saved.UI.MapViewport)
	}
}
