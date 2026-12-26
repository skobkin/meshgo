package radio

import (
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestModemPresetTitleNewPresets(t *testing.T) {
	for preset, want := range map[int32]string{14: "TinyFast", 15: "TinySlow", 16: "MediumTurbo"} {
		if got := ModemPresetTitle(true, preset); got != want {
			t.Errorf("preset %d: got %q, want %q", preset, got, want)
		}
	}
}

// The LoRa page hashes a channel's own name even if it equals the preset's one.
func TestChannelTitlesTellsANamedChannel(t *testing.T) {
	for name, want := range map[string]bool{"LongFast": true, " ": false, "": false} {
		list, ok := newChannelTitles().decode(&generated.Channel{
			Role:     generated.Channel_PRIMARY,
			Settings: &generated.ChannelSettings{Name: name},
		})
		if !ok || list.Items[0].Named != want {
			t.Errorf("%q: %+v, want named %v", name, list.Items, want)
		}
	}
}
