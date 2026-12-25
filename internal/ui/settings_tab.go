package ui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"go.bug.st/serial"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

const (
	transportOptionIP        = "IP"
	transportOptionSerial    = "Serial"
	transportOptionBluetooth = "Bluetooth LE (unstable)"
	autostartOptionNormal    = "Normal window"
	autostartOptionTray      = "Background tray"
)

var defaultSerialBaudOptions = []string{"9600", "19200", "38400", "57600", "115200", "230400", "460800", "921600"}
var settingsLogger = slog.With("component", "ui.settings")

// newSettingsTab shows connStatus above the connection settings.
func newSettingsTab(dep RuntimeDependencies, connStatus fyne.CanvasObject) fyne.CanvasObject {
	current := dep.Data.Config
	current.FillMissingDefaults()
	settingsLogger.Debug(
		"building settings tab",
		"transport", current.Connection.Transport,
		"log_level", strings.ToLower(strings.TrimSpace(current.Logging.Level)),
		"log_to_file", current.Logging.LogToFile,
		"autostart_enabled", current.UI.Autostart.Enabled,
		"autostart_mode", current.UI.Autostart.Mode,
		"compact_cyrillic_encoding", current.UI.Messaging.CompactCyrillicEncoding,
		"notify_when_focused", current.UI.Notifications.NotifyWhenFocused,
		"notify_incoming_message", current.UI.Notifications.Events.IncomingMessage,
		"notify_node_discovered", current.UI.Notifications.Events.NodeDiscovered,
		"notify_connection_status", current.UI.Notifications.Events.ConnectionStatus,
		"notify_update_available", current.UI.Notifications.Events.UpdateAvailable,
		"map_show_precision_circles", current.UI.MapDisplay.ShowPrecisionCircles,
		"map_show_precision_circles_only_on_hover", current.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover,
	)

	// Temporary feature gate until BLE transport is stable (or removed):
	// keep Bluetooth transport hidden for regular users.
	showBluetoothTestingToggle := current.Connection.BluetoothTestingEnabled
	transportSelect := widget.NewSelect(transportOptionsForBluetoothTesting(current.Connection.BluetoothTestingEnabled), nil)
	transportSelect.SetSelected(transportOptionFromType(normalizeTransportForOptions(
		current.Connection.Transport,
		current.Connection.BluetoothTestingEnabled,
	)))

	hostEntry := widget.NewEntry()
	hostEntry.SetText(current.Connection.Host)
	hostEntry.SetPlaceHolder("IP address or hostname")

	logToFile := widget.NewCheck("", nil)
	logToFile.SetChecked(current.Logging.LogToFile)

	levelSelect := widget.NewSelect([]string{"debug", "info", "warn", "error"}, nil)
	levelSelect.SetSelected(strings.ToLower(current.Logging.Level))
	if levelSelect.Selected == "" {
		levelSelect.SetSelected("info")
	}

	autostartEnabled := widget.NewCheck("", nil)
	autostartEnabled.SetChecked(current.UI.Autostart.Enabled)

	compactCyrillicEncoding := widget.NewCheck("Compact encoding for Cyrillic", nil)
	compactCyrillicEncoding.SetChecked(current.UI.Messaging.CompactCyrillicEncoding)

	autostartModeSelect := widget.NewSelect([]string{autostartOptionNormal, autostartOptionTray}, nil)
	autostartModeSelect.SetSelected(autostartOptionFromMode(current.UI.Autostart.Mode))
	if autostartModeSelect.Selected == "" {
		autostartModeSelect.SetSelected(autostartOptionNormal)
	}
	setAutostartModeEnabled := func(enabled bool) {
		if enabled {
			autostartModeSelect.Enable()

			return
		}
		autostartModeSelect.Disable()
	}
	autostartEnabled.OnChanged = func(value bool) {
		setAutostartModeEnabled(value)
	}
	setAutostartModeEnabled(autostartEnabled.Checked)

	notifyWhenFocused := widget.NewCheck("Notify when app is focused", nil)
	notifyWhenFocused.SetChecked(current.UI.Notifications.NotifyWhenFocused)
	notifyIncomingMessage := widget.NewCheck("Incoming chat messages", nil)
	notifyIncomingMessage.SetChecked(current.UI.Notifications.Events.IncomingMessage)
	notifyNodeDiscovered := widget.NewCheck("New node discovered", nil)
	notifyNodeDiscovered.SetChecked(current.UI.Notifications.Events.NodeDiscovered)
	notifyConnectionStatus := widget.NewCheck("Connection status changes", nil)
	notifyConnectionStatus.SetChecked(current.UI.Notifications.Events.ConnectionStatus)
	notifyUpdateAvailable := widget.NewCheck("Update available", nil)
	notifyUpdateAvailable.SetChecked(current.UI.Notifications.Events.UpdateAvailable)
	mapShowPrecisionCircles := widget.NewCheck("Show precision circles", nil)
	mapShowPrecisionCircles.SetChecked(current.UI.MapDisplay.ShowPrecisionCircles)
	mapShowPrecisionCirclesOnlyOnHover := widget.NewCheck("Only on hover", nil)
	mapShowPrecisionCirclesOnlyOnHover.SetChecked(current.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover)
	mapLinkProviderSelect := widget.NewSelect(mapLinkProviderLabels(), nil)
	mapLinkProviderSelect.SetSelected(mapLinkProviderLabel(current.UI.MapDisplay.MapLinkProvider))
	historyLimitOptions := historyLimitOptionLabels()
	historyPositionLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyTelemetryLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyIdentityLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyPositionLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Position, config.DefaultPositionHistoryLimit))
	historyTelemetryLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Telemetry, config.DefaultTelemetryHistoryLimit))
	historyIdentityLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Identity, config.DefaultIdentityHistoryLimit))
	setMapHoverOnlyEnabled := func(enabled bool) {
		if enabled {
			mapShowPrecisionCirclesOnlyOnHover.Enable()

			return
		}
		mapShowPrecisionCirclesOnlyOnHover.SetChecked(false)
		mapShowPrecisionCirclesOnlyOnHover.Disable()
	}
	mapShowPrecisionCircles.OnChanged = func(value bool) {
		setMapHoverOnlyEnabled(value)
	}
	setMapHoverOnlyEnabled(mapShowPrecisionCircles.Checked)

	status := widget.NewLabel("")
	bluetoothTestingEnabledCheck := widget.NewCheck("Enable Bluetooth LE testing transport", nil)
	bluetoothTestingEnabledCheck.SetChecked(current.Connection.BluetoothTestingEnabled)

	serialPortSelect := widget.NewSelect(nil, nil)
	serialPortSelect.PlaceHolder = "Select serial port"
	serialPortSelect.SetSelected(current.Connection.SerialPort)

	serialBaudSelect := widget.NewSelect(uniqueValues(append(defaultSerialBaudOptions, strconv.Itoa(current.Connection.SerialBaud))), nil)
	serialBaudSelect.SetSelected(strconv.Itoa(current.Connection.SerialBaud))

	bluetoothAddressEntry := widget.NewEntry()
	bluetoothAddressEntry.SetText(current.Connection.BluetoothAddress)
	bluetoothAddressEntry.SetPlaceHolder("AA:BB:CC:DD:EE:FF")

	bluetoothAdapterEntry := widget.NewEntry()
	bluetoothAdapterEntry.SetText(current.Connection.BluetoothAdapter)
	bluetoothAdapterEntry.SetPlaceHolder("hci0 (optional)")

	bluetoothPairingHint := widget.NewLabel("Pair the node in OS Bluetooth settings before connecting.")
	bluetoothPairingHint.Wrapping = fyne.TextWrapWord

	bluetoothScanner := dep.Platform.BluetoothScanner
	if bluetoothScanner == nil {
		bluetoothScanner = NewTinyGoBluetoothScanner(defaultBluetoothScanDuration)
	}
	openBluetoothSettingsFn := dep.Platform.OpenBluetoothSettings
	if openBluetoothSettingsFn == nil {
		openBluetoothSettingsFn = func() error {
			return fmt.Errorf("open bluetooth settings is not configured")
		}
	}
	currentWindowFn := dep.UIHooks.CurrentWindow
	if currentWindowFn == nil {
		currentWindowFn = currentWindow
	}
	runOnUI := dep.UIHooks.RunOnUI
	if runOnUI == nil {
		runOnUI = fyne.Do
	}
	runAsync := dep.UIHooks.RunAsync
	if runAsync == nil {
		runAsync = func(fn func()) {
			go fn()
		}
	}
	showScanDialogFn := dep.UIHooks.ShowBluetoothScanDialog
	if showScanDialogFn == nil {
		showScanDialogFn = showBluetoothScanDialog
	}
	showErrorDialogFn := dep.UIHooks.ShowErrorDialog
	if showErrorDialogFn == nil {
		showErrorDialogFn = dialog.ShowError
	}
	showInfoDialogFn := dep.UIHooks.ShowInfoDialog
	if showInfoDialogFn == nil {
		showInfoDialogFn = dialog.ShowInformation
	}

	scanBluetoothButton := widget.NewButton("Scan", nil)
	openBluetoothSettingsButton := widget.NewButton("Open Bluetooth Settings", func() {
		settingsLogger.Info(
			"opening Bluetooth settings from UI",
			"adapter", strings.TrimSpace(bluetoothAdapterEntry.Text),
		)
		if err := openBluetoothSettingsFn(); err != nil {
			settingsLogger.Warn("open Bluetooth settings failed", "error", err)
			status.SetText("Failed to open Bluetooth settings: " + err.Error())

			return
		}
		settingsLogger.Debug("opened Bluetooth settings")
		status.SetText("")
	})
	bluetoothActionRow := container.NewHBox(scanBluetoothButton, openBluetoothSettingsButton)

	scanBluetoothButton.OnTapped = func() {
		adapterID := strings.TrimSpace(bluetoothAdapterEntry.Text)
		settingsLogger.Info("starting Bluetooth scan", "adapter", adapterID)
		window := currentWindowFn()
		if window == nil {
			settingsLogger.Warn("Bluetooth scan failed: active window unavailable")
			status.SetText("Bluetooth scan failed: active window is unavailable")

			return
		}

		scanBluetoothButton.Disable()
		openBluetoothSettingsButton.Disable()
		status.SetText("Scanning...")
		progressBar := widget.NewProgressBarInfinite()
		progressBar.Start()
		progress := dialog.NewCustomWithoutButtons(
			"Bluetooth scan",
			container.NewVBox(
				widget.NewLabel("Scanning for nearby devices..."),
				progressBar,
			),
			window,
		)
		progress.Show()

		runAsync(func() {
			devices, err := bluetoothScanner.Scan(context.Background(), adapterID)
			runOnUI(func() {
				progressBar.Stop()
				progress.Hide()
				scanBluetoothButton.Enable()
				openBluetoothSettingsButton.Enable()

				if err != nil {
					settingsLogger.Warn("Bluetooth scan failed", "adapter", adapterID, "error", err)
					status.SetText("Bluetooth scan failed: " + err.Error())
					showErrorDialogFn(err, window)

					return
				}
				settingsLogger.Info("Bluetooth scan finished", "adapter", adapterID, "devices_found", len(devices))
				if len(devices) == 0 {
					status.SetText("No Bluetooth devices found")
					showInfoDialogFn("Bluetooth scan", "No Bluetooth devices found", window)

					return
				}

				showScanDialogFn(window, devices, func(device DiscoveredBluetoothDevice) {
					bluetoothAddressEntry.SetText(device.Address)
					status.SetText("Selected: " + device.Address)
				})
			})
		})
	}

	refreshPorts := func() {
		selectedPort := strings.TrimSpace(serialPortSelect.Selected)
		settingsLogger.Debug("refreshing serial ports list", "selected_port", selectedPort)
		ports, err := serial.GetPortsList()
		if err != nil {
			settingsLogger.Warn("refreshing serial ports failed", "error", err)
			status.SetText("Failed to list serial ports: " + err.Error())

			return
		}
		sort.Strings(ports)

		if currentPort := strings.TrimSpace(current.Connection.SerialPort); currentPort != "" {
			ports = append(ports, currentPort)
		}
		if selectedPort != "" {
			ports = append(ports, selectedPort)
		}
		ports = uniqueValues(ports)
		serialPortSelect.SetOptions(ports)

		if selectedPort != "" {
			serialPortSelect.SetSelected(selectedPort)
		} else if current.Connection.SerialPort != "" {
			serialPortSelect.SetSelected(current.Connection.SerialPort)
		}

		if len(ports) == 0 {
			settingsLogger.Info("serial ports refresh completed: no ports detected")
			status.SetText("No serial ports detected")

			return
		}
		settingsLogger.Info("serial ports refreshed", "ports_detected", len(ports))
		status.SetText("")
	}

	refreshPortsButton := widget.NewButton("Refresh", refreshPorts)
	serialPortRow := container.NewBorder(nil, nil, nil, refreshPortsButton, serialPortSelect)

	transportLabel := widget.NewLabel("Transport")
	bluetoothTestingEnabledLabel := widget.NewLabel("")
	ipHostLabel := widget.NewLabel("IP Host")
	serialPortLabel := widget.NewLabel("Serial Port")
	serialBaudLabel := widget.NewLabel("Serial Baud")
	bluetoothAddressLabel := widget.NewLabel("Bluetooth Address")
	bluetoothAdapterLabel := widget.NewLabel("Bluetooth Adapter")
	bluetoothActionsLabel := widget.NewLabel("")
	bluetoothHintLabel := widget.NewLabel("")

	connectionFields := container.New(layout.NewFormLayout(),
		transportLabel, transportSelect,
		bluetoothTestingEnabledLabel, bluetoothTestingEnabledCheck,
		ipHostLabel, hostEntry,
		serialPortLabel, serialPortRow,
		serialBaudLabel, serialBaudSelect,
		bluetoothAddressLabel, bluetoothAddressEntry,
		bluetoothAdapterLabel, bluetoothAdapterEntry,
		bluetoothActionsLabel, bluetoothActionRow,
		bluetoothHintLabel, bluetoothPairingHint,
	)

	setTransportFields := func(transport config.TransportType, bluetoothTestingEnabled bool) {
		showIP := transport == config.TransportIP
		showSerial := transport == config.TransportSerial
		showBluetooth := bluetoothTestingEnabled && transport == config.TransportBluetooth

		setVisible(showIP, ipHostLabel, hostEntry)
		setVisible(showSerial, serialPortLabel, serialPortRow, serialBaudLabel, serialBaudSelect)
		setVisible(showBluetooth, bluetoothAddressLabel, bluetoothAddressEntry, bluetoothAdapterLabel, bluetoothAdapterEntry, bluetoothActionsLabel, bluetoothActionRow, bluetoothHintLabel, bluetoothPairingHint)
	}
	setBluetoothTestingToggleVisible := func(visible bool) {
		setVisible(visible, bluetoothTestingEnabledLabel, bluetoothTestingEnabledCheck)
	}
	selectTransport := func(transport config.TransportType, bluetoothTestingEnabled bool) config.TransportType {
		transportSelect.SetOptions(transportOptionsForBluetoothTesting(bluetoothTestingEnabled))
		normalized := normalizeTransportForOptions(transport, bluetoothTestingEnabled)
		transportSelect.SetSelected(transportOptionFromType(normalized))

		return normalized
	}
	applySavedConfigState := func(next config.AppConfig, statusText string) {
		current = next
		showBluetoothTestingToggle = current.Connection.BluetoothTestingEnabled
		setBluetoothTestingToggleVisible(showBluetoothTestingToggle)
		status.SetText(statusText)
	}

	transportSelect.OnChanged = func(value string) {
		next := transportTypeFromOption(value)
		next = normalizeTransportForOptions(next, bluetoothTestingEnabledCheck.Checked)
		settingsLogger.Debug("transport changed", "selected", strings.TrimSpace(value), "transport", next)
		setTransportFields(next, bluetoothTestingEnabledCheck.Checked)
		if next == config.TransportSerial {
			refreshPorts()
		}
		if next == config.TransportBluetooth {
			status.SetText("Pair the node in OS Bluetooth settings before connecting.")

			return
		}
		status.SetText("")
	}
	bluetoothTestingEnabledCheck.OnChanged = func(enabled bool) {
		settingsLogger.Info("Bluetooth testing feature gate changed", "enabled", enabled)
		selected := transportTypeFromOption(transportSelect.Selected)
		selected = selectTransport(selected, enabled)
		setTransportFields(selected, enabled)
		if selected == config.TransportSerial {
			refreshPorts()
		}
		if selected == config.TransportBluetooth {
			status.SetText("Pair the node in OS Bluetooth settings before connecting.")

			return
		}
		status.SetText("")
	}

	setBluetoothTestingToggleVisible(showBluetoothTestingToggle)
	selectedTransport := selectTransport(current.Connection.Transport, current.Connection.BluetoothTestingEnabled)
	setTransportFields(selectedTransport, current.Connection.BluetoothTestingEnabled)
	if selectedTransport == config.TransportSerial {
		refreshPorts()
	}

	applyConfigToForm := func(next config.AppConfig) {
		next.FillMissingDefaults()

		showBluetoothTestingToggle = next.Connection.BluetoothTestingEnabled
		setBluetoothTestingToggleVisible(showBluetoothTestingToggle)
		bluetoothTestingEnabledCheck.SetChecked(next.Connection.BluetoothTestingEnabled)
		selected := selectTransport(next.Connection.Transport, next.Connection.BluetoothTestingEnabled)
		hostEntry.SetText(next.Connection.Host)
		serialPortSelect.SetSelected(next.Connection.SerialPort)
		serialBaudSelect.SetOptions(uniqueValues(append(defaultSerialBaudOptions, strconv.Itoa(next.Connection.SerialBaud))))
		serialBaudSelect.SetSelected(strconv.Itoa(next.Connection.SerialBaud))
		bluetoothAddressEntry.SetText(next.Connection.BluetoothAddress)
		bluetoothAdapterEntry.SetText(next.Connection.BluetoothAdapter)

		levelSelect.SetSelected(strings.ToLower(next.Logging.Level))
		if strings.TrimSpace(levelSelect.Selected) == "" {
			levelSelect.SetSelected("info")
		}
		logToFile.SetChecked(next.Logging.LogToFile)

		autostartEnabled.SetChecked(next.UI.Autostart.Enabled)
		autostartModeSelect.SetSelected(autostartOptionFromMode(next.UI.Autostart.Mode))
		if strings.TrimSpace(autostartModeSelect.Selected) == "" {
			autostartModeSelect.SetSelected(autostartOptionNormal)
		}
		setAutostartModeEnabled(autostartEnabled.Checked)
		compactCyrillicEncoding.SetChecked(next.UI.Messaging.CompactCyrillicEncoding)

		notifyWhenFocused.SetChecked(next.UI.Notifications.NotifyWhenFocused)
		notifyIncomingMessage.SetChecked(next.UI.Notifications.Events.IncomingMessage)
		notifyNodeDiscovered.SetChecked(next.UI.Notifications.Events.NodeDiscovered)
		notifyConnectionStatus.SetChecked(next.UI.Notifications.Events.ConnectionStatus)
		notifyUpdateAvailable.SetChecked(next.UI.Notifications.Events.UpdateAvailable)
		mapShowPrecisionCircles.SetChecked(next.UI.MapDisplay.ShowPrecisionCircles)
		mapShowPrecisionCirclesOnlyOnHover.SetChecked(next.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover)
		mapLinkProviderSelect.SetSelected(mapLinkProviderLabel(next.UI.MapDisplay.MapLinkProvider))
		historyPositionLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Position, config.DefaultPositionHistoryLimit))
		historyTelemetryLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Telemetry, config.DefaultTelemetryHistoryLimit))
		historyIdentityLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Identity, config.DefaultIdentityHistoryLimit))
		setMapHoverOnlyEnabled(next.UI.MapDisplay.ShowPrecisionCircles)

		setTransportFields(selected, next.Connection.BluetoothTestingEnabled)
		if selected == config.TransportSerial {
			refreshPorts()
		}
		if selected == config.TransportBluetooth {
			status.SetText("Pair the node in OS Bluetooth settings before connecting.")

			return
		}
		status.SetText("")
	}

	saveButton := widget.NewButton("Save", func() {
		transport := transportTypeFromOption(transportSelect.Selected)
		transport = normalizeTransportForOptions(transport, bluetoothTestingEnabledCheck.Checked)
		settingsLogger.Info(
			"settings save requested",
			"transport", transport,
			"bluetooth_testing_enabled", bluetoothTestingEnabledCheck.Checked,
			"log_level", strings.TrimSpace(levelSelect.Selected),
			"log_to_file", logToFile.Checked,
			"autostart_enabled", autostartEnabled.Checked,
			"autostart_mode", autostartModeFromOption(autostartModeSelect.Selected),
			"compact_cyrillic_encoding", compactCyrillicEncoding.Checked,
			"notify_when_focused", notifyWhenFocused.Checked,
			"notify_incoming_message", notifyIncomingMessage.Checked,
			"notify_node_discovered", notifyNodeDiscovered.Checked,
			"notify_connection_status", notifyConnectionStatus.Checked,
			"notify_update_available", notifyUpdateAvailable.Checked,
			"map_show_precision_circles", mapShowPrecisionCircles.Checked,
			"map_show_precision_circles_only_on_hover", mapShowPrecisionCirclesOnlyOnHover.Checked,
		)

		baud := current.Connection.SerialBaud
		if transport == config.TransportSerial {
			var err error
			baud, err = parseSerialBaud(serialBaudSelect.Selected)
			if err != nil {
				settingsLogger.Warn("settings save failed: invalid serial baud", "value", strings.TrimSpace(serialBaudSelect.Selected), "error", err)
				status.SetText("Save failed: " + err.Error())

				return
			}
		}
		positionHistoryLimit, err := parseHistoryLimitLabel(historyPositionLimitSelect.Selected)
		if err != nil {
			status.SetText("Save failed: " + err.Error())

			return
		}
		telemetryHistoryLimit, err := parseHistoryLimitLabel(historyTelemetryLimitSelect.Selected)
		if err != nil {
			status.SetText("Save failed: " + err.Error())

			return
		}
		identityHistoryLimit, err := parseHistoryLimitLabel(historyIdentityLimitSelect.Selected)
		if err != nil {
			status.SetText("Save failed: " + err.Error())

			return
		}

		cfg := current
		cfg.Connection.Transport = transport
		cfg.Connection.Host = strings.TrimSpace(hostEntry.Text)
		cfg.Connection.SerialPort = strings.TrimSpace(serialPortSelect.Selected)
		cfg.Connection.SerialBaud = baud
		cfg.Connection.BluetoothAddress = strings.TrimSpace(bluetoothAddressEntry.Text)
		cfg.Connection.BluetoothAdapter = strings.TrimSpace(bluetoothAdapterEntry.Text)
		cfg.Connection.BluetoothTestingEnabled = bluetoothTestingEnabledCheck.Checked
		cfg.Logging.Level = levelSelect.Selected
		cfg.Logging.LogToFile = logToFile.Checked
		cfg.UI.Autostart.Enabled = autostartEnabled.Checked
		cfg.UI.Autostart.Mode = autostartModeFromOption(autostartModeSelect.Selected)
		cfg.UI.Messaging.CompactCyrillicEncoding = compactCyrillicEncoding.Checked
		cfg.UI.Notifications.NotifyWhenFocused = notifyWhenFocused.Checked
		cfg.UI.Notifications.Events.IncomingMessage = notifyIncomingMessage.Checked
		cfg.UI.Notifications.Events.NodeDiscovered = notifyNodeDiscovered.Checked
		cfg.UI.Notifications.Events.ConnectionStatus = notifyConnectionStatus.Checked
		cfg.UI.Notifications.Events.UpdateAvailable = notifyUpdateAvailable.Checked
		cfg.UI.MapDisplay.ShowPrecisionCircles = mapShowPrecisionCircles.Checked
		cfg.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover = mapShowPrecisionCirclesOnlyOnHover.Checked
		cfg.UI.MapDisplay.MapLinkProvider = parseMapLinkProviderLabel(mapLinkProviderSelect.Selected)
		cfg.Persistence.HistoryLimits.Position = intPtr(positionHistoryLimit)
		cfg.Persistence.HistoryLimits.Telemetry = intPtr(telemetryHistoryLimit)
		cfg.Persistence.HistoryLimits.Identity = intPtr(identityHistoryLimit)

		saveConfig := func(clearDatabase bool) {
			settingsLogger.Info("applying settings", "clear_database", clearDatabase, "transport", cfg.Connection.Transport)
			if clearDatabase {
				if dep.Actions.OnClearDB == nil {
					settingsLogger.Warn("settings save failed: database clear action unavailable")
					status.SetText("Save failed: database clear is not available")

					return
				}
				if err := dep.Actions.OnClearDB(); err != nil {
					settingsLogger.Warn("settings save failed: database clear failed", "error", err)
					status.SetText("Save failed: database clear failed: " + err.Error())

					return
				}
				settingsLogger.Info("database cleared before transport switch")
			}
			if err := dep.Actions.OnSave(cfg); err != nil {
				var devWarning *app.AutostartDevBuildSkipWarning
				if errors.As(err, &devWarning) {
					settingsLogger.Info("settings saved with dev-build autostart skip", "autostart_enabled", devWarning.Enabled)
					applySavedConfigState(cfg, "Saved")
					if dep.Actions.OnMapDisplayConfigChanged != nil {
						dep.Actions.OnMapDisplayConfigChanged(cfg.UI.MapDisplay)
					}

					if devWarning.Enabled {
						window := currentWindowFn()
						if window == nil {
							settingsLogger.Warn("autostart dev-build info dialog skipped: active window unavailable")
						} else {
							showInfoDialogFn(
								"Autostart in dev build",
								"Autostart entry was not rewritten because dev builds do not support autorun sync. Other settings were saved.",
								window,
							)
						}
					}

					return
				}

				var warning *app.AutostartSyncWarning
				if errors.As(err, &warning) {
					settingsLogger.Info("settings saved with warning", "warning", warning.Error())
					applySavedConfigState(cfg, "Saved with warning: "+warning.Error())
					if dep.Actions.OnMapDisplayConfigChanged != nil {
						dep.Actions.OnMapDisplayConfigChanged(cfg.UI.MapDisplay)
					}

					return
				}
				settingsLogger.Warn("settings save failed", "error", err)
				status.SetText("Save failed: " + err.Error())

				return
			}
			settingsLogger.Info("settings saved successfully", "transport", cfg.Connection.Transport)
			applySavedConfigState(cfg, "Saved")
			if dep.Actions.OnMapDisplayConfigChanged != nil {
				dep.Actions.OnMapDisplayConfigChanged(cfg.UI.MapDisplay)
			}
		}

		if transport != current.Connection.Transport {
			settingsLogger.Info(
				"transport change requires confirmation",
				"from", current.Connection.Transport,
				"to", transport,
			)
			window := currentWindow()
			if window == nil {
				settingsLogger.Warn("settings save failed: active window unavailable for transport confirmation")
				status.SetText("Save failed: active window is unavailable")

				return
			}
			dialog.ShowConfirm(
				"Switch transport?",
				"Changing transport will clear the local database before reconnecting. Continue?",
				func(ok bool) {
					if !ok {
						settingsLogger.Info("transport switch canceled by user")
						status.SetText("Save canceled")

						return
					}
					settingsLogger.Info("transport switch confirmed by user")
					saveConfig(true)
				},
				window,
			)

			return
		}

		saveConfig(false)
	})
	saveButton.Importance = widget.HighImportance

	revertButton := widget.NewButton("Revert", func() {
		settingsLogger.Info("settings revert requested")
		applyConfigToForm(current)
		status.SetText("Unsaved changes reverted")
	})

	clearDBButton := widget.NewButton("Clear database", func() {
		settingsLogger.Info("clear database requested from settings UI")
		if dep.Actions.OnClearDB == nil {
			settingsLogger.Warn("clear database unavailable: action is not configured")
			status.SetText("Database clear is not available")

			return
		}
		if err := dep.Actions.OnClearDB(); err != nil {
			settingsLogger.Warn("database clear failed", "error", err)
			status.SetText("Database clear failed: " + err.Error())

			return
		}
		settingsLogger.Info("database cleared from settings UI")
		status.SetText("Database cleared")
	})
	if dep.Actions.OnClearDB == nil {
		clearDBButton.Disable()
	}

	clearCacheButton := widget.NewButton("Clear cache", func() {
		settingsLogger.Info("clear cache requested from settings UI")
		if dep.Actions.OnClearCache == nil {
			settingsLogger.Warn("clear cache unavailable: action is not configured")
			status.SetText("Cache clear is not available")

			return
		}
		if err := dep.Actions.OnClearCache(); err != nil {
			settingsLogger.Warn("cache clear failed", "error", err)
			status.SetText("Cache clear failed: " + err.Error())

			return
		}
		settingsLogger.Info("cache cleared from settings UI")
		status.SetText("Cache cleared")
	})
	if dep.Actions.OnClearCache == nil {
		clearCacheButton.Disable()
	}

	loggingForm := widget.NewForm(
		widget.NewFormItem("Log Level", levelSelect),
		widget.NewFormItem("Log to file", logToFile),
	)
	startupForm := widget.NewForm(
		widget.NewFormItem("Run on system startup", autostartEnabled),
		widget.NewFormItem("Startup mode", autostartModeSelect),
	)
	compactCyrillicEncodingHelp := widget.NewLabel(
		"Replaces safe Cyrillic homoglyphs with ASCII before sending to reduce UTF-8 message size. Disabled by default.",
	)
	compactCyrillicEncodingHelp.Wrapping = fyne.TextWrapWord
	compactCyrillicEncodingWarning := widget.NewLabel(
		"Warning: this intentionally creates mixed-script text, which can make copy/paste, search, exact comparison, moderation, and debugging confusing.",
	)
	compactCyrillicEncodingWarning.Wrapping = fyne.TextWrapWord
	messagingContent := container.NewVBox(
		compactCyrillicEncoding,
		compactCyrillicEncodingHelp,
		compactCyrillicEncodingWarning,
	)
	notificationsContent := container.NewVBox(
		notifyWhenFocused,
		notifyIncomingMessage,
		notifyNodeDiscovered,
		notifyConnectionStatus,
		notifyUpdateAvailable,
	)
	mapForm := widget.NewForm(widget.NewFormItem("Open map links in", mapLinkProviderSelect))
	mapContent := container.NewVBox(
		mapShowPrecisionCircles,
		container.NewPadded(mapShowPrecisionCirclesOnlyOnHover),
		mapForm,
	)
	historyForm := widget.NewForm(
		widget.NewFormItem("Position history rows", historyPositionLimitSelect),
		widget.NewFormItem("Telemetry history rows", historyTelemetryLimitSelect),
		widget.NewFormItem("Identity history rows", historyIdentityLimitSelect),
	)
	historyHelp := widget.NewLabel("Limits are per node and per table. Unlimited means history is not capped.")
	historyHelp.Wrapping = fyne.TextWrapWord
	historyContent := container.NewVBox(historyForm, historyHelp)

	connectionBlock := widget.NewCard("Connection", "", container.NewVBox(
		connStatus,
		connectionFields,
	))
	startupBlock := widget.NewCard("Startup", "", startupForm)
	messagingBlock := widget.NewCard("Messaging", "", messagingContent)
	notificationsBlock := widget.NewCard("Notifications", "", notificationsContent)
	mapBlock := widget.NewCard("Map", "", mapContent)
	historyBlock := widget.NewCard("History", "", historyContent)
	loggingBlock := widget.NewCard("Logging", "", loggingForm)
	maintenanceBlock := widget.NewCard("Maintenance", "", container.NewGridWithColumns(2,
		clearDBButton,
		clearCacheButton,
	))

	logo := newLinkImage(resources.LogoTextResource(), fyne.NewSize(220, 80), func() {
		settingsLogger.Debug("opening source URL from settings logo", "url", app.SourceURL)
		if err := openExternalURL(app.SourceURL); err != nil {
			settingsLogger.Warn("open source URL failed", "url", app.SourceURL, "error", err)
			status.SetText("Failed to open source website: " + err.Error())
		}
	})

	sourceLink := newSafeHyperlink("Source", app.SourceURL, status)
	meshtasticLink := newSafeHyperlink("Meshtastic", app.MeshtasticURL, status)
	poweredByRow := container.NewHBox(
		widget.NewLabel("Powered by "),
		meshtasticLink,
	)
	versionBlock := widget.NewCard("", "", container.NewVBox(
		container.NewHBox(logo, layout.NewSpacer()),
		widget.NewLabel("Version: "+app.BuildVersionWithDate()),
		sourceLink,
		poweredByRow,
	))

	generalTab := newSettingsSubTabPage(startupBlock, messagingBlock)
	connectionTab := newSettingsSubTabPage(connectionBlock)
	mapTab := newSettingsSubTabPage(mapBlock)
	historyTab := newSettingsSubTabPage(historyBlock)
	notificationsTab := newSettingsSubTabPage(notificationsBlock)
	maintenanceTab := newSettingsSubTabPage(loggingBlock, maintenanceBlock)
	aboutTab := newSettingsSubTabPage(versionBlock)

	subTabs := container.NewAppTabs(
		container.NewTabItem("General", generalTab),
		container.NewTabItem("Connection", connectionTab),
		container.NewTabItem("Map", mapTab),
		container.NewTabItem("History", historyTab),
		container.NewTabItem("Notifications", notificationsTab),
		container.NewTabItem("Maintenance", maintenanceTab),
		container.NewTabItem("About", aboutTab),
	)
	subTabs.SetTabLocation(container.TabLocationTop)

	buttonRow := container.NewGridWithColumns(2, saveButton, revertButton)
	bottomBar := container.NewVBox(
		widget.NewSeparator(),
		container.NewPadded(status),
		container.NewPadded(buttonRow),
	)

	return container.NewBorder(nil, bottomBar, nil, nil, subTabs)
}

func newSettingsSubTabPage(content ...fyne.CanvasObject) fyne.CanvasObject {
	page := container.NewVBox(content...)

	return container.NewVScroll(container.NewPadded(page))
}

func historyLimitOptionLabels() []string {
	return []string{"10", "50", "100", "250", "500", "1000", "Unlimited"}
}

func parseHistoryLimitLabel(label string) (int, error) {
	trimmed := strings.TrimSpace(label)
	if strings.EqualFold(trimmed, "unlimited") {
		return 0, nil
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid history limit value %q", trimmed)
	}
	switch value {
	case 10, 50, 100, 250, 500, 1000:
		return value, nil
	default:
		return 0, fmt.Errorf("unsupported history limit value %d", value)
	}
}

func historyLimitLabel(limit *int, fallback int) string {
	if limit == nil {
		return strconv.Itoa(fallback)
	}
	if *limit == 0 {
		return "Unlimited"
	}

	return strconv.Itoa(*limit)
}

func intPtr(v int) *int {
	value := v

	return &value
}

func showBluetoothScanDialog(window fyne.Window, devices []DiscoveredBluetoothDevice, onSelect func(DiscoveredBluetoothDevice)) {
	settingsLogger.Debug("showing Bluetooth scan dialog", "device_count", len(devices))
	selected := 0

	list := widget.NewList(
		func() int {
			return len(devices)
		},
		func() fyne.CanvasObject {
			title := widget.NewLabel(" ")
			title.Truncation = fyne.TextTruncateEllipsis
			details := widget.NewLabel(" ")
			details.Truncation = fyne.TextTruncateEllipsis

			return container.NewVBox(title, details)
		},
		func(id widget.ListItemID, object fyne.CanvasObject) {
			row, ok := object.(*fyne.Container)
			if !ok || len(row.Objects) < 2 {
				return
			}
			title, titleOK := row.Objects[0].(*widget.Label)
			details, detailsOK := row.Objects[1].(*widget.Label)
			if !titleOK || !detailsOK {
				return
			}
			device, ok := bluetoothScanDeviceAt(devices, id)
			if !ok {
				title.SetText("")
				details.SetText("")

				return
			}
			title.SetText(bluetoothScanDeviceTitle(device))
			details.SetText(bluetoothScanDeviceDetails(device))
		},
	)
	list.OnSelected = func(id widget.ListItemID) {
		selected = id
	}
	if len(devices) > 0 {
		list.Select(0)
	}

	dialogContent := container.NewBorder(nil, nil, nil, nil, list)
	scanDialog := dialog.NewCustomConfirm(
		"Bluetooth devices",
		"Select",
		"Cancel",
		dialogContent,
		func(ok bool) {
			if !ok {
				settingsLogger.Debug("Bluetooth scan dialog canceled")

				return
			}
			device, ok := bluetoothScanDeviceAt(devices, selected)
			if !ok {
				settingsLogger.Debug("Bluetooth scan dialog selection ignored: invalid index", "selected", selected)

				return
			}
			settingsLogger.Info("Bluetooth device selected", "address", strings.TrimSpace(device.Address), "name", strings.TrimSpace(device.Name))
			onSelect(device)
		},
		window,
	)
	scanDialog.Resize(fyne.NewSize(560, 420))
	scanDialog.Show()
}

func setVisible(visible bool, objects ...fyne.CanvasObject) {
	for _, object := range objects {
		if visible {
			object.Show()

			continue
		}
		object.Hide()
	}
}

func uniqueValues(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		unique = append(unique, trimmed)
	}

	return unique
}

func currentWindow() fyne.Window {
	currentApp := fyne.CurrentApp()
	if currentApp == nil || currentApp.Driver() == nil {
		return nil
	}
	windows := currentApp.Driver().AllWindows()
	if len(windows) == 0 {
		return nil
	}

	return windows[0]
}

func transportOptionsForBluetoothTesting(bluetoothTestingEnabled bool) []string {
	options := []string{
		transportOptionIP,
		transportOptionSerial,
	}
	if bluetoothTestingEnabled {
		options = append(options, transportOptionBluetooth)
	}

	return options
}

func normalizeTransportForOptions(transport config.TransportType, bluetoothTestingEnabled bool) config.TransportType {
	switch transport {
	case config.TransportIP, config.TransportSerial:
		return transport
	case config.TransportBluetooth:
		if bluetoothTestingEnabled {
			return transport
		}
	}

	return config.TransportIP
}

func transportOptionFromType(transport config.TransportType) string {
	switch transport {
	case config.TransportIP:
		return transportOptionIP
	case config.TransportSerial:
		return transportOptionSerial
	case config.TransportBluetooth:
		return transportOptionBluetooth
	default:
		return transportOptionIP
	}
}

func transportTypeFromOption(value string) config.TransportType {
	switch strings.TrimSpace(value) {
	case transportOptionIP:
		return config.TransportIP
	case transportOptionSerial:
		return config.TransportSerial
	case transportOptionBluetooth:
		return config.TransportBluetooth
	default:
		return config.TransportIP
	}
}

func autostartOptionFromMode(mode config.AutostartMode) string {
	switch mode {
	case config.AutostartModeBackground:
		return autostartOptionTray
	default:
		return autostartOptionNormal
	}
}

func autostartModeFromOption(value string) config.AutostartMode {
	switch strings.TrimSpace(value) {
	case autostartOptionTray:
		return config.AutostartModeBackground
	default:
		return config.AutostartModeNormal
	}
}

func parseSerialBaud(value string) (int, error) {
	baud, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid serial baud %q", value)
	}
	if baud <= 0 {
		return 0, fmt.Errorf("serial baud must be positive")
	}

	return baud, nil
}
