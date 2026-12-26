package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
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
				_ = fynetest.NewTempApp(t)
				page, open := tc.build(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{lacksStrings: lacks}), nil)
				window := fynetest.NewTempWindow(t, page)
				window.Resize(fyne.NewSize(600, 800))
				open()
				reload := mustFindButtonByText(t, page, "Reload")
				waitForCondition(t, func() bool {
					var done bool
					fyne.DoAndWait(func() { done = !reload.Disabled() })

					return done
				})

				entry := mustFindFormEntry(t, page, tc.entry)
				want := ""
				if lacks {
					want = "Not supported by firmware"
				}
				if entry.Disabled() != lacks || entry.PlaceHolder != want {
					t.Fatalf("disabled %t, placeholder %q", entry.Disabled(), entry.PlaceHolder)
				}
			})
		}
	}
}
