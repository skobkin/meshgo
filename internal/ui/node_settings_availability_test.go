package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/app"
)

func TestAvailabilityNote(t *testing.T) {
	for want, availability := range map[string]app.Availability{
		"":                          {},
		"Requires firmware 2.8.0":   {Reason: app.UnavailableNeedsFirmware, Firmware: app.FirmwareVersion2_8},
		"Removed in firmware 2.8.0": {Reason: app.UnavailableRemoved, Firmware: app.FirmwareVersion2_8},
		"Not supported by firmware": {Reason: app.UnavailableUnsupported},
	} {
		if got := availabilityNote(availability); got != want {
			t.Errorf("availabilityNote(%+v) = %q, want %q", availability, got, want)
		}
	}
}

func TestNodeCapabilitiesOfWithoutTracker(t *testing.T) {
	if version := nodeCapabilitiesOf(RuntimeDependencies{}).FirmwareVersion(); version.Known() {
		t.Fatalf("unexpected version %s", version)
	}
}
