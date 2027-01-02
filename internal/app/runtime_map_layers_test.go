package app

import (
	"testing"

	"github.com/skobkin/meshgo/internal/config"
)

func TestRuntimeRememberMapLayers_PersistsConfig(t *testing.T) {
	rt := freshRuntime(t)
	want := config.MapLayersConfig{Connections: config.MapConnectionsAll, Activity: true}

	rt.RememberMapLayers(want)

	if got := rt.CurrentConfig().UI.MapLayers; got != want {
		t.Fatalf("runtime has %+v, want %+v", got, want)
	}
	saved, err := config.Load(rt.Core.Paths.ConfigFile)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if saved.UI.MapLayers != want {
		t.Fatalf("saved %+v, want %+v", saved.UI.MapLayers, want)
	}
}

// A settings page saves the configuration which it was built from, which may
// have older layers.
func TestRuntimeSaveAndApplyConfig_KeepsMapLayers(t *testing.T) {
	rt := freshRuntime(t)
	stale := rt.CurrentConfig()
	want := config.MapLayersConfig{Connections: config.MapConnectionsOff}
	rt.RememberMapLayers(want)

	if err := rt.SaveAndApplyConfig(stale); err != nil {
		t.Fatalf("save: %v", err)
	}

	if got := rt.CurrentConfig().UI.MapLayers; got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
