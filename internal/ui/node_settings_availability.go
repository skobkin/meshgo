package ui

import (
	"fmt"

	"fyne.io/fyne/v2/widget"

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

// firmwareLackedEntry says in an empty entry that the node's firmware doesn't
// have the value. It returns whether the entry is to stay disabled.
func firmwareLackedEntry(entry *widget.Entry, lacked bool) bool {
	note := ""
	if lacked {
		note = availabilityNote(app.Availability{Reason: app.UnavailableUnsupported})
	}
	entry.SetPlaceHolder(note)

	return lacked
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
