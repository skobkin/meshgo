package ui

import (
	"fmt"
	"io"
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
	nodeSettingsProfileImportDialogTimeout = nodeSettingsProfileTimeout + 20*time.Second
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
		saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
			if err != nil {
				showErrorModal(dep, err)

				return
			}
			if writer == nil {
				return
			}
			go func() {
				defer func() {
					_ = writer.Close()
				}()
				exported, exportErr := exportProfileStatus(dep.Actions.NodeSettings, target, writer.URI().Name(), func(raw []byte) error {
					_, err := writer.Write(raw)

					return err
				})
				fyne.Do(func() {
					if exportErr != nil {
						status.SetText(fmt.Sprintf("Export failed: %v", exportErr))
						showErrorModal(dep, exportErr)

						return
					}
					status.SetText(exported)
				})
			}()
		}, window)
		saveDialog.SetFileName(defaultNodeSettingsProfileFilename(dep))
		saveDialog.SetFilter(storage.NewExtensionFileFilter([]string{nodeSettingsProfileFileExt}))
		saveDialog.Show()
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
		openDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil {
				showErrorModal(dep, err)

				return
			}
			if reader == nil {
				return
			}
			keepChannels := keepExistingChannels.Checked
			go func() {
				defer func() {
					_ = reader.Close()
				}()
				raw, readErr := io.ReadAll(reader)
				if readErr != nil {
					fyne.Do(func() { showErrorModal(dep, readErr) })

					return
				}
				profile, decodeErr := app.DecodeDeviceProfile(raw)
				if decodeErr != nil {
					fyne.Do(func() { showErrorModal(dep, decodeErr) })

					return
				}
				summary := buildDeviceProfileImportSummary(profile, keepChannels, nodeCapabilitiesOf(dep))
				fyne.Do(func() {
					dialog.ShowConfirm(
						"Import node settings profile",
						summary,
						func(ok bool) {
							if !ok {
								return
							}
							go func() {
								result, importErr := importProfileStatus(dep.Actions.NodeSettings, target, profile, app.NodeProfileImportOptions{
									KeepExistingChannels: keepChannels,
								}, reader.URI().Name())
								fyne.Do(func() {
									status.SetText(result)
									if importErr != nil {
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
		openDialog.Show()
	}

	return container.NewVBox(
		widget.NewLabel("Node settings profile"),
		status,
		keepExistingChannels,
		channelHelp,
		container.NewHBox(exportButton, importButton),
	)
}

// exportProfileStatus exports a profile and returns what to tell about it.
func exportProfileStatus(
	service NodeSettingsAction,
	target app.NodeSettingsTarget,
	fileName string,
	write func([]byte) error,
) (string, error) {
	ctx, cancel, report := newNodeSettingsSaveContext(nodeSettingsProfileTimeout)
	defer cancel()

	profile, err := service.ExportProfile(ctx, target)
	if err != nil {
		return "", err
	}
	raw, err := app.EncodeDeviceProfile(profile)
	if err != nil {
		return "", err
	}
	if err := write(raw); err != nil {
		return "", err
	}

	return withSkippedSections(fmt.Sprintf("Exported profile to %s.", fileName), report.Skipped()), nil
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
	if err != nil {
		status = fmt.Sprintf("Import failed: %v.", err)
	}

	return withSaveWarnings(withSkippedSections(status, report.Skipped()), report), err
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
		status += " Fixed position is on, but its coordinates aren't exported."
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
	case app.NodeProfileSectionLongName:
		return fmt.Sprintf("the end of the long name (the node keeps %d bytes)", skipped.Limit)
	default:
		return "settings which this version of MeshGo doesn't know"
	}
}
