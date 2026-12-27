package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The only test that lists the icons: it pins their order and stored keys.
func TestApplicationIcons_Table(t *testing.T) {
	want := []ApplicationIconInfo{
		{ID: "receiver", Name: "Receiver"},
		{ID: "antenna", Name: "Antenna"},
		{ID: "wave", Name: "Wave"},
		{ID: "cell", Name: "Cell"},
		{ID: "signal", Name: "Signal"},
	}
	if got := ApplicationIcons(); !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	if DefaultApplicationIcon != ApplicationIconReceiver {
		t.Fatalf("expected Receiver as default, got %q", DefaultApplicationIcon)
	}
}

func TestApplicationIcons_CallerCannotChangeTable(t *testing.T) {
	icons := ApplicationIcons()
	want := icons[0]
	icons[0] = ApplicationIconInfo{ID: "changed", Name: "Changed"}

	if got := ApplicationIcons()[0]; got != want {
		t.Fatalf("table was changed: %v", got)
	}
}

func TestNormalizeApplicationIcon(t *testing.T) {
	for _, icon := range ApplicationIcons() {
		if got := NormalizeApplicationIcon(icon.ID); got != icon.ID {
			t.Errorf("%q: got %q", icon.ID, got)
		}
	}
	for _, value := range []ApplicationIcon{"", "unknown", "Receiver", " wave", "../wave"} {
		if got := NormalizeApplicationIcon(value); got != DefaultApplicationIcon {
			t.Errorf("%q: expected default, got %q", value, got)
		}
	}
}

func TestApplicationIconLoad(t *testing.T) {
	tests := []struct {
		name string
		raw  string // no file when empty
	}{
		{name: "new install"},
		{name: "old config without ui", raw: `{"connection":{"host":"node"}}`},
		{name: "old config without the key", raw: `{"ui":{"autostart":{"enabled":true}}}`},
		{name: "empty value", raw: `{"ui":{"application_icon":""}}`},
		{name: "unknown value", raw: `{"ui":{"application_icon":"unknown"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tc.raw != "" {
				if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
					t.Fatalf("write config: %v", err)
				}
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("load config: %v", err)
			}
			if cfg.UI.ApplicationIcon != DefaultApplicationIcon {
				t.Fatalf("expected default, got %q", cfg.UI.ApplicationIcon)
			}
		})
	}
}

func TestApplicationIconPersistence(t *testing.T) {
	for _, icon := range ApplicationIcons() {
		path := filepath.Join(t.TempDir(), "config.json")
		cfg := Default()
		cfg.Connection.Host = "192.168.1.10"
		cfg.UI.ApplicationIcon = icon.ID
		if err := Save(path, cfg); err != nil {
			t.Fatalf("save config: %v", err)
		}

		// #nosec G304 -- a file in the test directory.
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read config: %v", err)
		}
		var stored struct {
			UI map[string]any `json:"ui"`
		}
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatalf("decode config: %v", err)
		}
		if got := stored.UI["application_icon"]; got != string(icon.ID) {
			t.Errorf("stored %v for %q", got, icon.ID)
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		if loaded.UI.ApplicationIcon != icon.ID {
			t.Errorf("expected %q, got %q", icon.ID, loaded.UI.ApplicationIcon)
		}
	}
}
