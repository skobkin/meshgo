package ui

import (
	"fmt"

	"github.com/skobkin/meshgo/internal/app"
)

// nodeCapabilitiesOf returns what is known about the connected node. Without a
// tracker it knows nothing, and everything is available.
func nodeCapabilitiesOf(dep RuntimeDependencies) app.NodeCapabilities {
	if dep.Data.CurrentNodeCapabilities == nil {
		return app.NodeCapabilities{}
	}

	return dep.Data.CurrentNodeCapabilities()
}

// availabilityNote tells the user why a setting is disabled. It is empty if the
// setting is available.
func availabilityNote(availability app.Availability) string {
	switch availability.Reason {
	case app.Available:
		return ""
	case app.UnavailableNeedsFirmware:
		return fmt.Sprintf("Requires firmware %s", availability.Firmware)
	case app.UnavailableRemoved:
		return fmt.Sprintf("Removed in firmware %s", availability.Firmware)
	default:
		return "Not supported by firmware"
	}
}
