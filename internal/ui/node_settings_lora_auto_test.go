package ui

import (
	"context"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

type loRaSaveRecorder struct {
	*nodeSettingsActionSpy
	saved chan app.NodeLoRaSettings
}

func (r loRaSaveRecorder) SaveLoRaSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeLoRaSettings) error {
	r.saved <- settings

	return nil
}

func TestNodeLoRaSettingsCancelKeepsAutomaticValues(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	recorder := loRaSaveRecorder{nodeSettingsActionSpy: &nodeSettingsActionSpy{}, saved: make(chan app.NodeLoRaSettings, 1)}
	dep := newNodeSettingsRuntimeDeps(recorder.nodeSettingsActionSpy)
	dep.Actions.NodeSettings = recorder
	page, onOpened := newNodeLoRaSettingsPage(dep, nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		region, ok := mustFindFormItem(t, page, "Region frequency plan").Widget.(*widget.Select)
		if !ok {
			t.Fatalf("expected region select")
		}
		region.SetSelected("United States (US)")
		typeAndLeave(mustFindFormEntry(t, page, "Frequency slot"), "5")
		fynetest.Tap(mustFindButtonByText(t, page, "Cancel"))
		assertSettingsNotDirty(t, page)

		txEnabled, ok := mustFindFormItem(t, page, "TX enabled").Widget.(*widget.Check)
		if !ok {
			t.Fatalf("expected TX enabled checkbox")
		}
		txEnabled.SetChecked(true)
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	})

	select {
	case saved := <-recorder.saved:
		if saved.ChannelNum != 0 || saved.OverrideFrequency != 0 {
			t.Errorf("expected automatic values to be saved as 0, got slot %d frequency %v", saved.ChannelNum, saved.OverrideFrequency)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("settings were not saved")
	}
}
