package app

import "testing"

func TestLoRaSlotAfter(t *testing.T) {
	radio := NodeLoRaSettings{Region: 1, UsePreset: true, ModemPreset: 0, Bandwidth: 250, ChannelNum: 5}
	with := func(change func(*NodeLoRaSettings)) NodeLoRaSettings {
		out := radio
		change(&out)

		return out
	}
	otherRegion := with(func(s *NodeLoRaSettings) { s.Region, s.ChannelNum = 2, 0 })
	custom := with(func(s *NodeLoRaSettings) { s.UsePreset, s.ChannelNum = false, 9 })

	cases := []struct {
		name          string
		before, after NodeLoRaSettings
		want          uint32
	}{
		{"same grid keeps a typed slot", radio, with(func(s *NodeLoRaSettings) { s.ChannelNum = 7 }), 7},
		{"new region", radio, with(func(s *NodeLoRaSettings) { s.Region = 2 }), 0},
		{"new preset", radio, with(func(s *NodeLoRaSettings) { s.ModemPreset = 4 }), 0},
		{"custom modem", radio, with(func(s *NodeLoRaSettings) { s.UsePreset = false }), 0},
		{"new bandwidth", custom, with(func(s *NodeLoRaSettings) { s.UsePreset, s.Bandwidth, s.ChannelNum = false, 125, 9 }), 0},
		{"bandwidth is unused with a preset", radio, with(func(s *NodeLoRaSettings) { s.Bandwidth = 125 }), 5},
		{"preset is unused without one", custom, with(func(s *NodeLoRaSettings) { s.UsePreset, s.ModemPreset, s.ChannelNum = false, 4, 9 }), 9},
		{"back to the node's values", otherRegion, with(func(s *NodeLoRaSettings) { s.ChannelNum = 0 }), 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LoRaSlotAfter(tc.before, tc.after, radio); got != tc.want {
				t.Errorf("slot %d, want %d", got, tc.want)
			}
		})
	}
}
