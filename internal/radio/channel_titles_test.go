package radio

import "testing"

func TestModemPresetTitleNewPresets(t *testing.T) {
	for preset, want := range map[int32]string{14: "TinyFast", 15: "TinySlow", 16: "MediumTurbo"} {
		if got := ModemPresetTitle(true, preset); got != want {
			t.Errorf("preset %d: got %q, want %q", preset, got, want)
		}
	}
}
