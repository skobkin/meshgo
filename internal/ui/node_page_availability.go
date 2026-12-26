package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// nodePageRequirement tells why the node can't use a whole page, or "".
type nodePageRequirement func(app.NodeCapabilities) string

// nodeModuleRequirement follows the release which added the module and the
// modules which the firmware leaves out. field is the one in ModuleConfig.
func nodeModuleRequirement(field string, excluded generated.ExcludedModules) nodePageRequirement {
	return func(capabilities app.NodeCapabilities) string {
		// A removed module has no version check: firmware reports it as excluded.
		added := capabilities.OffersField(&generated.ModuleConfig{}, field, false)
		if added.Reason == app.UnavailableNeedsFirmware {
			return availabilityNote(added)
		}
		if capabilities.ExcludesModule(excluded) {
			return "Not included in this node's firmware"
		}

		return ""
	}
}

// nodeTAKRequirement is nodeModuleRequirement for TAK, which only devices with a
// TAK role use. Android hides it too while the role is unknown.
func nodeTAKRequirement(capabilities app.NodeCapabilities) string {
	if note := nodeModuleRequirement("tak", generated.ExcludedModules_TAK_CONFIG)(capabilities); note != "" {
		return note
	}
	switch role, known := capabilities.DeviceRole(); {
	case !known:
		return "The node hasn't reported its role yet"
	case role == generated.Config_DeviceConfig_TAK || role == generated.Config_DeviceConfig_TAK_TRACKER:
		return ""
	default:
		return "Requires the TAK or TAK Tracker device role (set it in Device configuration, Device)"
	}
}

func nodeBluetoothRequirement(capabilities app.NodeCapabilities) string {
	if !capabilities.HasBluetooth() {
		return "This device has no Bluetooth"
	}

	return ""
}

func nodeNetworkRequirement(capabilities app.NodeCapabilities) string {
	if !capabilities.HasNetwork() {
		return "This device has no Wi-Fi or Ethernet"
	}

	return ""
}

// nodeGatedPage shows a note instead of a page which the node can't use, and
// keeps it from loading. The page is only hidden, so unsaved edits survive.
type nodeGatedPage struct {
	dep         RuntimeDependencies
	requirement nodePageRequirement
	page        fyne.CanvasObject
	note        *widget.Label
	content     *fyne.Container
	open        func()
}

func (p *nodeGatedPage) refresh() {
	note := p.requirement(nodeCapabilitiesOf(p.dep))
	if note == p.note.Text && p.note.Visible() == (note != "") {
		return
	}
	p.note.SetText(note)
	if note == "" {
		p.note.Hide()
		p.page.Show()
	} else {
		p.page.Hide()
		p.note.Show()
	}
	p.content.Refresh()
}

func (p *nodeGatedPage) onOpened() {
	p.refresh()
	if p.note.Text != "" || p.open == nil {
		return
	}
	p.open()
}

// nodePageGates are the pages of the node tab which may be unavailable.
type nodePageGates struct {
	dep   RuntimeDependencies
	pages []*nodeGatedPage
}

// wrap returns the content and the open callback to use instead of a page's own.
func (g *nodePageGates) wrap(requirement nodePageRequirement) func(fyne.CanvasObject, func()) (fyne.CanvasObject, func()) {
	return func(page fyne.CanvasObject, open func()) (fyne.CanvasObject, func()) {
		note := widget.NewLabel("")
		note.Alignment = fyne.TextAlignCenter
		note.Wrapping = fyne.TextWrapWord
		note.Hide()
		gated := &nodeGatedPage{
			dep: g.dep, requirement: requirement, page: page, note: note,
			content: container.NewStack(page, note), open: open,
		}
		g.pages = append(g.pages, gated)
		gated.refresh()

		return gated.content, gated.onOpened
	}
}

func (g *nodePageGates) refresh() {
	for _, page := range g.pages {
		page.refresh()
	}
}

// waitForNodeSettingsLoad returns a wrapper for a page's content and open
// callback. A page loads by itself only once, so it isn't opened before the node
// would answer, and says what it waits for.
func waitForNodeSettingsLoad(dep RuntimeDependencies) func(fyne.CanvasObject, func()) (fyne.CanvasObject, func()) {
	return func(page fyne.CanvasObject, open func()) (fyne.CanvasObject, func()) {
		note := widget.NewLabel("")
		note.Alignment = fyne.TextAlignCenter
		note.Wrapping = fyne.TextWrapWord
		note.Hide()
		content := container.NewBorder(note, nil, nil, nil, page)
		opened := false

		return content, func() {
			text := ""
			switch {
			case opened || nodeSettingsCanLoad(dep):
				opened = true
			case !isNodeSettingsConnected(dep):
				text = "These settings load once the node is connected."
			default:
				text = "These settings load after the node's download."
			}
			if text != note.Text || note.Visible() != (text != "") {
				note.SetText(text)
				if text == "" {
					note.Hide()
				} else {
					note.Show()
				}
				content.Refresh()
			}
			// Nobody is to edit a form which has not been loaded.
			if text == "" {
				page.Show()
			} else {
				page.Hide()
			}
			if opened && open != nil {
				open()
			}
		}
	}
}
