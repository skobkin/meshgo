package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const excludedNote = "Not included in this node's firmware"

func excluding(modules generated.ExcludedModules) app.NodeCapabilitiesSource {
	source := firmware("2.8.4")
	source.Metadata.ExcludedModules = uint32(modules) //nolint:gosec // the values are bits of the field

	return source
}

func (f *capabilitiesFixture) nodeTab() fyne.CanvasObject {
	f.t.Helper()
	tab := newNodeTab(f.dep)
	_ = fynetest.NewTempWindow(f.t, tab)

	return tab
}

// selectTabs selects a chain of nested tabs on the test goroutine.
func selectTabs(t *testing.T, root fyne.CanvasObject, titles ...string) {
	t.Helper()
	for _, title := range titles {
		tabs, item := mustFindTab(t, root, title)
		tabs.Select(item)
	}
}

func mustFindTab(t *testing.T, root fyne.CanvasObject, title string) (*container.AppTabs, *container.TabItem) {
	t.Helper()
	var (
		foundTabs *container.AppTabs
		foundItem *container.TabItem
	)
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		tabs, ok := object.(*container.AppTabs)
		if !ok {
			return false
		}
		for _, item := range tabs.Items {
			if strings.TrimSpace(item.Text) == title {
				foundTabs, foundItem = tabs, item

				return true
			}
		}

		return false
	})
	if foundTabs == nil {
		t.Fatalf("tab %q not found", title)
	}

	return foundTabs, foundItem
}

// pageNote returns what a tab shows instead of its page, or "".
func pageNote(t *testing.T, root fyne.CanvasObject, title string) string {
	t.Helper()
	_, item := mustFindTab(t, root, title)
	content, ok := item.Content.(*fyne.Container)
	if !ok || len(content.Objects) != 2 {
		t.Fatalf("%q can't be unavailable", title)
	}
	note, ok := content.Objects[1].(*widget.Label)
	if !ok {
		t.Fatalf("%q has no note", title)
	}
	if note.Visible() == content.Objects[0].Visible() {
		t.Fatalf("%q shows both the page and the note, or neither", title)
	}
	if !note.Visible() {
		return ""
	}

	return note.Text
}

func TestNodeTabUnavailablePages(t *testing.T) {
	noHardware := firmware("2.8.4")
	noHardware.Metadata.HasBluetooth, noHardware.Metadata.HasWifi, noHardware.Metadata.HasEthernet = false, false, false

	for _, tc := range []struct {
		name   string
		source app.NodeCapabilitiesSource
		notes  map[string]string
	}{
		{"unknown", app.NodeCapabilitiesSource{}, map[string]string{
			"MQTT": "", "Status Message": "", "Bluetooth": "", "Network": "",
			"TAK": takUnknownRoleNote,
		}},
		{"old firmware", firmware("2.7.19"), map[string]string{
			"Status Message": "Requires firmware 2.7.20", "TAK": "Requires firmware 2.8.0", "Range test": "",
		}},
		{"Status Message arrives", firmware("2.7.20"), map[string]string{"Status Message": ""}},
		// Firmware 2.8 reports Range Test as excluded; the version alone doesn't.
		{"new firmware", firmware("2.8.4"), map[string]string{"Range test": ""}},
		{"excluded", excluding(generated.ExcludedModules_RANGETEST_CONFIG |
			generated.ExcludedModules_SERIAL_CONFIG | generated.ExcludedModules_TAK_CONFIG), map[string]string{
			"TAK": excludedNote, "Range test": excludedNote, "Serial": excludedNote, "MQTT": "",
		}},
		{"no hardware", noHardware, map[string]string{
			"Bluetooth": "This device has no Bluetooth", "Network": "This device has no Wi-Fi or Ethernet",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
			f.set(tc.source)
			tab := f.nodeTab()
			for title, want := range tc.notes {
				if got := pageNote(t, tab, title); got != want {
					t.Errorf("%s: note %q, want %q", title, got, want)
				}
			}
		})
	}
}

func TestNodeTabSendsNoRequestsForAMissingModule(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(excluding(generated.ExcludedModules_MQTT_CONFIG | generated.ExcludedModules_SERIAL_CONFIG))
	tab := f.nodeTab()

	// MQTT is the page which opens with its section.
	selectTabs(t, tab, "Module configuration")
	selectTabs(t, tab, "Serial")
	f.ui.run()
	if mqtt, serial := f.spy.MQTTLoadCalls(), f.spy.SerialLoadCalls(); mqtt != 0 || serial != 0 {
		t.Fatalf("loads of excluded modules: MQTT %d, serial %d", mqtt, serial)
	}

	// The page which is open loads once the node turns out to have the module.
	f.change(firmware("2.8.4"))
	f.ui.waitFor(t, func() bool { return f.spy.SerialLoadCalls() == 1 })
	if pageNote(t, tab, "Serial") != "" || f.spy.MQTTLoadCalls() != 0 {
		t.Fatalf("note %q, MQTT loads %d", pageNote(t, tab, "Serial"), f.spy.MQTTLoadCalls())
	}
}

func TestNodeTabKeepsEditsOfAPageWhichBecomesUnavailable(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(firmware("2.8.4"))
	tab := f.nodeTab()
	selectTabs(t, tab, "Module configuration", "Serial")
	_, item := mustFindTab(t, tab, "Serial")
	f.ui.waitFor(t, func() bool { return hasLabelText(item.Content, "Serial settings loaded.") })
	enabled := mustFindFormCheck(t, item.Content, "Echo enabled")
	enabled.SetChecked(true)

	f.change(excluding(generated.ExcludedModules_SERIAL_CONFIG))
	f.ui.waitFor(t, func() bool { return pageNote(t, tab, "Serial") == excludedNote })
	f.change(firmware("2.8.4"))
	f.ui.waitFor(t, func() bool { return pageNote(t, tab, "Serial") == "" })

	if !enabled.Checked || mustFindButtonByText(t, item.Content, "Save").Disabled() {
		t.Fatal("the unsaved edit was lost")
	}
	if f.spy.SerialLoadCalls() != 1 {
		t.Fatalf("loads: %d", f.spy.SerialLoadCalls())
	}
}

const takUnknownRoleNote = "The node hasn't reported its role yet"

const takRoleNote = "Requires the TAK or TAK Tracker device role (set it in Device configuration, Device)"

func withRole(version string, role generated.Config_DeviceConfig_Role) app.NodeCapabilitiesSource {
	source := firmware(version)
	source.Role = &role

	return source
}

func TestNodeTabTAKPageNeedsTheTAKRole(t *testing.T) {
	spy := &nodeSettingsActionSpy{tak: app.NodeTAKSettings{
		Team: int32(generated.Team_Red), Role: int32(generated.MemberRole_Medic),
	}}
	f := newCapabilitiesFixture(t, spy)
	f.set(withRole("2.8.4", generated.Config_DeviceConfig_CLIENT))
	tab := f.nodeTab()
	selectTabs(t, tab, "Module configuration", "TAK")
	f.ui.run()
	if note := pageNote(t, tab, "TAK"); note != takRoleNote || spy.TAKLoadCalls() != 0 {
		t.Fatalf("note %q, loads %d", note, spy.TAKLoadCalls())
	}

	// As after saving the role on the Device page.
	f.change(withRole("2.8.4", generated.Config_DeviceConfig_TAK_TRACKER))
	_, item := mustFindTab(t, tab, "TAK")
	f.ui.waitFor(t, func() bool { return hasLabelText(item.Content, "TAK settings loaded.") })

	team, ok := mustFindFormItem(t, item.Content, "Team").Widget.(*widget.Select)
	if !ok || team.Selected != "Red" {
		t.Fatalf("team: %v", team)
	}
	role, ok := mustFindFormItem(t, item.Content, "Role").Widget.(*widget.Select)
	if !ok || role.Selected != "Medic" {
		t.Fatalf("role: %v", role)
	}
	team.SetSelected("Default (Cyan)")
	role.SetSelected("Team Lead")
	fynetest.Tap(mustFindButtonByText(t, item.Content, "Save"))
	f.ui.waitFor(t, func() bool { return hasLabelText(item.Content, "Settings saved.") })
	if saved := spy.savedTAK.Load(); saved.Team != 0 || saved.Role != int32(generated.MemberRole_TeamLead) {
		t.Fatalf("saved %+v", saved)
	}

	f.change(withRole("2.8.4", generated.Config_DeviceConfig_TAK))
	f.ui.run()
	if note := pageNote(t, tab, "TAK"); note != "" || spy.TAKLoadCalls() != 1 {
		t.Fatalf("note %q, loads %d", note, spy.TAKLoadCalls())
	}
}
