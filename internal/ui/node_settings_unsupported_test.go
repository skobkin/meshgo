package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func TestNodeSettingsPagesWithoutRingtoneAndMessages(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	pages := []struct {
		entry string
		build func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
	}{
		{"Ringtone", newNodeExternalNotificationSettingsPage},
		{"Messages", newNodeCannedMessageSettingsPage},
	}
	for _, tc := range pages {
		for name, lacks := range map[string]bool{"lacked": true, "present": false} {
			t.Run(tc.entry+" "+name, func(t *testing.T) {
				ui := useQueuedUI(t)
				page, open := tc.build(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{lacksStrings: lacks}), nil)
				window := fynetest.NewTempWindow(t, page)
				window.Resize(fyne.NewSize(600, 800))
				open()
				reload := mustFindButtonByText(t, page, "Reload")
				ui.waitFor(t, func() bool { return !reload.Disabled() })

				entry, note := gatedField[*widget.Entry](t, page, tc.entry)
				want := ""
				if lacks {
					want = "Not supported by firmware"
				}
				if entry.Disabled() != lacks || note != want {
					t.Fatalf("disabled %t, note %q", entry.Disabled(), note)
				}
			})
		}
	}
}
