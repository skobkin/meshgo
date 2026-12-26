package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

const (
	compatibleLabel = "Compatible — Accept unsigned"
	balancedLabel   = "Balanced — Prefer authenticated"
	strictLabel     = "Strict — Require authentication"
)

func signing() app.NodeCapabilitiesSource {
	source := firmware("2.8.4")
	source.Metadata.HasXeddsa = true

	return source
}

func TestNodeSecuritySettingsPageExplainsWhyAuthenticityIsUnavailable(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	page := f.show(newNodeSecuritySettingsPage, "Reloaded security settings from device.")

	assertGated(t, page, "Packet authenticity", "The node hasn't reported whether it supports signature verification.")

	for _, tc := range []struct {
		source app.NodeCapabilitiesSource
		note   string
	}{
		{firmware("2.7.26"), "Requires firmware 2.8.0"},
		{firmware("2.8.4"), "This connected device does not support packet signature verification."},
	} {
		f.change(tc.source)
		f.ui.waitFor(t, func() bool {
			_, note := gatedField[*widget.Select](t, page, "Packet authenticity")

			return note == tc.note
		})
		assertGated(t, page, "Packet authenticity", tc.note)
	}

	f.change(signing())
	f.ui.waitFor(t, func() bool {
		policy, _ := gatedField[*widget.Select](t, page, "Packet authenticity")

		return !policy.Disabled()
	})
	_, summary := gatedField[*widget.Select](t, page, "Packet authenticity")
	if summary != "Accept unsigned traffic for maximum compatibility. A signature that can be checked and is wrong still drops the packet." {
		t.Fatalf("summary %q", summary)
	}
}

func TestNodeSecuritySettingsPageConfirmsStrictAuthenticity(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(signing())
	var window fyne.Window
	f.dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
	page, open := newNodeSecuritySettingsPage(f.dep, &nodeSettingsSaveGate{})
	window = fynetest.NewTempWindow(t, page)
	window.Resize(fyne.NewSize(800, 900))
	open()
	f.ui.waitFor(t, func() bool { return hasLabelText(page, "Reloaded security settings from device.") })

	policy, _ := gatedField[*widget.Select](t, page, "Packet authenticity")
	save := mustFindButtonByText(t, page, "Save")
	answer := func(button string) {
		t.Helper()
		overlay := window.Canvas().Overlays().Top()
		if overlay == nil {
			t.Fatal("no confirmation dialog")
		}
		fynetest.Tap(mustFindLaidOutButton(t, overlay, button))
	}

	policy.SetSelected(strictLabel)
	if policy.Selected != compatibleLabel || !save.Disabled() {
		t.Fatalf("Strict was taken without a confirmation: %q", policy.Selected)
	}
	answer("Cancel")
	if policy.Selected != compatibleLabel || !save.Disabled() {
		t.Fatalf("canceled Strict: %q", policy.Selected)
	}

	policy.SetSelected(strictLabel)
	answer("Enable Strict")
	if policy.Selected != strictLabel || save.Disabled() {
		t.Fatalf("confirmed Strict: %q", policy.Selected)
	}
	fynetest.Tap(save)
	f.ui.waitFor(t, func() bool { return hasLabelText(page, "Saved security settings.") })
	if saved := f.spy.savedSecurity.Load(); saved.PacketSignaturePolicy != 2 {
		t.Fatalf("saved policy %d", saved.PacketSignaturePolicy)
	}

	policy.SetSelected(balancedLabel)
	if policy.Selected != balancedLabel || window.Canvas().Overlays().Top() != nil {
		t.Fatalf("Balanced needs no confirmation: %q", policy.Selected)
	}
}

func TestNodeSecuritySettingsPageShowsStrictOfTheNodeWithoutAsking(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{security: app.NodeSecuritySettings{PacketSignaturePolicy: 2}})
	f.set(signing())
	page := f.show(newNodeSecuritySettingsPage, "Reloaded security settings from device.")

	policy, _ := gatedField[*widget.Select](t, page, "Packet authenticity")
	if policy.Selected != strictLabel || !mustFindButtonByText(t, page, "Save").Disabled() {
		t.Fatalf("selected %q", policy.Selected)
	}
}
