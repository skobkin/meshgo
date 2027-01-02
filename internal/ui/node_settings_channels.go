package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/resources"
)

const (
	nodeChannelsSettingsPageID      = "radio.channels"
	nodeChannelsDefaultNameMaxBytes = 11
	nodeChannelsEditTimeoutScale    = 3
	nodeChannelsIndicatorIconSize   = 32
	nodeChannelsFallbackTitle       = "LongFast"

	nodeChannelsChangedStatus = "The channels on the node have changed since they were loaded. Nothing was saved. " +
		"Press Reload to load them, then repeat your changes."
	// nodeChannelsChangedHint follows the reason of a save which failed.
	nodeChannelsChangedHint = "The channels on the node have changed since they were loaded. " +
		"Press Reload to load them, then repeat your changes."
)

// nodeChannelsLoad says what a load of the channel page is for.
type nodeChannelsLoad struct {
	// status reports the load in the status line.
	status bool
	// refresh is a load which the user hasn't asked for: it is dropped if there
	// are unsaved edits when it arrives.
	refresh bool
	// failedSave is set for the load which follows a failed save. It keeps the
	// draft.
	failedSave *nodeChannelsFailedSave
}

type nodeChannelsFailedSave struct {
	// written holds what this save and the failed ones before it may have
	// written since the last load.
	written [][]app.NodeChannelSettings
	status  string
}

var nodeChannelPositionPrecisionOptions = []uint32{0, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 32}

func newNodeChannelsSettingsPage(dep RuntimeDependencies, saveGate *nodeSettingsSaveGate) (fyne.CanvasObject, func()) {
	const pageID = nodeChannelsSettingsPageID
	nodeSettingsTabLogger.Debug("building node channels settings page", "page_id", pageID, "service_configured", dep.Actions.NodeSettings != nil)

	controls := newNodeSettingsPageControls(dep, "Loading channel settings…")
	saveButton := controls.saveButton
	cancelButton := controls.cancelButton
	reloadButton := controls.reloadButton

	nodeIDLabel := widget.NewLabel("unknown")
	nodeIDLabel.TextStyle = fyne.TextStyle{Monospace: true}
	summaryLabel := widget.NewLabel("No channels loaded")
	statusHint := widget.NewLabel("Reorder, add, edit, and delete channels locally, then click Save to upload to the device.")
	statusHint.Wrapping = fyne.TextWrapWord
	rows := container.NewVBox()
	addButton := widget.NewButtonWithIcon("Add channel", theme.ContentAddIcon(), nil)
	clearButton := widget.NewButtonWithIcon("Clear", theme.DeleteIcon(), nil)

	form := widget.NewForm(
		widget.NewFormItem("Node ID", nodeIDLabel),
		widget.NewFormItem("Channels", summaryLabel),
	)

	var (
		mu          sync.Mutex
		baseline    []app.NodeChannelSettings
		draft       []app.NodeChannelSettings
		maxSlots    = app.NodeChannelMaxSlots
		presetTitle = nodeChannelsFallbackTitle
		dirty       bool
		saving      bool
		// draftReplaced counts the times a load has replaced the draft.
		draftReplaced        int
		initialReloadStarted atomic.Bool

		// These are for the UI thread only. outdated tells that the node may hold
		// other channels than the loaded ones, opened that the tab has been shown,
		// and loadsStarted numbers the loads.
		outdated, opened bool
		loadsStarted     int
		// reloadAsked is the last status which a load makes untrue.
		reloadAsked string
		// failedSave is the last failed save, until a load has shown what it has
		// written.
		failedSave *nodeChannelsFailedSave
	)

	isConnected := func() bool {
		return isNodeSettingsConnected(dep)
	}

	localTarget := func() (app.NodeSettingsTarget, bool) {
		return localNodeSettingsTarget(dep)
	}

	updateSummary := func() {
		mu.Lock()
		count := len(draft)
		slots := maxSlots
		mu.Unlock()

		summaryLabel.SetText(fmt.Sprintf("%d of %d channels configured", count, slots))
	}

	setReloadAsked := func(text string, completed, total int) {
		reloadAsked = text
		controls.SetStatus(text, completed, total)
	}

	var refreshDraft func([]app.NodeChannelSettings)
	// refreshIfOutdated is set below, once there is something to load with.
	var refreshIfOutdated func()

	applyForm := func(items []app.NodeChannelSettings) {
		mu.Lock()
		draftCopy := cloneNodeChannelSettings(items)
		displayPresetTitle := strings.TrimSpace(presetTitle)
		mu.Unlock()

		rows.Objects = nil
		variant := currentThemeVariant()
		if displayPresetTitle == "" {
			displayPresetTitle = nodeChannelsFallbackTitle
		}

		for index, ch := range draftCopy {
			rowIndex := index
			rowSettings := cloneNodeChannelSettingsEntry(ch)

			row := buildNodeChannelRow(
				rowIndex,
				rowSettings,
				len(draftCopy),
				displayPresetTitle,
				variant,
				func() {
					mu.Lock()
					if rowIndex <= 0 || rowIndex >= len(draft) || saving {
						mu.Unlock()

						return
					}
					draft[rowIndex-1], draft[rowIndex] = draft[rowIndex], draft[rowIndex-1]
					next := cloneNodeChannelSettings(draft)
					mu.Unlock()
					refreshDraft(next)
				},
				func() {
					mu.Lock()
					if rowIndex < 0 || rowIndex+1 >= len(draft) || saving {
						mu.Unlock()

						return
					}
					draft[rowIndex], draft[rowIndex+1] = draft[rowIndex+1], draft[rowIndex]
					next := cloneNodeChannelSettings(draft)
					mu.Unlock()
					refreshDraft(next)
				},
				func() {
					mu.Lock()
					if rowIndex < 0 || rowIndex >= len(draft) || saving {
						mu.Unlock()

						return
					}
					current := cloneNodeChannelSettingsEntry(draft[rowIndex])
					opened := draftReplaced
					mu.Unlock()

					showNodeChannelEditDialog(dep, "Edit channel", current, func(updated app.NodeChannelSettings) {
						mu.Lock()
						if draftReplaced != opened {
							mu.Unlock()
							controls.SetStatus("The channel list was reloaded, so the edit was dropped. Edit the channel again.", 0, 1)

							return
						}
						if rowIndex < 0 || rowIndex >= len(draft) {
							mu.Unlock()

							return
						}
						draft[rowIndex] = cloneNodeChannelSettingsEntry(updated)
						next := cloneNodeChannelSettings(draft)
						mu.Unlock()
						refreshDraft(next)
					})
				},
				func() {
					mu.Lock()
					if rowIndex < 0 || rowIndex >= len(draft) || saving {
						mu.Unlock()

						return
					}
					draft = append(draft[:rowIndex], draft[rowIndex+1:]...)
					next := cloneNodeChannelSettings(draft)
					mu.Unlock()
					refreshDraft(next)
				},
			)
			rows.Add(row)
		}
		rows.Refresh()
		updateSummary()
	}

	refreshDraft = func(next []app.NodeChannelSettings) {
		mu.Lock()
		draft = cloneNodeChannelSettings(next)
		dirty = !nodeChannelSettingsListEqual(baseline, draft)
		mu.Unlock()
		applyForm(next)
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)
		// The edit may have undone the others.
		refreshIfOutdated()
	}

	updateButtons := func() {
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)
	}

	// A refresh which brings nothing new doesn't count as a replaced draft, so
	// that an open dialog survives it.
	applyLoadedSettings := func(next app.NodeChannelSettingsList, nextPresetTitle string, preserveDraft, refresh bool) {
		mu.Lock()
		if next.MaxSlots > 0 {
			maxSlots = next.MaxSlots
		} else {
			maxSlots = app.NodeChannelMaxSlots
		}
		presetTitle = strings.TrimSpace(nextPresetTitle)
		if presetTitle == "" {
			presetTitle = nodeChannelsFallbackTitle
		}
		// The second part finds channels which have only moved to other slots.
		changed := !nodeChannelSettingsListEqual(baseline, next.Channels) ||
			app.NodeChannelsChangedElsewhere(next.Channels, baseline, false)
		baseline = cloneNodeChannelSettings(next.Channels)
		// A kept draft which the node has by now takes over the slots with it.
		if !preserveDraft || nodeChannelSettingsListEqual(draft, next.Channels) {
			draft = cloneNodeChannelSettings(next.Channels)
			if !refresh || changed {
				draftReplaced++
			}
		}
		dirty = !nodeChannelSettingsListEqual(baseline, draft)
		currentDraft := cloneNodeChannelSettings(draft)
		mu.Unlock()

		nodeIDLabel.SetText(orUnknown(next.NodeID))
		applyForm(currentDraft)
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)
	}

	reloadFromDevice := func(load nodeChannelsLoad) {
		target, ok := localTarget()
		if !ok {
			nodeSettingsTabLogger.Warn("node channels settings reload failed: local node ID is unknown", "page_id", pageID)
			setReloadAsked("Reload failed: local node ID is not known yet.", 0, 1)

			return
		}
		if dep.Actions.NodeSettings == nil {
			nodeSettingsTabLogger.Warn("node channels settings reload unavailable: service is not configured", "page_id", pageID)
			controls.SetStatus("Reload is unavailable: node settings service is not configured.", 0, 1)

			return
		}
		if !isConnected() {
			if load.failedSave != nil {
				// The status of the save says more, until a load has succeeded.
				reloadAsked = load.failedSave.status
			} else {
				setReloadAsked("Reload from device is unavailable while disconnected.", 0, 2)
			}
			updateButtons()

			return
		}

		if load.status {
			controls.SetStatus("Reloading channel settings from device…", 1, 2)
		}

		// A draft doesn't carry over to another node.
		preserveDraft := load.failedSave != nil && !controls.loads.fromAnotherNode()
		outdated = false
		loadsStarted++
		number := loadsStarted
		done := controls.trackLoad()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), nodeSettingsOpTimeout*nodeChannelsEditTimeoutScale)
			defer cancel()
			loaded, err := dep.Actions.NodeSettings.LoadChannelSettings(ctx, target)
			displayPresetTitle := nodeChannelsFallbackTitle
			if err == nil {
				loraSettings, loraErr := dep.Actions.NodeSettings.LoadLoRaSettings(ctx, target)
				if loraErr != nil {
					nodeSettingsTabLogger.Debug("node channels settings fallback title uses default preset", "page_id", pageID, "node_id", target.NodeID, "error", loraErr)
				} else {
					displayPresetTitle = strings.TrimSpace(nodeLoRaPrimaryChannelTitle(loraSettings, ""))
					if displayPresetTitle == "" {
						displayPresetTitle = nodeChannelsFallbackTitle
					}
				}
			}
			fyne.Do(func() {
				if load.refresh && err == nil {
					mu.Lock()
					edited := dirty || saving
					mu.Unlock()
					// A later load has the newer list. And edits made meanwhile
					// belong to the old one, which the save is to be checked
					// against.
					if number != loadsStarted || edited {
						outdated = outdated || edited
						done(context.Canceled)
						updateButtons()
						// This one may have kept a later load from refreshing.
						refreshIfOutdated()

						return
					}
				}
				done(err)
				if err == nil {
					failedSave = nil
				}
				// Edits which were undone meanwhile are not to be kept.
				mu.Lock()
				preserveDraft := preserveDraft && dirty
				mu.Unlock()
				licensed, _ := nodeCapabilitiesOf(dep).Licensed()
				switch {
				case err != nil:
					nodeSettingsTabLogger.Warn("reloading node channels settings from device failed", "page_id", pageID, "node_id", target.NodeID, "error", err)
					if load.status {
						setReloadAsked("Reload failed: "+err.Error(), 0, 2)
					}
					if load.failedSave != nil && controls.statusLabel.Text == load.failedSave.status {
						// The next load which succeeds outdates the save's status.
						reloadAsked = load.failedSave.status
					}
					updateButtons()
					// The next occasion tries again, but not at once, unless
					// there was a new download meanwhile.
					if !outdated {
						outdated = true

						return
					}
				case preserveDraft && app.NodeChannelsChangedElsewhere(loaded.Channels, baseline, licensed, load.failedSave.written...):
					// The old baseline stays, so that the next save is refused.
					outdated = true
					setReloadAsked(strings.TrimSuffix(load.failedSave.status, ".")+". "+nodeChannelsChangedHint, 0, 3)
					updateButtons()
				default:
					// A status which asks for a reload is outdated by this one.
					shown := controls.statusLabel.Text
					report := load.status || shown == loadedElsewhereStatus || shown == reloadAsked
					applyLoadedSettings(loaded, displayPresetTitle, preserveDraft, load.refresh)
					if report {
						controls.SetStatus("Reloaded channel settings from device.", 2, 2)
					}
				}
				refreshIfOutdated()
			})
		}()
	}

	// refreshIfOutdated loads the channels again for an opened page which has
	// nothing to lose. After a failed save that is so with edits too, as its load
	// keeps them.
	refreshIfOutdated = func() {
		load := nodeChannelsLoad{refresh: true}
		mu.Lock()
		busy := saving || dirty
		if !saving && dirty && failedSave != nil && !controls.loads.fromAnotherNode() {
			load, busy = nodeChannelsLoad{failedSave: failedSave}, false
		}
		mu.Unlock()
		if !opened || !outdated || busy || controls.loads.running > 0 {
			return
		}
		if dep.Actions.NodeSettings == nil || !isConnected() || !nodeSettingsCanLoad(dep) {
			return
		}
		if _, ok := localTarget(); !ok {
			return
		}
		nodeSettingsTabLogger.Debug("refreshing outdated node channels settings", "page_id", pageID)
		reloadFromDevice(load)
	}

	tryStartInitialReload := func(reason string) {
		if !initialReloadStarted.CompareAndSwap(false, true) {
			return
		}
		nodeSettingsTabLogger.Debug("starting initial node channels settings load", "page_id", pageID, "reason", reason)
		reloadFromDevice(nodeChannelsLoad{status: true})
	}

	addButton.OnTapped = func() {
		mu.Lock()
		if saving {
			mu.Unlock()

			return
		}
		if len(draft) >= maxSlots {
			mu.Unlock()
			controls.SetStatus(fmt.Sprintf("No free channel slots left (%d max).", maxSlots), 0, 1)

			return
		}
		initial := defaultNodeChannelSettings()
		mu.Unlock()

		showNodeChannelEditDialog(dep, "Add channel", initial, func(next app.NodeChannelSettings) {
			mu.Lock()
			if saving || len(draft) >= maxSlots {
				mu.Unlock()

				return
			}
			draft = append(draft, cloneNodeChannelSettingsEntry(next))
			nextDraft := cloneNodeChannelSettings(draft)
			mu.Unlock()
			refreshDraft(nextDraft)
		})
	}

	clearButton.OnTapped = func() {
		mu.Lock()
		if saving || len(draft) == 0 {
			mu.Unlock()

			return
		}
		draft = nil
		nextDraft := cloneNodeChannelSettings(draft)
		mu.Unlock()
		refreshDraft(nextDraft)
		controls.SetStatus("Cleared local channel list.", 1, 1)
	}

	cancelButton.OnTapped = func() {
		mu.Lock()
		draft = cloneNodeChannelSettings(baseline)
		dirty = false
		nextDraft := cloneNodeChannelSettings(draft)
		mu.Unlock()
		applyForm(nextDraft)
		controls.SetStatus("Local edits reverted.", 1, 1)
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)
		refreshIfOutdated()
	}

	saveButton.OnTapped = func() {
		if dep.Actions.NodeSettings == nil {
			controls.SetStatus("Save is unavailable: node settings service is not configured.", 0, 1)

			return
		}
		if !isConnected() {
			controls.SetStatus("Save is unavailable while disconnected.", 0, 1)
			updateButtonsForNodeChannels(
				dep,
				saveGate,
				&mu,
				&dirty,
				&saving,
				&draft,
				&maxSlots,
				controls,
				cancelButton,
				reloadButton,
				addButton,
				clearButton,
				isConnected,
			)

			return
		}
		target, ok := localTarget()
		if !ok {
			controls.SetStatus("Save failed: local node ID is not known yet.", 0, 1)

			return
		}
		if saveGate != nil && !saveGate.TryAcquire(pageID) {
			controls.SetStatus("Another settings save is in progress on a different page.", 0, 1)
			updateButtonsForNodeChannels(
				dep,
				saveGate,
				&mu,
				&dirty,
				&saving,
				&draft,
				&maxSlots,
				controls,
				cancelButton,
				reloadButton,
				addButton,
				clearButton,
				isConnected,
			)

			return
		}

		mu.Lock()
		payload := app.NodeChannelSettingsList{
			NodeID:   strings.TrimSpace(target.NodeID),
			MaxSlots: maxSlots,
			Channels: cloneNodeChannelSettings(draft),

			Loaded:      cloneNodeChannelSettings(baseline),
			CheckLoaded: true,
		}
		saving = true
		mu.Unlock()
		// An earlier save may have ended with the same text as this one will.
		reloadAsked = ""
		controls.SetStatus("Saving channel settings…", 1, 3)
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)

		go func() {
			ctx, cancel, report := newNodeSettingsSaveContext(nodeSettingsOpTimeout * nodeChannelsEditTimeoutScale)
			defer cancel()
			err := dep.Actions.NodeSettings.SaveChannelSettings(ctx, target, payload)
			fyne.Do(func() {
				mu.Lock()
				saving = false
				if saveGate != nil {
					saveGate.Release(pageID)
				}
				if errors.Is(err, app.ErrNodeChannelsChanged) {
					mu.Unlock()
					// Nothing tells the page about a change made elsewhere.
					outdated = true
					setReloadAsked(nodeChannelsChangedStatus, 0, 3)
					updateButtons()
					// It may be what an earlier failed save has written, which a
					// load finds out without dropping the edits.
					refreshIfOutdated()

					return
				}
				if err != nil {
					mu.Unlock()
					status := withSaveWarnings(nodeSettingsSaveFailureStatus(target, err), report)
					controls.SetStatus(status, 0, 3)
					if !errors.Is(err, app.ErrSaveUnconfirmed) {
						showErrorModal(dep, fmt.Errorf("channel upload failed: %w", err))
					}
					written := [][]app.NodeChannelSettings{app.PlaceNodeChannels(payload.Channels, payload.MaxSlots)}
					if failedSave != nil {
						written = append(written, failedSave.written...)
					}
					failedSave = &nodeChannelsFailedSave{written: written, status: status}
					reloadFromDevice(nodeChannelsLoad{failedSave: failedSave})
					updateButtons()

					return
				}
				// As the node has them now, or the next save would take them for moved.
				placed := app.PlaceNodeChannels(payload.Channels, payload.MaxSlots)
				baseline = cloneNodeChannelSettings(placed)
				draft = cloneNodeChannelSettings(placed)
				dirty = false
				failedSave = nil
				nextDraft := cloneNodeChannelSettings(draft)
				mu.Unlock()
				applyForm(nextDraft)
				controls.SetStatus(withSaveWarnings("Saved channel settings.", report), 3, 3)
				updateButtonsForNodeChannels(
					dep,
					saveGate,
					&mu,
					&dirty,
					&saving,
					&draft,
					&maxSlots,
					controls,
					cancelButton,
					reloadButton,
					addButton,
					clearButton,
					isConnected,
				)
				// The download which follows the save may have ended already.
				refreshIfOutdated()
			})
		}()
	}

	reloadButton.OnTapped = func() {
		reloadFromDevice(nodeChannelsLoad{status: true})
	}

	// The page lives as long as the app, so the listener is never stopped.
	listenNodeStoreChanges(dep.Data.Bus, func() {
		updateButtonsForNodeChannels(
			dep,
			saveGate,
			&mu,
			&dirty,
			&saving,
			&draft,
			&maxSlots,
			controls,
			cancelButton,
			reloadButton,
			addButton,
			clearButton,
			isConnected,
		)
	})

	initial := app.NodeChannelSettingsList{MaxSlots: app.NodeChannelMaxSlots}
	if target, ok := localTarget(); ok {
		initial.NodeID = target.NodeID
	}
	applyLoadedSettings(initial, nodeChannelsFallbackTitle, false, false)
	if dep.Actions.NodeSettings == nil {
		controls.SetStatus("Channel settings are unavailable: node settings service is not configured.", 0, 1)
	} else {
		controls.SetStatus("Channel settings will load when this tab is opened.", 0, 1)
	}

	if dep.Data.Bus != nil {
		connSub := dep.Data.Bus.Subscribe(bus.TopicConnStatus)
		go func() {
			for range connSub {
				fyne.Do(func() {
					updateButtonsForNodeChannels(
						dep,
						saveGate,
						&mu,
						&dirty,
						&saving,
						&draft,
						&maxSlots,
						controls,
						cancelButton,
						reloadButton,
						addButton,
						clearButton,
						isConnected,
					)
				})
			}
		}()
	}
	// Every new download, as after a save, an import or a reconnect, may bring
	// other channels. This has to be noticed while the tab is hidden too.
	listenChangesOn(dep.Data.Bus, bus.TopicDownloadStatus, scheduleOnUI, func() {
		if dep.Data.CurrentDownloadStatus != nil && !dep.Data.CurrentDownloadStatus().ChannelsReady {
			outdated = true
		}
	})
	content := container.NewVBox(
		form,
		statusHint,
		container.NewHBox(layout.NewSpacer(), addButton, clearButton),
		widget.NewSeparator(),
		rows,
	)

	onTabOpened := func() {
		if dep.Actions.NodeSettings == nil {
			return
		}
		opened = true
		tryStartInitialReload("tab_opened")
		refreshIfOutdated()
	}

	return wrapNodeSettingsPage(content, controls), onTabOpened
}

func updateButtonsForNodeChannels(
	dep RuntimeDependencies,
	saveGate *nodeSettingsSaveGate,
	mu *sync.Mutex,
	dirty *bool,
	saving *bool,
	draft *[]app.NodeChannelSettings,
	maxSlots *int,
	controls *nodeSettingsPageControls,
	cancelButton *widget.Button,
	reloadButton *widget.Button,
	addButton *widget.Button,
	clearButton *widget.Button,
	isConnected func() bool,
) {
	mu.Lock()
	activePage := ""
	if saveGate != nil {
		activePage = strings.TrimSpace(saveGate.ActivePage())
	}
	isDirty := *dirty
	isSaving := *saving
	currentCount := len(*draft)
	slots := *maxSlots
	canAdd := dep.Actions.NodeSettings != nil && !isSaving && currentCount < slots
	canSave := dep.Actions.NodeSettings != nil && isConnected() && !isSaving && isDirty && (activePage == "" || activePage == nodeChannelsSettingsPageID)
	canCancel := !isSaving && isDirty
	canReload := dep.Actions.NodeSettings != nil && !isSaving
	canClear := dep.Actions.NodeSettings != nil && !isSaving && currentCount > 0
	mu.Unlock()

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
	if canAdd {
		addButton.Enable()
	} else {
		addButton.Disable()
	}
	if canClear {
		clearButton.Enable()
	} else {
		clearButton.Disable()
	}
}

func buildNodeChannelRow(
	index int,
	channel app.NodeChannelSettings,
	total int,
	presetTitle string,
	variant fyne.ThemeVariant,
	onMoveUp func(),
	onMoveDown func(),
	onEdit func(),
	onDelete func(),
) fyne.CanvasObject {
	isPrimary := index == 0
	title := nodeChannelTitle(fmt.Sprintf("%d. %s", index+1, nodeChannelDisplayTitle(channel, index, presetTitle)), isPrimary)

	icons := buildNodeChannelIndicatorIcons(channel, variant, isPrimary)
	indicators := container.New(layout.NewCenterLayout(), container.NewHBox(icons...))

	moveUpButton := widget.NewButtonWithIcon("", theme.MoveUpIcon(), onMoveUp)
	moveDownButton := widget.NewButtonWithIcon("", theme.MoveDownIcon(), onMoveDown)
	editButton := widget.NewButtonWithIcon("", theme.DocumentCreateIcon(), onEdit)
	deleteButton := widget.NewButtonWithIcon("", theme.DeleteIcon(), onDelete)

	if index == 0 {
		moveUpButton.Disable()
	}
	if index >= total-1 {
		moveDownButton.Disable()
	}

	left := container.NewBorder(nil, nil, nil, indicators, title)
	actions := container.NewHBox(moveUpButton, moveDownButton, editButton, deleteButton)

	return newSurfaceCard("", container.NewBorder(nil, nil, nil, actions, left))
}

func buildNodeChannelIndicatorIcons(channel app.NodeChannelSettings, variant fyne.ThemeVariant, isPrimary bool) []fyne.CanvasObject {
	icons := make([]fyne.CanvasObject, 0, 6)
	if isPrimary {
		icons = append(icons, nodeChannelIcon(resources.UIIconBadgePrimary, variant))
	}
	if channel.PositionPrecision > 0 {
		icons = append(icons, nodeChannelIcon(resources.UIIconMapNodeMarker, variant))
	}
	if channel.UplinkEnabled {
		icons = append(icons, nodeChannelIcon(resources.UIIconCloudUpload, variant))
	}
	if channel.DownlinkEnabled {
		icons = append(icons, nodeChannelIcon(resources.UIIconCloudDownload, variant))
	}
	if channel.Muted {
		icons = append(icons, nodeChannelIcon(resources.UIIconSpeakerMute, variant))
	}
	icons = append(icons, nodeChannelIcon(nodeChannelEncryptionIcon(channel), variant))

	return icons
}

func nodeChannelTitle(text string, isPrimary bool) fyne.CanvasObject {
	style := widget.RichTextStyleInline
	if isPrimary {
		style.TextStyle = fyne.TextStyle{Bold: true}
		style.ColorName = theme.ColorNameSuccess
	}

	return widget.NewRichText(&widget.TextSegment{
		Text:  text,
		Style: style,
	})
}

func nodeChannelIcon(icon resources.UIIcon, variant fyne.ThemeVariant) fyne.CanvasObject {
	res := resources.UIIconResource(icon, variant)
	size := fyne.NewSquareSize(nodeChannelsIndicatorIconSize)
	if res == nil {
		return container.NewGridWrap(size, widget.NewIcon(theme.BrokenImageIcon()))
	}

	return container.NewGridWrap(size, widget.NewIcon(res))
}

func nodeChannelEncryptionIcon(channel app.NodeChannelSettings) resources.UIIcon {
	lowEntropy := len(channel.PSK) <= 1
	precise := channel.PositionPrecision == 32
	if !lowEntropy {
		return resources.UIIconLockGreen
	}
	if precise && channel.UplinkEnabled {
		return resources.UIIconLockRedWarning
	}
	if precise {
		return resources.UIIconLockRed
	}

	return resources.UIIconLockYellow
}

func showNodeChannelEditDialog(
	dep RuntimeDependencies,
	title string,
	initial app.NodeChannelSettings,
	onSave func(app.NodeChannelSettings),
) {
	window := currentRuntimeWindow(dep)
	if window == nil {
		return
	}

	nameEntry := widget.NewEntry()
	nameEntry.Validator = nodeSettingsValidator(parseNodeChannelName)
	nameEntry.SetText(strings.TrimSpace(initial.Name))
	pskEntry := widget.NewEntry()
	pskEntry.Password = true
	pskEntry.Validator = nodeSettingsValidator(parseNodeChannelPSK)
	pskEntry.SetText(encodeNodeSettingsKeyBase64(initial.PSK))
	pskCopyButton := widget.NewButton("Copy", nil)
	uplinkBox := widget.NewCheck("", nil)
	uplinkBox.SetChecked(initial.UplinkEnabled)
	downlinkBox := widget.NewCheck("", nil)
	downlinkBox.SetChecked(initial.DownlinkEnabled)
	muteBox := widget.NewCheck("", nil)
	muteBox.SetChecked(initial.Muted)
	positionOptions := nodeChannelPositionPrecisionLabels()
	initialPositionLabel := nodeChannelPositionPrecisionLabel(initial.PositionPrecision)
	if !containsString(positionOptions, initialPositionLabel) {
		positionOptions = append(positionOptions, initialPositionLabel)
	}
	positionSelect := widget.NewSelect(positionOptions, nil)
	positionSelect.SetSelected(initialPositionLabel)
	errorLabel := widget.NewLabel("")
	errorLabel.Wrapping = fyne.TextWrapWord
	pskField := container.NewBorder(nil, nil, nil, pskCopyButton, pskEntry)

	updatePSKCopyButton := func() {
		if strings.TrimSpace(pskEntry.Text) == "" {
			pskCopyButton.Disable()
		} else {
			pskCopyButton.Enable()
		}
	}

	form := widget.NewForm(
		widget.NewFormItem("Name", nameEntry),
		widget.NewFormItem("PSK (base64)", pskField),
		widget.NewFormItem("Uplink", uplinkBox),
		widget.NewFormItem("Downlink", downlinkBox),
		widget.NewFormItem("Muted", muteBox),
		widget.NewFormItem("Position precision", positionSelect),
	)
	hint := widget.NewLabel("Name max 11 bytes. PSK must decode to 0, 1, 16, or 32 bytes.")
	hint.Wrapping = fyne.TextWrapWord

	var modal dialog.Dialog
	cancelButton := widget.NewButton("Cancel", func() {
		if modal != nil {
			modal.Hide()
		}
	})
	saveButton := widget.NewButton("Save", func() {
		next, err := buildNodeChannelFromForm(nameEntry.Text, pskEntry.Text, uplinkBox.Checked, downlinkBox.Checked, muteBox.Checked, positionSelect.Selected)
		if err != nil {
			errorLabel.SetText("Validation failed: " + err.Error())

			return
		}
		next.ID = initial.ID
		next = next.WithHiddenFieldsOf(initial)
		errorLabel.SetText("")
		if modal != nil {
			modal.Hide()
		}
		onSave(next)
	})
	pskEntry.OnChanged = func(_ string) {
		updatePSKCopyButton()
	}
	pskCopyButton.OnTapped = func() {
		if err := copyTextToClipboard(pskEntry.Text); err != nil {
			errorLabel.SetText("Copy failed: " + err.Error())

			return
		}
		errorLabel.SetText("PSK copied.")
	}
	updatePSKCopyButton()
	buttons := container.NewHBox(layout.NewSpacer(), cancelButton, saveButton)
	content := container.NewVBox(form, hint, errorLabel, buttons)
	scroll := container.NewVScroll(content)
	scroll.SetMinSize(fyne.NewSize(520, 360))

	modal = dialog.NewCustomWithoutButtons(strings.TrimSpace(title), scroll, window)
	modal.Resize(fyne.NewSize(560, 420))
	modal.Show()
}

func buildNodeChannelFromForm(
	nameText string,
	pskText string,
	uplink bool,
	downlink bool,
	muted bool,
	positionLabel string,
) (app.NodeChannelSettings, error) {
	name, err := parseNodeChannelName(nameText)
	if err != nil {
		return app.NodeChannelSettings{}, err
	}
	psk, err := parseNodeChannelPSK(pskText)
	if err != nil {
		return app.NodeChannelSettings{}, err
	}
	position, err := parseNodeChannelPositionPrecision(positionLabel)
	if err != nil {
		return app.NodeChannelSettings{}, err
	}

	return app.NodeChannelSettings{
		Name:              name,
		PSK:               psk,
		UplinkEnabled:     uplink,
		DownlinkEnabled:   downlink,
		Muted:             muted,
		PositionPrecision: position,
	}, nil
}

func parseNodeChannelName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if len(name) > nodeChannelsDefaultNameMaxBytes {
		return "", fmt.Errorf("name must be at most %d bytes", nodeChannelsDefaultNameMaxBytes)
	}

	return name, nil
}

func parseNodeChannelPSK(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	decoded, err := decodeNodeSettingsKeyBase64(raw)
	if err != nil {
		return nil, fmt.Errorf("PSK is not valid base64")
	}
	switch len(decoded) {
	case 0, 1, 16, 32:
		return cloneNodeSettingsKeyBytes(decoded), nil
	default:
		return nil, fmt.Errorf("PSK must decode to 0, 1, 16, or 32 bytes")
	}
}

func parseNodeChannelPositionPrecision(label string) (uint32, error) {
	label = strings.TrimSpace(label)
	for _, option := range nodeChannelPositionPrecisionOptions {
		if nodeChannelPositionPrecisionLabel(option) == label {
			return option, nil
		}
	}
	if open := strings.LastIndex(label, "("); open >= 0 && strings.HasSuffix(label, ")") {
		raw := strings.TrimSpace(label[open+1 : len(label)-1])
		value, err := strconv.ParseUint(raw, 10, 32)
		if err == nil {
			return uint32(value), nil
		}
	}
	value, err := strconv.ParseUint(label, 10, 32)
	if err == nil {
		return uint32(value), nil
	}

	return 0, fmt.Errorf("unknown position precision selection")
}

func nodeChannelPositionPrecisionLabels() []string {
	labels := make([]string, 0, len(nodeChannelPositionPrecisionOptions))
	for _, option := range nodeChannelPositionPrecisionOptions {
		labels = append(labels, nodeChannelPositionPrecisionLabel(option))
	}

	return labels
}

func nodeChannelPositionPrecisionLabel(value uint32) string {
	switch value {
	case 0:
		return "Disabled"
	case 32:
		return "Precise"
	default:
		return fmt.Sprintf("~ %s", distanceLabel(nodeChannelPrecisionBitsToMeters(value)))
	}
}

func nodeChannelDisplayTitle(channel app.NodeChannelSettings, index int, presetTitle string) string {
	title := strings.TrimSpace(channel.Name)
	if title != "" {
		return title
	}
	title = strings.TrimSpace(presetTitle)
	if title != "" {
		return title
	}

	if index == 0 {
		return "Primary channel"
	}

	return fmt.Sprintf("Channel %d", index+1)
}

func nodeChannelPrecisionBitsToMeters(bits uint32) float64 {
	return 23905787.925008 * math.Pow(0.5, float64(bits))
}

func nodeChannelSettingsListEqual(left []app.NodeChannelSettings, right []app.NodeChannelSettings) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if !nodeChannelSettingsEqual(left[index], right[index]) {
			return false
		}
	}

	return true
}

func nodeChannelSettingsEqual(left app.NodeChannelSettings, right app.NodeChannelSettings) bool {
	return left.Equal(right)
}

func cloneNodeChannelSettings(values []app.NodeChannelSettings) []app.NodeChannelSettings {
	if len(values) == 0 {
		return nil
	}
	out := make([]app.NodeChannelSettings, 0, len(values))
	for _, value := range values {
		out = append(out, cloneNodeChannelSettingsEntry(value))
	}

	return out
}

func cloneNodeChannelSettingsEntry(value app.NodeChannelSettings) app.NodeChannelSettings {
	// A copy of the struct keeps what has no exported field.
	out := value
	out.Name = strings.TrimSpace(value.Name)
	out.PSK = cloneNodeSettingsKeyBytes(value.PSK)

	return out
}

func defaultNodeChannelSettings() app.NodeChannelSettings {
	return app.NodeChannelSettings{
		PSK: cloneNodeSettingsKeyBytes([]byte{1}),
	}
}

func currentThemeVariant() fyne.ThemeVariant {
	currentApp := fyne.CurrentApp()
	if currentApp == nil || currentApp.Settings() == nil {
		return theme.VariantDark
	}

	return currentApp.Settings().ThemeVariant()
}

func containsString(values []string, candidate string) bool {
	candidate = strings.TrimSpace(candidate)
	for _, value := range values {
		if strings.TrimSpace(value) == candidate {
			return true
		}
	}

	return false
}
