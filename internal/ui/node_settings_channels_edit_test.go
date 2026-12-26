package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestNodeChannelEditKeepsWhatTheFormDoesNotShow(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	channel := app.NodeChannelSettingsFromProto(&generated.ChannelSettings{Name: "Ops", Psk: []byte{1}, UseAead: true})
	spy := &nodeSettingsActionSpy{channels: []app.NodeChannelSettings{channel}}
	dep := newNodeSettingsRuntimeDeps(spy)
	var window fyne.Window
	dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
	page, onTabOpened := newNodeChannelsSettingsPage(dep, nil)
	window = fynetest.NewTempWindow(t, page)
	window.Resize(fyne.NewSize(900, 700))

	onTabOpened()
	var edit *widget.Button
	ui.waitFor(t, func() bool {
		return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
			button, ok := object.(*widget.Button)
			if ok && button.Icon != nil && button.Icon.Name() == theme.DocumentCreateIcon().Name() {
				edit = button
			}

			return edit != nil
		})
	})
	fynetest.Tap(edit)
	dialog := window.Canvas().Overlays().Top()
	var content fyne.CanvasObject
	for _, object := range fynetest.LaidOutObjects(dialog) {
		if _, ok := object.(*widget.Form); ok {
			content = object
		}
	}
	mustFindFormEntry(t, content, "Name").SetText("Ops2")
	var confirm *widget.Button
	for _, object := range fynetest.LaidOutObjects(dialog) {
		if button, ok := object.(*widget.Button); ok && button.Text == "Save" {
			confirm = button
		}
	}
	fynetest.Tap(confirm)
	fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	ui.waitFor(t, func() bool { return spy.savedChannels.Load() != nil })

	saved := (*spy.savedChannels.Load())[0].Proto()
	if saved.GetName() != "Ops2" || !saved.GetUseAead() {
		t.Fatalf("saved channel: %v", saved)
	}
}
