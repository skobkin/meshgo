package mqttproxy

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func mqttSetup(config *generated.ModuleConfig_MQTTConfig, downlink ...string) *radio.MQTTProxySetup {
	return &radio.MQTTProxySetup{NodeNum: 0xa1b2c3d4, Config: config, DownlinkChannels: downlink}
}

func TestRequested(t *testing.T) {
	tests := map[string]struct {
		setup *radio.MQTTProxySetup
		want  bool
	}{
		"both flags":  {mqttSetup(&generated.ModuleConfig_MQTTConfig{Enabled: true, ProxyToClientEnabled: true}), true},
		"only MQTT":   {mqttSetup(&generated.ModuleConfig_MQTTConfig{Enabled: true}), false},
		"only proxy":  {mqttSetup(&generated.ModuleConfig_MQTTConfig{ProxyToClientEnabled: true}), false},
		"no config":   {mqttSetup(nil), false},
		"no setup":    {nil, false},
		"empty setup": {mqttSetup(&generated.ModuleConfig_MQTTConfig{}), false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := requested(tt.setup); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewBrokerSettings(t *testing.T) {
	const defaultServer = "mqtt.meshtastic.org:8883"
	tests := map[string]struct {
		address string
		tls     bool
		want    string
		wantTLS bool
		wantErr bool
	}{
		"host":                    {address: "broker.lan", want: "broker.lan:1883"},
		"host with TLS":           {address: "broker.lan", tls: true, want: "broker.lan:8883", wantTLS: true},
		"port":                    {address: "broker.lan:2000", want: "broker.lan:2000"},
		"port with TLS":           {address: "broker.lan:2000", tls: true, want: "broker.lan:2000", wantTLS: true},
		"spaces around":           {address: " broker.lan ", want: "broker.lan:1883"},
		"IPv4":                    {address: "10.0.0.2", want: "10.0.0.2:1883"},
		"IPv6":                    {address: "::1", want: "[::1]:1883"},
		"IPv6 in brackets":        {address: "[::1]", want: "[::1]:1883"},
		"IPv6 with a port":        {address: "[::1]:2000", want: "[::1]:2000"},
		"mqtt scheme":             {address: "mqtt://broker.lan", tls: true, want: "broker.lan:1883"},
		"tcp scheme":              {address: "tcp://broker.lan:2000", want: "broker.lan:2000"},
		"mqtts scheme":            {address: "MQTTS://broker.lan", want: "broker.lan:8883", wantTLS: true},
		"ssl scheme":              {address: "ssl://broker.lan", want: "broker.lan:8883", wantTLS: true},
		"tls scheme":              {address: "tls://[::1]:2000", want: "[::1]:2000", wantTLS: true},
		"other scheme":            {address: "ws://broker.lan", wantErr: true},
		"no host":                 {address: "mqtt://", wantErr: true},
		"only a port":             {address: ":1883", wantErr: true},
		"only spaces":             {address: "  ", wantErr: true},
		"space inside":            {address: "broker lan", wantErr: true},
		"path":                    {address: "broker.lan/mqtt", wantErr: true},
		"port 0":                  {address: "broker.lan:0", wantErr: true},
		"port too large":          {address: "broker.lan:65536", wantErr: true},
		"port not a number":       {address: "broker.lan:mqtt", wantErr: true},
		"port missing":            {address: "broker.lan:", wantErr: true},
		"broken IPv6":             {address: "[::1", wantErr: true},
		"too many colons":         {address: "broker.lan:1:2", wantErr: true},
		"login":                   {address: "mqtt://user:secret@broker.lan", wantErr: true}, //nolint:gosec // not a real login
		"login without scheme":    {address: "user:secret@broker.lan", wantErr: true},
		"default server, empty":   {address: "", want: defaultServer, wantTLS: true},
		"default server, by name": {address: "MQTT.meshtastic.org", want: defaultServer, wantTLS: true},
		"default server, port":    {address: "mqtt.meshtastic.org:1883", want: defaultServer, wantTLS: true},
		"default server, mqtt":    {address: "mqtt://mqtt.meshtastic.org", want: defaultServer, wantTLS: true},
		"default server, tcp":     {address: "tcp://mqtt.meshtastic.org:1883", want: defaultServer, wantTLS: true},
		"default server, TLS on":  {address: "mqtt.meshtastic.org", tls: true, want: defaultServer, wantTLS: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _, _, err := newBrokerSettings(mqttSetup(&generated.ModuleConfig_MQTTConfig{
				Address: tt.address, TlsEnabled: tt.tls, Username: "me", Password: "mine",
			}))
			if tt.wantErr {
				if !errors.Is(err, errBadAddress) {
					t.Fatalf("got %v, %v", got, err)
				}
				if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), ".lan") {
					t.Fatalf("the error shows the address: %v", err)
				}

				return
			}
			if err != nil {
				t.Fatalf("settings: %v", err)
			}
			if got.Address != tt.want || got.TLS != tt.wantTLS || got.NodeNum != 0xa1b2c3d4 {
				t.Errorf("got %+v, want %s, TLS %v", got, tt.want, tt.wantTLS)
			}
			wantUser, wantPassword := "me", "mine"
			if tt.address == "" {
				wantUser, wantPassword = "meshdev", "large4cats"
			}
			if got.Username != wantUser || got.Password != wantPassword {
				t.Errorf("login: got %s/%s, want %s/%s", got.Username, got.Password, wantUser, wantPassword)
			}
		})
	}
}

func TestTopicFilters(t *testing.T) {
	tests := map[string]struct {
		root     string
		channels []string
		want     []string
		skipped  int
		wantErr  bool
	}{
		"default root": {
			channels: []string{"LongFast"},
			want:     []string{"msh/2/e/LongFast/+", "msh/2/e/PKI/+"},
		},
		"own root": {
			root: "home/mesh", channels: []string{"Friends", "Alpha"},
			want: []string{"home/mesh/2/e/Alpha/+", "home/mesh/2/e/Friends/+", "home/mesh/2/e/PKI/+"},
		},
		"no channels": {},
		"same names": {
			channels: []string{"A", "A"},
			want:     []string{"msh/2/e/A/+", "msh/2/e/PKI/+"},
		},
		"a channel called PKI": {
			channels: []string{"PKI"},
			want:     []string{"msh/2/e/PKI/+"},
		},
		"names which can't be used": {
			channels: []string{"", "a+b", "c#", "in/out ", "Ok"},
			want:     []string{"msh/2/e/Ok/+", "msh/2/e/PKI/+", "msh/2/e/in/out /+"},
			skipped:  3,
		},
		"only skipped": {channels: []string{""}, want: []string{"msh/2/e/PKI/+"}, skipped: 1},
		"root with +":  {root: "a/+", channels: []string{"A"}, wantErr: true},
		"root with #":  {root: "#", wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, root, skipped, err := newBrokerSettings(mqttSetup(&generated.ModuleConfig_MQTTConfig{Root: tt.root}, tt.channels...))
			if tt.wantErr {
				if !errors.Is(err, errBadRootTopic) {
					t.Fatalf("got %v", err)
				}

				return
			}
			if err != nil {
				t.Fatalf("settings: %v", err)
			}
			wantRoot := tt.root
			if wantRoot == "" {
				wantRoot = "msh"
			}
			if root != wantRoot {
				t.Errorf("root: got %q, want %q", root, wantRoot)
			}
			if !slices.Equal(got.Filters, tt.want) || skipped != tt.skipped {
				t.Fatalf("got %q, skipped %d; want %q, skipped %d", got.Filters, skipped, tt.want, tt.skipped)
			}
		})
	}
}

func TestBrokerSettingsEqual(t *testing.T) {
	base := brokerSettings{Address: "a:1", Username: "u", Password: "p", Filters: []string{"x"}, NodeNum: 1}
	same := base
	same.Filters = []string{"x"}
	if !base.equal(same) {
		t.Fatal("the same settings differ")
	}
	for name, change := range map[string]func(*brokerSettings){
		"address":  func(s *brokerSettings) { s.Address = "b:1" },
		"TLS":      func(s *brokerSettings) { s.TLS = true },
		"username": func(s *brokerSettings) { s.Username = "v" },
		"password": func(s *brokerSettings) { s.Password = "q" },
		"filters":  func(s *brokerSettings) { s.Filters = []string{"x", "y"} },
		"node":     func(s *brokerSettings) { s.NodeNum = 2 },
	} {
		other := base
		change(&other)
		if base.equal(other) {
			t.Errorf("a changed %s was not noticed", name)
		}
	}
}
