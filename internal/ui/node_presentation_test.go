package ui

import (
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNodeIdentity(t *testing.T) {
	yes := true
	const id = "!AbC123"
	for _, tc := range []struct {
		name            string
		node            domain.Node
		localID         string
		want            nodeIdentityView
		title, subtitle string
	}{
		{
			name:  "both names",
			node:  domain.Node{NodeID: id, ShortName: " ab ", LongName: " Alpha "},
			want:  nodeIdentityView{ShortName: "ab", LongName: "Alpha", ID: id},
			title: "Alpha", subtitle: id,
		},
		{
			name:  "short name only",
			node:  domain.Node{NodeID: id, ShortName: "ab"},
			want:  nodeIdentityView{ShortName: "ab", ID: id},
			title: "ab", subtitle: id,
		},
		{
			name:  "long name only",
			node:  domain.Node{NodeID: id, LongName: "Alpha"},
			want:  nodeIdentityView{LongName: "Alpha", ID: id},
			title: "Alpha", subtitle: id,
		},
		{
			name:  "unnamed",
			node:  domain.Node{NodeID: id, ShortName: " "},
			want:  nodeIdentityView{ID: id},
			title: id,
		},
		{
			name:  "flags",
			node:  domain.Node{NodeID: id, IsFavorite: &yes, IsUnmessageable: &yes},
			want:  nodeIdentityView{ID: id, Infra: true, Favorite: true},
			title: id,
		},
		{
			name:    "local is never a favorite",
			node:    domain.Node{NodeID: id, IsFavorite: &yes},
			localID: id,
			want:    nodeIdentityView{ID: id, Local: true},
			title:   id,
		},
		{
			name:    "IDs differing in case",
			node:    domain.Node{NodeID: id},
			localID: "!abc123",
			want:    nodeIdentityView{ID: id},
			title:   id,
		},
	} {
		got := nodeIdentity(tc.node, tc.localID)
		if got != tc.want || got.title() != tc.title || got.subtitle() != tc.subtitle {
			t.Errorf("%s: got %+v, title %q, subtitle %q", tc.name, got, got.title(), got.subtitle())
		}
	}
}

func TestNodeEnumText(t *testing.T) {
	for raw, want := range map[string]string{
		"":                 "—",
		"  ":               "—",
		"CLIENT":           "CLIENT",
		"HELTEC_MESH_NODE": "HELTEC MESH NODE",
		"_PRIVATE_":        "PRIVATE",
		" heltec v3 ":      "heltec v3",
		"T_LORA_V2_1_1P6":  "T LORA V2 1 1P6",
	} {
		if got := nodeEnumText(raw); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

func TestNodePower(t *testing.T) {
	level := func(v uint32) *uint32 { return &v }
	for _, tc := range []struct {
		level       *uint32
		want        nodePowerView
		short, long string
	}{
		{nil, nodePowerView{Kind: nodePowerUnknown}, "—", "—"},
		{level(0), nodePowerView{Kind: nodePowerPercent, Low: true}, "0%", "0%"},
		{level(20), nodePowerView{Kind: nodePowerPercent, Percent: 20, Low: true}, "20%", "20%"},
		{level(21), nodePowerView{Kind: nodePowerPercent, Percent: 21}, "21%", "21%"},
		{level(100), nodePowerView{Kind: nodePowerPercent, Percent: 100}, "100%", "100%"},
		{level(101), nodePowerView{Kind: nodePowerExternal}, "Ext.", "External"},
	} {
		got := nodePower(tc.level)
		if got != tc.want || got.short() != tc.short || got.long() != tc.long {
			t.Errorf("%v: got %+v, %q, %q", tc.level, got, got.short(), got.long())
		}
	}
}

func TestNodeSignal(t *testing.T) {
	rssi := func(v int) *int { return &v }
	snr := func(v float64) *float64 { return &v }
	const (
		good = nodeColorGood
		fair = nodeColorFair
		bad  = nodeColorBad
	)
	for _, tc := range []struct {
		name string
		rssi *int
		snr  *float64
		want nodeSignalReading
		raw  string
	}{
		{name: "unknown"},
		{
			name: "rated", rssi: rssi(-112), snr: snr(-10.75),
			want: nodeSignalReading{
				Quality: domain.SignalFair, Label: "Fair", Color: fair,
				RSSI: "-112 dBm", RSSIColor: good, SNR: "-10.75 dB", SNRColor: fair,
			},
			raw: "-112 dBm · -10.75 dB",
		},
		{
			name: "zero SNR", rssi: rssi(-127), snr: snr(0),
			want: nodeSignalReading{
				Quality: domain.SignalBad, Label: "Bad", Color: bad,
				RSSI: "-127 dBm", RSSIColor: bad, SNR: "0.00 dB", SNRColor: good,
			},
			raw: "-127 dBm · 0.00 dB",
		},
		{
			name: "RSSI alone", rssi: rssi(-100),
			want: nodeSignalReading{RSSI: "-100 dBm", RSSIColor: good},
			raw:  "-100 dBm",
		},
		{
			name: "zero RSSI is missing", rssi: rssi(0), snr: snr(5),
			want: nodeSignalReading{SNR: "5.00 dB", SNRColor: good},
			raw:  "5.00 dB",
		},
	} {
		got := nodeSignal(tc.rssi, tc.snr)
		if got != tc.want || got.raw() != tc.raw {
			t.Errorf("%s: got %+v, raw %q", tc.name, got, got.raw())
		}
	}
}

func TestNodeAgeText(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		lastHeard time.Time
		want      string
	}{
		{time.Time{}, "—"},
		{now, "1 min"},
		{now.Add(time.Hour), "1 min"},
		{now.Add(-59 * time.Minute), "59 min"},
		{now.Add(-time.Hour), "1 hour"},
		{now.Add(-24 * time.Hour), "1 day"},
		{now.Add(-72 * time.Hour), "3 days"},
	} {
		if got := nodeAgeText(tc.lastHeard, now); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.lastHeard, got, tc.want)
		}
	}
}
