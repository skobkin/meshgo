package ui

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	nodeSettingsProfileFileExt = ".cfg"
	nodeSettingsProfileTimeout = 45 * time.Second
	// The import's own limit is for its writes, and it reads before them.
	nodeSettingsProfileImportDialogTimeout = nodeSettingsProfileTimeout + 20*time.Second +
		app.NodeProfileImportCompareTimeout
)

func newNodeImportExportPage(dep RuntimeDependencies) fyne.CanvasObject {
	status := widget.NewLabel("Import and export node settings using Android-compatible Meshtastic profile files.")
	status.Wrapping = fyne.TextWrapWord
	exportButton := widget.NewButton("Export profile…", nil)
	importButton := widget.NewButton("Import profile…", nil)
	keepExistingChannels := widget.NewCheck("Keep existing channels", nil)
	keepExistingChannels.SetChecked(false)
	channelHelp := widget.NewLabel("When enabled, channel settings from the profile are ignored.")
	channelHelp.Wrapping = fyne.TextWrapWord

	if dep.Actions.NodeSettings == nil {
		exportButton.Disable()
		importButton.Disable()
		status.SetText("Node settings service is unavailable.")
	}

	// setBusy keeps an export and an import apart.
	setBusy := func(busy bool) {
		for _, button := range []*widget.Button{exportButton, importButton} {
			if busy {
				button.Disable()
			} else {
				button.Enable()
			}
		}
	}
	exportFailed := func(err error) {
		setBusy(false)
		status.SetText(fmt.Sprintf("Export failed: %v", err))
		showErrorModal(dep, err)
	}
	exportCancelled := func() {
		setBusy(false)
		status.SetText("Export cancelled. No file was written.")
	}
	// saveExport asks where to put the profile which has been read.
	saveExport := func(window fyne.Window, export profileExport) {
		raw, err := app.EncodeDeviceProfile(export.profile)
		if err != nil {
			exportFailed(err)

			return
		}
		saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
			if err != nil {
				exportFailed(err)

				return
			}
			if writer == nil {
				exportCancelled()

				return
			}
			go func() {
				defer func() {
					_ = writer.Close()
				}()
				_, writeErr := writer.Write(raw)
				fyne.Do(func() {
					if writeErr != nil {
						exportFailed(writeErr)

						return
					}
					setBusy(false)
					status.SetText(export.status(writer.URI().Name()))
				})
			}()
		}, window)
		status.SetText("Choose where to save the profile.")
		saveDialog.SetFileName(export.fileName)
		saveDialog.SetFilter(storage.NewExtensionFileFilter([]string{nodeSettingsProfileFileExt}))
		saveDialog.Show()
	}

	exportButton.OnTapped = func() {
		window := currentRuntimeWindow(dep)
		if window == nil {
			showErrorModal(dep, fmt.Errorf("window is unavailable"))

			return
		}
		target, ok := localNodeSettingsTarget(dep)
		if !ok {
			showErrorModal(dep, fmt.Errorf("local node is unavailable"))

			return
		}
		setBusy(true)
		status.SetText("Reading the settings of the node. This can take a while.")
		go func() {
			export, err := readProfileExport(dep.Actions.NodeSettings, target)
			fyne.Do(func() {
				if err != nil {
					exportFailed(err)

					return
				}
				// What has been read may then be of two nodes.
				if localNodeSnapshot(dep).ID != target.NodeID {
					exportFailed(fmt.Errorf("the connected node changed, export the profile again"))

					return
				}
				export.fileName = defaultNodeSettingsProfileFilename(dep)
				if export.profile.GetFixedPosition() == nil {
					saveExport(window, export)

					return
				}
				status.SetText("Waiting for your choice about the coordinates.")
				showExportCoordinatesDialog(window, func(proceed, include bool) {
					if !proceed {
						exportCancelled()

						return
					}
					if !include {
						export.profile.FixedPosition = nil
						export.coordinatesLeftOut = true
					}
					saveExport(window, export)
				})
			})
		}()
	}

	importButton.OnTapped = func() {
		window := currentRuntimeWindow(dep)
		if window == nil {
			showErrorModal(dep, fmt.Errorf("window is unavailable"))

			return
		}
		target, ok := localNodeSettingsTarget(dep)
		if !ok {
			showErrorModal(dep, fmt.Errorf("local node is unavailable"))

			return
		}
		failed := func(err error) {
			setBusy(false)
			showErrorModal(dep, err)
		}
		openDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil {
				failed(err)

				return
			}
			if reader == nil {
				setBusy(false)

				return
			}
			keepChannels := keepExistingChannels.Checked
			go func() {
				defer func() {
					_ = reader.Close()
				}()
				raw, readErr := io.ReadAll(reader)
				if readErr != nil {
					fyne.Do(func() { failed(readErr) })

					return
				}
				profile, decodeErr := app.DecodeDeviceProfile(raw)
				if decodeErr != nil {
					fyne.Do(func() { failed(decodeErr) })

					return
				}
				summary := buildDeviceProfileImportSummary(profile, keepChannels, nodeCapabilitiesOf(dep))
				fyne.Do(func() {
					dialog.ShowConfirm(
						"Import node settings profile",
						summary,
						func(ok bool) {
							if !ok {
								setBusy(false)

								return
							}
							go func() {
								result, importErr := importProfileStatus(dep.Actions.NodeSettings, target, profile, app.NodeProfileImportOptions{
									KeepExistingChannels: keepChannels,
								}, reader.URI().Name())
								fyne.Do(func() {
									setBusy(false)
									status.SetText(result)
									if importErr != nil && !errors.Is(importErr, app.ErrSaveUnconfirmed) {
										showErrorModal(dep, importErr)
									}
								})
							}()
						},
						window,
					)
				})
			}()
		}, window)
		openDialog.SetFilter(storage.NewExtensionFileFilter([]string{nodeSettingsProfileFileExt}))
		setBusy(true)
		openDialog.Show()
	}

	return container.NewVBox(
		container.NewHBox(widget.NewLabel("Node settings profile"), newExperimentalMark(dep, experimentalProfiles)),
		status,
		keepExistingChannels,
		channelHelp,
		container.NewHBox(exportButton, importButton),
	)
}

// profileExport is a profile which has been read and isn't saved yet.
type profileExport struct {
	profile  *generated.DeviceProfile
	skipped  []app.NodeProfileSkip
	fileName string
	// coordinatesLeftOut is set if the user didn't want them in the file.
	coordinatesLeftOut bool
}

func readProfileExport(service NodeSettingsAction, target app.NodeSettingsTarget) (profileExport, error) {
	ctx, cancel, report := newNodeSettingsSaveContext(nodeSettingsProfileTimeout)
	defer cancel()

	profile, err := service.ExportProfile(ctx, target)
	if err != nil {
		return profileExport{}, err
	}

	return profileExport{profile: profile, skipped: report.Skipped()}, nil
}

// status tells what has been saved to the file.
func (e profileExport) status(fileName string) string {
	status := withSkippedSections(fmt.Sprintf("Exported profile to %s.", fileName), e.skipped)
	if e.coordinatesLeftOut {
		status += " You left out the coordinates of the fixed position."
	}

	return status
}

// showExportCoordinatesDialog asks whether the file may tell where the node is.
func showExportCoordinatesDialog(window fyne.Window, onAnswer func(proceed, include bool)) {
	message := widget.NewLabel("This node has a fixed position. The profile can contain its exact location, " +
		"which anyone you give the file to can see.")
	message.Wrapping = fyne.TextWrapWord
	include := widget.NewCheck("Include coordinates", nil)
	include.SetChecked(true)
	question := dialog.NewCustomConfirm("Export node settings profile", "Continue", "Cancel",
		container.NewVBox(message, include),
		func(ok bool) { onAnswer(ok, include.Checked) },
		window,
	)
	question.Resize(fyne.NewSize(440, 200))
	question.Show()
}

// importProfileFailureStatus is nodeSettingsSaveFailureStatus for an import,
// which has no Reload button of its own.
func importProfileFailureStatus(target app.NodeSettingsTarget, fileName string, err error) string {
	switch {
	case !errors.Is(err, app.ErrSaveUnconfirmed):
		return fmt.Sprintf("Import failed: %v.", err)
	case target.IsLocal:
		return fmt.Sprintf("No confirmation from the node for the import of %s. If it restarts, check its "+
			"settings once it is connected again. If it doesn't come back, restart it by hand.", fileName)
	default:
		return fmt.Sprintf("No confirmation from the remote node for the import of %s, so it may or may not "+
			"have been saved. Check its settings once it answers.", fileName)
	}
}

// importProfileStatus imports a profile and returns the status, which also
// tells about a failure.
func importProfileStatus(
	service NodeSettingsAction,
	target app.NodeSettingsTarget,
	profile *generated.DeviceProfile,
	options app.NodeProfileImportOptions,
	fileName string,
) (string, error) {
	ctx, cancel, report := newNodeSettingsSaveContext(nodeSettingsProfileImportDialogTimeout)
	defer cancel()

	err := service.ImportProfile(ctx, target, profile, options)
	status := fmt.Sprintf("Imported profile from %s.", fileName)
	skipped := report.Skipped()
	if err != nil {
		status = importProfileFailureStatus(target, fileName, err)
		// Their pages must not be advised now: a save there would go into the
		// edit session which is left open.
		skipped = slices.DeleteFunc(skipped, func(item app.NodeProfileSkip) bool {
			return item.Section == app.NodeProfileSectionMQTT || item.Section == app.NodeProfileSectionSerial
		})
	}

	return withSaveWarnings(withSkippedSections(status, skipped), report), err
}

func defaultNodeSettingsProfileFilename(dep RuntimeDependencies) string {
	nodeName := "node"
	if snapshot := localNodeSnapshot(dep); snapshot.Present {
		if name := strings.TrimSpace(snapshot.Node.LongName); name != "" {
			nodeName = sanitizeProfileFilenamePart(name)
		} else if name := strings.TrimSpace(snapshot.Node.ShortName); name != "" {
			nodeName = sanitizeProfileFilenamePart(name)
		}
	}

	return fmt.Sprintf("Meshtastic_%s_%s_nodeConfig%s", nodeName, time.Now().Format("2006-01-02"), nodeSettingsProfileFileExt)
}

func sanitizeProfileFilenamePart(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "node"
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	result := strings.Trim(b.String(), "_")
	if result == "" {
		return "node"
	}

	return result
}

func buildDeviceProfileSummary(profile *generated.DeviceProfile) string {
	return buildDeviceProfileImportSummary(profile, false, app.NodeCapabilities{})
}

func buildDeviceProfileImportSummary(
	profile *generated.DeviceProfile,
	keepExistingChannels bool,
	capabilities app.NodeCapabilities,
) string {
	if profile == nil {
		return "The selected file does not contain a Meshtastic device profile."
	}
	configCount := 0
	if cfg := profile.GetConfig(); cfg != nil {
		if cfg.GetDevice() != nil {
			configCount++
		}
		if cfg.GetPosition() != nil {
			configCount++
		}
		if cfg.GetPower() != nil {
			configCount++
		}
		if cfg.GetNetwork() != nil {
			configCount++
		}
		if cfg.GetDisplay() != nil {
			configCount++
		}
		if cfg.GetLora() != nil {
			configCount++
		}
		if cfg.GetBluetooth() != nil {
			configCount++
		}
		if cfg.GetSecurity() != nil {
			configCount++
		}
	}
	moduleCount := len(app.ProfileModules(profile.GetModuleConfig(), capabilities))

	channelSummary := "Channels: not included"
	if strings.TrimSpace(profile.GetChannelUrl()) != "" {
		if keepExistingChannels {
			channelSummary = "Channels: keep existing (profile channels will be ignored)"
		} else {
			channelSummary = "Channels: replace from profile\n\nWarning: replacing channels can disrupt mesh communication and remote administration."
		}
	}

	unmessageable := ""
	if profile.IsUnmessagable != nil {
		unmessageable = fmt.Sprintf("Unmessageable: %t\n", profile.GetIsUnmessagable())
	}

	if len(profile.GetConfig().GetSecurity().GetPrivateKey()) > 0 {
		channelSummary += "\n\nWarning: contains security keys. Importing it into another node gives both the same identity."
	}

	return fmt.Sprintf(
		"Import profile for \"%s\" / \"%s\"?\n\nConfig sections: %d\nModule sections: %d\nFixed position: %t\nRingtone: %t\nCanned messages: %t\n%s%s",
		orUnknown(profile.GetLongName()),
		orUnknown(profile.GetShortName()),
		configCount,
		moduleCount,
		profile.GetFixedPosition() != nil,
		profile.Ringtone != nil,
		profile.CannedMessages != nil,
		unmessageable,
		channelSummary,
	)
}

// withSkippedSections adds to a status what an export or import has left out.
func withSkippedSections(status string, skipped []app.NodeProfileSkip) string {
	var notes []string
	coordinates := false
	for _, item := range skipped {
		if item.Section == app.NodeProfileSectionFixedCoordinates {
			coordinates = true

			continue
		}
		notes = append(notes, profileSkipNote(item))
	}
	if len(notes) > 0 {
		status += " Left out: " + strings.Join(notes, "; ") + "."
	}
	if coordinates {
		status += " Fixed position is on, but MeshGo doesn't know its coordinates."
	}

	return status
}

func profileSkipNote(skipped app.NodeProfileSkip) string {
	switch skipped.Section {
	case app.NodeProfileSectionTAK:
		reason := "the node didn't send them"
		if !skipped.Availability.OK() {
			reason = availabilityNote(skipped.Availability)
			reason = strings.ToLower(reason[:1]) + reason[1:]
		}

		return fmt.Sprintf("TAK settings (%s)", reason)
	case app.NodeProfileSectionTrafficManagement:
		return "Traffic Management settings (MeshGo doesn't carry them over)"
	case app.NodeProfileSectionMeshBeacon:
		return "Mesh Beacon settings (MeshGo doesn't carry them over yet)"
	case app.NodeProfileSectionLicensed:
		return "licensed mode (a profile doesn't switch it on)"
	case app.NodeProfileSectionRingtone:
		return "ringtone (the node doesn't provide it)"
	case app.NodeProfileSectionCannedMessages:
		return "canned messages (the node doesn't provide them)"
	case app.NodeProfileSectionMQTT:
		return "MQTT settings (this firmware would switch Bluetooth off during the import, set them on the MQTT page)"
	case app.NodeProfileSectionSerial:
		return "Serial settings (this firmware would switch Bluetooth off during the import, set them on the Serial page)"
	case app.NodeProfileSectionLongName:
		return fmt.Sprintf("the end of the long name (the node keeps %d bytes)", skipped.Limit)
	default:
		return "settings which this version of MeshGo doesn't know"
	}
}
