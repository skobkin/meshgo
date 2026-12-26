package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
)

// nodeCapabilitiesOf returns what is known about the connected node. Without a
// tracker it knows nothing, and everything is available.
func nodeCapabilitiesOf(dep RuntimeDependencies) app.NodeCapabilities {
	if dep.Data.CurrentNodeCapabilities == nil {
		return app.NodeCapabilities{}
	}

	return dep.Data.CurrentNodeCapabilities()
}

// nodeLackedNote is the note of a value which the node's firmware didn't have.
func nodeLackedNote(lacked bool) string {
	if !lacked {
		return ""
	}

	return availabilityNote(app.Availability{Reason: app.UnavailableUnsupported})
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

// nodeSettingsCanLoad tells whether the node would answer a load now. Firmware
// 2.8 answers only after the whole download. Where its state is known, it also
// tells that the node is connected, which the stored connection status may not
// yet.
func nodeSettingsCanLoad(dep RuntimeDependencies) bool {
	if dep.Data.CurrentDownloadStatus == nil {
		return isNodeSettingsConnected(dep)
	}

	return dep.Data.CurrentDownloadStatus().ChannelsReady
}

// watchNodeCapabilities calls onChange on the UI thread when more is known about
// the node, or less.
func watchNodeCapabilities(dep RuntimeDependencies, onChange func()) {
	listenChangesOn(dep.Data.Bus, bus.TopicNodeCapabilities, scheduleOnUI, onChange)
}

// nodeFieldNote is availabilityNote for a field, from the releases which its
// schema declares. isSet is true if the node holds a value.
func nodeFieldNote(capabilities app.NodeCapabilities, message proto.Message, field string, isSet bool) string {
	return availabilityNote(capabilities.OffersField(message, field, isSet))
}

type disableableObject interface {
	fyne.CanvasObject
	fyne.Disableable
}

// nodeGatedField is a form widget with the reason why it is disabled under it.
type nodeGatedField struct {
	content *fyne.Container
	widget  fyne.Disableable
	note    *widget.Label
}

func newNodeGatedField(field disableableObject) *nodeGatedField {
	note := widget.NewLabel("")
	note.Wrapping = fyne.TextWrapWord
	note.Hide()

	return &nodeGatedField{content: container.NewVBox(field, note), widget: field, note: note}
}

// update disables the widget if there is a note, or if the page wants it so.
func (f *nodeGatedField) update(note string, disabled bool) {
	f.show(note)
	if disabled || note != "" {
		f.widget.Disable()
	} else {
		f.widget.Enable()
	}
}

// show puts a text under the widget, or nothing.
func (f *nodeGatedField) show(text string) {
	if f.note.Text == text && f.note.Visible() == (text != "") {
		return
	}
	f.note.SetText(text)
	if text == "" {
		f.note.Hide()
	} else {
		f.note.Show()
	}
	f.content.Refresh()
}
