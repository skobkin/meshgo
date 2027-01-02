package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppConfigFillMissingDefaults(t *testing.T) {
	cfg := AppConfig{}
	cfg.FillMissingDefaults()

	if cfg.Connection.Transport != TransportIP {
		t.Fatalf("expected default transport %q, got %q", TransportIP, cfg.Connection.Transport)
	}
	if cfg.Connection.SerialBaud != DefaultSerialBaud {
		t.Fatalf("expected default serial baud %d, got %d", DefaultSerialBaud, cfg.Connection.SerialBaud)
	}
	if cfg.Connection.BluetoothTestingEnabled {
		t.Fatalf("expected bluetooth testing to be disabled by default")
	}
	if cfg.Logging.Level != "info" {
		t.Fatalf("expected default log level info, got %q", cfg.Logging.Level)
	}
	if cfg.UI.Autostart.Enabled {
		t.Fatalf("expected autostart to be disabled by default")
	}
	if cfg.UI.Autostart.Mode != AutostartModeNormal {
		t.Fatalf("expected default autostart mode %q, got %q", AutostartModeNormal, cfg.UI.Autostart.Mode)
	}
	if cfg.UI.Messaging.CompactCyrillicEncoding {
		t.Fatalf("expected compact Cyrillic encoding to be disabled by default")
	}
	if cfg.UI.MapDisplay.ShowPrecisionCircles {
		t.Fatalf("expected precision circles to be disabled by default")
	}
	if cfg.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover {
		t.Fatalf("expected precision circles hover-only mode to be disabled by default")
	}
	if cfg.UI.MapDisplay.MapLinkProvider != MapLinkProviderOpenStreetMap {
		t.Fatalf("expected default map link provider %q, got %q", MapLinkProviderOpenStreetMap, cfg.UI.MapDisplay.MapLinkProvider)
	}
	if cfg.Persistence.HistoryLimits.Position == nil || *cfg.Persistence.HistoryLimits.Position != DefaultPositionHistoryLimit {
		t.Fatalf("expected default position history limit %d, got %v", DefaultPositionHistoryLimit, cfg.Persistence.HistoryLimits.Position)
	}
	if cfg.Persistence.HistoryLimits.Telemetry == nil || *cfg.Persistence.HistoryLimits.Telemetry != DefaultTelemetryHistoryLimit {
		t.Fatalf("expected default telemetry history limit %d, got %v", DefaultTelemetryHistoryLimit, cfg.Persistence.HistoryLimits.Telemetry)
	}
	if cfg.Persistence.HistoryLimits.Identity == nil || *cfg.Persistence.HistoryLimits.Identity != DefaultIdentityHistoryLimit {
		t.Fatalf("expected default identity history limit %d, got %v", DefaultIdentityHistoryLimit, cfg.Persistence.HistoryLimits.Identity)
	}
}

func TestCompactCyrillicEncodingPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	cfg.Connection.Host = "192.168.1.10"
	cfg.UI.Messaging.CompactCyrillicEncoding = true

	if err := Save(path, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !loaded.UI.Messaging.CompactCyrillicEncoding {
		t.Fatalf("expected compact Cyrillic encoding to persist")
	}
}

func TestDefaultEnablesNotificationTypes(t *testing.T) {
	cfg := Default()
	if cfg.UI.Notifications.NotifyWhenFocused {
		t.Fatalf("expected notify_when_focused to be disabled by default")
	}
	if !cfg.UI.Notifications.Events.IncomingMessage {
		t.Fatalf("expected incoming message notification to be enabled by default")
	}
	if !cfg.UI.Notifications.Events.NodeDiscovered {
		t.Fatalf("expected node discovered notification to be enabled by default")
	}
	if !cfg.UI.Notifications.Events.ConnectionStatus {
		t.Fatalf("expected connection status notification to be enabled by default")
	}
	if !cfg.UI.Notifications.Events.UpdateAvailable {
		t.Fatalf("expected update available notification to be enabled by default")
	}
	if !cfg.UI.Notifications.Events.Waypoints {
		t.Fatalf("expected waypoint notifications to be on by default")
	}
	if !cfg.UI.Notifications.Events.NodeWarnings {
		t.Fatalf("expected node warning notification to be enabled by default")
	}
}

func TestLoadMissingNotificationsUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := `{
  "connection": {
    "transport": "ip",
    "host": "192.168.0.1"
  },
  "logging": {
    "level": "info",
    "log_to_file": false
  },
  "ui": {
    "last_selected_chat": "",
    "autostart": {
      "enabled": false,
      "mode": "normal"
    },
    "map_viewport": {
      "set": false,
      "zoom": 0,
      "x": 0,
      "y": 0
    }
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.UI.Notifications.NotifyWhenFocused {
		t.Fatalf("expected notify_when_focused to default to false")
	}
	if !cfg.UI.Notifications.Events.IncomingMessage ||
		!cfg.UI.Notifications.Events.NodeDiscovered ||
		!cfg.UI.Notifications.Events.ConnectionStatus ||
		!cfg.UI.Notifications.Events.UpdateAvailable {
		t.Fatalf("expected notification types to default to enabled, got %+v", cfg.UI.Notifications)
	}
	if cfg.UI.MapDisplay.ShowPrecisionCircles {
		t.Fatalf("expected show_precision_circles to default to false")
	}
	if cfg.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover {
		t.Fatalf("expected show_precision_circles_only_on_hover to default to false")
	}
	if cfg.UI.MapDisplay.MapLinkProvider != MapLinkProviderOpenStreetMap {
		t.Fatalf("expected map_link_provider to default to %q, got %q", MapLinkProviderOpenStreetMap, cfg.UI.MapDisplay.MapLinkProvider)
	}
}

func TestLoadPreservesExplicitNotificationFalseValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := `{
  "connection": {
    "transport": "ip",
    "host": "192.168.0.1"
  },
  "logging": {
    "level": "info",
    "log_to_file": false
  },
  "ui": {
    "notifications": {
      "notify_when_focused": false,
      "events": {
        "incoming_message": false,
        "node_discovered": false,
        "connection_status": false,
        "update_available": false
      }
    }
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.UI.Notifications.NotifyWhenFocused {
		t.Fatalf("expected notify_when_focused=false to be preserved")
	}
	if cfg.UI.Notifications.Events.IncomingMessage {
		t.Fatalf("expected incoming_message=false to be preserved")
	}
	if cfg.UI.Notifications.Events.NodeDiscovered {
		t.Fatalf("expected node_discovered=false to be preserved")
	}
	if cfg.UI.Notifications.Events.ConnectionStatus {
		t.Fatalf("expected connection_status=false to be preserved")
	}
	if cfg.UI.Notifications.Events.UpdateAvailable {
		t.Fatalf("expected update_available=false to be preserved")
	}
	// A file written before the key existed.
	if !cfg.UI.Notifications.Events.Waypoints {
		t.Fatalf("expected waypoint notifications to be on by default")
	}
	if !cfg.UI.Notifications.Events.NodeWarnings {
		t.Fatalf("expected a missing node_warnings to default to enabled")
	}
}

func TestLoadLegacyFlatNotificationFieldsAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := `{
  "connection": {
    "transport": "ip",
    "host": "192.168.0.1"
  },
  "ui": {
    "notifications": {
      "notify_when_focused": false,
      "incoming_message": false,
      "node_discovered": false,
      "connection_status": false
    }
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.UI.Notifications.NotifyWhenFocused {
		t.Fatalf("expected notify_when_focused=false to be preserved")
	}
	if !cfg.UI.Notifications.Events.IncomingMessage {
		t.Fatalf("expected legacy incoming_message field to be ignored")
	}
	if !cfg.UI.Notifications.Events.NodeDiscovered {
		t.Fatalf("expected legacy node_discovered field to be ignored")
	}
	if !cfg.UI.Notifications.Events.ConnectionStatus {
		t.Fatalf("expected legacy connection_status field to be ignored")
	}
	if !cfg.UI.Notifications.Events.UpdateAvailable {
		t.Fatalf("expected missing update_available to default to enabled")
	}
}

func TestAppConfigFillMissingDefaultsNormalizesAutostartMode(t *testing.T) {
	cfg := AppConfig{
		UI: UIConfig{
			Autostart: AutostartConfig{
				Enabled: true,
				Mode:    AutostartMode("invalid"),
			},
		},
	}

	cfg.FillMissingDefaults()
	if cfg.UI.Autostart.Mode != AutostartModeNormal {
		t.Fatalf("expected invalid autostart mode to normalize to %q, got %q", AutostartModeNormal, cfg.UI.Autostart.Mode)
	}
}

func TestAppConfigFillMissingDefaultsNormalizesMapViewport(t *testing.T) {
	cfg := AppConfig{
		UI: UIConfig{
			MapViewport: MapViewportConfig{
				Set:  true,
				Zoom: 55,
				X:    10,
				Y:    -4,
			},
		},
	}

	cfg.FillMissingDefaults()
	if !cfg.UI.MapViewport.Set {
		t.Fatalf("expected map viewport to stay set")
	}
	if cfg.UI.MapViewport.Zoom != 19 {
		t.Fatalf("expected zoom to clamp to 19, got %d", cfg.UI.MapViewport.Zoom)
	}
	if cfg.UI.MapViewport.X != 10 || cfg.UI.MapViewport.Y != -4 {
		t.Fatalf("expected pan offsets to remain unchanged")
	}
}

func TestAppConfigFillMissingDefaultsClearsUnsetMapViewport(t *testing.T) {
	cfg := AppConfig{
		UI: UIConfig{
			MapViewport: MapViewportConfig{
				Set:  false,
				Zoom: 9,
				X:    1,
				Y:    2,
			},
		},
	}

	cfg.FillMissingDefaults()
	if cfg.UI.MapViewport.Set {
		t.Fatalf("expected map viewport to remain unset")
	}
	if cfg.UI.MapViewport.Zoom != 0 || cfg.UI.MapViewport.X != 0 || cfg.UI.MapViewport.Y != 0 {
		t.Fatalf("expected unset viewport to normalize to zero values, got %+v", cfg.UI.MapViewport)
	}
}

func TestAppConfigFillMissingDefaultsNormalizesMapDisplay(t *testing.T) {
	cfg := AppConfig{
		UI: UIConfig{
			MapDisplay: MapDisplayConfig{
				ShowPrecisionCircles:            false,
				ShowPrecisionCirclesOnlyOnHover: true,
				MapLinkProvider:                 MapLinkProvider("invalid"),
			},
		},
	}

	cfg.FillMissingDefaults()
	if cfg.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover {
		t.Fatalf("expected hover-only mode to be disabled when circles are disabled")
	}
	if cfg.UI.MapDisplay.MapLinkProvider != MapLinkProviderOpenStreetMap {
		t.Fatalf("expected invalid map link provider to normalize to %q, got %q", MapLinkProviderOpenStreetMap, cfg.UI.MapDisplay.MapLinkProvider)
	}
}

func TestAppConfigFillMissingDefaultsKeepsKnownMapLinkProvider(t *testing.T) {
	knownProviders := []MapLinkProvider{
		MapLinkProviderOpenStreetMap,
		MapLinkProviderKagi,
		MapLinkProviderGoogle,
		MapLinkProviderYandex,
	}

	for _, provider := range knownProviders {
		t.Run(string(provider), func(t *testing.T) {
			cfg := AppConfig{
				UI: UIConfig{
					MapDisplay: MapDisplayConfig{
						ShowPrecisionCircles:            true,
						ShowPrecisionCirclesOnlyOnHover: true,
						MapLinkProvider:                 provider,
					},
				},
			}

			cfg.FillMissingDefaults()
			if cfg.UI.MapDisplay.MapLinkProvider != provider {
				t.Fatalf("expected provider %q to be preserved, got %q", provider, cfg.UI.MapDisplay.MapLinkProvider)
			}
		})
	}
}

func TestAppConfigFillMissingDefaultsEnablesBluetoothTestingForBluetoothTransport(t *testing.T) {
	cfg := AppConfig{
		Connection: ConnectionConfig{
			Transport:               TransportBluetooth,
			BluetoothAddress:        "AA:BB:CC:DD:EE:FF",
			BluetoothTestingEnabled: false,
		},
	}

	cfg.FillMissingDefaults()

	if !cfg.Connection.BluetoothTestingEnabled {
		t.Fatalf("expected bluetooth testing to be enabled when bluetooth transport is selected")
	}
}

func TestAppConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     AppConfig
		wantErr bool
	}{
		{
			name: "valid ip",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport: TransportIP,
					Host:      "192.168.1.10",
				},
			},
		},
		{
			name: "valid ip without host",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport: TransportIP,
				},
			},
		},
		{
			name: "valid serial",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport:  TransportSerial,
					SerialPort: "/dev/ttyACM0",
					SerialBaud: 115200,
				},
			},
		},
		{
			name: "valid serial without port",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport:  TransportSerial,
					SerialBaud: 115200,
				},
			},
		},
		{
			name: "invalid serial with non-positive baud",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport:  TransportSerial,
					SerialPort: "COM3",
					SerialBaud: 0,
				},
			},
			wantErr: true,
		},
		{
			name: "valid bluetooth",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport:        TransportBluetooth,
					BluetoothAddress: "AA:BB:CC:DD:EE:FF",
				},
			},
		},
		{
			name: "valid bluetooth without address",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport: TransportBluetooth,
				},
			},
		},
		{
			name: "unknown transport",
			cfg: AppConfig{
				Connection: ConnectionConfig{
					Transport: TransportType("usb"),
				},
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		err := tc.cfg.Validate()
		if tc.wantErr && err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s: expected no error, got %v", tc.name, err)
		}
	}
}

func TestLoadPreservesTransportField(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	// Create config with new "transport" field
	newConfig := `{
  "connection": {
    "transport": "bluetooth",
    "bluetooth_address": "AA:BB:CC:DD:EE:FF"
  }
}`
	if err := os.WriteFile(configPath, []byte(newConfig), 0o600); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg.Connection.Transport != TransportBluetooth {
		t.Fatalf("expected transport %q, got %q", TransportBluetooth, cfg.Connection.Transport)
	}
}

func TestLoadWithEmptyConnectionSection(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	// Create config with minimal content, no connection section
	minimalConfig := `{}`
	if err := os.WriteFile(configPath, []byte(minimalConfig), 0o600); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	// Should use defaults
	if cfg.Connection.Transport != TransportIP {
		t.Fatalf("expected default transport %q, got %q", TransportIP, cfg.Connection.Transport)
	}
}

func TestLoadMQTTProxySetting(t *testing.T) {
	if !Default().MQTT.AllowProxy {
		t.Error("the proxy is not allowed by default")
	}
	for name, tt := range map[string]struct {
		file string
		want bool
	}{
		"file from before the setting": {`{"logging": {"level": "info"}}`, true},
		"empty section":                {`{"mqtt": {}}`, true},
		"turned off":                   {`{"mqtt": {"allow_proxy": false}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.MQTT.AllowProxy != tt.want {
				t.Fatalf("got %v, want %v", cfg.MQTT.AllowProxy, tt.want)
			}
			cfg.Connection.Host = "node.lan"
			if err := Save(path, cfg); err != nil {
				t.Fatalf("save: %v", err)
			}
			if cfg, err = Load(path); err != nil || cfg.MQTT.AllowProxy != tt.want {
				t.Fatalf("loaded again: %v, %v", cfg.MQTT.AllowProxy, err)
			}
		})
	}
}

func TestLoadActivityBlink(t *testing.T) {
	tests := []struct {
		name string
		json string
		want ActivityBlinkConfig
	}{
		{"no ui settings", `{}`, ActivityBlinkConfig{Connection: true, MQTT: true}},
		{"older config", `{"ui":{"autostart":{"enabled":true}}}`, ActivityBlinkConfig{Connection: true, MQTT: true}},
		{"empty", `{"ui":{"activity_blink":{}}}`, ActivityBlinkConfig{Connection: true, MQTT: true}},
		{"connection off", `{"ui":{"activity_blink":{"connection":false}}}`, ActivityBlinkConfig{MQTT: true}},
		{"mqtt off", `{"ui":{"activity_blink":{"mqtt":false}}}`, ActivityBlinkConfig{Connection: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.json), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.UI.ActivityBlink != tt.want {
				t.Fatalf("got %+v, want %+v", cfg.UI.ActivityBlink, tt.want)
			}
		})
	}
}

func TestSaveKeepsActivityBlink(t *testing.T) {
	for _, want := range []ActivityBlinkConfig{
		{Connection: true, MQTT: true},
		{Connection: true},
		{MQTT: true},
		{},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		cfg := Default()
		cfg.Connection.Host = "192.0.2.10"
		cfg.UI.ActivityBlink = want
		if err := Save(path, cfg); err != nil {
			t.Fatalf("save: %v", err)
		}
		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if loaded.UI.ActivityBlink != want {
			t.Fatalf("got %+v, want %+v", loaded.UI.ActivityBlink, want)
		}
	}
}

func TestConnectionConfigMissingTarget(t *testing.T) {
	tests := map[string]struct {
		cfg     ConnectionConfig
		missing bool
	}{
		"ip":                        {cfg: ConnectionConfig{Transport: TransportIP, Host: "192.0.2.1"}},
		"ip without host":           {cfg: ConnectionConfig{Transport: TransportIP, Host: " ", SerialPort: "COM3"}, missing: true},
		"serial":                    {cfg: ConnectionConfig{Transport: TransportSerial, SerialPort: "COM3"}},
		"serial without port":       {cfg: ConnectionConfig{Transport: TransportSerial, Host: "192.0.2.1"}, missing: true},
		"bluetooth":                 {cfg: ConnectionConfig{Transport: TransportBluetooth, BluetoothAddress: "AA:BB:CC:DD:EE:FF"}},
		"bluetooth without address": {cfg: ConnectionConfig{Transport: TransportBluetooth, BluetoothName: "Demo"}, missing: true},
		// Validate refuses it.
		"unknown transport": {cfg: ConnectionConfig{Transport: "usb"}},
	}
	for name, tt := range tests {
		if err := tt.cfg.MissingTarget(); (err != nil) != tt.missing {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// The settings show it as it is.
func TestConnectionConfigMissingTarget_BluetoothSaysWhatToDo(t *testing.T) {
	err := ConnectionConfig{Transport: TransportBluetooth}.MissingTarget()
	if err == nil || err.Error() != "choose a Bluetooth node first" {
		t.Fatalf("got %v", err)
	}
}

func TestDefaultMapLayers(t *testing.T) {
	want := MapLayersConfig{Connections: MapConnectionsSelected, Waypoints: true, Activity: true}
	if got := Default().UI.MapLayers; got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadMapLayers(t *testing.T) {
	defaults := MapLayersConfig{Connections: MapConnectionsSelected, Waypoints: true, Activity: true}
	with := func(connections MapConnections) MapLayersConfig {
		layers := defaults
		layers.Connections = connections

		return layers
	}
	tests := []struct {
		name string
		json string
		want MapLayersConfig
	}{
		{"older config", `{"ui":{"autostart":{"enabled":true}}}`, defaults},
		{"empty", `{"ui":{"map_layers":{}}}`, defaults},
		{"connections off", `{"ui":{"map_layers":{"connections":"off"}}}`, with(MapConnectionsOff)},
		{"all connections", `{"ui":{"map_layers":{"connections":"all"}}}`, with(MapConnectionsAll)},
		{"unknown connections", `{"ui":{"map_layers":{"connections":"mesh"}}}`, defaults},
		{"empty connections", `{"ui":{"map_layers":{"connections":""}}}`, defaults},
		{
			"switches off", `{"ui":{"map_layers":{"waypoints":false,"activity":false}}}`,
			MapLayersConfig{Connections: MapConnectionsSelected},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.json), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.UI.MapLayers != tt.want {
				t.Fatalf("got %+v, want %+v", cfg.UI.MapLayers, tt.want)
			}
		})
	}
}
