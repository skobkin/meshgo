package ui

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

// walkRenderedObjects visits everything a canvas object draws, including widget internals.
func walkRenderedObjects(root fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	if root == nil || !root.Visible() {
		return
	}
	visit(root)

	switch object := root.(type) {
	case *fyne.Container:
		for _, child := range object.Objects {
			walkRenderedObjects(child, visit)
		}
	case fyne.Widget:
		for _, child := range fynetest.WidgetRenderer(object).Objects() {
			walkRenderedObjects(child, visit)
		}
	}
}

func renderedTexts(root fyne.CanvasObject) []string {
	var texts []string
	walkRenderedObjects(root, func(object fyne.CanvasObject) {
		if text, ok := object.(*canvas.Text); ok {
			texts = append(texts, text.Text)
		}
	})

	return texts
}

func assertRenderedText(t *testing.T, root fyne.CanvasObject, text string, want bool) {
	t.Helper()

	if got := slices.Contains(renderedTexts(root), text); got != want {
		t.Errorf("unexpected visibility of %q: got %t want %t", text, got, want)
	}
}

func mustFindFormItem(t *testing.T, root fyne.CanvasObject, label string) *widget.FormItem {
	t.Helper()

	var found *widget.FormItem
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		form, ok := object.(*widget.Form)
		if !ok {
			return false
		}
		for _, item := range form.Items {
			if strings.TrimSuffix(item.Text, nodeSettingsRequiredMarker) == label {
				found = item
			}
		}

		return found != nil
	})
	if found == nil {
		t.Fatalf("form item %q not found", label)
	}

	return found
}

func isMarkedRequired(item *widget.FormItem) bool {
	return strings.HasSuffix(item.Text, nodeSettingsRequiredMarker)
}

func mustFindFormEntry(t *testing.T, root fyne.CanvasObject, label string) *widget.Entry {
	t.Helper()

	field := mustFindFormItem(t, root, label).Widget
	if gated, ok := field.(*fyne.Container); ok {
		field = gated.Objects[0]
	}
	entry, ok := field.(*widget.Entry)
	if !ok {
		t.Fatalf("form item %q is not an entry", label)
	}

	return entry
}

// typeAndLeave enters a value and moves the focus away, which is when errors are shown.
func typeAndLeave(entry *widget.Entry, value string) {
	entry.FocusGained()
	entry.SetText(value)
	entry.FocusLost()
}

func assertSettingsNotDirty(t *testing.T, page fyne.CanvasObject) {
	t.Helper()

	if !mustFindButtonByText(t, page, "Save").Disabled() || !mustFindButtonByText(t, page, "Cancel").Disabled() {
		t.Errorf("expected loaded settings not to mark the page dirty")
	}
}

func loadNodeSettingsTestPage(t *testing.T, page fyne.CanvasObject, onOpened func()) {
	t.Helper()

	window := fynetest.NewTempWindow(t, page)
	window.Resize(fyne.NewSize(800, 900))
	onOpened()
	// The status line is the only signal common to all pages that the load was applied.
	waitForCondition(t, func() bool {
		return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
			label, ok := object.(*widget.Label)

			return ok && (strings.HasPrefix(label.Text, "Reloaded ") || strings.HasSuffix(label.Text, " settings loaded."))
		})
	})
}

func TestNodeDeviceSettingsInlineValidation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeDeviceSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		entry := mustFindFormEntry(t, page, "Button GPIO")
		if !isMarkedRequired(mustFindFormItem(t, page, "Button GPIO")) {
			t.Errorf("expected button GPIO to be marked as required")
		}

		const message = "button GPIO must be a non-negative integer"
		typeAndLeave(entry, "x")
		assertRenderedText(t, page, message, true)

		// Validation does not block Save, which reports the same problem.
		save := mustFindButtonByText(t, page, "Save")
		if save.Disabled() {
			t.Fatalf("expected Save to stay enabled with an invalid field")
		}
		fynetest.Tap(save)
		mustFindLabelByPrefix(t, page, "Save failed: "+message)

		typeAndLeave(entry, "5")
		assertRenderedText(t, page, message, false)
	})
}

func TestNodePositionSettingsConditionalValidation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodePositionSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		fixedBox, ok := mustFindFormItem(t, page, "Use fixed position").Widget.(*widget.Check)
		if !ok {
			t.Fatalf("expected fixed position checkbox")
		}
		item := mustFindFormItem(t, page, "Fixed latitude")
		entry := mustFindFormEntry(t, page, "Fixed latitude")

		const message = "fixed latitude must be between -90 and 90"
		for _, fixed := range []bool{true, false, true} {
			fixedBox.SetChecked(fixed)
			if fixed && entry.Text == "" {
				typeAndLeave(entry, "200")
			}
			if isMarkedRequired(item) != fixed {
				t.Errorf("unexpected required marker with fixed=%t: %q", fixed, item.Text)
			}
			assertRenderedText(t, page, message, fixed)
		}
	})
}

func TestNodeBluetoothSettingsPairingModeRevalidatesPIN(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeBluetoothSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		mode, ok := mustFindFormItem(t, page, "Pairing mode").Widget.(*widget.Select)
		if !ok {
			t.Fatalf("expected pairing mode select")
		}
		item := mustFindFormItem(t, page, "Fixed PIN")

		// The loaded PIN is 0, which only Fixed PIN mode rejects.
		const message = "fixed PIN must be 6 digits when pairing mode is Fixed PIN"
		for _, fixed := range []bool{true, false} {
			if fixed {
				mode.SetSelected("Fixed PIN")
			} else {
				mode.SetSelected("No PIN")
			}
			if isMarkedRequired(item) != fixed {
				t.Errorf("unexpected required marker with fixed=%t: %q", fixed, item.Text)
			}
			assertRenderedText(t, page, message, fixed)
		}
	})
}

func TestNodeSecuritySettingsManagedModeRevalidatesAdminKeys(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeSecuritySettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		managed, ok := mustFindFormItem(t, page, "Managed mode").Widget.(*widget.Check)
		if !ok {
			t.Fatalf("expected managed mode checkbox")
		}
		entry := mustFindFormEntry(t, page, "Admin keys (base64, one key per line)")
		item := mustFindFormItem(t, page, "Admin keys (base64, one key per line)")

		const message = "managed mode requires at least one admin key"
		// The checkbox is only enabled once a key is present.
		typeAndLeave(entry, encodeNodeSettingsKeyBase64(make([]byte, 32)))
		managed.SetChecked(true)
		if !isMarkedRequired(item) {
			t.Errorf("expected admin keys to be marked as required in managed mode")
		}
		typeAndLeave(entry, "")
		assertRenderedText(t, page, message, true)

		managed.SetChecked(false)
		if isMarkedRequired(item) {
			t.Errorf("expected admin keys to be optional without managed mode")
		}
		assertRenderedText(t, page, message, false)
	})
}

func TestNodeLoRaSettingsFrequencySlotValidation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeLoRaSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		region, ok := mustFindFormItem(t, page, "Region frequency plan").Widget.(*widget.Select)
		if !ok {
			t.Fatalf("expected region select")
		}
		usePreset, ok := mustFindFormItem(t, page, "Use modem preset").Widget.(*widget.Check)
		if !ok {
			t.Fatalf("expected preset checkbox")
		}
		region.SetSelected("United States")
		usePreset.SetChecked(true)
		mode, ok := mustFindFormItem(t, page, "Modem preset").Widget.(*widget.Select)
		if !ok {
			t.Fatalf("expected modem preset select")
		}
		mode.SetSelected("Long Range - Fast")

		const message = "frequency slot must be between 0 and 104 for selected region/settings"
		typeAndLeave(mustFindFormEntry(t, page, "Frequency slot"), "200")
		assertRenderedText(t, page, message, true)

		// A narrower bandwidth leaves room for more slots.
		usePreset.SetChecked(false)
		if !isMarkedRequired(mustFindFormItem(t, page, "Bandwidth")) {
			t.Errorf("expected bandwidth to be required without a preset")
		}
		typeAndLeave(mustFindFormEntry(t, page, "Bandwidth"), "31")
		assertRenderedText(t, page, message, false)
	})
}

func TestManagedNodeSettingsInlineValidation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeAmbientLightingSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		assertSettingsNotDirty(t, page)
		if isMarkedRequired(mustFindFormItem(t, page, "Red")) {
			t.Errorf("expected red to be optional")
		}

		const message = "must be an integer from 0 to 4294967295"
		entry := mustFindFormEntry(t, page, "Red")
		typeAndLeave(entry, "x")
		assertRenderedText(t, page, message, true)

		typeAndLeave(entry, "")
		assertRenderedText(t, page, message, false)
	})
}

func TestNodeChannelEditDialogInlineValidation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(800, 600))
	dep := RuntimeDependencies{UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }}}
	saved := false

	fyne.DoAndWait(func() {
		showNodeChannelEditDialog(dep, "Edit channel", defaultNodeChannelSettings(), func(app.NodeChannelSettings) { saved = true })
		overlay := window.Canvas().Overlays().Top()

		var form *widget.Form
		walkRenderedObjects(overlay, func(object fyne.CanvasObject) {
			if found, ok := object.(*widget.Form); ok {
				form = found
			}
		})
		if form == nil {
			t.Fatalf("channel form not found")
		}

		// The PSK entry is wrapped together with its Copy button.
		var psk *widget.Entry
		walkRenderedObjects(form, func(object fyne.CanvasObject) {
			if entry, ok := object.(*widget.Entry); ok && entry.Password {
				psk = entry
			}
		})
		if psk == nil {
			t.Fatalf("PSK entry not found")
		}
		var shown error
		psk.SetOnValidationChanged(func(err error) { shown = err })

		typeAndLeave(psk, "???")
		if shown == nil || shown.Error() != "PSK is not valid base64" {
			t.Errorf("unexpected PSK validation state: %v", shown)
		}

		const nameMessage = "name must be at most 11 bytes"
		typeAndLeave(mustFindFormEntry(t, form, "Name"), "twelve bytes")
		assertRenderedText(t, overlay, nameMessage, true)
		typeAndLeave(mustFindFormEntry(t, form, "Name"), "Ops")

		var save *widget.Button
		walkRenderedObjects(overlay, func(object fyne.CanvasObject) {
			if button, ok := object.(*widget.Button); ok && button.Text == "Save" {
				save = button
			}
		})
		if save == nil || save.Disabled() {
			t.Fatalf("expected an enabled Save button")
		}
		fynetest.Tap(save)
		if saved {
			t.Errorf("expected invalid channel not to be saved")
		}
		reported := false
		walkRenderedObjects(overlay, func(object fyne.CanvasObject) {
			if label, ok := object.(*widget.Label); ok && strings.HasPrefix(label.Text, "Validation failed: PSK") {
				reported = true
			}
		})
		if !reported {
			t.Errorf("expected Save to report the PSK problem")
		}
	})
}
