package ui

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const droppedEditsStatus = "Reloaded user settings from device. Unsaved edits for another node were dropped."

func newNodeUserSettingsPage(dep RuntimeDependencies, saveGate *nodeSettingsSaveGate) (fyne.CanvasObject, func()) {
	const pageID = "device.user"
	nodeSettingsTabLogger.Debug("building node user settings page", "page_id", pageID, "service_configured", dep.Actions.NodeSettings != nil)

	controls := newNodeSettingsPageControls(dep, "Loading local node user settings…")
	saveButton := controls.saveButton
	cancelButton := controls.cancelButton
	reloadButton := controls.reloadButton

	nodeIDLabel := widget.NewLabel("unknown")
	nodeIDLabel.TextStyle = fyne.TextStyle{Monospace: true}

	longNameEntry := widget.NewEntry()
	shortNameEntry := widget.NewEntry()
	hamLicensedBox := widget.NewCheck("", nil)
	unmessageableBox := widget.NewCheck("", nil)

	longNameField := newNodeGatedField(longNameEntry)
	longNameField.note.Importance = widget.DangerImportance

	form := widget.NewForm(
		widget.NewFormItem("Node ID", nodeIDLabel),
		widget.NewFormItem("Long Name", longNameField.content),
		widget.NewFormItem("Short Name", shortNameEntry),
		widget.NewFormItem("Licensed amateur radio (HAM)", hamLicensedBox),
		widget.NewFormItem("Unmessageable", unmessageableBox),
	)

	var (
		current      app.NodeUserSettings
		baseline     app.NodeUserSettings
		dirty        bool
		saving       bool
		mu           sync.Mutex
		applyingForm atomic.Bool
		// fromStore is what the local store held when the form was last filled from it.
		fromStore app.NodeUserSettings
		// The settings of the node itself are read per connection: loaded tells
		// that the form has them, loading that they are on the way. The store lacks
		// the HAM flag, so it can't be saved without them. A load and a save never
		// run at once. opened tells that the tab has been shown.
		loaded     bool
		loading    bool
		opened     bool
		connection int
		// keepResult keeps a save's failure or the node's warning about it in
		// the status.
		keepResult bool
		// heldLicense is an unsaved edit of the licensed flag, which is cleared
		// with the connection until the node is loaded again.
		heldLicense *bool
		// loadQuiet and loadFailed are about the last load.
		loadQuiet, loadFailed bool
	)

	isConnected := func() bool {
		return isNodeSettingsConnected(dep)
	}

	localTarget := func() (app.NodeSettingsTarget, bool) {
		return localNodeSettingsTarget(dep)
	}

	setForm := func(settings app.NodeUserSettings) {
		nodeIDLabel.SetText(orUnknown(settings.NodeID))
		longNameEntry.SetText(settings.LongName)
		shortNameEntry.SetText(settings.ShortName)
		hamLicensedBox.SetChecked(settings.HamLicensed)
		unmessageableBox.SetChecked(settings.IsUnmessageable)
	}

	currentFromForm := func() app.NodeUserSettings {
		return app.NodeUserSettings{
			NodeID:          strings.TrimSpace(nodeIDLabel.Text),
			LongName:        strings.TrimSpace(longNameEntry.Text),
			ShortName:       strings.TrimSpace(shortNameEntry.Text),
			HamLicensed:     loaded && hamLicensedBox.Checked,
			IsUnmessageable: unmessageableBox.Checked,

			HamLicensedUnknown: !loaded,
		}
	}

	applyForm := func(settings app.NodeUserSettings) {
		applyingForm.Store(true)
		setForm(settings)
		applyingForm.Store(false)
	}

	updateButtons := func() {
		mu.Lock()
		activePage := ""
		if saveGate != nil {
			activePage = strings.TrimSpace(saveGate.ActivePage())
		}
		connected := isConnected()
		canSave := dep.Actions.NodeSettings != nil && connected && !saving && !loading && dirty && (activePage == "" || activePage == pageID)
		canCancel := !saving && dirty
		canReload := dep.Actions.NodeSettings != nil && !saving && !loading
		canLicense := loaded
		mu.Unlock()

		if canLicense {
			hamLicensedBox.Enable()
		} else {
			hamLicensedBox.Disable()
		}

		// As on Android, a name over the limit blocks the save until shortened.
		size, limit := len(strings.TrimSpace(longNameEntry.Text)), nodeCapabilitiesOf(dep).MaxLongNameBytes()
		if size > limit {
			longNameField.show(fmt.Sprintf("Long name is %d bytes; the node keeps at most %d.", size, limit))
			canSave = false
		} else {
			longNameField.show("")
		}

		controls.allowSave(canSave)
		if canCancel {
			cancelButton.Enable()
		} else {
			cancelButton.Disable()
		}
		if canReload {
			reloadButton.Enable()
		} else {
			reloadButton.Disable()
		}
	}

	localStoreSettings := func() (app.NodeUserSettings, bool) {
		target, ok := localTarget()
		if !ok {
			return app.NodeUserSettings{}, false
		}
		settings := app.NodeUserSettings{
			NodeID: target.NodeID,
		}
		snapshot := localNodeSnapshot(dep)
		if snapshot.Present {
			settings.LongName = strings.TrimSpace(snapshot.Node.LongName)
			settings.ShortName = strings.TrimSpace(snapshot.Node.ShortName)
			settings.IsUnmessageable = snapshot.Node.IsUnmessageable != nil && *snapshot.Node.IsUnmessageable
		}

		return settings, true
	}

	// waitingForDownload tells whether a download is what holds a load up.
	waitingForDownload := func() bool {
		return dep.Data.CurrentDownloadStatus != nil && !dep.Data.CurrentDownloadStatus().ChannelsReady && isConnected()
	}
	// licenseNote says why the licensed checkbox of the opened tab is disabled,
	// unless there is nothing to say about it.
	licenseNote := func() string {
		mu.Lock()
		missing, failed := opened && !loaded, loadFailed
		mu.Unlock()
		switch {
		case missing && failed:
			return "The licensed setting needs a successful reload."
		case missing && waitingForDownload():
			return "The licensed setting waits for the node's download."
		default:
			return ""
		}
	}

	refreshFromLocalStore := func() {
		next, ok := localStoreSettings()
		if !ok {
			nodeSettingsTabLogger.Debug("local node settings are unavailable: local node ID is unknown")
			controls.SetStatus("Local node ID is not available yet.", 0, 1)

			return
		}
		shouldApply := false
		keepStatus := false
		mu.Lock()
		if !dirty && !saving {
			fromStore = next
			// The store has no HAM flag, so keep the one last loaded or saved.
			switch {
			case !loaded:
				next.HamLicensedUnknown = true
			case baseline.NodeID == next.NodeID:
				next.HamLicensed = baseline.HamLicensed
			default:
				// The same node with a new number, of which the store may know
				// little yet.
				kept := baseline
				kept.NodeID = next.NodeID
				kept.LongName = cmp.Or(next.LongName, kept.LongName)
				kept.ShortName = cmp.Or(next.ShortName, kept.ShortName)
				next = kept
			}
			baseline = next
			current = next
			shouldApply = true
			keepStatus = keepResult
		}
		mu.Unlock()
		if shouldApply {
			applyForm(next)
			nodeSettingsTabLogger.Debug("loaded node user settings from local store", "node_id", next.NodeID)
			if !keepStatus {
				controls.SetStatus(strings.TrimSpace("Loaded local node user settings. "+licenseNote()), 1, 1)
			}
		}
		updateButtons()
	}

	markDirty := func() {
		if applyingForm.Load() {
			return
		}
		mu.Lock()
		current = currentFromForm()
		dirty = current != baseline
		keepResult = false
		mu.Unlock()
		updateButtons()
	}

	longNameEntry.OnChanged = func(_ string) { markDirty() }
	shortNameEntry.OnChanged = func(_ string) { markDirty() }
	hamLicensedBox.OnChanged = func(_ bool) { markDirty() }
	unmessageableBox.OnChanged = func(_ bool) { markDirty() }

	cancelButton.OnTapped = func() {
		nodeSettingsTabLogger.Info("node user settings edit canceled", "page_id", pageID)
		var settings app.NodeUserSettings
		mu.Lock()
		settings = baseline
		current = settings
		dirty = false
		heldLicense = nil
		keepResult = false
		mu.Unlock()
		applyForm(settings)
		controls.SetStatus("Local edits reverted.", 1, 1)
		updateButtons()
	}

	// loadIfNeeded is set below, once there is something to load with.
	var loadIfNeeded func(quiet bool)

	saveButton.OnTapped = func() {
		nodeSettingsTabLogger.Info("node user settings save requested", "page_id", pageID)
		if dep.Actions.NodeSettings == nil {
			nodeSettingsTabLogger.Warn("node user settings save unavailable: service is not configured")
			controls.SetStatus("Save is unavailable: node settings service is not configured.", 0, 1)

			return
		}
		if !isConnected() {
			nodeSettingsTabLogger.Info("node user settings save blocked: device is disconnected", "page_id", pageID)
			controls.SetStatus("Save is unavailable while disconnected.", 0, 1)
			updateButtons()

			return
		}
		target, ok := localTarget()
		if !ok {
			nodeSettingsTabLogger.Warn("node user settings save failed: local node ID is unknown", "page_id", pageID)
			controls.SetStatus("Save failed: local node ID is not known yet.", 0, 1)

			return
		}
		if saveGate != nil && !saveGate.TryAcquire(pageID) {
			nodeSettingsTabLogger.Info("node user settings save blocked: another page save is active", "page_id", pageID, "active_page", saveGate.ActivePage())
			controls.SetStatus("Another settings save is in progress on a different page.", 0, 1)
			updateButtons()

			return
		}

		mu.Lock()
		saving = true
		keepResult = false
		current = currentFromForm()
		next := current
		mu.Unlock()
		nodeSettingsTabLogger.Info("saving node user settings", "page_id", pageID, "node_id", target.NodeID)
		controls.SetStatus("Saving user settings…", 1, 3)
		updateButtons()

		go func(settings app.NodeUserSettings) {
			ctx, cancel, report := newNodeSettingsSaveContext(nodeSettingsSaveTimeout)
			defer cancel()
			err := dep.Actions.NodeSettings.SaveUserSettings(ctx, target, settings)
			fyne.Do(func() {
				mu.Lock()
				saving = false
				if saveGate != nil {
					saveGate.Release(pageID)
				}
				if err != nil {
					nodeSettingsTabLogger.Warn("saving node user settings failed", "page_id", pageID, "node_id", target.NodeID, "error", err)
					keepResult = true
					controls.SetStatus(withSaveWarnings(nodeSettingsSaveFailureStatus(target, err), report), 0, 3)
				} else {
					nodeSettingsTabLogger.Info("saved node user settings", "page_id", pageID, "node_id", target.NodeID)
					baseline = settings
					current = settings
					if !loaded {
						// The connection which the flag came from is gone.
						baseline.HamLicensed, baseline.HamLicensedUnknown = false, true
						current = baseline
					}
					dirty = false
					heldLicense = nil
					keepResult = len(report.Warnings()) > 0
					controls.SetStatus(withSaveWarnings("Saved user settings.", report), 3, 3)
				}
				mu.Unlock()
				updateButtons()
				// A connection lost during the save leaves the tab to be loaded.
				loadIfNeeded(true)
			})
		}(next)
	}

	// reload reads the settings from the node. auto is for the load which the
	// user hasn't asked for: it keeps unsaved edits. quiet leaves the status
	// alone.
	reload := func(auto, quiet bool) {
		setStatus := func(text string, completed, total int) {
			if !quiet {
				controls.SetStatus(text, completed, total)
			}
		}
		nodeSettingsTabLogger.Info("node user settings reload requested", "page_id", pageID)
		target, ok := localTarget()
		if !ok {
			nodeSettingsTabLogger.Warn("node user settings reload failed: local node ID is unknown", "page_id", pageID)
			controls.SetStatus("Reload failed: local node ID is not known yet.", 0, 1)

			return
		}
		if dep.Actions.NodeSettings == nil {
			nodeSettingsTabLogger.Info("node settings service is unavailable: reloading from local store", "page_id", pageID, "node_id", target.NodeID)
			refreshFromLocalStore()

			return
		}
		if !auto && !isConnected() {
			nodeSettingsTabLogger.Info("node user settings reload blocked: device is disconnected", "page_id", pageID, "node_id", target.NodeID)
			controls.SetStatus("Reload from device is unavailable while disconnected.", 0, 2)

			return
		}

		nodeSettingsTabLogger.Info("reloading node user settings from device", "page_id", pageID, "node_id", target.NodeID)
		mu.Lock()
		if loading || saving {
			mu.Unlock()

			return
		}
		loading = true
		// The result of the last save stays until the user does something.
		quiet = quiet || auto && keepResult
		keepResult = keepResult && quiet
		loadQuiet, loadFailed = quiet, false
		startedOn := connection
		mu.Unlock()
		setStatus("Reloading user settings from device…", 1, 2)
		// Edits for another node are not carried over to this one.
		keepEdits := !controls.loads.fromAnotherNode()
		done := controls.trackLoad()
		updateButtons()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), nodeSettingsOpTimeout)
			defer cancel()
			fromNode, err := dep.Actions.NodeSettings.LoadUserSettings(ctx, target)
			fyne.Do(func() {
				mu.Lock()
				if connection != startedOn {
					// It may be about another node than the one connected now.
					mu.Unlock()
					done(context.Canceled)

					return
				}
				loading = false
				loadFailed = err != nil
				mu.Unlock()
				done(err)
				// A status which asks for a reload is outdated by this one.
				if controls.statusLabel.Text == loadedElsewhereStatus {
					quiet = false
				}
				if err != nil {
					nodeSettingsTabLogger.Warn("reloading node user settings from device failed", "page_id", pageID, "node_id", target.NodeID, "error", err)
					text := "Reload failed: " + err.Error()
					if note := licenseNote(); note != "" {
						text += ". " + note
					}
					setStatus(text, 0, 2)
					updateButtons()

					return
				}
				var settings app.NodeUserSettings
				mu.Lock()
				loaded = true
				baseline = fromNode
				if auto && dirty && keepEdits {
					settings = currentFromForm()
					settings.HamLicensed = fromNode.HamLicensed
				} else {
					settings = fromNode
				}
				if auto && heldLicense != nil && keepEdits {
					settings.HamLicensed = *heldLicense
				}
				dropped := auto && !keepEdits && (dirty || heldLicense != nil)
				heldLicense = nil
				current = settings
				dirty = current != baseline
				mu.Unlock()
				applyForm(settings)
				nodeSettingsTabLogger.Info("reloaded node user settings from device", "page_id", pageID, "node_id", target.NodeID)
				if dropped {
					controls.SetStatus(droppedEditsStatus, 2, 2)
				} else {
					setStatus("Reloaded user settings from device.", 2, 2)
				}
				updateButtons()
			})
		}()
	}
	reloadButton.OnTapped = func() { reload(false, false) }

	// loadIfNeeded loads the node's settings for a tab which has been shown and
	// doesn't have them.
	loadIfNeeded = func(quiet bool) {
		mu.Lock()
		needed := opened && !loaded && !loading && !saving
		keepStatus := quiet || keepResult
		mu.Unlock()
		if !needed || dep.Actions.NodeSettings == nil {
			return
		}
		if !nodeSettingsCanLoad(dep) {
			if !keepStatus && waitingForDownload() {
				controls.SetStatus(licenseNote(), 0, 2)
			}

			return
		}
		if _, ok := localTarget(); !ok {
			return
		}
		nodeSettingsTabLogger.Debug("loading node user settings for the opened tab", "page_id", pageID)
		reload(true, quiet)
	}

	// The page lives as long as the app, so the listener is never stopped.
	listenNodeStoreChanges(dep.Data.Bus, func() {
		next, ok := localStoreSettings()
		mu.Lock()
		changed := ok && next != fromStore
		mu.Unlock()
		if changed {
			refreshFromLocalStore()

			return
		}
		// Updates of other nodes must not overwrite the form or its status.
		updateButtons()
	})
	refreshFromLocalStore()
	watchNodeCapabilities(dep, updateButtons)

	if dep.Data.Bus != nil {
		nodeSettingsTabLogger.Debug("starting node settings page listener for connection status updates", "page_id", pageID)
		connSub := dep.Data.Bus.Subscribe(bus.TopicConnStatus)
		go func() {
			for raw := range connSub {
				// The event, not the current status: the connection may be back.
				status, ok := raw.(busmsg.ConnectionStatus)
				lost := ok && status.State != busmsg.ConnectionStateConnected
				fyne.Do(func() {
					nodeSettingsTabLogger.Debug("received connection status update for node settings page", "page_id", pageID)
					if lost {
						// The next connection may be to another node.
						mu.Lock()
						interrupted := loading && !loadQuiet
						loadFailed = false
						connection++
						loading = false
						loaded = false
						if !current.HamLicensedUnknown && current.HamLicensed != baseline.HamLicensed {
							edit := current.HamLicensed
							heldLicense = &edit
						}
						baseline.HamLicensed, baseline.HamLicensedUnknown = false, true
						current.HamLicensed, current.HamLicensedUnknown = false, true
						dirty = current != baseline
						mu.Unlock()
						applyingForm.Store(true)
						hamLicensedBox.SetChecked(false)
						applyingForm.Store(false)
						if interrupted {
							controls.SetStatus("Reload failed: the connection was lost.", 0, 2)
						}
					}
					updateButtons()
				})
			}
		}()
		// Every new connection downloads anew, and the node can be asked after it.
		listenChangesOn(dep.Data.Bus, bus.TopicDownloadStatus, scheduleOnUI, func() { loadIfNeeded(false) })
	}
	updateButtons()

	content := container.NewVBox(
		widget.NewLabel("User settings can be edited and saved per page. Only one settings save can run at a time."),
		form,
	)

	onTabOpened := func() {
		mu.Lock()
		opened = true
		mu.Unlock()
		loadIfNeeded(false)
	}

	return wrapNodeSettingsPage(content, controls), onTabOpened
}
