package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
)

func TestSettingsTabOpenBluetoothSettingsErrorIsShown(t *testing.T) {
	skipGUIUnderRace(t)
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth

	var window fyne.Window
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		Platform: PlatformDependencies{
			BluetoothScanner: bluetoothOffScanner{},
			OpenBluetoothSettings: func() error {
				return errors.New("boom")
			},
		},
		UIHooks: UIHooks{
			CurrentWindow: func() fyne.Window { return window },
			RunOnUI:       func(fn func()) { fn() },
			RunAsync:      func(fn func()) { fn() },
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	window = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	// The node dialog offers the system settings when Bluetooth is turned off.
	fynetest.Tap(mustFindButtonByText(t, tab, "Choose node..."))
	overlay := window.Canvas().Overlays().Top()
	if overlay == nil {
		t.Fatal("no node dialog")
	}
	var openSettings *widget.Button
	for _, object := range fynetest.LaidOutObjects(overlay) {
		if button, ok := object.(*widget.Button); ok && button.Text == openBluetoothSettingsText {
			openSettings = button
		}
	}
	if openSettings == nil {
		t.Fatal("the node dialog doesn't offer the system settings")
	}
	fynetest.Tap(openSettings)

	statusLabel := mustFindLabelByPrefix(t, tab, "Failed to open Bluetooth settings:")
	if got := strings.TrimSpace(statusLabel.Text); got != "Failed to open Bluetooth settings: boom" {
		t.Fatalf("unexpected status text: %q", got)
	}
}

type bluetoothOffScanner struct{}

func (bluetoothOffScanner) Scan(context.Context, string, func(DiscoveredBluetoothDevice)) error {
	return errBluetoothOff
}

func TestSettingsTabBluetoothTestingHiddenByDefault(t *testing.T) {
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	transportSelect := mustFindTransportSelect(t, tab)
	if hasOption(transportSelect.Options, transportOptionBluetooth) {
		t.Fatalf("expected bluetooth transport option to be hidden by default")
	}

	bluetoothTestingCheck := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport")
	if bluetoothTestingCheck.Visible() {
		t.Fatalf("expected bluetooth testing checkbox to be hidden by default")
	}
	if bluetoothTestingCheck.Checked {
		t.Fatalf("expected bluetooth testing checkbox to be unchecked by default")
	}
}

func TestSettingsTabBluetoothTestingFlagShowsBluetoothOption(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.BluetoothTestingEnabled = true

	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: cfg}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	transportSelect := mustFindTransportSelect(t, tab)
	if !hasOption(transportSelect.Options, transportOptionBluetooth) {
		t.Fatalf("expected bluetooth transport option to be visible when testing is enabled")
	}

	bluetoothTestingCheck := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport")
	if !bluetoothTestingCheck.Visible() {
		t.Fatalf("expected bluetooth testing checkbox to be visible when enabled in config")
	}
	if !bluetoothTestingCheck.Checked {
		t.Fatalf("expected bluetooth testing checkbox to be checked")
	}
}

func TestSettingsTabBluetoothTransportInfersBluetoothTestingEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	cfg.Connection.BluetoothAddress = "AA:BB:CC:DD:EE:FF"

	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: cfg}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	bluetoothTestingCheck := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport")
	if !bluetoothTestingCheck.Visible() {
		t.Fatalf("expected bluetooth testing checkbox to be visible for bluetooth transport")
	}
	if !bluetoothTestingCheck.Checked {
		t.Fatalf("expected bluetooth testing checkbox to be checked for bluetooth transport")
	}

	transportSelect := mustFindTransportSelect(t, tab)
	if transportSelect.Selected != transportOptionBluetooth {
		t.Fatalf("expected bluetooth transport to remain selected, got %q", transportSelect.Selected)
	}
}

func TestSettingsTabDisablingBluetoothTestingHidesTransportOption(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	cfg.Connection.BluetoothAddress = "AA:BB:CC:DD:EE:FF"
	cfg.Connection.BluetoothTestingEnabled = true

	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: cfg}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	bluetoothTestingCheck := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport")
	transportSelect := mustFindTransportSelect(t, tab)

	fynetest.Tap(bluetoothTestingCheck)

	if bluetoothTestingCheck.Checked {
		t.Fatalf("expected bluetooth testing checkbox to become unchecked")
	}
	if !bluetoothTestingCheck.Visible() {
		t.Fatalf("expected bluetooth testing checkbox to remain visible until save")
	}
	if hasOption(transportSelect.Options, transportOptionBluetooth) {
		t.Fatalf("expected bluetooth transport option to be hidden immediately when testing is disabled")
	}
	if transportSelect.Selected != transportOptionIP {
		t.Fatalf("expected transport to fall back to IP, got %q", transportSelect.Selected)
	}
}

func TestSettingsTabSaveDisabledBluetoothTestingHidesCheckbox(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportIP
	cfg.Connection.Host = "192.168.1.10"
	cfg.Connection.BluetoothTestingEnabled = true

	var saved config.AppConfig
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	bluetoothTestingCheck := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport")
	fynetest.Tap(bluetoothTestingCheck)

	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if saved.Connection.BluetoothTestingEnabled {
		t.Fatalf("expected bluetooth testing flag to be saved as disabled")
	}
	if bluetoothTestingCheck.Visible() {
		t.Fatalf("expected bluetooth testing checkbox to be hidden after save")
	}
}

func TestSettingsTabAutostartModeDisabledWhenAutostartOff(t *testing.T) {
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)

	modeSelect := mustFindSelectWithOption(t, tab, "Background tray")
	if !modeSelect.Disabled() {
		t.Fatalf("expected autostart mode select to be disabled when autostart is off")
	}
}

func TestSettingsTabCompactCyrillicDefaultSaveAndRevert(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	cfg := config.Default()
	var saved config.AppConfig
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "General")

	compact := mustFindCheckByText(t, tab, "Compact encoding for Cyrillic")
	if compact.Checked {
		t.Fatalf("expected compact Cyrillic encoding to be disabled by default")
	}
	if warning := findLabelByPrefix(tab, "Warning: this intentionally creates mixed-script text"); warning == nil {
		t.Fatalf("expected mixed-script warning to be shown")
	}

	fynetest.Tap(compact)
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
	if !saved.UI.Messaging.CompactCyrillicEncoding {
		t.Fatalf("expected compact Cyrillic encoding to be saved as enabled")
	}

	fynetest.Tap(compact)
	if compact.Checked {
		t.Fatalf("expected unsaved compact Cyrillic encoding value to be disabled")
	}
	fynetest.Tap(mustFindButtonByText(t, tab, "Revert"))
	if !compact.Checked {
		t.Fatalf("expected revert to restore the last saved compact Cyrillic encoding value")
	}
}

func TestSettingsTabNotificationDefaults(t *testing.T) {
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Notifications")

	if checkbox := mustFindCheckByText(t, tab, "Notify when app is focused"); checkbox.Checked {
		t.Fatalf("expected focused notification to be disabled by default")
	}
	if checkbox := mustFindCheckByText(t, tab, "Incoming chat messages"); !checkbox.Checked {
		t.Fatalf("expected incoming chat notifications to be enabled by default")
	}
	if checkbox := mustFindCheckByText(t, tab, "New node discovered"); !checkbox.Checked {
		t.Fatalf("expected node discovered notifications to be enabled by default")
	}
	if checkbox := mustFindCheckByText(t, tab, "Connection status changes"); !checkbox.Checked {
		t.Fatalf("expected connection status notifications to be enabled by default")
	}
	if checkbox := mustFindCheckByText(t, tab, "Update available"); !checkbox.Checked {
		t.Fatalf("expected update notifications to be enabled by default")
	}
	if checkbox := mustFindCheckByText(t, tab, "Node warnings"); !checkbox.Checked {
		t.Fatalf("expected node warnings to be enabled by default")
	}
}

func TestSettingsTabMapDisplayDefaults(t *testing.T) {
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Map")

	mapProvider := mustFindSelectWithOption(t, tab, "OpenStreetMap")
	showCircles := mustFindCheckByText(t, tab, "Show precision circles")
	onlyOnHover := mustFindCheckByText(t, tab, "Only on hover")
	if mapProvider.Selected != "OpenStreetMap" {
		t.Fatalf("expected map provider to default to OpenStreetMap, got %q", mapProvider.Selected)
	}
	if showCircles.Checked {
		t.Fatalf("expected circles toggle to be disabled by default")
	}
	if onlyOnHover.Checked {
		t.Fatalf("expected hover-only toggle to be disabled by default")
	}
	if !onlyOnHover.Disabled() {
		t.Fatalf("expected hover-only toggle to be disabled while circles toggle is off")
	}
}

func TestSettingsTabSavePersistsMapDisplaySettingsAndNotifiesMap(t *testing.T) {
	cfg := config.Default()
	var (
		saved        config.AppConfig
		callbackSeen bool
		callbackCfg  config.MapDisplayConfig
	)
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
			OnMapDisplayConfigChanged: func(next config.MapDisplayConfig) {
				callbackSeen = true
				callbackCfg = next
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Map")

	mapProvider := mustFindSelectWithOption(t, tab, "OpenStreetMap")
	showCircles := mustFindCheckByText(t, tab, "Show precision circles")
	onlyOnHover := mustFindCheckByText(t, tab, "Only on hover")
	if mapProvider.Selected != "OpenStreetMap" {
		t.Fatalf("expected map provider select to stay on OpenStreetMap, got %q", mapProvider.Selected)
	}
	fynetest.Tap(showCircles)
	if onlyOnHover.Disabled() {
		t.Fatalf("expected hover-only toggle to be enabled when circles toggle is on")
	}
	fynetest.Tap(onlyOnHover)

	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if !saved.UI.MapDisplay.ShowPrecisionCircles {
		t.Fatalf("expected map circles setting to be saved as enabled")
	}
	if !saved.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover {
		t.Fatalf("expected map hover-only setting to be saved as enabled")
	}
	if saved.UI.MapDisplay.MapLinkProvider != config.MapLinkProviderOpenStreetMap {
		t.Fatalf("expected map link provider to be saved as OpenStreetMap, got %q", saved.UI.MapDisplay.MapLinkProvider)
	}
	if !callbackSeen {
		t.Fatalf("expected map display callback to be triggered after save")
	}
	if !callbackCfg.ShowPrecisionCircles || !callbackCfg.ShowPrecisionCirclesOnlyOnHover || callbackCfg.MapLinkProvider != config.MapLinkProviderOpenStreetMap {
		t.Fatalf("unexpected callback map config: %+v", callbackCfg)
	}
}

func TestSettingsTabSavePersistsNotificationSettings(t *testing.T) {
	cfg := config.Default()
	var saved config.AppConfig
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Notifications")

	focusedCheckbox := mustFindCheckByText(t, tab, "Notify when app is focused")
	incomingCheckbox := mustFindCheckByText(t, tab, "Incoming chat messages")
	nodeCheckbox := mustFindCheckByText(t, tab, "New node discovered")
	connCheckbox := mustFindCheckByText(t, tab, "Connection status changes")
	updateCheckbox := mustFindCheckByText(t, tab, "Update available")
	fynetest.Tap(focusedCheckbox)
	fynetest.Tap(incomingCheckbox)
	fynetest.Tap(nodeCheckbox)
	fynetest.Tap(connCheckbox)
	fynetest.Tap(updateCheckbox)
	fynetest.Tap(mustFindCheckByText(t, tab, "Node warnings"))
	fynetest.Tap(mustFindCheckByText(t, tab, "Waypoints"))

	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if !saved.UI.Notifications.NotifyWhenFocused {
		t.Fatalf("expected focused notifications to be saved as enabled")
	}
	if saved.UI.Notifications.Events.IncomingMessage {
		t.Fatalf("expected incoming message notifications to be saved as disabled")
	}
	if saved.UI.Notifications.Events.NodeDiscovered {
		t.Fatalf("expected node discovered notifications to be saved as disabled")
	}
	if saved.UI.Notifications.Events.ConnectionStatus {
		t.Fatalf("expected connection status notifications to be saved as disabled")
	}
	if saved.UI.Notifications.Events.UpdateAvailable {
		t.Fatalf("expected update notifications to be saved as disabled")
	}
	if saved.UI.Notifications.Events.NodeWarnings {
		t.Fatalf("expected node warnings to be saved as disabled")
	}
	if saved.UI.Notifications.Events.Waypoints {
		t.Fatalf("expected waypoint notifications to be saved as disabled")
	}
}

func TestSettingsTabRevertRestoresLastSavedSettings(t *testing.T) {
	cfg := config.Default()
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				return nil
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Notifications")

	focusedCheckbox := mustFindCheckByText(t, tab, "Notify when app is focused")
	if focusedCheckbox.Checked {
		t.Fatalf("expected focused notifications to be disabled by default")
	}

	fynetest.Tap(focusedCheckbox)
	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if !focusedCheckbox.Checked {
		t.Fatalf("expected focused notification to remain enabled after save")
	}

	fynetest.Tap(focusedCheckbox)
	if focusedCheckbox.Checked {
		t.Fatalf("expected focused notification to be disabled before revert")
	}

	revertButton := mustFindButtonByText(t, tab, "Revert")
	fynetest.Tap(revertButton)

	if !focusedCheckbox.Checked {
		t.Fatalf("expected focused notification to be restored to last saved value")
	}

	statusLabel := mustFindLabelByPrefix(t, tab, "Unsaved changes reverted")
	if got := strings.TrimSpace(statusLabel.Text); got != "Unsaved changes reverted" {
		t.Fatalf("unexpected status text: %q", got)
	}
}

func TestSettingsTabAutostartWarningDoesNotBlockSave(t *testing.T) {
	cfg := config.Default()
	cfg.UI.Autostart.Enabled = true
	cfg.UI.Autostart.Mode = config.AutostartModeBackground

	var saved config.AppConfig
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return &app.AutostartSyncWarning{Err: errors.New("registry denied")}
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)

	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if !saved.UI.Autostart.Enabled {
		t.Fatalf("expected autostart to be saved as enabled")
	}
	if saved.UI.Autostart.Mode != config.AutostartModeBackground {
		t.Fatalf("expected autostart mode %q, got %q", config.AutostartModeBackground, saved.UI.Autostart.Mode)
	}

	statusLabel := mustFindLabelByPrefix(t, tab, "Saved with warning:")
	if !strings.Contains(statusLabel.Text, "autostart sync failed") {
		t.Fatalf("unexpected warning text: %q", statusLabel.Text)
	}
}

func TestSettingsTabLoggingWarningSavesTheRest(t *testing.T) {
	dep := RuntimeDependencies{
		Data:    DataDependencies{Config: config.Default()},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{
			OnSave: func(config.AppConfig) error {
				return errors.Join(
					&app.LoggingWarning{Err: errors.New("open log file: denied")},
					&app.AutostartSyncWarning{Err: errors.New("registry denied")},
				)
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))

	got := mustFindLabelByPrefix(t, tab, "Saved with warning:").Text
	for _, want := range []string{"open log file: denied", "autostart sync failed"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("the status has more than one line: %q", got)
	}
}

func TestSettingsTabAutostartDevBuildSkipShowsInfoAndDoesNotBlockSave(t *testing.T) {
	cfg := config.Default()
	cfg.UI.Autostart.Enabled = true
	cfg.UI.Autostart.Mode = config.AutostartModeBackground

	var saved config.AppConfig
	var infoDialogCalls int
	var infoDialogTitle string
	var infoDialogMessage string
	var window fyne.Window

	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return &app.AutostartDevBuildSkipWarning{Enabled: true}
			},
		},
		UIHooks: UIHooks{
			RunOnUI:       synchronousUIHooks().RunOnUI,
			RunAsync:      synchronousUIHooks().RunAsync,
			CurrentWindow: func() fyne.Window { return window },
			ShowInfoDialog: func(title, message string, _ fyne.Window) {
				infoDialogCalls++
				infoDialogTitle = title
				infoDialogMessage = message
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	window = fynetest.NewTempWindow(t, tab)

	saveButton := mustFindButtonByText(t, tab, "Save")
	fynetest.Tap(saveButton)

	if !saved.UI.Autostart.Enabled {
		t.Fatalf("expected autostart to be saved as enabled")
	}
	if saved.UI.Autostart.Mode != config.AutostartModeBackground {
		t.Fatalf("expected autostart mode %q, got %q", config.AutostartModeBackground, saved.UI.Autostart.Mode)
	}

	statusLabel := mustFindLabelByPrefix(t, tab, "Saved")
	if got := strings.TrimSpace(statusLabel.Text); got != "Saved" {
		t.Fatalf("unexpected status text: %q", got)
	}

	if infoDialogCalls != 1 {
		t.Fatalf("expected one info dialog call, got %d", infoDialogCalls)
	}
	if infoDialogTitle != "Autostart in dev build" {
		t.Fatalf("unexpected info dialog title: %q", infoDialogTitle)
	}
	if !strings.Contains(infoDialogMessage, "dev builds do not support autorun sync") {
		t.Fatalf("unexpected info dialog message: %q", infoDialogMessage)
	}
}

func TestSettingsTabClearCacheSuccess(t *testing.T) {
	cfg := config.Default()

	calls := 0
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		Actions: ActionDependencies{
			OnClearCache: func() error {
				calls++

				return nil
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Maintenance")

	clearCacheButton := mustFindButtonByText(t, tab, "Clear cache")
	fynetest.Tap(clearCacheButton)

	if calls != 1 {
		t.Fatalf("expected clear cache action to be called once, got %d", calls)
	}

	statusLabel := mustFindLabelByPrefix(t, tab, "Cache cleared")
	if got := strings.TrimSpace(statusLabel.Text); got != "Cache cleared" {
		t.Fatalf("unexpected status text: %q", got)
	}
}

func TestSettingsTabClearCacheFailure(t *testing.T) {
	cfg := config.Default()

	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: cfg,
		},
		Actions: ActionDependencies{
			OnClearCache: func() error {
				return errors.New("boom")
			},
		},
	}

	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Maintenance")

	clearCacheButton := mustFindButtonByText(t, tab, "Clear cache")
	fynetest.Tap(clearCacheButton)

	statusLabel := mustFindLabelByPrefix(t, tab, "Cache clear failed:")
	if got := strings.TrimSpace(statusLabel.Text); got != "Cache clear failed: boom" {
		t.Fatalf("unexpected status text: %q", got)
	}
}

func TestSettingsTabClearCacheDisabledWhenUnavailable(t *testing.T) {
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Maintenance")

	clearCacheButton := mustFindButtonByText(t, tab, "Clear cache")
	if !clearCacheButton.Disabled() {
		t.Fatalf("expected clear cache button to be disabled when action is unavailable")
	}
}

func TestNewSafeHyperlinkInvalidURLUsesFallbackButton(t *testing.T) {
	status := widget.NewLabel("")
	link := newSafeHyperlink("Source", "://not-a-url", status)
	button, ok := link.(*widget.Button)
	if !ok {
		t.Fatalf("expected fallback button for invalid URL, got %T", link)
	}
	_ = fynetest.NewTempWindow(t, button)

	fynetest.Tap(button)

	if !strings.HasPrefix(status.Text, "Source link is unavailable:") {
		t.Fatalf("unexpected fallback status text: %q", status.Text)
	}
}

func TestNewSafeHyperlinkValidURLReturnsHyperlink(t *testing.T) {
	link := newSafeHyperlink("Source", "https://example.com", widget.NewLabel(""))
	if _, ok := link.(*widget.Hyperlink); !ok {
		t.Fatalf("expected hyperlink for valid URL, got %T", link)
	}
}

func mustFindButtonByText(t *testing.T, root fyne.CanvasObject, text string) *widget.Button {
	t.Helper()
	var found *widget.Button
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		button, ok := object.(*widget.Button)
		if !ok {
			return false
		}
		if strings.TrimSpace(button.Text) != text {
			return false
		}
		found = button

		return true
	})
	if found != nil {
		return found
	}
	t.Fatalf("button %q not found", text)

	return nil
}

func mustSelectAppTabByText(t *testing.T, root fyne.CanvasObject, title string) {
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
			if strings.TrimSpace(item.Text) != title {
				continue
			}
			foundTabs = tabs
			foundItem = item

			return true
		}

		return false
	})
	if foundTabs == nil || foundItem == nil {
		t.Fatalf("tab %q not found", title)
	}
	fyne.DoAndWait(func() {
		foundTabs.Select(foundItem)
	})
}

func mustFindEntryByPlaceholder(t *testing.T, root fyne.CanvasObject, placeholder string) *widget.Entry {
	t.Helper()
	var found *widget.Entry
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		entry, ok := object.(*widget.Entry)
		if wrapped, isWrapped := object.(*escEntry); isWrapped {
			entry, ok = &wrapped.Entry, true
		}
		if !ok {
			return false
		}
		if strings.TrimSpace(entry.PlaceHolder) != placeholder {
			return false
		}
		found = entry

		return true
	})
	if found != nil {
		return found
	}
	t.Fatalf("entry with placeholder %q not found", placeholder)

	return nil
}

func mustFindLabelByPrefix(t *testing.T, root fyne.CanvasObject, prefix string) *widget.Label {
	t.Helper()
	var found *widget.Label
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		label, ok := object.(*widget.Label)
		if !ok {
			return false
		}
		if !strings.HasPrefix(strings.TrimSpace(label.Text), prefix) {
			return false
		}
		found = label

		return true
	})
	if found != nil {
		return found
	}
	t.Fatalf("label with prefix %q not found", prefix)

	return nil
}

func mustFindTransportSelect(t *testing.T, root fyne.CanvasObject) *widget.Select {
	t.Helper()
	var found *widget.Select
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		selectWidget, ok := object.(*widget.Select)
		if !ok {
			return false
		}
		if !hasOption(selectWidget.Options, transportOptionIP) {
			return false
		}
		if !hasOption(selectWidget.Options, transportOptionSerial) {
			return false
		}
		found = selectWidget

		return true
	})
	if found != nil {
		return found
	}
	t.Fatalf("transport select not found")

	return nil
}

func hasOption(options []string, want string) bool {
	for _, option := range options {
		if strings.TrimSpace(option) == want {
			return true
		}
	}

	return false
}

func mustFindSelectWithOption(t *testing.T, root fyne.CanvasObject, option string) *widget.Select {
	t.Helper()
	var found *widget.Select
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		selectWidget, ok := object.(*widget.Select)
		if !ok {
			return false
		}
		for _, candidate := range selectWidget.Options {
			if strings.TrimSpace(candidate) != option {
				continue
			}
			found = selectWidget

			return true
		}

		return false
	})
	if found != nil {
		return found
	}
	t.Fatalf("select with option %q not found", option)

	return nil
}

func mustFindCheckByText(t *testing.T, root fyne.CanvasObject, text string) *widget.Check {
	t.Helper()
	var found *widget.Check
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		check, ok := object.(*widget.Check)
		if !ok {
			return false
		}
		if strings.TrimSpace(check.Text) != text {
			return false
		}
		found = check

		return true
	})
	if found != nil {
		return found
	}
	t.Fatalf("check %q not found", text)

	return nil
}

func walkCanvasObjects(root fyne.CanvasObject, visit func(fyne.CanvasObject) bool) bool {
	if root == nil {
		return false
	}
	if visit(root) {
		return true
	}

	switch object := root.(type) {
	case *fyne.Container:
		for _, child := range object.Objects {
			if walkCanvasObjects(child, visit) {
				return true
			}
		}
	case *chatsTabWidget:
		return walkCanvasObjects(object.content, visit)
	case *settingsTabWidget:
		return walkCanvasObjects(object.content, visit)
	case *chatSplit:
		return walkCanvasObjects(object.leading, visit) || walkCanvasObjects(object.trailing, visit)
	case *container.Split:
		if walkCanvasObjects(object.Leading, visit) {
			return true
		}
		if walkCanvasObjects(object.Trailing, visit) {
			return true
		}
	case *container.Scroll:
		if walkCanvasObjects(object.Content, visit) {
			return true
		}
	case *container.AppTabs:
		for _, item := range object.Items {
			if item == nil {
				continue
			}
			if walkCanvasObjects(item.Content, visit) {
				return true
			}
		}
	case *surfaceCard:
		if walkCanvasObjects(object.Content, visit) {
			return true
		}
	case *widget.Card:
		if walkCanvasObjects(object.Content, visit) {
			return true
		}
	case *widget.Form:
		for _, item := range object.Items {
			if item == nil {
				continue
			}
			if walkCanvasObjects(item.Widget, visit) {
				return true
			}
		}
	}

	return false
}

func waitForCondition(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		// Run checks on Fyne's UI thread to avoid racy reads of widget state.
		fyne.DoAndWait(func() {
			ok = check()
		})
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition was not met before timeout")
}

func TestSettingsTabBluetoothEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	cfg.Connection.BluetoothAddress = "AA:BB:CC:DD:EE:FF"
	for _, enabled := range []bool{false, true} {
		dep := bluetoothFormDependencies(nil)
		dep.Data.Config = cfg
		dep.Platform.BluetoothEnabled = enabled
		tab := newSettingsTab(dep, widget.NewLabel(""))
		_ = fynetest.NewTempWindow(t, tab)
		mustSelectAppTabByText(t, tab, "Connection")

		if got := mustFindTransportSelect(t, tab).Selected; got != transportOptionBluetooth {
			t.Fatalf("enabled %t: unexpected transport %q", enabled, got)
		}
		if check := mustFindCheckByText(t, tab, "Enable Bluetooth LE testing transport"); check.Visible() == enabled {
			t.Fatalf("enabled %t: testing checkbox visible %t", enabled, check.Visible())
		}
		// Pairing in the system settings leads nowhere without Bluetooth support.
		walkCanvasObjects(tab, func(object fyne.CanvasObject) bool {
			if button, ok := object.(*widget.Button); ok && button.Text == openBluetoothSettingsText {
				t.Fatalf("enabled %t: the system settings are offered", enabled)
			}
			if label, ok := object.(*widget.Label); ok && strings.Contains(label.Text, "OS Bluetooth settings") {
				t.Fatalf("enabled %t: found a hint to pair in the system settings", enabled)
			}

			return false
		})
	}
}

func TestSettingsTabBluetoothEnabledOffersTransportByDefault(t *testing.T) {
	dep := bluetoothFormDependencies(nil)
	dep.Data.Config = config.Default()
	dep.Platform.BluetoothEnabled = true
	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")
	if transportSelect := mustFindTransportSelect(t, tab); !hasOption(transportSelect.Options, transportOptionBluetooth) {
		t.Fatalf("Bluetooth is missing in %v", transportSelect.Options)
	}
}
