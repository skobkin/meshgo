package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	updates "github.com/skobkin/go4updates"
)

func TestUpdateIndicatorApplySnapshotAndTap(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	var opened updates.Result
	var openCalls int
	indicator := newUpdateIndicator(theme.VariantLight, false, func(snapshot updates.Result) {
		openCalls++
		opened = snapshot
	})

	if indicator.Button().Visible() {
		t.Fatalf("expected hidden update button for unknown snapshot")
	}

	indicator.onTap()
	if openCalls != 0 {
		t.Fatalf("expected no tap callback when update is unknown")
	}

	snapshot := updates.Result{
		CurrentVersion: "0.6.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "0.7.0"},
	}
	indicator.ApplySnapshot(snapshot)

	if !indicator.Button().Visible() {
		t.Fatalf("expected visible update button when update is available")
	}
	if !hasVisibleDot(indicator.Button()) {
		t.Fatalf("expected the update dot")
	}
	if got := indicator.Button().AccessibilityLabel(); got != "Update available: 0.7.0" {
		t.Fatalf("expected latest version in the accessible name, got %q", got)
	}

	indicator.Button().TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if openCalls != 1 {
		t.Fatalf("expected tap callback once, got %d", openCalls)
	}
	if opened.Latest.Version != "0.7.0" {
		t.Fatalf("expected tapped snapshot latest version, got %q", opened.Latest.Version)
	}
}

func TestUpdateIndicatorApplyThemeAndHideWhenNoUpdate(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	indicator := newUpdateIndicator(theme.VariantLight, true, nil)
	indicator.ApplyTheme(theme.VariantDark)
	if indicator.Button().Icon() == nil {
		t.Fatalf("expected themed update icon")
	}

	indicator.ApplySnapshot(updates.Result{
		CurrentVersion: "0.7.0",
		Status:         updates.StatusUpToDate,
	})
	if indicator.Button().Visible() {
		t.Fatalf("expected hidden update button when update is unavailable")
	}
	if got := indicator.Button().AccessibilityLabel(); got != "" {
		t.Fatalf("expected no version when update is unavailable, got %q", got)
	}
}

func hasVisibleDot(button fyne.Widget) bool {
	for _, object := range fynetest.WidgetRenderer(button).Objects() {
		if dot, ok := object.(*canvas.Circle); ok {
			return dot.Visible()
		}
	}

	return false
}
